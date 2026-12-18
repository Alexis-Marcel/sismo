// sismo's page: polls the JSON every minute and redraws. No framework, no
// external request; the world's shapes and country positions come projected
// in world.json.
"use strict";

const NS = "http://www.w3.org/2000/svg";
const REFRESH = 60000;
const $ = (id) => document.getElementById(id);

const state = {
  world: null,
  topic: "",
  events: [],
  now: new Date(),
  selected: 0,
  rising: null, // ids rising at the last refresh; null before the first
  hot: 0,
  view: "top", // "top" or "lines"
  stories: [],
  trail: [], // the detail views opened, the current last: ["event", id] or ["story", id]
};

function el(tag, attrs, ...kids) {
  const svg = ["svg", "g", "path", "circle", "line", "text", "rect"].includes(tag);
  const n = svg ? document.createElementNS(NS, tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "on") for (const [e, f] of Object.entries(v)) n.addEventListener(e, f);
    else n.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k !== null && k !== undefined) n.append(k);
  return n;
}

const fmt = new Intl.NumberFormat("en-US");
const name = (c) => (c && state.world && state.world.names[c]) || c || "Unknown";

function ago(t, now = state.now) {
  const m = Math.max(0, Math.round((now - new Date(t)) / 60000));
  if (m < 60) return m + " min";
  const h = Math.floor(m / 60);
  if (h >= 24) return Math.floor(h / 24) + " d";
  return h < 6 && m % 60 ? `${h} h ${String(m % 60).padStart(2, "0")}` : h + " h";
}

async function get(url) {
  const r = await fetch(url, { credentials: "same-origin", cache: "no-store" });
  if (!r.ok) throw new Error(url + ": " + r.status);
  return r.json();
}

/* ---------- map ---------- */

function drawWorld() {
  const w = state.world;
  const svg = $("map");
  svg.setAttribute("viewBox", `0 0 ${w.w} ${w.h}`);
  svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
  svg.replaceChildren(
    el("g", { id: "lands" }, w.shapes.map((s) => el("path", { class: "land", d: s.d, "data-iso": s.iso }))),
    el("g", { id: "marks" }),
    el("g", { id: "labels" }),
  );
}

function radius(score, max) {
  return 2.5 + 15 * Math.sqrt(Math.max(score, 0) / Math.max(max, 1));
}

function drawMarks() {
  const w = state.world;
  const marks = $("marks");
  const lands = document.querySelectorAll(".land");
  const placed = state.events.filter((e) => e.places.length && w.centres[e.places[0]]);
  const max = Math.max(1, ...placed.map((e) => e.score));
  const covered = new Set(placed.map((e) => e.places[0]));
  lands.forEach((l) => l.classList.toggle("on", covered.has(l.dataset.iso)));

  const rising = new Set(state.events.filter((e) => e.rising).map((e) => e.id));
  // a story pulses once when it starts rising; at first load, only the five strongest
  const fresh = state.rising === null
    ? new Set(placed.filter((e) => e.rising).slice(0, 5).map((e) => e.id))
    : state.rising === undefined ? new Set()
      : new Set([...rising].filter((id) => !state.rising.has(id)));
  state.rising = rising;

  const nodes = [];
  // biggest first so small marks stay clickable on top
  for (const e of [...placed].sort((a, b) => b.score - a.score)) {
    const [x, y] = w.centres[e.places[0]];
    const r = radius(e.score, max);
    const cls = e.rising ? " rising" : "";
    nodes.push(el("circle", {
      class: "mark" + cls, cx: x, cy: y, r, "data-id": e.id,
      on: {
        mouseenter: (ev) => hover(e.id, ev), mousemove: (ev) => moveTip(ev),
        mouseleave: () => hover(0), click: () => open(e.id),
      },
    }));
    if (fresh.has(e.id)) nodes.push(el("circle", { class: "pulse", cx: x, cy: y, r, style: `animation-delay:${nodes.length * 40}ms` }));
  }
  // the small centre dot of each country with stories
  for (const c of covered) {
    const [x, y] = w.centres[c];
    const warm = placed.some((e) => e.places[0] === c && e.rising);
    nodes.push(el("circle", { class: "core" + (warm ? " rising" : ""), cx: x, cy: y, r: 1.1 }));
  }
  marks.replaceChildren(...nodes);

  // name the five countries carrying the most weight
  const weight = new Map();
  for (const e of placed) weight.set(e.places[0], (weight.get(e.places[0]) || 0) + e.score);
  const top = [...weight].sort((a, b) => b[1] - a[1]).slice(0, 8);
  const taken = []; // label boxes already placed: a label that would touch one is left out
  const labels = [];
  for (const [c] of top) {
    const [x, y] = w.centres[c];
    const r = radius(Math.max(...placed.filter((e) => e.places[0] === c).map((e) => e.score)), max);
    const box = { x0: x + r + 3, x1: x + r + 6 + name(c).length * 6.4, y0: y - 6, y1: y + 6 };
    if (taken.some((b) => box.x0 < b.x1 && b.x0 < box.x1 && box.y0 < b.y1 && b.y0 < box.y1)) continue;
    taken.push(box);
    labels.push(el("text", { class: "label-place", x: box.x0 + 1, y: y + 3 }, name(c)));
    if (labels.length === 5) break;
  }
  $("labels").replaceChildren(...labels);

  const unplaced = state.events.length - placed.length;
  $("unplaced").textContent = unplaced ? `${unplaced} stories without a place are listed only` : "";
  focus();
}

function focus() {
  const id = state.hot || state.selected;
  const e = state.events.find((x) => x.id === id);
  $("map").classList.toggle("dim", !!e);
  document.querySelectorAll(".mark").forEach((m) => m.classList.toggle("hot", +m.dataset.id === id));
  const places = new Set(e ? e.places : []);
  document.querySelectorAll(".land").forEach((l) => l.classList.toggle("focus", places.has(l.dataset.iso)));
  document.querySelectorAll("#list li").forEach((li) => li.classList.toggle("hot", +li.dataset.id === state.hot));
}

function hover(id, ev) {
  state.hot = id;
  focus();
  const tip = $("tip");
  const e = state.events.find((x) => x.id === id);
  if (!e) { tip.hidden = true; return; }
  tip.replaceChildren(
    el("b", null, e.title),
    el("span", null, `${e.topic} · ${e.sources} sources · ${e.countries.length} countries · ${name(e.places[0])}`),
  );
  tip.hidden = false;
  if (ev) moveTip(ev);
}

function moveTip(ev) {
  const tip = $("tip");
  const box = tip.parentElement.getBoundingClientRect();
  let x = ev.clientX - box.left + 14, y = ev.clientY - box.top + 14;
  if (x + tip.offsetWidth > box.width - 8) x = ev.clientX - box.left - tip.offsetWidth - 14;
  if (y + tip.offsetHeight > box.height - 8) y = ev.clientY - box.top - tip.offsetHeight - 14;
  tip.style.left = x + "px";
  tip.style.top = y + "px";
}

/* ---------- list ---------- */

function drawTopics(topics) {
  const nav = $("topics");
  if (nav.childElementCount) return;
  const all = [["", "All"], ...topics.map((t) => [t, t[0].toUpperCase() + t.slice(1)])];
  nav.replaceChildren(...all.map(([t, label]) => el("button", {
    type: "button", "aria-pressed": String(t === state.topic),
    on: { click: (ev) => {
      state.topic = t;
      state.rising = undefined; // a new selection, not new rising stories: no pulse
      nav.querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", String(b === ev.currentTarget)));
      refresh();
    } },
  }, label === "Ai" ? "AI" : label)));
}

function drawList() {
  const top = state.events.slice(0, 60);
  $("list").replaceChildren(...top.map((e, i) => el("li", {
    "data-id": e.id,
    on: { click: () => open(e.id), mouseenter: () => { state.hot = e.id; focus(); }, mouseleave: () => { state.hot = 0; focus(); } },
  },
  el("span", { class: "rank" }, String(i + 1).padStart(2, "0")),
  el("div", { class: "title", title: e.title }, e.title),
  el("div", { class: "score" }, e.score.toFixed(1), e.rising ? el("small", null, "RISING") : null,
    el("small", { class: "age", title: "first seen" }, ago(e.first_seen))),
  el("div", { class: "meta" },
    el("span", { class: "topic" }, e.topic),
    el("span", null, `${e.sources} outlets`),
    el("span", { title: e.countries.map(name).join(", ") }, `${e.countries.length} countries`),
    e.places.length ? el("span", { title: e.places.map(name).join(", ") }, "→ " + e.places[0]) : null),
  )));
}

/* ---------- detail ---------- */

function open(id) { go(["event", id]); }
function openStory(id) { go(["story", id]); }

// go shows a detail view on top of the trail; Back returns to the one before.
function go(view) {
  state.trail.push(view);
  show();
}

function show() {
  const [kind, id] = state.trail[state.trail.length - 1];
  if (kind === "story") return showStory(id);
  return showEvent(id);
}

function mount(...kids) {
  $("detail").replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined));
  const prev = state.trail[state.trail.length - 2];
  $("back").textContent = prev ? (prev[0] === "story" ? "← Storyline" : "← Story") : state.view === "lines" ? "← Storylines" : "← Top stories";
  $("list-view").hidden = true;
  $("detail-view").hidden = false;
  $("detail-view").scrollTop = 0;
}

const current = (kind, id) => {
  const t = state.trail[state.trail.length - 1];
  return t && t[0] === kind && t[1] === id;
};

async function showEvent(id) {
  state.selected = id;
  focus();
  let d;
  try { d = await get("api/event/" + id); } catch (err) {
    console.error(err);
    if (current("event", id)) mount(el("p", { class: "empty" }, "This event is no longer kept: events older than the retention are dropped."));
    return;
  }
  if (!current("event", id)) return;
  const e = d.event;
  const stat = (k, v) => el("div", null, el("dt", null, k), el("dd", null, v));
  const liveBox = el("section", { class: "live", "aria-label": "Live" },
    el("div", { class: "live-head" }, el("b", null, "Live"), el("span", { class: "muted" }, "looking for a channel…")));
  mount(
    el("div", { class: "d-kicker" }, e.topic, e.rising ? el("span", { class: "warm" }, "Rising") : null),
    el("h1", { class: "d-title" }, e.title),
    el("dl", { class: "d-stats" },
      stat("Score", e.score.toFixed(1)), stat("Articles", fmt.format(e.articles)),
      stat("Outlets", fmt.format(e.sources)), stat("Per hour", e.velocity.toFixed(1))),
    el("p", { class: "d-line" }, el("b", null, "About"), e.places.length ? e.places.slice(0, 6).map(name).join(", ") : "—"),
    el("p", { class: "d-line" }, el("b", null, "Languages"), e.langs.join(" ") || "—"),
    el("p", { class: "d-line" }, el("b", null, "Seen"), `first ${ago(e.first_seen)} ago, last ${ago(e.last_seen)} ago`),
    liveBox,
    el("div", null, d.groups.map((g) => el("section", { class: "group" },
      el("h3", null, name(g.country), el("span", null, `${g.outlets} outlet${g.outlets > 1 ? "s" : ""}`)),
      g.headlines.map((h) => el("a", { href: h.url, target: "_blank", rel: "noopener noreferrer" },
        el("div", { class: "h", lang: h.lang || null }, h.title),
        el("div", { class: "o" }, `${h.outlet} · ${h.lang || "?"} · ${ago(h.published)}`)))))),
  );
  drawLive(id, liveBox);
}

/* ---------- live ---------- */

// drawLive asks which channel to watch the event on. Nothing plays until the
// user clicks "Watch live".
async function drawLive(id, box) {
  let d;
  try { d = await get("api/live/" + id); } catch (err) { d = { channels: [] }; }
  if (!current("event", id) || !box.isConnected) return;
  const head = el("div", { class: "live-head" }, el("b", null, "Live"));
  const chs = d.channels || [];
  const best = chs.find((c) => c.state === "live" && c.embed);
  if (!best) {
    const off = chs.length && chs.every((c) => c.state === "off");
    head.append(el("span", { class: "muted" }, off ? "no channel live now" : "not available"));
    box.replaceChildren(head, chs.length ? alternates(chs, "Try on YouTube") : "");
    return;
  }
  head.append(el("span", { class: "muted" }, "checked just now"));
  const frame = el("div", { class: "live-frame", hidden: "" });
  const watch = el("button", { type: "button", class: "watch", on: { click: () => {
    frame.replaceChildren(el("iframe", {
      src: best.embed + "?autoplay=1&rel=0", title: best.name + " live",
      allow: "autoplay; encrypted-media; picture-in-picture; fullscreen", allowfullscreen: "",
      referrerpolicy: "strict-origin-when-cross-origin",
    }));
    frame.hidden = false;
    watch.remove();
  } } }, "▶ Watch live");
  box.replaceChildren(head,
    el("div", { class: "live-ch" }, el("span", { class: "on" }, "On air"), best.name,
      el("small", null, [best.why || "international", best.lang, best.now_showing].filter(Boolean).join(" · "))),
    watch, frame,
    alternates(chs.filter((c) => c !== best), "Also"));
}

function alternates(chs, label) {
  if (!chs.length) return "";
  return el("div", { class: "live-alt" }, el("span", null, label),
    chs.map((c) => el("a", { href: c.watch_url, target: "_blank", rel: "noopener noreferrer", title: c.why || "" },
      c.name + (c.state === "live" ? " ●" : ""))));
}

function close() {
  state.trail.pop();
  if (state.trail.length) return show();
  state.selected = 0;
  $("detail-view").hidden = true;
  $("list-view").hidden = false;
  focus();
}

/* ---------- storylines ---------- */

function spark(daily, cls) {
  const n = daily.length, W = 112, H = 30, gap = 2;
  const bw = (W - gap * (n - 1)) / n;
  const max = Math.max(1, ...daily);
  return el("svg", { class: cls, viewBox: `0 0 ${W} ${H}`, preserveAspectRatio: "none", "aria-hidden": "true" },
    daily.map((c, i) => {
      const h = c ? Math.max(1.5, (c / max) * H) : 0.75;
      return el("rect", { class: i === n - 1 ? "today" : null, x: i * (bw + gap), y: H - h, width: bw, height: h });
    }));
}

function drawLines() {
  const list = $("lines");
  if (!state.stories.length) {
    list.replaceChildren(el("li", { class: "empty" },
      "No storyline yet. Stories are linked across days as events come in: the first appear after a few hours of reading."));
    return;
  }
  list.replaceChildren(...state.stories.map((s) => el("li", { "data-id": s.id, on: { click: () => openStory(s.id) } },
    el("div", { class: "title", title: s.title }, s.title),
    spark(s.daily, "spark"),
    el("div", { class: "meta" },
      el("span", { class: "topic" }, s.topic),
      el("span", null, "day " + s.day),
      el("span", { class: "trend " + s.trend }, s.trend),
      el("span", null, `${s.events} events`),
      el("span", { title: "outlets over the last 24 hours" }, `${fmt.format(s.sources_24h)} today`)),
  )));
}

async function showStory(id) {
  let d;
  try { d = await get("api/story/" + id); } catch (err) {
    console.error(err);
    if (current("story", id)) mount(el("p", { class: "empty" }, "This storyline is no longer kept."));
    return;
  }
  if (!current("story", id)) return;
  const s = d.story;
  const stat = (k, v) => el("div", null, el("dt", null, k), el("dd", null, v));
  const first = new Date(state.now.getTime() - (s.daily.length - 1) * 86400000);
  const short = (t) => t.toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
  mount(
    el("div", { class: "d-kicker" }, "Storyline · " + s.topic, el("span", { class: "trend " + s.trend }, s.trend)),
    el("h1", { class: "d-title" }, s.title),
    el("dl", { class: "d-stats" },
      stat("Day", String(s.day)), stat("Events", fmt.format(s.events)),
      stat("Outlets", fmt.format(s.sources)), stat("Last 24 h", fmt.format(s.sources_24h))),
    spark(s.daily, "d-spark"),
    el("div", { class: "d-spark-axis" }, el("span", null, short(first)), el("span", null, "outlets per day · UTC"), el("span", null, "today")),
    d.timeline.map((day) => el("section", { class: "day" },
      el("h3", null, new Date(day.day + "T00:00:00Z").toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }),
        el("span", null, `${fmt.format(day.sources)} outlets`)),
      day.events.map((e) => el("button", { type: "button", on: { click: () => open(e.id) } },
        el("div", { class: "h" }, e.title),
        el("div", { class: "o" }, [`${e.sources} outlets`, `${e.countries} countries`, e.places.length ? "→ " + e.places.map(name).join(", ") : ""].filter(Boolean).join(" · ")))),
      day.more ? el("div", { class: "more" }, `+ ${day.more} smaller`) : null)),
  );
}

function setView(v) {
  state.view = v;
  $("tab-top").setAttribute("aria-selected", String(v === "top"));
  $("tab-lines").setAttribute("aria-selected", String(v === "lines"));
  $("topics").hidden = $("list").hidden = v !== "top";
  $("lines").hidden = $("lines-head").hidden = v !== "lines";
  if (!$("detail-view").hidden) { state.trail = []; close(); }
}

/* ---------- seismograph ---------- */

function drawStrip(a) {
  const svg = $("seismo");
  const n = a.counts.length, W = 1000, H = 100, mid = H / 2;
  const max = Math.max(1, ...a.counts);
  svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
  const step = W / n;
  // a mirrored step trace: the needle's swing grows with the flow of
  // articles. The scale stops at three times the usual level so that one
  // burst (a backfill, a feed catching up) does not flatten the rest; a
  // clipped step gets a small mark at the edge.
  const sorted = [...a.counts].filter((c) => c > 0).sort((x, y) => x - y);
  const usual = sorted.length ? sorted[Math.floor(sorted.length * 0.9)] : 1;
  const cap = Math.max(1, Math.min(max, usual * 3));
  const amp = (c) => Math.min(c / cap, 1) * (mid - 6);
  const clipped = [];
  let top = `M0,${mid}`, bottom = "";
  a.counts.forEach((c, i) => {
    const x0 = i * step, x1 = x0 + step, h = amp(c);
    top += `L${x0},${mid - h}L${x1},${mid - h}`;
    bottom = `L${x1},${mid + h}L${x0},${mid + h}` + bottom;
    if (c > cap) clipped.push(el("rect", { class: "clip", x: x0, y: 0, width: Math.max(step - 1, 1), height: 3 }));
  });
  const area = top + `L${W},${mid}` + bottom + "Z";
  const since = new Date(a.since).getTime();
  const lines = [], ticks = [];
  for (let i = 0; i <= n; i++) {
    const t = new Date(since + i * a.step_minutes * 60000);
    if (t.getUTCMinutes() !== 0) continue;
    const x = i * step;
    if (t.getUTCHours() % 3 === 0) {
      lines.push(el("line", { class: "hour", x1: x, x2: x, y1: 0, y2: H }));
      ticks.push(el("span", { style: `left:${(x / W) * 100}%` }, String(t.getUTCHours()).padStart(2, "0") + ":00"));
    }
  }
  svg.replaceChildren(
    ...lines,
    el("line", { class: "axis", x1: 0, x2: W, y1: mid, y2: mid }),
    el("path", { class: "trace-fill", d: area }),
    ...clipped,
  );
  $("ticks").replaceChildren(...ticks);
  const last = a.counts[n - 1], prev = a.counts[n - 2] || 0;
  $("strip-now").textContent = `last quarter hour ${fmt.format(prev)} · in progress ${fmt.format(last)} · peak ${fmt.format(max)} · UTC`;
  $("f-articles").textContent = fmt.format(a.counts.reduce((s, c) => s + c, 0));
}

/* ---------- refresh ---------- */

function clock() {
  const d = new Date();
  $("f-date").textContent = d.toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }) + " · UTC";
  $("f-time").textContent = d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", timeZone: "UTC" });
}

async function refresh() {
  try {
    const q = state.topic ? "&topic=" + state.topic : "";
    const [ev, act, st] = await Promise.all([get("api/events?limit=300" + q), get("api/activity"),
      get("api/stories").catch(() => ({ stories: [] }))]);
    state.now = new Date(ev.now);
    state.events = ev.events;
    drawTopics(ev.topics);
    drawMarks();
    drawList();
    state.stories = st.stories;
    drawLines();
    drawStrip(act);
    $("f-events").textContent = fmt.format(act.events);
    $("f-rising").textContent = fmt.format(act.rising);
    $("f-countries").textContent = fmt.format(act.countries);
    $("updated").textContent = "updated " + state.now.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", timeZone: "UTC" }) + " UTC";
  } catch (err) {
    console.error(err);
    $("updated").textContent = "offline, retrying";
  }
}

async function start() {
  clock();
  setInterval(clock, 15000);
  $("back").addEventListener("click", close);
  $("tab-top").addEventListener("click", () => setView("top"));
  $("tab-lines").addEventListener("click", () => setView("lines"));
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") close(); });
  state.world = await get("world.json");
  drawWorld();
  await refresh();
  setInterval(refresh, REFRESH);
}

start();
