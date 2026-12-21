"use strict";

const $ = (id) => document.getElementById(id);
let token = sessionStorage.getItem("lobbyToken") || "";
let lastChat = 0;
let chatCleared = -1; // -1: take the server's value without wiping
let selectedGame = localStorage.getItem("lobbyGame") || "";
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
  $("status").textContent = native ? (s.inGame ? s.status : "") : "";
  $("games-heading").textContent = isHost && native ? "Pick a game" : "Games";
  // a browser game is running: anyone can open it, and a launcher player
  // whose game window closed can go back in
  const playBanner = $("play-banner");
  playBanner.hidden = !s.play || (native && s.inGame);
  if (s.play) $("play-link").href = s.play;

  if (changed("players", playersKey(s.players), native, s.inGame, selectedGame, s.me.canKick)) {
    renderPlayers(s.players, native, s.inGame);
  }
  noteUptimes(s.players);
  renderIP(s, native, isHost);
  renderLocals(s, native);
  if (changed("board", s.board, s.canScore, s.players.map((p) => p.name), s.games.map((g) => g.id), selectedGame)) {
    renderBoard(s);
  }
  renderMusic(s, native, isHost);
  $("scan-note").textContent = native && s.lastScan ? "Last checked " + s.lastScan : "";
  $("scan-btn").hidden = !native;
  if (s.chatCleared > chatCleared) {
    if (chatCleared >= 0) $("chat-log").replaceChildren();
    chatCleared = s.chatCleared;
  }
  $("chat-clear").hidden = !s.me.canKick;
  renderChat(s.chat);
  if (changed("games", s.games, native, s.inGame, selectedGame, s.me.canHost, s.role)) {
    renderGames(s.games, native, s.inGame);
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
    if (p.dev === "pad") name.append(el("span", { class: "dev-tag", title: "Plays with a controller" }, "Controller"));
    if (p.you) name.append(el("span", { class: "you-tag" }, "(you)"));
    const li = el("li", {},
      el("span", { class: "dot" + (playing ? " playing" : ""), title: p.status }),
      el("div", { class: "who" }, name,
        el("span", { class: "conn-timer", title: "Time connected to the lobby" }, "Connected " + fmtDuration(p.up || 0)),
        el("span", {}, p.where ? `${p.status} · ${p.where}` : p.status)),
      playerBadge(p));
    if (p.local && p.slot > 0 && !inGame) {
      li.append(el("button", {
        class: "small subtle", textContent: "Remove",
        title: `Take ${p.name} off this PC`,
        onclick: () => act("/api/locals", { action: "remove", slot: p.slot }),
      }));
    }
    if (p.hostId && native) {
      const game = state.games.find((g) => g.id === p.hostGame);
      li.append(el("button", {
        class: "small", disabled: inGame, textContent: "Join",
        title: `Join ${p.name}'s ${game ? game.name : "game"}`,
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
  if (changed("players", playersKey(state.players), native, state.inGame, selectedGame, state.me.canKick)) {
    renderPlayers(state.players, native, state.inGame);
    noteUptimes(state.players);
  }
  if (changed("board", state.board, state.canScore, state.players.map((p) => p.name), state.games.map((g) => g.id), selectedGame)) {
    renderBoard(state);
  }
  if (changed("games", state.games, native, state.inGame, selectedGame, state.me.canHost, state.role)) {
    renderGames(state.games, native, state.inGame);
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

function renderGames(games, native, inGame) {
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
    ...renderGameStatus(g, native)));
  $("game-list").replaceChildren(...cards);

  const btn = $("start-btn");
  const canHost = !!(state && state.me.canHost);
  btn.hidden = !canHost;
  btn.disabled = !native || !canHost || inGame || !selectedGame;
  $("start-note").textContent = !native
    ? "Games start from PCs running the launcher. Download the launcher above to play."
    : inGame ? "A game is running on this PC."
    : !canHost ? "Waiting for the host to start a game. When they press Start for everyone, your game opens and joins theirs."
    : "You host the game. Everyone in the lobby joins you.";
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

$("start-btn").addEventListener("click", () => act("/api/start", { game: selectedGame }));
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
copyButton("copy-redirect", "redirect-uri");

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
  let hint;
  if (s.inGame) hint = "Players on this PC: " + locals.length + " of " + max + ".";
  else if (full) hint = `This PC has ${max} players, the most it can have.`;
  else if (pads.length) hint = `${locals.length} of ${max} players on this PC. To add a player, press Start (Menu or Options) on a controller.`;
  else hint = `${locals.length} of ${max} players on this PC. Connect an Xbox or PlayStation controller and press Start to add a player.`;
  $("local-hint").textContent = hint;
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
window.addEventListener("gamepadconnected", () => { updatePadBadge(); if (state) renderLocals(state, state.me.native); });
window.addEventListener("gamepaddisconnected", () => { updatePadBadge(); if (state) renderLocals(state, state.me.native); });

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

/* Music: the host's Spotify playlist, song requests and skip votes */

// The host's Spotify, streamed from the host's PC as 16-bit stereo PCM and
// played here with this player's own volume.
const stream = {
  want: false, ctx: null, gain: null, abort: null, next: 0, retry: 0, rest: null,
  setVolume() {
    if (this.gain) this.gain.gain.value = Math.pow(+$("vol").value / 100, 2);
  },
  note(text) { $("listen-note").textContent = text; },
  async start() {
    if (this.abort) return;
    clearTimeout(this.retry);
    if (!this.ctx) {
      this.ctx = new AudioContext();
      this.gain = this.ctx.createGain();
      this.gain.connect(this.ctx.destination);
    }
    this.setVolume();
    if (this.ctx.state === "suspended") this.ctx.resume().catch(() => {});
    const abort = new AbortController();
    this.abort = abort;
    this.next = 0;
    this.rest = null;
    let heard = false;
    try {
      const res = await fetch("/api/music/listen", { headers: { "X-Token": token }, signal: abort.signal });
      if (!res.ok) {
        const ct = res.headers.get("Content-Type") || "";
        const data = ct.includes("json") ? await res.json() : { error: (await res.text()).trim() };
        throw new Error(data.error || "Couldn't get the music from the host.");
      }
      const rate = +res.headers.get("X-Audio-Rate") || 32000;
      this.note("Playing the host's Spotify");
      const reader = res.body.getReader();
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        heard = true;
        this.play(value, rate);
      }
      throw new Error("The music stopped on the host's PC.");
    } catch (err) {
      if (abort.signal.aborted) return;
      this.note(err.message + (heard ? " Reconnecting..." : " Trying again shortly."));
    } finally {
      if (this.abort === abort) this.abort = null;
    }
    if (this.want) this.retry = setTimeout(() => this.want && this.start(), heard ? 1000 : 5000);
  },
  stop() {
    clearTimeout(this.retry);
    if (this.abort) { this.abort.abort(); this.abort = null; }
    if (this.ctx) { this.ctx.close().catch(() => {}); this.ctx = null; this.gain = null; }
    this.note("");
  },
  play(bytes, rate) {
    if (this.rest) { // the half sample left from last time
      const joined = new Uint8Array(this.rest.length + bytes.length);
      joined.set(this.rest);
      joined.set(bytes, this.rest.length);
      bytes = joined;
    }
    const frames = Math.floor(bytes.length / 4);
    this.rest = bytes.length > frames * 4 ? bytes.slice(frames * 4) : null;
    if (!frames || !this.ctx) return;
    const buf = this.ctx.createBuffer(2, frames, rate);
    const view = new DataView(bytes.buffer, bytes.byteOffset, frames * 4);
    const l = buf.getChannelData(0), r = buf.getChannelData(1);
    for (let i = 0; i < frames; i++) {
      l[i] = view.getInt16(i * 4, true) / 32768;
      r[i] = view.getInt16(i * 4 + 2, true) / 32768;
    }
    const now = this.ctx.currentTime;
    // keep about half a second of sound ready, so a slow moment on the
    // network doesn't cut out; start over if we fell behind or got ahead
    if (this.next < now + 0.05 || this.next > now + 3) this.next = now + 0.5;
    const src = this.ctx.createBufferSource();
    src.buffer = buf;
    src.connect(this.gain);
    src.start(this.next);
    this.next += buf.duration;
    $("listen-btn").hidden = this.ctx.state !== "suspended";
  },
};

function setStream(want) {
  if (want === stream.want) return;
  stream.want = want;
  if (want) stream.start(); else stream.stop();
}

// browsers only play sound after a click on the page
$("listen-btn").addEventListener("click", () => {
  if (stream.ctx) stream.ctx.resume().then(() => { $("listen-btn").hidden = true; }).catch(() => {});
});
document.addEventListener("click", () => {
  if (stream.ctx && stream.ctx.state === "suspended") stream.ctx.resume().then(() => { $("listen-btn").hidden = true; }).catch(() => {});
});

let muted = localStorage.getItem("lobbyMuted") === "1";
let volTimer = 0;

function renderMusic(s, native, isHost) {
  const m = s.music || {};
  const host = !!s.canScore; // the host's own player on the host PC
  // playlist: everyone gets the embedded player, unless they muted it
  const embed = m.pl && !muted ? m.pl + "?utm_source=generator&theme=0" : "";
  if (changed("playlist", embed)) {
    $("playlist-frame").src = embed || "about:blank";
  }
  $("playlist-box").hidden = !embed;
  $("mute-btn").textContent = muted ? "Unmute" : "Mute";
  $("mute-btn").classList.toggle("copied", muted);
  // players on other PCs hear the host's Spotify streamed from the host's PC
  const listen = !host && !!m.st;
  $("vol").hidden = !(host ? m.ok : listen);
  $("vol").title = host ? "Volume of the host's Spotify" : "Music volume on this PC";
  $("vol").setAttribute("aria-label", host ? "Spotify volume" : "Music volume");
  $("listen-row").hidden = !listen;
  setStream(listen && !muted);
  // now playing on the host's Spotify, and who asked for it
  const now = m.now;
  $("now").hidden = !now;
  if (now) {
    if ($("now-art").getAttribute("src") !== (now.art || "")) $("now-art").src = now.art || "";
    $("now-art").hidden = !now.art;
    $("now-title").textContent = now.name;
    $("now-artist").textContent = now.artist + (m.on ? "" : " (paused)");
    $("now-by").textContent = m.by ? "Requested by " + m.by : "";
    $("vote-btn").hidden = host;
    $("vote-btn").textContent = `Vote to skip (${m.v || 0}/${m.n || 1})`;
  }
  // the host's own Spotify buttons: previous, play/pause, next
  $("transport").hidden = !(host && m.ok);
  $("play-btn").classList.toggle("playing", !!m.on);
  $("play-btn").title = m.on ? "Pause" : "Play";
  $("play-btn").setAttribute("aria-label", $("play-btn").title);
  if (changed("queue", m.q)) {
    $("queue-list").replaceChildren(...(m.q || []).map((r, i) => el("li", {},
      el("span", { class: "muted small-text" }, i === 0 ? "Next" : String(i + 1)),
      r.art ? el("img", { src: r.art, alt: "" }) : null,
      el("span", { class: "q-text", title: `${r.name} by ${r.artist}` }, `${r.name} · ${r.artist}`),
      el("span", { class: "q-by" }, "requested by " + r.by))));
  }
  $("song-search").hidden = !m.ok;
  $("song-q").placeholder = host ? "Search for a song or playlist to play" : "Search for a song to request";
  if (!m.ok) $("song-results").replaceChildren();
  $("music-note").textContent = m.ok
    ? (now ? "" : "Spotify is linked. Request a song, or start playing on the host's Spotify.")
    : m.pl || listen ? "" : host ? "Share a playlist or link Spotify below to get music going." : "No music yet. The host can share a Spotify playlist or turn on song requests.";
  // host setup
  const setup = s.musicSetup;
  $("music-setup").hidden = !setup;
  if (setup) {
    $("redirect-uri").textContent = setup.redirect;
    if (document.activeElement !== $("client-id") && !$("client-id").value) $("client-id").value = setup.clientId || "";
    $("link-spotify").hidden = !setup.clientId || setup.linked;
    $("unlink-spotify").hidden = !setup.linked;
    $("music-error").textContent = setup.error || "";
    if (!setup.clientId && !m.pl && !$("music-setup").dataset.opened) { $("music-setup").open = true; $("music-setup").dataset.opened = "1"; }
  }
}

$("mute-btn").addEventListener("click", () => {
  muted = !muted;
  localStorage.setItem("lobbyMuted", muted ? "1" : "0");
  // the host's mute also turns down their Spotify, which everyone in the room hears
  if (state && state.canScore && state.music && state.music.ok) {
    api("/api/music/volume", { percent: muted ? 0 : +$("vol").value }).catch(() => {});
  }
  delete rendered.playlist;
  if (state) renderMusic(state, state.me.native, state.role === "host");
});
$("vol").value = localStorage.getItem("lobbyVolume") || "60";
$("vol").addEventListener("input", () => {
  localStorage.setItem("lobbyVolume", $("vol").value);
  if (!(state && state.canScore)) { // a player's own volume, on this PC
    if (muted && +$("vol").value > 0) { muted = false; localStorage.setItem("lobbyMuted", "0"); delete rendered.playlist; renderMusic(state, state.me.native, state.role === "host"); }
    stream.setVolume();
    return;
  }
  clearTimeout(volTimer);
  volTimer = setTimeout(() => {
    if (muted) { muted = false; localStorage.setItem("lobbyMuted", "0"); delete rendered.playlist; }
    api("/api/music/volume", { percent: +$("vol").value }).catch((err) => { $("start-error").textContent = err.message; });
  }, 250);
});
$("skip-btn").addEventListener("click", () => act("/api/music/skip", {}));
$("prev-btn").addEventListener("click", () => act("/api/music/control", { action: "prev" }));
$("play-btn").addEventListener("click", () => {
  const playing = $("play-btn").classList.toggle("playing"); // show it right away
  act("/api/music/control", { action: playing ? "play" : "pause" });
});
$("vote-btn").addEventListener("click", () => act("/api/music/vote", {}));
$("song-search").addEventListener("submit", async (e) => {
  e.preventDefault();
  const q = $("song-q").value.trim();
  if (!q) return;
  $("song-results").replaceChildren(el("li", { class: "muted" }, "Searching..."));
  try {
    const res = await api("/api/music/search?q=" + encodeURIComponent(q));
    const host = !!(state && state.canScore);
    const button = (label, cls, done, run) => el("button", {
      type: "button", class: "small" + (cls ? " " + cls : ""), textContent: label,
      onclick: async (ev) => {
        ev.target.disabled = true;
        try {
          await run();
          ev.target.textContent = done;
        } catch (err) {
          ev.target.disabled = false;
          $("start-error").textContent = err.message;
        }
      },
    });
    // the host plays a song or playlist right away; everyone can request songs
    const items = (res.tracks || []).map((t) => el("li", {},
      t.art ? el("img", { src: t.art, alt: "" }) : null,
      el("span", { class: "q-text", title: `${t.name} by ${t.artist}` }, `${t.name} · ${t.artist}`),
      host ? button("Play now", "primary", "Playing", () => api("/api/music/play", { uri: t.uri, name: `${t.name} by ${t.artist}` })) : null,
      button(host ? "Queue" : "Request", "", host ? "Queued" : "Requested", () => api("/api/music/request", { uri: t.uri }))));
    const lists = (res.playlists || []);
    if (host && lists.length) {
      items.push(el("li", { class: "results-head" }, "Playlists"));
      for (const p of lists) {
        items.push(el("li", {},
          p.art ? el("img", { src: p.art, alt: "" }) : null,
          el("span", { class: "q-text", title: `${p.name} by ${p.owner}` }, `${p.name} · ${p.tracks} songs`),
          button("Play", "primary", "Playing", () => api("/api/music/play", { uri: p.uri, name: `the playlist ${p.name}` }))));
      }
    }
    $("song-results").replaceChildren(...(items.length ? items : [el("li", { class: "muted" }, "No songs found.")]));
  } catch (err) {
    $("song-results").replaceChildren(el("li", { class: "error" }, err.message));
  }
});
$("playlist-form").addEventListener("submit", (e) => {
  e.preventDefault();
  act("/api/music/setup", { playlist: $("playlist-link").value.trim() });
  $("playlist-link").value = "";
});
$("playlist-clear").addEventListener("click", () => act("/api/music/setup", { playlist: "" }));
$("client-form").addEventListener("submit", (e) => {
  e.preventDefault();
  act("/api/music/setup", { clientId: $("client-id").value.trim() });
});
$("unlink-spotify").addEventListener("click", () => act("/api/music/setup", { unlink: true }));

/* Panel layout: drag the gutters to change column widths, drag a panel's
   bottom-right corner to change its height, minimize a panel to its title
   bar. All of it is remembered on this PC. */

const layoutKey = "lobbyLayout";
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
});
