# sismo

The world's seismograph, over MCP. sismo reads the news of the world (GDELT, chosen RSS feeds,
Hacker News, arXiv), groups the articles that tell the same story in any language into events,
scores each event by how widely and how fast it is covered, and tells its subscribers when one
rises. An assistant asks it a few questions instead of reading a hundred thousand articles.

It is self-hosted: one small Go binary (or image), one SQLite file, and a multilingual embedding
model served by a local Ollama or an API. It runs on a home server, a NAS or a laptop, and any MCP
client can use it: Claude Desktop, Claude Code, or your own assistant ([docs/clients.md](docs/clients.md)).

## Quick start

With Docker Compose (sismo, plus an Ollama sidecar for the embedding model; about 1 GB of RAM, no
GPU, but a CPU with AVX2: [hardware](docs/embedding-hardware.md)):

```sh
mkdir sismo && cd sismo
curl -fsSLO https://raw.githubusercontent.com/Alexis-Marcel/sismo/main/deploy/compose.yaml
(umask 077; openssl rand -hex 32 > mcp_token) && sudo chown 65532:65532 mcp_token
docker compose up -d
open "http://localhost:8080/?token=$(sudo cat mcp_token)"   # the page (xdg-open on Linux)
```

Then connect an MCP client to `http://<host>:8080/mcp` with the header
`Authorization: Bearer <the token>`; for Claude Code:

```sh
claude mcp add --transport http sismo http://localhost:8080/mcp \
  --header "Authorization: Bearer $(sudo cat mcp_token)"
```

The first stories appear after the first GDELT pass (15 minutes); nothing is reported rising for
the first 2 hours. Other clients, an embedding API instead of Ollama, building from source:
[docs/clients.md](docs/clients.md), [Running](#running), [Configuration](#configuration).

## How it works

```
sources ──────> store ─────> embeddings ───> events ──────> score ──────> rising
GDELT 15 min    SQLite       multilingual    online         outlets,      world://rising,
RSS, HN, arXiv  dedupe       model (Ollama   clustering     countries,    told to its
                             or an API)      by cosine      velocity      subscribers
```

1. **Sources** fetch on their own interval: the GDELT GKG every 15 minutes (the world's press,
   every country), the RSS/Atom feeds you choose, Hacker News, arXiv and Wikipedia's
   « Current events » every 30 minutes (each item an editor wrote, with the article it cites).
2. **The store** (SQLite, one file) keeps each article once: same URL, or same outlet and same
   title.
3. **Embeddings**: each new title becomes a vector of a multilingual model, so « Séisme au
   Japon », "Japan earthquake" and « 日本で地震 » land close together. The model is served over HTTP
   by an OpenAI-compatible `/v1/embeddings` endpoint: an Ollama sidecar or an API. The recommended
   model is `paraphrase-multilingual` (why, and on which machine: [docs/embedding-hardware.md](docs/embedding-hardware.md)).
4. **Events**: an article joins the active event whose centroid is closest, above a similarity
   threshold, or starts a new one. After each batch, two events whose centroids reach 0.85 are
   merged into the older one (the same story opened twice). An event's topic is a vote of its
   articles (their text, and their source's hint).
5. **Score**: how many distinct outlets and outlet countries tell it, and how fast it grows.
   Copies of one syndicated headline count one outlet.
6. **Rising**: an event whose coverage grows much faster than its baseline is flagged rising, and
   `world://rising` tells its subscribers.
7. **Storylines**: every 15 minutes, events covered by 3 outlets or more are linked to the
   long-running story they continue (a war, a strike, an election), so a story keeps its days
   ("day 12 of …") after its events are pruned.
8. **Watches**: named queries (a project's subjects); a new story that matches one is told to the
   subscribers of `world://watch/{name}`.

News is pruned after the retention period: sismo keeps the world's recent memory, not an archive.
The database holds the state, so memory stays flat whatever the volume ([docs/design.md](docs/design.md)).

**Nothing is lost while the model is away.** An article is stored before it is embedded; one the
embedder could not take stays in the database, in no event, and the backlog is drained every
minute (500 at a time, oldest first), across restarts too. The embedder fails fast: it gives up
connecting after 3 seconds, then stops calling a server that is down for 30 seconds, doubled at
each failure up to 10 minutes, and logs one line when it goes down and one when it is back.
`world_status` shows the `backlog` and the `cluster_error` meanwhile.

**Warm-up.** On an empty database every story looks new, so nothing is reported rising for the
first 2 hours; after any start, each source's first fetch is quiet too.

**Files next to the database.** `sismo.db` comes with `sismo.state.json` (what each source already
read, so a restart does not read everything again) and `sismo.means.json` (the clusterer's
per-language means, see `internal/cluster`). Losing either is harmless: the sources read again
what they still offer (the store drops what it already has) and the means are learned again.

## Tools and resources

Every tool but `world_watch` only reads (`readOnlyHint: true`, `openWorldHint: false`: it reaches
no address the caller gives). `world_watch` changes sismo's state (it adds and removes watches),
so a client files it as a write. `world_live` asks YouTube whether its channels are live (see
below).

| Tool | What |
|---|---|
| `world_events` | the most important events, by period (`since`), `topic`, outlet `country`, `place` (country it is about), or `rising` only. Compact by default: `id`, `title`, `topic`, `score`, `articles`, `sources`, `countries` (a count), `top_countries` (the 5 outlet countries with most articles), `rising`, `growth`, `first_seen`, `last_seen` and one `headline`. `detail: true` gives the full shape: every country, languages, places, velocity, 3 headlines |
| `world_event` | one event by its `id`: its numbers and its articles by outlet country (headline, outlet, language, URL, `published`); copies of one syndicated headline show once, with `copies: n` |
| `world_compare` | how each outlet country tells one event: its outlets' headlines and summaries in their own language, with `published` and `copies`. sismo does not compare: the model does |
| `world_search` | articles holding every word as a whole word (a capitalised word such as `AI` or `EU` matches only capitals), with the stories they belong to; articles of stories covered by 2 outlets or more first, then the newest. `min_sources` keeps only stories covered by at least that many outlets |
| `world_status` | each source (interval, last fetch, last error, counts since start), the totals, `events_24h` (the true number of stories seen in the last 24 hours), and, when there are, the `backlog` (articles waiting for the embedder) and the `cluster_error` |
| `world_live` | live TV news channels to watch a story: about 50 official broadcasters' free 24/7 YouTube streams in 15 languages, ranked for an `event_id` (the countries it is about, then its outlets', then international channels) or a `country` and `lang`. Each with `live_now` and `now_showing` (checked on demand, at most every 30 minutes), a `watch_url` and an `embed_url` for an iframe |
| `world_stories` | the long-running stories (`since`, default `7d`; `topic`; `min_events`, default 2), most active first: `day` (« Nᵉ jour de… », in UTC calendar days), `trend` (`new` under 36 h, `rising`, `steady`, `fading`: outlets of the last 24 h against the daily mean of the 2 days before), `daily` outlets over 14 days, `latest_event` |
| `world_story` | one story by its `id`: its timeline, the newest day first, each day's events (id, title, outlets, places) |
| `world_watch` | the radar: `action` `add` (`name`, `query`, optional `topic`, `place`, `min_sources`, default 3), `remove` (`name`) or `list` (each with `matches_48h`). At most 50 watches. A story matches when one of its headlines holds the query's words and enough outlets cover it. Adding a watch records the stories of the last 48 hours it already matches, without notifying |

**Watch queries.** Words in a group must all appear as whole words; commas, or a standalone `OR`,
separate alternatives: `AI agents, MCP, Anthropic` is (AI AND agents) OR MCP OR Anthropic, and
`crypto OR MiCA OR DAC8` is any of the three. A word in capitals (an acronym: `AI`, `EU`, `MCP`)
matches only in capitals; the other words match whatever their case and accents.

**`growth`** is the pace of distinct outlets taking up the story in the last 2 hours against the 6
hours before: `1` steady, above `1` accelerating (`3` is three times the pace), below `1` fading,
`0` no new outlet in the last 2 hours. `rising` is the engine's flag against the story's own
baseline; `growth` says how fast it moves right now.

Topics: `geopolitics`, `politics`, `economy`, `tech`, `ai`, `science`, `climate`, `health`,
`culture`, `sport`, `other`. Countries are ISO 3166-1 alpha-2 codes (`FR`, `US`).

| Resource | What |
|---|---|
| `world://rising` | the events rising over the last 6 hours, `{"updated", "last_risen", "just_rose", "events": [...]}`, each event in `world_events`' compact shape, with its stable `id`. **Subscribable**: `resources/subscribe`, then `notifications/resources/updated` when events start rising (`just_rose`: their ids) |
| `world://today` | the 30 most important events of the last 24 hours, same shape |
| `world://watch/{name}` | a watch's stories of the last 48 hours (at most 30), the ones just told first, each in the compact shape with `matched`; `{"watch", "updated", "new", "events"}`, `new` the ids of the last notification. **Subscribable**: notified when new stories match |

Over HTTP the server is stateless: a subscriber is sure to hear the
notifications over stdio only; over HTTP it should also read `world://rising` again every few
minutes (a read of SQLite, no model).

## The page

Over HTTP, sismo also serves its own page at `/`: a world map with each story of the last 24 hours
on the country it is about, sized by its score (rising ones in amber), the top stories with a
topic filter and each story's headlines by outlet country (with the live channel showing it, when
one does), the long-running stories, and a seismograph strip of the articles published per 15
minutes. It refreshes every minute, in French by default with an English switch (remembered by
the browser).

It is static files embedded in the binary, no CDN, under a strict Content-Security-Policy (its own
scripts and styles only, no inline code, YouTube's embeds as the only frames): every headline comes
from the outside world, and should one reach the page as HTML, the browser runs nothing. With
`MCP_TOKEN` set, open `/?token=<token>` once: the token becomes a cookie and leaves the address.
Its JSON is at `/api/events`, `/api/event/{id}`, `/api/activity`, `/api/stories`,
`/api/story/{id}` and `/api/live/{id}`.

### A public page

`SISMO_PUBLIC=1` (`-public`) opens the page and its `GET /api/*` routes to anyone, read-only and
without the token, while `/mcp`, writes and profiles keep it (sismo refuses to start public
without `MCP_TOKEN`). Each address gets 60 API requests a minute (6 for the live check), answers are
cacheable for a CDN, and summaries never leave: headlines and links only. Put it behind a tunnel
(Cloudflare Tunnel) rather than an open port: see [docs/public.md](docs/public.md) and
[deploy/compose.public.yaml](deploy/compose.public.yaml).

## Configuration

| Env / flag | Default | |
|---|---|---|
| `SISMO_TRANSPORT` (`MCP_TRANSPORT`), `-transport` | `stdio` (`http` in the image) | `stdio` or `http` |
| `SISMO_ADDR` (`MCP_ADDR`), `-addr` | `:8080` | the HTTP address: MCP at `/mcp`, `GET /healthz` without the token |
| `SISMO_DB`, `-db` | `./data/sismo.db` (`/data/sismo.db` in the image) | the SQLite file; its folder is made if missing |
| `SISMO_EMBED_URL` | | base URL of an OpenAI-compatible embeddings API, to which `/v1/embeddings` is added (`http://ollama:11434`, `https://api.openai.com`). Without it, no model: articles are stored and searchable (`world_search`), stories are not grouped (`world_events` says so) and GDELT is left out |
| `SISMO_EMBED_MODEL` | | the embedding model, a multilingual one (`sismo-embed` in the compose file: `paraphrase-multilingual` with its threads capped) |
| `SISMO_EMBED_KEY`, `SISMO_EMBED_KEY_FILE` | | the API's key, when it needs one (the file wins) |
| `SISMO_EMBED_PREFIX` | | a text put before each title, for the models trained with one (e5: `query: `) |
| `SISMO_EMBED_PARALLEL` | `2` | embedding requests in flight at once |
| `SISMO_QUEUE_BATCH` | `500` | articles embedded and grouped at a time, from a fetch or from the queue on disk |
| `SISMO_GDELT_BUDGET` | `2000` | articles one GDELT pass keeps at most (of about 5,000), taken in turns over outlet countries and outlets |
| `SISMO_GDELT_WITHOUT_MODEL` | | `1`: read GDELT even without an embedding model |
| `SISMO_WAKE_MAC`, `SISMO_WAKE_BROADCAST` | `255.255.255.255:9` | wake the embedding machine with a Wake-on-LAN packet ([docs/embedding-hardware.md](docs/embedding-hardware.md#a-pc-woken-on-demand)) |
| `SISMO_WAKE_URL`, `SISMO_WAKE_TOKEN`, `SISMO_WAKE_TOKEN_FILE` | | or with an HTTP POST to a hook (Home Assistant, a smart plug), with a bearer token if set |
| `SISMO_WAKE_QUEUE`, `SISMO_WAKE_EVERY` | `2000`, `3h` | wake it when this many articles wait and it does not answer, at most once per period |
| `SISMO_WAKE_AT` | | and at these times of day, by commas (`06:00,12:00,18:00`, local time: `TZ`) |
| `SISMO_SOURCES` | all | the sources to run, by commas: `gdelt,rss,hn,arxiv` |
| `SISMO_FEEDS_FILE` | built-in list | a JSON list of feeds replacing the built-in ones |
| `MCP_TOKEN`, `MCP_TOKEN_FILE` | | the bearer token HTTP requires (the file wins). Without one, sismo warns that anyone who reaches it can use it, and `/mcp` keeps the MCP SDK's guard against DNS rebinding (a request reaching it on a loopback address must name `localhost` as its host), so a web page cannot reach a local sismo; with one, the token is the guard |
| `SISMO_RETENTION` | `14d` | how long news is kept: days (`14d`) or a duration (`72h`) |
| `-once` | | fetch every source once, print the top stories and exit: to try a configuration |
| `SISMO_PUBLIC`, `-public` | | the page and `GET /api/*` open to all, read-only and rate-limited; `/mcp` keeps the token ([docs/public.md](docs/public.md)) |
| `SISMO_TRUST_PROXY` | | behind a proxy (Cloudflare Tunnel), take the client's address from `CF-Connecting-IP` or `X-Forwarded-For` for the rate limits; never set it with sismo reachable directly |
| `SISMO_ROBOTS` | `allow` | `deny`: `/robots.txt` disallows every crawler |
| `SISMO_SERVE_ONLY`, `-serve-only` | | serve MCP on the database as it is, reading no source and needing no model: a snapshot, a demo |

Where a row has a variable and a flag, the flag wins. Changing the embedding model makes the
stored vectors meaningless: vectors of two models never mix, so start from an empty database (and
never fall back to another model while the usual one is away: the backlog waits for it).

**Safety.** sismo reads the open web, so what it reads is capped: a response at 64 MiB, a GDELT
file once unzipped (a zip bomb stops there), the third-party text it keeps. A redirect from a
public address into the private network (localhost, the LAN, cloud metadata) is refused, as is
any scheme but `http` and `https`. An MCP request body is capped at 1 MiB.

## Running

With Docker Compose and a local model ([deploy/compose.yaml](deploy/compose.yaml): sismo, Ollama,
and a one-shot service that pulls `paraphrase-multilingual` and wraps it as `sismo-embed` with
`PARAMETER num_thread` (`SISMO_EMBED_THREADS`, default 4): on a CPU-only Ollama with every core,
embedding slows tenfold when the machine is busy. About 1 GB of RAM, no GPU):

```sh
cd deploy
(umask 077; openssl rand -hex 32 > mcp_token) && sudo chown 65532:65532 mcp_token
docker compose up -d
curl -s localhost:8080/healthz
```

The compose file says how to use an API (OpenAI, Mistral) instead of the sidecar.

**Hardware.** The whole world feed needs about 4.5 headlines embedded a second, with bursts at
each GDELT pass. A CPU with AVX2 keeps up (about 25-50 a second on an Apple M2 Pro CPU in Docker);
an entry NAS on an Intel Celeron or Pentium Silver (no AVX2) is about 100 times too slow, whatever
the model. There, use an embedding API, or point `SISMO_EMBED_URL` at an Ollama serving the same
model on another machine of the LAN: while it sleeps, the articles wait in a queue on disk, and
sismo can wake it.
Measurements, models compared and costs: [docs/embedding-hardware.md](docs/embedding-hardware.md).

Alone, with an API:

```sh
docker run -d --name sismo -p 8080:8080 -v sismo-data:/data -v "$PWD/secrets:/run/secrets:ro" \
  -e SISMO_EMBED_URL=https://api.mistral.ai -e SISMO_EMBED_MODEL=mistral-embed \
  -e SISMO_EMBED_KEY_FILE=/run/secrets/embed -e MCP_TOKEN_FILE=/run/secrets/token \
  ghcr.io/alexis-marcel/sismo
```

The image is distroless and non-root (uid 65532); it writes only to `/data`.

### With Claude Code

```sh
claude mcp add --transport http sismo http://localhost:8080/mcp \
  --header "Authorization: Bearer $(cat deploy/mcp_token)"
```

Or over stdio, with a local binary:

```sh
claude mcp add sismo -e SISMO_EMBED_URL=http://localhost:11434 \
  -e SISMO_EMBED_MODEL=paraphrase-multilingual -- /path/to/sismo
```

### Other clients

Claude Desktop, other MCP clients, and Eriphe (monitors on `world://rising` and skills built on
sismo): [docs/clients.md](docs/clients.md).

## Example

A morning briefing was produced from a real day's data through these tools only: `world_events`
to pick the stories, `world_event` for sources and dates, `world_compare` for how each country frames them. It held 10 facts across tech,
geopolitics, politics and economy, each with what happened, why it matters, and, where outlets
diverged, the headlines of each country side by side, with links to the articles. The skill that
writes it is [docs/eriphe/skills/le-monde-ce-matin](docs/eriphe/skills/le-monde-ce-matin/SKILL.md).

## Development

```sh
go build ./... && go vet ./... && go test -race ./...   # no network: the sources read fixtures
SISMO_LIVE=1 go test ./...                              # the live tests too (network, a model)
go test ./e2e                                           # end to end: fake sources → MCP client and page, restart
go test ./e2e -run '^$' -bench . -benchmem              # store, clusterer and world_events benchmarks
docker build -t sismo:dev .
```

`e2e` runs the real sources, store, clusterer, engine and MCP server against fake GDELT, RSS,
Hacker News and arXiv servers, and reads the result through a real MCP client.

To judge a change of the clusterer on real data, `clustereval` replays a database's articles
(read only) through a new clusterer and prints the top events; embeddings are cached, so a second
run is free (`-threshold` and `-merge` try other thresholds):

```sh
go run ./internal/cluster/cmd/clustereval -db run/sismo.db \
    -url http://localhost:11434 -model sismo-embed -last 3000
```

`internal/model` is the contract between the packages: `source`, `store`, `embed`, `cluster`,
`engine`, `story` (storylines), `watch` (watches), `news` (words, folding, syndicated copies,
durations, shared by the others), `live` (live TV channels), `mcpserver` and `web` (the page).
Each package's doc comment says what it does. A tag `vX.Y.Z` publishes
`ghcr.io/<owner>/sismo` for amd64 and arm64 ([.github/workflows/release.yml](.github/workflows/release.yml)).
How to contribute: [CONTRIBUTING.md](CONTRIBUTING.md); security problems: [SECURITY.md](SECURITY.md).

## Data sources and attribution

sismo keeps headlines, links, dates and outlet names, never an article's body, and the page and
the tools always link to the original article. Each source keeps its own terms:

- **GDELT** (the GDELT Project's Global Knowledge Graph): free for any use, research or
  commercial, with attribution: cite the GDELT Project and link to <https://www.gdeltproject.org/>.
- **RSS/Atom feeds**: each outlet's headlines and links, as their feeds publish them, for
  personal use; the built-in list (about 120 feeds, every continent) is in
  `internal/source/feeds.go`, and `SISMO_FEEDS_FILE`
  replaces it. Do not republish the full text of an outlet's articles.
- **Hacker News** (the official Firebase API) and **arXiv** (its RSS; "Thank you to arXiv for use
  of its open access interoperability"): titles and links only.
- **Wikipedia « Portal:Current events »** (the MediaWiki API, today and yesterday): each item's
  sentence (CC BY-SA 4.0, by Wikipedia's editors) and the link of the article it cites.
- **YouTube**: the live channels are shown with YouTube's own embedded player
  (`youtube-nocookie.com`), under YouTube's terms; sismo stores no video.

Whoever runs a public instance is responsible for respecting these terms where they serve it.

## License

[Apache License 2.0](LICENSE).
