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
  doubled up to 10 minutes; 30 seconds at most when sismo wakes it), and the articles it could not group
  wait in a queue on disk until the model answers again, across restarts too. sismo can wake the
  machine itself: see [A PC woken on demand](#a-pc-woken-on-demand). Every endpoint must serve **the same model**:
  vectors of two models cannot be compared, so falling back to another model (or an API) when the
  machine sleeps would split every story in two.
- **Fewer sources.** Without GDELT, the RSS feeds, Hacker News and arXiv bring a few thousand
  headlines a day, which a slow CPU can embed.
- **No model at all.** Leave `SISMO_EMBED_URL` empty: sismo stores and indexes the articles
  (`world_search` works), groups nothing (`world_events` and `world_status` say "no embedding
  model: stories are not grouped") and leaves GDELT out (`SISMO_GDELT_WITHOUT_MODEL=1` keeps it).

## The queue

Whatever the model and wherever it runs, sismo's memory does not grow with the news:

- An article is stored first. Those in no story yet are the **queue**, in the database, not in
  memory. A fetch is grouped 500 articles at a time (`SISMO_QUEUE_BATCH`); while the model does
  not answer, fetches only store.
- Every minute, sismo drains the queue in batches of 500, at most 5,000 before the fetches get
  a turn, then goes on at once: curated sources (RSS, Wikipedia, Hacker News, arXiv) before
  GDELT, the oldest first.
- An article that waited in the queue more than **48 hours** (the window a story lives in) is
  never grouped: it stays searchable and leaves with the retention. So the queue holds two days of
  news at most, whatever the outage.
- A GDELT pass keeps at most 2,000 articles (`SISMO_GDELT_BUDGET`) of its ~5,000, in turns over
  outlet countries and outlets, so a few prolific sites do not crowd the others out.

`world_status` shows `backlog` (the queue), `skipped` (too old to be grouped), `drain_per_min`,
`embedder` (`up`, `unavailable`, `failing` or `none`), `heap_mb` and `last_wake`.

## A PC woken on demand

A desktop PC with a GPU (or a fast CPU) embeds the day's news in minutes. It need not run all day:
sismo, on the NAS, wakes it when there is work, and the PC goes back to sleep by itself.

**On the PC.** Install [Ollama](https://ollama.com), make it listen on the network
(`OLLAMA_HOST=0.0.0.0`, a system environment variable on Windows), and serve the same model as
always:

```sh
ollama pull paraphrase-multilingual
printf 'FROM paraphrase-multilingual\n' > Modelfile && ollama create sismo-embed -f Modelfile
```

Then let the firewall accept port 11434 from the NAS only, and give the PC a fixed address
(a DHCP reservation in the router).

- **Wake-on-LAN**: enable it in the BIOS/UEFI ("Wake on LAN", "Power on by PCI-E"), and on
  Windows in the network adapter's properties (Power Management: "Allow this device to wake the
  computer", "Only allow a magic packet"; Advanced: "Wake on Magic Packet" on). Disable Fast
  Startup (Control Panel, Power Options), which often breaks waking from shutdown. On Linux:
  `ethtool -s <iface> wol g`, kept with a systemd unit or NetworkManager
  (`nmcli c modify <conn> 802-3-ethernet.wake-on-lan magic`). Wake-on-LAN needs a cable: Wi-Fi
  rarely wakes.
- **Asleep again too soon**: Windows woken by a magic packet, with nobody at it, sleeps again
  after the hidden "System unattended sleep timeout" (2 minutes by default), whatever the idle
  delay below. Raise it to the length of a drain, as administrator:

  ```bat
  powercfg -attributes SUB_SLEEP 7bc4a2f9-d8fc-4469-b07b-33eb785aaca0 -ATTRIB_HIDE
  powercfg -setacvalueindex SCHEME_CURRENT SUB_SLEEP 7bc4a2f9-d8fc-4469-b07b-33eb785aaca0 1800
  powercfg -setactive SCHEME_CURRENT
  ```

  (1800 seconds; it then shows in Power Options, Sleep). sismo checks the embedder every 20
  seconds while it wakes a machine, so the drain starts within a minute of the packet.
- **Sleep**: let the PC sleep after 20-30 minutes idle (Windows: Settings, System, Power, "When
  plugged in, put my device to sleep after"; Linux: `systemctl suspend` from an idle timer, or the
  desktop's power settings). The idle timer counts the keyboard and mouse, not network requests:
  keep the delay longer than a drain (a day's queue takes minutes on a GPU); a PC that falls
  asleep mid-drain is simply woken again later, nothing is lost. `OLLAMA_KEEP_ALIVE` (5 minutes
  by default) only says how long the model stays in memory between requests: leave it. sismo
  never puts the PC to sleep.

**On the NAS**, in sismo's environment:

```sh
SISMO_EMBED_URL=http://192.0.2.20:11434   # the PC
SISMO_EMBED_MODEL=sismo-embed
SISMO_WAKE_MAC=00:11:22:33:44:55          # the PC's wired network card
SISMO_WAKE_AT=06:00,12:00,18:00           # the morning briefing finds the night grouped
# SISMO_WAKE_QUEUE=2000  SISMO_WAKE_EVERY=3h  (the defaults)
```

sismo wakes the PC when 2,000 articles wait and the PC does not answer, at most once every 3
hours, and at the times of `SISMO_WAKE_AT` (local time: set `TZ`). Once the PC answers (within
a minute), the queue drains at full speed, in batches. `world_status` shows the last wake: when,
why, and whether the packet or the hook went out (not whether the PC woke: the `embedder` field
says that a few minutes later).

**Wake-on-LAN from Docker.** The magic packet is a UDP broadcast on the LAN. From Docker's
default bridge network, a packet to `255.255.255.255` stays on the bridge and never reaches the
LAN. A directed broadcast (`SISMO_WAKE_BROADCAST=192.0.2.255:9`, your LAN's broadcast address)
leaves the bridge through the host's NAT, but a Linux host drops forwarded directed broadcasts
unless `net.ipv4.conf.all.bc_forwarding=1` and the LAN interface's `bc_forwarding=1` (kernel 5.0
or later), so do not count on it. (This follows from how Linux and Docker route broadcasts.) What works:

- `network_mode: host` for the sismo service (then drop its `ports:`; sismo listens on the
  host's port 8080, or another with `SISMO_ADDR=:8890` and the healthcheck's URL changed to
  match), with the default broadcast. Tested: from a NAS in host mode, the packet woke a
  powered-off PC and its Ollama answered within a minute; or
- the HTTP hook instead: `SISMO_WAKE_URL` posts (JSON `{"reason":"sismo"}`, with
  `Authorization: Bearer` from `SISMO_WAKE_TOKEN_FILE` when set) to anything that can wake the PC
  from the LAN: a Home Assistant webhook automation calling `wake_on_lan.send_magic_packet`, a
  smart plug's API for a PC set to power on after a power loss, a NAS's own Wake-on-LAN API. It
  must answer 2xx.

Both may be set: sismo sends both.
