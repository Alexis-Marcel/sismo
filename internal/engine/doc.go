// Package engine keeps sismo's picture of the world fresh: it runs each source
// on its own interval, stores what is new, hands the new articles to the
// clusterer that groups them into events, tells a callback which events rise
// (OnRisen) and which changed (OnChanged, for the watches), rescores the
// active events every few minutes, and drops what is older than the retention
// once an hour. A source that fails is logged and retried sooner, never fatal.
//
// Nothing is lost when the clusterer fails (its embedder down, say): articles
// are stored first, and those in no event are the backlog. When the store is a
// Backlogger, the engine drains the backlog at start and every minute
// (Options.BacklogEvery), 500 articles at a time (Options.Backlog), oldest
// first, so a restart or a long outage of the model loses nothing. What the
// backlog brings is quiet: an event rising in it is reported only if it still
// rises with fresh news. Status reports the backlog and the clusterer's error
// while it lasts.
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
