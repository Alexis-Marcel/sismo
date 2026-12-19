// Package cluster groups articles that tell the same story, in any language,
// into events, as they arrive (online clustering).
//
// Each article is embedded (its title, stripped of the outlet's own name or
// section, and the first sentence of its summary). Vectors are compared once
// their language's mean is removed, and an article the model cannot tell
// apart from the mean (generic) stays alone; see mean.go. The running means
// are kept in Options.MeansPath, so a restart compares as the last run did.
// An article joins the active event whose centroid is the most similar, if
// that cosine similarity reaches Options.Threshold; otherwise it opens a new
// event. An event stays active while it has been seen within Options.Window.
//
// The clusterer keeps no event in memory: the store holds article vectors and
// an index of the active events, and a batch reads only the events its
// articles may join, found by one scan of the index's centroid sketches (see
// index.go and docs/design.md). Memory stays the same whatever the volume.
//
// For each event the clusterer keeps the distinct outlets, outlet countries,
// languages and places, picks a representative headline, guesses a topic and
// computes a score (see Score) and whether the event is rising (see
// Options.RisingSources). Importance always counts distinct outlets, never
// articles, so one outlet repeating itself does not make a story big, and a
// title already run by another outlet of the event (syndicated copy) does not
// count a new outlet.
//
// The same story can still open two events (a headline worded far from the
// first one's seeds its own); after each batch, events whose centroids reach
// Options.MergeThreshold (0.85 by default) are merged into the older one
// (see merge.go).
// An event's topic is a vote of its articles: each votes for the topic its
// text is closest to, and once more for its source's hint, if any.
//
// cmd/clustereval replays a real database's articles through the clusterer
// and prints the top events, to judge a change on real data.
package cluster
