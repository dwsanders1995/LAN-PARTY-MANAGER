// Every sound in Overcharge is synthesized here with WebAudio, except the
// announcer's "Final WEAPON" line (final-weapon.mp3, computer-made speech).

let ctx = null;
let master = null;
let noiseBuf = null;
let volume = 0.6;
let listener = { x: 0, y: 0, z: 0, yaw: 0 };

export function initAudio() {
  if (ctx) {
    if (ctx.state === "suspended") ctx.resume();
    return;
  }
  ctx = new (window.AudioContext || window.webkitAudioContext)();
  master = ctx.createGain();
  master.gain.value = volume;
  const comp = ctx.createDynamicsCompressor();
  master.connect(comp).connect(ctx.destination);
  noiseBuf = ctx.createBuffer(1, ctx.sampleRate, ctx.sampleRate);
  const d = noiseBuf.getChannelData(0);
  for (let i = 0; i < d.length; i++) d[i] = Math.random() * 2 - 1;
  loadClip("finalWeapon", "final-weapon.mp3");
}

const clips = {};
function loadClip(name, url) {
  fetch(url).then((r) => r.arrayBuffer()).then((b) => ctx.decodeAudioData(b)).then((buf) => { clips[name] = buf; }).catch(() => {});
}

// playClip plays a recorded line at full volume wherever the player is. It
// returns false if the clip isn't ready.
export function playClip(name, gain = 1) {
  if (!ctx || !clips[name]) return false;
  const src = ctx.createBufferSource();
  src.buffer = clips[name];
  src.connect(out(null, gain));
  src.start();
  return true;
}

export function setVolume(v) {
  volume = v;
  if (master) master.gain.value = v;
}

export function setListener(x, y, z, yaw) {
  listener = { x, y, z, yaw };
}

// out returns a node to connect a sound to: panned and quieter with
// distance when the sound has a position.
function out(pos, gain = 1) {
  const g = ctx.createGain();
  g.gain.value = gain;
  if (!pos) {
    g.connect(master);
    return g;
  }
  const dx = pos[0] - listener.x, dy = pos[1] - listener.y, dz = pos[2] - listener.z;
  const dist = Math.hypot(dx, dy, dz);
  g.gain.value = gain / (1 + dist * dist * 0.004);
  // right vector of the listener is (cos yaw, 0, -sin yaw)
  const side = dist > 0.01 ? (dx * Math.cos(listener.yaw) - dz * Math.sin(listener.yaw)) / dist : 0;
  const pan = ctx.createStereoPanner();
  pan.pan.value = Math.max(-1, Math.min(1, side * 0.8));
  g.connect(pan).connect(master);
  return g;
}

function env(node, t, attack, peak, decay) {
  node.gain.setValueAtTime(0.0001, t);
  node.gain.exponentialRampToValueAtTime(peak, t + attack);
  node.gain.exponentialRampToValueAtTime(0.0001, t + attack + decay);
}

function tone(type, f0, f1, dur, peak, dest, delay = 0) {
  const t = ctx.currentTime + delay;
  const o = ctx.createOscillator();
  o.type = type;
  o.frequency.setValueAtTime(f0, t);
  o.frequency.exponentialRampToValueAtTime(Math.max(f1, 1), t + dur);
  const g = ctx.createGain();
  env(g, t, 0.005, peak, dur);
  o.connect(g).connect(dest);
  o.start(t);
  o.stop(t + dur + 0.05);
}

function noise(filterType, f0, f1, q, dur, peak, dest, delay = 0) {
  const t = ctx.currentTime + delay;
  const src = ctx.createBufferSource();
  src.buffer = noiseBuf;
  src.loop = true;
  const f = ctx.createBiquadFilter();
  f.type = filterType;
  f.Q.value = q;
  f.frequency.setValueAtTime(f0, t);
  f.frequency.exponentialRampToValueAtTime(Math.max(f1, 10), t + dur);
  const g = ctx.createGain();
  env(g, t, 0.004, peak, dur);
  src.connect(f).connect(g).connect(dest);
  src.start(t, Math.random());
  src.stop(t + dur + 0.05);
}

// wobble is a tone whose pitch shakes by depth Hz, rate times a second.
function wobble(type, f0, f1, dur, peak, depth, rate, dest, delay = 0) {
  const t = ctx.currentTime + delay;
  const o = ctx.createOscillator();
  o.type = type;
  o.frequency.setValueAtTime(f0, t);
  o.frequency.exponentialRampToValueAtTime(f1, t + dur);
  const lfo = ctx.createOscillator(), amount = ctx.createGain();
  lfo.frequency.value = rate;
  amount.gain.setValueAtTime(depth, t);
  amount.gain.linearRampToValueAtTime(0, t + dur);
  lfo.connect(amount).connect(o.frequency);
  const g = ctx.createGain();
  env(g, t, 0.008, peak, dur);
  o.connect(g).connect(dest);
  o.start(t); lfo.start(t);
  o.stop(t + dur + 0.05); lfo.stop(t + dur + 0.05);
}

const recipes = {
  blaster(d) {
    tone("square", 1400, 300, 0.09, 0.18, d);
    tone("sine", 700, 200, 0.07, 0.2, d);
  },
  scatter(d) {
    noise("lowpass", 4000, 300, 0.7, 0.32, 0.9, d);
    tone("sine", 140, 40, 0.25, 0.7, d);
  },
  havoc(d) {
    noise("bandpass", 600, 2400, 2, 0.35, 0.6, d);
    tone("sawtooth", 90, 60, 0.3, 0.25, d);
  },
  boom(d) {
    noise("lowpass", 1800, 80, 0.8, 0.9, 1.2, d);
    tone("sine", 90, 30, 0.7, 1.0, d);
  },
  arc(d) {
    tone("sawtooth", 110 + Math.random() * 30, 90, 0.07, 0.16, d);
    noise("highpass", 3000, 5000, 1, 0.05, 0.12, d);
  },
  ion(d) {
    tone("sine", 1200, 380, 0.09, 0.2, d);
    noise("bandpass", 2500, 900, 4, 0.07, 0.15, d);
  },
  pop(d) {
    noise("bandpass", 1800, 400, 2, 0.15, 0.4, d);
    tone("sine", 500, 120, 0.12, 0.2, d);
  },
  longshot(d) {
    noise("lowpass", 6000, 200, 0.7, 0.5, 1.1, d);
    tone("square", 180, 40, 0.3, 0.35, d);
    noise("bandpass", 3000, 800, 3, 0.25, 0.3, d, 0.05);
  },
  streak(d) {
    tone("square", 440, 440, 0.1, 0.2, d);
    tone("square", 660, 660, 0.1, 0.2, d, 0.1);
    tone("square", 880, 880, 0.25, 0.25, d, 0.2);
  },
  mark(d) {
    tone("sawtooth", 900, 900, 0.15, 0.25, d);
    tone("sawtooth", 900, 900, 0.15, 0.25, d, 0.3);
    tone("sawtooth", 900, 900, 0.15, 0.25, d, 0.6);
  },
  lance(d) {
    tone("sine", 2600, 120, 0.55, 0.45, d);
    noise("bandpass", 5000, 400, 3, 0.5, 0.35, d);
    tone("square", 300, 60, 0.3, 0.12, d);
  },
  smg(d) {
    noise("bandpass", 2600, 900, 1.2, 0.05, 0.5, d);
    tone("square", 240, 90, 0.05, 0.16, d);
  },
  bow(d) {
    tone("triangle", 190, 70, 0.16, 0.4, d);
    noise("bandpass", 1200, 4200, 3, 0.2, 0.25, d, 0.02);
  },
  bazooka(d) {
    noise("lowpass", 2500, 150, 0.8, 0.7, 1.1, d);
    tone("sawtooth", 120, 35, 0.6, 0.5, d);
    noise("bandpass", 500, 3000, 2, 0.6, 0.4, d, 0.08);
  },
  bigboom(d) {
    noise("lowpass", 1400, 40, 0.7, 1.8, 1.4, d);
    tone("sine", 70, 20, 1.5, 1.2, d);
    noise("lowpass", 700, 60, 0.8, 1.2, 0.8, d, 0.15);
  },
  paint(d) { tone("sine", 420, 130, 0.09, 0.35, d); noise("lowpass", 1500, 400, 1, 0.06, 0.25, d); },
  paintsplat(d) { noise("lowpass", 1800, 150, 3, 0.18, 0.6, d); tone("sine", 260, 70, 0.12, 0.25, d); },
  wipe(d) { noise("bandpass", 400, 3500, 2, 0.45, 0.3, d); },
  ice(d) {
    tone("sine", 2400, 1100, 0.14, 0.18, d);
    tone("triangle", 3300, 1900, 0.1, 0.1, d, 0.03);
    noise("highpass", 5000, 7000, 1, 0.12, 0.15, d);
  },
  shatter(d) {
    for (const [f, at] of [[3100, 0], [2300, 0.03], [3900, 0.06]]) tone("sine", f, f * 0.8, 0.12, 0.14, d, at);
    noise("highpass", 4000, 6000, 1, 0.12, 0.25, d);
  },
  freeze(d) { tone("sine", 1500, 500, 0.4, 0.22, d); noise("highpass", 3500, 6000, 2, 0.35, 0.15, d); },
  // the Laser Rifle's sounds follow its charge, 0-1
  charge(d, c = 0) { tone("sawtooth", 140 + 760 * c, 160 + 800 * c, 0.2, 0.05 + 0.08 * c, d); tone("sine", 280 + 1500 * c, 300 + 1600 * c, 0.2, 0.08, d); },
  laser(d, c = 0) {
    tone("sawtooth", 1900, 160 - 100 * c, 0.2 + 0.7 * c, 0.25 + 0.15 * c, d);
    noise("bandpass", 4000, 300, 2, 0.15 + 0.6 * c, 0.3 + 0.5 * c, d);
    if (c > 0.5) tone("sine", 110, 30, 0.9, 0.9 * c, d);
  },
  knife(d) { noise("highpass", 3000, 6000, 1, 0.1, 0.25, d); },
  grenade(d) { tone("sine", 300, 900, 0.16, 0.25, d); tone("sine", 1400, 1900, 0.05, 0.12, d, 0.14); }, // a slide-whistle "bloop"
  boing(d) { // a jaw-harp spring
    const f = 150 + Math.random() * 60;
    wobble("triangle", f, f * 2.1, 0.4, 0.5, f * 0.5, 22, d);
    wobble("sawtooth", f * 2, f * 4.2, 0.28, 0.1, f, 22, d);
  },
  splat(d) { // a clown horn, then a wet splat
    noise("lowpass", 900, 90, 0.8, 0.35, 0.7, d);
    wobble("sawtooth", 330, 290, 0.16, 0.35, 12, 30, d);
    wobble("sawtooth", 235, 165, 0.34, 0.4, 14, 26, d, 0.17);
    noise("bandpass", 1500, 250, 3, 0.22, 0.8, d, 0.46);
    tone("sine", 260, 60, 0.18, 0.4, d, 0.46);
  },
  jump(d) { tone("sine", 220, 420, 0.1, 0.12, d); },
  land(d) { noise("lowpass", 500, 100, 1, 0.08, 0.15, d); },
  pad(d) {
    tone("sine", 140, 700, 0.4, 0.4, d);
    tone("triangle", 280, 1400, 0.3, 0.15, d);
  },
  health(d) {
    tone("sine", 660, 660, 0.12, 0.3, d);
    tone("sine", 990, 990, 0.2, 0.3, d, 0.08);
  },
  mega(d) {
    for (let i = 0; i < 4; i++) tone("sine", 440 * (1 + i * 0.5), 440 * (1 + i * 0.5), 0.2, 0.25, d, i * 0.06);
  },
  armor(d) {
    tone("triangle", 300, 300, 0.25, 0.3, d);
    noise("bandpass", 2500, 2500, 8, 0.25, 0.3, d);
  },
  weapon(d) {
    tone("square", 220, 220, 0.08, 0.12, d);
    tone("square", 330, 330, 0.08, 0.12, d, 0.07);
    tone("square", 440, 440, 0.14, 0.12, d, 0.14);
  },
  ammo(d) { tone("square", 500, 500, 0.06, 0.1, d); tone("square", 700, 700, 0.06, 0.1, d, 0.05); },
  hit(d) { tone("sine", 1800, 1600, 0.05, 0.25, d); },
  hurt(d) { tone("sawtooth", 160, 80, 0.18, 0.25, d); noise("lowpass", 900, 200, 1, 0.15, 0.2, d); },
  die(d) {
    tone("sawtooth", 300, 40, 0.8, 0.3, d);
    noise("lowpass", 2000, 100, 1, 0.6, 0.5, d);
  },
  frag(d) {
    tone("sine", 880, 880, 0.12, 0.3, d);
    tone("sine", 1320, 1320, 0.25, 0.3, d, 0.1);
  },
  respawnItem(d) { tone("sine", 1200, 2400, 0.3, 0.08, d); },
  spawn(d) { noise("bandpass", 300, 3000, 2, 0.4, 0.3, d); tone("sine", 200, 800, 0.4, 0.12, d); },
  click(d) { tone("square", 900, 900, 0.03, 0.08, d); },
  over(d) {
    [523, 659, 784, 1046].forEach((f, i) => tone("triangle", f, f, 0.35, 0.25, d, i * 0.15));
  },
};

export function play(name, pos = null, gain = 1, arg = undefined) {
  if (!ctx || !recipes[name]) return;
  recipes[name](out(pos, gain), arg);
}
