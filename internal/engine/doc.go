// Package engine keeps sismo's picture of the world fresh: it runs each source
// on its own interval, stores what is new, hands the new articles to the
// clusterer that groups them into events, tells a callback which events rise
// (OnRisen) and which changed (OnChanged, for the watches), rescores the
// active events every few minutes, and drops what is older than the retention
// once an hour. A source that fails is logged and retried sooner, never fatal.
//
// Nothing piles up in memory and nothing is lost when the clusterer fails
// (its embedder down, or a machine asleep until it is woken): articles are
// stored first, and those in no event are a queue on disk. A fetch is
// clustered Backlog articles at a time (Options.Backlog, 500); while the
// clusterer fails, fetches only store. When the store is a Queuer, the engine
// drains the queue at start and every minute (Options.BacklogEvery), in
// batches of Backlog, at most DrainBudget per drain before the fetches get a
// turn (then it goes on at once), curated sources (rss, wiki, hn, arxiv)
// before GDELT, oldest first. An article that waited longer than the window
// (Options.Window, 48 hours) is skipped for good, so the queue is bounded by
// two days of news. What the queue brings is quiet: an event rising in it is
// reported only if it still rises with fresh news. Status reports the queue,
// the skipped, the drain rate, the embedder's state and the Go heap.
//
// Without a Clusterer (no embedding model) articles are stored and searchable,
// and no story is grouped.
//
// Rising means growing now, not new to us: a source's first fetch after a
// start (a backlog) reports nothing rising, and after a start on an empty
// store nothing rises for the first hours (a restart within them included),
// its stored flags cleared too. An event muted then is reported later if it
// still rises.
//
// Sources that implement Stateful keep their state (a cursor, the validators
// of conditional GET, the ids seen) in Options.StateFile, saved after each
// fetch, so a restart goes on where the last run stopped.
package engine
