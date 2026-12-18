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
   by an OpenAI-compatible `/v1/embeddings` endpoint: an Ollama sidecar (`bge-m3`) or an API.
4. **Events**: an article joins the active event whose centroid is closest, above a similarity
   threshold, or starts a new one. An event is one story, told by every outlet in every language.
5. **Score**: how many distinct outlets and outlet countries tell it, and how fast it grows
   (articles per hour over the last hour).
6. **Rising**: an event whose coverage grows much faster than its baseline is flagged rising, and
   `world://rising` tells its subscribers.

News is pruned after the retention period: sismo keeps the world's recent memory, not an archive.

## Tools and resources

Every tool only reads (`readOnlyHint: true`, `openWorldHint: false`: it reaches no address the
caller gives).

| Tool | What |
|---|---|
| `world_events` | the most important events, by period, topic, outlet country, country it is about, or rising only |
| `world_event` | one event: its numbers and its articles (titles, outlets, countries, languages, links), the earliest first |
| `world_compare` | how one event is told by outlets of different countries, their headlines side by side: where the accounts diverge |
| `world_search` | the articles whose title or summary match words, the newest first |
| `world_status` | the sources and their last fetch, counts, the embedding model, the last pass |

Topics: `geopolitics`, `politics`, `economy`, `tech`, `ai`, `science`, `climate`, `health`,
`culture`, `sport`, `other`. Countries are ISO 3166-1 alpha-2 codes (`FR`, `US`).

| Resource | What |
|---|---|
| `world://rising` | the events rising now, `{"events": [...]}`, each with a stable `id`. **Subscribable**: `resources/subscribe`, then `notifications/resources/updated` when an event starts rising |
| `world://today` | the day's most important events, by topic |

## Configuration

| Env / flag | Default | |
|---|---|---|
| `SISMO_TRANSPORT` | `stdio` (`http` in the image) | `stdio` or `http` |
| `-addr` | `:8080` | the HTTP address: MCP at `/mcp`, `GET /health` |
| `SISMO_DB` | `sismo.db` (`/data/sismo.db` in the image) | the SQLite file |
| `SISMO_EMBED_URL` | | base URL of an OpenAI-compatible embeddings API (`http://ollama:11434`, `https://api.openai.com`) |
| `SISMO_EMBED_MODEL` | `bge-m3` | the embedding model: a multilingual one, or stories will not cross languages |
| `SISMO_EMBED_KEY`, `SISMO_EMBED_KEY_FILE` | | the API's key, when it needs one |
| `SISMO_EMBED_PREFIX` | | a text put before each title, for the models that expect one (e5: `query: `) |
| `SISMO_SOURCES` | all | the sources to run, by commas: `gdelt,rss,hn,arxiv` |
| `SISMO_FEEDS_FILE` | built-in list | the RSS/Atom feeds to read |
| `MCP_TOKEN`, `MCP_TOKEN_FILE` | | the bearer token HTTP requires; set one as soon as it listens beyond localhost |
| `SISMO_RETENTION` | | how long articles and events are kept |
| `-once` | | one pass of every source, then exit: to try a configuration |

Changing the embedding model makes the stored vectors meaningless: start from an empty database.

## Running

With Docker Compose and a local model ([deploy/compose.yaml](deploy/compose.yaml): sismo, Ollama,
and a one-shot service that pulls `bge-m3`; about 2 GB of RAM, no GPU):

```sh
cd deploy
openssl rand -hex 32 > mcp_token && chmod 644 mcp_token
docker compose up -d
curl -s localhost:8080/health
```

The compose file says how to use an API (OpenAI, Mistral) instead of the sidecar.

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
claude mcp add sismo -e SISMO_EMBED_URL=http://localhost:11434 -- /path/to/sismo
```

### In Eriphe

Add it in Settings → Tools as a server of its own (`http://<host>:8080/mcp`, the bearer token),
read only. A monitor on `world://rising` and three skills (the world this morning, what touches
your projects, project ideas) make it Eriphe's watch on the world: [docs/eriphe.md](docs/eriphe.md).

## Development

```sh
go build ./... && go vet ./... && go test -race ./...   # no network: the sources read fixtures
SISMO_LIVE=1 go test ./...                              # the live tests too (network, a model)
docker build -t sismo:dev .
```

`internal/model` is the contract between the packages: `source`, `store`, `embed`, `cluster`,
`engine` and `mcpserver`. A tag `vX.Y.Z` publishes `ghcr.io/alexis-marcel/sismo` for amd64 and
arm64.
