# Design: a pipeline with bounded memory

sismo once kept every active event in memory: for each, a float64 sum of
member vectors, a seed, up to 32 member vectors, seven maps, arrivals and
headline candidates. Memory grew with volume. With the hash embedder nearly
every GDELT article (about 400,000 a day) becomes an event of its own, and a
night of that filled a NAS's RAM.

The rule now: **the database is the state.** RAM holds the batch being worked
on and a few small structures of fixed size. It never holds anything that
grows with the number of events or articles.

## Stages

1. **Collectors** store articles. An article in no event yet (`event_id = 0`)
   and fetched within the window is in the **queue** (`internal/store/queue.go`).
   GDELT has a budget per fetch, and curated sources go first.
2. **The engine** takes queued articles in batches and gives them to the
   clusterer. Without an embedding model there is no grouping: articles are
   stored and searchable, and the queue waits on disk.
3. **The clusterer** (`internal/cluster`) groups one batch at a time, reading
   from the store only the events the batch's articles may join (below).
4. MCP tools, the web page and Eriphe only read SQL.

## The clusterer's state in the store

Schema version 3 (`internal/store/cluster.go`) adds two tables:

| Table | Holds |
|---|---|
| `article_vectors(article_id, topic, vec)` | each clustered article's centred vector, quantised to one signed byte per dimension plus a float32 scale (516 bytes at 512 dimensions; cosine off by about 1e-3), and the topic prototype it votes for |
| `event_index(event_id, last_seen, lone, articles, norm, seed_id, seed_lang, title_id, sketch)` | the events still open to newcomers: the length of the sum of their member vectors (so the centroid can be updated incrementally: `sum = centroid × norm + v`), their first article and its language (the seed), the article whose headline is the title, and a 256-bit sketch of the centroid |

`events.centroid` stays float32, as before. The story linker and the event
readers use it.

An event leaves the index, through SQL, when it has not been seen for 48
hours, or for 6 hours if it has a single outlet. It stays in `events`: the
index only decides who can still be joined. The store's `Prune` removes the
vectors and index entries of articles and events it deletes. No migration
deletes articles. A database from before version 3 has no vectors. On its
first start, `Load` rebuilds the index from the active events' centroids: the
centroid stands for the seed, the members are unknown, and the norm is the
article count. That is what the in-memory clusterer did on a restart.

## Finding candidates: random-hyperplane sketches

Each indexed event keeps the sign bits of its centroid against 256 fixed
random hyperplanes. The planes are derived from a constant seed with the
package's own generator, so stored sketches stay valid across Go releases.
Two vectors at angle θ disagree on a bit with probability θ/π, so the Hamming
distance between two sketches estimates the angle.

Per batch, **one scan** of `event_index` (40-byte rows) compares every
indexed sketch with the sketches of the batch's articles. For each article
it keeps at most 64 events within a cut: the expected distance at the bar
plus four standard deviations. At a cosine of 0.65 that is 99 bits of 256
(mean 70, standard deviation 7), so an event at the bar or above is missed
about once in 30,000. An unrelated event (cosine 0 to 0.3) sits at 100 to 128
bits. Only those candidates are read from the store (centroid, and the seed
and up to 32 members' vectors when needed), and the exact rules apply
unchanged:

- the threshold on the centroid;
- the seed bar: the slack, or a higher bar within the seed's language;
- the generic filter;
- half of the members must vouch.

The events this batch already touched are always candidates, in memory.

**Why not banded LSH** (a `(band, hash) → event` table looked up instead of
scanned)? With 16 bands of 8 bits, P(found) = 1 − (1 − p⁸)¹⁶ with
p = 1 − acos(s)/π. That is 72% at a cosine of 0.65, 80% at 0.70 and 98% at
0.85. A missed join leaves a lone event, and lone events never merge, so the
miss is permanent. Reaching 99% at 0.65 takes about 100 bands, which means a
hundred index rows per event. The scan costs about one microsecond per indexed
event per batch, and the index holds only the events within the window. A
lone event leaves it after 6 hours.

## A batch, step by step

1. Embed the batch (the existing embedder), normalise, update and save the
   language means, centre the vectors, and mark generic ones.
2. Prune the index by SQL, then scan it once for every article's candidates.
3. For each article, the earliest first: find the nearest candidate by the
   rules above. Join it (update the centroid and norm incrementally) or open a
   new event (saved at once for its id). No article is written yet, so a
   candidate's members read from the store are those from before the batch.
4. Write the batch's vectors and assignments.
5. **Merge pass.** One more scan finds, for each touched event of two
   articles or more, indexed events whose sketch is within the cut for the
   merge threshold (0.85). The exact cosine decides, and the younger event's
   articles move to the older one by SQL.
6. For each touched event, its outlets, countries, languages, places, topic
   hints and votes, and arrivals are **read back from its articles** (a stream
   of rows, ordered by publication), not kept in maps. The syndicated-copy rule
   still holds: the first outlet per (title letters, country) counts. Then come
   the headline (the current one against the batch's newcomers), topic,
   velocity, rising and score. Save the event and its index entry.

`Refresh` walks the index a page at a time. Only events seen within the last
hour have their arrivals read back. The others get their decayed score from
the event row, and only scores that moved are written.

The whole batch runs in one store transaction. The engine's batch joins it.

## What stays in memory

- the batch: its articles and vectors, the states of the events it touches or
  reads, and the scan's candidate lists (at most 64 per article);
- the language means (one vector per language);
- the outlets' title frames (`affixes`, at most 200,000 keys);
- the hyperplanes (256 × the dimension).

## Proof

`internal/cluster/memory_test.go` feeds 200,000 articles (the hash embedder,
distinct titles, 5% from 50 recurring stories) in batches of 500 over a
simulated day into a real SQLite store, with `Refresh` and a restart on the
way. It fails if the Go heap in use exceeds 150 MB after a GC at any
checkpoint. It is skipped with `-short` and under the race detector; CI runs
it in a step of its own. SQLite's page cache (16 MB per connection, 4
connections) is allocated outside the Go heap.

`internal/cluster/cmd/clustereval` replays a real day through the clusterer.
On a real day (7,259 articles, the multilingual model) replayed in
batches of 200 (`-batch 200`, so that most candidates come from the index,
not the batch), both clusterers find 5,990 events, 517 of two articles or
more. Among the top 200, the article, country and language counts and the
cohesion of every event are the same; only the top event counts 25 outlets
in place of 27, because the syndicated-copy rule is now applied in
publication order rather than in arrival order. About a fifth of the
headlines differ: the headline is now picked among the current one and the
newcomers, not among the 24 best kept in memory. Raising the candidate cap
from 64 to 256 changes nothing on that day.

The scan costs about 0.1 s per batch of 500 articles against 20,000 indexed
events (BenchmarkScan), so about 0.5 s against 100,000.

## Guard rails

- The container keeps a memory limit as a safety net.
- `world_status` shows the queue (`backlog`) and the embedder's state.
