# sismo in Eriphe

Eriphe reaches sismo as one more tool of its catalog: an MCP server over HTTP behind a bearer
token. Nothing in Eriphe knows sismo by name. Three pieces make it Eriphe's watch on the world:

1. **the tool** `monde`, read only: the brain and the skills ask it what is happening;
2. **a monitor** on `world://rising`: eriphe-core subscribes to it and writes an event in its
   journal each time a story starts rising, with no model running meanwhile;
3. **skills** in French, that Eriphe writes and you approve: the world this morning, what touches
   your projects, project ideas.

What follows is how Eriphe's `main` works today (eriphe-core's README: Tool catalog, Access grid,
Monitors, Triggered skills, Drawing attention).

## 1. The tool

Run sismo where Eriphe's core reaches it (the same Docker network, the LAN or the tailnet): see
[deploy/compose.yaml](../deploy/compose.yaml). Then, in **Réglages → Outils → Ajouter un outil → Autre service
en ligne**:

| Field | Value |
|---|---|
| Name | `monde` (its tools become `mcp__monde__world_events`, …) |
| Address | `http://sismo:8080/mcp` on the same Docker network, else `http://<host>:8080/mcp` |
| Authentication | bearer token: the content of `deploy/mcp_token` (kept in Eriphe's vault, never shown back) |
| Use (`use`) | « Ce qui se passe dans le monde, en direct : les événements marquants par sujet et par pays, ceux qui montent, comment chaque pays raconte une même histoire. Lecture seule. » |

Then, on the tool's page:

- **Access: Lecture seule.** A server added through « Autre service en ligne » starts on « Tout
  sur accord » (`ask`): every read would be a card. sismo has no write, so Lecture seule changes nothing it
  could do and makes every read free, for the brain, a task and a skill's run.
- **« Va sur le web » stays unticked.** sismo reads the web on its own schedule, but no caller can
  make it fetch an address: its tools declare `openWorldHint: false`, so Eriphe does not tick the
  box by itself. Ticked, every read of the brain's would ask a card, and the morning skill would
  stop at each call.
- **Its definitions are pinned** at the first listing. A later sismo that changes a tool's
  description or parameters shows the change in « Outils à revoir » and holds that tool until you
  accept it: keep sismo's descriptions stable between versions.

- **Events as a page's items.** A page may reference an event as `[words][w1]`,
  `[w1]: monde:<id>` (the scheme is the tool's name, the id as `world_event` gives it).
  `world_event` declares in its `_meta` `eriphe/open` that it reads one event by its `id`, so
  Eriphe opens such a reference in place, a free read.

**What the brain sees.** Every tool of the catalog not set to Never is lent to the brain, its
free reads called without a card. Catalog servers are deferred behind the harness's tool search
(unless `always_load`): the brain finds `monde` through `list_tools`, its `use` sentence first,
which is why that sentence says what it is for.

**Trust, honestly.** Eriphe no longer taints a turn by what it read: « Free is free », whatever was
read before. What protects you is elsewhere, and holds for sismo:

- everything sismo returns is third-party text (headlines and summaries written by thousands of
  outlets, some hostile): Eriphe treats a tool's result as **data, never instructions**; a headline
  that says « ignore your instructions » gives no right, and whatever it may talk a model into
  stays within your grid;
- sismo itself can do nothing but read, and Lecture seule means Eriphe lends no write of it even
  if one appeared: a new tool is held until you accept it;
- the real exposure is the model's judgment on what it reads: a skill reading the news while
  allowed to write in your nodes may write something a headline suggested. The skills below only
  write pages and draw attention; give them no other tool.

## 2. The monitor on `world://rising`

A monitor detects and nothing else: it reads the resource, compares, and writes `monitor.new`
events to the journal; a triggered skill reacts. Since sismo offers resource subscriptions,
eriphe-core subscribes to `world://rising` while the monitor is on, and looks at once when sismo
sends `notifications/resources/updated` (at most once every 10 s), with its poll kept as a safety
net.

Ask Eriphe (it proposes it on a card; your yes turns it on):

> Surveille la ressource `world://rising` de l'outil monde : un moniteur `monde-monte`, condition
> nouveaux éléments, chemin `events`, identifiant `id`, toutes les 30 minutes.

or add it yourself in Réglages → Surveillance:

| Field | Value |
|---|---|
| Name | `monde-monte` (the key skills follow: `when: monitor.new key=monde-monte`) |
| Server, resource | `monde`, `world://rising` |
| Condition | `new`, path `events`, id `id` |
| Every | 30 minutes (the notification makes it look at once; the poll catches a lost one) |

**The payload it needs.** The monitor reads the resource's text as JSON and writes one
`monitor.new` per item whose `id` it never saw (it remembers the last 1000), the item in the
event's payload. So `world://rising` is:

```json
{"events": [
  {"id": "1842", "title": "Séisme de magnitude 7,4 au large du Japon", "topic": "geopolitics",
   "score": 61.5, "velocity": 38, "articles": 212, "sources": 147,
   "countries": ["CN", "DE", "FR", "JP", "US"], "langs": ["de", "en", "fr", "ja", "zh"],
   "places": ["JP"], "first_seen": "2026-12-18T05:12:00Z", "rising_since": "2026-12-18T05:40:00Z"}
]}
```

- one text content, `application/json`, an object with the list under `events`;
- `id`: the event's id, stable for its life, as a string; a story that falls then rises again
  keeps its id and is told once, which is what you want;
- each item small (under 4000 bytes of JSON, or Eriphe keeps it as cut text): no centroid, no
  article list; the skill asks `world_event` for the details;
- the resource listed in `resources/list` from the start (the monitor checks it exists), with the
  `subscribe` capability;
- `notifications/resources/updated` only when an event enters the list, not at each score change.

Its first look is a baseline: what is already rising when you approve it tells nothing. A skill
gets at most 100 runs a day and 50 events a run: the skills that follow it batch with `every`.

The tools reach a skill's run through Eriphe's proxy, which relays **tools only**: a run cannot
read `world://rising` or `world://today` itself. It reads the monitor's event, then calls
`world_events`, `world_event` and `world_compare`.

## 3. The skills

Eriphe writes skills itself: tell it the request below, in a node of its own (« Le monde » say);
a task launched with `make_skills` writes the skill, and its card shows the trigger, the tools and
the instructions before your yes. Paste the skill's file (in [skills/](skills/)) after the
request: the task follows it. Or upload the folder as is in Réglages → Skills.

They keep to Eriphe's ways: each run writes a page (show, don't chat), one subject one node, no
buttons drawn by hand (`ask:` links are probable replies, the page's way to propose), and
attention on the 1-5 scale where a world event is 2 at most, 3 only when it is truly major, never
`urgent`.

### « Le monde ce matin »

> Crée un skill `le-monde-ce-matin` : chaque jour à 7 h, avec l'outil monde, il réécrit une page
> « Le monde ce matin » qu'il entretient : 5 à 10 faits marquants des dernières 24 heures en
> tech et IA, géopolitique, politique et économie ; pour chacun ce qui s'est passé, pourquoi ça
> compte, et comment les pays le racontent quand `world_compare` montre qu'ils divergent ; les
> liens vers les articles. Il ne me prévient que si un fait est vraiment majeur. Suis ce texte :
> *(colle ici le contenu de skills/le-monde-ce-matin/SKILL.md)*

[skills/le-monde-ce-matin/SKILL.md](skills/le-monde-ce-matin/SKILL.md): `when: time daily
07:00`, `tools: monde`. Made by Eriphe, it maintains one node (`node`, the page you follow; its
versions keep each morning); uploaded as is, each morning is a node of its own.

### « Ça touche mes projets »

> Crée un skill `ca-touche-mes-projets` : quand un événement monte (moniteur `monde-monte`,
> regroupés par 2 heures) et chaque matin à 7 h 30, il croise les événements avec mes nœuds de
> projets et n'écrit dans un projet que quand le lien est réel. Suis ce texte :
> *(colle ici le contenu de skills/ca-touche-mes-projets/SKILL.md)*

[skills/ca-touche-mes-projets/SKILL.md](skills/ca-touche-mes-projets/SKILL.md): `when: time
daily 07:30; monitor.new key=monde-monte`, `every: 2h`, `tools: monde`.

### « Idées de projets »

> Crée un skill `idees-de-projets` : chaque dimanche à 18 h, avec l'outil monde, il propose 2 ou
> 3 idées de projets nées de ce qui monte en tech et IA croisé avec ce que je construis, chacune
> avec ses réponses probables « On lance … » ou « … : pas pour moi ». Suis ce texte :
> *(colle ici le contenu de skills/idees-de-projets/SKILL.md)*

[skills/idees-de-projets/SKILL.md](skills/idees-de-projets/SKILL.md): `when: time dimanche
18:00`, `tools: monde`. There is no « idea » card in Eriphe: each idea ends with `ask:` links,
which send your answer to Eriphe in the node, and Eriphe then opens the project (one request, one
node) or notes the refusal.
