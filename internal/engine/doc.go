// Package engine keeps sismo's picture of the world fresh: it runs each source
// on its own interval, stores what is new, hands the new articles to the
// clusterer that groups them into events, tells a callback which events rise,
// and drops what is older than the retention once an hour. A source that fails
// is logged and retried sooner, never fatal.
package engine
