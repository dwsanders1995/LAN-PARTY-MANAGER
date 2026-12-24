"use strict";

const $ = (id) => document.getElementById(id);
let token = sessionStorage.getItem("lobbyToken") || "";
let lastChat = 0;
let chatCleared = -1; // -1: take the server's value without wiping
let selectedGame = localStorage.getItem("lobbyGame") || "";

/* Host map picker (TFC, Quake III, CoD 2, CoD 4, Halo) */
const MAP_RE = /^[A-Za-z0-9_-]{1,64}$/;
// CUSTOM_MAP marks the "Custom..." choice. Map names can't contain ":", so it
// can never collide with a real map.
const CUSTOM_MAP = "__custom__:";
const mapChoice = {};  // game id -> chosen map (or CUSTOM_MAP while typing a custom one)
const mapCustom = {};  // game id -> text typed in the custom map box
const HALO_MAP_RE = /^[A-Za-z0-9_\- ]{1,64}$/;
function mapAllowed(g, t) {
  if (g && g.id === "halo") return HALO_MAP_RE.test(t) && t.trim() === t && !t.includes("  ");
  return MAP_RE.test(t) && !t.includes("..");
}
function loadMapChoice(g) {
  if (mapChoice[g.id] !== undefined) return;
  let saved = "";
  try { saved = localStorage.getItem("lobbyMap:" + g.id) || ""; } catch (_) { /* no storage */ }
  const listedAs = (g.maps || []).find((m) => m.toLowerCase() === saved.toLowerCase());
  if (saved && mapAllowed(g, saved)) {
    if (listedAs) mapChoice[g.id] = listedAs;
    else { mapChoice[g.id] = CUSTOM_MAP; mapCustom[g.id] = saved; }
  } else {
    mapChoice[g.id] = g.defaultMap || (g.maps && g.maps[0]) || "";
  }
}
function customMapText(g) {
  const t = (mapCustom[g.id] || "").trim();
  return g && g.id === "halo" ? t.replace(/\.map$/i, "") : t.replace(/\.bsp$/i, "");
}
function validMapText(t, g) {
  return g ? mapAllowed(g, t) : MAP_RE.test(t) && !t.includes("..");
}
// chosenMap is the map to start g on, "" for the game's default, or null when
// the custom map name typed isn't valid.
function chosenMap(g) {
  if (!g || !Array.isArray(g.maps) || !g.maps.length) return "";
  loadMapChoice(g);
  const c = mapChoice[g.id];
  if (c === CUSTOM_MAP) {
    const t = customMapText(g);
    if (!t) return g.defaultMap || "";
    return validMapText(t, g) ? t : null;
  }
  return c || "";
}
function rememberMap(g) {
  const m = chosenMap(g);
  try { if (m) localStorage.setItem("lobbyMap:" + g.id, m); } catch (_) { /* no storage */ }
}
/* This PC's global Resolution & Refresh rate (saved in launcher.json).
   Game arguments can use {width}, {height}, {refresh} and {fps}; Halo starts
   with -vidmode {width},{height},{refresh}. */
const DISPLAY_RESOLUTIONS = [[1280, 720], [1600, 900], [1920, 1080], [2560, 1440], [3840, 2160]];
const DISPLAY_REFRESH = [60, 75, 120, 144, 165, 240];
const DISPLAY_CUSTOM = "__custom__:";
const DISPLAY_LIMITS = { w: [640, 7680], h: [480, 4320], r: [30, 360] };
let displayDraft = null; // { res, w, h, refresh, r } while "Custom..." is being edited
let displayError = "";
function displaySaved() {
  const d = (state && state.display) || {};
  return { width: d.width || 1920, height: d.height || 1080, refresh: d.refresh || 60,
    monitor: d.monitor || "", mode: d.mode || "borderless", splitLayout: d.splitLayout || "" };
}
function monitorsList() { return (state && Array.isArray(state.monitors)) ? state.monitors : []; }
function monitorLabel(m) { return m.name || `Monitor ${m.index}`; }
function displayInt(v) {
  const t = String(v == null ? "" : v).trim();
  return /^\d{1,5}$/.test(t) ? parseInt(t, 10) : NaN;
}
function displayInRange(n, [lo, hi]) { return Number.isInteger(n) && n >= lo && n <= hi; }
async function saveDisplay(patch) {
  displayError = "";
  try {
    const res = await api("/api/display", patch);
    if (state && res.display) state.display = res.display;
    displayDraft = null;
  } catch (err) {
    displayError = err.message;
  }
  renderDisplaySettings(true);
  for (const k in rendered) delete rendered[k];
}
function saveResolution(width, height, refresh) { return saveDisplay({ width, height, refresh }); }
function renderDisplaySettings(force) {
  const box = $("display-settings");
  const native = !!(state && state.me && state.me.native);
  box.hidden = !native;
  if (!native) return;
  if (!force && box.contains(document.activeElement) && document.activeElement !== box) return; // don't interrupt typing
  const d = displaySaved();
  const draft = displayDraft;
  const presetRes = DISPLAY_RESOLUTIONS.some(([w, h]) => w === d.width && h === d.height);
  const resCustom = draft ? draft.res === DISPLAY_CUSTOM : !presetRes;
  const presetRef = DISPLAY_REFRESH.includes(d.refresh);
  const refCustom = draft ? draft.refresh === DISPLAY_CUSTOM : !presetRef;
  const busy = !!(state && (state.inGame || state.starting));
  const times = "\u00d7";

  const resSel = el("select", { class: "display-select", "aria-label": "Resolution", disabled: busy,
    onchange: (e) => {
      if (e.target.value === DISPLAY_CUSTOM) {
        displayDraft = { ...(draft || {}), res: DISPLAY_CUSTOM, w: String(d.width), h: String(d.height) };
        renderDisplaySettings(true);
        const i = $("display-settings").querySelector(".display-w"); if (i) i.focus();
        return;
      }
      const [w, h] = e.target.value.split("x").map(Number);
      saveResolution(w, h, d.refresh);
    } },
    ...DISPLAY_RESOLUTIONS.map(([w, h]) => el("option", { value: `${w}x${h}`, selected: !resCustom && w === d.width && h === d.height }, `${w}${times}${h}`)),
    el("option", { value: DISPLAY_CUSTOM, selected: resCustom }, "Custom..."));
  const numInput = (cls, label, value, oninput) => el("input", { type: "number", inputmode: "numeric", class: "display-num " + cls,
    "aria-label": label, value, disabled: busy, oninput });
  const customW = numInput("display-w", "Custom width", draft && draft.w !== undefined ? draft.w : String(d.width),
    (e) => { displayDraft = { ...(displayDraft || { res: DISPLAY_CUSTOM }), res: DISPLAY_CUSTOM, w: e.target.value }; });
  const customH = numInput("display-h", "Custom height", draft && draft.h !== undefined ? draft.h : String(d.height),
    (e) => { displayDraft = { ...(displayDraft || { res: DISPLAY_CUSTOM }), res: DISPLAY_CUSTOM, h: e.target.value }; });
  const applyRes = el("button", { type: "button", class: "small", disabled: busy, onclick: () => {
    const w = displayInt(customW.value), h = displayInt(customH.value);
    if (!displayInRange(w, DISPLAY_LIMITS.w) || !displayInRange(h, DISPLAY_LIMITS.h)) {
      displayError = `Custom resolution must be ${DISPLAY_LIMITS.w[0]}-${DISPLAY_LIMITS.w[1]} wide and ${DISPLAY_LIMITS.h[0]}-${DISPLAY_LIMITS.h[1]} tall.`;
      renderDisplaySettings(true);
      return;
    }
    saveResolution(w, h, d.refresh);
  } }, "Apply");

  const refSel = el("select", { class: "display-select", "aria-label": "Refresh rate", disabled: busy,
    onchange: (e) => {
      if (e.target.value === DISPLAY_CUSTOM) {
        displayDraft = { ...(draft || {}), refresh: DISPLAY_CUSTOM, r: String(d.refresh) };
        renderDisplaySettings(true);
        const i = $("display-settings").querySelector(".display-r"); if (i) i.focus();
        return;
      }
      saveResolution(d.width, d.height, Number(e.target.value));
    } },
    ...DISPLAY_REFRESH.map((r) => el("option", { value: String(r), selected: !refCustom && r === d.refresh }, r + " Hz")),
    el("option", { value: DISPLAY_CUSTOM, selected: refCustom }, "Custom..."));
  const customR = numInput("display-r", "Custom refresh rate", draft && draft.r !== undefined ? draft.r : String(d.refresh),
    (e) => { displayDraft = { ...(displayDraft || {}), refresh: DISPLAY_CUSTOM, r: e.target.value }; });
  const applyRef = el("button", { type: "button", class: "small", disabled: busy, onclick: () => {
    const r = displayInt(customR.value);
    if (!displayInRange(r, DISPLAY_LIMITS.r)) {
      displayError = `Custom refresh rate must be ${DISPLAY_LIMITS.r[0]}-${DISPLAY_LIMITS.r[1]} Hz.`;
      renderDisplaySettings(true);
      return;
    }
    saveResolution(d.width, d.height, r);
  } }, "Apply");
  for (const [inp, btn] of [[customW, applyRes], [customH, applyRes], [customR, applyRef]]) {
    inp.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); btn.click(); } });
  }

  const mons = monitorsList();
  const primaryMon = mons.find((m) => m.primary);
  const monSel = mons.length ? el("select", { class: "display-select display-monitor", "aria-label": "Monitor", disabled: busy,
    title: "Which monitor games open on",
    onchange: (e) => saveDisplay({ monitor: e.target.value }),
  },
    el("option", { value: "", selected: !d.monitor || (primaryMon && d.monitor.toLowerCase() === String(primaryMon.id).toLowerCase()) },
      primaryMon ? monitorLabel(primaryMon) : "Primary monitor"),
    ...mons.filter((m) => !m.primary).map((m) => el("option", { value: m.id, selected: d.monitor.toLowerCase() === String(m.id).toLowerCase() }, monitorLabel(m)))) : null;
  const chosen = mons.find((m) => d.monitor ? String(m.id).toLowerCase() === d.monitor.toLowerCase() : m.primary);
  const nativeBtn = chosen && (chosen.width !== d.width || chosen.height !== d.height || chosen.refresh !== d.refresh)
    ? el("button", { type: "button", class: "small subtle", disabled: busy, title: `Use ${chosen.width}x${chosen.height} @ ${chosen.refresh} Hz`,
        onclick: () => saveResolution(chosen.width, chosen.height, chosen.refresh) }, "Use monitor native")
    : null;
  const modeSel = el("select", { class: "display-select", "aria-label": "Display mode", disabled: busy,
    title: "Borderless fills the chosen monitor without a title bar; windowed keeps the title bar; fullscreen leaves the game's own fullscreen.",
    onchange: (e) => saveDisplay({ mode: e.target.value }),
  },
    ...[["borderless", "Borderless"], ["windowed", "Windowed"], ["fullscreen", "Fullscreen"]].map(([v, label]) =>
      el("option", { value: v, selected: d.mode === v }, label)));
  const locals = (state && state.locals) || [];
  const splitSel = mons.length > 1 && locals.length > 1 ? el("select", { class: "display-select", "aria-label": "Split-screen layout", disabled: busy,
    title: "Split screen in Quake III, Team Fortress Classic and Call of Duty 4. Each player can also pick a monitor in the Players list.",
    onchange: (e) => saveDisplay({ splitLayout: e.target.value }),
  },
    el("option", { value: "per-monitor", selected: d.splitLayout !== "single" }, "One monitor per player"),
    el("option", { value: "single", selected: d.splitLayout === "single" }, "Split on one monitor")) : null;

  box.replaceChildren(...[
    monSel ? el("span", { class: "display-label" }, "Monitor") : null, monSel,
    el("span", { class: "display-label" }, "Display mode"), modeSel,
    el("span", { class: "display-label" }, "Resolution"), resSel,
    resCustom ? customW : null, resCustom ? el("span", { class: "display-x" }, times) : null, resCustom ? customH : null, resCustom ? applyRes : null,
    el("span", { class: "display-label" }, "Refresh rate"), refSel,
    refCustom ? customR : null, refCustom ? el("span", { class: "display-x" }, "Hz") : null, refCustom ? applyRef : null,
    nativeBtn,
    splitSel ? el("span", { class: "display-label" }, "Split screen") : null, splitSel,
    displayError ? el("span", { class: "display-error", role: "alert" }, displayError) : null,
  // Optional controls are null when hidden; replaceChildren would turn them into the text "null".
  ].filter(Boolean));
}

let state = null;
let pollTimer = null;
const rendered = {}; // last data drawn per section, so clicks aren't lost to redraws

function changed(key, ...data) {
  const json = JSON.stringify(data);
  if (rendered[key] === json) return false;
  rendered[key] = json;
  return true;
}

async function api(path, body) {
  const opts = { headers: { "X-Token": token } };
  if (body !== undefined) {
    opts.method = "POST";
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  if (res.status === 401) {
    const msg = (await res.text()).trim();
    throw Object.assign(new Error(msg || "not in lobby"), { auth: true });
  }
  const ct = res.headers.get("Content-Type") || "";
  const data = ct.includes("json") ? await res.json() : { error: (await res.text()).trim() };
  if (!res.ok) throw new Error(data.error || "Something went wrong.");
  return data;
}

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === "class") node.className = v;
    else if (k === "style") node.setAttribute("style", v);
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (k in node) node[k] = v;
    else node.setAttribute(k, v);
  }
  for (const c of children) {
    if (c !== null && c !== undefined && c !== false) node.append(c);
  }
  return node;
}

function formatBytes(bytes) {
  if (!bytes || bytes < 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return (i === 0 ? v.toFixed(0) : v.toFixed(1)) + " " + units[i];
}

function applyRoleTitle(role, native) {
  if (!native) {
    document.title = "LAN Party Lobby";
    $("landing-title").textContent = "LAN Party";
    $("lobby-title").textContent = "Lobby";
    return;
  }
  const label = role === "host" ? "LAN Party Host" : "LAN Party Client";
  document.title = label;
  $("landing-title").textContent = label;
  $("lobby-title").textContent = label;
}

// showVersionBadge draws "Host v1.5.1" / "Client v1.5.1" in the bottom-right corner.
function showVersionBadge(role, version) {
  if (role !== "host" && role !== "client") return;
  const ver = typeof version === "string" && version ? version : "dev";
  $("version-badge").textContent = (role === "host" ? "Host " : "Client ") + ver;
}

/* Landing page */

function showLanding(message = "") {
  clearTimeout(pollTimer);
  $("lobby").hidden = true;
  $("landing").hidden = false;
  $("join-error").textContent = message;
  const input = $("name-input");
  if (!input.value) input.value = localStorage.getItem("lobbyName") || "";
  input.focus();
  fetch("/api/info").then((r) => r.json()).then((info) => {
    const isHost = info.role === "host";
    applyRoleTitle(info.role, !!info.native);
    showVersionBadge(info.role, info.version);
    // Only the Host offers LANPartyClient.exe to remote browsers.
    $("download-banner").hidden = !!info.native || !isHost;
    // Only the native Client launcher can link to a remote host by address.
    const allowRemote = !!info.native && !isHost;
    $("remote-box").hidden = !allowRemote;
    if (!info.native) return;
    if (info.name && !input.value) input.value = info.name;
    if (allowRemote && info.address) {
      $("address-input").value = info.address;
      $("address-remembered").hidden = false;
      $("remote-box").open = true;
    }
  }).catch(() => {});
}

$("join-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const name = $("name-input").value.trim();
  const address = $("remote-box").hidden ? "" : $("address-input").value.trim();
  try {
    const res = await api("/api/join", { name, address });
    token = res.token;
    sessionStorage.setItem("lobbyToken", token);
    localStorage.setItem("lobbyName", name);
    enterLobby();
  } catch (err) {
    $("join-error").textContent = err.message;
  }
});

/* Lobby */

function enterLobby() {
  $("landing").hidden = true;
  $("lobby").hidden = false;
  lastChat = 0;
  chatCleared = -1;
  for (const k in rendered) delete rendered[k];
  $("chat-log").replaceChildren();
  poll();
}

async function poll() {
  clearTimeout(pollTimer);
  try {
    state = await api("/api/state?since=" + lastChat);
    render();
  } catch (err) {
    if (err.auth) {
      sessionStorage.removeItem("lobbyToken");
      token = "";
      showLanding(err.message && err.message !== "not in lobby"
        ? err.message
        : "You left the lobby. Enter your name to come back.");
      return;
    }
    $("status").textContent = "Lost contact with the launcher. Retrying...";
  }
  pollTimer = setTimeout(poll, 1000);
}

function render() {
  const s = state;
  const native = s.me.native;
  const isHost = s.role === "host";
  applyRoleTitle(s.role, native);
  showVersionBadge(s.role, s.version);

  if (!s.games.some((g) => g.id === selectedGame)) {
    selectedGame = s.games.length ? s.games[0].id : "";
  }

  $("lobby-download-banner").hidden = native || !isHost;

  const rolePill = $("role-pill");
  if (native) {
    rolePill.hidden = false;
    rolePill.className = "badge " + (isHost ? "host" : "client");
    rolePill.textContent = isHost ? "Host" : "Client";
  } else {
    rolePill.hidden = true;
  }

  const hostStatus = $("host-status");
  if (native && !isHost) {
    hostStatus.hidden = false;
    if (s.host && s.host.connected) {
      hostStatus.className = "badge ready";
      const label = s.host.name ? `${s.host.name} (${s.host.ip})` : s.host.ip;
      hostStatus.textContent = "Connected to host " + label;
    } else if (s.linked) {
      hostStatus.className = "badge syncing";
      hostStatus.textContent = "Remote lobby: " + s.linked;
    } else {
      hostStatus.className = "badge missing";
      hostStatus.textContent = "Waiting for host";
    }
  } else {
    hostStatus.hidden = true;
  }

  $("me-line").textContent = native
    ? `You are ${s.me.name}` + (!isHost && s.linked ? `, linked to the lobby at ${s.linked}` : "")
    : `You are ${s.me.name}` + (s.host && s.host.name ? `, in ${s.host.name}'s lobby` : "");
  const statusMsg = native && (s.inGame || s.starting) ? (s.status || "") : "";
  $("status").textContent = statusMsg;
  $("status-bar").hidden = !statusMsg;
  $("stop-btn").hidden = !(native && s.inGame);
  $("games-heading").textContent = isHost && native ? "Pick a game" : "Games";
  renderDisplaySettings(false);
  // a browser game is running: anyone can open it, and a launcher player
  // whose game window closed can go back in
  const playBanner = $("play-banner");
  playBanner.hidden = !s.play || (native && s.inGame);
  if (s.play) $("play-link").href = s.play;

  if (changed("players", playersKey(s.players), s.locals, connectedPads().map((g) => g.index), native, s.inGame, selectedGame, s.me.canKick, s.monitors)) {
    renderPlayers(s.players, native, s.inGame);
  }
  noteUptimes(s.players);
  renderIP(s, native, isHost);
  renderLocals(s, native);
  if (changed("board", s.board, s.canScore, s.players.map((p) => p.name), s.games.map((g) => g.id), selectedGame)) {
    renderBoard(s);
  }
  $("scan-note").textContent = native && s.lastScan ? "Last checked " + s.lastScan : "";
  $("scan-btn").hidden = !native;
  if (s.chatCleared > chatCleared) {
    if (chatCleared >= 0) $("chat-log").replaceChildren();
    chatCleared = s.chatCleared;
  }
  $("chat-clear").hidden = !s.me.canKick;
  renderChat(s.chat);
  if (!mapTyping() && changed("games", s.games, native, s.inGame, s.starting, selectedGame, s.me.canHost, s.role, s.overchargeMode, s.overchargeSize)) {
    renderGames(s.games, native, s.inGame, s.starting);
  }

  $("share-line").textContent = isHost && s.urls && s.urls.length
    ? "Friends can download the launcher or join from a browser at " + s.urls.join(" or ")
    : "";
}

function playerBadge(p) {
  if (p.web) return null;
  if (p.syncing && (!selectedGame || p.syncing === selectedGame)) {
    return el("span", { class: "badge syncing", title: "Syncing game files" }, "Syncing");
  }
  if (!selectedGame) return null;
  const ready = Array.isArray(p.readyGames) && p.readyGames.includes(selectedGame);
  return el("span", {
    class: "badge " + (ready ? "ready" : "missing"),
    title: ready ? "Has game files ready" : "Missing files for selected game",
  }, ready ? "Ready" : "Not ready");
}

function renderPlayers(players, native, inGame) {
  $("player-count").textContent = players.length;
  const items = players.map((p) => {
    const playing = /^(Playing|Hosting)/.test(p.status);
    const name = el("b", {}, p.name);
    if (p.role === "host") name.append(el("span", { class: "role-tag" }, "Host"));
    if (p.dev === "pad") {
      const lp = p.local && state && state.locals ? state.locals[p.slot] : null;
      const padLabel = lp && typeof lp.pad === "number" && lp.pad >= 0 ? `Controller ${lp.pad + 1}` : "Controller";
      name.append(el("span", { class: "dev-tag", title: lp && lp.padId ? lp.padId : "Plays with a controller" }, padLabel));
    }
    if (p.you) name.append(el("span", { class: "you-tag" }, "(you)"));
    let statusText = p.where ? `${p.status} · ${p.where}` : p.status;
    if (p.hostMap && !statusText.includes(p.hostMap)) {
      statusText += ` · ${p.hostMap}`;
    }
    const li = el("li", {},
      el("span", { class: "dot" + (playing ? " playing" : ""), title: statusText }),
      el("div", { class: "who" }, name,
        el("span", { class: "conn-timer", title: "Time connected to the lobby" }, "Connected " + fmtDuration(p.up || 0)),
        el("span", {}, statusText)),
      playerBadge(p));
    if (p.local && typeof p.slot === "number" && !inGame && state && state.locals) {
      const pads = connectedPads();
      const lp = state.locals[p.slot];
      if (lp && (pads.length > 0 || lp.dev === "pad")) {
        const takenByOther = (dev, padIdx) => state.locals.some((other, idx) =>
          idx !== p.slot && ((dev === "kbm" && other.dev === "kbm") || (dev === "pad" && other.dev === "pad" && other.pad === padIdx))
        );
        const sel = el("select", {
          class: "local-dev-select",
          title: `Input device for ${p.name}`,
          onchange: (e) => {
            const val = e.target.value;
            if (val === "kbm") {
              act("/api/locals", { action: "device", slot: p.slot, dev: "kbm", pad: -1, padId: "" });
            } else {
              const idx = Number(val.slice(4));
              const padObj = pads.find((g) => g.index === idx);
              act("/api/locals", { action: "device", slot: p.slot, dev: "pad", pad: idx, padId: padObj ? padObj.id : (lp.padId || "") });
            }
          },
        });
        if (!takenByOther("kbm", -1) || lp.dev === "kbm") {
          sel.append(el("option", { value: "kbm", selected: lp.dev !== "pad" }, "KB & Mouse"));
        }
        const padIndices = new Set(pads.map((g) => g.index));
        if (lp.dev === "pad" && lp.pad >= 0) padIndices.add(lp.pad);
        for (const idx of [...padIndices].sort((a, b) => a - b)) {
          const isCur = lp.dev === "pad" && lp.pad === idx;
          if (!isCur && takenByOther("pad", idx)) continue;
          const padObj = pads.find((g) => g.index === idx);
          const kind = padObj ? padName(padObj.id).replace(" controller", "") : "Pad";
          sel.append(el("option", { value: "pad:" + idx, selected: isCur }, `Pad ${idx + 1} (${kind})`));
        }
        li.append(sel);
      }
    }
    if (p.local && typeof p.slot === "number" && !inGame && state && state.locals && state.locals.length > 1 && monitorsList().length > 1) {
      const lp = state.locals[p.slot];
      if (lp) {
        const cur = (lp.monitor || "").toLowerCase();
        const msel = el("select", {
          class: "local-dev-select local-monitor-select",
          title: `Split-screen monitor for ${p.name}`,
          "aria-label": `Split-screen monitor for ${p.name}`,
          onchange: (e) => act("/api/locals", { action: "monitor", slot: p.slot, monitor: e.target.value }),
        },
          el("option", { value: "", selected: !cur }, "Auto monitor"),
          ...monitorsList().map((m) => el("option", { value: m.id, selected: cur === String(m.id).toLowerCase() }, `Monitor ${m.index}${m.primary ? " (Primary)" : ""}`)));
        li.append(msel);
      }
    }
    if (p.local && p.slot > 0 && !inGame) {
      li.append(el("button", {
        class: "small subtle", textContent: "Remove",
        title: `Take ${p.name} off this PC`,
        onclick: () => act("/api/locals", { action: "remove", slot: p.slot }),
      }));
    }
    if (p.hostId && native) {
      const game = state.games.find((g) => g.id === p.hostGame);
      const mapSuffix = p.hostMap ? ` (${p.hostMap})` : "";
      li.append(el("button", {
        class: "small", disabled: inGame, textContent: "Join",
        title: `Join ${p.name}'s ${game ? game.name : "game"}${mapSuffix}`,
        onclick: () => act("/api/joingame", { hostId: p.hostId }),
      }));
    }
    if (state.me.canKick && p.kickKey && !p.you) {
      li.append(el("button", {
        class: "small subtle", textContent: "Remove",
        title: `Remove ${p.name} from the lobby`,
        onclick: () => {
          if (confirm(`Remove ${p.name} from the lobby? They can rejoin any time.`)) {
            act("/api/kick", { key: p.kickKey });
          }
        },
      }));
    }
    return li;
  });
  $("player-list").replaceChildren(...items);
}

function renderChat(lines) {
  if (!lines || !lines.length) return;
  const log = $("chat-log");
  const atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  for (const line of lines) {
    lastChat = Math.max(lastChat, line.seq);
    log.append(el("li", { class: line.text.startsWith("* ") ? "system" : "" },
      el("time", {}, line.time), line.text.replace(/^\* /, "")));
  }
  if (atBottom) log.scrollTop = log.scrollHeight;
}

function selectGame(id) {
  selectedGame = id;
  localStorage.setItem("lobbyGame", id);
  if (!state) return;
  const native = state.me.native;
  if (changed("players", playersKey(state.players), state.locals, connectedPads().map((g) => g.index), native, state.inGame, selectedGame, state.me.canKick, state.monitors)) {
    renderPlayers(state.players, native, state.inGame);
    noteUptimes(state.players);
  }
  if (changed("board", state.board, state.canScore, state.players.map((p) => p.name), state.games.map((g) => g.id), selectedGame)) {
    renderBoard(state);
  }
  if (!mapTyping() && changed("games", state.games, native, state.inGame, state.starting, selectedGame, state.me.canHost, state.role, state.overchargeMode, state.overchargeSize)) {
    renderGames(state.games, native, state.inGame, state.starting);
  }
}

function locateButton(g) {
  if (!g.canLocate) return null;
  return el("button", {
    type: "button", class: "small subtle", textContent: "Locate game folder",
    title: `Pick the folder where your own ${g.name} is installed`,
    onclick: (e) => { e.stopPropagation(); act("/api/locate", { game: g.id }); },
  });
}

function renderGameStatus(g, native) {
  if (g.browser) {
    return [el("span", { class: "ready-text" }, "Built in · plays in the browser, nothing to install")];
  }
  if (!native) {
    return [el("span", {}, (g.installed || g.peerAvailable) ? "Ready on launcher PCs" : "Plays on launcher PCs")];
  }
  const isHost = state && state.role === "host";
  const sync = g.sync || { state: g.installed ? "ready" : "missing" };
  if (isHost && g.locating) {
    return [el("span", { class: "syncing-text" }, "Copying files from your own install...")];
  }
  const nodes = isHost ? renderHostGameStatus(g, sync) : renderClientSyncStatus(g, sync);
  if (isHost && g.folder) {
    const folderActions = el("div", { class: "game-actions" },
      el("button", {
        type: "button", class: "small subtle", textContent: "Change game folder",
        title: `Pick the folder on this PC containing ${g.name}`,
        onclick: (e) => { e.stopPropagation(); act("/api/gamefolder", { game: g.id }); },
      }));
    if (g.customFolder) {
      folderActions.append(el("button", {
        type: "button", class: "small subtle", textContent: "Use default folder",
        title: "Use the default games folder next to LANPartyHost.exe",
        onclick: (e) => { e.stopPropagation(); act("/api/gamefolder", { game: g.id, reset: true }); },
      }));
    }
    if (sync.state !== "ready") {
      const btn = locateButton(g);
      if (btn) folderActions.append(btn);
    }
    nodes.push(el("span", { class: "setup-hint", title: g.folder }, "Sharing from " + g.folder), folderActions);
  }
  return nodes;
}

function foundLine(g) {
  const where = "GAMES\\" + (g.folderName || "");
  if (g.found) {
    return [el("span", { class: "found-text" }, "\u2714 Found in " + where),
      g.exe ? el("span", { class: "exe", title: "The program the launcher starts" }, g.exe) : null].filter(Boolean);
  }
  return [el("span", { class: "missing" }, "\u2716 Not in " + where + " yet")];
}

function renderHostGameStatus(g, sync) {
  if (sync.state === "ready") {
    return [...foundLine(g), el("span", { class: "ready-text" }, "Ready to host & share on LAN")];
  }
  const nodes = foundLine(g);
  if (g.setupHelp) {
    nodes.push(el("span", { class: "setup-hint" }, g.setupHelp));
  }
  return nodes;
}

function renderClientSyncStatus(g, sync) {
  if (sync.state === "ready") {
    const nodes = [...foundLine(g), el("span", { class: "ready-text" }, "Ready on this PC")];
    if (g.peerAvailable) {
      nodes.push(el("div", { class: "game-actions" },
        el("button", {
          type: "button", class: "small subtle", textContent: "Verify & repair",
          title: "Compare this game's files with the host and re-download any that differ",
          onclick: (e) => { e.stopPropagation(); act("/api/sync", { game: g.id }); },
        })));
    }
    return nodes;
  }
  if (sync.state === "syncing") {
    const pct = sync.bytesTotal > 0 ? Math.min(100, Math.round((sync.bytesDone * 100) / sync.bytesTotal)) : 0;
    const from = sync.sourcePeer ? ` from ${sync.sourcePeer}` : "";
    const detail = sync.filesTotal > 0
      ? `Syncing${from}... ${pct}% (${sync.filesDone}/${sync.filesTotal} files · ${formatBytes(sync.bytesDone)} / ${formatBytes(sync.bytesTotal)})`
      : `Syncing${from}...`;
    return [
      el("span", { class: "syncing-text" }, detail),
      el("div", { class: "progress", role: "progressbar", "aria-valuenow": String(pct), "aria-valuemin": "0", "aria-valuemax": "100" },
        el("div", { class: "progress-fill", style: `width:${pct}%` })),
    ];
  }
  if (sync.state === "error") {
    const suffix = sync.retriesExhausted ? " (auto-retry paused)" : "";
    const nodes = [el("span", { class: "missing" }, "Sync failed: " + (sync.error || "Unknown error") + suffix)];
    if (g.peerAvailable || sync.retriesExhausted) {
      nodes.push(el("div", { class: "game-actions" },
        el("button", {
          type: "button", class: "small", textContent: "Retry sync",
          onclick: (e) => { e.stopPropagation(); act("/api/sync", { game: g.id }); },
        })));
    }
    return nodes;
  }
  if (g.peerAvailable) {
    return [
      ...foundLine(g),
      el("span", { class: "syncing-text" }, "Available from host · syncing automatically"),
      el("div", { class: "game-actions" },
        el("button", {
          type: "button", class: "small", textContent: "Sync now",
          onclick: (e) => { e.stopPropagation(); act("/api/sync", { game: g.id }); },
        })),
    ];
  }
  return [...foundLine(g), el("span", { class: "setup-hint" }, "Waiting for the host to share " + g.name)];
}

function mapTyping() {
  const a = document.activeElement;
  return !!(a && a.classList && a.classList.contains("map-custom"));
}

function renderGames(games, native, inGame, starting) {
  const busy = !!(inGame || starting);
  if (!games.some((g) => g.id === selectedGame)) selectedGame = games.length ? games[0].id : "";
  const cards = games.map((g) => el("div", {
    class: "game",
    role: "button",
    tabIndex: 0,
    "aria-pressed": String(g.id === selectedGame),
    onclick: () => selectGame(g.id),
    onkeydown: (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        selectGame(g.id);
      }
    },
  },
    el("b", {}, g.name),
    el("div", { class: "game-info" }, ...renderGameStatus(g, native)),
    g.id === "overcharge" && state && state.overchargeMode ? renderModes(state.overchargeMode) : null,
    g.id === "overcharge" && state && state.overchargeSize ? renderSizes(state.overchargeSize) : null,
    g.id === selectedGame && native && state && state.me.canHost && Array.isArray(g.maps) && g.maps.length ? renderMapPicker(g, busy) : null,
    g.id === selectedGame && native && state && state.me.canHost && Array.isArray(g.gametypes) && g.gametypes.length ? renderGametypePicker(g, busy) : null));
  $("game-list").replaceChildren(...cards);

  const btn = $("start-btn");
  const canHost = !!(state && state.me.canHost);
  btn.hidden = !canHost;
  btn.disabled = !native || !canHost || busy || !selectedGame;
  const picked = games.find((g) => g.id === selectedGame);
  btn.textContent = picked ? `Start ${picked.name} for everyone` : "Start for everyone";
  btn.title = btn.textContent;
  $("start-note").textContent = !native
    ? "Games start from PCs running the launcher. Download the launcher above to play."
    : starting ? (state && state.status ? state.status : "Starting the game...")
    : inGame ? "A game is running on this PC."
    : !canHost ? "Waiting for the host to start a game. When they press Start for everyone, your game opens and joins theirs."
    : "You host the game. Everyone in the lobby joins you.";
}

// The host's map picker, shown under the selected game when it starts with +map.
function renderMapPicker(g, inGame) {
  loadMapChoice(g);
  const current = mapChoice[g.id];
  const listed = g.maps.some((m) => m === current);
  const custom = current === CUSTOM_MAP || !listed;
  const stop = (e) => e.stopPropagation();
  const input = el("input", {
    type: "text", class: "map-custom", maxlength: 68, autocomplete: "off", spellcheck: false,
    placeholder: "Custom map name", value: mapCustom[g.id] || "", "aria-label": "Custom map name",
    disabled: inGame, hidden: !custom,
    oninput: (e) => {
      mapCustom[g.id] = e.target.value;
      const t = customMapText(g);
      e.target.classList.toggle("bad", t !== "" && !validMapText(t, g));
      rememberMap(g);
    },
  });
  const t0 = customMapText(g);
  if (t0 !== "" && !validMapText(t0, g)) input.classList.add("bad");
  const select = el("select", {
    class: "map-select", "aria-label": g.name + " map", disabled: inGame,
    onchange: (e) => {
      mapChoice[g.id] = e.target.value;
      rememberMap(g);
      input.hidden = e.target.value !== CUSTOM_MAP;
      if (!input.hidden) input.focus();
    },
  },
    ...g.maps.map((m) => el("option", { value: m, selected: !custom && m === current }, m === g.defaultMap ? m + " (default)" : m)),
    el("option", { value: CUSTOM_MAP, selected: custom }, "Custom..."));
  return el("div", { class: "modes map-picker", onclick: stop, onkeydown: stop },
    el("span", { class: "modes-label" }, "Map"), select, input,
    custom ? el("span", { class: "map-hint" }, g.id === "halo" ? "Letters, numbers, spaces, _ and - only" : "Letters, numbers, _ and - only") : null);
}

// The host's gametype picker (Halo, CoD 4), shown under the map picker.
const gametypeChoice = {}; // game id -> chosen gametype
function chosenGametype(g) {
  if (!g || !Array.isArray(g.gametypes) || !g.gametypes.length) return "";
  if (gametypeChoice[g.id] === undefined) {
    let saved = "";
    try { saved = localStorage.getItem("lobbyGametype:" + g.id) || ""; } catch (_) { /* no storage */ }
    const found = g.gametypes.find((t) => t.id.toLowerCase() === saved.toLowerCase());
    gametypeChoice[g.id] = found ? found.id : (g.defaultGametype || g.gametypes[0].id);
  }
  return gametypeChoice[g.id];
}
function renderGametypePicker(g, inGame) {
  const current = chosenGametype(g);
  const stop = (e) => e.stopPropagation();
  const select = el("select", {
    class: "map-select", "aria-label": g.name + " gametype", disabled: inGame,
    onchange: (e) => {
      gametypeChoice[g.id] = e.target.value;
      try { localStorage.setItem("lobbyGametype:" + g.id, e.target.value); } catch (_) { /* no storage */ }
    },
  }, ...g.gametypes.map((t) => el("option", { value: t.id, selected: t.id === current },
    t.id === g.defaultGametype ? t.name + " (default)" : t.name)));
  return el("div", { class: "modes map-picker gametype-picker", onclick: stop, onkeydown: stop },
    el("span", { class: "modes-label" }, "Gametype"), select,
    g.dedicatedMissing ? el("span", { class: "map-hint" },
      "Your Halo starts this map and gametype automatically; joiners connect to you automatically.") : null);
}

// Overcharge's game modes: the host picks one before (or during) a match.
const OVERCHARGE_MODES = [["ffa", "Free-for-all"], ["gungame", "Gun Game"], ["tdm", "Team Deathmatch"], ["ctf", "Capture the Flag"], ["zombies", "Zombies (co-op)"]];
function renderModes(current) {
  return choiceRow("Mode", "Overcharge game mode", OVERCHARGE_MODES, current, (key) => act("/api/overchargemode", { mode: key }));
}

// Overcharge's map sizes: the bigger ones join several copies of the arena.
const OVERCHARGE_SIZES = [["small", "Small", "One arena"], ["medium", "Medium", "4 copies of the arena joined together"], ["large", "Large", "8 copies of the arena joined together"]];
function renderSizes(current) {
  return choiceRow("Map size", "Overcharge map size", OVERCHARGE_SIZES, current, (key) => act("/api/overchargesize", { size: key }));
}

// choiceRow is a row of buttons to pick one of: [key, name, tooltip].
function choiceRow(label, aria, choices, current, pick) {
  return el("div", { class: "modes", role: "radiogroup", "aria-label": aria },
    el("span", { class: "modes-label" }, label),
    ...choices.map(([key, name, title]) => el("button", {
      type: "button",
      class: "mode" + (key === current ? " on" : ""),
      role: "radio",
      title: title || "",
      "aria-checked": String(key === current),
      onclick: (e) => { e.stopPropagation(); if (key !== current) pick(key); },
    }, name)));
}

async function act(path, body) {
  $("start-error").textContent = "";
  try {
    await api(path, body);
    for (const k in rendered) delete rendered[k];
    poll();
  } catch (err) {
    $("start-error").textContent = err.message;
  }
}

$("start-btn").addEventListener("click", () => {
  const body = { game: selectedGame };
  const g = state && state.games.find((x) => x.id === selectedGame);
  const m = chosenMap(g);
  if (m === null) {
    $("start-error").textContent = "Custom map names can only use letters, numbers, _ and -.";
    return;
  }
  if (m) body.map = m;
  const gt = chosenGametype(g);
  if (gt) body.gametype = gt;
  act("/api/start", body);
});
$("scan-btn").addEventListener("click", async () => {
  const btn = $("scan-btn");
  btn.disabled = true;
  btn.textContent = "Scanning...";
  try {
    const res = await api("/api/scan", {});
    $("scan-note").textContent = `Found ${res.found} game${res.found === 1 ? "" : "s"} · checked just now`;
  } catch (err) {
    $("start-error").textContent = err.message;
  }
  btn.textContent = "Scan and verify";
  btn.disabled = false;
  for (const k in rendered) delete rendered[k];
  poll();
});
$("chat-clear").addEventListener("click", () => {
  if (confirm("Clear the chat for everyone in the lobby?")) act("/api/clearchat", {});
});

$("chat-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const input = $("chat-input");
  const text = input.value.trim();
  if (!text) return;
  input.value = "";
  try {
    await api("/api/chat", { text });
    poll();
  } catch (err) {
    $("start-error").textContent = err.message;
  }
});

$("leave-btn").addEventListener("click", async () => {
  try { await api("/api/leave", {}); } catch (_) { /* leaving anyway */ }
  sessionStorage.removeItem("lobbyToken");
  token = "";
  if (state && state.me.native) {
    document.body.replaceChildren(el("main", { class: "landing" },
      el("div", { class: "card join-card" }, el("h1", {}, "See you next round"),
        el("p", { class: "muted" }, "The launcher has closed. You can close this window."))));
    window.close();
    return;
  }
  showLanding();
});

if (token) enterLobby(); else showLanding();

/* Connection timers */

// playersKey is the player list without the connection time, which changes
// every second and is drawn by the timer below instead.
function playersKey(players) {
  return players.map((p) => Object.assign({}, p, { up: 0 }));
}

let uptimes = [];
let uptimesAt = 0;
function noteUptimes(players) {
  uptimes = players.map((p) => p.up || 0);
  uptimesAt = performance.now();
  drawUptimes();
}
function drawUptimes() {
  const extra = Math.floor((performance.now() - uptimesAt) / 1000);
  document.querySelectorAll("#player-list .conn-timer").forEach((span, i) => {
    if (uptimes[i] === undefined) return;
    const text = "Connected " + fmtDuration(uptimes[i] + extra);
    if (span.textContent !== text) span.textContent = text;
  });
}
setInterval(drawUptimes, 1000);

function fmtDuration(secs) {
  secs = Math.max(0, Math.floor(secs));
  const h = Math.floor(secs / 3600), m = Math.floor((secs % 3600) / 60), s = secs % 60;
  const mm = String(m).padStart(h ? 2 : 1, "0"), ss = String(s).padStart(2, "0");
  return h ? `${h}:${mm}:${ss}` : `${mm}:${ss}`;
}

/* Host address */

function renderIP(s, native, isHost) {
  const box = $("ip-box");
  const ips = s.ips || [];
  box.hidden = !(native && isHost && (ips.length || s.publicIP));
  if (box.hidden) return;
  $("host-ip").textContent = ips[0] || "not found";
  $("copy-ip").disabled = !ips.length;
  $("ip-more").textContent = ips.length > 1 ? "also " + ips.slice(1).join(", ") : "";
  $("public-ip").textContent = s.publicIP || (s.publicTried ? "not found (no internet?)" : "looking it up...");
  $("copy-public").disabled = !s.publicIP;
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (_) {
    const ta = el("textarea", { value: text, style: "position:fixed;opacity:0" });
    document.body.append(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand("copy"); } catch (_) { ok = false; }
    ta.remove();
    return ok;
  }
}

function copyButton(btnId, srcId) {
  $(btnId).addEventListener("click", async () => {
    const btn = $(btnId);
    const ok = await copyText($(srcId).textContent);
    btn.textContent = ok ? "Copied!" : "Press Ctrl+C";
    btn.classList.toggle("copied", ok);
    if (!ok) {
      const r = document.createRange();
      r.selectNodeContents($(srcId));
      getSelection().removeAllRanges();
      getSelection().addRange(r);
    }
    setTimeout(() => { btn.textContent = "Copy"; btn.classList.remove("copied"); }, 1600);
  });
}
copyButton("copy-ip", "host-ip");
copyButton("copy-public", "public-ip");

/* Scoreboard */

function renderBoard(s) {
  const rows = s.board || [];
  const gameName = (id) => { const g = s.games.find((x) => x.id === id); return g ? g.name.replace(/:.*$/, "") : id; };
  const items = rows.map((r, i) => {
    const per = Object.entries(r.g || {}).sort((a, b) => b[1] - a[1]).map(([id, n]) => `${gameName(id)} ${n}`).join(" · ");
    const name = el("b", {}, i === 0 ? el("span", { class: "crown", title: "Most wins" }, "\u265B") : null, r.n);
    const li = el("li", {},
      el("span", { class: "rank" + (i === 0 ? " first" : "") }, String(i + 1)),
      el("div", { class: "bname" }, name, per ? el("span", {}, per) : null),
      el("span", { class: "wins", title: "Matches won" }, `${r.w} win${r.w === 1 ? "" : "s"}`));
    if (s.canScore) {
      li.append(el("button", {
        type: "button", class: "small subtle", textContent: "\u2212", title: `Take a win back from ${r.n}`,
        onclick: () => act("/api/score", { name: r.n, delta: -1 }),
      }));
    }
    return li;
  });
  $("board-list").replaceChildren(...items);
  $("board-empty").hidden = rows.length > 0;
  $("board-reset").hidden = !s.canScore || rows.length === 0;
  const form = $("win-form");
  form.hidden = !s.canScore;
  if (!s.canScore) return;
  const playerSel = $("win-player"), gameSel = $("win-game");
  const keepPlayer = playerSel.value;
  const names = [...new Set(s.players.map((p) => p.name))];
  playerSel.replaceChildren(el("option", { value: "" }, "Winner..."), ...names.map((n) => el("option", { value: n }, n)));
  if (names.includes(keepPlayer)) playerSel.value = keepPlayer;
  const keepGame = gameSel.value || selectedGame;
  gameSel.replaceChildren(...s.games.map((g) => el("option", { value: g.id }, g.name)));
  if (s.games.some((g) => g.id === keepGame)) gameSel.value = keepGame;
}

$("win-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const name = $("win-player").value;
  if (!name) { $("start-error").textContent = "Pick who won first."; return; }
  act("/api/score", { name, game: $("win-game").value });
});
$("board-reset").addEventListener("click", () => {
  if (confirm("Reset the scoreboard for everyone?")) act("/api/score", { reset: true });
});

/* Local players: up to 4 on this PC, each tied to their device */

let joinPending = null; // {dev, pad, padId, slot?} while a new player types their name

function renderLocals(s, native) {
  const box = $("local-box");
  box.hidden = !native;
  if (!native) return;
  const locals = s.locals || [];
  const max = s.maxLocals || 4;
  const full = locals.length >= max;
  const hasKbm = locals.some((l) => l.dev === "kbm");
  const pads = connectedPads();
  const freePad = pads.find((g) => !locals.some((l) => l.dev === "pad" && l.pad === g.index));
  let hint;
  if (s.inGame) hint = "Players on this PC: " + locals.length + " of " + max + ".";
  else if (full) hint = `This PC has ${max} players, the most it can have (split screen ready for Quake III, TFC, CoD 4, and Overcharge).`;
  else if (pads.length) hint = `${locals.length} of ${max} players on this PC (split screen works in Quake III, TFC, CoD 4, and Overcharge). Press Start on a controller or click Add controller player.`;
  else hint = `${locals.length} of ${max} players on this PC. Connect up to 4 Xbox or PlayStation controllers for split screen in Quake III, TFC, CoD 4, or Overcharge.`;
  $("local-hint").textContent = hint;
  $("local-pad").hidden = full || !freePad || !!joinPending || s.inGame;
  $("local-kbm").hidden = full || hasKbm || !!joinPending || s.inGame;
  if (joinPending && (full || s.inGame)) cancelJoin();
}

function startJoin(dev, pad, padId) {
  if (!state || !state.me.native) return;
  const locals = state.locals || [];
  if (locals.length >= (state.maxLocals || 4) || state.inGame) return;
  joinPending = { dev, pad, padId };
  const form = $("local-join");
  form.hidden = false;
  $("local-pad").hidden = true;
  $("local-kbm").hidden = true;
  const n = locals.length + 1;
  $("local-join-label").textContent = dev === "pad"
    ? `Player ${n} on controller ${pad + 1}: type a name (or press A to use this one)`
    : `Player ${n} on keyboard & mouse: type a name`;
  const input = $("local-name");
  input.value = dev === "pad" ? "Player " + n : "";
  input.focus();
  input.select();
  padFocus($("local-join-btn"));
}

function cancelJoin() {
  joinPending = null;
  $("local-join").hidden = true;
  $("local-name").value = "";
  if (state) renderLocals(state, state.me.native);
}

$("stop-btn").addEventListener("click", () => act("/api/stop", {}));
$("local-pad").addEventListener("click", () => {
  const locals = (state && state.locals) || [];
  const free = connectedPads().find((g) => !locals.some((l) => l.dev === "pad" && l.pad === g.index));
  if (free) startJoin("pad", free.index, free.id);
});
$("local-kbm").addEventListener("click", () => startJoin("kbm", -1, ""));
$("local-cancel").addEventListener("click", cancelJoin);
$("local-join").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!joinPending) return;
  const body = { action: "add", name: $("local-name").value.trim(), dev: joinPending.dev, pad: joinPending.pad, padId: joinPending.padId };
  try {
    await api("/api/locals", body);
    cancelJoin();
    for (const k in rendered) delete rendered[k];
    poll();
  } catch (err) {
    $("start-error").textContent = err.message;
  }
});

/* Controllers (Xbox and PlayStation, through the Gamepad API) */

const padPrev = new Map(); // index -> previous button states
let padRepeatAt = 0;
let padFocused = null;

function connectedPads() {
  return [...(navigator.getGamepads ? navigator.getGamepads() : [])].filter((p) => p && p.connected);
}

function padName(id) {
  const s = id.toLowerCase();
  if (/054c|playstation|dualsense|dualshock|wireless controller/.test(s)) return "PlayStation controller";
  if (/045e|xbox|xinput/.test(s)) return "Xbox controller";
  return "Controller";
}

function updatePadBadge() {
  const pads = connectedPads();
  const badge = $("pad-badge");
  badge.hidden = pads.length === 0;
  if (!pads.length) return;
  const kinds = [...new Set(pads.map((p) => padName(p.id)))];
  badge.textContent = pads.length === 1
    ? kinds[0] + " connected"
    : `${pads.length} controllers connected`;
  badge.title = pads.map((p) => `${p.index + 1}: ${p.id}`).join("\n");
}
window.addEventListener("gamepadconnected", () => {
  updatePadBadge();
  if (state) {
    renderLocals(state, state.me.native);
    renderPlayers(state.players, state.me.native, state.inGame);
  }
});
window.addEventListener("gamepaddisconnected", () => {
  updatePadBadge();
  if (state) {
    renderLocals(state, state.me.native);
    renderPlayers(state.players, state.me.native, state.inGame);
  }
});

function focusables() {
  return [...document.querySelectorAll("button, input, select, a[href], [role=button], [tabindex='0']")]
    .filter((n) => !n.disabled && n.offsetParent !== null && !n.closest("[hidden]"));
}

function padFocus(node) {
  if (padFocused) padFocused.classList.remove("pad-focus");
  padFocused = node;
  if (!node) return;
  node.classList.add("pad-focus");
  if (node.tagName !== "INPUT") node.focus({ preventScroll: true });
  node.scrollIntoView({ block: "nearest", inline: "nearest" });
}

// moveFocus picks the nearest control in a direction (dx, dy).
function moveFocus(dx, dy) {
  const all = focusables();
  if (!all.length) return;
  const cur = padFocused && all.includes(padFocused) ? padFocused : (all.includes(document.activeElement) ? document.activeElement : null);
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
    const across = Math.abs(x * dy - y * dx);
    const score = along + across * 2.5;
    if (score < bestScore) { bestScore = score; best = n; }
  }
  if (best) padFocus(best);
}

function pressFocused() {
  const n = padFocused && document.contains(padFocused) ? padFocused : document.activeElement;
  if (!n || n === document.body) { moveFocus(0, 1); return; }
  if (n.tagName === "INPUT") {
    const form = n.closest("form");
    if (form) form.requestSubmit(); else n.focus();
    return;
  }
  if (n.tagName === "SELECT") {
    n.selectedIndex = (n.selectedIndex + 1) % Math.max(1, n.options.length);
    n.dispatchEvent(new Event("change", { bubbles: true }));
    return;
  }
  n.click();
}

function padLoop() {
  requestAnimationFrame(padLoop);
  if (!document.hasFocus()) return; // the controllers are playing a game
  const pads = connectedPads();
  if (!pads.length) return;
  const nowMs = performance.now();
  for (const pad of pads) {
    const prev = padPrev.get(pad.index) || [];
    const down = pad.buttons.map((b) => b.pressed || b.value > 0.5);
    const pressed = (i) => down[i] && !prev[i];
    padPrev.set(pad.index, down);
    const locals = (state && state.locals) || [];
    const owned = locals.some((l) => l.dev === "pad" && l.pad === pad.index);
    // Start (Menu / Options) on a controller nobody has yet adds a player
    if (pressed(9) && !owned && !$("lobby").hidden) {
      if (joinPending && joinPending.pad === pad.index) $("local-join").requestSubmit();
      else startJoin("pad", pad.index, pad.id);
      continue;
    }
    if (pressed(0)) {
      if (joinPending && joinPending.pad === pad.index) { $("local-join").requestSubmit(); continue; }
      pressFocused();
    }
    if (pressed(1)) {
      if (joinPending && joinPending.pad === pad.index) cancelJoin();
      else if (document.activeElement) { document.activeElement.blur(); padFocus(null); }
    }
    let dx = (down[15] ? 1 : 0) - (down[14] ? 1 : 0);
    let dy = (down[13] ? 1 : 0) - (down[12] ? 1 : 0);
    const ax = pad.axes[0] || 0, ay = pad.axes[1] || 0;
    if (!dx && !dy && Math.hypot(ax, ay) > 0.6) {
      if (Math.abs(ax) > Math.abs(ay)) dx = Math.sign(ax); else dy = Math.sign(ay);
    }
    const fresh = pressed(12) || pressed(13) || pressed(14) || pressed(15);
    if ((dx || dy) && (fresh || nowMs > padRepeatAt)) {
      moveFocus(dx, dy);
      padRepeatAt = nowMs + (fresh ? 380 : 160);
    }
  }
}
updatePadBadge();
requestAnimationFrame(padLoop);

/* Panel layout: drag the gutters to change column widths, drag a panel's
   bottom-right corner to change its height, minimize a panel to its title
   bar. All of it is remembered on this PC. */

const layoutKey = "lobbyLayout2"; // v2.0.0 moved the panels, so older saved layouts are dropped
localStorage.removeItem("lobbyLayout");
let layout = {};
try { layout = JSON.parse(localStorage.getItem(layoutKey)) || {}; } catch (_) { layout = {}; }
layout.min = layout.min || {};
layout.h = layout.h || {};
function saveLayout() { localStorage.setItem(layoutKey, JSON.stringify(layout)); }

const panels = [...document.querySelectorAll(".card[data-panel]")];
function setMin(card, min) {
  card.classList.toggle("min", min);
  const btn = card.querySelector(".min-btn");
  btn.textContent = min ? "+" : "\u2013";
  btn.title = min ? "Show this panel" : "Minimize this panel";
  btn.setAttribute("aria-label", btn.title);
  btn.setAttribute("aria-expanded", String(!min));
}
for (const card of panels) {
  const name = card.dataset.panel;
  const head = card.querySelector(":scope > .chat-head, :scope > .games-head");
  head.classList.add("panel-head");
  const btn = el("button", { type: "button", class: "min-btn" });
  head.append(btn);
  btn.addEventListener("click", (e) => {
    e.stopPropagation();
    layout.min[name] = !card.classList.contains("min");
    setMin(card, layout.min[name]);
    saveLayout();
  });
  // a minimized panel's whole bar brings it back
  head.addEventListener("click", (e) => {
    if (!card.classList.contains("min") || e.target.closest("button, a, input, select")) return;
    layout.min[name] = false;
    setMin(card, false);
    saveLayout();
  });
  setMin(card, !!layout.min[name]);
  if (layout.h[name]) card.style.height = layout.h[name];
}
// the browser sets an inline height when a panel is resized by its corner
window.addEventListener("pointerup", () => {
  let dirty = false;
  for (const card of panels) {
    const h = card.classList.contains("min") ? layout.h[card.dataset.panel] : card.style.height;
    if ((h || "") !== (layout.h[card.dataset.panel] || "")) { layout.h[card.dataset.panel] = h || ""; dirty = true; }
  }
  if (dirty) saveLayout();
});

const lobbyEl = $("lobby");
function applyWidths() {
  if (layout.left) lobbyEl.style.setProperty("--left-w", layout.left + "px");
  else lobbyEl.style.removeProperty("--left-w");
  if (layout.right) lobbyEl.style.setProperty("--right-w", layout.right + "px");
  else lobbyEl.style.removeProperty("--right-w");
}
applyWidths();
for (const g of document.querySelectorAll(".gutter")) {
  g.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    g.setPointerCapture(e.pointerId);
    g.classList.add("dragging");
    document.body.classList.add("col-resizing");
    const box = lobbyEl.getBoundingClientRect();
    const pad = parseFloat(getComputedStyle(lobbyEl).paddingLeft) || 0;
    const move = (ev) => {
      const max = Math.max(260, box.width - 2 * pad - 320 - (g.dataset.gutter === "left" ? (layout.right || 340) : (layout.left || 300)));
      if (g.dataset.gutter === "left") layout.left = Math.round(Math.min(max, Math.max(200, ev.clientX - box.left - pad)));
      else layout.right = Math.round(Math.min(max, Math.max(240, box.right - pad - ev.clientX)));
      applyWidths();
    };
    const up = () => {
      g.classList.remove("dragging");
      document.body.classList.remove("col-resizing");
      g.removeEventListener("pointermove", move);
      g.removeEventListener("pointerup", up);
      g.removeEventListener("pointercancel", up);
      saveLayout();
    };
    g.addEventListener("pointermove", move);
    g.addEventListener("pointerup", up);
    g.addEventListener("pointercancel", up);
  });
  // double-click a gutter to put that column back to its normal width
  g.addEventListener("dblclick", () => { delete layout[g.dataset.gutter]; applyWidths(); saveLayout(); });
}
$("layout-reset").addEventListener("click", () => {
  layout = { min: {}, h: {} };
  saveLayout();
  applyWidths();
  for (const card of panels) { card.style.height = ""; setMin(card, false); }
  window.scrollTo(0, 0);
});
