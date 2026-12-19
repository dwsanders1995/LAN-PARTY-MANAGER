// Overcharge browser client: draws the arena with three.js, moves the local
// player with the same rules as the server, and talks to the match server
// over a WebSocket. The server decides hits, damage, pickups and frags.
import * as THREE from "./lib/three.module.js";
import * as sfx from "./audio.js";

const $ = (id) => document.getElementById(id);

// ---------- settings ----------
const settings = Object.assign(
  { sens: 2.2, fov: 100, vol: 0.6, invert: false, name: "" },
  JSON.parse(localStorage.getItem("overcharge") || "{}"),
);
const qs = new URLSearchParams(location.search);
if (qs.get("name")) settings.name = qs.get("name").slice(0, 15);
function saveSettings() { localStorage.setItem("overcharge", JSON.stringify(settings)); }

// ---------- game state ----------
let ws = null;
let connected = false;
let myId = 0;
let level = null;
let W = [];         // weapon table from the server
let P = null;       // physics constants from the server
let fragLimit = 20;
let timeOffset = null; // server time minus local time, seconds
const snaps = [];   // recent snapshots, oldest first
const INTERP = 0.06; // draw other players this far in the past
let scores = { ps: [], left: 0, over: false, win: "" };
let names = new Map(); // id -> {n, h, b}
let itemState = "";
let lastSnapMe = null;

const me = {
  pos: new THREE.Vector3(), vel: new THREE.Vector3(), onGround: false,
  yaw: 0, pitch: 0, alive: false, sn: 0, w: 0,
  hp: 100, ar: 0, am: [0, 0, 0, 0, 0], has: 1,
  nextFire: 0, landedAt: 0, killer: "",
};
const keys = new Set();
let firing = false;
let locked = false;
let chatting = false;
let showScores = false;

const now = () => performance.now() / 1000;
const serverNow = () => now() + (timeOffset || 0);

// ---------- renderer ----------
const canvas = $("view");
const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, powerPreference: "high-performance" });
renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFShadowMap;
renderer.toneMapping = THREE.ACESFilmicToneMapping;
renderer.toneMappingExposure = 1.15;
const scene = new THREE.Scene();
scene.background = new THREE.Color(0x070b14);
scene.fog = new THREE.Fog(0x070b14, 40, 110);
const camera = new THREE.PerspectiveCamera(90, 1, 0.05, 500);
camera.rotation.order = "YXZ";
scene.add(camera);

function resize() {
  const w = window.innerWidth, h = window.innerHeight;
  renderer.setSize(w, h, false);
  camera.aspect = w / h;
  // settings.fov is horizontal, which feels the same on any screen shape
  const hf = THREE.MathUtils.degToRad(settings.fov);
  camera.fov = THREE.MathUtils.radToDeg(2 * Math.atan(Math.tan(hf / 2) / camera.aspect));
  camera.updateProjectionMatrix();
}
window.addEventListener("resize", resize);
resize();

scene.add(new THREE.HemisphereLight(0xa8c8ff, 0x302820, 1.6));
scene.add(new THREE.AmbientLight(0x404858, 1.0));
const sun = new THREE.DirectionalLight(0xfff1dd, 2.6);
sun.position.set(18, 40, 12);
sun.castShadow = true;
sun.shadow.mapSize.set(2048, 2048);
Object.assign(sun.shadow.camera, { left: -36, right: 36, top: 36, bottom: -36, near: 1, far: 100 });
sun.shadow.bias = -0.0005;
scene.add(sun);

// night sky: a gradient dome with stars, drawn once
{
  const c = document.createElement("canvas");
  c.width = 1024; c.height = 512;
  const g = c.getContext("2d");
  const grad = g.createLinearGradient(0, 0, 0, 512);
  grad.addColorStop(0, "#020309"); grad.addColorStop(0.35, "#0a1030"); grad.addColorStop(0.5, "#2a1440"); grad.addColorStop(0.52, "#120a1c"); grad.addColorStop(1, "#05060a");
  g.fillStyle = grad; g.fillRect(0, 0, 1024, 512);
  for (let i = 0; i < 900; i++) {
    const y = Math.random() * 250;
    g.fillStyle = `rgba(255,255,255,${Math.random() * 0.8 * (1 - y / 260)})`;
    g.fillRect(Math.random() * 1024, y, Math.random() < 0.1 ? 2 : 1, 1);
  }
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  const dome = new THREE.Mesh(new THREE.SphereGeometry(200, 32, 16), new THREE.MeshBasicMaterial({ map: t, side: THREE.BackSide, fog: false, depthWrite: false }));
  scene.add(dome);
}

// a few pooled flash lights, so the light count (and the shaders) never change
const flashes = [];
for (let i = 0; i < 4; i++) {
  const l = new THREE.PointLight(0xffaa55, 0, 12, 2);
  scene.add(l);
  flashes.push({ light: l, until: 0, dur: 1, peak: 0 });
}
let flashIdx = 0;
function flash(pos, color, peak, dur, range = 12) {
  const f = flashes[flashIdx++ % flashes.length];
  f.light.position.set(pos[0], pos[1], pos[2]);
  f.light.color.set(color);
  f.light.distance = range;
  f.peak = peak; f.dur = dur; f.until = now() + dur;
}

// ---------- procedural textures ----------
function canvasTex(size, draw) {
  const c = document.createElement("canvas");
  c.width = c.height = size;
  draw(c.getContext("2d"), size);
  const t = new THREE.CanvasTexture(c);
  t.wrapS = t.wrapT = THREE.RepeatWrapping;
  t.colorSpace = THREE.SRGBColorSpace;
  t.anisotropy = 8;
  return t;
}
function speckle(g, s, base, amount) {
  g.fillStyle = base; g.fillRect(0, 0, s, s);
  for (let i = 0; i < s * s / 30; i++) {
    const v = Math.random() * amount;
    g.fillStyle = `rgba(255,255,255,${v})`;
    g.fillRect(Math.random() * s, Math.random() * s, 2, 2);
  }
}
const tex = {
  floor: canvasTex(256, (g, s) => {
    speckle(g, s, "#2c3444", 0.05);
    g.strokeStyle = "#0c0f16"; g.lineWidth = 4; g.strokeRect(0, 0, s, s);
    g.strokeStyle = "rgba(79,216,255,.18)"; g.lineWidth = 2; g.strokeRect(6, 6, s - 12, s - 12);
    g.fillStyle = "#151a24"; g.fillRect(s / 2 - 20, s / 2 - 20, 40, 40);
  }),
  wall: canvasTex(256, (g, s) => {
    speckle(g, s, "#343e54", 0.04);
    g.fillStyle = "#1a2030";
    for (let y = 0; y < s; y += 64) g.fillRect(0, y, s, 6);
    g.fillStyle = "rgba(255,170,70,.25)"; g.fillRect(0, s - 12, s, 3);
    g.fillStyle = "#2c3548"; g.fillRect(s / 2 - 3, 0, 6, s);
  }),
  metal: canvasTex(256, (g, s) => {
    speckle(g, s, "#4c5568", 0.06);
    g.strokeStyle = "#252b37"; g.lineWidth = 3;
    g.strokeRect(2, 2, s / 2 - 4, s / 2 - 4); g.strokeRect(s / 2 + 2, s / 2 + 2, s / 2 - 4, s / 2 - 4);
    g.strokeRect(s / 2 + 2, 2, s / 2 - 4, s / 2 - 4); g.strokeRect(2, s / 2 + 2, s / 2 - 4, s / 2 - 4);
    g.fillStyle = "#59627a";
    for (const [x, y] of [[12, 12], [s - 12, 12], [12, s - 12], [s - 12, s - 12]]) { g.beginPath(); g.arc(x, y, 4, 0, 7); g.fill(); }
  }),
  step: canvasTex(128, (g, s) => {
    speckle(g, s, "#555e72", 0.06);
    for (let x = -s; x < s * 2; x += 32) {
      g.fillStyle = "#e0a530"; g.beginPath();
      g.moveTo(x, 0); g.lineTo(x + 16, 0); g.lineTo(x + 16 + 20, 20); g.lineTo(x + 20, 20); g.fill();
    }
    g.fillStyle = "#1b1f28"; g.fillRect(0, 20, s, 4);
  }),
};
const mats = {
  floor: new THREE.MeshStandardMaterial({ map: tex.floor, roughness: 0.85, metalness: 0.2 }),
  wall: new THREE.MeshStandardMaterial({ map: tex.wall, roughness: 0.9, metalness: 0.1 }),
  metal: new THREE.MeshStandardMaterial({ map: tex.metal, roughness: 0.6, metalness: 0.5 }),
  step: new THREE.MeshStandardMaterial({ map: tex.step, roughness: 0.6, metalness: 0.4 }),
  trim: new THREE.MeshStandardMaterial({ color: 0x331a05, emissive: 0xff8a2a, emissiveIntensity: 1.4 }),
  glow: new THREE.MeshStandardMaterial({ color: 0x062430, emissive: 0x4fd8ff, emissiveIntensity: 1.6 }),
};
const texScale = { floor: 4, wall: 4, metal: 3, step: 1 };

// boxGeometry builds a box whose UVs come from world coordinates, so the
// textures tile at the same size on every block.
function boxGeometry(b, scale) {
  const sx = b.max.X - b.min.X, sy = b.max.Y - b.min.Y, sz = b.max.Z - b.min.Z;
  const geo = new THREE.BoxGeometry(sx, sy, sz);
  geo.translate((b.min.X + b.max.X) / 2, (b.min.Y + b.max.Y) / 2, (b.min.Z + b.max.Z) / 2);
  const pos = geo.attributes.position, nor = geo.attributes.normal, uv = geo.attributes.uv;
  for (let i = 0; i < pos.count; i++) {
    const x = pos.getX(i), y = pos.getY(i), z = pos.getZ(i);
    const nx = Math.abs(nor.getX(i)), ny = Math.abs(nor.getY(i));
    if (ny > 0.5) uv.setXY(i, x / scale, z / scale);
    else if (nx > 0.5) uv.setXY(i, z / scale, y / scale);
    else uv.setXY(i, x / scale, y / scale);
  }
  return geo;
}

// ---------- level ----------
const levelGroup = new THREE.Group();
scene.add(levelGroup);
const padFx = [];
const itemMeshes = [];

function buildLevel() {
  levelGroup.clear();
  padFx.length = 0;
  itemMeshes.length = 0;
  const edgeMat = new THREE.LineBasicMaterial({ color: 0x4fd8ff, transparent: true, opacity: 0.35 });
  for (const b of level.boxes) {
    const m = new THREE.Mesh(boxGeometry(b, texScale[b.mat] || 4), mats[b.mat] || mats.metal);
    m.castShadow = b.mat !== "floor";
    m.receiveShadow = true;
    levelGroup.add(m);
    if (b.mat === "metal" || b.mat === "step") {
      const e = new THREE.LineSegments(new THREE.EdgesGeometry(m.geometry), edgeMat);
      levelGroup.add(e);
    }
  }
  for (const l of level.lights) {
    const pl = new THREE.PointLight(0x9fd8ff, 45, 40, 1.6);
    pl.position.set(l.X, l.Y, l.Z);
    levelGroup.add(pl);
    const bulb = new THREE.Mesh(new THREE.SphereGeometry(0.3, 12, 8), new THREE.MeshBasicMaterial({ color: 0xcff4ff }));
    bulb.position.copy(pl.position);
    levelGroup.add(bulb);
  }
  for (const p of level.pads) {
    const g = new THREE.Group();
    g.position.set(p.pos.X, p.pos.Y + 0.02, p.pos.Z);
    const disc = new THREE.Mesh(new THREE.CylinderGeometry(p.r, p.r * 1.1, 0.12, 32),
      new THREE.MeshStandardMaterial({ color: 0x0a2a14, emissive: 0x3dff7a, emissiveIntensity: 1.2 }));
    disc.position.y = 0.06;
    g.add(disc);
    const rings = [];
    for (let i = 0; i < 3; i++) {
      const r = new THREE.Mesh(new THREE.TorusGeometry(p.r * 0.8, 0.05, 6, 32),
        new THREE.MeshBasicMaterial({ color: 0x7dff9a, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
      r.rotation.x = Math.PI / 2;
      g.add(r);
      rings.push(r);
    }
    // arrow showing where it throws you
    const dir = Math.atan2(p.vel.X, p.vel.Z);
    const arrow = new THREE.Mesh(new THREE.ConeGeometry(0.35, 0.6, 3), new THREE.MeshBasicMaterial({ color: 0xcfffdc }));
    arrow.rotation.set(Math.PI / 2, 0, 0);
    const holder = new THREE.Group();
    holder.rotation.y = dir;
    arrow.position.set(0, 0.15, 0.3);
    holder.add(arrow);
    if (Math.hypot(p.vel.X, p.vel.Z) > 1) g.add(holder);
    levelGroup.add(g);
    padFx.push(rings);
  }
  level.items.forEach((it, i) => {
    const m = makeItem(it.kind);
    m.position.set(it.pos.X, it.pos.Y, it.pos.Z);
    levelGroup.add(m);
    const base = new THREE.Mesh(new THREE.CylinderGeometry(0.7, 0.7, 0.05, 24),
      new THREE.MeshBasicMaterial({ color: itemColor(it.kind), transparent: true, opacity: 0.35, blending: THREE.AdditiveBlending, depthWrite: false }));
    base.position.set(it.pos.X, it.pos.Y + 0.03, it.pos.Z);
    levelGroup.add(base);
    itemMeshes[i] = { mesh: m, base, phase: i * 0.7 };
  });
}

function itemColor(kind) {
  const w = W.find((x) => x.key === kind || "ammo_" + x.key === kind);
  if (w) return w.color;
  return { health: "#5cff8a", mega: "#5ab8ff", shard: "#c8ff6b", armor_light: "#ffd86b", armor_heavy: "#ff7a4f" }[kind] || "#ffffff";
}

function glowMat(color, intensity = 1.2) {
  return new THREE.MeshStandardMaterial({ color: 0x111111, emissive: color, emissiveIntensity: intensity, roughness: 0.4 });
}

// makeGun builds a small weapon model; the same shapes are used for the
// first-person view, pickups and other players' hands.
function makeGun(idx) {
  const g = new THREE.Group();
  const color = W[idx] ? W[idx].color : "#ffffff";
  const body = new THREE.MeshStandardMaterial({ color: 0x3a4250, roughness: 0.55, metalness: 0.25 });
  const glow = glowMat(color, 1.6);
  const add = (geo, mat, x, y, z, rx = 0) => { const m = new THREE.Mesh(geo, mat); m.position.set(x, y, z); m.rotation.x = rx; g.add(m); return m; };
  switch (idx) {
    case 0: // blaster: compact with a glowing coil
      add(new THREE.BoxGeometry(0.12, 0.14, 0.42), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.045, 0.045, 0.3, 10), glow, 0, 0.02, -0.3, Math.PI / 2);
      add(new THREE.BoxGeometry(0.08, 0.16, 0.08), body, 0, -0.12, 0.1);
      break;
    case 1: // scattergun: two fat barrels
      add(new THREE.BoxGeometry(0.2, 0.16, 0.5), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.05, 0.05, 0.5, 10), body, -0.05, 0.03, -0.38, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.05, 0.05, 0.5, 10), body, 0.05, 0.03, -0.38, Math.PI / 2);
      add(new THREE.BoxGeometry(0.22, 0.04, 0.3), glow, 0, 0.1, 0);
      break;
    case 2: // havoc launcher: wide tube
      add(new THREE.CylinderGeometry(0.11, 0.13, 0.85, 14), body, 0, 0.02, -0.2, Math.PI / 2);
      add(new THREE.TorusGeometry(0.12, 0.025, 6, 16), glow, 0, 0.02, -0.6);
      add(new THREE.TorusGeometry(0.135, 0.02, 6, 16), glow, 0, 0.02, 0.1);
      add(new THREE.BoxGeometry(0.08, 0.16, 0.1), body, 0, -0.14, 0.05);
      break;
    case 3: // arc caster: forked prongs
      add(new THREE.BoxGeometry(0.16, 0.14, 0.45), body, 0, 0, 0);
      add(new THREE.BoxGeometry(0.03, 0.03, 0.35), glow, -0.06, 0.04, -0.35);
      add(new THREE.BoxGeometry(0.03, 0.03, 0.35), glow, 0.06, 0.04, -0.35);
      add(new THREE.SphereGeometry(0.07, 10, 8), glow, 0, 0.04, -0.12);
      break;
    case 4: // lance: long rail with fins
      add(new THREE.BoxGeometry(0.1, 0.12, 0.95), body, 0, 0, -0.15);
      add(new THREE.BoxGeometry(0.02, 0.2, 0.8), glow, 0, 0.06, -0.18);
      add(new THREE.BoxGeometry(0.14, 0.03, 0.6), glow, 0, -0.02, -0.25);
      break;
  }
  return g;
}

function makeItem(kind) {
  const g = new THREE.Group();
  const inner = new THREE.Group();
  inner.position.y = 0.8;
  g.add(inner);
  const wi = W.findIndex((x) => x.key === kind);
  if (wi >= 0) {
    const gun = makeGun(wi);
    gun.scale.setScalar(1.6);
    inner.add(gun);
  } else if (kind.startsWith("ammo_")) {
    const c = itemColor(kind);
    inner.add(new THREE.Mesh(new THREE.BoxGeometry(0.45, 0.35, 0.35), new THREE.MeshStandardMaterial({ color: 0x2a303c, metalness: 0.5, roughness: 0.5 })));
    const band = new THREE.Mesh(new THREE.BoxGeometry(0.47, 0.08, 0.37), glowMat(c, 1.5));
    inner.add(band);
    inner.position.y = 0.4;
  } else if (kind === "health") {
    const m = glowMat("#5cff8a", 1.3);
    inner.add(new THREE.Mesh(new THREE.BoxGeometry(0.5, 0.16, 0.16), m));
    inner.add(new THREE.Mesh(new THREE.BoxGeometry(0.16, 0.5, 0.16), m));
    inner.add(new THREE.Mesh(new THREE.SphereGeometry(0.42, 16, 12),
      new THREE.MeshBasicMaterial({ color: 0x5cff8a, transparent: true, opacity: 0.15, depthWrite: false })));
  } else if (kind === "mega") {
    inner.add(new THREE.Mesh(new THREE.IcosahedronGeometry(0.45, 1), glowMat("#5ab8ff", 1.8)));
    inner.add(new THREE.Mesh(new THREE.SphereGeometry(0.7, 20, 14),
      new THREE.MeshBasicMaterial({ color: 0x5ab8ff, transparent: true, opacity: 0.18, depthWrite: false })));
    inner.position.y = 1;
  } else if (kind === "shard") {
    inner.add(new THREE.Mesh(new THREE.TetrahedronGeometry(0.22), glowMat("#c8ff6b", 1.4)));
    inner.position.y = 0.5;
  } else {
    const heavy = kind === "armor_heavy";
    const m = new THREE.Mesh(new THREE.OctahedronGeometry(heavy ? 0.5 : 0.4), glowMat(heavy ? "#ff7a4f" : "#ffd86b", 1.2));
    m.scale.set(1, 1.2, 0.5);
    inner.add(m);
  }
  inner.traverse((o) => { if (o.isMesh) o.castShadow = true; });
  g.userData.inner = inner;
  return g;
}

// ---------- players ----------
const avatars = new Map(); // id -> {group, gun, legs, label, ...}

function hueColor(h, s = 0.75, l = 0.55) { return new THREE.Color().setHSL(h, s, l); }

function makeLabel(text, color) {
  const c = document.createElement("canvas");
  c.width = 256; c.height = 64;
  const g = c.getContext("2d");
  g.font = "bold 34px Segoe UI, sans-serif";
  g.textAlign = "center";
  g.lineWidth = 6;
  g.strokeStyle = "rgba(0,0,0,.8)";
  g.strokeText(text, 128, 44);
  g.fillStyle = color;
  g.fillText(text, 128, 44);
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  const s = new THREE.Sprite(new THREE.SpriteMaterial({ map: t, depthWrite: false, transparent: true }));
  s.scale.set(1.6, 0.4, 1);
  return s;
}

function avatar(id) {
  let a = avatars.get(id);
  if (a) return a;
  const info = names.get(id) || { n: "?", h: 0.5 };
  const color = hueColor(info.h);
  const g = new THREE.Group();
  const suit = new THREE.MeshStandardMaterial({ color, roughness: 0.5, metalness: 0.3 });
  const dark = new THREE.MeshStandardMaterial({ color: 0x1b1f28, roughness: 0.6, metalness: 0.5 });
  const visor = glowMat(color.clone().offsetHSL(0, 0, 0.2), 2);
  const torso = new THREE.Mesh(new THREE.CapsuleGeometry(0.32, 0.5, 6, 12), suit);
  torso.position.y = 1.12;
  const head = new THREE.Mesh(new THREE.SphereGeometry(0.22, 16, 12), dark);
  head.position.y = 1.62;
  const eye = new THREE.Mesh(new THREE.BoxGeometry(0.3, 0.08, 0.1), visor);
  eye.position.set(0, 1.64, -0.17);
  const legs = [];
  for (const x of [-0.14, 0.14]) {
    const pivot = new THREE.Group();
    pivot.position.set(x, 0.78, 0);
    const leg = new THREE.Mesh(new THREE.BoxGeometry(0.16, 0.74, 0.18), dark);
    leg.position.y = -0.37;
    pivot.add(leg);
    g.add(pivot);
    legs.push(pivot);
  }
  const arm = new THREE.Group();
  arm.position.set(0.25, 1.3, -0.1);
  g.add(torso, head, eye, arm);
  g.traverse((o) => { if (o.isMesh) o.castShadow = true; });
  const label = makeLabel(info.n, "#" + color.getHexString());
  label.position.y = 2.15;
  g.add(label);
  scene.add(g);
  a = { group: g, arm, gun: null, gunIdx: -1, legs, label, walk: 0, last: new THREE.Vector3(), alive: true, info, firing: false, beam: null };
  avatars.set(id, a);
  return a;
}

function removeAvatar(id) {
  const a = avatars.get(id);
  if (!a) return;
  scene.remove(a.group);
  if (a.beam) scene.remove(a.beam);
  avatars.delete(id);
}

// ---------- first-person weapon ----------
const viewModel = new THREE.Group();
viewModel.scale.setScalar(0.8);
camera.add(viewModel);
let viewGunIdx = -1;
let recoil = 0;
let bob = 0;
const muzzle = new THREE.Mesh(new THREE.SphereGeometry(0.05, 8, 6),
  new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
muzzle.visible = false;
camera.add(muzzle);
let muzzleUntil = 0;

function setViewGun(idx) {
  if (idx === viewGunIdx) return;
  viewGunIdx = idx;
  viewModel.clear();
  const g = makeGun(idx);
  g.position.z = -0.25;
  viewModel.add(g);
}

function muzzleWorld() {
  const v = new THREE.Vector3(0.26, -0.23, -1.15);
  return camera.localToWorld(v);
}

// ---------- effects ----------
const effects = [];
function addEffect(obj, life, update) {
  scene.add(obj);
  effects.push({ obj, born: now(), life, update });
}

function beam(a, b, color, width, life, jagged = 0) {
  const pts = [];
  const A = new THREE.Vector3(...a), B = new THREE.Vector3(...b);
  if (jagged > 0) {
    const n = Math.max(2, Math.floor(A.distanceTo(B) / 0.8));
    for (let i = 0; i <= n; i++) {
      const p = A.clone().lerp(B, i / n);
      if (i > 0 && i < n) p.add(new THREE.Vector3((Math.random() - 0.5) * jagged, (Math.random() - 0.5) * jagged, (Math.random() - 0.5) * jagged));
      pts.push(p);
    }
  } else pts.push(A, B);
  if (width <= 0) {
    const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints(pts),
      new THREE.LineBasicMaterial({ color, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
    addEffect(line, life, (t) => { line.material.opacity = 1 - t; });
    return line;
  }
  const len = A.distanceTo(B);
  const geo = new THREE.CylinderGeometry(width, width, len, 8, 1, true);
  geo.translate(0, len / 2, 0);
  geo.rotateX(Math.PI / 2);
  const m = new THREE.Mesh(geo, new THREE.MeshBasicMaterial({ color, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  m.position.copy(A);
  m.lookAt(B);
  m.scale.z = -1;
  addEffect(m, life, (t) => { m.material.opacity = (1 - t) * (1 - t); if (width > 0.03) m.scale.x = m.scale.y = 1 + t * 2; });
  return m;
}

const sparkGeo = new THREE.SphereGeometry(0.06, 4, 3);
function sparks(pos, color, count, speed, life = 0.5) {
  for (let i = 0; i < count; i++) {
    const m = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
    m.position.set(...pos);
    const v = new THREE.Vector3(Math.random() - 0.5, Math.random() - 0.2, Math.random() - 0.5).normalize().multiplyScalar(speed * (0.4 + Math.random() * 0.6));
    let last = 0;
    addEffect(m, life * (0.6 + Math.random() * 0.4), (t, age) => {
      const dt = age - last; last = age;
      v.y -= 12 * dt;
      m.position.addScaledVector(v, dt);
      m.material.opacity = 1 - t;
    });
  }
}

function explosion(pos) {
  const ball = new THREE.Mesh(new THREE.SphereGeometry(1, 20, 14),
    new THREE.MeshBasicMaterial({ color: 0xffa040, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  ball.position.set(...pos);
  addEffect(ball, 0.45, (t) => { ball.scale.setScalar(0.5 + t * 3.2); ball.material.opacity = 1 - t; ball.material.color.setHSL(0.08 - t * 0.06, 1, 0.6 - t * 0.3); });
  const ring = new THREE.Mesh(new THREE.TorusGeometry(1, 0.08, 6, 32),
    new THREE.MeshBasicMaterial({ color: 0xffd080, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  ring.position.set(...pos);
  ring.rotation.x = Math.PI / 2;
  addEffect(ring, 0.35, (t) => { ring.scale.setScalar(0.5 + t * 5); ring.material.opacity = 1 - t; });
  sparks(pos, 0xffb050, 18, 12, 0.7);
  flash(pos, 0xff9a40, 60, 0.4, 16);
  const d = me.pos.distanceTo(new THREE.Vector3(...pos));
  shake = Math.max(shake, Math.max(0, 0.6 - d * 0.05));
}

function gibs(pos, hue) {
  sparks([pos.x, pos.y + 1, pos.z], hueColor(hue), 26, 9, 1.1);
  sparks([pos.x, pos.y + 1, pos.z], 0xffffff, 10, 6, 0.6);
}

function spawnFx(pos) {
  const ring = new THREE.Mesh(new THREE.CylinderGeometry(0.8, 0.8, 2, 20, 1, true),
    new THREE.MeshBasicMaterial({ color: 0x9ff3ff, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false, side: THREE.DoubleSide }));
  ring.position.set(pos[0], pos[1] + 1, pos[2]);
  addEffect(ring, 0.6, (t) => { ring.scale.set(1 - t * 0.6, 1 + t, 1 - t * 0.6); ring.material.opacity = 1 - t; });
}

let shake = 0;

// ---------- projectiles ----------
const projMeshes = new Map();
function projMesh(id) {
  let m = projMeshes.get(id);
  if (m) return m;
  m = new THREE.Group();
  const core = new THREE.Mesh(new THREE.SphereGeometry(0.14, 10, 8), new THREE.MeshBasicMaterial({ color: 0xffe0a0 }));
  const glow = new THREE.Mesh(new THREE.SphereGeometry(0.35, 12, 8),
    new THREE.MeshBasicMaterial({ color: 0xff5a2f, transparent: true, opacity: 0.5, blending: THREE.AdditiveBlending, depthWrite: false }));
  m.add(core, glow);
  m.userData.lastTrail = 0;
  scene.add(m);
  projMeshes.set(id, m);
  return m;
}

// ---------- collision (mirrors arena/physics.go) ----------
const EPS = 1e-4;
function overlaps(x, y, z, fn) {
  const H = P.half, HT = P.height;
  for (const b of level.boxes) {
    if (x - H < b.max.X - EPS && x + H > b.min.X + EPS && y < b.max.Y - EPS && y + HT > b.min.Y + EPS &&
      z - H < b.max.Z - EPS && z + H > b.min.Z + EPS) fn(b);
  }
}
function blocked(x, y, z) {
  let hit = false;
  overlaps(x, y, z, () => { hit = true; });
  return hit;
}
function moveAxis(b, axis, d) {
  const nx = b.pos.x + (axis === 0 ? d : 0), nz = b.pos.z + (axis === 2 ? d : 0);
  if (!blocked(nx, b.pos.y, nz)) { b.pos.x = nx; b.pos.z = nz; return; }
  if (b.onGround) {
    let top = -Infinity;
    overlaps(nx, b.pos.y, nz, (bx) => { top = Math.max(top, bx.max.Y); });
    if (top - b.pos.y <= P.step && !blocked(nx, top, nz)) {
      b.pos.x = nx; b.pos.z = nz; b.pos.y = top;
      return;
    }
  }
  if (axis === 0) b.vel.x = 0; else b.vel.z = 0;
}
function move(b, dt) {
  b.vel.y -= P.gravity * dt;
  const steps = Math.max(1, Math.ceil(b.vel.length() * dt / 0.25));
  const h = dt / steps;
  for (let i = 0; i < steps; i++) {
    moveAxis(b, 0, b.vel.x * h);
    moveAxis(b, 2, b.vel.z * h);
    if (b.vel.y === 0) continue;
    const ny = b.pos.y + b.vel.y * h;
    if (!blocked(b.pos.x, ny, b.pos.z)) { b.pos.y = ny; b.onGround = false; continue; }
    if (b.vel.y < 0) {
      let top = -Infinity;
      overlaps(b.pos.x, ny, b.pos.z, (bx) => { top = Math.max(top, bx.max.Y); });
      b.pos.y = top;
      b.onGround = true;
    } else {
      let bottom = Infinity;
      overlaps(b.pos.x, ny, b.pos.z, (bx) => { bottom = Math.min(bottom, bx.min.Y); });
      b.pos.y = bottom - P.height;
    }
    b.vel.y = 0;
  }
}
function accelerate(v, wx, wz, wishSpeed, accel, dt) {
  const add = wishSpeed - (v.x * wx + v.z * wz);
  if (add <= 0) return;
  const a = Math.min(accel * dt * wishSpeed, add);
  v.x += a * wx; v.z += a * wz;
}
function friction(v, dt) {
  const speed = Math.hypot(v.x, v.z);
  if (speed < 0.01) { v.x = v.z = 0; return; }
  const ns = Math.max(0, speed - Math.max(speed, P.stop) * P.friction * dt);
  v.x *= ns / speed; v.z *= ns / speed;
}
function walk(b, wx, wz, jump, dt) {
  const ev = {};
  const wasGround = b.onGround;
  const fallSpeed = b.vel.y;
  if (b.onGround) {
    if (jump) {
      b.vel.y = P.jump; b.onGround = false; ev.jump = true;
      accelerate(b.vel, wx, wz, Math.min(P.run, P.airCap), P.airAccel, dt);
    } else {
      friction(b.vel, dt);
      accelerate(b.vel, wx, wz, P.run, P.accel, dt);
    }
  } else {
    accelerate(b.vel, wx, wz, P.airCap, P.airAccel * P.run / P.airCap, dt);
  }
  move(b, dt);
  if (b.onGround && !wasGround && fallSpeed < -6) ev.land = true;
  if (b.onGround) {
    for (const p of level.pads) {
      if (Math.abs(b.pos.y - p.pos.Y) < 0.3 && Math.hypot(b.pos.x - p.pos.X, b.pos.z - p.pos.Z) < p.r) {
        b.vel.set(p.vel.X, p.vel.Y, p.vel.Z);
        b.onGround = false;
        b.pos.y += 0.05;
        ev.pad = true;
      }
    }
  }
  return ev;
}

// ray against the level; returns distance
function rayLevel(o, d, maxT) {
  let best = maxT;
  for (const b of level.boxes) {
    const t = rayBox(o, d, b.min.X, b.min.Y, b.min.Z, b.max.X, b.max.Y, b.max.Z);
    if (t !== null && t < best) best = t;
  }
  return best;
}
function rayBox(o, d, x0, y0, z0, x1, y1, z1) {
  let tmin = 0, tmax = Infinity;
  const ax = [[o.x, d.x, x0, x1], [o.y, d.y, y0, y1], [o.z, d.z, z0, z1]];
  for (const [oo, dd, mn, mx] of ax) {
    if (Math.abs(dd) < 1e-12) { if (oo < mn || oo > mx) return null; continue; }
    let t1 = (mn - oo) / dd, t2 = (mx - oo) / dd;
    if (t1 > t2) [t1, t2] = [t2, t1];
    tmin = Math.max(tmin, t1); tmax = Math.min(tmax, t2);
    if (tmin > tmax) return null;
  }
  return tmin;
}
function aimDir(yaw, pitch) {
  const cp = Math.cos(pitch);
  return new THREE.Vector3(-Math.sin(yaw) * cp, Math.sin(pitch), -Math.cos(yaw) * cp);
}

// arcEnd finds where an arc beam from o along d stops: a player or a wall.
function arcEnd(o, d, range, skipId) {
  let best = rayLevel(o, d, range);
  for (const [id, a] of avatars) {
    if (id === skipId || !a.alive || !a.group.visible) continue;
    const p = a.group.position;
    const t = rayBox(o, d, p.x - 0.45, p.y, p.z - 0.45, p.x + 0.45, p.y + 1.85, p.z + 0.45);
    if (t !== null && t < best) best = t;
  }
  return o.clone().addScaledVector(d, best);
}

// ---------- networking ----------
function connect() {
  const url = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + location.pathname.replace(/[^/]*$/, "") + "ws";
  ws = new WebSocket(url);
  $("menu-msg").textContent = "Connecting...";
  $("play").disabled = true;
  ws.onopen = () => ws.send(JSON.stringify({ t: "join", name: settings.name }));
  ws.onmessage = (e) => onMessage(JSON.parse(e.data));
  ws.onclose = () => {
    const was = connected;
    connected = false;
    $("play").disabled = false;
    $("play").textContent = "Reconnect";
    if (was) $("menu-msg").textContent = "Disconnected from the match.";
    else if ($("menu-msg").textContent === "Connecting...") $("menu-msg").textContent = "Couldn't reach the match server.";
    document.exitPointerLock();
    showMenu(true);
    for (const id of [...avatars.keys()]) removeAvatar(id);
  };
}

function send(msg) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(msg)); }

function onMessage(m) {
  switch (m.t) {
    case "welcome":
      connected = true;
      myId = m.id;
      W = m.weapons;
      P = m.phys;
      fragLimit = m.fragLimit;
      $("host-box").hidden = !m.host;
      setBotsSelect(m.bots);
      $("limit").textContent = fragLimit;
      if (!level || level.name !== m.level.name) { level = m.level; buildLevel(); }
      timeOffset = m.time - now();
      snaps.length = 0;
      buildWeaponBar();
      setViewGun(0);
      $("menu-msg").textContent = "";
      $("play").disabled = false;
      $("play").textContent = "Play";
      $("hud").hidden = false;
      if (!locked) requestLock();
      break;
    case "closed":
      $("menu-msg").textContent = m.msg;
      connected = false;
      break;
    case "s": onSnapshot(m); break;
    case "spawn":
      me.pos.set(...m.p); me.vel.set(0, 0, 0); me.onGround = true;
      me.yaw = m.yaw; me.pitch = 0; me.sn = m.sn; me.alive = true; me.w = 0;
      $("death").hidden = true;
      sfx.play("spawn");
      break;
    case "kick": me.vel.x += m.v[0]; me.vel.y += m.v[1]; me.vel.z += m.v[2]; if (m.v[1] > 0.5) me.onGround = false; break;
    case "hurt":
      sfx.play("hurt");
      hurtFlash = Math.min(1, hurtFlash + m.d / 60 + 0.2);
      shake = Math.max(shake, Math.min(0.4, m.d / 150));
      break;
    case "hit":
      sfx.play("hit");
      $("hitmarker").classList.add("on");
      clearTimeout(hitTimer);
      hitTimer = setTimeout(() => $("hitmarker").classList.remove("on"), 90);
      break;
    case "wsel": me.w = m.w; break;
    case "pick": onPickup(m.kind); break;
    case "fx": onFx(m); break;
    case "kill": onKill(m); break;
    case "score": onScores(m); break;
    case "chat": addChat(m.n, m.text); break;
    case "bots": setBotsSelect(m.n); break;
    case "match":
      if (m.k === "over") { sfx.play("over"); }
      if (m.k === "start") { centerMsg("Fight!", 1.5); }
      break;
  }
}
let hitTimer = 0;
let hurtFlash = 0;

function onSnapshot(m) {
  const sample = m.tm - now();
  if (timeOffset === null || Math.abs(sample - timeOffset) > 0.5) timeOffset = sample;
  else timeOffset += (sample - timeOffset) * 0.05;
  snaps.push(m);
  while (snaps.length > 40) snaps.shift();
  const s = m.me;
  me.hp = s.hp; me.ar = s.ar; me.am = s.am; me.has = s.has;
  if (!(me.has & (1 << me.w))) me.w = s.w;
  if (me.alive && !s.alive) me.alive = false;
  lastSnapMe = s;
  if (m.it !== itemState) {
    for (let i = 0; i < m.it.length; i++) {
      if (itemMeshes[i]) {
        const on = m.it[i] === "1";
        itemMeshes[i].mesh.visible = on;
        itemMeshes[i].base.material.opacity = on ? 0.35 : 0.08;
      }
    }
    itemState = m.it;
  }
}

function onFx(m) {
  if (m.k === "boom") { explosion(m.a); sfx.play("boom", m.a, 1.2); return; }
  if (m.k === "item") { sfx.play("respawnItem", m.a, 0.7); return; }
  if (m.k === "spawn") { spawnFx(m.a); if (Math.hypot(m.a[0] - me.pos.x, m.a[2] - me.pos.z) > 1) sfx.play("spawn", m.a, 0.5); return; }
  if (m.k !== "shot") return;
  const mine = m.o === myId;
  let from = m.a;
  if (mine) { const mw = muzzleWorld(); from = [mw.x, mw.y, mw.z]; }
  else {
    const a = avatars.get(m.o);
    if (a && a.gun) { const v = new THREE.Vector3(0, 0, -0.5); a.gun.localToWorld(v); from = [v.x, v.y, v.z]; }
  }
  if (!mine) sfx.play(W[m.w].key, m.a);
  const color = W[m.w].color;
  if (m.w === 0) {
    for (const b of m.b) { beam(from, b, color, 0.012, 0.08); sparks(b, color, 3, 3, 0.25); }
  } else if (m.w === 1) {
    for (const b of m.b) { beam(from, b, color, 0, 0.12); }
    sparks(m.b[0], color, 4, 3, 0.25);
  } else if (m.w === 4) {
    const b = m.b[0];
    beam(from, b, color, 0.06, 0.7);
    beam(from, b, "#ffffff", 0.02, 0.35);
    beam(from, b, color, 0, 0.9, 0.35);
    sparks(b, color, 12, 6, 0.5);
    flash(b, color, 25, 0.3, 8);
  }
  if (!mine) flash(from, color, 12, 0.08, 6);
}

const weaponVerb = ["blasted", "scattered", "rocked", "fried", "lanced"];
function onKill(m) {
  const killer = names.get(m.k), victim = names.get(m.v);
  const vName = victim ? victim.n : "?";
  const li = document.createElement("li");
  const nameSpan = (id, n) => { const s = document.createElement("span"); s.textContent = n; if (id === myId) s.className = "me"; return s; };
  if (m.k < 0 || m.k === m.v) {
    li.append(nameSpan(m.v, vName), document.createTextNode(m.w < 0 ? " fell out of the world" : " blew themself up"));
  } else {
    const w = document.createElement("span"); w.className = "w"; w.textContent = W[m.w] ? W[m.w].name : "";
    li.append(nameSpan(m.k, killer ? killer.n : "?"), w, nameSpan(m.v, vName));
  }
  $("feed").append(li);
  while ($("feed").children.length > 5) $("feed").firstChild.remove();
  setTimeout(() => li.remove(), 5000);

  const a = avatars.get(m.v);
  if (a) { gibs(a.group.position, a.info.h); sfx.play("die", [a.group.position.x, a.group.position.y, a.group.position.z]); a.group.visible = false; a.alive = false; }
  if (m.v === myId) {
    me.alive = false;
    sfx.play("die");
    gibs(me.pos, (names.get(myId) || { h: 0.5 }).h);
    $("death-title").textContent = m.k < 0 || m.k === myId ? "You fragged yourself" : `Fragged by ${killer ? killer.n : "?"}`;
    $("death").hidden = false;
    firing = false;
  } else if (m.k === myId) {
    sfx.play("frag");
    centerMsg(`You fragged ${vName}\n${rankLine(1)}`, 2);
  }
}

function rankLine(extra = 0) {
  const rows = scores.ps;
  const mine = rows.find((r) => r.i === myId);
  if (!mine) return "";
  const f = mine.f + extra;
  const higher = rows.filter((r) => r.i !== myId && r.f > f).length;
  const tied = rows.some((r) => r.i !== myId && r.f === f);
  return `${tied ? "Tied for " : ""}${ordinal(higher + 1)} place with ${f}`;
}
function ordinal(n) { return n + (["th", "st", "nd", "rd"][(n % 100 - 20) % 10] || ["th", "st", "nd", "rd"][n % 100] || "th"); }

let centerTimer = 0;
function centerMsg(text, secs) {
  $("center-msg").textContent = text;
  clearTimeout(centerTimer);
  centerTimer = setTimeout(() => { $("center-msg").textContent = ""; }, secs * 1000);
}

let pickupTimer = 0;
function onPickup(kind) {
  let label = kind, sound = "ammo";
  const wi = W.findIndex((w) => w.key === kind);
  if (wi >= 0) {
    label = W[wi].name; sound = "weapon";
    if (!(me.has & (1 << wi))) me.w = wi; // switch to a new weapon
  } else if (kind.startsWith("ammo_")) {
    const w = W.find((w) => "ammo_" + w.key === kind); label = (w ? w.name : "") + " ammo";
  } else {
    label = { health: "Health +25", mega: "Overcharge Health +100", shard: "Armor shard +5", armor_light: "Light armor +50", armor_heavy: "Heavy armor +100" }[kind];
    sound = kind === "health" ? "health" : kind === "mega" ? "mega" : "armor";
  }
  sfx.play(sound);
  $("pickup-msg").textContent = label;
  clearTimeout(pickupTimer);
  pickupTimer = setTimeout(() => { $("pickup-msg").textContent = ""; }, 1800);
}

function onScores(m) {
  scores = m;
  const seen = new Set();
  for (const r of m.ps) {
    seen.add(r.i);
    const old = names.get(r.i);
    if (!old || old.n !== r.n) {
      names.set(r.i, { n: r.n, h: r.h, b: r.b });
      if (old) removeAvatar(r.i);
    }
  }
  for (const id of [...names.keys()]) if (!seen.has(id)) { names.delete(id); removeAvatar(id); }
  renderScoreboard();
}

function renderScoreboard() {
  const m = scores;
  const rows = m.ps.map((r, i) => {
    const tr = document.createElement("tr");
    if (r.i === myId) tr.className = "me";
    const sw = document.createElement("span");
    sw.className = "swatch";
    sw.style.background = "#" + hueColor(r.h).getHexString();
    const name = document.createElement("td");
    name.append(sw, document.createTextNode(" " + r.n));
    if (r.b) { const b = document.createElement("span"); b.className = "bot"; b.textContent = "BOT"; name.append(b); }
    const td = (t) => { const c = document.createElement("td"); c.textContent = t; return c; };
    tr.append(td(i + 1), name, td(r.f), td(r.d));
    return tr;
  });
  $("sb-rows").replaceChildren(...rows);
  if (m.over) {
    $("sb-title").textContent = m.win ? `${m.win} wins!` : "Match over";
    $("sb-sub").textContent = `Next match in ${m.left} s`;
  } else {
    $("sb-title").textContent = "Scores";
    $("sb-sub").textContent = `First to ${m.limit} frags · ${fmtTime(m.left)} left`;
  }
  $("scoreboard").hidden = !(m.over || (showScores && connected));
  const mine = m.ps.find((r) => r.i === myId);
  const leader = m.ps[0];
  if (mine && leader) {
    $("standing").textContent = leader.i === myId
      ? `You lead · ${mine.f}` + (m.ps[1] ? ` (next ${m.ps[1].f})` : "")
      : `You ${mine.f} · ${leader.n} ${leader.f}`;
  }
  scoreClockBase = { left: m.left, at: now(), over: m.over };
}
let scoreClockBase = { left: 0, at: 0, over: false };
function fmtTime(s) { s = Math.max(0, Math.round(s)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`; }

function addChat(from, text) {
  const li = document.createElement("li");
  if (!from) { li.className = "sys"; li.textContent = text; }
  else { const b = document.createElement("b"); b.textContent = from + ": "; li.append(b, document.createTextNode(text)); }
  $("chatlog").append(li);
  while ($("chatlog").children.length > 8) $("chatlog").firstChild.remove();
  setTimeout(() => li.remove(), 9000);
}

// ---------- HUD ----------
function buildWeaponBar() {
  const items = W.map((w, i) => {
    const li = document.createElement("li");
    li.style.color = w.color;
    const k = document.createElement("i"); k.textContent = i + 1;
    const n = document.createElement("span"); n.textContent = w.name.split(" ").pop();
    li.append(k, n);
    return li;
  });
  $("weapons").replaceChildren(...items);
}
function updateHud() {
  $("hp").textContent = Math.max(0, me.hp);
  $("hp").classList.toggle("low", me.hp <= 25);
  $("ar").textContent = me.ar;
  const w = W[me.w];
  if (w) { $("wname").textContent = w.name; $("ammo").textContent = me.am[me.w]; $("ammo").style.color = w.color; }
  [...$("weapons").children].forEach((li, i) => {
    li.classList.toggle("has", !!(me.has & (1 << i)) && me.am[i] > 0);
    li.classList.toggle("cur", i === me.w);
  });
  let left = scoreClockBase.left - (now() - scoreClockBase.at);
  $("clock").textContent = fmtTime(left);
  $("vignette").style.opacity = Math.min(1, hurtFlash + (me.alive && me.hp <= 25 ? 0.25 + 0.1 * Math.sin(now() * 6) : 0));
}

// ---------- input ----------
function requestLock() {
  sfx.initAudio();
  const p = canvas.requestPointerLock({ unadjustedMovement: true });
  if (p && p.catch) p.catch(() => canvas.requestPointerLock());
}
document.addEventListener("pointerlockchange", () => {
  locked = document.pointerLockElement === canvas;
  if (locked) $("menu-msg").textContent = "";
  if (!locked) { firing = false; keys.clear(); }
  if (!chatting) showMenu(!locked);
});
document.addEventListener("pointerlockerror", () => {
  $("menu-msg").textContent = "Click the button again to capture the mouse.";
});

function showMenu(on) {
  $("menu").hidden = !on;
  if (on) $("play").textContent = connected ? "Resume" : $("play").textContent;
}

canvas.addEventListener("mousedown", (e) => {
  if (!locked) { if (connected) requestLock(); return; }
  if (e.button === 0) {
    if (!me.alive) { send({ t: "respawn" }); return; }
    firing = true;
  }
});
document.addEventListener("mouseup", (e) => { if (e.button === 0) firing = false; });
document.addEventListener("mousemove", (e) => {
  if (!locked) return;
  const k = settings.sens * 0.0011;
  me.yaw -= e.movementX * k;
  me.pitch -= e.movementY * k * (settings.invert ? -1 : 1);
  me.pitch = Math.max(-1.55, Math.min(1.55, me.pitch));
});
document.addEventListener("wheel", (e) => { if (locked) cycleWeapon(e.deltaY > 0 ? 1 : -1); });
function cycleWeapon(dir) {
  for (let i = 1; i <= W.length; i++) {
    const w = (me.w + dir * i + W.length * 2) % W.length;
    if ((me.has & (1 << w)) && me.am[w] > 0) { selectWeapon(w); return; }
  }
}
function selectWeapon(w) {
  if (w === me.w || !(me.has & (1 << w))) return;
  me.w = w;
  me.nextFire = Math.max(me.nextFire, now() + 0.15);
  sfx.play("click");
}

window.addEventListener("keydown", (e) => {
  if (chatting) {
    if (e.code === "Escape") closeChat();
    return;
  }
  if (e.code === "Tab") { e.preventDefault(); showScores = true; renderScoreboard(); return; }
  if (!locked) return;
  if (e.code === "KeyT" || e.code === "Enter") { e.preventDefault(); openChat(); return; }
  if (/^Digit[1-5]$/.test(e.code)) selectWeapon(+e.code.slice(5) - 1);
  if (e.code === "Space") e.preventDefault();
  keys.add(e.code);
});
window.addEventListener("keyup", (e) => {
  keys.delete(e.code);
  if (e.code === "Tab") { showScores = false; renderScoreboard(); }
});
window.addEventListener("blur", () => { keys.clear(); firing = false; });

function openChat() {
  chatting = true;
  keys.clear(); firing = false;
  $("chatform").hidden = false;
  document.exitPointerLock();
  $("chatinput").focus();
}
function closeChat() {
  chatting = false;
  $("chatform").hidden = true;
  $("chatinput").value = "";
  requestLock();
}
$("chatform").addEventListener("submit", (e) => {
  e.preventDefault();
  const t = $("chatinput").value.trim();
  if (t) send({ t: "chat", text: t });
  closeChat();
});

// ---------- menu ----------
function bindRange(id, key, fmt, apply) {
  const el = $(id), out = $(id + "-v");
  el.value = settings[key];
  const upd = () => { settings[key] = +el.value; out.textContent = fmt(settings[key]); apply && apply(); saveSettings(); };
  el.addEventListener("input", upd);
  out.textContent = fmt(settings[key]);
}
bindRange("sens", "sens", (v) => v.toFixed(1));
bindRange("fov", "fov", (v) => v + "°", resize);
bindRange("vol", "vol", (v) => Math.round(v * 100) + "%", () => sfx.setVolume(settings.vol));
sfx.setVolume(settings.vol);
$("invert").checked = settings.invert;
$("invert").addEventListener("change", () => { settings.invert = $("invert").checked; saveSettings(); });
$("fullscreen").addEventListener("click", () => {
  if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen();
});
function setBotsSelect(n) {
  const sel = $("bots");
  if (![...sel.options].some((o) => +o.value === n)) sel.append(new Option(`Fill up to ${n} players`, n));
  sel.value = String(n);
}
$("bots").addEventListener("change", () => send({ t: "bots", n: +$("bots").value }));

$("name").value = settings.name;
$("play").addEventListener("click", () => {
  sfx.initAudio();
  const n = $("name").value.trim().slice(0, 15);
  if (n) settings.name = n;
  saveSettings();
  if (connected) { requestLock(); return; }
  if (!settings.name) { $("menu-msg").textContent = "Type a name first."; $("name").focus(); return; }
  connect();
});
$("name").addEventListener("keydown", (e) => { if (e.key === "Enter") $("play").click(); });

// ---------- main loop ----------
let lastFrame = now();
let lastSend = 0;
let lastStep = 0;
let arcSoundAt = 0;
const tmpV = new THREE.Vector3();

function interpPlayers(rt) {
  if (snaps.length === 0) return;
  let a = snaps[0], b = snaps[snaps.length - 1];
  for (let i = snaps.length - 1; i > 0; i--) {
    if (snaps[i - 1].tm <= rt) { a = snaps[i - 1]; b = snaps[i]; break; }
  }
  const span = Math.max(1e-3, b.tm - a.tm);
  const f = Math.max(0, Math.min(1.2, (rt - a.tm) / span));
  const prev = new Map(a.ps.map((p) => [p.i, p]));
  const present = new Set();
  for (const pb of b.ps) {
    if (pb.i === myId) continue;
    present.add(pb.i);
    const pa = prev.get(pb.i) || pb;
    const av = avatar(pb.i);
    const alive = pb.a && pa.a;
    if (alive && !av.alive) { av.group.visible = true; }
    av.alive = alive;
    av.group.visible = alive;
    if (!alive) { if (av.beam) av.beam.visible = false; continue; }
    const jump = Math.hypot(pb.p[0] - pa.p[0], pb.p[2] - pa.p[2]) > 6; // teleport
    const t = jump ? 1 : f;
    av.group.position.set(pa.p[0] + (pb.p[0] - pa.p[0]) * t, pa.p[1] + (pb.p[1] - pa.p[1]) * t, pa.p[2] + (pb.p[2] - pa.p[2]) * t);
    let dy = pb.y - pa.y;
    if (dy > Math.PI) dy -= 2 * Math.PI;
    if (dy < -Math.PI) dy += 2 * Math.PI;
    av.group.rotation.y = pa.y + dy * t;
    av.arm.rotation.x = pa.x + (pb.x - pa.x) * t;
    if (av.gunIdx !== pb.w) {
      if (av.gun) av.arm.remove(av.gun);
      av.gun = makeGun(pb.w);
      av.gun.traverse((o) => { if (o.isMesh) o.castShadow = true; });
      av.arm.add(av.gun);
      av.gunIdx = pb.w;
    }
    av.firing = pb.f && pb.w === 3;
  }
  for (const id of [...avatars.keys()]) if (!present.has(id)) removeAvatar(id);
}

function animateAvatars(dt, t) {
  for (const [, av] of avatars) {
    if (!av.alive) continue;
    const p = av.group.position;
    const speed = Math.hypot(p.x - av.last.x, p.z - av.last.z) / Math.max(dt, 1e-3);
    av.last.copy(p);
    av.walk += dt * Math.min(speed, 12) * 1.6;
    const swing = Math.min(speed / 8, 1) * 0.7;
    av.legs[0].rotation.x = Math.sin(av.walk) * swing;
    av.legs[1].rotation.x = -Math.sin(av.walk) * swing;
    av.label.material.opacity = 1;
    if (av.firing) {
      const o = new THREE.Vector3(0, 0, -0.45);
      av.gun.localToWorld(o);
      const d = aimDir(av.group.rotation.y, av.arm.rotation.x);
      const end = arcEnd(o, d, W[3].range, -1);
      if (av.beam) scene.remove(av.beam);
      av.beam = beam([o.x, o.y, o.z], [end.x, end.y, end.z], W[3].color, 0, 0.06, 0.5);
      if (t > (av.arcSound || 0)) { sfx.play("arc", [p.x, p.y, p.z], 0.6); av.arcSound = t + 0.1; }
    }
  }
}

function localFire(t) {
  const w = W[me.w];
  if (!w || !firing || !me.alive || t < me.nextFire || me.am[me.w] <= 0 || scores.over) return;
  me.nextFire = t + w.refire;
  recoil = Math.min(1, recoil + (me.w === 4 ? 1 : me.w === 1 || me.w === 2 ? 0.7 : me.w === 3 ? 0.08 : 0.25));
  muzzle.material.color.set(w.color);
  muzzle.visible = true;
  muzzleUntil = t + 0.05;
  if (me.w === 3) {
    const o = muzzleWorld();
    const d = aimDir(me.yaw, me.pitch);
    const eye = new THREE.Vector3(me.pos.x, me.pos.y + P.eye, me.pos.z);
    const end = arcEnd(eye, d, w.range, myId);
    beam([o.x, o.y, o.z], [end.x, end.y, end.z], w.color, 0, 0.06, 0.45);
    if (t > arcSoundAt) { sfx.play("arc"); arcSoundAt = t + 0.1; }
  } else {
    sfx.play(w.key);
  }
}

function frame() {
  requestAnimationFrame(frame);
  const t = now();
  const dt = Math.min(0.05, t - lastFrame);
  lastFrame = t;
  if (level && P) {
    if (connected && me.alive && !chatting) {
      let fx = 0, fz = 0;
      const fwd = (keys.has("KeyW") || keys.has("ArrowUp") ? 1 : 0) - (keys.has("KeyS") || keys.has("ArrowDown") ? 1 : 0);
      const side = (keys.has("KeyD") || keys.has("ArrowRight") ? 1 : 0) - (keys.has("KeyA") || keys.has("ArrowLeft") ? 1 : 0);
      fx = -Math.sin(me.yaw) * fwd + Math.cos(me.yaw) * side;
      fz = -Math.cos(me.yaw) * fwd - Math.sin(me.yaw) * side;
      const l = Math.hypot(fx, fz);
      if (l > 0) { fx /= l; fz /= l; }
      const ev = walk(me, fx, fz, keys.has("Space"), dt);
      if (ev.jump) sfx.play("jump");
      if (ev.pad) sfx.play("pad");
      if (ev.land) sfx.play("land");
      if (me.pos.y < -15) me.pos.y = -15;
      localFire(t);
    } else if (connected && !me.alive) {
      // drift down after dying
      me.vel.x *= 0.95; me.vel.z *= 0.95;
    }
    if (connected && t - lastSend > 1 / 30) {
      lastSend = t;
      send({
        t: "in", p: [me.pos.x, me.pos.y, me.pos.z], v: [me.vel.x, me.vel.y, me.vel.z],
        yaw: me.yaw, pitch: me.pitch, g: me.onGround, w: me.w, f: firing && me.alive, vt: serverNow() - INTERP, sn: me.sn,
      });
    }
    const rt = serverNow() - INTERP;
    interpPlayers(rt);
    animateAvatars(dt, t);

    // projectiles: extrapolate from the newest snapshot
    const last = snaps[snaps.length - 1];
    const live = new Set();
    if (last) {
      const ahead = Math.min(0.1, serverNow() - last.tm);
      for (const pr of last.pr) {
        live.add(pr.i);
        const m = projMesh(pr.i);
        m.position.set(pr.p[0] + pr.v[0] * ahead, pr.p[1] + pr.v[1] * ahead, pr.p[2] + pr.v[2] * ahead);
        if (t - m.userData.lastTrail > 0.02) {
          m.userData.lastTrail = t;
          const puff = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color: 0xffa060, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
          puff.position.copy(m.position);
          addEffect(puff, 0.4, (tt) => { puff.scale.setScalar(1 + tt * 4); puff.material.opacity = (1 - tt) * 0.6; puff.material.color.setHSL(0.07, 0.8, 0.6 - tt * 0.5); });
        }
      }
    }
    for (const [id, m] of projMeshes) if (!live.has(id)) { scene.remove(m); projMeshes.delete(id); }

    // items and pads
    itemMeshes.forEach((im) => {
      if (!im || !im.mesh.visible) return;
      im.mesh.userData.inner.rotation.y = t * 1.5 + im.phase;
      im.mesh.userData.inner.position.y = (im.mesh.userData.baseY ??= im.mesh.userData.inner.position.y) + Math.sin(t * 2 + im.phase) * 0.12;
    });
    padFx.forEach((rings) => rings.forEach((r, i) => {
      const k = (t * 0.8 + i / 3) % 1;
      r.position.y = k * 1.6;
      r.scale.setScalar(1 - k * 0.4);
      r.material.opacity = (1 - k) * 0.8;
    }));
  }

  // effects
  for (let i = effects.length - 1; i >= 0; i--) {
    const e = effects[i];
    const age = t - e.born;
    const k = age / e.life;
    if (k >= 1) { scene.remove(e.obj); e.obj.geometry !== sparkGeo && e.obj.geometry && e.obj.geometry.dispose(); effects.splice(i, 1); continue; }
    e.update && e.update(k, age);
  }
  for (const f of flashes) {
    const left = f.until - t;
    f.light.intensity = left > 0 ? f.peak * (left / f.dur) : 0;
  }

  // camera
  const eyeY = me.alive ? P ? P.eye : 1.6 : 0.4;
  camera.position.set(me.pos.x, me.pos.y + eyeY, me.pos.z);
  shake *= Math.pow(0.02, dt);
  hurtFlash *= Math.pow(0.1, dt);
  camera.rotation.set(me.pitch + (Math.random() - 0.5) * shake * 0.1, me.yaw + (Math.random() - 0.5) * shake * 0.1, me.alive ? 0 : 0.4);
  sfx.setListener(camera.position.x, camera.position.y, camera.position.z, me.yaw);

  // view model
  setViewGun(me.w);
  viewModel.visible = me.alive;
  const speed = Math.hypot(me.vel.x, me.vel.z);
  if (me.onGround) bob += dt * speed * 1.2;
  recoil *= Math.pow(0.002, dt);
  const sway = me.onGround ? Math.min(speed / 8, 1) : 0.2;
  viewModel.position.set(0.26 + Math.cos(bob) * 0.012 * sway, -0.26 + Math.abs(Math.sin(bob)) * 0.015 * sway - recoil * 0.02, -0.55 + recoil * 0.08);
  viewModel.rotation.set(recoil * 0.15, 0, 0);
  muzzle.position.set(0.26, -0.23, -1.15);
  if (t > muzzleUntil) muzzle.visible = false;

  if (connected) updateHud();
  renderer.render(scene, camera);
}

// show the arena behind the menu before connecting
me.pos.set(0, 9, 26);
me.pitch = -0.3;
fetch("level.json").then((r) => r.json()).then((d) => {
  if (level) return;
  W = d.weapons; P = d.phys; level = d.level;
  buildLevel();
}).catch(() => {});
// handles for automated tests
window.__overcharge = { me, camera, avatars, fire: (on) => { firing = on; } };
frame();
showMenu(true);
if (settings.name && qs.get("name")) {
  $("menu-msg").textContent = "Click Play to join the match.";
}
