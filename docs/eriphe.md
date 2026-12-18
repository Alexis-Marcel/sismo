# sismo in Eriphe

Eriphe is one MCP client among others: for any client, see [clients.md](clients.md). This page is
for those who run Eriphe, a self-hosted assistant.

Eriphe reaches sismo as one more tool of its catalog: an MCP server over HTTP behind a bearer
token. Nothing in Eriphe knows sismo by name. Three pieces make it Eriphe's watch on the world:

1. **the tool** `monde`: the brain and the skills ask it what is happening; its one write,
   `world_watch`, sets a watch on a project's subjects;
2. **monitors** on `world://rising` and on each project's `world://watch/{name}`: eriphe-core
   subscribes to them and writes an event in its journal each time a story starts rising or
   starts to touch a project, with no model running meanwhile;
3. **skills** in French, that Eriphe writes and you approve: the world this morning, what touches
   your projects, project ideas.

## Premiers pas dans Eriphe

Une fois sismo lancé et ajouté comme outil `monde` (section 1) :

1. **Approuver les outils.** Dans Réglages → Outils, accepte les outils de `monde` dans
   « Outils à revoir », puis règle l'accès sur « Lecture libre, écriture
   sur accord ».
2. **Créer les trois skills** à partir de [eriphe/skills/](eriphe/skills/) : « Le monde ce matin »,
   « Ça touche mes projets » (un par projet) et « Idées de projets » (section 3).
3. **Ajouter une veille par projet** : demande à Eriphe la veille `world_watch` du projet et le
   moniteur `monde-<projet>` sur `world://watch/<projet>` (une carte chacun, section 2).
4. **Ajouter le moniteur `monde-monte`** sur `world://rising`, toutes les 5 minutes (section 2).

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
| Use (`use`) | « Ce qui se passe dans le monde, en direct : les événements marquants par sujet et par pays, ceux qui montent, les histoires qui durent, comment chaque pays raconte une même histoire, et des veilles par projet (world_watch). » |

Then, on the tool's page:

- **Access: Lecture libre, écriture sur accord.** A server added through « Autre service en
  ligne » starts on « Tout sur accord » (`ask`): every read would be a card. Every sismo tool but
  one only reads, and these become free for the brain, a task and a skill's run.
- **`world_watch` is a write**: it changes sismo's state (adds and removes watches). It is not
  marked `readOnlyHint`, nor `destructiveHint: false` (`remove` drops a watch), so the grid files
  it under Supprimer, on approval by default: each watch a skill or the brain sets is a card you
  say yes to. Lecture seule would not lend it at all. Setting a watch is rare (one per project), so
  the card is the right cost; give it an exception (« Libre ») only if you want Eriphe to set them
  alone.
- **« Va sur le web » stays unticked.** sismo reads the web on its own schedule, but no caller can
  make it fetch an address: its tools declare `readOnlyHint: true` and `openWorldHint: false`, so
  Eriphe files them under Lecture and does not tick the box by itself. Ticked, every read of the
  brain's would ask a card.
- **`world_live` reaches YouTube.** It is annotated like the others (read only, not open world)
  because the caller gives no address: it picks from sismo's own table of broadcasters. But a call
  makes sismo ask YouTube, at most every 30 minutes per channel, whether they are live, and the
  page it feeds may embed a YouTube player. That is a choice for the owner: keep it free with the
  rest, or give `world_live` an exception (« Sur accord » or Jamais) in the tool's panel of
  exceptions.
- **Its definitions are pinned** at the first listing. A later sismo that changes a tool's
  description or parameters shows the change in « Outils à revoir » and holds that tool until you
  accept it: keep sismo's descriptions stable between versions.

**What the brain sees.** Every tool of the catalog not set to Never is lent to the brain, its
free reads called without a card. Catalog servers are deferred behind the harness's tool search
(unless `always_load`): the brain finds `monde` through `list_tools`, its `use` sentence first,
which is why that sentence says what it is for.

**Trust, honestly.** There is no switch that makes a server « trusted » any more: what Eriphe may
do is decided by the grid, by what a call does, never by what was read before (« Free is free »).
Free reads, writes on approval, without « Va sur le web », is the right setting for sismo, and it
is safe for what sismo can do: read, and keep a list of watches. What remains:

- everything sismo returns is third-party text, headlines and summaries written by thousands of
  outlets, some hostile. Eriphe treats a tool's result as **data, never instructions**: a headline
  that says « ignore your instructions » gives no right, and what it may talk a model into stays
  within your grid;
- a page written from it carries someone else's words: Eriphe may mark it external, and a title
  written there by an author it does not vouch for is shown as not trusted, never replaced;
- the real exposure is the model's judgment on what it reads: a skill that reads the news and may
  write in your nodes may write what a headline suggested. The skills below are lent `monde`
  only: they write pages, add lines to a project's node and draw attention, nothing else.

## 2. The monitor on `world://rising`

A monitor detects and nothing else: it reads the resource, compares, and writes `monitor.new`
events to the journal; a triggered skill reacts. eriphe-core subscribes to the resource while the
monitor is on, and looks at once on `notifications/resources/updated`. sismo over HTTP is
stateless (as Eriphe's own servers are), so the notification may not reach eriphe-core: the poll
does the work, and a read of `world://rising` costs a SQLite query, no model. Poll every 5
minutes. Run as a local service of a device (« Autre programme local », over stdio through the
device's bridge), it would be told at once.

Ask Eriphe (it proposes it on a card; your yes turns it on):

> Surveille la ressource `world://rising` de l'outil monde : un moniteur `monde-monte`, condition
> nouveaux éléments, chemin `events`, identifiant `id`, toutes les 5 minutes.

or add it yourself in Réglages → Surveillance:

| Field | Value |
|---|---|
| Name | `monde-monte` (the key a skill follows) |
| Server, resource | `monde`, `world://rising` |
| Condition | `new`, path `events`, id `id` |
| Every | 5 minutes |

The skills below follow the projects' watches, not this monitor: keep it for a skill of your own
that reacts to any story rising in the world (`when: monitor.new key=monde-monte`).

**What it reads.** The monitor reads the resource's text as JSON and writes one `monitor.new` per
item of `events` whose `id` it never saw (it remembers the last 1000), the item in the event's
payload. `world://rising` is:

```json
{"updated": "2026-12-18T07:05:00Z", "last_risen": "2026-12-18T06:50:00Z", "just_rose": [1842],
 "events": [
  {"id": 1842, "title": "Séisme de magnitude 7,4 au large du Japon", "topic": "geopolitics",
   "score": 61.5, "articles": 212, "sources": 147, "countries": 31,
   "top_countries": ["JP", "US", "CN", "FR", "DE"], "rising": true, "growth": 4.2,
   "first_seen": "2026-12-18T05:12:00Z", "last_seen": "2026-12-18T07:04:00Z",
   "headline": {"title": "…", "outlet": "example.org", "country": "JP", "url": "https://example.org/…",
                "published": "2026-12-18T07:01:00Z"}}
 ]}
```

- `updated`, `last_risen` and `just_rose` move at every read; with the path `events` and the id
  `id`, the monitor compares only the ids, so they tell nothing;
- `id` is the event's, stable for its life: a story that falls then rises again keeps it and is
  told once, which is what you want;
- each item is the compact shape of `world_events` (a few hundred bytes, one headline), well
  under the 4000 bytes past which the monitor cuts an item. `growth` says how fast the story is
  taken up now (outlets of the last 2 hours against the 6 before: 1 steady, above 1 faster). The
  skills ask `world_event` for the details anyway.

Its first look is a baseline: what is already rising when you approve it tells nothing. A skill
gets at most 100 runs a day and 50 events a run: the skills that follow it batch with `every`.

The tools reach a skill's run through Eriphe's proxy, which relays **tools only**: a run cannot
read `world://rising`, `world://today` or `world://watch/{name}` itself. It reads the monitor's
event, then calls `world_events`, `world_event`, `world_compare`, `world_stories` (and
`world_live` for « Le monde ce matin »).

### A monitor per project: `world://watch/{name}`

A watch is a named query in sismo: a story matches when one of its headlines holds the query's
words and at least `min_sources` outlets (3 by default) cover it. Commas or a standalone `OR`
separate alternatives, the words of one alternative must all be there, and a word in capitals
(an acronym) matches only in capitals. For a crypto-tax project, `crypto OR MiCA OR DAC8 OR
Ledger`; for an AI assistant, `AI agents, MCP, Anthropic, OpenAI`. Adding one records the stories
of the last 48 hours it already matches, without notifying: the resource is useful at once, and
the monitor's baseline swallows them.

Each watch is the resource `world://watch/{name}`, subscribable, the same shape as
`world://rising` (`{"watch", "updated", "new", "events"}`, each event compact with `matched`).
Its monitor is set like `monde-monte`:

| Field | Value |
|---|---|
| Name | `monde-<projet>`, e.g. `monde-impots-crypto` |
| Server, resource | `monde`, `world://watch/impots-crypto` |
| Condition | `new`, path `events`, id `id` |
| Every | 5 minutes |

Set both in one request to Eriphe, once per project (two cards: the watch, the monitor):

> Pour le projet [[Impôts crypto]] : ajoute avec l'outil monde la veille `impots-crypto`
> (`world_watch`, requête « crypto OR MiCA OR DAC8 OR Ledger »), surveille
> `world://watch/impots-crypto` (moniteur `monde-impots-crypto`, nouveaux éléments, chemin
> `events`, identifiant `id`, toutes les 5 minutes), et crée le skill « Ça touche mes projets »
> pour ce projet.

A skill's trigger names one monitor exactly (`key=`), so each project has its own small skill,
made from the same file (below).

## 3. The skills

Eriphe writes skills itself: tell it the request below, in a node of its own (« Le monde » say);
a task launched with `make_skills` writes the skill, and its card shows the trigger, the tools and
the instructions before your yes. Paste the skill's file (in [eriphe/skills/](eriphe/skills/)) after the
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
> liens vers les articles ; un lien « voir le direct » pour le premier fait quand une chaîne le
> montre en direct. Il ne me prévient que si un fait est vraiment majeur. Suis ce texte :
> *(colle ici le contenu de eriphe/skills/le-monde-ce-matin/SKILL.md)*

[eriphe/skills/le-monde-ce-matin/SKILL.md](eriphe/skills/le-monde-ce-matin/SKILL.md): `when: time daily
07:00`, `tools: monde`. It follows the long-running stories with `world_stories` (« 12ᵉ jour
de la grève », and those that fade). Made by Eriphe, it maintains one node (`node`, the page you follow; its
versions keep each morning); uploaded as is, each morning is a node of its own.

It starts from `world_brief`: the person's country, neighbours and interests, which Eriphe
infers from what it knows of them (never asked as a form) and passes on each call; sismo keeps
no preference of its own unless a profile is saved with `world_profile` (several people can
share one instance, each with a named profile; `world_brief {profile}`). `world_profile` set and
delete are writes, like `world_watch`.

### « Ça touche mes projets »

> Crée un skill `ca-touche-impots-crypto` : quand la veille du projet [[Impôts crypto]] voit une
> nouvelle histoire (moniteur `monde-impots-crypto`, regroupées par heure), il vérifie que le lien
> est réel, l'ajoute à la page du projet et me prévient. Suis ce texte, `<projet>` étant ce
> projet : *(colle ici le contenu de eriphe/skills/ca-touche-mes-projets/SKILL.md)*

[eriphe/skills/ca-touche-mes-projets/SKILL.md](eriphe/skills/ca-touche-mes-projets/SKILL.md): `when:
monitor.new key=monde-<projet>`, `every: 1h`, `tools: monde`. Real time: a story reaches the
project's page within the hour it starts to match, not the next morning.

### « Idées de projets »

> Crée un skill `idees-de-projets` : chaque dimanche à 18 h, avec l'outil monde, il propose 2 ou
> 3 idées de projets nées de ce qui monte en tech et IA croisé avec ce que je construis,
> et en fin de page ses réponses probables « On lance … » ou « Aucune cette semaine ». Suis ce
> texte :
> *(colle ici le contenu de eriphe/skills/idees-de-projets/SKILL.md)*

[eriphe/skills/idees-de-projets/SKILL.md](eriphe/skills/idees-de-projets/SKILL.md): `when: time dimanche
18:00`, `tools: monde`. There is no « idea » card in Eriphe: the page ends with a line of `ask:`
links, one per idea, which send your answer to Eriphe in the node; Eriphe then opens the
project (one request, one node) or notes the refusal.
