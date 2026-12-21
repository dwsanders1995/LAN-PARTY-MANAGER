// Every sound in Overcharge is synthesized here with WebAudio, so the game
// ships no recorded audio.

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
  knife(d) { noise("highpass", 3000, 6000, 1, 0.1, 0.25, d); },
  grenade(d) { tone("sine", 600, 300, 0.12, 0.15, d); noise("lowpass", 800, 300, 1, 0.08, 0.1, d); },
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

export function play(name, pos = null, gain = 1) {
  if (!ctx || !recipes[name]) return;
  recipes[name](out(pos, gain));
}
