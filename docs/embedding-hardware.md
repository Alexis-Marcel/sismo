# Where to run the embedding model

sismo embeds every new headline. The whole world feed (GDELT, with its translated stream, about
4,000 articles every 15 minutes) needs about **4.5 headlines a second on average**, with bursts
of a few thousand at each GDELT pass. What can keep up:

| Where | paraphrase-multilingual (278M) | Keeps up with GDELT? |
|---|---|---|
| CPU without AVX2 (Intel Celeron/Pentium N-series: N5105, N6005, J4125, most entry NAS) | 0.25-0.7 headlines/s (Ollama falls back to its SSE4.2 backend) | no, whatever the model size |
| CPU with AVX2, 4 cores, idle | a few tens/s | yes |
| Apple Silicon, Ollama in Docker (CPU, in a VM) | about 50/s when the Mac is otherwise idle, far less under load | yes |
| Apple Silicon or an NVIDIA GPU, native Ollama | hundreds/s | yes |
| An API (OpenAI `text-embedding-3-small`, Mistral `mistral-embed`) | limited by the network | yes |

Check a machine before installing the sidecar on it:

```sh
grep -o -w 'avx2' /proc/cpuinfo | sort -u     # empty: no AVX2, do not embed here
docker logs <ollama container> 2>&1 | grep load_backend   # libggml-cpu-sse42.so: the slow path
```

Another model does not save such a machine. The smaller multilingual models do about 3-4 times
less work per headline (still an order of magnitude short of the feed on an SSE4.2-only CPU) and
separate stories worse. Cosine similarity on the quake headlines of the live test (French, Japanese,
English, against an iPhone launch and a quake in Turkey), December 2026, Ollama:

| Model | Size | Same story, lowest | Other story, highest | Gap |
|---|---|---|---|---|
| paraphrase-multilingual | 278M | 0.73 | 0.53 | **+0.20** |
| granite-embedding:278m | 278M | 0.79 | 0.66 | +0.13 (merges at sismo's threshold) |
| nomic-embed-text-v2-moe (`search_query: `) | 475M | 0.48 | 0.40 | +0.08 |
| snowflake-arctic-embed2 | 568M | 0.62 | 0.61 | +0.01 |
| multilingual-e5-small (`query: `, community build) | 118M | 0.88 | 0.95 | -0.07 (the two quakes are closer than one quake in three languages) |

paraphrase-multilingual stays the model; what matters is where it runs.

## Without a fast machine

- **An API.** The headlines are public, so privacy is not the issue; cost is low: about 400,000
  headlines a day of about 20 tokens is 8M tokens a day. At public prices (December 2026),
  `text-embedding-3-small` ($0.02 per 1M tokens) costs about $0.16 a day, $5 a month (more for
  scripts that take more tokens, such as Chinese or Arabic: count up to $8); `mistral-embed`
  ($0.10 per 1M) about $0.80 a day, $25 a month. Neither was checked on sismo's quake test (no key
  at hand): run `SISMO_LIVE=1 SISMO_EMBED_URL=... SISMO_EMBED_MODEL=... SISMO_EMBED_KEY=...
  go test -run Live ./internal/cluster` and the offline evaluation (`internal/cluster/cmd/clustereval`)
  before switching, and calibrate the clustering threshold for the model: it was set for
  paraphrase-multilingual.
- **Another machine of the network** (a Mac, a PC with a GPU) running Ollama, with sismo on the
  server pointing `SISMO_EMBED_URL` at it. While that machine sleeps, nothing is lost: sismo stores every
  article, gives up on the sleeping host within 3 seconds (then stops calling it for 30 seconds,
  doubled up to 10 minutes), and the articles it could not cluster wait in the database until the
  model answers again, drained every minute, across restarts too (`world_status` shows the
  `backlog`). Only the retention prunes them, like any article. Every endpoint must serve **the same model**:
  vectors of two models cannot be compared, so falling back to another model (or an API) when the
  machine sleeps would split every story in two.
- **Fewer sources.** Without GDELT, the RSS feeds, Hacker News and arXiv bring a few thousand
  headlines a day, which a slow CPU can embed.
