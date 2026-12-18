// sismo's page: polls the JSON every minute and redraws. No framework, no
// external request; the world's shapes and country positions come projected
// in world.json.
//
// Everything the page shows from the API comes from the outside world
// (headlines, outlet names, URLs): it only ever enters the page as text
// nodes or attribute values through el(), never as HTML, and links go
// through safeURL. The page speaks French by default and English on demand
// (the FR/EN switch, remembered in localStorage); every UI string is in TEXT.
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
  view: "top", // "top", "lines" or "feed"
  feed: null, // the last /api/brief answer
  feedState: "", // "", "loading", "soon" (no /api/brief) or "fail"
  stories: [],
  trail: [], // the detail views opened, the current last: ["event", id] or ["story", id]
};

/* ---------- language ---------- */

const TEXT = {
  fr: {
    title: "sismo · le sismographe du monde",
    sub: "Le sismographe du monde",
    fEvents: "Sujets · 24 h", fArticles: "Articles · 24 h", fRising: "En hausse", fCountries: "Pays des médias",
    mapLabel: "Carte du monde des sujets", mapImg: "Sujets par pays",
    legendOne: "Un sujet, sur le pays qu'il concerne", legendSize: "Taille : score de couverture", legendRising: "En hausse",
    unplaced: (n) => `${n} sujets sans lieu sont seulement listés`,
    viewNav: "Vue", tabTop: "À la une", tabLines: "Fils d'actualité", topicNav: "Thème",
    linesHead: "Sujets suivis sur plusieurs jours · 7 derniers jours · médias par jour sur 14 jours",
    back: "← Retour", backStory: "← Sujet", backLine: "← Fil", backTop: "← À la une", backLines: "← Fils d'actualité",
    stripLabel: "Activité", stripSub: "articles publiés par quart d'heure · dernières 24 heures",
    stripNow: (p, l, m) => `dernier quart d'heure ${p} · en cours ${l} · pic ${m} · UTC`,
    all: "Tous",
    topics: { geopolitics: "Géopolitique", politics: "Politique", economy: "Économie", tech: "Tech", ai: "IA", science: "Science", climate: "Climat", health: "Santé", culture: "Culture", sport: "Sport", other: "Autre" },
    trends: { new: "nouveau", rising: "en hausse", steady: "stable", fading: "en baisse" },
    rising: "EN HAUSSE", risingWord: "En hausse", firstSeen: "vu pour la première fois",
    outlets: (n) => `${n} médias`, outlet: (n) => `${n} ${n > 1 ? "médias" : "média"}`, countries: (n) => `${n} pays`,
    sources: (n) => `${n} sources`, events: (n) => `${n} événements`, today: (n) => `${n} aujourd'hui`,
    outlets24h: "médias sur les dernières 24 heures",
    unknown: "Inconnu",
    gone: "Cet événement n'est plus conservé : les événements plus anciens que la rétention sont effacés.",
    goneLine: "Ce fil n'est plus conservé.",
    score: "Score", articles: "Articles", outletsK: "Médias", perHour: "Par heure",
    about: "Lieux", languages: "Langues", seen: "Vu",
    credit: "Données : GDELT Project, flux RSS des médias cités, Hacker News, arXiv. Titres et liens seulement ; chaque article renvoie à sa source.",
    byCountry: "Comment chaque pays la raconte", keys: "j/k : parcourir · Entrée : ouvrir · Échap : retour",
    seenLine: (a, b) => `pour la première fois ${a}, en dernier ${b}`,
    ago: (d) => `il y a ${d}`, min: "min", h: "h", d: "j",
    live: "Direct", lookingLive: "recherche d'une chaîne…", noLive: "aucune chaîne en direct", na: "indisponible",
    tryYT: "Essayer sur YouTube", checked: "vérifié à l'instant", watch: "▶ Regarder en direct", onAir: "À l'antenne",
    also: "Aussi", international: "internationale", liveTitle: (n) => `${n} en direct`,
    noLines: "Aucun fil pour l'instant. Les sujets sont reliés d'un jour à l'autre au fil des événements : les premiers apparaissent après quelques heures de lecture.",
    day: (n) => `jour ${n}`, dayK: "Jour", eventsK: "Événements", last24: "Dernières 24 h",
    storyline: "Fil", perDayUTC: "médias par jour · UTC", todayAxis: "aujourd'hui",
    smaller: (n) => `+ ${n} plus petits`,
    updated: (t) => `mis à jour à ${t} UTC`, offline: "hors ligne, nouvelle tentative",
    langSwitch: "Langue",
    tabFeed: "Mon fil", myCountry: "Mon pays", withNeighbors: "et pays voisins", interests: "Mes intérêts",
    addInterest: "ajouter un intérêt…", removeInterest: (k) => `Retirer ${k}`, suggest: "Idées",
    suggestions: ["tech", "écologie", "mécanique", "maths", "Formula 1", "espace", "santé", "économie"],
    secWorld: "Le monde", secNeighbors: "Pays voisins",
    whyLocal: (n, c) => `${n} médias de ${c} en parlent`, whyNear: (n) => `${n} médias des pays voisins en parlent`, whyInterest: (i) => `pour : ${i}`, feedNone: "Rien pour l'instant dans cette rubrique.",
    feedSoon: "Mon fil n'est pas encore disponible sur ce serveur.", feedLoading: "chargement…",
    feedFail: "Mon fil n'a pas pu être chargé, nouvelle tentative à la prochaine mise à jour.",
    profile: "Profil", localProfile: "Réglages de ce navigateur", newProfile: "+ Nouveau profil",
    newProfileAsk: "Nom du nouveau profil :", deleteProfile: "Supprimer ce profil", deleteAsk: (n) => `Supprimer le profil « ${n} » ?`,
    saveFail: "Le profil n'a pas pu être enregistré.",
  },
  en: {
    title: "sismo · the world's seismograph",
    sub: "The world's seismograph",
    fEvents: "Stories · 24 h", fArticles: "Articles · 24 h", fRising: "Rising", fCountries: "Outlet countries",
    mapLabel: "World map of the stories", mapImg: "Stories by country",
    legendOne: "One story, on the country it is about", legendSize: "Size: coverage score", legendRising: "Rising",
    unplaced: (n) => `${n} stories without a place are listed only`,
    viewNav: "View", tabTop: "Top stories", tabLines: "Storylines", topicNav: "Topic",
    linesHead: "Stories followed over days · last 7 days · outlets per day over 14 days",
    back: "← Back", backStory: "← Story", backLine: "← Storyline", backTop: "← Top stories", backLines: "← Storylines",
    stripLabel: "Activity", stripSub: "articles published per 15 minutes · last 24 hours",
    stripNow: (p, l, m) => `last quarter hour ${p} · in progress ${l} · peak ${m} · UTC`,
    all: "All",
    topics: { geopolitics: "Geopolitics", politics: "Politics", economy: "Economy", tech: "Tech", ai: "AI", science: "Science", climate: "Climate", health: "Health", culture: "Culture", sport: "Sport", other: "Other" },
    trends: { new: "new", rising: "rising", steady: "steady", fading: "fading" },
    rising: "RISING", risingWord: "Rising", firstSeen: "first seen",
    outlets: (n) => `${n} outlets`, outlet: (n) => `${n} outlet${n > 1 ? "s" : ""}`, countries: (n) => `${n} countries`,
    sources: (n) => `${n} sources`, events: (n) => `${n} events`, today: (n) => `${n} today`,
    outlets24h: "outlets over the last 24 hours",
    unknown: "Unknown",
    gone: "This event is no longer kept: events older than the retention are dropped.",
    goneLine: "This storyline is no longer kept.",
    score: "Score", articles: "Articles", outletsK: "Outlets", perHour: "Per hour",
    about: "About", languages: "Languages", seen: "Seen",
    credit: "Data: GDELT Project, the RSS feeds of the outlets cited, Hacker News, arXiv. Headlines and links only; every article links to its source.",
    byCountry: "How each country tells it", keys: "j/k: move · Enter: open · Esc: back",
    seenLine: (a, b) => `first ${a}, last ${b}`,
    ago: (d) => `${d} ago`, min: "min", h: "h", d: "d",
    live: "Live", lookingLive: "looking for a channel…", noLive: "no channel live now", na: "not available",
    tryYT: "Try on YouTube", checked: "checked just now", watch: "▶ Watch live", onAir: "On air",
    also: "Also", international: "international", liveTitle: (n) => `${n} live`,
    noLines: "No storyline yet. Stories are linked across days as events come in: the first appear after a few hours of reading.",
    day: (n) => `day ${n}`, dayK: "Day", eventsK: "Events", last24: "Last 24 h",
    storyline: "Storyline", perDayUTC: "outlets per day · UTC", todayAxis: "today",
    smaller: (n) => `+ ${n} smaller`,
    updated: (t) => `updated ${t} UTC`, offline: "offline, retrying",
    langSwitch: "Language",
    tabFeed: "My feed", myCountry: "My country", withNeighbors: "and neighbours", interests: "My interests",
    addInterest: "add an interest…", removeInterest: (k) => `Remove ${k}`, suggest: "Ideas",
    suggestions: ["tech", "ecology", "engineering", "maths", "Formula 1", "space", "health", "economy"],
    secWorld: "The world", secNeighbors: "Neighbouring countries",
    whyLocal: (n, c) => `${n} outlets from ${c} cover it`, whyNear: (n) => `${n} outlets from neighbouring countries cover it`, whyInterest: (i) => `for: ${i}`, feedNone: "Nothing in this section yet.",
    feedSoon: "My feed is not available on this server yet.", feedLoading: "loading…",
    feedFail: "My feed could not be loaded, trying again at the next update.",
    profile: "Profile", localProfile: "This browser's settings", newProfile: "+ New profile",
    newProfileAsk: "Name of the new profile:", deleteProfile: "Delete this profile", deleteAsk: (n) => `Delete the profile "${n}"?`,
    saveFail: "The profile could not be saved.",
  },
};
const LOCALE = { fr: "fr-FR", en: "en-GB" };

function savedLang() {
  try { const l = localStorage.getItem("sismo.lang"); if (l in TEXT) return l; } catch (_) { /* storage off */ }
  const nav = (navigator.languages && navigator.languages[0]) || navigator.language || "";
  return nav.toLowerCase().startsWith("fr") ? "fr" : "en";
}
let lang = savedLang();
let fmt = new Intl.NumberFormat(LOCALE[lang]);

// t is the UI string key in the current language; a function is called with args.
function t(key, ...args) {
  const v = TEXT[lang][key] ?? TEXT.en[key] ?? key;
  return typeof v === "function" ? v(...args) : v;
}
const topicName = (k) => TEXT[lang].topics[k] || k;
const trendName = (k) => TEXT[lang].trends[k] || k;
const num = (n) => fmt.format(n);
const dec = (n) => new Intl.NumberFormat(LOCALE[lang], { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(n);
const date = (d, o) => d.toLocaleDateString(LOCALE[lang], { timeZone: "UTC", ...o });
const hhmm = (d) => d.toLocaleTimeString(LOCALE[lang], { hour: "2-digit", minute: "2-digit", timeZone: "UTC" });

/* ---------- safe DOM ---------- */

// safeURL is u when it is an absolute http(s) URL, null otherwise
// (javascript:, data: and the like never reach an href or a src).
function safeURL(u) {
  if (typeof u !== "string" || !u) return null;
  try {
    const p = new URL(u);
    return p.protocol === "https:" || p.protocol === "http:" ? p.href : null;
  } catch (_) { return null; }
}

// YouTube embeds are the only frames the page opens (the CSP says the same).
function safeEmbed(u) {
  const s = safeURL(u);
  if (!s) return null;
  const h = new URL(s);
  return h.protocol === "https:" && (h.host === "www.youtube.com" || h.host === "www.youtube-nocookie.com") && h.pathname.startsWith("/embed/") ? s : null;
}

// el builds an element: attributes are set as values (href and src through
// safeURL, style through the CSSOM), children are nodes or text, never HTML.
function el(tag, attrs, ...kids) {
  const svg = ["svg", "g", "path", "circle", "line", "text", "rect"].includes(tag);
  const n = svg ? document.createElementNS(NS, tag) : document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "on") for (const [e, f] of Object.entries(v)) n.addEventListener(e, f);
    else if (k === "style") n.style.cssText = v;
    else if (k === "href" || k === "src") { const u = safeURL(v); if (u) n.setAttribute(k, u); }
    else if (/^on/i.test(k)) continue;
    else n.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k !== null && k !== undefined) n.append(typeof k === "object" ? k : String(k));
  return n;
}

// name is a country's name in the current language (the browser's own
// names), world.json's English name when the browser has none.
let regions = null;
function name(c) {
  if (!c) return t("unknown");
  try {
    regions ??= new Intl.DisplayNames([LOCALE[lang]], { type: "region", fallback: "none" });
    const n = regions.of(c);
    if (n) return n;
  } catch (_) { /* no DisplayNames, or not a region code */ }
  return (state.world && state.world.names[c]) || c;
}

// age is how long ago t was, short: "12 min", "1 h 31", "3 j".
function age(t0, now = state.now) {
  const m = Math.max(0, Math.round((now - new Date(t0)) / 60000));
  if (m < 60) return `${m} ${t("min")}`;
  const h = Math.floor(m / 60);
  if (h >= 24) return `${Math.floor(h / 24)} ${t("d")}`;
  return h < 6 && m % 60 ? `${h} ${t("h")} ${String(m % 60).padStart(2, "0")}` : `${h} ${t("h")}`;
}
const ago = (t0) => t("ago", age(t0));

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

// shown is the events the map draws: the feed's when "My feed" is open,
// the top stories otherwise.
function shown() {
  if (state.view !== "feed" || !state.feed) return state.events;
  const seen = new Map();
  for (const sec of state.feed.sections || []) for (const e of sec.events || []) if (!seen.has(e.id)) seen.set(e.id, e);
  return [...seen.values()];
}

function drawMarks() {
  const w = state.world;
  const events = shown();
  // the same stories with the same scores in the same language: keep the drawn map
  const key = state.lang + "|" + events.map((e) => `${e.id}:${e.score}:${e.rising ? 1 : 0}:${e.places[0] || ""}`).join(",");
  if (key === state.marksKey && state.rising !== undefined) { focus(); return; }
  state.marksKey = key;
  const marks = $("marks");
  const lands = document.querySelectorAll(".land");
  const placed = events.filter((e) => e.places.length && w.centres[e.places[0]]);
  const max = Math.max(1, ...placed.map((e) => e.score));
  const covered = new Set(placed.map((e) => e.places[0]));
  lands.forEach((l) => l.classList.toggle("on", covered.has(l.dataset.iso)));

  const rising = new Set(events.filter((e) => e.rising).map((e) => e.id));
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

  const unplaced = events.length - placed.length;
  $("unplaced").textContent = unplaced ? t("unplaced", num(unplaced)) : "";
  focus();
}

function focus() {
  const id = state.hot || state.selected;
  const e = shown().find((x) => x.id === id);
  $("map").classList.toggle("dim", !!e);
  document.querySelectorAll(".mark").forEach((m) => m.classList.toggle("hot", +m.dataset.id === id));
  const places = new Set(e ? e.places : []);
  document.querySelectorAll(".land").forEach((l) => l.classList.toggle("focus", places.has(l.dataset.iso)));
  document.querySelectorAll("#list li, #feed li, #lines li").forEach((li) => {
    li.classList.toggle("hot", +li.dataset.id === state.hot);
    li.classList.toggle("cursor", li.dataset.id === String(state.cursor));
  });
}

function hover(id, ev) {
  state.hot = id;
  focus();
  const tip = $("tip");
  const e = shown().find((x) => x.id === id);
  if (!e) { tip.hidden = true; return; }
  tip.replaceChildren(
    el("b", null, e.title),
    el("span", null, `${topicName(e.topic)} · ${t("sources", num(e.sources))} · ${t("countries", num(e.countries.length))} · ${name(e.places[0])}`),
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
  state.topics = topics;
  const all = [["", t("all")], ...topics.map((k) => [k, topicName(k)])];
  nav.replaceChildren(...all.map(([k, label]) => el("button", {
    type: "button", "aria-pressed": String(k === state.topic),
    on: { click: (ev) => {
      state.topic = k;
      state.rising = undefined; // a new selection, not new rising stories: no pulse
      nav.querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", String(b === ev.currentTarget)));
      refresh();
    } },
  }, label)));
}

function drawList() {
  $("list").replaceChildren(...state.events.slice(0, 60).map((e, i) => row(e, i)));
}

// row is one event of a list: rank, title, score, and a line of figures
// (the feed adds why it was picked).
function row(e, i, why) {
  return el("li", {
    "data-id": e.id,
    on: { click: () => open(e.id), mouseenter: () => { state.hot = e.id; focus(); }, mouseleave: () => { state.hot = 0; focus(); } },
  },
  el("span", { class: "rank" }, String(i + 1).padStart(2, "0")),
  el("div", { class: "title", title: e.title }, e.title),
  el("div", { class: "score" }, dec(e.score), e.rising ? el("small", null, t("rising")) : null,
    el("small", { class: "age", title: t("firstSeen") }, age(e.first_seen))),
  el("div", { class: "meta" },
    el("span", { class: "topic" }, topicName(e.topic)),
    el("span", null, t("outlets", num(e.sources))),
    el("span", { title: e.countries.map(name).join(", ") }, t("countries", num(e.countries.length))),
    e.places.length ? el("span", { title: e.places.map(name).join(", ") }, "→ " + e.places[0]) : null),
  why ? el("div", { class: "why" }, why) : null,
  );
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
  $("back").textContent = prev ? (prev[0] === "story" ? t("backLine") : t("backStory"))
    : state.view === "lines" ? t("backLines") : state.view === "feed" ? "← " + t("tabFeed") : t("backTop");
  $("list-view").hidden = true;
  $("detail-view").hidden = false;
  $("detail-view").scrollTop = 0;
  // on a narrow screen the page itself scrolls: bring the detail to the top
  if (matchMedia("(max-width: 800px)").matches) $("detail-view").scrollIntoView({ block: "start" });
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
    if (current("event", id)) mount(el("p", { class: "empty" }, t("gone")));
    return;
  }
  if (!current("event", id)) return;
  const e = d.event;
  const stat = (k, v) => el("div", null, el("dt", null, k), el("dd", null, v));
  const liveBox = el("section", { class: "live", "aria-label": t("live") },
    el("div", { class: "live-head" }, el("b", null, t("live")), el("span", { class: "muted" }, t("lookingLive"))));
  mount(
    el("div", { class: "d-kicker" }, topicName(e.topic), e.rising ? el("span", { class: "warm" }, t("risingWord")) : null),
    el("h1", { class: "d-title" }, e.title),
    el("dl", { class: "d-stats" },
      stat(t("score"), dec(e.score)), stat(t("articles"), num(e.articles)),
      stat(t("outletsK"), num(e.sources)), stat(t("perHour"), dec(e.velocity))),
    el("p", { class: "d-line" }, el("b", null, t("about")), e.places.length ? e.places.slice(0, 6).map(name).join(", ") : "—"),
    el("p", { class: "d-line" }, el("b", null, t("languages")), e.langs.join(" ") || "—"),
    el("p", { class: "d-line" }, el("b", null, t("seen")), t("seenLine", ago(e.first_seen), ago(e.last_seen))),
    liveBox,
    d.groups.length ? el("h2", { class: "d-sub" }, t("byCountry")) : null,
    el("div", null, d.groups.map((g) => el("section", { class: "group" },
      el("h3", null,
        el("span", { class: "cc" }, g.country || "··"),
        el("span", { class: "cn" }, name(g.country)),
        el("span", { class: "gl" }, [langsOf(g.headlines), t("outlet", g.outlets)].filter(Boolean).join(" · "))),
      g.headlines.map((h) => headline(h))))),
  );
  drawLive(id, liveBox);
}

// langsOf is the distinct languages of a country's headlines, most used first.
function langsOf(hs) {
  const n = new Map();
  for (const h of hs) if (h.lang) n.set(h.lang, (n.get(h.lang) || 0) + 1);
  return [...n].sort((a, b) => b[1] - a[1]).map(([l]) => l.toUpperCase()).join(" ");
}

// headline is one article: a link when its URL is http(s), plain text otherwise.
function headline(h) {
  const kids = [
    el("div", { class: "h", lang: /^[a-z]{2,3}(-[A-Za-z0-9]+)*$/.test(h.lang || "") ? h.lang : null }, h.title),
    el("div", { class: "o" }, `${h.outlet} · ${h.lang || "?"} · ${ago(h.published)}`),
  ];
  const href = safeURL(h.url);
  return href ? el("a", { href, target: "_blank", rel: "noopener noreferrer" }, kids) : el("div", { class: "nolink" }, kids);
}

/* ---------- live ---------- */

// drawLive asks which channel to watch the event on. Nothing plays until the
// user clicks "Watch live".
async function drawLive(id, box) {
  let d;
  try { d = await get("api/live/" + id); } catch (err) { d = { channels: [] }; }
  if (!current("event", id) || !box.isConnected) return;
  const head = el("div", { class: "live-head" }, el("b", null, t("live")));
  const chs = d.channels || [];
  const best = chs.find((c) => c.state === "live" && safeEmbed(c.embed));
  if (!best) {
    const off = chs.length && chs.every((c) => c.state === "off");
    head.append(el("span", { class: "muted" }, off ? t("noLive") : t("na")));
    box.replaceChildren(head, chs.length ? alternates(chs, t("tryYT")) : "");
    return;
  }
  head.append(el("span", { class: "muted" }, t("checked")));
  const frame = el("div", { class: "live-frame", hidden: "" });
  const watch = el("button", { type: "button", class: "watch", on: { click: () => {
    const src = new URL(safeEmbed(best.embed));
    src.searchParams.set("autoplay", "1");
    src.searchParams.set("rel", "0");
    frame.replaceChildren(el("iframe", {
      src: src.href, title: t("liveTitle", best.name),
      allow: "autoplay; encrypted-media; picture-in-picture; fullscreen", allowfullscreen: "",
      referrerpolicy: "strict-origin-when-cross-origin",
    }));
    frame.hidden = false;
    watch.remove();
  } } }, t("watch"));
  box.replaceChildren(head,
    el("div", { class: "live-ch" }, el("span", { class: "on" }, t("onAir")), best.name,
      el("small", null, [best.why || t("international"), best.lang, best.now_showing].filter(Boolean).join(" · "))),
    watch, frame,
    alternates(chs.filter((c) => c !== best), t("also")));
}

function alternates(chs, label) {
  if (!chs.length) return "";
  return el("div", { class: "live-alt" }, el("span", null, label),
    chs.filter((c) => safeURL(c.watch_url)).map((c) => el("a", { href: c.watch_url, target: "_blank", rel: "noopener noreferrer", title: c.why || "" },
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
    list.replaceChildren(el("li", { class: "empty" }, t("noLines")));
    return;
  }
  list.replaceChildren(...state.stories.map((s) => el("li", { "data-id": s.id, on: { click: () => openStory(s.id) } },
    el("div", { class: "title", title: s.title }, s.title),
    spark(s.daily, "spark"),
    el("div", { class: "meta" },
      el("span", { class: "topic" }, topicName(s.topic)),
      el("span", null, t("day", num(s.day))),
      el("span", { class: "trend " + s.trend }, trendName(s.trend)),
      el("span", null, t("events", num(s.events))),
      el("span", { title: t("outlets24h") }, t("today", num(s.sources_24h)))),
  )));
}

async function showStory(id) {
  let d;
  try { d = await get("api/story/" + id); } catch (err) {
    console.error(err);
    if (current("story", id)) mount(el("p", { class: "empty" }, t("goneLine")));
    return;
  }
  if (!current("story", id)) return;
  const s = d.story;
  const stat = (k, v) => el("div", null, el("dt", null, k), el("dd", null, v));
  const first = new Date(state.now.getTime() - (s.daily.length - 1) * 86400000);
  mount(
    el("div", { class: "d-kicker" }, t("storyline") + " · " + topicName(s.topic), el("span", { class: "trend " + s.trend }, trendName(s.trend))),
    el("h1", { class: "d-title" }, s.title),
    el("dl", { class: "d-stats" },
      stat(t("dayK"), num(s.day)), stat(t("eventsK"), num(s.events)),
      stat(t("outletsK"), num(s.sources)), stat(t("last24"), num(s.sources_24h))),
    spark(s.daily, "d-spark"),
    el("div", { class: "d-spark-axis" }, el("span", null, date(first, { day: "numeric", month: "short" })), el("span", null, t("perDayUTC")), el("span", null, t("todayAxis"))),
    d.timeline.map((day) => el("section", { class: "day" },
      el("h3", null, date(new Date(day.day + "T00:00:00Z"), { weekday: "short", day: "numeric", month: "short" }),
        el("span", null, t("outlets", num(day.sources)))),
      day.events.map((e) => el("button", { type: "button", on: { click: () => open(e.id) } },
        el("div", { class: "h" }, e.title),
        el("div", { class: "o" }, [t("outlets", num(e.sources)), t("countries", num(e.countries)), e.places.length ? "→ " + e.places.map(name).join(", ") : ""].filter(Boolean).join(" · ")))),
      day.more ? el("div", { class: "more" }, t("smaller", num(day.more))) : null)),
  );
}

function setView(v) {
  state.view = v;
  $("tab-top").setAttribute("aria-selected", String(v === "top"));
  $("tab-lines").setAttribute("aria-selected", String(v === "lines"));
  $("tab-feed").setAttribute("aria-selected", String(v === "feed"));
  $("topics").hidden = $("list").hidden = v !== "top";
  $("lines").hidden = $("lines-head").hidden = v !== "lines";
  $("prefs").hidden = $("feed").hidden = v !== "feed";
  if (!$("detail-view").hidden) { state.trail = []; close(); }
  if (state.world) { state.rising = undefined; drawMarks(); }
  if (v === "feed") {
    drawPrefs(); drawFeed();
    if (profiles.list === null && !profiles.asked) {
      profiles.asked = true;
      loadProfiles().then(() => { drawPrefs(); loadFeed(); });
    } else if (!state.feed) loadFeed();
  }
}

/* ---------- my feed ---------- */

// prefs are the reader's country, neighbours and interests, kept in
// localStorage; the country defaults to the browser language's region.
function browserCountry() {
  for (const l of navigator.languages || [navigator.language]) {
    try { const r = new Intl.Locale(l).maximize().region; if (r && /^[A-Z]{2}$/.test(r)) return r; } catch (_) { /* bad tag */ }
  }
  return "FR";
}

function loadPrefs() {
  const p = { country: browserCountry(), neighbors: true, interests: ["tech"] };
  try {
    const s = JSON.parse(localStorage.getItem("sismo.feed") || "null");
    if (s && typeof s === "object") {
      if (typeof s.country === "string" && /^[A-Z]{2}$/.test(s.country)) p.country = s.country;
      if (typeof s.neighbors === "boolean") p.neighbors = s.neighbors;
      if (Array.isArray(s.interests)) p.interests = s.interests.filter((k) => typeof k === "string" && k.trim()).slice(0, 12);
    }
  } catch (_) { /* storage off or bad JSON */ }
  return p;
}
const prefs = loadPrefs();
const local = { ...prefs, interests: [...prefs.interests] }; // the browser's own settings, kept while a profile is shown

// Profiles live on the server (one instance, several readers): when one is
// chosen, the settings are its own and edits are saved to it; localStorage
// keeps only its name. Without /api/profiles (404) or in read-only mode
// (403), the settings stay in this browser.
const profiles = { list: null, writable: false, name: "", saving: 0, err: "" };
try { profiles.name = localStorage.getItem("sismo.profile") || ""; } catch (_) { /* storage off */ }

async function loadProfiles() {
  try {
    const r = await fetch("api/profiles", { credentials: "same-origin", cache: "no-store" });
    if (!r.ok) throw new Error("api/profiles: " + r.status);
    const d = await r.json();
    profiles.list = (Array.isArray(d) ? d : d.profiles || []).filter((p) => p && typeof p.name === "string" && p.name);
    profiles.writable = true;
  } catch (_) {
    profiles.list = null;
    profiles.writable = false;
  }
  // a profile gone or out of reach: this browser's settings, the stored name kept for next time
  if (!pickProfile(profiles.name, false)) { const n = profiles.name; pickProfile("", false); if (!profiles.list) remember(n); }
}

// pickProfile shows a profile's settings ("" for this browser's); false when it does not exist.
function pickProfile(n, reload = true) {
  const p = n && profiles.list ? profiles.list.find((x) => x.name === n) : null;
  if (n && !p) return false;
  profiles.name = n;
  remember(n);
  const src = p || local;
  prefs.country = typeof src.country === "string" && /^[A-Z]{2}$/.test(src.country) ? src.country : local.country;
  prefs.neighbors = src.neighbors === undefined ? true : !!(Array.isArray(src.neighbors) ? src.neighbors.length : src.neighbors);
  prefs.interests = Array.isArray(src.interests) ? src.interests.filter((k) => typeof k === "string").slice(0, 12) : [];
  profiles.err = "";
  if (state.view === "feed") drawPrefs();
  if (reload) { state.rising = undefined; loadFeed(); }
  return true;
}

function remember(n) {
  try { if (n) localStorage.setItem("sismo.profile", n); else localStorage.removeItem("sismo.profile"); } catch (_) { /* storage off */ }
}

function profileBody() {
  return { name: profiles.name, country: prefs.country, neighbors: prefs.neighbors, interests: prefs.interests };
}

async function putProfile(body) {
  const r = await fetch("api/profiles/" + encodeURIComponent(body.name), {
    method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  if (r.status === 403) profiles.writable = false;
  if (!r.ok) throw new Error("api/profiles: " + r.status);
  const i = profiles.list.findIndex((x) => x.name === body.name);
  if (i >= 0) profiles.list[i] = body; else profiles.list.push(body);
}

async function newProfile() {
  const n = (window.prompt(t("newProfileAsk")) || "").trim().slice(0, 40);
  if (!n) { drawPrefs(); return; }
  if (profiles.list.some((x) => x.name === n)) { pickProfile(n); return; }
  try { await putProfile({ name: n, country: prefs.country, neighbors: prefs.neighbors, interests: [...prefs.interests] }); }
  catch (err) { console.error(err); profiles.err = t("saveFail"); drawPrefs(); return; }
  pickProfile(n);
}

async function deleteProfile() {
  const n = profiles.name;
  if (!n || !window.confirm(t("deleteAsk", n))) return;
  try {
    const r = await fetch("api/profiles/" + encodeURIComponent(n), { method: "DELETE", credentials: "same-origin" });
    if (!r.ok) throw new Error("api/profiles: " + r.status);
    profiles.list = profiles.list.filter((x) => x.name !== n);
    pickProfile("");
  } catch (err) { console.error(err); profiles.err = t("saveFail"); drawPrefs(); }
}

let saveTimer = 0;
function savePrefs() {
  state.rising = undefined;
  if (!profiles.name) {
    Object.assign(local, { country: prefs.country, neighbors: prefs.neighbors, interests: [...prefs.interests] });
    try { localStorage.setItem("sismo.feed", JSON.stringify(local)); } catch (_) { /* storage off */ }
    loadFeed();
    return;
  }
  // a profile: save it once the edits pause, then ask its feed again
  clearTimeout(saveTimer);
  saveTimer = setTimeout(async () => {
    const before = profiles.err + profiles.writable;
    try { await putProfile(profileBody()); profiles.err = ""; } catch (err) { console.error(err); profiles.err = t("saveFail"); }
    // redraw only when the outcome changed: a redraw would drop what is being typed
    if (state.view === "feed" && profiles.err + profiles.writable !== before) drawPrefs();
    loadFeed();
  }, 600);
}

function addInterest(k) {
  k = k.replace(/,/g, " ").trim().replace(/\s+/g, " ").slice(0, 40); // a comma would split it in the query
  if (!k || prefs.interests.some((x) => x.toLowerCase() === k.toLowerCase()) || prefs.interests.length >= 12) return;
  prefs.interests.push(k);
  drawPrefs();
  savePrefs();
}

function drawPrefs() {
  const codes = Object.keys((state.world && state.world.names) || {});
  if (!codes.includes(prefs.country)) codes.push(prefs.country);
  const country = el("select", { "aria-label": t("myCountry"), on: { change: (ev) => { prefs.country = ev.target.value; savePrefs(); } } },
    codes.map((c) => [c, name(c)]).sort((a, b) => a[1].localeCompare(b[1], LOCALE[lang]))
      .map(([c, n]) => el("option", { value: c, selected: c === prefs.country ? "" : null }, n)));
  const near = el("label", { class: "toggle" },
    el("input", { type: "checkbox", checked: prefs.neighbors ? "" : null,
      on: { change: (ev) => { prefs.neighbors = ev.target.checked; savePrefs(); } } }), t("withNeighbors"));
  const input = el("input", { type: "text", class: "add", placeholder: t("addInterest"), "aria-label": t("addInterest"), maxlength: "40",
    on: { keydown: (ev) => { if (ev.key === "Enter") { ev.preventDefault(); const v = ev.target.value; ev.target.value = ""; addInterest(v); $("prefs").querySelector(".add").focus(); } } } });
  const chips = prefs.interests.map((k, i) => el("span", { class: "chip" }, k,
    el("button", { type: "button", "aria-label": t("removeInterest", k), title: t("removeInterest", k),
      on: { click: () => { prefs.interests.splice(i, 1); drawPrefs(); savePrefs(); } } }, "×")));
  const have = new Set(prefs.interests.map((x) => x.toLowerCase()));
  const ideas = t("suggestions").filter((k) => !have.has(k.toLowerCase())).slice(0, 5)
    .map((k) => el("button", { type: "button", class: "idea", on: { click: () => addInterest(k) } }, "+ " + k));
  const ro = !!profiles.name && !profiles.writable; // a profile this page may not change
  if (ro) { country.disabled = true; near.querySelector("input").disabled = true; input.disabled = true; chips.forEach((c) => c.querySelector("button").remove()); }
  let who = null;
  if (profiles.list) {
    const pick = el("select", { "aria-label": t("profile"), on: { change: (ev) => {
      if (ev.target.value === "\u0000new") newProfile(); else pickProfile(ev.target.value);
    } } },
    el("option", { value: "", selected: profiles.name ? null : "" }, t("localProfile")),
    profiles.list.map((p) => el("option", { value: p.name, selected: p.name === profiles.name ? "" : null }, p.name)),
    profiles.writable ? el("option", { value: "\u0000new" }, t("newProfile")) : null);
    who = el("div", { class: "prefs-row" }, el("span", { class: "k" }, t("profile")), pick,
      profiles.name && profiles.writable ? el("button", { type: "button", class: "idea", title: t("deleteProfile"), "aria-label": t("deleteProfile"), on: { click: deleteProfile } }, "×") : null,
      profiles.err ? el("span", { class: "warm" }, profiles.err) : null);
  }
  $("prefs").replaceChildren(...[
    who,
    el("div", { class: "prefs-row" }, el("span", { class: "k" }, t("myCountry")), country, near),
    el("div", { class: "prefs-row" }, el("span", { class: "k" }, t("interests")), chips, input),
    ideas.length && !ro ? el("div", { class: "prefs-row ideas" }, el("span", { class: "k" }, t("suggest")), ideas) : null,
  ].filter(Boolean));
}

function briefURL() {
  if (profiles.name) return "api/brief?profile=" + encodeURIComponent(profiles.name) + "&since=24h&per=5";
  const q = [`country=${encodeURIComponent(prefs.country)}`, `neighbors=${prefs.neighbors ? 1 : 0}`,
    `interests=${prefs.interests.map(encodeURIComponent).join(",")}`, "since=24h", "per=5"];
  return "api/brief?" + q.join("&");
}

let feedAsk = 0;
async function loadFeed() {
  const ask = ++feedAsk;
  if (!state.feed) { state.feedState = "loading"; drawFeed(); }
  let d;
  try {
    const r = await fetch(briefURL(), { credentials: "same-origin", cache: "no-store" });
    if (ask !== feedAsk) return;
    if (r.status === 404 || r.status === 405) { state.feed = null; state.feedState = "soon"; }
    else if (!r.ok) throw new Error("api/brief: " + r.status);
    else {
      d = await r.json();
      if (ask !== feedAsk) return;
      for (const sec of d.sections || []) for (const e of sec.events || []) { e.places ||= []; e.countries ||= []; e.langs ||= []; }
      state.feed = d; state.feedState = "";
    }
  } catch (err) {
    console.error(err);
    if (ask !== feedAsk) return;
    state.feedState = "fail";
  }
  drawFeed();
  if (state.view === "feed" && state.world) drawMarks();
}

function sectionTitle(sec) {
  switch (sec.kind) {
    case "world": return [t("secWorld"), ""];
    case "country": return [name(sec.code || (state.feed && state.feed.country)), ""];
    case "neighbors": return [t("secNeighbors"), ((state.feed && state.feed.neighbors) || []).map(name).join(", ")];
    default: {
      const k = String(sec.interest || sec.key || "");
      return [k.charAt(0).toLocaleUpperCase(LOCALE[lang]) + k.slice(1), ""];
    }
  }
}

// feedWhy says in the page's language why an event is in a section; the
// world section needs none (its rows already show outlets and countries).
function feedWhy(sec, e) {
  const n = Number(e.local_sources) || 0;
  if (sec.kind === "country" && n) return t("whyLocal", n, name(sec.code || ""));
  if (sec.kind === "neighbors" && n) return t("whyNear", n);
  if (sec.kind === "interest" && sec.interest) return t("whyInterest", sec.interest);
  return "";
}

function drawFeed() {
  const box = $("feed");
  const msg = (k) => box.replaceChildren(el("p", { class: "empty" }, t(k)));
  if (!state.feed) {
    if (state.feedState === "soon") return msg("feedSoon");
    if (state.feedState === "fail") return msg("feedFail");
    return msg("feedLoading");
  }
  box.replaceChildren(...(state.feed.sections || []).map((sec) => {
    const [title, sub] = sectionTitle(sec);
    const evs = Array.isArray(sec.events) ? sec.events : [];
    return el("section", { class: "fsec" },
      el("h3", null, title, sub ? el("span", { title: sub }, sub) : null),
      evs.length ? el("ol", { class: "list" }, evs.map((e, i) => row(e, i, feedWhy(sec, e))))
        : el("p", { class: "none" }, t("feedNone")));
  }));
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
    const tm = new Date(since + i * a.step_minutes * 60000);
    if (tm.getUTCMinutes() !== 0) continue;
    const x = i * step;
    if (tm.getUTCHours() % 3 === 0) {
      lines.push(el("line", { class: "hour", x1: x, x2: x, y1: 0, y2: H }));
      ticks.push(el("span", { style: `left:${(x / W) * 100}%` }, String(tm.getUTCHours()).padStart(2, "0") + ":00"));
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
  $("strip-now").textContent = t("stripNow", num(prev), num(last), num(max));
  $("f-articles").textContent = num(a.counts.reduce((s, c) => s + c, 0));
}

/* ---------- refresh ---------- */

function clock() {
  const d = new Date();
  $("f-date").textContent = date(d, { weekday: "short", day: "numeric", month: "short" }) + " · UTC";
  $("f-time").textContent = hhmm(d);
}

/* ---------- language switch ---------- */

// texts puts the page's fixed strings in the current language: an element
// with data-t gets the text, data-t-label its aria-label.
function texts() {
  document.documentElement.lang = lang;
  document.title = t("title");
  document.querySelectorAll("[data-t]").forEach((n) => { n.textContent = t(n.dataset.t); });
  document.querySelectorAll("[data-t-label]").forEach((n) => n.setAttribute("aria-label", t(n.dataset.tLabel)));
  document.querySelectorAll("#lang button").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.lang === lang)));
}

function setLang(l) {
  if (!(l in TEXT) || l === lang) return;
  lang = l;
  fmt = new Intl.NumberFormat(LOCALE[lang]);
  regions = null;
  try { localStorage.setItem("sismo.lang", l); } catch (_) { /* storage off */ }
  texts();
  clock();
  redraw();
  if (!$("detail-view").hidden && state.trail.length) show();
}

// redraw draws the last data again, in the current language.
function redraw() {
  if (state.topics) { $("topics").replaceChildren(); drawTopics(state.topics); }
  if (state.world) { state.rising = undefined; drawMarks(); }
  drawList();
  drawLines();
  if (state.view === "feed") { drawPrefs(); drawFeed(); }
  if (state.act) {
    drawStrip(state.act);
    $("f-events").textContent = num(state.act.events);
    $("f-rising").textContent = num(state.act.rising);
    $("f-countries").textContent = num(state.act.countries);
  }
  if (state.loaded) $("updated").textContent = t("updated", hhmm(state.now));
}

async function refresh() {
  try {
    const q = state.topic ? "&topic=" + encodeURIComponent(state.topic) : "";
    const [ev, act, st] = await Promise.all([get("api/events?limit=300" + q), get("api/activity"),
      get("api/stories").catch(() => ({ stories: [] }))]);
    state.now = new Date(ev.now);
    state.events = ev.events;
    drawTopics(ev.topics);
    drawMarks();
    drawList();
    state.stories = st.stories;
    drawLines();
    state.act = act;
    drawStrip(act);
    $("f-events").textContent = num(act.events);
    $("f-rising").textContent = num(act.rising);
    $("f-countries").textContent = num(act.countries);
    state.loaded = true;
    if (state.view === "feed") loadFeed();
    $("updated").textContent = t("updated", hhmm(state.now));
  } catch (err) {
    console.error(err);
    $("updated").textContent = t("offline");
  }
}

/* ---------- keyboard ---------- */

// rows is the list items the keyboard moves through in the visible view.
function rows() {
  if (!$("detail-view").hidden) return [];
  const box = state.view === "lines" ? $("lines") : state.view === "feed" ? $("feed") : $("list");
  return [...box.querySelectorAll("li[data-id]")];
}

// onKey: j/k move through the list, Enter opens, Esc goes back,
// / focuses the first field of the view. Typing in a field is left alone.
function onKey(e) {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  const tag = (e.target.tagName || "").toLowerCase();
  if (tag === "input" || tag === "select" || tag === "textarea") {
    if (e.key === "Escape") e.target.blur();
    return;
  }
  if (e.key === "Escape") { if (state.trail.length) close(); return; }
  const rs = rows();
  if (e.key === "/") {
    const f = document.querySelector("#list-view input:not([hidden]), #list-view select");
    if (f && f.offsetParent) { e.preventDefault(); f.focus(); }
    return;
  }
  if (!rs.length) return;
  let i = rs.findIndex((li) => li.dataset.id === String(state.cursor));
  if (e.key === "j" || e.key === "ArrowDown" && i >= 0) i = Math.min(rs.length - 1, i + 1);
  else if (e.key === "k" || e.key === "ArrowUp" && i >= 0) i = Math.max(0, i - 1);
  else if (e.key === "Enter" && i >= 0 && !(e.target.closest && e.target.closest("button, a"))) { e.preventDefault(); rs[i].click(); return; }
  else return;
  e.preventDefault();
  const li = rs[Math.max(i, 0)];
  state.cursor = li.dataset.id;
  state.hot = +li.dataset.id;
  focus();
  li.scrollIntoView({ block: "nearest" });
}

async function start() {
  texts();
  document.querySelectorAll("#lang button").forEach((b) => b.addEventListener("click", () => setLang(b.dataset.lang)));
  clock();
  setInterval(clock, 15000);
  $("back").addEventListener("click", close);
  $("tab-top").addEventListener("click", () => setView("top"));
  $("tab-lines").addEventListener("click", () => setView("lines"));
  $("tab-feed").addEventListener("click", () => setView("feed"));
  document.addEventListener("keydown", onKey);
  state.world = await get("world.json");
  drawWorld();
  await refresh();
  setInterval(refresh, REFRESH);
}

start();
