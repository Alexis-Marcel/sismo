# sismo

The world's seismograph, over MCP. sismo reads the news of the world (GDELT, chosen RSS feeds,
Hacker News, arXiv), groups the articles that tell the same story in any language into events,
scores each event by how widely and how fast it is covered, and tells its subscribers when one
rises. An assistant asks it a few questions instead of reading a hundred thousand articles.

## How it works

```
sources ──────> store ─────> embeddings ───> events ──────> score ──────> rising
GDELT 15 min    SQLite       multilingual    online         outlets,      world://rising,
RSS, HN, arXiv  dedupe       model (Ollama   clustering     countries,    told to its
                             or an API)      by cosine      velocity      subscribers
```

1. **Sources** fetch on their own interval: the GDELT GKG every 15 minutes (the world's press,
   every country), the RSS/Atom feeds you choose, Hacker News and arXiv.
2. **The store** (SQLite, one file) keeps each article once: same URL, or same outlet and same
   title.
3. **Embeddings**: each new title becomes a vector of a multilingual model, so « Séisme au
   Japon », "Japan earthquake" and « 日本で地震 » land close together. The model is served over HTTP
   by an OpenAI-compatible `/v1/embeddings` endpoint: an Ollama sidecar or an API. The recommended
   model is `paraphrase-multilingual`: on short headlines it separated "the same story in another
   language" from "another story on the same subject" better than `bge-m3`, which merged distinct
   stories (measured on a real day), and it is about three times faster on a CPU.
4. **Events**: an article joins the active event whose centroid is closest, above a similarity
   threshold, or starts a new one. An event is one story, told by every outlet in every language.
5. **Score**: how many distinct outlets and outlet countries tell it, and how fast it grows
   (articles per hour over the last hour).
6. **Rising**: an event whose coverage grows much faster than its baseline is flagged rising, and
   `world://rising` tells its subscribers.

7. **Storylines**: every 15 minutes, events covered by 3 outlets or more are linked to the
   long-running story they continue (a war, a strike, an election), so a story keeps its days
   ("day 12 of …") after its events are pruned.
8. **Watches**: named queries (a project's subjects); a new story that matches one is told to the
   subscribers of `world://watch/{name}`.

News is pruned after the retention period: sismo keeps the world's recent memory, not an archive.

**Warm-up.** On an empty database every story looks new, so nothing is reported rising for the
first 2 hours; after any start, each source's first fetch is quiet too. Sources keep their state
(what they already read) in a file next to the database (`sismo.db` → `sismo.state.json`), so a
restart does not read everything again.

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
| `world_status` | each source (interval, last fetch, last error, counts since start), the totals, and `events_24h`: the true number of stories seen in the last 24 hours |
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

Over HTTP the server is stateless, as Eriphe's own servers are: a subscriber is sure to hear the
notifications over stdio only; over HTTP it should also read `world://rising` again every few
minutes (a read of SQLite, no model).

## The page

Over HTTP, sismo also serves its own page at `/`: a world map with each story of the last 24 hours on
the country it is about, sized by its score (rising ones in amber), the top stories with a topic
filter and each story's headlines by outlet country (with the live channel showing it, when one
does), the long-running stories, and a seismograph strip of the articles published per 15 minutes. It refreshes every minute. With `MCP_TOKEN` set, open `/?token=<token>`
once: the token becomes a cookie and leaves the address. Its JSON is at `/api/events`,
`/api/event/{id}`, `/api/activity`, `/api/stories`, `/api/story/{id}` and `/api/live/{id}`.

## Configuration

| Env / flag | Default | |
|---|---|---|
| `SISMO_TRANSPORT` (`MCP_TRANSPORT`), `-transport` | `stdio` (`http` in the image) | `stdio` or `http` |
| `SISMO_ADDR` (`MCP_ADDR`), `-addr` | `:8080` | the HTTP address: MCP at `/mcp`, `GET /healthz` without the token |
| `SISMO_DB`, `-db` | `./data/sismo.db` (`/data/sismo.db` in the image) | the SQLite file; its folder is made if missing |
| `SISMO_EMBED_URL` | | base URL of an OpenAI-compatible embeddings API, to which `/v1/embeddings` is added (`http://ollama:11434`, `https://api.openai.com`). Without it, a hash embedder: it runs, but stories no longer cross languages |
| `SISMO_EMBED_MODEL` | | the embedding model, a multilingual one (`sismo-embed` in the compose file: `paraphrase-multilingual` with its threads capped) |
| `SISMO_EMBED_KEY`, `SISMO_EMBED_KEY_FILE` | | the API's key, when it needs one (the file wins) |
| `SISMO_EMBED_PREFIX` | | a text put before each title, for the models trained with one (e5: `query: `) |
| `SISMO_EMBED_PARALLEL` | 2 | embedding requests in flight at once |
| `SISMO_SOURCES` | all | the sources to run, by commas: `gdelt,rss,hn,arxiv` |
| `SISMO_FEEDS_FILE` | built-in list | a JSON list of feeds replacing the built-in ones |
| `MCP_TOKEN`, `MCP_TOKEN_FILE` | | the bearer token HTTP requires (the file wins); without one, sismo warns that anyone who reaches it can use it |
| `SISMO_RETENTION` | `14d` | how long news is kept: days (`14d`) or a duration (`72h`) |
| `-once` | | fetch every source once, print the top stories and exit: to try a configuration |
| `SISMO_SERVE_ONLY`, `-serve-only` | | serve MCP on the database as it is, reading no source and needing no model: a snapshot, a demo |

Changing the embedding model makes the stored vectors meaningless: start from an empty database.

## Running

With Docker Compose and a local model ([deploy/compose.yaml](deploy/compose.yaml): sismo, Ollama,
and a one-shot service that pulls `paraphrase-multilingual` and wraps it as `sismo-embed` with
`PARAMETER num_thread` (`SISMO_EMBED_THREADS`, default 4): on a CPU-only Ollama with every core,
embedding slows tenfold when the machine is busy. About 1 GB of RAM, no GPU):

```sh
cd deploy
openssl rand -hex 32 > mcp_token && chmod 644 mcp_token
docker compose up -d
curl -s localhost:8080/healthz
```

The compose file says how to use an API (OpenAI, Mistral) instead of the sidecar.

**Hardware.** Local embedding needs a CPU with AVX2: measured at about 25-50 headlines a second on
an Apple M2 Pro CPU in Docker. A NAS on an Intel Pentium Silver or Celeron (no AVX) is about 100
times slower: there, use an embedding API, or point `SISMO_EMBED_URL` at an Ollama on another
machine of the LAN.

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

### In Eriphe

Add it in Settings → Tools as a server of its own (`http://<host>:8080/mcp`, the bearer token),
reads free and writes on approval (`world_watch` is its only write). A monitor on
`world://rising`, one on each project's `world://watch/{name}`, and three skills (the world this
morning, what touches your projects, project ideas) make it Eriphe's watch on the world: [docs/eriphe.md](docs/eriphe.md).

## Example

A morning briefing was produced from a real day's data through these tools only: `world_events` to pick the stories, `world_event` for
sources and dates, `world_compare` for how each country frames them. It held 10 facts across tech,
geopolitics, politics and economy, each with what happened, why it matters, and, where outlets
diverged, the headlines of each country side by side, with links to the articles. The skill that
writes it is [docs/skills/le-monde-ce-matin](docs/skills/le-monde-ce-matin/SKILL.md).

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
run is free:

```sh
go run ./internal/cluster/cmd/clustereval -db run/sismo.db \
    -url http://localhost:11434 -model sismo-embed -last 3000
```

`internal/model` is the contract between the packages: `source`, `store`, `embed`, `cluster`,
`engine`, `story` (storylines), `watch` (watches), `news` (words, folding, syndicated copies,
durations, shared by the others), `live`, `mcpserver` and `web` (the page). A tag `vX.Y.Z` publishes `ghcr.io/alexis-marcel/sismo` for amd64 and
arm64.
