// Overcharge browser client: draws the arena with three.js, moves the local
// players with the same rules as the server, and talks to the match server
// over a WebSocket (one per player on this PC). The server decides hits,
// damage, pickups and frags. Up to four players on one PC share the screen,
// each tied to their own device: keyboard and mouse, or a controller.
import * as THREE from "./lib/three.module.js";
import * as sfx from "./audio.js";
import { BODY_NAMES, HAT_NAMES, LOOK_HUES, buildBody, addHat } from "./looks.js";

const $ = (id) => document.getElementById(id);

// ---------- settings ----------
const settings = Object.assign(
  { sens: 2.2, padSens: 1, fov: 100, vol: 0.6, invert: false, padInvert: false, name: "" },
  JSON.parse(localStorage.getItem("overcharge") || "{}"),
);
const qs = new URLSearchParams(location.search);
if (qs.get("name")) settings.name = qs.get("name").slice(0, 15);
function saveSettings() { localStorage.setItem("overcharge", JSON.stringify(settings)); }

// ---------- game state ----------
let level = null;
let W = [];         // weapon table from the server
let gunLadder = []; // Gun Game's weapon order from the server
let P = null;       // physics constants from the server
let fragLimit = 20;
let timeOffset = null; // server time minus local time, seconds
const snaps = [];   // recent snapshots, oldest first
const INTERP = 0.06; // draw other players this far in the past
let scores = { ps: [], left: 0, over: false, win: "" };
let names = new Map(); // id -> {n, h, b}
let itemState = "";
let leaderId = 0;   // player leading the match (wears the crown), 0 for none
let rules = null;   // the host's match settings
let isHost = false;
let ended = false;  // the host ended the game

// weapon slots added in v2.10.7 (the server's table has them in this order)
const SMG = 9, BOW = 10, BAZOOKA = 11, PAINT = 12, ICE = 13, LASER = 14;
// the keys that pick each weapon, in slot order, and how the HUD shows them
const WEAPON_KEYS = ["Digit1", "Digit2", "Digit3", "Digit4", "Digit5", "Digit6", "Digit7", "Digit8", "Digit9",
  "KeyZ", "KeyX", "KeyC", "KeyV", "KeyB", "KeyG"];

const keys = new Set();
let locked = false;
let chatting = false;
let showScores = false;
let menuOpen = true;

const now = () => performance.now() / 1000;
const serverNow = () => now() + (timeOffset || 0);

// ---------- renderer ----------
const canvas = $("view");
const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, powerPreference: "high-performance" });
renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));
renderer.shadowMap.enabled = true;
renderer.shadowMap.autoUpdate = false; // drawn once per frame, not once per player
renderer.shadowMap.type = THREE.PCFShadowMap;
renderer.toneMapping = THREE.ACESFilmicToneMapping;
renderer.toneMappingExposure = 1.15;
const scene = new THREE.Scene();
scene.background = new THREE.Color(0x070b14);
scene.fog = new THREE.Fog(0x070b14, 60, 190);

// ---------- local players ----------
// Each player on this PC has a camera, a weapon view, a HUD and a socket.
// dev is "kbm" (keyboard and mouse), "pad" (a controller) or "any" (one
// player alone, who can use either).
function parseLocals() {
  try {
    const list = JSON.parse(qs.get("locals") || "[]");
    if (Array.isArray(list) && list.length) {
      return list.slice(0, 4).map((l) => ({
        name: String(l.n || "Player").slice(0, 15),
        dev: l.d === "pad" ? "pad" : "kbm",
        pad: Number.isInteger(l.p) ? l.p : -1,
        padId: String(l.id || ""),
      }));
    }
  } catch (_) { /* fall back to one player */ }
  return [{ name: settings.name, dev: "any", pad: -1, padId: "" }];
}

const locals = parseLocals().map((d, i) => makeLocal(i, d));
const split = locals.length > 1;
const kbmLocal = locals.find((L) => L.dev === "kbm" || L.dev === "any") || null;
document.body.classList.toggle("split", split);

function makeLocal(i, d) {
  const camera = new THREE.PerspectiveCamera(90, 1, 0.05, 500);
  camera.rotation.order = "YXZ";
  scene.add(camera);
  const viewModel = new THREE.Group();
  viewModel.scale.setScalar(0.8);
  camera.add(viewModel);
  const muzzle = new THREE.Mesh(new THREE.SphereGeometry(0.05, 8, 6),
    new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  muzzle.visible = false;
  camera.add(muzzle);
  const hud = $("hud-tpl").content.firstElementChild.cloneNode(true);
  $("huds").append(hud);
  return {
    idx: i, name: d.name, dev: d.dev, pad: d.pad, padId: d.padId,
    ws: null, connected: false, id: 0,
    me: {
      pos: new THREE.Vector3(0, 9, 26), vel: new THREE.Vector3(), onGround: false,
      yaw: 0, pitch: -0.3, alive: false, sn: 0, w: 0,
      hp: 100, ar: 0, am: [0, 0, 0, 0, 0], has: 1,
      nextFire: 0, stepped: 0,
    },
    camera, viewModel, viewGunIdx: -1, muzzle, muzzleUntil: 0, recoil: 0, bob: 0, viewOff: 0,
    firing: false, padFire: false, padPrev: [], jumpPress: false, hurtFlash: 0, shake: 0, lastSend: 0,
    hud, rect: { x: 0, y: 0, w: 1, h: 1 }, timers: {}, kbmIdle: false,
  };
}

// h finds an element in a player's HUD.
function h(L, cls) { return L.hud.querySelector("." + cls); }

function anyConnected() { return locals.some((L) => L.connected); }
function primary() { return locals.find((L) => L.connected) || locals[0]; }
function localById(id) { return locals.find((L) => L.connected && L.id === id); }

// layout splits the window: one player full screen, two top and bottom,
// three or four in quarters.
function layout(n, w, h) {
  if (n === 1) return [{ x: 0, y: 0, w, h }];
  if (n === 2) return [{ x: 0, y: 0, w, h: h / 2 }, { x: 0, y: h / 2, w, h: h / 2 }];
  const hw = w / 2, hh = h / 2;
  return [{ x: 0, y: 0, w: hw, h: hh }, { x: hw, y: 0, w: hw, h: hh }, { x: 0, y: hh, w: hw, h: hh }, { x: hw, y: hh, w: hw, h: hh }];
}

function resize() {
  const w = window.innerWidth, hgt = window.innerHeight;
  renderer.setSize(w, hgt, false);
  const rects = layout(locals.length, w, hgt);
  locals.forEach((L, i) => {
    const r = rects[i];
    L.rect = r;
    Object.assign(L.hud.style, { left: r.x + "px", top: r.y + "px", width: r.w + "px", height: r.h + "px" });
    L.hud.classList.toggle("small", split);
    L.camera.aspect = r.w / r.h;
    // settings.fov is horizontal, which feels the same on any screen shape;
    // very wide split views are held to a sensible vertical view
    const hf = THREE.MathUtils.degToRad(settings.fov);
    let vf = 2 * Math.atan(Math.tan(hf / 2) / L.camera.aspect);
    vf = Math.max(vf, THREE.MathUtils.degToRad(split ? 50 : 30));
    L.baseFov = THREE.MathUtils.radToDeg(vf);
    L.camera.fov = L.baseFov;
    L.zoom = 0;
    L.camera.updateProjectionMatrix();
  });
}
window.addEventListener("resize", resize);
resize();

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
  t.magFilter = THREE.NearestFilter; // chunky texels up close
  t.anisotropy = 4;
  return t;
}
// grime splotches, scratches and per-pixel noise: the gritty part
function grime(g, s, base, seed, amount = 1) {
  const rnd = seeded(seed);
  g.fillStyle = base; g.fillRect(0, 0, s, s);
  for (let i = 0; i < s * s / 4; i++) {
    const v = rnd();
    g.fillStyle = v < 0.5 ? `rgba(0,0,0,${(0.5 - v) * 0.35 * amount})` : `rgba(255,255,255,${(v - 0.5) * 0.12 * amount})`;
    g.fillRect(Math.floor(rnd() * s), Math.floor(rnd() * s), 1, 1);
  }
  for (let i = 0; i < 10; i++) {
    const x = rnd() * s, y = rnd() * s, r = 4 + rnd() * s / 5;
    const gr = g.createRadialGradient(x, y, 0, x, y, r);
    gr.addColorStop(0, `rgba(30,18,8,${0.35 * amount})`); gr.addColorStop(1, "rgba(30,18,8,0)");
    g.fillStyle = gr; g.fillRect(x - r, y - r, r * 2, r * 2);
  }
  for (let i = 0; i < 6; i++) {
    g.strokeStyle = `rgba(255,255,255,${0.07 * amount})`; g.lineWidth = 1;
    g.beginPath(); const x = rnd() * s, y = rnd() * s; g.moveTo(x, y); g.lineTo(x + (rnd() - 0.5) * s / 3, y + (rnd() - 0.5) * s / 3); g.stroke();
  }
}
function rivets(g, pts, col) { g.fillStyle = col; for (const [x, y] of pts) g.fillRect(x - 1, y - 1, 3, 3); }
function panel(g, x, y, w, h, light, dark) {
  g.fillStyle = dark; g.fillRect(x, y + h - 2, w, 2); g.fillRect(x + w - 2, y, 2, h);
  g.fillStyle = light; g.fillRect(x, y, w, 1); g.fillRect(x, y, 1, h);
}
function texSet(p, seed) {
  return {
    floor: canvasTex(128, (g, s) => {
      grime(g, s, p.floor, seed + 1);
      for (let y = 0; y < s; y += 32) for (let x = 0; x < s; x += 32) panel(g, x, y, 32, 32, p.light, p.dark);
      g.fillStyle = p.dark; g.fillRect(s / 2 - 10, s / 2 - 10, 20, 20);
      for (let i = 0; i < 4; i++) { g.fillStyle = p.light; g.fillRect(s / 2 - 8, s / 2 - 7 + i * 4, 16, 1); }
    }),
    wall: canvasTex(128, (g, s) => {
      grime(g, s, p.wall, seed + 2, 1.3);
      for (let y = 0; y < s; y += 16) { const off = (y / 16) % 2 ? 16 : 0; for (let x = -off; x < s; x += 32) panel(g, x, y, 32, 16, p.light, p.dark); }
      g.fillStyle = p.accent; g.fillRect(0, s - 10, s, 3);
    }),
    metal: canvasTex(128, (g, s) => {
      grime(g, s, p.metal, seed + 3);
      panel(g, 2, 2, s / 2 - 4, s / 2 - 4, p.light, p.dark); panel(g, s / 2 + 2, s / 2 + 2, s / 2 - 4, s / 2 - 4, p.light, p.dark);
      panel(g, s / 2 + 2, 2, s / 2 - 4, s / 2 - 4, p.light, p.dark); panel(g, 2, s / 2 + 2, s / 2 - 4, s / 2 - 4, p.light, p.dark);
      rivets(g, [[8, 8], [s - 8, 8], [8, s - 8], [s - 8, s - 8], [s / 2, 8], [s / 2, s - 8], [8, s / 2], [s - 8, s / 2]], p.light);
    }),
    step: canvasTex(64, (g, s) => {
      grime(g, s, p.metal, seed + 4);
      for (let x = -s; x < s * 2; x += 16) {
        g.fillStyle = p.hazard; g.beginPath();
        g.moveTo(x, 0); g.lineTo(x + 8, 0); g.lineTo(x + 18, 10); g.lineTo(x + 10, 10); g.fill();
      }
      g.fillStyle = p.dark; g.fillRect(0, 10, s, 2);
    }),
    hull: canvasTex(128, (g, s) => {
      grime(g, s, p.hull, seed + 5, 1.5);
      for (let y = 0; y < s; y += 64) for (let x = 0; x < s; x += 64) panel(g, x, y, 64, 64, p.light, p.dark);
      rivets(g, [[16, 32], [48, 32], [80, 32], [112, 32], [16, 96], [48, 96], [80, 96], [112, 96]], p.dark);
    }),
  };
}
const tex = {
  foundry: texSet({ floor: "#4a3a2c", wall: "#5a4232", metal: "#5c5450", hull: "#3a302a", light: "rgba(255,220,180,.18)", dark: "rgba(0,0,0,.55)", accent: "rgba(255,120,40,.5)", hazard: "#c08a20" }, 100),
  space: texSet({ floor: "#3a3e46", wall: "#40444e", metal: "#50545c", hull: "#2c2e34", light: "rgba(200,220,255,.16)", dark: "rgba(0,0,0,.6)", accent: "rgba(80,180,255,.45)", hazard: "#c8a028" }, 200),
  desert: texSet({ floor: "#a8865a", wall: "#8a5a3a", metal: "#7a5a44", hull: "#6a4a34", light: "rgba(255,230,190,.2)", dark: "rgba(40,20,5,.5)", accent: "rgba(200,90,30,.55)", hazard: "#d8a030" }, 300),
  rooftop: texSet({ floor: "#5a5a5c", wall: "#6a6660", metal: "#56585e", hull: "#3a3c44", light: "rgba(255,255,255,.14)", dark: "rgba(0,0,0,.55)", accent: "rgba(255,170,60,.45)", hazard: "#e0b030" }, 400),
  terminal: texSet({ floor: "#b8b4aa", wall: "#9aa4ae", metal: "#6a7480", hull: "#4a525c", light: "rgba(255,255,255,.3)", dark: "rgba(0,0,0,.25)", accent: "rgba(60,140,220,.6)", hazard: "#e8c040" }, 500),
  // Backrooms: damp beige carpet, mono-yellow wallpaper with its faint
  // pattern, and sickly olive-brown trim
  backrooms: {
    ...texSet({ floor: "#9a8654", wall: "#b8a45c", metal: "#7d7448", hull: "#5e5230", light: "rgba(255,240,190,.14)", dark: "rgba(60,45,10,.4)", accent: "rgba(120,95,30,.5)", hazard: "#a89050" }, 700),
    floor: canvasTex(128, (g, s) => {
      grime(g, s, "#9a8654", 701, 1.1);
      const rnd = seeded(702);
      for (let i = 0; i < 900; i++) { // carpet pile
        g.fillStyle = rnd() < 0.5 ? "rgba(60,45,15,.25)" : "rgba(230,210,150,.18)";
        g.fillRect(Math.floor(rnd() * s), Math.floor(rnd() * s), 1, 1);
      }
      for (const [x, y, r] of [[30, 40, 22], [95, 100, 18]]) { // damp stains
        const gr = g.createRadialGradient(x, y, 2, x, y, r);
        gr.addColorStop(0, "rgba(70,55,20,.45)"); gr.addColorStop(1, "rgba(70,55,20,0)");
        g.fillStyle = gr; g.fillRect(x - r, y - r, r * 2, r * 2);
      }
    }),
    wall: canvasTex(128, (g, s) => {
      grime(g, s, "#c2ad62", 703, 0.7);
      for (let y = 0; y < s; y += 16) for (let x = (y / 16) % 2 ? 8 : 0; x < s; x += 16) { // wallpaper motif
        g.fillStyle = "rgba(120,95,35,.35)";
        g.fillRect(x + 6, y + 3, 4, 10); g.fillRect(x + 3, y + 6, 10, 4);
        g.fillStyle = "rgba(255,240,180,.25)"; g.fillRect(x + 7, y + 7, 2, 2);
      }
      g.fillStyle = "rgba(90,70,25,.35)"; g.fillRect(0, s - 6, s, 6); // scuffed bottom
    }),
  },
  // Test Chamber: clean white panels with grey seams, dark grey deck plates
  aperture: {
    ...texSet({ floor: "#d8dade", wall: "#e4e6e8", metal: "#4a4e55", hull: "#3a3e45", light: "rgba(255,255,255,.5)", dark: "rgba(0,0,0,.18)", accent: "rgba(40,150,255,.6)", hazard: "#f08a20" }, 800),
    floor: canvasTex(128, (g, s) => {
      grime(g, s, "#d6d8dc", 801, 0.35);
      for (let y = 0; y < s; y += 32) for (let x = 0; x < s; x += 32) panel(g, x, y, 32, 32, "rgba(255,255,255,.7)", "rgba(90,95,105,.45)");
    }),
    wall: canvasTex(128, (g, s) => {
      grime(g, s, "#e6e8ea", 802, 0.25);
      for (let y = 0; y < s; y += 64) for (let x = 0; x < s; x += 64) {
        panel(g, x, y, 64, 64, "rgba(255,255,255,.9)", "rgba(110,115,125,.5)");
        g.fillStyle = "rgba(120,125,135,.35)"; g.fillRect(x + 28, y + 28, 8, 8);
      }
    }),
    metal: canvasTex(128, (g, s) => {
      grime(g, s, "#4a4e55", 803, 0.6);
      for (let y = 0; y < s; y += 16) for (let x = 0; x < s; x += 16) panel(g, x, y, 16, 16, "rgba(255,255,255,.16)", "rgba(0,0,0,.45)");
    }),
  },
};
// extra surfaces some arenas use, drawn the same way for every theme
const extraTex = {
  crate: canvasTex(64, (g, s) => {
    grime(g, s, "#7a3a26", 601, 1.2);
    for (let x = 0; x < s; x += 8) { g.fillStyle = "rgba(0,0,0,.35)"; g.fillRect(x, 0, 2, s); g.fillStyle = "rgba(255,200,160,.12)"; g.fillRect(x + 3, 0, 1, s); }
  }),
  pipe: canvasTex(64, (g, s) => {
    grime(g, s, "#8a4a22", 602, 1.6);
    for (let y = 0; y < s; y += 32) { g.fillStyle = "rgba(0,0,0,.45)"; g.fillRect(0, y, s, 4); }
  }),
  facade: canvasTex(128, (g, s) => {
    grime(g, s, "#2c3038", 603, 0.8);
    for (let y = 4; y < s; y += 16) for (let x = 4; x < s; x += 16) {
      g.fillStyle = (x * 7 + y * 13) % 5 === 0 ? "#e8c070" : "#141a24"; g.fillRect(x, y, 9, 10);
    }
  }),
  ceiling: canvasTex(64, (g, s) => {
    grime(g, s, "#d8d8d4", 604, 0.4);
    g.fillStyle = "rgba(0,0,0,.2)"; g.fillRect(0, 0, s, 2); g.fillRect(0, 0, 2, s);
    g.fillStyle = "#fffbe8"; g.fillRect(16, 28, 32, 8);
  }),
  seat: canvasTex(32, (g, s) => { grime(g, s, "#2a4a8a", 605, 0.8); g.fillStyle = "rgba(0,0,0,.3)"; for (let x = 0; x < s; x += 8) g.fillRect(x, 0, 1, s); }),
  // Backrooms drop ceiling: yellowed tiles with a bright fluorescent panel
  dropCeiling: canvasTex(64, (g, s) => {
    grime(g, s, "#cfc28a", 606, 0.6);
    g.fillStyle = "rgba(80,65,20,.45)"; g.fillRect(0, 0, s, 2); g.fillRect(0, 0, 2, s);
    g.fillStyle = "#fffde0"; g.fillRect(8, 22, 48, 20);
    g.fillStyle = "#ffffff"; g.fillRect(10, 25, 44, 14);
  }),
  // Test Chamber ceiling: white panels with a light strip
  labCeiling: canvasTex(64, (g, s) => {
    grime(g, s, "#e2e4e7", 607, 0.2);
    g.fillStyle = "rgba(120,125,135,.4)"; g.fillRect(0, 0, s, 2); g.fillRect(0, 0, 2, s);
    g.fillStyle = "#ffffff"; g.fillRect(6, 28, 52, 8);
  }),
};
const mats = {
  floor: new THREE.MeshStandardMaterial({ map: tex.foundry.floor, roughness: 0.9, metalness: 0.15 }),
  wall: new THREE.MeshStandardMaterial({ map: tex.foundry.wall, roughness: 0.95, metalness: 0.1 }),
  metal: new THREE.MeshStandardMaterial({ map: tex.foundry.metal, roughness: 0.7, metalness: 0.4 }),
  step: new THREE.MeshStandardMaterial({ map: tex.foundry.step, roughness: 0.7, metalness: 0.3 }),
  hull: new THREE.MeshStandardMaterial({ map: tex.foundry.hull, roughness: 0.9, metalness: 0.3 }),
  trim: new THREE.MeshStandardMaterial({ color: 0x331a05, emissive: 0xff8a2a, emissiveIntensity: 1.4 }),
  glow: new THREE.MeshStandardMaterial({ color: 0x062430, emissive: 0x4fd8ff, emissiveIntensity: 1.6 }),
  crate: new THREE.MeshStandardMaterial({ map: extraTex.crate, roughness: 0.8, metalness: 0.4 }),
  pipe: new THREE.MeshStandardMaterial({ map: extraTex.pipe, roughness: 0.7, metalness: 0.5 }),
  facade: new THREE.MeshStandardMaterial({ map: extraTex.facade, roughness: 0.6, metalness: 0.3, emissive: 0xffffff, emissiveMap: extraTex.facade, emissiveIntensity: 0.35 }),
  ceiling: new THREE.MeshStandardMaterial({ map: extraTex.ceiling, roughness: 0.9, emissive: 0xffffff, emissiveMap: extraTex.ceiling, emissiveIntensity: 0.25 }),
  glass: new THREE.MeshStandardMaterial({ color: 0x9fd8ff, roughness: 0.1, metalness: 0.2, transparent: true, opacity: 0.35 }),
  seat: new THREE.MeshStandardMaterial({ map: extraTex.seat, roughness: 0.6 }),
  blue: new THREE.MeshStandardMaterial({ color: 0x021a33, emissive: 0x1e90ff, emissiveIntensity: 1.6 }),
  orange: new THREE.MeshStandardMaterial({ color: 0x331603, emissive: 0xff8a1e, emissiveIntensity: 1.6 }),
};
// ceilings and crates drawn differently on some themes
const themeCeiling = { backrooms: extraTex.dropCeiling, aperture: extraTex.labCeiling };
const defaultCeiling = extraTex.ceiling;
const themeCrate = {
  backrooms: canvasTex(64, (g, s) => { // beige office desks and cabinets
    grime(g, s, "#a08a5a", 608, 0.8);
    g.fillStyle = "rgba(60,45,15,.4)"; g.fillRect(0, 10, s, 2); g.fillRect(0, 40, s, 2);
  }),
  aperture: canvasTex(64, (g, s) => { // white weighted storage cubes with a pink heart
    grime(g, s, "#dcdde0", 609, 0.3);
    panel(g, 4, 4, s - 8, s - 8, "rgba(255,255,255,.9)", "rgba(90,95,105,.5)");
    g.fillStyle = "#e0607a"; g.fillRect(28, 26, 8, 8); g.fillRect(26, 28, 12, 4);
  }),
};
const defaultCrate = extraTex.crate;
const texScale = { floor: 4, wall: 4, metal: 3, step: 1, hull: 5, crate: 2.5, pipe: 2, facade: 8, ceiling: 4, seat: 1 };

// ---------- look ----------
// Each arena has a theme: lights, sky and wall textures. Textures are small
// and drawn with nearest-pixel filtering, for a chunky 90s arena look.
const hemi = new THREE.HemisphereLight(0xa8c8ff, 0x302820, 1.6);
const ambient = new THREE.AmbientLight(0x404858, 1.0);
scene.add(hemi, ambient);
const sun = new THREE.DirectionalLight(0xfff1dd, 2.6);
sun.position.set(18, 40, 12);
sun.castShadow = true;
sun.shadow.mapSize.set(2048, 2048);
Object.assign(sun.shadow.camera, { left: -80, right: 80, top: 80, bottom: -80, near: 1, far: 200 });
sun.shadow.bias = -0.0005;
scene.add(sun, sun.target);

const skyGroup = new THREE.Group();
scene.add(skyGroup);
const farSky = new THREE.Group(); // the parts of the sky too far off to ever get closer to
const spinners = []; // drifting rocks around the space arena

// a seeded random, so every PC draws the same sky and rocks
function seeded(seed) {
  let s = seed >>> 0;
  return () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; };
}

function skyTexture(theme) {
  const c = document.createElement("canvas");
  c.width = 2048; c.height = 1024;
  const g = c.getContext("2d");
  const rnd = seeded(theme === "space" ? 7 : 3);
  if (theme === "desert" || theme === "rooftop" || theme === "terminal" || theme === "backrooms" || theme === "aperture") {
    const stops = {
      desert: [["#5a8ac8", 0], ["#a8c0d8", 0.38], ["#f0c890", 0.5], ["#c89060", 0.52], ["#806048", 1]],
      rooftop: [["#140c24", 0], ["#4a2448", 0.3], ["#e86a40", 0.48], ["#ffb070", 0.5], ["#1a1420", 0.52], ["#0a0810", 1]],
      terminal: [["#dce4ec", 0], ["#c8d0d8", 1]],
      backrooms: [["#3a3418", 0], ["#5a5028", 1]],
      aperture: [["#eef1f4", 0], ["#d0d6dc", 1]],
    }[theme];
    const grad = g.createLinearGradient(0, 0, 0, 1024);
    for (const [c, at] of stops) grad.addColorStop(at, c);
    g.fillStyle = grad; g.fillRect(0, 0, 2048, 1024);
    if (theme === "rooftop") for (let i = 0; i < 400; i++) { g.fillStyle = `rgba(255,240,220,${rnd() * 0.5})`; g.fillRect(rnd() * 2048, rnd() * 300, 1, 1); }
  } else if (theme === "space") {
    g.fillStyle = "#010106"; g.fillRect(0, 0, 2048, 1024);
    // nebula clouds
    const blobs = [["#5a1a6e", 0.5], ["#1a3a8a", 0.45], ["#8a2a3a", 0.35], ["#1a6a7a", 0.3]];
    for (let i = 0; i < 26; i++) {
      const [col, a] = blobs[i % blobs.length];
      const x = 300 + rnd() * 1100 + (i % 2) * 300, y = 250 + rnd() * 450, r = 90 + rnd() * 260;
      const gr = g.createRadialGradient(x, y, 0, x, y, r);
      gr.addColorStop(0, col); gr.addColorStop(1, "rgba(0,0,0,0)");
      g.globalAlpha = a * (0.4 + rnd() * 0.6);
      g.fillStyle = gr; g.fillRect(x - r, y - r, r * 2, r * 2);
    }
    g.globalAlpha = 1;
    for (let i = 0; i < 5000; i++) {
      const b = rnd();
      g.fillStyle = `rgba(${200 + rnd() * 55},${200 + rnd() * 55},255,${b * b})`;
      g.fillRect(rnd() * 2048, rnd() * 1024, b > 0.97 ? 2 : 1, b > 0.97 ? 2 : 1);
    }
  } else {
    const grad = g.createLinearGradient(0, 0, 0, 1024);
    grad.addColorStop(0, "#07040a"); grad.addColorStop(0.35, "#2a0e0a"); grad.addColorStop(0.5, "#6a2a12"); grad.addColorStop(0.53, "#1a0c08"); grad.addColorStop(1, "#050304");
    g.fillStyle = grad; g.fillRect(0, 0, 2048, 1024);
    for (let i = 0; i < 1200; i++) {
      const y = rnd() * 480;
      g.fillStyle = `rgba(255,220,200,${rnd() * 0.6 * (1 - y / 500)})`;
      g.fillRect(rnd() * 2048, y, 1, 1);
    }
  }
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  return t;
}

// aroundArena is a spot at angle a, d from the middle of the arena, or of
// the nearest copy on the edge when the map is several joined together.
function aroundArena(a, d) {
  const c = Math.cos(a), s = Math.sin(a), m = Math.max(Math.abs(c), Math.abs(s));
  return { x: c * d + (c / m) * (level.tileX || 0), z: s * d + (s / m) * (level.tileZ || 0) };
}

function buildSky(theme) {
  skyGroup.clear();
  spinners.length = 0;
  farSky.clear();
  farSky.position.set(0, 0, 0);
  skyGroup.add(farSky);
  farSky.add(new THREE.Mesh(new THREE.SphereGeometry(300, 48, 24),
    new THREE.MeshBasicMaterial({ map: skyTexture(theme), side: THREE.BackSide, fog: false, depthWrite: false })));
  if (theme === "rooftop" || theme === "desert") {
    // a skyline of towers round the arena (rooftop), or distant mesas (desert)
    const rnd = seeded(theme === "rooftop" ? 21 : 22);
    const mat = theme === "rooftop" ? mats.facade : new THREE.MeshStandardMaterial({ color: 0xa06a44, roughness: 1, flatShading: true });
    for (let i = 0; i < (theme === "rooftop" ? 60 : 24); i++) {
      const a = rnd() * Math.PI * 2, d = 130 + rnd() * 110;
      const out = aroundArena(a, d);
      const w = 6 + rnd() * 14, h = theme === "rooftop" ? 20 + rnd() * 80 : 6 + rnd() * 18;
      const geo = theme === "rooftop" ? boxGeometry({ min: { X: -w / 2, Y: -60, Z: -w / 2 }, max: { X: w / 2, Y: h - 40, Z: w / 2 } }, 8) : new THREE.CylinderGeometry(w * 0.6, w, h, 6);
      const m = new THREE.Mesh(geo, mat);
      m.position.set(out.x, theme === "rooftop" ? 0 : h / 2 - 2, out.z);
      skyGroup.add(m);
    }
    return;
  }
  if (theme !== "space") return;
  // a ringed planet and a hot star far away
  const planet = new THREE.Mesh(new THREE.SphereGeometry(60, 48, 32),
    new THREE.MeshStandardMaterial({ map: canvasTex(128, (g, s) => {
      const rnd = seeded(11);
      for (let y = 0; y < s; y++) { const v = 0.5 + 0.5 * Math.sin(y * 0.31 + Math.sin(y * 0.07) * 3); g.fillStyle = `rgb(${120 + v * 80},${70 + v * 50},${50 + v * 30})`; g.fillRect(0, y, s, 1); }
      for (let i = 0; i < 300; i++) { g.fillStyle = `rgba(40,20,10,${rnd() * 0.3})`; g.fillRect(rnd() * s, rnd() * s, 6, 2); }
    }), roughness: 1, fog: false }));
  planet.position.set(-150, -40, -210);
  farSky.add(planet);
  const ring = new THREE.Mesh(new THREE.RingGeometry(75, 110, 64),
    new THREE.MeshBasicMaterial({ color: 0xd8b088, transparent: true, opacity: 0.35, side: THREE.DoubleSide, fog: false, depthWrite: false }));
  ring.position.copy(planet.position);
  ring.rotation.set(1.2, 0.3, 0.2);
  farSky.add(ring);
  const star = new THREE.Mesh(new THREE.SphereGeometry(6, 16, 12), new THREE.MeshBasicMaterial({ color: 0xfff3d8, fog: false }));
  star.position.set(160, 120, 150);
  farSky.add(star);
  const halo = new THREE.Sprite(new THREE.SpriteMaterial({ map: canvasTex(128, (g, s) => {
    const gr = g.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
    gr.addColorStop(0, "rgba(255,240,210,1)"); gr.addColorStop(0.2, "rgba(255,200,140,.5)"); gr.addColorStop(1, "rgba(255,160,80,0)");
    g.fillStyle = gr; g.fillRect(0, 0, s, s);
  }), blending: THREE.AdditiveBlending, depthWrite: false, fog: false }));
  halo.scale.setScalar(90);
  halo.position.copy(star.position);
  farSky.add(halo);
  // drifting rocks below and around the platforms
  const rnd = seeded(5);
  const rockMat = new THREE.MeshStandardMaterial({ map: tex.space.hull, color: 0x8a7a6a, roughness: 1, flatShading: true });
  for (let i = 0; i < 40; i++) {
    const r = 0.8 + rnd() * 3.5;
    const m = new THREE.Mesh(new THREE.IcosahedronGeometry(r, 0), rockMat);
    const a = rnd() * Math.PI * 2, d = 45 + rnd() * 70;
    const out = aroundArena(a, d);
    m.position.set(out.x, -30 + rnd() * 50, out.z);
    m.rotation.set(rnd() * 6, rnd() * 6, rnd() * 6);
    skyGroup.add(m);
    spinners.push({ m, rx: (rnd() - 0.5) * 0.3, ry: (rnd() - 0.5) * 0.3 });
  }
}

const themes = {
  foundry: { bg: 0x0a0605, fog: [0x0a0605, 45, 120], hemi: [0xffc8a0, 0x302018, 1.3], amb: [0x504038, 0.9], sun: [0xffd8b0, 2.4, [18, 40, 12]], lamp: 0xffb070, edge: 0xff8a2a },
  desert: { bg: 0xd8a070, fog: [0xd8a878, 40, 140], hemi: [0xffe0b0, 0x6a4a30, 1.5], amb: [0x806048, 0.8], sun: [0xfff0d0, 3.2, [30, 45, -20]], lamp: 0xffc080, edge: 0xff9a40 },
  rooftop: { bg: 0x2a1c30, fog: [0x3a2438, 60, 220], hemi: [0xffb080, 0x202030, 1.2], amb: [0x4a3848, 0.9], sun: [0xff9a60, 2.4, [-40, 25, 30]], lamp: 0xffd090, edge: 0xffaa40 },
  terminal: { bg: 0xc8d0d8, fog: [0xc8d0d8, 50, 120], hemi: [0xf0f4ff, 0x807870, 2.0], amb: [0xb0b4bc, 1.2], sun: [0xffffff, 0.6, [10, 40, 10]], lamp: 0xfff4e0, edge: 0x3a8adc },
  space: { bg: 0x010106, fog: [0x020210, 70, 240], hemi: [0x9ab0ff, 0x1a1020, 1.1], amb: [0x30304a, 0.9], sun: [0xfff0d8, 3.0, [40, 50, 35]], lamp: 0x9fc0ff, edge: 0x4fd8ff },
  backrooms: { bg: 0x4a4220, fog: [0x6a5e30, 22, 80], hemi: [0xfff0b0, 0x5a4a20, 1.1], amb: [0x8a7a45, 0.9], sun: [0xfff4c0, 0.35, [10, 40, 10]], lamp: 0xfff6c8, edge: 0xd8c060 },
  aperture: { bg: 0xdfe4e8, fog: [0xdfe4e8, 60, 160], hemi: [0xffffff, 0x9098a0, 1.8], amb: [0xc0c4cc, 1.1], sun: [0xffffff, 0.7, [10, 40, 10]], lamp: 0xffffff, edge: 0x8ab8e8 },
};
let theme = themes.foundry;

function applyTheme(name) {
  theme = themes[name] || themes.foundry;
  scene.background = new THREE.Color(theme.bg);
  scene.fog = new THREE.Fog(theme.fog[0], theme.fog[1] * 1.7, theme.fog[2] * 1.7); // the arenas are twice as big since v2.5.1
  hemi.color.set(theme.hemi[0]); hemi.groundColor.set(theme.hemi[1]); hemi.intensity = theme.hemi[2];
  ambient.color.set(theme.amb[0]); ambient.intensity = theme.amb[1];
  sun.color.set(theme.sun[0]); sun.intensity = theme.sun[1]; sun.position.set(...theme.sun[2]);
  const set = tex[name] || tex.foundry;
  for (const k of ["floor", "wall", "metal", "step", "hull"]) { mats[k].map = set[k]; mats[k].needsUpdate = true; }
  mats.trim.emissive.set(theme.edge);
  mats.ceiling.map = mats.ceiling.emissiveMap = themeCeiling[name] || defaultCeiling;
  mats.ceiling.emissiveIntensity = name === "backrooms" ? 0.9 : name === "aperture" ? 1.0 : 0.25;
  mats.ceiling.needsUpdate = true;
  mats.crate.map = themeCrate[name] || defaultCrate;
  mats.crate.needsUpdate = true;
  buildSky(name);
}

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
const padGroups = [];

// the bigger map sizes are several copies of an arena joined together
const isTiled = () => !!level && !!(level.tileX || level.tileZ);
const MAX_LAMPS = 8;
const lamps = [];
const DRAW_ITEMS = 130; // on those, pickups and pads farther than this aren't drawn

// mergeGeometries joins geometries that have the same attributes into one.
function mergeGeometries(geos) {
  const merged = new THREE.BufferGeometry();
  for (const name of Object.keys(geos[0].attributes)) {
    const size = geos[0].attributes[name].itemSize;
    const all = new Float32Array(geos.reduce((n, g) => n + g.attributes[name].count * size, 0));
    let at = 0;
    for (const g of geos) { all.set(g.attributes[name].array, at); at += g.attributes[name].count * size; }
    merged.setAttribute(name, new THREE.BufferAttribute(all, size));
  }
  if (geos[0].index) {
    const index = [];
    let base = 0;
    for (const g of geos) { for (const i of g.index.array) index.push(base + i); base += g.attributes.position.count; }
    merged.setIndex(index);
  }
  return merged;
}

// followView points the sun's shadows, the lamps and the far sky at one
// player's view. A single arena fits in them all, so nothing moves there.
function followView(camera) {
  if (!isTiled()) return;
  const p = camera.position;
  // whole shadow-map pixels, so shadow edges don't crawl as the view moves
  const px = 160 / 2048 * 16;
  sun.target.position.set(Math.round(p.x / px) * px, 0, Math.round(p.z / px) * px);
  sun.position.set(...theme.sun[2]).add(sun.target.position);
  sun.target.updateMatrixWorld();
  renderer.shadowMap.needsUpdate = true;
  farSky.position.set(p.x, 0, p.z);
  const d2 = (l) => (l.X - p.x) ** 2 + (l.Y - p.y) ** 2 + (l.Z - p.z) ** 2;
  const near = level.lights.slice().sort((a, b) => d2(a) - d2(b));
  lamps.forEach((l, i) => l.position.set(near[i].X, near[i].Y, near[i].Z));
}

// inDrawRange reports whether a pickup or pad is close enough to any player
// on this PC to be worth drawing.
function inDrawRange(pos) {
  return !isTiled() || locals.some((L) => Math.hypot(L.camera.position.x - pos.x, L.camera.position.z - pos.z) < DRAW_ITEMS);
}

function buildLevel() {
  sun.target.position.set(0, 0, 0);
  sun.target.updateMatrixWorld();
  applyTheme(level.theme);
  levelGroup.clear();
  padFx.length = 0;
  padGroups.length = 0;
  itemMeshes.length = 0;
  const edgeMat = new THREE.LineBasicMaterial({ color: theme.edge, transparent: true, opacity: 0.3 });
  // boxes near each other with the same look are drawn as one mesh: the big
  // map sizes have hundreds
  const groups = new Map();
  for (const b of level.boxes) {
    const cx = Math.floor((b.min.X + b.max.X) / 2 / 80), cz = Math.floor((b.min.Z + b.max.Z) / 2 / 80);
    const key = `${b.mat}|${cx}|${cz}`;
    if (!groups.has(key)) groups.set(key, { mat: b.mat, geos: [] });
    groups.get(key).geos.push(boxGeometry(b, texScale[b.mat] || 4));
  }
  for (const { mat, geos } of groups.values()) {
    const m = new THREE.Mesh(mergeGeometries(geos), mats[mat] || mats.metal);
    m.castShadow = mat !== "floor" && mat !== "ceiling" && mat !== "glass";
    m.receiveShadow = true;
    levelGroup.add(m);
    if (mat === "metal" || mat === "step") {
      levelGroup.add(new THREE.LineSegments(mergeGeometries(geos.map((g) => new THREE.EdgesGeometry(g))), edgeMat));
    }
  }
  // Every light costs time on every pixel, so the bigger sizes share a few
  // lamps that move to the bulbs nearest each view (see aimLights).
  lamps.length = 0;
  const lampCount = isTiled() ? Math.min(MAX_LAMPS, level.lights.length) : level.lights.length;
  level.lights.forEach((l, i) => {
    if (i < lampCount) {
      const pl = new THREE.PointLight(theme.lamp, 45, 40, 1.6);
      pl.position.set(l.X, l.Y, l.Z);
      levelGroup.add(pl);
      lamps.push(pl);
    }
    // hanging bulbs, or flat fluorescent panels on the Backrooms ceiling
    const bulb = level.theme === "backrooms"
      ? new THREE.Mesh(new THREE.BoxGeometry(3.2, 0.08, 1.2), new THREE.MeshBasicMaterial({ color: theme.lamp }))
      : new THREE.Mesh(new THREE.SphereGeometry(0.3, 12, 8), new THREE.MeshBasicMaterial({ color: theme.lamp }));
    bulb.position.set(l.X, l.Y, l.Z);
    levelGroup.add(bulb);
  });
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
    padGroups.push(g);
  }
  level.items.forEach((it, i) => {
    const m = makeItem(it.kind);
    m.position.set(it.pos.X, it.pos.Y, it.pos.Z);
    levelGroup.add(m);
    const base = new THREE.Mesh(new THREE.CylinderGeometry(0.7, 0.7, 0.05, 24),
      new THREE.MeshBasicMaterial({ color: itemColor(it.kind), transparent: true, opacity: 0.35, blending: THREE.AdditiveBlending, depthWrite: false }));
    base.position.set(it.pos.X, it.pos.Y + 0.03, it.pos.Z);
    levelGroup.add(base);
    itemMeshes[i] = { mesh: m, base, phase: i * 0.7, on: true };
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

// makeArrow is an arrow pointing along -Z, used on the bow and in flight.
function makeArrow(color, z = 0) {
  const g = new THREE.Group();
  const shaft = new THREE.Mesh(new THREE.CylinderGeometry(0.012, 0.012, 0.7, 6), new THREE.MeshStandardMaterial({ color: 0xc89a5a, roughness: 0.7 }));
  shaft.rotation.x = Math.PI / 2;
  const tip = new THREE.Mesh(new THREE.ConeGeometry(0.035, 0.12, 6), glowMat("#ff8a3a", 1.8));
  tip.rotation.x = -Math.PI / 2;
  tip.position.z = -0.4;
  g.add(shaft, tip);
  for (const a of [0, Math.PI / 2]) {
    const f = new THREE.Mesh(new THREE.BoxGeometry(0.1, 0.008, 0.14), glowMat(color, 0.8));
    f.position.z = 0.3;
    f.rotation.z = a;
    g.add(f);
  }
  g.position.z = z;
  return g;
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
    case 6: { // longshot: long thin rifle with a scope on top
      add(new THREE.BoxGeometry(0.08, 0.12, 0.6), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.022, 0.022, 0.75, 8), body, 0, 0.02, -0.62, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.04, 0.04, 0.3, 10), body, 0, 0.12, -0.05, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.035, 0.035, 0.02, 10), glow, 0, 0.12, -0.21, Math.PI / 2);
      add(new THREE.BoxGeometry(0.06, 0.14, 0.18), body, 0, -0.04, 0.32);
      break;
    }
    case SMG: // stubby body, long magazine
      add(new THREE.BoxGeometry(0.11, 0.13, 0.4), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.028, 0.028, 0.26, 8), body, 0, 0.02, -0.32, Math.PI / 2);
      add(new THREE.BoxGeometry(0.055, 0.28, 0.08), body, 0, -0.19, -0.1, 0.15);
      add(new THREE.BoxGeometry(0.115, 0.03, 0.3), glow, 0, 0.03, -0.02);
      add(new THREE.BoxGeometry(0.07, 0.14, 0.07), body, 0, -0.12, 0.14);
      add(new THREE.BoxGeometry(0.03, 0.03, 0.28), body, 0, 0.04, 0.32);
      break;
    case BOW: { // an upright bow with an arrow on the string
      const wood = new THREE.MeshStandardMaterial({ color: 0x8a5528, roughness: 0.7 });
      const limb = add(new THREE.TorusGeometry(0.42, 0.018, 6, 20, Math.PI * 0.8), wood, 0, 0, 0.12);
      limb.rotation.set(0, Math.PI / 2, 0);
      limb.geometry.rotateZ(Math.PI * 0.1);
      add(new THREE.CylinderGeometry(0.005, 0.005, 0.8, 4), new THREE.MeshBasicMaterial({ color: 0xe8e4d8 }), 0, 0, -0.01);
      g.add(makeArrow(color, -0.25));
      g.scale.setScalar(0.65);
      break;
    }
    case BAZOOKA: // a huge tube with a flared mouth and red bands
      add(new THREE.CylinderGeometry(0.17, 0.17, 1.05, 16), body, 0, 0.04, -0.15, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.17, 0.24, 0.2, 16), body, 0, 0.04, -0.76, Math.PI / 2);
      for (const z of [-0.6, -0.2, 0.3]) add(new THREE.TorusGeometry(0.18, 0.025, 6, 20), glow, 0, 0.04, z);
      add(new THREE.BoxGeometry(0.09, 0.18, 0.1), body, 0, -0.2, 0);
      add(new THREE.BoxGeometry(0.06, 0.1, 0.16), body, -0.19, 0.12, -0.2);
      g.scale.setScalar(0.75);
      break;
    case PAINT: { // a hopper full of paint on top
      add(new THREE.BoxGeometry(0.12, 0.13, 0.42), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.04, 0.04, 0.4, 10), body, 0, 0.02, -0.38, Math.PI / 2);
      add(new THREE.SphereGeometry(0.12, 12, 10), glow, 0, 0.17, -0.02);
      add(new THREE.CylinderGeometry(0.05, 0.05, 0.05, 10), glowMat(PAINT_COLORS[1], 1.4), 0, 0.02, -0.56, Math.PI / 2);
      add(new THREE.BoxGeometry(0.08, 0.16, 0.08), body, 0, -0.13, 0.1);
      break;
    }
    case ICE: { // a frosty tank with crystals round the muzzle
      const frost = new THREE.MeshStandardMaterial({ color: 0xcfefff, emissive: 0x4fb8e8, emissiveIntensity: 0.5, roughness: 0.2 });
      add(new THREE.BoxGeometry(0.15, 0.15, 0.45), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.08, 0.08, 0.32, 12), glow, 0, 0.13, 0.02, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.05, 0.07, 0.3, 10), frost, 0, 0.01, -0.36, Math.PI / 2);
      for (let i = 0; i < 5; i++) {
        const c = add(new THREE.ConeGeometry(0.025, 0.16, 4), frost, Math.cos(i * 1.26) * 0.08, 0.01 + Math.sin(i * 1.26) * 0.08, -0.48, -Math.PI / 2);
        c.rotation.z = Math.cos(i * 1.26) * -0.3;
      }
      break;
    }
    case LASER: // a slim rail with coils that light up toward the muzzle
      add(new THREE.BoxGeometry(0.1, 0.13, 0.7), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.03, 0.03, 0.75, 10), glow, 0, 0.03, -0.55, Math.PI / 2);
      for (let i = 0; i < 4; i++) add(new THREE.TorusGeometry(0.065, 0.018, 6, 14), body, 0, 0.03, -0.38 - i * 0.15);
      add(new THREE.BoxGeometry(0.03, 0.05, 0.4), glow, 0, 0.09, 0.05);
      add(new THREE.BoxGeometry(0.08, 0.14, 0.2), body, 0, -0.05, 0.38);
      break;
    case 5: // ion repeater: squat body with glowing rings round the barrel
      add(new THREE.BoxGeometry(0.18, 0.16, 0.5), body, 0, 0, 0);
      add(new THREE.CylinderGeometry(0.05, 0.06, 0.4, 10), body, 0, 0.02, -0.38, Math.PI / 2);
      for (let i = 0; i < 3; i++) add(new THREE.TorusGeometry(0.075, 0.018, 6, 14), glow, 0, 0.02, -0.25 - i * 0.1);
      add(new THREE.BoxGeometry(0.06, 0.06, 0.2), glow, 0, 0.11, 0.05);
      break;
    case 7: { // knife: a blade and a grip
      const steel = new THREE.MeshStandardMaterial({ color: 0xd8dee8, roughness: 0.25, metalness: 0.9 });
      add(new THREE.BoxGeometry(0.035, 0.07, 0.34), steel, 0, 0.02, -0.25);
      add(new THREE.BoxGeometry(0.06, 0.05, 0.035), body, 0, 0.0, -0.06);
      add(new THREE.BoxGeometry(0.045, 0.06, 0.18), new THREE.MeshStandardMaterial({ color: 0x2a1f18, roughness: 0.8 }), 0, 0, 0.06);
      break;
    }
    case 8: { // grenade: a ribbed ball with a pin
      const shell = new THREE.MeshStandardMaterial({ color: 0x4f6a3a, roughness: 0.7, metalness: 0.2 });
      add(new THREE.SphereGeometry(0.09, 12, 10), shell, 0, 0, -0.15);
      add(new THREE.TorusGeometry(0.09, 0.012, 6, 14), glow, 0, 0, -0.15, Math.PI / 2);
      add(new THREE.CylinderGeometry(0.03, 0.03, 0.05, 8), body, 0, 0.1, -0.15);
      add(new THREE.TorusGeometry(0.025, 0.006, 6, 10), body, 0.03, 0.13, -0.15);
      break;
    }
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

// Team modes (Capture the Flag and Team Deathmatch): everyone wears their
// team color, a strong red or blue, instead of their own color. Only how
// players are drawn changes; the color saved in settings.looks is left
// alone and shows again in other modes.
const TEAM_MODES = new Set(["ctf", "tdm"]);
const TEAM_COLORS = { 1: 0xe01818, 2: 0x1850e8 };
function teamColored(info) { return TEAM_MODES.has(scores.mode) && info && TEAM_COLORS[info.tm] ? info.tm : 0; }
function playerColor(info) {
  const t = teamColored(info);
  return t ? new THREE.Color(TEAM_COLORS[t]) : hueColor(info && typeof info.h === "number" ? info.h : 0.5);
}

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
  const color = playerColor(info);
  const g = new THREE.Group();
  const suit = new THREE.MeshStandardMaterial({ color, roughness: 0.5, metalness: 0.3 });
  const dark = new THREE.MeshStandardMaterial({ color: 0x1b1f28, roughness: 0.6, metalness: 0.5 });
  const visor = glowMat(color.clone().offsetHSL(0, 0, 0.2), 2);
  const body = buildBody(g, info.bd || 0, color, suit, dark, visor, info.cs || 0);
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
  g.add(arm);
  const hatTop = addHat(g, info.ht || 0, body.top, color);
  if (teamColored(info) && info.ht === 3) {
    // the beanie is the opposite hue of the suit; in team modes it wears the team color too
    const opposite = color.clone().offsetHSL(0.5, 0, 0).getHex();
    g.traverse((o) => { if (o.isMesh && o.material.color && o.material.color.getHex() === opposite) o.material.color.copy(color); });
  }
  g.traverse((o) => { if (o.isMesh) o.castShadow = true; });
  const label = makeLabel(info.as ? info.n + " \u25CE" : info.n, "#" + color.getHexString()); // ◎ marks aim assist
  label.position.y = 2.4;
  g.add(label);
  const crown = makeCrown();
  crown.position.y = hatTop + 0.12;
  crown.visible = false;
  g.add(crown);
  scene.add(g);
  const aura = new THREE.Mesh(new THREE.SphereGeometry(1.1, 16, 12),
    new THREE.MeshBasicMaterial({ color: 0xff3a2a, transparent: true, opacity: 0.22, blending: THREE.AdditiveBlending, depthWrite: false }));
  aura.position.y = 0.95;
  aura.scale.y = 1.25;
  aura.visible = false;
  g.add(aura);
  // health bar over the head: green up to 100, blue for Overcharge Health
  const barY = hatTop + 0.5;
  const barBg = new THREE.Sprite(new THREE.SpriteMaterial({ color: 0x000000, transparent: true, opacity: 0.75, depthWrite: false }));
  barBg.scale.set(1.04, 0.13, 1);
  barBg.position.y = barY;
  const barFill = new THREE.Sprite(new THREE.SpriteMaterial({ color: 0x4cff7a, depthWrite: false }));
  barFill.center.set(0, 0.5);
  barFill.scale.set(1, 0.09, 1);
  barFill.position.set(0, barY, 0);
  const barOver = new THREE.Sprite(new THREE.SpriteMaterial({ color: 0x5ab8ff, depthWrite: false }));
  barOver.center.set(0, 0.5);
  barOver.scale.set(0.001, 0.09, 1);
  barOver.position.set(0, barY, 0);
  barBg.renderOrder = 1; barFill.renderOrder = 2; barOver.renderOrder = 3;
  g.add(barBg, barFill, barOver);
  label.position.y = Math.max(label.position.y, barY + 0.25);
  a = { group: g, arm, gun: null, gunIdx: -1, legs, label, crown, aura, bar: [barBg, barFill, barOver], hp: -1, walk: 0, last: new THREE.Vector3(), alive: true, info, firing: false, beam: null };
  avatars.set(id, a);
  return a;
}

// makeCrown builds the gold crown worn by the player leading the match.
function makeCrown() {
  const g = new THREE.Group();
  const gold = new THREE.MeshStandardMaterial({ color: 0xffc21a, emissive: 0xffa000, emissiveIntensity: 0.6, metalness: 0.8, roughness: 0.3 });
  const band = new THREE.Mesh(new THREE.CylinderGeometry(0.2, 0.18, 0.12, 16, 1, true), gold);
  band.material.side = THREE.DoubleSide;
  g.add(band);
  for (let i = 0; i < 5; i++) {
    const a = (i / 5) * Math.PI * 2;
    const spike = new THREE.Mesh(new THREE.ConeGeometry(0.05, 0.16, 6), gold);
    spike.position.set(Math.cos(a) * 0.19, 0.13, Math.sin(a) * 0.19);
    g.add(spike);
    const gem = new THREE.Mesh(new THREE.SphereGeometry(0.025, 8, 6), glowMat(i % 2 ? "#ff3b5c" : "#4fd8ff", 2));
    gem.position.set(Math.cos(a) * 0.205, 0.0, Math.sin(a) * 0.205);
    g.add(gem);
  }
  return g;
}

function removeAvatar(id) {
  const a = avatars.get(id);
  if (!a) return;
  scene.remove(a.group);
  if (a.beam) scene.remove(a.beam);
  avatars.delete(id);
}

// ---------- first-person weapon ----------
function setViewGun(L, idx) {
  if (idx === L.viewGunIdx) return;
  L.viewGunIdx = idx;
  L.viewModel.clear();
  const g = makeGun(idx);
  g.position.z = -0.25;
  L.viewModel.add(g);
}

function muzzleWorld(L) {
  const v = new THREE.Vector3(0.26, -0.23, -1.15);
  return L.camera.localToWorld(v);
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
  m.lookAt(B); // a mesh's +Z faces what it looks at, the way the cylinder runs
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

// explosion draws a blast; size 1 is a Havoc rocket (3.6 units of splash).
function explosion(pos, size = 1) {
  const ball = new THREE.Mesh(new THREE.SphereGeometry(1, 20, 14),
    new THREE.MeshBasicMaterial({ color: 0xffa040, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  ball.position.set(...pos);
  addEffect(ball, 0.45 * Math.max(1, Math.sqrt(size)), (t) => { ball.scale.setScalar((0.5 + t * 3.2) * size); ball.material.opacity = 1 - t; ball.material.color.setHSL(0.08 - t * 0.06, 1, 0.6 - t * 0.3); });
  const ring = new THREE.Mesh(new THREE.TorusGeometry(1, 0.08, 6, 32),
    new THREE.MeshBasicMaterial({ color: 0xffd080, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
  ring.position.set(...pos);
  ring.rotation.x = Math.PI / 2;
  addEffect(ring, 0.35, (t) => { ring.scale.setScalar((0.5 + t * 5) * size); ring.material.opacity = 1 - t; });
  sparks(pos, 0xffb050, Math.round(18 * Math.min(2, Math.max(0.5, size))), 12 * Math.sqrt(size), 0.7);
  flash(pos, 0xff9a40, 60 * size, 0.4, 16 * Math.max(1, size));
  const at = new THREE.Vector3(...pos);
  for (const L of locals) {
    const d = L.me.pos.distanceTo(at);
    L.shake = Math.max(L.shake, Math.max(0, 0.6 * Math.min(1.5, Math.max(0.5, size)) - d * 0.05));
  }
}

function gibs(pos, info) {
  sparks([pos.x, pos.y + 1, pos.z], typeof info === "number" ? hueColor(info) : playerColor(info), 26, 9, 1.1);
  sparks([pos.x, pos.y + 1, pos.z], 0xffffff, 10, 6, 0.6);
}

function spawnFx(pos) {
  const ring = new THREE.Mesh(new THREE.CylinderGeometry(0.8, 0.8, 2, 20, 1, true),
    new THREE.MeshBasicMaterial({ color: 0x9ff3ff, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false, side: THREE.DoubleSide }));
  ring.position.set(pos[0], pos[1] + 1, pos[2]);
  addEffect(ring, 0.6, (t) => { ring.scale.set(1 - t * 0.6, 1 + t, 1 - t * 0.6); ring.material.opacity = 1 - t; });
}


// ---------- paint ----------
// Paint Gun splats on the level. The server says where they are and wipes
// them all on any kill.
const PAINT_COLORS = ["#ff4fd8", "#9dff2e", "#2ee6ff", "#ffb02e", "#b06bff"];
const paintMats = PAINT_COLORS.map((color) => new THREE.MeshBasicMaterial({
  color, transparent: true, opacity: 0.85, side: THREE.DoubleSide, depthWrite: false, polygonOffset: true, polygonOffsetFactor: -2, polygonOffsetUnits: -2,
}));
const splats = new Map(); // id -> mesh
function addSplat(s) {
  if (splats.has(s.id) || !level) return;
  const A = ["X", "Y", "Z"];
  const n = s.n.findIndex((v) => Math.abs(v) > 0.5);
  const [u, v] = [0, 1, 2].filter((i) => i !== n);
  // keep the paint on the face it hit: clamp it to that box's edges
  const face = level.boxes.find((b) => A.every((k, i) => i === n
    ? Math.abs((s.n[n] > 0 ? b.max : b.min)[k] - s.a[n]) < 0.03
    : s.a[i] >= b.min[k] - 0.02 && s.a[i] <= b.max[k] + 0.02));
  const rnd = seeded(s.id * 7919 + 13);
  const pts = [], idx = [];
  const put = (du, dv) => {
    const p = s.a.slice();
    p[u] += du; p[v] += dv;
    if (face) for (const i of [u, v]) p[i] = Math.max(face.min[A[i]], Math.min(face.max[A[i]], p[i]));
    p[n] += s.n[n] * (0.012 + (s.id % 16) * 0.001);
    pts.push(...p);
    return pts.length / 3 - 1;
  };
  const blob = (cu, cv, r, steps, rough) => {
    const c = put(cu, cv), first = c + 1;
    for (let i = 0; i < steps; i++) {
      const a = i / steps * Math.PI * 2, k = r * (1 - rough * rnd());
      put(cu + Math.cos(a) * k, cv + Math.sin(a) * k);
      idx.push(c, first + i, first + (i + 1) % steps);
    }
  };
  blob(0, 0, s.r, 22, 0.4);
  for (let i = 0; i < 5; i++) { // drops thrown off round the edge
    const a = rnd() * Math.PI * 2, d = s.r * (0.8 + rnd() * 0.15);
    blob(Math.cos(a) * d, Math.sin(a) * d, s.r * (0.06 + rnd() * 0.09), 8, 0.2);
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.Float32BufferAttribute(pts, 3));
  geo.setIndex(idx);
  const m = new THREE.Mesh(geo, paintMats[s.id % paintMats.length]);
  scene.add(m);
  splats.set(s.id, m);
}
function dropSplat(id) {
  const m = splats.get(id);
  if (!m) return;
  scene.remove(m);
  m.geometry.dispose();
  splats.delete(id);
}
function wipePaint() { for (const id of [...splats.keys()]) dropSplat(id); }
function onPaint(m) {
  if (m.add) addSplat(m.add);
  if (m.del) dropSplat(m.del);
  if (m.wipe) { if (splats.size) sfx.play("wipe"); wipePaint(); }
}

// ---------- projectiles ----------
const projMeshes = new Map();
function projMesh(id, w) {
  let m = projMeshes.get(id);
  if (m) return m;
  m = new THREE.Group();
  if (w === 8) { // grenade
    m.add(new THREE.Mesh(new THREE.SphereGeometry(0.13, 10, 8), new THREE.MeshStandardMaterial({ color: 0x4f6a3a, roughness: 0.7 })));
    m.add(new THREE.Mesh(new THREE.SphereGeometry(0.05, 6, 4), new THREE.MeshBasicMaterial({ color: 0xff4020 })));
    m.userData.grenade = true;
    m.userData.lastTrail = 0;
    scene.add(m);
    projMeshes.set(id, m);
    return m;
  }
  if (w === BOW) {
    m.add(makeArrow(W[w].color));
    m.userData.aim = true;
    m.userData.trail = { color: 0xffd8a0, every: 0.03, life: 0.2, size: 0.7 };
  } else if (w === BAZOOKA) {
    const steel = new THREE.MeshStandardMaterial({ color: 0x4a5058, roughness: 0.5, metalness: 0.4 });
    const tube = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.16, 0.7, 12), steel);
    const nose = new THREE.Mesh(new THREE.ConeGeometry(0.16, 0.32, 12), glowMat(W[w].color, 1.6));
    tube.rotation.x = nose.rotation.x = -Math.PI / 2;
    nose.position.z = -0.5;
    const fire = new THREE.Mesh(new THREE.SphereGeometry(0.3, 10, 8),
      new THREE.MeshBasicMaterial({ color: 0xff7a2f, transparent: true, opacity: 0.7, blending: THREE.AdditiveBlending, depthWrite: false }));
    fire.position.z = 0.45;
    m.add(tube, nose, fire);
    m.userData.aim = true;
    m.userData.trail = { color: 0xff8040, every: 0.015, life: 0.6, size: 2.2 };
  } else if (w === PAINT) {
    const c = PAINT_COLORS[id % PAINT_COLORS.length];
    m.add(new THREE.Mesh(new THREE.SphereGeometry(0.11, 10, 8), new THREE.MeshBasicMaterial({ color: c })));
    m.userData.trail = { color: c, every: 0.05, life: 0.2, size: 0.8 };
  } else if (w === ICE) {
    const shard = new THREE.Mesh(new THREE.OctahedronGeometry(0.13), new THREE.MeshBasicMaterial({ color: 0xe8fbff }));
    shard.scale.z = 2.4;
    const cold = new THREE.Mesh(new THREE.SphereGeometry(0.24, 10, 8),
      new THREE.MeshBasicMaterial({ color: 0x5fc8ff, transparent: true, opacity: 0.45, blending: THREE.AdditiveBlending, depthWrite: false }));
    m.add(shard, cold);
    m.userData.aim = true;
    m.userData.trail = { color: 0x9fe8ff, every: 0.03, life: 0.3, size: 1 };
  }
  if (m.userData.trail) {
    m.userData.lastTrail = 0;
    scene.add(m);
    projMeshes.set(id, m);
    return m;
  }
  const ion = w === 5;
  const core = new THREE.Mesh(new THREE.SphereGeometry(ion ? 0.1 : 0.14, 10, 8), new THREE.MeshBasicMaterial({ color: ion ? 0xd8e4ff : 0xffe0a0 }));
  const glow = new THREE.Mesh(new THREE.SphereGeometry(ion ? 0.28 : 0.35, 12, 8),
    new THREE.MeshBasicMaterial({ color: ion ? 0x4f6bff : 0xff5a2f, transparent: true, opacity: 0.55, blending: THREE.AdditiveBlending, depthWrite: false }));
  m.userData.ion = ion;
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
      // remember the step so the camera can glide up it instead of jumping
      b.stepped = (b.stepped || 0) + (top - b.pos.y);
      b.pos.x = nx; b.pos.z = nz; b.pos.y = top;
      return;
    }
  }
  if (axis === 0) b.vel.x = 0; else b.vel.z = 0;
}
function move(b, dt) {
  b.vel.y -= P.gravity * gravityScale() * dt;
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
// host settings that change movement for everyone
function gravityScale() { return rules && rules.gravity > 0 ? rules.gravity : 1; }
function runScale() { return rules && rules.runSpeed > 0 ? rules.runSpeed : 1.4; }

// walk moves a body for one frame. run is Shift held; jump is the jump
// button held. A fresh press in mid-air is the double jump, when the host
// has it on. pressed is set when the jump button went down since the last
// step, even if it was released again before this step.
function walk(b, wx, wz, jump, dt, run, pressed = false) {
  const ev = {};
  const wasGround = b.onGround;
  const fallSpeed = b.vel.y;
  const slow = b.slow || 1; // the Ice Gun
  const speed = P.run * (run ? runScale() : 1) * slow;
  const fresh = pressed || (jump && !b.jumpHeld);
  b.jumpHeld = jump;
  if (b.onGround) {
    b.airJumps = 0;
    b.padding = false;
    // held jumps (hold to hop); a tap that ended before this step jumps too
    if (jump || pressed) {
      b.vel.y = P.jump; b.onGround = false; ev.jump = true;
      accelerate(b.vel, wx, wz, Math.min(speed, P.airCap), P.airAccel, dt);
    } else {
      friction(b.vel, dt);
      accelerate(b.vel, wx, wz, speed, P.accel, dt);
    }
  } else {
    if (fresh && rules && rules.doubleJump && !b.airJumps) {
      b.airJumps = 1;
      b.vel.y = P.jump; ev.jump = true;
      // let the second jump turn you toward where you're steering
      if (wx || wz) {
        const flat = Math.hypot(b.vel.x, b.vel.z), keep = Math.max(flat, speed * 0.8);
        b.vel.x = wx * keep; b.vel.z = wz * keep;
      }
    }
    accelerate(b.vel, wx, wz, P.airCap, P.airAccel * speed / P.airCap, dt);
  }
  // hopping doesn't dodge the slowness (launch pad flights are left alone)
  if (slow < 1 && !b.onGround && !b.padding) {
    const flat = Math.hypot(b.vel.x, b.vel.z);
    if (flat > speed) { const k = Math.max(speed / flat, 1 - 4 * dt); b.vel.x *= k; b.vel.z *= k; }
  }
  move(b, dt);
  if (b.onGround && !wasGround && fallSpeed < -6) ev.land = true;
  if (b.onGround) {
    for (const p of level.pads) {
      if (Math.abs(b.pos.y - p.pos.Y) < 0.3 && Math.hypot(b.pos.x - p.pos.X, b.pos.z - p.pos.Z) < p.r) {
        const k = Math.sqrt(gravityScale()); // pads still land on target
        b.vel.set(p.vel.X * k, p.vel.Y * k, p.vel.Z * k);
        b.onGround = false;
        b.padding = true;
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
function connect(L) {
  if (L.ws && L.ws.readyState <= 1) return;
  const url = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + location.pathname.replace(/[^/]*$/, "") + "ws";
  const ws = new WebSocket(url);
  L.ws = ws;
  setMenuMsg("Connecting...");
  $("play").disabled = true;
  ws.onopen = () => ws.send(JSON.stringify({ t: "join", name: L.name, look: lookFor(L) }));
  ws.onmessage = (e) => onMessage(L, JSON.parse(e.data));
  ws.onclose = () => {
    if (L.ws !== ws) return;
    const was = L.connected;
    L.connected = false;
    L.firing = false;
    if (avatars.has(L.id)) removeAvatar(L.id);
    if (anyConnected()) return;
    $("play").disabled = false;
    $("play").textContent = ended ? "Game over" : "Reconnect";
    if (ended) $("play").disabled = true;
    if (!ended) {
      if (was) setMenuMsg("Disconnected from the match.");
      else if ($("menu-msg").textContent === "Connecting...") setMenuMsg(`Couldn't reach the match server at ${location.host}. Ask the host to allow the game through their firewall (TCP ${location.port || 80}).`);
    }
    if (document.pointerLockElement) document.exitPointerLock();
    openMenu(true);
    for (const id of [...avatars.keys()]) removeAvatar(id);
  };
}

function send(L, msg) { if (L.ws && L.ws.readyState === 1) L.ws.send(JSON.stringify(msg)); }
function sendHost(msg) {
  const L = locals.find((x) => x.connected && x.host) || primary();
  send(L, msg);
}
function setMenuMsg(t) { $("menu-msg").textContent = t; }

function onMessage(L, m) {
  const shared = L === primary();
  switch (m.t) {
    case "welcome":
      L.connected = true;
      L.id = m.id;
      L.host = !!m.host;
      L.name = m.name;
      W = m.weapons;
      P = m.phys;
      gunLadder = m.ladder || [];
      fragLimit = m.fragLimit;
      isHost = locals.some((x) => x.host);
      $("host-box").hidden = !isHost;
      setBotsSelect(m.bots);
      if (m.rules) setRulesUI(m.rules);
      if (m.maps) arenas = m.maps;
      if (m.votes) votes = m.votes;
      renderAssist();
      $("limit").textContent = fragLimit;
      if (!level || level.name !== m.level.name || level.size !== m.level.size) { level = m.level; buildLevel(); }
      if (shared) { wipePaint(); for (const q of m.paint || []) addSplat(q); }
      renderVotes();
      if (shared || timeOffset === null) timeOffset = m.time - now();
      if (shared) snaps.length = 0;
      buildWeaponBar(L);
      setViewGun(L, 0);
      h(L, "pname").textContent = split ? L.name : "";
      setMenuMsg("");
      $("play").disabled = false;
      $("hud").hidden = false;
      if (locals.every((x) => x.connected || !x.ws)) {
        $("play").textContent = "Play";
        if (kbmLocal && !locked && !split) requestLock();
        else if (!kbmLocal || split) openMenu(false);
      }
      break;
    case "closed":
      L.connected = false;
      if (m.ended) showEnded(m.msg);
      else setMenuMsg(m.msg);
      break;
    case "s": onSnapshot(L, m, shared); break;
    case "spawn":
      L.me.pos.set(...m.p); L.me.vel.set(0, 0, 0); L.me.onGround = true;
      L.me.yaw = m.yaw; L.me.pitch = 0; L.me.sn = m.sn; L.me.alive = true; L.me.w = 0;
      L.me.slow = 1; L.me.padding = false; L.me.reload = 0; L.me.charge = 0;
      L.me.stepped = 0; L.viewOff = 0;
      h(L, "death").hidden = true;
      sfx.play("spawn");
      break;
    case "kick": {
      const me = L.me;
      me.vel.x += m.v[0]; me.vel.y += m.v[1]; me.vel.z += m.v[2];
      if (m.v[1] > 0.5) me.onGround = false;
      break;
    }
    case "hurt":
      sfx.play("hurt");
      L.hurtFlash = Math.min(1, L.hurtFlash + m.d / 60 + 0.2);
      L.shake = Math.max(L.shake, Math.min(0.4, m.d / 150));
      rumble(L, Math.min(1, 0.3 + m.d / 80), 160);
      break;
    case "headshot": centerMsg(L, "Headshot!", 1); sfx.play("hit"); break;
    case "streak": if (shared) onStreak(m); break;
    case "assist": L.assist = !!m.on; L.assistReq = !!m.req; renderAssist(); break;
    case "assists": if (shared) renderAssistList(m.ps); break;
    case "hit":
      sfx.play("hit");
      h(L, "hitmarker").classList.add("on");
      clearTimeout(L.timers.hit);
      L.timers.hit = setTimeout(() => h(L, "hitmarker").classList.remove("on"), 90);
      break;
    case "wsel": L.me.w = m.w; break;
    case "pick": onPickup(L, m.kind); break;
    case "kill": onKill(L, m, shared); break;
    case "fx": if (shared) onFx(m); break;
    case "paint": if (shared) onPaint(m); break;
    case "score": if (shared) onScores(m); break;
    case "chat": if (shared) addChat(m.n, m.text); break;
    case "note": centerMsg(L, m.text, 3); break;
    case "final": {
      const who = names.get(m.p);
      centerMsg(L, m.p === L.id ? "FINAL WEAPON!" : `${who ? who.n : "Someone"} is on the FINAL WEAPON!`, 2.5);
      if (shared && !sfx.playClip("finalWeapon", 1.6)) sfx.play("streak");
      break;
    }
    case "wave": if (L.connected) centerMsg(L, `Wave ${m.n}`, 2.5); if (shared) sfx.play("streak"); break;
    case "flag": if (shared) sfx.play(m.k === "cap" ? "frag" : "pad"); break;
    case "bots": if (shared) setBotsSelect(m.n); break;
    case "rules": if (shared) { setRulesUI(m.rules); renderVotes(); } break;
    case "votes": if (shared) { votes = m.v; renderVotes(); } break;
    case "level":
      if (shared) { level = m.level; wipePaint(); buildLevel(); snaps.length = 0; itemState = ""; myVote = ""; renderVotes(); }
      break;
    case "match":
      if (!shared) break;
      if (m.k === "over") sfx.play("over");
      if (m.k === "start") for (const x of locals) centerMsg(x, "Fight!", 1.5);
      break;
  }
}

function onSnapshot(L, m, shared) {
  if (shared) {
    const sample = m.tm - now();
    if (timeOffset === null || Math.abs(sample - timeOffset) > 0.5) timeOffset = sample;
    else timeOffset += (sample - timeOffset) * 0.05;
    snaps.push(m);
    while (snaps.length > 40) snaps.shift();
    if (m.it !== itemState) {
      for (let i = 0; i < m.it.length; i++) {
        if (itemMeshes[i]) {
          const on = m.it[i] === "1";
          itemMeshes[i].on = on;
          itemMeshes[i].mesh.visible = on;
          itemMeshes[i].base.material.opacity = on ? 0.35 : 0.08;
        }
      }
      itemState = m.it;
    }
  }
  const s = m.me, me = L.me;
  me.hp = s.hp; me.ar = s.ar; me.am = s.am; me.has = s.has;
  const od = s.od || 0, st = s.st || 0;
  if ((s.ch || 0) > (me.chills || 0)) sfx.play("freeze");
  me.slow = s.sl || 1; me.chills = s.ch || 0; me.poisoned = !!s.po;
  me.charge = s.cg || 0; me.reload = s.rl || 0; me.streak = s.st || 0;
  L.nukes = s.nk || 0;
  L.team = s.tm || 0;
  h(L, "streak").textContent = L.nukes > 0 ? `DRONE NUKE READY: press ${L.dev === "pad" ? "D-pad up" : "N"}` : od > 0 ? `OVERDRIVE ${od}s` : st >= 2 && !(rules && rules.streaksOff) ? `Streak ${st}` : "";
  h(L, "streak").classList.toggle("od", od > 0 || L.nukes > 0);
  if (shared) updateModeObjects(m);
  if (!(me.has & (1 << me.w))) me.w = s.w;
  if (me.alive && !s.alive) me.alive = false;
}

function onFx(m) {
  if (m.k === "boom") {
    if (m.w === 5) { sparks(m.a, "#8fa8ff", 8, 4, 0.3); flash(m.a, "#6b8cff", 8, 0.12, 5); sfx.play("pop", m.a, 0.8); return; }
    if (m.w === PAINT) { sparks(m.a, PAINT_COLORS[Math.floor(Math.random() * PAINT_COLORS.length)], 7, 4, 0.35); sfx.play("paintsplat", m.a, 0.8); return; }
    if (m.w === ICE) { sparks(m.a, "#c8f4ff", 10, 5, 0.4); flash(m.a, "#7fd8ff", 10, 0.15, 6); sfx.play("shatter", m.a, 0.8); return; }
    if (m.w === BOW) { explosion(m.a, m.r / 3.6); sfx.play(m.r > 3 ? "boom" : "pop", m.a, Math.min(1.8, 0.6 + m.r * 0.15)); return; }
    if (m.w === BAZOOKA) { // a big fireball with smaller blasts round it
      explosion(m.a, m.r / 3.6);
      for (let i = 0; i < 4; i++) explosion([m.a[0] + Math.cos(i * 1.6) * m.r * 0.5, m.a[1] + 0.6 + (i % 2), m.a[2] + Math.sin(i * 1.6) * m.r * 0.5], 0.9);
      sfx.play("bigboom", m.a, 2);
      return;
    }
    if (m.w === 100) { // orbital strike: a beam from the sky, then a big blast
      beam([m.a[0], m.a[1] + 60, m.a[2]], m.a, "#ffd8a0", 0.5, 0.5);
      for (let i = 0; i < 3; i++) explosion([m.a[0] + (i - 1) * 1.2, m.a[1] + 0.5, m.a[2] + (i % 2) * 1.2]);
      flash(m.a, "#ffb060", 60, 0.5, 18);
      sfx.play("boom", m.a, 2);
      for (const L of locals) if (L.connected) L.shake = Math.max(L.shake, 0.3);
      return;
    }
    if (m.w === 101) { // drone nuke: a huge fireball
      for (let i = 0; i < 7; i++) explosion([m.a[0] + Math.cos(i) * 4 * (i > 0), m.a[1] + 0.5 + (i % 3), m.a[2] + Math.sin(i) * 4 * (i > 0)]);
      const ball = new THREE.Mesh(new THREE.SphereGeometry(1, 24, 16),
        new THREE.MeshBasicMaterial({ color: 0xffd080, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
      ball.position.set(...m.a);
      addEffect(ball, 1.2, (t) => { ball.scale.setScalar(2 + t * 14); ball.material.opacity = 1 - t; });
      flash(m.a, "#ffc070", 120, 0.8, 30);
      sfx.play("boom", m.a, 3);
      for (const L of locals) if (L.connected) L.shake = Math.max(L.shake, 0.6);
      return;
    }
    explosion(m.a);
    if (m.w === 8) sfx.play("splat", m.a, 1.4); else sfx.play("boom", m.a, 1.2);
    return;
  }
  if (m.k === "bounce") { sfx.play("boing", m.a, 0.9); return; }
  if (m.k === "mark") { strikeMark(m.a, m.d, m.big); sfx.play("mark", m.a, 1); return; }
  if (m.k === "item") { sfx.play("respawnItem", m.a, 0.7); return; }
  if (m.k === "spawn") { spawnFx(m.a); const p = primary().me.pos; if (Math.hypot(m.a[0] - p.x, m.a[2] - p.z) > 1) sfx.play("spawn", m.a, 0.5); return; }
  if (m.k !== "shot") return;
  const L = localById(m.o);
  let from = m.a;
  if (L) { const mw = muzzleWorld(L); from = [mw.x, mw.y, mw.z]; }
  else {
    const a = avatars.get(m.o);
    if (a && a.gun) { const v = new THREE.Vector3(0, 0, -0.5); a.gun.localToWorld(v); from = [v.x, v.y, v.z]; }
  }
  if (m.w === LASER) { laserShot(L, from, m.b[0], m.c || 0); return; }
  if (!L) playShot(m.o, W[m.w].key, m.a);
  const color = W[m.w].color;
  if (m.w === 0) {
    for (const b of m.b) { beam(from, b, color, 0.012, 0.08); sparks(b, color, 3, 3, 0.25); }
  } else if (m.w === SMG) { // 30 a second, so keep each one cheap
    beam(from, m.b[0], color, 0, 0.06);
    sparks(m.b[0], color, 1, 3, 0.2);
  } else if (m.w === 1) {
    for (const b of m.b) { beam(from, b, color, 0, 0.12); }
    sparks(m.b[0], color, 4, 3, 0.25);
  } else if (m.w === 6) {
    const b = m.b[0];
    // the Longshot pierces players and up to two thin walls: the tracer
    // runs to where the server says the round stopped (a wall it couldn't
    // pierce, or full range), with a spark on each player it went through
    beam(from, b, "#fff6e0", 0.015, 0.25);
    for (const q of m.h || []) sparks(q, "#ff5a4a", 8, 5, 0.35);
    sparks(b, "#ffe8c0", 6, 5, 0.3);
    if (!L) flash(from, "#fff0d0", 18, 0.1, 8);
  } else if (m.w === 4) {
    const b = m.b[0];
    beam(from, b, color, 0.06, 0.7);
    beam(from, b, "#ffffff", 0.02, 0.35);
    beam(from, b, color, 0, 0.9, 0.35);
    sparks(b, color, 12, 6, 0.5);
    flash(b, color, 25, 0.3, 8);
  }
  if (!L) flash(from, color, 12, 0.08, 6);
}

// playShot plays a gun's sound; the Sub-machine Gun fires faster than its
// sound can be told apart, so each shooter's is held to 15 a second.
const smgSoundAt = new Map();
function playShot(id, key, pos = null) {
  if (key === "smg") {
    if (now() < (smgSoundAt.get(id) || 0)) return;
    smgSoundAt.set(id, now() + 0.06);
  }
  sfx.play(key, pos);
}

// laserShot draws a Laser Rifle beam: a thread for a tap, a thick column
// for a full charge. c is the charge, 0-1.
function laserShot(L, from, to, c) {
  const color = W[LASER].color;
  const k = L ? 0.3 : 1; // the shooter looks right down their own beam
  beam(from, to, color, (0.02 + 0.13 * c) * k, 0.3 + 0.7 * c);
  beam(from, to, "#ffffff", (0.008 + 0.05 * c) * k, 0.2 + 0.3 * c);
  if (c > 0.5) beam(from, to, color, 0, 0.8, 0.5 * c);
  sparks(to, color, Math.round(4 + 20 * c), 4 + 8 * c, 0.5);
  flash(to, color, 10 + 60 * c, 0.3, 6 + 10 * c);
  if (!L) flash(from, color, 12 + 20 * c, 0.1, 6);
  sfx.play("laser", L ? null : from, 0.7 + 0.8 * c, c);
  if (!L) return;
  L.recoil = Math.min(1, 0.2 + c);
  L.shake = Math.max(L.shake, 0.4 * c);
  L.muzzle.material.color.set(color);
  L.muzzle.visible = true;
  L.muzzleUntil = now() + 0.05;
  if (L.dev !== "kbm") rumble(L, 0.2 + 0.8 * c, 80 + 200 * c);
}

const streakNames = { supply: "Supply Drop", overdrive: "Overdrive", strike: "Orbital Strike", nuke: "Drone Nuke" };
const streakHelp = { supply: "+75 armor, full ammo", overdrive: "double damage for 15 s", strike: "blasts are landing on every enemy",
  nuke: "aim at a player and press N or D-pad up" };
function onStreak(m) {
  const who = names.get(m.p);
  for (const L of locals) {
    if (!L.connected) continue;
    if (L.id === m.p) centerMsg(L, `${m.n} kill streak: ${streakNames[m.k]}! (${streakHelp[m.k]})`, 3);
    else if (m.k === "strike") centerMsg(L, `${who ? who.n : "Someone"} called an Orbital Strike: move!`, 2.5);
  }
  sfx.play("streak");
}

// strikeMark shows where an Orbital Strike blast is about to land.
function strikeMark(a, secs, big = false) {
  const r = big ? 14 : 5;
  const ring = new THREE.Mesh(new THREE.RingGeometry(r - 0.5, r, 48),
    new THREE.MeshBasicMaterial({ color: 0xff4020, transparent: true, side: THREE.DoubleSide, blending: THREE.AdditiveBlending, depthWrite: false }));
  ring.rotation.x = -Math.PI / 2;
  ring.position.set(a[0], a[1] + 0.08, a[2]);
  const life = Math.max(0.3, secs);
  addEffect(ring, life, (t) => { ring.material.opacity = 0.5 + 0.5 * Math.sin(t * life * 18); ring.scale.setScalar(1.15 - t * 0.15); });
}

function onKill(L, m, shared) {
  const killer = names.get(m.k), victim = names.get(m.v);
  const vName = victim ? victim.n : "?";
  if (shared) {
    const li = document.createElement("li");
    const nameSpan = (id, n) => { const s = document.createElement("span"); s.textContent = n; if (localById(id)) s.className = "me"; return s; };
    if (m.k < 0 || m.k === m.v) {
      li.append(nameSpan(m.v, vName), document.createTextNode(m.w < 0 ? " left the arena" : " blew themself up"));
    } else {
      const w = document.createElement("span"); w.className = "w"; w.textContent = m.w === 100 ? "Orbital Strike" : m.w === 101 ? "Drone Nuke" : m.w === -2 ? "Zombie" : W[m.w] ? W[m.w].name : "";
      li.append(nameSpan(m.k, killer ? killer.n : "?"), w, nameSpan(m.v, vName));
    }
    $("feed").append(li);
    while ($("feed").children.length > 5) $("feed").firstChild.remove();
    setTimeout(() => li.remove(), 5000);
    const a = avatars.get(m.v);
    const victimLocal = localById(m.v);
    if (victimLocal) gibs(victimLocal.me.pos, victim || { h: 0.5 });
    else if (a) { gibs(a.group.position, a.info); sfx.play("die", [a.group.position.x, a.group.position.y, a.group.position.z]); }
    if (a) { a.group.visible = false; a.alive = false; }
  }
  if (m.v === L.id) {
    L.me.alive = false;
    sfx.play("die");
    rumble(L, 1, 400);
    h(L, "death-title").textContent = m.w < 0 ? "You left the arena" : m.k < 0 || m.k === L.id ? "You fragged yourself" : `Fragged by ${killer ? killer.n : "?"}`;
    h(L, "death-hint").textContent = L.dev === "pad" ? "Press A to respawn" : L.dev === "any" ? "Click (or press A) to respawn" : "Click to respawn";
    h(L, "death").hidden = false;
    L.firing = false;
  } else if (m.k === L.id) {
    sfx.play("frag");
    centerMsg(L, `You fragged ${vName}\n${rankLine(L, 1)}`, 2);
  }
}

function rankLine(L, extra = 0) {
  const rows = scores.ps;
  const mine = rows.find((r) => r.i === L.id);
  if (!mine) return "";
  const f = mine.f + extra;
  const higher = rows.filter((r) => r.i !== L.id && r.f > f).length;
  const tied = rows.some((r) => r.i !== L.id && r.f === f);
  return `${tied ? "Tied for " : ""}${ordinal(higher + 1)} place with ${f}`;
}
function ordinal(n) { return n + (["th", "st", "nd", "rd"][(n % 100 - 20) % 10] || ["th", "st", "nd", "rd"][n % 100] || "th"); }

function centerMsg(L, text, secs) {
  h(L, "center-msg").textContent = text;
  clearTimeout(L.timers.center);
  L.timers.center = setTimeout(() => { h(L, "center-msg").textContent = ""; }, secs * 1000);
}

function onPickup(L, kind) {
  let label = kind, sound = "ammo";
  const wi = W.findIndex((w) => w.key === kind);
  if (wi >= 0) {
    label = W[wi].name; sound = "weapon";
    if (!(L.me.has & (1 << wi))) L.me.w = wi; // switch to a new weapon
  } else if (kind.startsWith("ammo_")) {
    const w = W.find((w) => "ammo_" + w.key === kind); label = (w ? w.name : "") + " ammo";
  } else {
    label = { health: "Health +25", mega: "Overcharge Health +100", shard: "Armor shard +5", armor_light: "Light armor +50", armor_heavy: "Heavy armor +100" }[kind];
    sound = kind === "health" ? "health" : kind === "mega" ? "mega" : "armor";
  }
  sfx.play(sound);
  h(L, "pickup-msg").textContent = label;
  clearTimeout(L.timers.pickup);
  L.timers.pickup = setTimeout(() => { h(L, "pickup-msg").textContent = ""; }, 1800);
}

function onScores(m) {
  scores = m;
  const seen = new Set();
  for (const r of m.ps) {
    seen.add(r.i);
    const old = names.get(r.i);
    const mode = m.mode || "ffa";
    if (!old || old.n !== r.n || old.h !== r.h || old.ht !== r.ht || old.bd !== r.bd || old.cs !== (r.cs || 0) || old.as !== !!r.as || old.tm !== (r.tm || 0) || old.mode !== mode) {
      names.set(r.i, { n: r.n, h: r.h, b: r.b, ht: r.ht || 0, bd: r.bd || 0, cs: r.cs || 0, as: !!r.as, tm: r.tm || 0, z: !!r.z, mode });
      if (old) removeAvatar(r.i);
    }
  }
  for (const id of [...names.keys()]) if (!seen.has(id)) { names.delete(id); removeAvatar(id); }
  // the leader wears the crown: most frags, and ahead of everyone else
  const top = m.ps[0], next = m.ps[1];
  leaderId = top && top.f > 0 && (!next || top.f > next.f) ? top.i : 0;
  renderScoreboard();
}

function renderScoreboard() {
  const m = scores;
  const list = m.ps.filter((r) => !r.z); // zombies aren't on the scoreboard
  const rows = list.map((r, i) => {
    const tr = document.createElement("tr");
    if (localById(r.i)) tr.className = "me";
    const sw = document.createElement("span");
    sw.className = "swatch";
    sw.style.background = "#" + playerColor({ h: r.h, tm: r.tm || 0 }).getHexString();
    const name = document.createElement("td");
    name.append(sw, document.createTextNode(" " + r.n));
    if (r.i === leaderId) { const c = document.createElement("span"); c.className = "crown-icon"; c.textContent = " \u265B"; c.title = "Leading the match"; name.append(c); }
    if (r.b) { const b = document.createElement("span"); b.className = "bot"; b.textContent = "BOT"; name.append(b); }
    if (r.tm) { const b = document.createElement("span"); b.className = "bot team-tag t" + r.tm; b.textContent = r.tm === 1 ? "RED" : "BLUE"; name.append(b); }
    if (r.as) { const b = document.createElement("span"); b.className = "bot assist-tag"; b.textContent = "AIM ASSIST"; b.title = "Using controller aim assist"; name.append(b); }
    const td = (t) => { const c = document.createElement("td"); c.textContent = t; return c; };
    tr.append(td(i + 1), name, td(r.f), td(r.d));
    return tr;
  });
  $("sb-rows").replaceChildren(...rows);
  if (m.over) {
    $("sb-title").textContent = m.win ? `${m.win} wins!` : m.vote ? "Pick the arena" : "Match over";
    $("sb-sub").textContent = `${m.win ? "Next match" : "Match starts"} in ${m.left} s`;
  } else {
    $("sb-title").textContent = "Scores";
    $("sb-sub").textContent = modeSub(m);
  }
  $("scoreboard").hidden = !(m.over || (showScores && anyConnected())) || ended;
  const leader = list[0];
  for (const L of locals) {
    const mine = list.find((r) => r.i === L.id);
    const el = h(L, "standing");
    if (!mine || !leader) { el.textContent = ""; continue; }
    const line = modeLine(m, mine);
    if (line) { el.textContent = line; el.classList.remove("leading"); continue; }
    el.textContent = leaderId === L.id
      ? `\u265B You lead · ${mine.f}` + (m.ps[1] ? ` (next ${m.ps[1].f})` : "")
      : `You ${mine.f} · ${leader.n} ${leader.f}`;
    el.classList.toggle("leading", leaderId === L.id);
  }
  renderLeaderboards(m, list);
  scoreClockBase = { left: m.left, at: now(), over: m.over };
  if (m.vote !== lastVoteOpen) { lastVoteOpen = m.vote; if (!m.vote) myVote = ""; }
  renderVotes();
}

// The leaderboard in the lower right corner of every player's view: the top
// of the table, plus the player's own row if they're further down.
const LB_POINTS = { ffa: "Frags", gungame: "Weapon", tdm: "Frags", ctf: "Points", zombies: "Kills" };
function renderLeaderboards(m, list) {
  const mode = m.mode || "ffa";
  const make = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };
  for (const L of locals) {
    const box = h(L, "lb");
    box.hidden = !L.connected || m.over || !list.length;
    if (box.hidden) continue;
    const head = make("div", "lb-head");
    if (m.teams) {
      const teams = make("span", "lb-teams");
      teams.append(make("b", "t1", `Red ${m.teams[0]}`), " · ", make("b", "t2", `Blue ${m.teams[1]}`));
      head.append(teams);
    } else head.append(make("span", "", "Leaders"));
    head.append(make("span", "", LB_POINTS[mode]));
    const max = split ? 4 : 5;
    const mine = list.findIndex((r) => r.i === L.id);
    const shown = list.slice(0, max).map((r, i) => [r, i]);
    if (mine >= max) shown[max - 1] = [list[mine], mine];
    const ol = make("ol");
    for (const [r, i] of shown) {
      const li = make("li", r.i === L.id ? "me" : "");
      if (i >= max) li.classList.add("gap");
      const dot = make("span", "dot");
      dot.style.background = "#" + playerColor({ h: r.h, tm: r.tm || 0 }).getHexString();
      li.append(make("span", "rank", i + 1), dot, make("span", "who", r.n),
        make("span", "pts", mode === "gungame" ? `${Math.min(r.f + 1, m.limit)}/${m.limit}` : r.f));
      ol.append(li);
    }
    box.replaceChildren(head, ol);
  }
}

// Game mode text for the scoreboard and the line under the clock.
const MODE_NAMES = { ffa: "Free-for-all", gungame: "Gun Game", tdm: "Team Deathmatch", ctf: "Capture the Flag", zombies: "Zombies" };
function modeSub(m) {
  const name = MODE_NAMES[m.mode] || "Free-for-all";
  switch (m.mode) {
    case "gungame": return `${name} · kill with each weapon in turn, the knife last · ${fmtTime(m.left)} left`;
    case "tdm": return `${name} · Red ${m.teams[0]} · Blue ${m.teams[1]} · first team to ${m.limit} · ${fmtTime(m.left)} left`;
    case "ctf": return `${name} · Red ${m.teams[0]} · Blue ${m.teams[1]} captures · first to ${m.limit} · ${fmtTime(m.left)} left`;
    case "zombies": return `${name} (co-op) · wave ${m.wave || 1} · ${m.zl || 0} zombies left`;
  }
  return `First to ${m.limit} frags · ${fmtTime(m.left)} left`;
}
function modeLine(m, mine) {
  switch (m.mode) {
    case "gungame": {
      const ladder = gunLadder;
      const w = W[ladder[Math.min(mine.f, ladder.length - 1)]];
      return `Weapon ${Math.min(mine.f + 1, ladder.length)}/${ladder.length}: ${w ? w.name : ""}`;
    }
    case "tdm": case "ctf": {
      const t = mine.tm === 1 ? "Red" : "Blue";
      return `${t} team · Red ${m.teams[0]} · Blue ${m.teams[1]}${m.mode === "ctf" ? " captures" : ""}`;
    }
    case "zombies": return `Wave ${m.wave || 1} · ${m.zl || 0} zombies left · ${mine.f} kills`;
  }
  return "";
}

// ---------- flags and drones (capture the flag, Drone Nuke) ----------
const flagMeshes = new Map(); // team -> {group, base}
const droneMeshes = new Map();
function makeFlag(team) {
  const color = team === 1 ? 0xff3a2a : 0x3a7aff;
  const g = new THREE.Group();
  g.add(new THREE.Mesh(new THREE.CylinderGeometry(0.04, 0.04, 2.4, 8), new THREE.MeshStandardMaterial({ color: 0xc8c8d0, metalness: 0.8, roughness: 0.3 })));
  g.children[0].position.y = 1.2;
  const cloth = new THREE.Mesh(new THREE.BoxGeometry(0.9, 0.55, 0.03), glowMat("#" + new THREE.Color(color).getHexString(), 1.4));
  cloth.position.set(0.47, 2.05, 0);
  g.add(cloth);
  scene.add(g);
  const base = new THREE.Mesh(new THREE.RingGeometry(1.6, 2.2, 32),
    new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.5, side: THREE.DoubleSide, depthWrite: false }));
  base.rotation.x = -Math.PI / 2;
  scene.add(base);
  return { group: g, base, cloth };
}
function makeDrone() {
  const g = new THREE.Group();
  g.add(new THREE.Mesh(new THREE.BoxGeometry(0.9, 0.25, 0.9), new THREE.MeshStandardMaterial({ color: 0x2a2f38, metalness: 0.7, roughness: 0.4 })));
  for (const [x, z] of [[-0.6, -0.6], [0.6, -0.6], [-0.6, 0.6], [0.6, 0.6]]) {
    const r = new THREE.Mesh(new THREE.CylinderGeometry(0.32, 0.32, 0.03, 12), new THREE.MeshBasicMaterial({ color: 0x9aa0a8, transparent: true, opacity: 0.5 }));
    r.position.set(x, 0.15, z);
    g.add(r);
  }
  const eye = new THREE.Mesh(new THREE.SphereGeometry(0.16, 10, 8), new THREE.MeshBasicMaterial({ color: 0xff2a10 }));
  eye.position.y = -0.18;
  g.add(eye);
  g.userData.eye = eye;
  scene.add(g);
  return g;
}
function updateModeObjects(m) {
  const fl = m.fl || [];
  const seenF = new Set();
  for (const f of fl) {
    seenF.add(f.t);
    let o = flagMeshes.get(f.t);
    if (!o) { o = makeFlag(f.t); flagMeshes.set(f.t, o); }
    o.base.position.set(f.b[0], f.b[1] + 0.06, f.b[2]);
    o.carrier = f.c;
    if (f.c) {
      const a = avatars.get(f.c);
      const L = localById(f.c);
      if (L) { o.group.visible = false; continue; }
      if (a) { o.group.visible = a.alive; o.group.position.set(a.group.position.x, a.group.position.y + 0.4, a.group.position.z); continue; }
    }
    o.group.visible = true;
    o.group.position.set(f.p[0], f.p[1], f.p[2]);
  }
  for (const [t, o] of flagMeshes) if (!seenF.has(t)) { scene.remove(o.group); scene.remove(o.base); flagMeshes.delete(t); }
  const seenD = new Set();
  for (const d of m.dr || []) {
    seenD.add(d.i);
    let g = droneMeshes.get(d.i);
    if (!g) { g = makeDrone(); droneMeshes.set(d.i, g); }
    g.position.set(d.p[0], d.p[1], d.p[2]);
    g.rotation.y += 0.3;
    g.userData.eye.material.color.setHex(Math.floor(now() * 6) % 2 ? 0xff2a10 : 0xffe0a0);
  }
  for (const [i, g] of droneMeshes) if (!seenD.has(i)) { scene.remove(g); droneMeshes.delete(i); }
}

let lastVoteOpen = false;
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

function showEnded(msg) {
  ended = true;
  for (const L of locals) { L.connected = false; L.firing = false; }
  $("ended-msg").textContent = msg || "The host ended the game.";
  $("ended").hidden = false;
  $("hud").hidden = true;
  $("scoreboard").hidden = true;
  $("menu").hidden = true;
  if (document.pointerLockElement) document.exitPointerLock();
  sfx.play("over");
  // a window the launcher opened can usually close itself
  setTimeout(() => { try { window.close(); } catch (_) { /* stays open */ } }, 8000);
}
$("ended-close").addEventListener("click", () => window.close());

// ---------- HUD ----------
const WEAPON_SHORT = { smg: "SMG", bow: "Bow", paint: "Paint", ice: "Ice", laser: "Laser" };
function buildWeaponBar(L) {
  const items = W.map((w, i) => {
    const li = document.createElement("li");
    li.style.color = w.color;
    const k = document.createElement("i"); k.textContent = WEAPON_KEYS[i] ? WEAPON_KEYS[i].slice(-1) : "";
    const n = document.createElement("span"); n.textContent = WEAPON_SHORT[w.key] || w.name.split(" ").pop();
    li.append(k, n);
    return li;
  });
  h(L, "weapons").replaceChildren(...items);
}
function updateHud(L) {
  const me = L.me;
  h(L, "hp").textContent = Math.max(0, me.hp);
  h(L, "hp").classList.toggle("low", me.hp <= 25);
  h(L, "ar").textContent = me.ar;
  const w = W[me.w];
  if (w) {
    h(L, "wname").textContent = me.w === BOW && me.streak > 0 ? `${w.name} \u00b7 blast +${me.streak}` : w.name;
    h(L, "ammo").textContent = rules && rules.infiniteAmmo ? "\u221E" : me.am[me.w];
    h(L, "ammo").style.color = w.color;
  }
  [...h(L, "weapons").children].forEach((li, i) => {
    li.classList.toggle("has", !!(me.has & (1 << i)) && me.am[i] > 0);
    li.classList.toggle("cur", i === me.w);
  });
  h(L, "vignette").style.opacity = Math.min(1, L.hurtFlash + (me.alive && me.hp <= 25 ? 0.25 + 0.1 * Math.sin(now() * 6) : 0));
  // a bar under the crosshair: Laser Rifle charge, or the Bazooka reloading
  const charging = me.alive && me.w === LASER && me.charge > 0;
  const loading = me.alive && me.w === BAZOOKA && me.reload > 0;
  const meter = h(L, "meter");
  meter.hidden = !charging && !loading;
  if (!meter.hidden) {
    const k = charging ? me.charge : 1 - me.reload / w.reload;
    meter.firstElementChild.style.width = Math.round(Math.max(0, Math.min(1, k)) * 100) + "%";
    meter.style.color = w.color;
    meter.classList.toggle("full", charging && k >= 1);
    meter.lastElementChild.textContent = loading ? "Reloading" : k >= 1 ? "Full power: let go!" : "Charging";
  }
  const st = [];
  if (me.alive && me.chills > 0) st.push(`FROZEN x${me.chills} \u00b7 ${Math.round(me.slow * 100)}% speed`);
  if (me.alive && me.poisoned) st.push("POISONED");
  h(L, "status").textContent = st.join("   ");
  h(L, "status").classList.toggle("poison", !!me.poisoned);
  h(L, "frost").style.opacity = me.alive && me.chills ? Math.min(0.85, 0.25 + me.chills * 0.08) : 0;
  h(L, "idle").hidden = !(L.kbmIdle && L.connected && !menuOpen && !ended);
  L.hud.hidden = !L.connected && !ended && !anyConnected();
}

// ---------- input: keyboard and mouse ----------
function requestLock() {
  sfx.initAudio();
  if (!kbmLocal) return;
  const p = canvas.requestPointerLock({ unadjustedMovement: true });
  if (p && p.catch) p.catch(() => { try { canvas.requestPointerLock(); } catch (_) { /* needs a click */ } });
}
document.addEventListener("pointerlockchange", () => {
  locked = document.pointerLockElement === canvas;
  if (locked) { setMenuMsg(""); if (kbmLocal) kbmLocal.kbmIdle = false; }
  if (!locked) {
    if (kbmLocal) kbmLocal.firing = false;
    keys.clear();
    if (chatting || ended) return;
    // alone: Esc opens the menu. Split screen: the others keep playing, and
    // the keyboard player clicks to come back (or presses Esc for the menu)
    if (split) { if (kbmLocal && anyConnected()) kbmLocal.kbmIdle = true; }
    else openMenu(true);
  }
});
document.addEventListener("pointerlockerror", () => {
  if (!split) setMenuMsg("Click the button again to capture the mouse.");
});

// menuBy is the player who opened the menu: the keyboard player, or the
// controller player who pressed Start.
let menuBy = null;
// pausedFrom is when the Esc menu was opened during a match (0 if closed):
// after resuming, the server's 1 s of pause protection is shown until then.
let pausedFrom = 0;
function pausedNow() { return menuOpen && anyConnected() && !ended; }
function openMenu(on) {
  const wasPaused = pausedNow();
  menuOpen = on && !ended;
  const isPaused = pausedNow();
  if (isPaused && !wasPaused) pausedFrom = now();
  if (wasPaused && !isPaused && pausedFrom) {
    for (const L of locals) if (L.connected) centerMsg(L, "Protected", 1);
    pausedFrom = 0;
  }
  if (isPaused !== wasPaused) for (const L of locals) if (L.connected) send(L, { t: "pause", on: isPaused });
  if (menuOpen) menuBy = kbmLocal || primary();
  $("menu").hidden = !menuOpen;
  if (menuOpen) {
    $("play").textContent = anyConnected() ? "Resume" : $("play").textContent;
    for (const L of locals) { L.firing = false; L.padFire = false; }
  } else {
    padFocus(null);
  }
}

canvas.addEventListener("mousedown", (e) => {
  if (!kbmLocal) return;
  if (!locked) { if (anyConnected()) requestLock(); return; }
  if (e.button === 0) {
    if (!kbmLocal.me.alive) { send(kbmLocal, { t: "respawn" }); return; }
    kbmLocal.firing = true;
  }
  if (e.button === 2) kbmLocal.zoomHeld = true; // right button: Longshot scope
});
canvas.addEventListener("contextmenu", (e) => e.preventDefault());
document.addEventListener("mouseup", (e) => {
  if (!kbmLocal) return;
  if (e.button === 0) kbmLocal.firing = false;
  if (e.button === 2) kbmLocal.zoomHeld = false;
});
document.addEventListener("mousemove", (e) => {
  if (!locked || !kbmLocal) return;
  const k = settings.sens * 0.0011 * zoomScale(kbmLocal) * (kbmLocal.me.slow || 1);
  const me = kbmLocal.me;
  me.yaw -= e.movementX * k;
  me.pitch -= e.movementY * k * (settings.invert ? -1 : 1);
  me.pitch = Math.max(-1.55, Math.min(1.55, me.pitch));
});
document.addEventListener("wheel", (e) => { if (locked && kbmLocal) cycleWeapon(kbmLocal, e.deltaY > 0 ? 1 : -1); });
function cycleWeapon(L, dir) {
  const me = L.me;
  for (let i = 1; i <= W.length; i++) {
    const w = (me.w + dir * i + W.length * 2) % W.length;
    if ((me.has & (1 << w)) && me.am[w] > 0) { selectWeapon(L, w); return; }
  }
}
function selectWeapon(L, w) {
  const me = L.me;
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
  if (e.code === "Escape" && !locked && anyConnected() && !ended) {
    // Esc while the mouse is free toggles the menu (alone it's already open)
    if (split || !menuOpen) openMenu(!menuOpen);
    return;
  }
  if (scores.vote && anyConnected() && /^Digit[1-9]$/.test(e.code)) {
    const a = arenas[+e.code.slice(5) - 1];
    if (a) { if (myVote !== a.key) castVote(a.key); return; }
  }
  if (!locked || !kbmLocal) return;
  if (e.code === "KeyT" || e.code === "Enter") { e.preventDefault(); openChat(); return; }
  if (WEAPON_KEYS.includes(e.code)) selectWeapon(kbmLocal, WEAPON_KEYS.indexOf(e.code));
  if (e.code === "KeyN" && kbmLocal.nukes > 0) send(kbmLocal, { t: "nuke" });
  if (e.code === "Space") e.preventDefault();
  // remember the press itself: a tap that is down and up again before the
  // next frame would otherwise never be seen by the frame loop
  if (e.code === "Space" && !e.repeat && locked && kbmLocal) kbmLocal.jumpPress = true;
  keys.add(e.code);
});
window.addEventListener("keyup", (e) => {
  keys.delete(e.code);
  if (e.code === "Tab") { showScores = false; renderScoreboard(); }
});
window.addEventListener("blur", () => { keys.clear(); if (kbmLocal) kbmLocal.firing = false; });

function openChat() {
  chatting = true;
  keys.clear();
  if (kbmLocal) kbmLocal.firing = false;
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
  if (t && kbmLocal) send(kbmLocal, { t: "chat", text: t });
  closeChat();
});

// ---------- input: controllers (Xbox and PlayStation) ----------
// Standard mapping: 0 A/Cross, 1 B/Circle, 2 X/Square, 3 Y/Triangle,
// 4 LB/L1, 5 RB/R1, 6 LT/L2, 7 RT/R2, 8 View/Share, 9 Menu/Options,
// 12-15 d-pad; axes 0,1 left stick, 2,3 right stick.
// Controller buttons each action uses. Players can change them in the Esc
// menu; Start (9) always opens the menu, so it can't be taken.
const PAD_ACTIONS = [
  { key: "jump", name: "Jump", def: [0] },
  { key: "fire", name: "Fire", def: [7] },
  { key: "run", name: "Run (stays on until you stop)", def: [10] },
  { key: "next", name: "Next weapon", def: [5, 3, 15] },
  { key: "prev", name: "Previous weapon", def: [4, 2, 14] },
  { key: "nuke", name: "Call in a Drone Nuke", def: [12] },
  { key: "lance", name: "Lance", def: [] },
  { key: "launcher", name: "Havoc Launcher", def: [13] },
  { key: "scores", name: "Scores (hold)", def: [8] },
  { key: "zoom", name: "Longshot scope (hold)", def: [6] },
];
const PAD_BUTTONS = ["A / \u2715", "B / \u25cb", "X / \u25a1", "Y / \u25b3", "LB / L1", "RB / R1", "LT / L2", "RT / R2",
  "View / Share", "Menu / Options", "Left stick click", "Right stick click", "D-pad up", "D-pad down", "D-pad left", "D-pad right", "Guide / PS"];
const padButtonName = (i) => PAD_BUTTONS[i] || `Button ${i + 1}`;
function padBinds() {
  const saved = settings.padBinds || {};
  const out = {};
  for (const a of PAD_ACTIONS) out[a.key] = Array.isArray(saved[a.key]) ? saved[a.key].filter((b) => Number.isInteger(b) && b !== 9) : a.def.slice();
  // before v2.5.1 D-pad up picked the Lance; it calls in the Drone Nuke now
  if (!Array.isArray(saved.nuke) && out.lance.length === 1 && out.lance[0] === 12) out.lance = [];
  return out;
}
let binds = padBinds();

function allPads() {
  return [...(navigator.getGamepads ? navigator.getGamepads() : [])].filter((p) => p && p.connected);
}

// padFor finds the controller a player joined with: the same slot and
// model if it's still there, otherwise the same model in another slot.
// A player alone ("any") uses the first controller.
function padFor(L, pads) {
  if (L.dev === "kbm") return null;
  if (L.dev === "any") return pads[0] || null;
  const taken = new Set(locals.filter((x) => x !== L && x.padIndex !== undefined).map((x) => x.padIndex));
  let p = pads.find((x) => x.index === L.pad && (!L.padId || x.id === L.padId));
  if (!p && L.padId) p = pads.find((x) => x.id === L.padId && !taken.has(x.index));
  if (!p) p = pads.find((x) => x.index === L.pad);
  L.padIndex = p ? p.index : undefined;
  return p || null;
}

function deadzone(v, dz = 0.18) {
  const a = Math.abs(v);
  if (a < dz) return 0;
  return Math.sign(v) * (a - dz) / (1 - dz);
}

function rumble(L, strength, ms) {
  if (L.dev === "kbm") return;
  const p = padFor(L, allPads());
  const act = p && p.vibrationActuator;
  if (act && act.playEffect) act.playEffect("dual-rumble", { duration: ms, strongMagnitude: strength, weakMagnitude: strength * 0.6 }).catch(() => {});
}

// readPad turns a player's controller into movement, look and actions for
// this frame.
function readPad(L, pads, dt) {
  const p = padFor(L, pads);
  const out = { mx: 0, mz: 0, jump: false, run: false, active: false };
  if (!p) return out;
  const down = p.buttons.map((b) => b.pressed || b.value > 0.4);
  const prev = L.padPrev;
  const pressed = (i) => down[i] && !prev[i];
  L.padPrev = down;
  if (pressed(9)) {
    if (startCancelledBind) { startCancelledBind = false; return out; } // that Start only cancelled a button change
    openMenu(!menuOpen); if (menuOpen) { menuPadOwner = p.index; menuBy = L; } return out;
  }
  if (menuOpen || ended) return out;
  const me = L.me;
  const lx = deadzone(p.axes[0] || 0), ly = deadzone(p.axes[1] || 0);
  const rx = deadzone(p.axes[2] || 0, 0.12), ry = deadzone(p.axes[3] || 0, 0.12);
  // look: a curve gives fine aim near the center and fast turns at the edge
  const rate = 3.4 * settings.padSens * zoomScale(L) * (me.slow || 1) * applyAssist(L, lx !== 0 || ly !== 0 || rx !== 0 || ry !== 0, dt);
  me.yaw -= Math.sign(rx) * rx * rx * rate * dt;
  me.pitch -= Math.sign(ry) * ry * ry * rate * 0.7 * dt * (settings.padInvert ? -1 : 1);
  me.pitch = Math.max(-1.55, Math.min(1.55, me.pitch));
  out.mx = lx; out.mz = ly;
  const held = (k) => binds[k].some((i) => down[i]);
  const hit = (k) => binds[k].some((i) => pressed(i));
  L.zoomHeld = held("zoom");
  out.jump = held("jump");
  if (hit("jump")) L.jumpPress = true; // latched until the next movement step
  // the run button turns running on; it stays on until you stop moving
  if (hit("run")) L.padRun = true;
  if (!lx && !ly) L.padRun = false;
  out.run = !!L.padRun;
  out.active = lx !== 0 || ly !== 0 || rx !== 0 || ry !== 0 || down.some(Boolean);
  L.padFire = binds.fire.some((i) => down[i] || (p.buttons[i] && p.buttons[i].value > 0.3));
  if (!me.alive && (hit("jump") || hit("fire"))) send(L, { t: "respawn" });
  if (scores.vote) { // the vote screen: weapon buttons move the vote
    if (hit("next")) stepVote(1);
    if (hit("prev")) stepVote(-1);
  } else {
    if (hit("next")) cycleWeapon(L, 1);
    if (hit("prev")) cycleWeapon(L, -1);
  }
  if (hit("lance")) selectWeapon(L, 4);
  if (hit("nuke") && L.nukes > 0) send(L, { t: "nuke" });
  if (hit("launcher")) selectWeapon(L, 2);
  const scoresHeld = held("scores");
  if (scoresHeld !== L.scoresHeld) { L.scoresHeld = scoresHeld; showScores = locals.some((x) => x.scoresHeld); renderScoreboard(); }
  return out;
}

// Controllers in the menu: d-pad or stick moves, A presses, B or Start closes.
let menuPadOwner = -1;
let menuRepeatAt = 0;
let padFocused = null;
const menuPrev = new Map();
function menuPads(pads) {
  if (!menuOpen) return;
  const t = performance.now();
  for (const p of pads) {
    const down = p.buttons.map((b) => b.pressed || b.value > 0.5);
    const prev = menuPrev.get(p.index) || [];
    menuPrev.set(p.index, down);
    const pressed = (i) => down[i] && !prev[i];
    if (bindWait) {
      // waiting for the button to give an action: Start cancels
      if (pressed(9)) { startCancelledBind = true; endBindWait("Not changed."); continue; }
      const b = down.findIndex((d, i) => d && !prev[i] && i !== 9);
      if (b >= 0) setBind(bindWait.key, b);
      continue;
    }
    if (pressed(0)) pressFocused();
    if (pressed(1) && anyConnected()) { openMenu(false); continue; }
    let dx = (down[15] ? 1 : 0) - (down[14] ? 1 : 0);
    let dy = (down[13] ? 1 : 0) - (down[12] ? 1 : 0);
    const ax = p.axes[0] || 0, ay = p.axes[1] || 0;
    if (!dx && !dy && Math.hypot(ax, ay) > 0.6) { if (Math.abs(ax) > Math.abs(ay)) dx = Math.sign(ax); else dy = Math.sign(ay); }
    const fresh = pressed(12) || pressed(13) || pressed(14) || pressed(15);
    if ((dx || dy) && (fresh || t > menuRepeatAt)) {
      const f = document.activeElement;
      if (f && f.type === "range" && dx) {
        f.value = +f.value + dx * +(f.step || 1) * 2;
        f.dispatchEvent(new Event("input", { bubbles: true }));
      } else moveFocus(dx, dy);
      menuRepeatAt = t + (fresh ? 350 : 150);
    }
  }
}
function focusables() {
  return [...$("menu").querySelectorAll("button, input, select, summary")]
    .filter((n) => !n.disabled && n.offsetParent !== null && !n.closest("[hidden]"));
}
function padFocus(n) {
  if (padFocused) padFocused.classList.remove("pad-focus");
  padFocused = n;
  if (!n) return;
  n.classList.add("pad-focus");
  n.focus({ preventScroll: true });
  n.scrollIntoView({ block: "nearest" });
}
function moveFocus(dx, dy) {
  const all = focusables();
  if (!all.length) return;
  const cur = all.includes(padFocused) ? padFocused : null;
  if (!cur) { padFocus(all[0]); return; }
  const r = cur.getBoundingClientRect();
  const cx = r.left + r.width / 2, cy = r.top + r.height / 2;
  let best = null, bestScore = Infinity;
  for (const n of all) {
    if (n === cur) continue;
    const b = n.getBoundingClientRect();
    const x = b.left + b.width / 2 - cx, y = b.top + b.height / 2 - cy;
    const along = x * dx + y * dy;
    if (along <= 4) continue;
    const score = along + Math.abs(x * dy - y * dx) * 2.5;
    if (score < bestScore) { bestScore = score; best = n; }
  }
  if (best) padFocus(best);
}
function pressFocused() {
  const n = padFocused && document.contains(padFocused) ? padFocused : null;
  if (!n) { moveFocus(0, 1); return; }
  if (n.tagName === "SELECT") {
    n.selectedIndex = (n.selectedIndex + 1) % n.options.length;
    n.dispatchEvent(new Event("change", { bubbles: true }));
  } else if (n.type === "checkbox") {
    n.checked = !n.checked;
    n.dispatchEvent(new Event("change", { bubbles: true }));
  } else n.click();
}
window.addEventListener("gamepadconnected", () => renderPadStatus());
window.addEventListener("gamepaddisconnected", () => renderPadStatus());

// renderPadStatus lists the players on this PC and whether their
// controller is found, in the menu.
function renderPadStatus() {
  const box = $("players-box");
  box.hidden = !split && !allPads().length;
  if (box.hidden) return;
  const pads = allPads();
  const rows = locals.map((L, i) => {
    const li = document.createElement("li");
    const p = padFor(L, pads);
    const dev = L.dev === "kbm" ? "Keyboard & mouse"
      : p ? `Controller ${p.index + 1}` : "Controller: press any button on it";
    li.textContent = `${i + 1}. ${L.name || "Player"} · ${dev}`;
    if (L.dev === "pad" && !p) li.className = "waiting";
    return li;
  });
  $("players-list").replaceChildren(...rows);
}

// ---------- aim assist ----------
// Controller players can ask for aim assist; the host approves it. It slows
// the look a little over an enemy and gently pulls the aim toward the
// nearest visible enemy near the crosshair while the player is moving or
// aiming. The host's strength setting scales both.
const padLocals = () => locals.filter((L) => L.dev !== "kbm" && L.connected);
function renderAssist() {
  const pl = padLocals();
  $("assist-box").hidden = !pl.length;
  if (!pl.length) return;
  const on = pl.every((L) => L.assist), req = pl.some((L) => L.assistReq);
  $("assist-btn").textContent = on ? "Turn off aim assist" : req ? "Waiting for the host..." : "Ask the host for aim assist";
  $("assist-btn").disabled = req && !on;
  $("assist-state").textContent = on ? "Aim assist is on for your controller." : req ? "The host can approve it in their Esc menu." : "Aim assist helps controller players aim. The host has to approve it.";
}
$("assist-btn").addEventListener("click", () => {
  const pl = padLocals();
  const on = pl.every((L) => L.assist);
  for (const L of pl) send(L, { t: "assist", f: !on });
});
function renderAssistList(rows) {
  $("assist-host").hidden = !rows.length;
  $("assist-list").replaceChildren(...rows.flatMap((r) => {
    const name = document.createElement("span");
    name.className = "bind-name";
    name.textContent = r.n;
    const st = document.createElement("span");
    st.textContent = r.on ? "on" : "asking";
    const btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = r.on ? "Turn off" : "Approve";
    btn.addEventListener("click", () => sendHost({ t: "assistok", n: r.i, f: !r.on }));
    return [name, st, btn];
  }));
}

// assistTarget finds the enemy nearest the crosshair, within a small cone,
// that L can see: its angle off the crosshair and the yaw and pitch to it.
const ASSIST_CONE = 0.16; // radians, about 9 degrees
function assistTarget(L) {
  const me = L.me;
  const eye = new THREE.Vector3(me.pos.x, me.pos.y + P.eye, me.pos.z);
  const aim = aimDir(me.yaw, me.pitch);
  let best = null;
  for (const [id, av] of avatars) {
    if (id === L.id || !av.alive || !isFoe(L, id)) continue;
    const p = av.group.position;
    const d = new THREE.Vector3(p.x - eye.x, p.y + 1.1 - eye.y, p.z - eye.z);
    const dist = d.length();
    if (dist < 1 || dist > 70) continue;
    d.multiplyScalar(1 / dist);
    const ang = Math.acos(Math.max(-1, Math.min(1, d.x * aim.x + d.y * aim.y + d.z * aim.z)));
    if (ang > ASSIST_CONE || (best && ang > best.ang)) continue;
    if (rayLevel(eye, d, dist) < dist - 0.6) continue;
    best = { ang, yaw: Math.atan2(-d.x, -d.z), pitch: Math.asin(d.y) };
  }
  return best;
}

// setHealthBar shows hp over a player's head (hidden when hp < 0).
function setHealthBar(av, hp) {
  if (hp === av.hp) return;
  av.hp = hp;
  const [bg, fill, over] = av.bar;
  const show = hp >= 0 && hp !== undefined;
  bg.visible = fill.visible = over.visible = show;
  if (!show) return;
  const base = Math.max(0, Math.min(100, hp)) / 100;
  // sprites face the camera, so the bar is left-aligned by moving each
  // sprite's anchor: its left edge stays half a unit left of the middle
  fill.scale.x = Math.max(0.001, base);
  fill.center.x = 0.5 / fill.scale.x;
  fill.material.color.setHex(base > 0.6 ? 0x4cff7a : base > 0.3 ? 0xffd34c : 0xff4c3a);
  const extra = Math.max(0, Math.min(100, hp - 100)) / 100;
  over.visible = extra > 0;
  over.scale.x = Math.max(0.001, extra);
  over.center.x = 0.5 / over.scale.x;
}

// isFoe says whether player id is an enemy of local player L (teammates and,
// in zombies, other survivors aren't).
function isFoe(L, id) {
  const me = names.get(L.id) || {}, o = names.get(id) || {};
  if (scores.mode === "zombies") return !!me.z !== !!o.z;
  if (me.tm && o.tm === me.tm) return false;
  return true;
}

// Host lock-on (off unless the host turns it on in Host settings): while
// the host holds right-click, the aim snaps to the nearest enemy (the head
// with the Longshot), enemies show through walls, and the server lets the
// host's shots pass through walls.
function lockOn(L) {
  const me = L.me;
  const eye = new THREE.Vector3(me.pos.x, me.pos.y + P.eye, me.pos.z);
  let best = null, bestD = Infinity;
  for (const [id, av] of avatars) {
    if (id === L.id || !av.alive || locals.some((x) => x.id === id) || !isFoe(L, id)) continue;
    const p = av.group.position;
    const d = new THREE.Vector3(p.x - eye.x, p.y + (me.w === 6 ? 1.62 : 1.1) - eye.y, p.z - eye.z);
    const dist = d.length();
    if (dist < 0.5 || dist >= bestD) continue;
    bestD = dist;
    best = d.multiplyScalar(1 / dist);
  }
  if (!best) return;
  me.yaw = Math.atan2(-best.x, -best.z);
  me.pitch = Math.asin(best.y);
}
// updateXray shows enemies through walls while any local player holds lock-on.
function updateXray() {
  const on = locals.some((L) => L.lockOn);
  for (const [id, av] of avatars) {
    const want = on && !locals.some((x) => x.id === id);
    if (av.xray === want) continue;
    av.xray = want;
    av.group.traverse((o) => {
      if (!o.isMesh || o === av.aura) return;
      o.material.depthTest = !want;
      o.renderOrder = want ? 10 : 0;
    });
  }
}

// applyAssist returns how much to scale the look speed, and turns the aim
// toward the target when the player is moving or aiming.
function applyAssist(L, moving, dt) {
  if (!L.assist || !L.me.alive) return 1;
  const k = (rules && rules.assistStrength) || 0.5;
  const t = assistTarget(L);
  if (!t) return 1;
  if (moving) {
    const pull = k * 2.2 * dt * (1 - t.ang / ASSIST_CONE * 0.5);
    let dy = t.yaw - L.me.yaw;
    dy = Math.atan2(Math.sin(dy), Math.cos(dy));
    L.me.yaw += Math.sign(dy) * Math.min(Math.abs(dy), pull);
    const dp = t.pitch - L.me.pitch;
    L.me.pitch += Math.sign(dp) * Math.min(Math.abs(dp), pull * 0.7);
  }
  return 1 - 0.45 * k; // stickier aim over a target
}

// ---------- Longshot scope ----------
const SCOPE = 0.22; // the scope narrows the view to this much of normal
function zoomScale(L) { return L.camera.fov / (L.baseFov || L.camera.fov); }
// updateZoom eases the camera in and out of the scope while the Longshot is
// out and the scope button is held.
function updateZoom(L, dt) {
  const want = L.zoomHeld && L.me.alive && L.me.w === 6 && !menuOpen ? 1 : 0;
  const z = want ? Math.min(1, (L.zoom || 0) + dt * 8) : Math.max(0, (L.zoom || 0) - dt * 10);
  if (z !== L.zoom) {
    L.zoom = z;
    L.camera.fov = L.baseFov * (1 - (1 - SCOPE) * z);
    L.camera.updateProjectionMatrix();
  }
  L.viewModel.visible = z < 0.5;
  L.hud.classList.toggle("scoped", z > 0.5);
  L.hud.classList.toggle("sniper", L.me.alive && L.me.w === 6);
}

// ---------- arena vote ----------
let arenas = [];   // [{key, name}] from the server
let votes = {};    // arena key -> votes for the next match
let myVote = "";   // this PC's vote ("" for none)
function castVote(key) {
  myVote = myVote === key ? "" : key; // pick again to take the vote back
  for (const L of locals) if (L.connected) send(L, { t: "vote", map: myVote });
  renderVotes();
}
// stepVote moves this PC's vote to the next or previous arena (controllers)
function stepVote(dir) {
  if (!arenas.length) return;
  const i = arenas.findIndex((a) => a.key === myVote);
  const n = arenas[((i < 0 ? (dir > 0 ? -1 : 0) : i) + dir + arenas.length) % arenas.length];
  myVote = "";
  castVote(n.key);
}
function renderVotes() {
  $("vote-box").hidden = !arenas.length;
  $("sb-vote").hidden = !arenas.length || !scores.vote;
  $("start-now").hidden = !isHost;
  for (const row of ["vote-row", "sb-vote-row"]) $(row).replaceChildren(...arenas.map((a, idx) => {
    const b = document.createElement("button");
    b.type = "button";
    b.classList.toggle("mine", myVote === a.key);
    const n = votes[a.key] || 0;
    const title = document.createElement("b");
    title.textContent = `${idx + 1}. ${a.name}`;
    const sub = document.createElement("small");
    sub.textContent = `${n} vote${n === 1 ? "" : "s"}${level && level.key === a.key ? " · playing now" : ""}${myVote === a.key ? " · your vote" : ""}`;
    b.append(title, sub);
    b.addEventListener("click", () => castVote(a.key));
    return b;
  }));
}
$("start-now").addEventListener("click", () => sendHost({ t: "startnow" }));

// ---------- controller button settings ----------
let bindWait = null; // { key, until } while waiting for a button
let startCancelledBind = false;
function renderBinds() {
  const box = $("pad-binds");
  box.replaceChildren();
  for (const a of PAD_ACTIONS) {
    const name = document.createElement("span");
    name.className = "bind-name";
    name.textContent = a.name;
    const cur = document.createElement("span");
    for (const b of binds[a.key]) { const k = document.createElement("kbd"); k.textContent = padButtonName(b); cur.append(k, " "); }
    if (!binds[a.key].length) cur.textContent = "none";
    const btn = document.createElement("button");
    btn.type = "button";
    const waiting = bindWait && bindWait.key === a.key;
    btn.textContent = waiting ? "Press a button..." : "Change";
    btn.classList.toggle("listening", !!waiting);
    btn.addEventListener("click", () => {
      if (bindWait && bindWait.key === a.key) { endBindWait("Not changed."); return; }
      bindWait = { key: a.key, until: performance.now() + 8000 };
      $("pad-bind-msg").textContent = `Press the controller button for ${a.name}. Start cancels.`;
      renderBinds();
    });
    box.append(name, cur, btn);
  }
  renderPadKeys();
}
function endBindWait(msg) {
  bindWait = null;
  $("pad-bind-msg").textContent = msg || "";
  renderBinds();
}
// setBind gives action key button b alone. Any other action that used b
// takes this action's old buttons, so no action is left without one.
function setBind(key, b) {
  const old = binds[key];
  for (const a of PAD_ACTIONS) {
    if (a.key === key || !binds[a.key].includes(b)) continue;
    binds[a.key] = binds[a.key].filter((x) => x !== b);
    if (!binds[a.key].length) binds[a.key] = old.filter((x) => x !== b);
  }
  binds[key] = [b];
  settings.padBinds = binds;
  saveSettings();
  const a = PAD_ACTIONS.find((x) => x.key === key);
  endBindWait(`${a.name} is now ${padButtonName(b)}.`);
}
function renderPadKeys() {
  const names = (k) => binds[k].map(padButtonName).join(" or ") || "none";
  const line = [["Left stick", "move"], ["Right stick", "aim"], [names("fire"), "fire"], [names("jump"), "jump"],
    [names("run"), "run"], [names("next"), "next weapon"], [names("prev"), "previous weapon"], [names("scores"), "scores"], ["Menu / Options", "menu"]];
  $("pad-keys").replaceChildren(...line.map(([k, what]) => {
    const s = document.createElement("span");
    const kb = document.createElement("kbd");
    kb.textContent = k;
    s.append(kb, " " + what);
    return s;
  }));
}
$("pad-binds-reset").addEventListener("click", () => {
  binds = Object.fromEntries(PAD_ACTIONS.map((a) => [a.key, a.def.slice()]));
  delete settings.padBinds;
  saveSettings();
  endBindWait("Controller buttons are back to normal.");
});
setInterval(() => { if (bindWait && performance.now() > bindWait.until) endBindWait("Not changed: no button was pressed."); }, 500);
renderBinds();

// ---------- menu ----------
function bindRange(id, key, fmt, apply) {
  const el = $(id), out = $(id + "-v");
  el.value = settings[key];
  const upd = () => { settings[key] = +el.value; out.textContent = fmt(settings[key]); apply && apply(); saveSettings(); };
  el.addEventListener("input", upd);
  out.textContent = fmt(settings[key]);
}
bindRange("sens", "sens", (v) => v.toFixed(1));
bindRange("padsens", "padSens", (v) => v.toFixed(1));
bindRange("fov", "fov", (v) => v + "°", resize);
bindRange("vol", "vol", (v) => Math.round(v * 100) + "%", () => sfx.setVolume(settings.vol));
sfx.setVolume(settings.vol);
for (const [id, key] of [["invert", "invert"], ["padinvert", "padInvert"]]) {
  $(id).checked = settings[key];
  $(id).addEventListener("change", () => { settings[key] = $(id).checked; saveSettings(); });
}
$("fullscreen").addEventListener("click", () => {
  if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen();
});
function setBotsSelect(n) {
  const sel = $("bots");
  if (![...sel.options].some((o) => +o.value === n)) sel.append(new Option(`Fill up to ${n} players`, n));
  sel.value = String(n);
}
$("bots").addEventListener("change", () => sendHost({ t: "bots", n: +$("bots").value }));

// host match settings: weapons, respawn and health for everyone
const weaponKeys = ["scatter", "havoc", "arc", "lance", "ion", "longshot", "grenade", "smg", "bow", "bazooka", "paint", "ice", "laser"];
function setRulesUI(r) {
  rules = r;
  $("r-map").value = r.map || "starfall";
  $("r-size").value = r.mapSize || "small";
  $("r-fallgun").checked = !!r.fallDropsGun;
  $("r-falldmg").value = String(r.fallDamage || 0);
  $("r-start").value = r.startWeapons;
  for (const k of weaponKeys) $("r-w-" + k).checked = !(r.off || []).includes(k);
  setSelectNear("r-damage", r.damage);
  $("r-ammo").checked = !!r.infiniteAmmo;
  setSelectNear("r-respawn", r.respawnDelay);
  setSelectNear("r-shield", r.spawnShield || 2);
  $("r-mode").value = r.mode || "ffa";
  $("r-fall").checked = !r.fallNoPenalty;
  setSelectNear("r-grenade", r.grenadeDamage || 1);
  setSelectNear("r-health", r.startHealth);
  setSelectNear("r-armor", r.startArmor);
  $("r-hp-pickups").checked = !!r.healthPickups;
  $("r-ar-pickups").checked = !!r.armorPickups;
  setSelectNear("r-run", r.runSpeed || 1.4);
  $("r-double").checked = !!r.doubleJump;
  $("r-streaks").checked = !r.streaksOff;
  $("r-lockon").checked = !!r.hostLockOn;
  setSelectNear("r-assist", r.assistStrength || 0.5);
  setSelectNear("r-gravity", r.gravity || 1);
}
function setSelectNear(id, v) {
  const sel = $(id);
  if (![...sel.options].some((o) => +o.value === +v)) sel.append(new Option(String(v), v));
  sel.value = String(v);
}
function collectRules() {
  return {
    map: $("r-map").value,
    mapSize: $("r-size").value,
    fallDropsGun: $("r-fallgun").checked,
    fallDamage: Math.max(0, Math.min(200, Math.round(+$("r-falldmg").value) || 0)),
    startWeapons: $("r-start").value,
    off: weaponKeys.filter((k) => !$("r-w-" + k).checked),
    damage: +$("r-damage").value,
    infiniteAmmo: $("r-ammo").checked,
    respawnDelay: +$("r-respawn").value,
    spawnShield: +$("r-shield").value,
    mode: $("r-mode").value,
    fallNoPenalty: !$("r-fall").checked,
    grenadeDamage: +$("r-grenade").value,
    startHealth: +$("r-health").value,
    startArmor: +$("r-armor").value,
    healthPickups: $("r-hp-pickups").checked,
    armorPickups: $("r-ar-pickups").checked,
    runSpeed: +$("r-run").value,
    doubleJump: $("r-double").checked,
    streaksOff: !$("r-streaks").checked,
    hostLockOn: $("r-lockon").checked,
    assistStrength: +$("r-assist").value,
    gravity: +$("r-gravity").value,
  };
}
for (const n of $("rules-box").querySelectorAll("select, input")) {
  n.addEventListener("change", () => sendHost({ t: "rules", rules: collectRules() }));
}
$("r-default").addEventListener("click", () => sendHost({
  t: "rules", rules: { map: $("r-map").value, mapSize: $("r-size").value, fallDropsGun: false, fallDamage: 0, startWeapons: "blaster", off: [], damage: 1, infiniteAmmo: false, respawnDelay: 1, spawnShield: 2, mode: "ffa", fallNoPenalty: false, grenadeDamage: 1, startHealth: 100, startArmor: 0, healthPickups: true, armorPickups: true, runSpeed: 1.4, doubleJump: false, gravity: 1, streaksOff: false, assistStrength: 0.5, hostLockOn: false },
}));

// Character: color, hat and body for the player who opened the menu.
// Saved per player slot on this PC.
function lookFor(L) {
  const lk = (settings.looks || [])[L.idx] || {};
  return { h: typeof lk.h === "number" ? lk.h : -1, hat: lk.hat | 0, body: lk.body | 0, chest: typeof lk.chest === "number" && Number.isFinite(lk.chest) ? Math.max(0, Math.min(10, lk.chest)) : 0.3 };
}
function lookLocal() { return menuBy && locals.includes(menuBy) ? menuBy : primary(); }
function setLook(change) {
  const L = lookLocal();
  const looks = settings.looks || (settings.looks = []);
  looks[L.idx] = Object.assign(lookFor(L), change);
  saveSettings();
  renderLook();
  if (L.connected) send(L, { t: "look", look: looks[L.idx] });
}
function renderLook() {
  const L = lookLocal(), lk = lookFor(L);
  $("look-who").textContent = split ? "for " + L.name : "";
  for (const b of $("look-colors").children) b.classList.toggle("on", +b.dataset.h === lk.h);
  $("look-hat").value = String(lk.hat);
  $("look-body").value = String(lk.body);
  $("look-chest").value = String(lk.chest);
  $("look-chest-row").hidden = lk.body !== 1;
}
{
  const auto = document.createElement("button");
  auto.type = "button"; auto.dataset.h = "-1"; auto.textContent = "Auto"; auto.title = "Let the game pick";
  $("look-colors").append(auto, ...LOOK_HUES.map((h) => {
    const b = document.createElement("button");
    b.type = "button"; b.dataset.h = String(h); b.className = "swatch";
    b.style.background = "#" + hueColor(h).getHexString();
    b.setAttribute("aria-label", "Color " + Math.round(h * 360));
    return b;
  }));
  $("look-colors").addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (b) setLook({ h: +b.dataset.h });
  });
  $("look-hat").append(...HAT_NAMES.map((n, i) => new Option(n, String(i))));
  $("look-body").append(...BODY_NAMES.map((n, i) => new Option(n, String(i))));
  $("look-hat").addEventListener("change", () => setLook({ hat: +$("look-hat").value }));
  $("look-body").addEventListener("change", () => setLook({ body: +$("look-body").value }));
  $("look-chest").addEventListener("change", () => setLook({ chest: +$("look-chest").value }));
  $("look-box").addEventListener("toggle", renderLook);
}

// Respawn: sends the player who opened the menu back to a spawn point,
// for when they're stuck. The server allows it once every 10 seconds; it
// isn't a death.
$("respawn-btn").addEventListener("click", () => {
  const L = menuBy && menuBy.connected ? menuBy : locals.find((x) => x.connected);
  if (!L) return;
  send(L, { t: "unstick" });
  openMenu(false);
  if (L === kbmLocal) requestLock();
});

// End game: host only, and a second press confirms
let endArmedUntil = 0;
$("end-game").addEventListener("click", () => {
  const btn = $("end-game");
  if (performance.now() < endArmedUntil) {
    sendHost({ t: "end" });
    btn.textContent = "Ending the game...";
    btn.disabled = true;
    return;
  }
  endArmedUntil = performance.now() + 4000;
  btn.textContent = "Press again to end the game for everyone";
  btn.classList.add("armed");
  setTimeout(() => {
    if (performance.now() >= endArmedUntil) { btn.textContent = "End game"; btn.classList.remove("armed"); }
  }, 4100);
});

$("name").value = settings.name;
if (split) {
  $("name-row").hidden = true;
}
$("play").addEventListener("click", () => {
  sfx.initAudio();
  if (!split) {
    const n = $("name").value.trim().slice(0, 15);
    if (n) { settings.name = n; locals[0].name = n; }
    saveSettings();
  }
  if (anyConnected()) {
    openMenu(false);
    if (kbmLocal && !split) requestLock();
    else if (kbmLocal && split) { requestLock(); }
    return;
  }
  if (!split && !locals[0].name) { setMenuMsg("Type a name first."); $("name").focus(); return; }
  ended = false;
  for (const L of locals) connect(L);
});
$("name").addEventListener("keydown", (e) => { if (e.key === "Enter") $("play").click(); });

// ---------- main loop ----------
// Falling stops here. It has to be under the server's fall limit (see
// fallLimit in arena/starfall.go), or the server never sees the fall.
const FALL_STOP = -25;
let lastFrame = now();
let arcSoundAt = 0;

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
    present.add(pb.i);
    const pa = prev.get(pb.i) || pb;
    const av = avatar(pb.i);
    const L = localById(pb.i);
    const alive = L ? L.me.alive : pb.a && pa.a;
    av.alive = alive;
    av.group.visible = alive;
    av.crown.visible = alive && pb.i === leaderId;
    av.aura.visible = alive && (!!pb.o || !!pb.s || !!pb.pz || !!pb.c || !!pb.v);
    setHealthBar(av, alive && !L ? pb.h : -1);
    if (av.aura.visible) {
      // red Overdrive, blue spawn/pause protection, green poison, white-blue ice
      const guard = pb.s || pb.pz;
      av.aura.material.color.setHex(pb.o ? 0xff3a2a : guard ? 0x5fd8ff : pb.v ? 0x6bff2e : 0xb8ecff);
      av.aura.material.opacity = pb.o || guard || pb.v ? 0.22 : Math.min(0.5, 0.15 + 0.05 * pb.c);
    }
    if (!alive) { if (av.beam) av.beam.visible = false; continue; }
    if (L) {
      // players on this PC are drawn where they really are, without delay
      av.group.position.copy(L.me.pos);
      av.group.rotation.y = L.me.yaw;
      av.arm.rotation.x = L.me.pitch;
    } else {
      const jump = Math.hypot(pb.p[0] - pa.p[0], pb.p[2] - pa.p[2]) > 6; // teleport
      const t = jump ? 1 : f;
      av.group.position.set(pa.p[0] + (pb.p[0] - pa.p[0]) * t, pa.p[1] + (pb.p[1] - pa.p[1]) * t, pa.p[2] + (pb.p[2] - pa.p[2]) * t);
      let dy = pb.y - pa.y;
      if (dy > Math.PI) dy -= 2 * Math.PI;
      if (dy < -Math.PI) dy += 2 * Math.PI;
      av.group.rotation.y = pa.y + dy * t;
      av.arm.rotation.x = pa.x + (pb.x - pa.x) * t;
    }
    const w = L ? L.me.w : pb.w;
    if (av.gunIdx !== w) {
      if (av.gun) av.arm.remove(av.gun);
      av.gun = makeGun(w);
      av.gun.traverse((o) => { if (o.isMesh) o.castShadow = true; });
      av.arm.add(av.gun);
      av.gunIdx = w;
    }
    av.firing = !L && pb.f && pb.w === 3;
    av.charge = !L && pb.w === LASER ? pb.g || 0 : 0;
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
    if (av.crown.visible) av.crown.rotation.y = t * 1.2;
    if (av.charge > 0 && av.gun) { // a growing glow warns that a big shot is coming
      const o = av.gun.localToWorld(new THREE.Vector3(0, 0.03, -0.95));
      chargeGlow([o.x, o.y, o.z], av.charge);
      if (t > (av.chargeSound || 0)) { sfx.play("charge", [p.x, p.y, p.z], 0.8, av.charge); av.chargeSound = t + 0.2; }
    }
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

// chargeGlow draws one frame of the ball of light at a charging muzzle.
function chargeGlow(pos, c) {
  const m = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color: c >= 1 ? 0xffffff : W[LASER].color, transparent: true, opacity: 0.6, blending: THREE.AdditiveBlending, depthWrite: false }));
  m.position.set(...pos);
  m.scale.setScalar(0.5 + c * 2.5 + Math.random() * 0.4);
  addEffect(m, 0.05);
}

function localFire(L, t) {
  const w = W[L.me.w], me = L.me;
  const firing = L.firing || L.padFire;
  if (me.w === LASER) { // the server charges it and fires on release
    if (firing && me.charge > 0 && me.alive) {
      const o = muzzleWorld(L);
      L.recoil = Math.max(L.recoil, me.charge * 0.25 * Math.random());
      chargeGlow([o.x, o.y, o.z], me.charge * 0.5);
      if (t > (L.chargeSoundAt || 0)) { sfx.play("charge", null, 0.7, me.charge); L.chargeSoundAt = t + 0.2; }
    }
    return;
  }
  if (me.w === BAZOOKA && me.reload > 0) return;
  if (!w || !firing || !me.alive || t < me.nextFire || me.am[me.w] <= 0 || scores.over) return;
  me.nextFire = t + w.refire;
  L.recoil = Math.min(1, L.recoil + (me.w === 4 || me.w === 6 || me.w === BAZOOKA ? 1 : me.w === SMG ? 0.1 : me.w === 1 || me.w === 2 ? 0.7 : me.w === 3 ? 0.08 : 0.25));
  L.muzzle.material.color.set(w.color);
  L.muzzle.visible = true;
  L.muzzleUntil = t + 0.05;
  if (me.w === 3) {
    const o = muzzleWorld(L);
    const d = aimDir(me.yaw, me.pitch);
    const eye = new THREE.Vector3(me.pos.x, me.pos.y + P.eye, me.pos.z);
    const end = arcEnd(eye, d, w.range, L.id);
    beam([o.x, o.y, o.z], [end.x, end.y, end.z], w.color, 0, 0.06, 0.45);
    if (t > arcSoundAt) { sfx.play("arc"); arcSoundAt = t + 0.1; }
  } else {
    playShot(L.id, w.key);
    if (L.dev !== "kbm") rumble(L, me.w === BAZOOKA ? 1 : me.w === 4 || me.w === 2 ? 0.7 : 0.25, me.w === 4 ? 160 : 60);
  }
}

// stepPlayer moves one local player for this frame.
function stepPlayer(L, pads, t, dt) {
  const me = L.me;
  let pad = { mx: 0, mz: 0, jump: false, active: false };
  if (L.dev !== "kbm") pad = readPad(L, pads, dt);
  if (!L.connected) return;
  if (me.alive && menuOpen) {
    // paused: no movement, look or fire input, but gravity, collisions and
    // jump pads keep running, so a player who paused mid-air falls to the
    // ground (and the position below keeps going to the server)
    me.jumpHeld = false;
    L.jumpPress = false;
    walk(me, 0, 0, false, dt, false);
    if (me.pos.y < FALL_STOP) me.pos.y = FALL_STOP;
  } else if (me.alive && !menuOpen) {
    let fwd = 0, side = 0, jump = false, run = false;
    if (L === kbmLocal && locked && !chatting) {
      run = keys.has("ShiftLeft") || keys.has("ShiftRight");
      fwd = (keys.has("KeyW") || keys.has("ArrowUp") ? 1 : 0) - (keys.has("KeyS") || keys.has("ArrowDown") ? 1 : 0);
      side = (keys.has("KeyD") || keys.has("ArrowRight") ? 1 : 0) - (keys.has("KeyA") || keys.has("ArrowLeft") ? 1 : 0);
      jump = keys.has("Space");
    }
    if (!fwd && !side) { fwd = -pad.mz; side = pad.mx; }
    jump = jump || pad.jump;
    run = run || pad.run;
    let fx = -Math.sin(me.yaw) * fwd + Math.cos(me.yaw) * side;
    let fz = -Math.cos(me.yaw) * fwd - Math.sin(me.yaw) * side;
    const l = Math.hypot(fx, fz);
    if (l > 0) { fx /= l; fz /= l; }
    const pressed = L.jumpPress;
    L.jumpPress = false;
    const ev = walk(me, fx, fz, jump, dt, run, pressed);
    if (ev.jump) sfx.play("jump");
    if (ev.pad) sfx.play("pad");
    if (ev.land) sfx.play("land");
    if (me.pos.y < FALL_STOP) me.pos.y = FALL_STOP;
    L.lockOn = !!(L.host && rules && rules.hostLockOn && L.zoomHeld && !menuOpen);
    if (L.lockOn) lockOn(L);
    localFire(L, t);
  } else if (!me.alive) {
    me.vel.x *= 0.95; me.vel.z *= 0.95; // drift down after dying
    L.jumpPress = false;
  }
  // glide the camera up steps instead of popping up each one
  if (me.stepped) { L.viewOff = Math.max(-1, L.viewOff - me.stepped); me.stepped = 0; }
  L.viewOff *= Math.exp(-dt * 14);
  if (Math.abs(L.viewOff) < 1e-3) L.viewOff = 0;
  if (t - L.lastSend > 1 / 30) {
    L.lastSend = t;
    send(L, {
      t: "in", p: [me.pos.x, me.pos.y, me.pos.z], v: [me.vel.x, me.vel.y, me.vel.z],
      yaw: me.yaw, pitch: me.pitch, g: me.onGround, w: me.w, f: (L.firing || L.padFire) && me.alive && !menuOpen,
      vt: serverNow() - INTERP, sn: me.sn, l: !!L.lockOn, pz: pausedNow(),
    });
  }
}

function placeCamera(L, dt) {
  const me = L.me, cam = L.camera;
  const eyeY = me.alive ? (P ? P.eye : 1.6) : 0.4;
  cam.position.set(me.pos.x, me.pos.y + eyeY + L.viewOff, me.pos.z);
  L.shake *= Math.pow(0.02, dt);
  L.hurtFlash *= Math.pow(0.1, dt);
  cam.rotation.set(me.pitch + (Math.random() - 0.5) * L.shake * 0.1, me.yaw + (Math.random() - 0.5) * L.shake * 0.1, me.alive ? 0 : 0.4);
  setViewGun(L, me.w);
  const speed = Math.hypot(me.vel.x, me.vel.z);
  if (me.onGround) L.bob += dt * speed * 1.2;
  L.recoil *= Math.pow(0.002, dt);
  const sway = me.onGround ? Math.min(speed / 8, 1) : 0.2;
  L.viewModel.position.set(0.26 + Math.cos(L.bob) * 0.012 * sway, -0.26 + Math.abs(Math.sin(L.bob)) * 0.015 * sway - L.recoil * 0.02, -0.55 + L.recoil * 0.08);
  L.viewModel.rotation.set(L.recoil * 0.15, 0, 0);
  L.muzzle.position.set(0.26, -0.23, -1.15);
  if (now() > L.muzzleUntil) L.muzzle.visible = false;
}

function frame() {
  requestAnimationFrame(frame);
  const t = now();
  const dt = Math.min(0.05, t - lastFrame);
  lastFrame = t;
  const pads = allPads();
  menuPads(pads);
  if (level && P) {
    for (const L of locals) { stepPlayer(L, pads, t, dt); updateZoom(L, dt); }
    const rt = serverNow() - INTERP;
    interpPlayers(rt);
    animateAvatars(dt, t);
    updateXray();

    // projectiles: extrapolate from the newest snapshot
    const last = snaps[snaps.length - 1];
    const live = new Set();
    if (last) {
      const ahead = Math.min(0.1, serverNow() - last.tm);
      for (const pr of last.pr) {
        live.add(pr.i);
        const m = projMesh(pr.i, pr.w);
        m.position.set(pr.p[0] + pr.v[0] * ahead, pr.p[1] + pr.v[1] * ahead, pr.p[2] + pr.v[2] * ahead);
        if (m.userData.aim) m.lookAt(m.position.x - pr.v[0], m.position.y - pr.v[1], m.position.z - pr.v[2]);
        const tr = m.userData.trail;
        if (tr) {
          if (t - m.userData.lastTrail > tr.every) {
            m.userData.lastTrail = t;
            const puff = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color: tr.color, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
            puff.position.copy(m.position);
            addEffect(puff, tr.life, (tt) => { puff.scale.setScalar(tr.size * (1 + tt)); puff.material.opacity = (1 - tt) * 0.6; });
          }
        } else if (m.userData.ion) {
          if (t - m.userData.lastTrail > 0.03) {
            m.userData.lastTrail = t;
            const puff = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color: 0x6b8cff, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
            puff.position.copy(m.position);
            addEffect(puff, 0.2, (tt) => { puff.scale.setScalar(1.5 - tt); puff.material.opacity = (1 - tt) * 0.7; });
          }
        } else if (t - m.userData.lastTrail > 0.02) {
          m.userData.lastTrail = t;
          const puff = new THREE.Mesh(sparkGeo, new THREE.MeshBasicMaterial({ color: 0xffa060, transparent: true, blending: THREE.AdditiveBlending, depthWrite: false }));
          puff.position.copy(m.position);
          addEffect(puff, 0.4, (tt) => { puff.scale.setScalar(1 + tt * 4); puff.material.opacity = (1 - tt) * 0.6; puff.material.color.setHSL(0.07, 0.8, 0.6 - tt * 0.5); });
        }
      }
    }
    for (const [id, m] of projMeshes) if (!live.has(id)) { scene.remove(m); projMeshes.delete(id); }

    for (const sp of spinners) { sp.m.rotation.x += sp.rx * dt; sp.m.rotation.y += sp.ry * dt; }

    // items and pads
    itemMeshes.forEach((im) => {
      if (!im) return;
      const near = inDrawRange(im.mesh.position);
      im.mesh.visible = im.on && near;
      im.base.visible = near;
      if (!im.mesh.visible) return;
      im.mesh.userData.inner.rotation.y = t * 1.5 + im.phase;
      im.mesh.userData.inner.position.y = (im.mesh.userData.baseY ??= im.mesh.userData.inner.position.y) + Math.sin(t * 2 + im.phase) * 0.12;
    });
    for (const g of padGroups) g.visible = inDrawRange(g.position);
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

  for (const L of locals) placeCamera(L, dt);
  const ear = primary();
  sfx.setListener(ear.camera.position.x, ear.camera.position.y, ear.camera.position.z, ear.me.yaw);
  $("clock").textContent = scores.mode === "zombies" && !scores.over ? `Wave ${scores.wave || 1}` : fmtTime(scoreClockBase.left - (now() - scoreClockBase.at));

  // one view per player; each hides their own body and the others' guns
  const H = window.innerHeight;
  renderer.shadowMap.needsUpdate = true;
  renderer.setScissorTest(split);
  for (const L of locals) {
    if (L.connected || !anyConnected()) updateHud(L);
    for (const O of locals) O.viewModel.visible = O === L && O.me.alive && O.connected;
    const own = avatars.get(L.id);
    const ownVisible = own ? own.group.visible : false;
    if (own) own.group.visible = false;
    const r = L.rect;
    renderer.setViewport(r.x, H - r.y - r.h, r.w, r.h);
    renderer.setScissor(r.x, H - r.y - r.h, r.w, r.h);
    followView(L.camera);
    renderer.render(scene, L.camera);
    if (own) own.group.visible = ownVisible;
  }
  renderer.setScissorTest(false);
}

// show the arena behind the menu before connecting
fetch("level.json").then((r) => r.json()).then((d) => {
  if (level) return;
  W = d.weapons; P = d.phys; level = d.level;
  buildLevel();
}).catch(() => {});
// handles for automated tests
window.__overcharge = { locals, me: locals[0].me, camera: locals[0].camera, avatars, splats, fire: (on) => { locals[0].firing = on; } };
renderPadStatus();
frame();
openMenu(true);
if (split) setMenuMsg(`${locals.length} players on this PC. Press Play to join the match together.`);
else if (settings.name && qs.get("name")) setMenuMsg("Click Play to join the match.");
