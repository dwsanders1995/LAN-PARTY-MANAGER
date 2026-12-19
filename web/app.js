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
    ? `You are ${s.me.name} on ${s.pc}` + (!isHost && s.linked ? `, linked to the lobby at ${s.linked}` : "")
    : `You are ${s.me.name}, in the lobby hosted by ${s.pc}`;
  $("status").textContent = native ? (s.inGame ? s.status : "") : "";
  $("games-heading").textContent = isHost && native ? "Pick a game" : "Games";
  // a browser game is running: anyone can open it, and a launcher player
  // whose game window closed can go back in
  const playBanner = $("play-banner");
  playBanner.hidden = !s.play || (native && s.inGame);
  if (s.play) $("play-link").href = s.play;

  if (changed("players", s.players, native, s.inGame, selectedGame, s.me.canKick)) {
    renderPlayers(s.players, native, s.inGame);
  }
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
    ? "Friends can download LANPartyClient.exe or join from a browser at " + s.urls.join(" or ")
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
    if (p.you) name.append(el("span", { class: "you-tag" }, "(you)"));
    const li = el("li", {},
      el("span", { class: "dot" + (playing ? " playing" : ""), title: p.status }),
      el("div", { class: "who" }, name, el("span", {}, `${p.status} · ${p.where}`)),
      playerBadge(p));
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
  if (changed("players", state.players, native, state.inGame, selectedGame, state.me.canKick)) {
    renderPlayers(state.players, native, state.inGame);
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

function renderHostGameStatus(g, sync) {
  if (sync.state === "ready") {
    return [el("span", { class: "ready-text" }, "Ready to host & share on LAN")];
  }
  const nodes = [el("span", { class: "missing" }, "Not set up on this PC")];
  if (g.setupHelp) {
    nodes.push(el("span", { class: "setup-hint" }, g.setupHelp));
  }
  return nodes;
}

function renderClientSyncStatus(g, sync) {
  if (sync.state === "ready") {
    const nodes = [el("span", { class: "ready-text" }, "Ready on this PC")];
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
      el("span", { class: "syncing-text" }, "Available from host · syncing automatically"),
      el("div", { class: "game-actions" },
        el("button", {
          type: "button", class: "small", textContent: "Sync now",
          onclick: (e) => { e.stopPropagation(); act("/api/sync", { game: g.id }); },
        })),
    ];
  }
  return [el("span", { class: "missing" }, "Waiting for host to share " + g.name)];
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
    ? "Games start from PCs running the launcher. Download LANPartyClient.exe above to play."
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
