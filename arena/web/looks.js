// Character looks for Overcharge: the bodies and hats players pick in
// the Esc menu. Every body uses the same hitbox.
import * as THREE from "./lib/three.module.js";

export const BODY_NAMES = ["Male", "Female", "Nonbinary", "Robot", "Alien", "Furry"];
export const HAT_NAMES = ["No hat", "Cap", "Top hat", "Beanie", "Cowboy hat", "Horned helmet"];
export const LOOK_HUES = [0, 0.08, 0.15, 0.3, 0.45, 0.55, 0.66, 0.75, 0.85, 0.93];

// buildBody adds the torso and head for body type kind to group g and
// returns the height of the top of the head. chest (0-10) is the female
// body's chest slider: it shapes the armored chest plate.
export function buildBody(g, kind, color, suit, dark, visor, chest = 0) {
  const add = (geo, mat, x, y, z, sx = 1, sy = 1, sz = 1) => {
    const m = new THREE.Mesh(geo, mat);
    m.position.set(x, y, z);
    m.scale.set(sx, sy, sz);
    g.add(m);
    return m;
  };
  switch (kind) {
    case 1: { // female: slimmer torso, ponytail
      add(new THREE.CapsuleGeometry(0.27, 0.5, 6, 12), suit, 0, 1.12, 0, 1, 1, 0.9);
      // 0-1 keeps the original shape; above 1 the chest at slider 1 is scaled
      // up by the slider value, so 10 makes it 10x the size it is at 1.
      const c = Math.max(0, Math.min(10, Number.isFinite(chest) ? chest : 0));
      const base = Math.min(c, 1), grow = Math.max(c, 1);
      for (const x of [-0.11, 0.11]) {
        // a wider but still realistic range, so it reads on these chunky models
        add(new THREE.SphereGeometry(0.11, 12, 10), suit, x, 1.3, -0.17, (1 + base * 0.2) * grow, (0.85 + base * 0.15) * grow, (0.35 + base * 1.25) * grow);
      }
      add(new THREE.SphereGeometry(0.21, 16, 12), dark, 0, 1.62, 0);
      add(new THREE.BoxGeometry(0.28, 0.07, 0.1), visor, 0, 1.64, -0.16);
      add(new THREE.SphereGeometry(0.23, 16, 12, 0, Math.PI * 2, 0, Math.PI / 2), suit, 0, 1.64, 0.01);
      add(new THREE.CapsuleGeometry(0.07, 0.3, 4, 8), suit, 0, 1.45, 0.24);
      return { top: 1.86 };
    }
    case 2: { // nonbinary: medium build, swept hair, wraparound visor
      add(new THREE.CapsuleGeometry(0.3, 0.5, 6, 12), suit, 0, 1.12, 0);
      add(new THREE.SphereGeometry(0.22, 16, 12), dark, 0, 1.62, 0);
      add(new THREE.TorusGeometry(0.2, 0.035, 6, 20, Math.PI), visor, 0, 1.64, 0, 1, 1, 1).rotation.x = Math.PI / 2;
      add(new THREE.BoxGeometry(0.34, 0.1, 0.36), suit, 0.03, 1.82, 0, 1, 1, 1).rotation.z = -0.25;
      return { top: 1.86 };
    }
    case 3: { // robot: boxy, with an antenna
      add(new THREE.BoxGeometry(0.62, 0.66, 0.4), suit, 0, 1.12, 0);
      add(new THREE.BoxGeometry(0.4, 0.32, 0.36), dark, 0, 1.62, 0);
      add(new THREE.BoxGeometry(0.3, 0.08, 0.04), visor, 0, 1.64, -0.19);
      add(new THREE.CylinderGeometry(0.015, 0.015, 0.22, 6), dark, 0.1, 1.88, 0);
      add(new THREE.SphereGeometry(0.04, 8, 6), visor, 0.1, 2.0, 0);
      return { top: 1.78 };
    }
    case 4: { // alien: tall and slim, big head and eyes
      add(new THREE.CapsuleGeometry(0.24, 0.6, 6, 12), suit, 0, 1.1, 0);
      add(new THREE.SphereGeometry(0.26, 16, 12), dark, 0, 1.66, 0, 1, 1.25, 1);
      for (const x of [-0.1, 0.1]) add(new THREE.SphereGeometry(0.07, 10, 8), visor, x, 1.68, -0.21, 1, 0.7, 0.5);
      return { top: 1.98 };
    }
    case 5: { // furry: pointed ears, a snout and a fluffy tail
      add(new THREE.CapsuleGeometry(0.3, 0.5, 6, 12), suit, 0, 1.12, 0);
      add(new THREE.SphereGeometry(0.23, 16, 12), suit, 0, 1.62, 0);
      add(new THREE.SphereGeometry(0.1, 10, 8), dark, 0, 1.57, -0.2, 1, 0.8, 1.1);
      add(new THREE.SphereGeometry(0.03, 8, 6), dark, 0, 1.6, -0.31);
      for (const x of [-0.09, 0.09]) add(new THREE.SphereGeometry(0.035, 8, 6), visor, x, 1.68, -0.19);
      for (const x of [-0.13, 0.13]) {
        add(new THREE.ConeGeometry(0.08, 0.2, 8), suit, x, 1.86, 0).rotation.z = -Math.sign(x) * 0.25;
        add(new THREE.ConeGeometry(0.045, 0.12, 8), dark, x * 1.02, 1.85, -0.03).rotation.z = -Math.sign(x) * 0.25;
      }
      const tail = add(new THREE.CapsuleGeometry(0.09, 0.4, 4, 8), suit, 0, 0.9, 0.32);
      tail.rotation.x = 0.9;
      add(new THREE.SphereGeometry(0.1, 10, 8), new THREE.MeshStandardMaterial({ color: 0xf4f0e8, roughness: 0.8 }), 0, 1.08, 0.5);
      return { top: 1.84 };
    }
    default: { // male: broad shoulders
      add(new THREE.CapsuleGeometry(0.32, 0.5, 6, 12), suit, 0, 1.12, 0);
      add(new THREE.BoxGeometry(0.78, 0.14, 0.3), suit, 0, 1.4, 0);
      add(new THREE.SphereGeometry(0.22, 16, 12), dark, 0, 1.62, 0);
      add(new THREE.BoxGeometry(0.3, 0.08, 0.1), visor, 0, 1.64, -0.17);
      return { top: 1.84 };
    }
  }
}

// addHat puts hat kind on group g at height top and returns the height
// of the top of the hat.
export function addHat(g, kind, top, color) {
  if (!kind) return top;
  const hat = new THREE.Group();
  hat.position.y = top - 0.06;
  const mat = (c, extra = {}) => new THREE.MeshStandardMaterial({ color: c, roughness: 0.6, metalness: 0.2, ...extra });
  const add = (geo, m, x, y, z) => { const o = new THREE.Mesh(geo, m); o.position.set(x, y, z); hat.add(o); return o; };
  const half = (r) => new THREE.SphereGeometry(r, 16, 10, 0, Math.PI * 2, 0, Math.PI / 2);
  let h = 0.2;
  switch (kind) {
    case 1: { // cap
      const m = mat(color.clone().offsetHSL(0, 0, -0.15));
      add(half(0.24), m, 0, 0, 0);
      add(new THREE.BoxGeometry(0.3, 0.03, 0.22), m, 0, 0.01, -0.28);
      h = 0.2;
      break;
    }
    case 2: { // top hat
      const m = mat(0x15151a);
      add(new THREE.CylinderGeometry(0.36, 0.36, 0.03, 20), m, 0, 0.02, 0);
      add(new THREE.CylinderGeometry(0.2, 0.2, 0.4, 20), m, 0, 0.22, 0);
      add(new THREE.CylinderGeometry(0.205, 0.205, 0.06, 20), mat(color), 0, 0.08, 0);
      h = 0.44;
      break;
    }
    case 3: { // beanie
      const m = mat(color.clone().offsetHSL(0.5, 0, 0));
      add(half(0.25), m, 0, -0.02, 0).scale.y = 1.15;
      add(new THREE.SphereGeometry(0.07, 10, 8), mat(0xf2f2f2), 0, 0.28, 0);
      h = 0.34;
      break;
    }
    case 4: { // cowboy hat
      const m = mat(0x7a4a22);
      add(new THREE.CylinderGeometry(0.46, 0.46, 0.03, 24), m, 0, 0.02, 0).scale.z = 0.85;
      add(new THREE.CylinderGeometry(0.18, 0.23, 0.24, 16), m, 0, 0.14, 0);
      h = 0.28;
      break;
    }
    case 5: { // horned helmet
      const m = mat(0x9aa0a8, { metalness: 0.8, roughness: 0.35 });
      add(half(0.26), m, 0, -0.04, 0);
      for (const sx of [-1, 1]) {
        const horn = add(new THREE.ConeGeometry(0.06, 0.28, 10), mat(0xf0e6cc), sx * 0.27, 0.08, 0);
        horn.rotation.z = -sx * 0.9;
      }
      h = 0.26;
      break;
    }
  }
  g.add(hat);
  return top - 0.06 + h;
}

