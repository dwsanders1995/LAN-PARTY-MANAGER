"use strict";

const $ = (id) => document.getElementById(id);
let token = sessionStorage.getItem("lobbyToken") || "";
let lastChat = 0;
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
  if (res.status === 401) throw Object.assign(new Error("not in lobby"), { auth: true });
  const ct = res.headers.get("Content-Type") || "";
  const data = ct.includes("json") ? await res.json() : { error: (await res.text()).trim() };
  if (!res.ok) throw new Error(data.error || "Something went wrong.");
  return data;
}

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (k in node) node[k] = v;
    else node.setAttribute(k, v);
  }
  for (const c of children) node.append(c);
  return node;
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
    if (!info.native) return;
    $("remote-box").hidden = false;
    if (info.name && !input.value) input.value = info.name;
    if (info.address) {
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
      showLanding("You left the lobby. Enter your name to come back.");
      return;
    }
    $("status").textContent = "Lost contact with the launcher. Retrying...";
  }
  pollTimer = setTimeout(poll, 1000);
}

function render() {
  const s = state;
  const native = s.me.native;
  $("me-line").textContent = native
    ? `You are ${s.me.name} on ${s.pc}` + (s.linked ? `, linked to the lobby at ${s.linked}` : "")
    : `You are ${s.me.name}, in the lobby hosted by ${s.pc}`;
  $("status").textContent = native ? (s.inGame ? s.status : "") : "";

  if (changed("players", s.players, native, s.inGame)) renderPlayers(s.players, native, s.inGame);
  renderChat(s.chat);
  if (changed("games", s.games, native, s.inGame, selectedGame)) renderGames(s.games, native, s.inGame);

  $("share-line").textContent = s.urls.length
    ? "Friends on a Mac, Linux, phone or any PC without the launcher can join this lobby from a browser at " +
      s.urls.join(" or ")
    : "";
}

function renderPlayers(players, native, inGame) {
  $("player-count").textContent = players.length;
  const items = players.map((p) => {
    const playing = /^(Playing|Hosting)/.test(p.status);
    const name = el("b", {}, p.name);
    if (p.you) name.append(el("span", { class: "you-tag" }, "(you)"));
    const li = el("li", {},
      el("span", { class: "dot" + (playing ? " playing" : ""), title: p.status }),
      el("div", { class: "who" }, name, el("span", {}, `${p.status} · ${p.where}`)));
    if (p.hostId && native) {
      const game = state.games.find((g) => g.id === p.hostGame);
      li.append(el("button", {
        class: "small", disabled: inGame, textContent: "Join",
        title: `Join ${p.name}'s ${game ? game.name : "game"}`,
        onclick: () => act("/api/joingame", { hostId: p.hostId }),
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

function renderGames(games, native, inGame) {
  if (!games.some((g) => g.id === selectedGame)) selectedGame = games.length ? games[0].id : "";
  const cards = games.map((g) => el("button", {
    class: "game", type: "button", "aria-pressed": String(g.id === selectedGame),
    onclick: () => { selectedGame = g.id; localStorage.setItem("lobbyGame", g.id); renderGames(games, native, inGame); },
  },
    el("b", {}, g.name),
    native
      ? el("span", { class: g.installed ? "" : "missing" }, g.installed ? "Ready on this PC" : "Not set up on this PC")
      : el("span", {}, "Plays on launcher PCs")));
  $("game-list").replaceChildren(...cards);

  const btn = $("start-btn");
  btn.disabled = !native || inGame || !selectedGame;
  $("start-note").textContent = !native
    ? "Games start from PCs running the launcher. You can chat and see when a game starts."
    : inGame ? "A game is running on this PC." : "You host the game. Everyone in the lobby joins you.";
}

async function act(path, body) {
  $("start-error").textContent = "";
  try {
    await api(path, body);
    poll();
  } catch (err) {
    $("start-error").textContent = err.message;
  }
}

$("start-btn").addEventListener("click", () => act("/api/start", { game: selectedGame }));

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
