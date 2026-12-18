// Package cluster groups articles that tell the same story, in any language,
// into events, as they arrive (online clustering).
//
// Each article is embedded (its title, stripped of the outlet's own name or
// section, and the first sentence of its summary). Vectors are compared once
// their language's mean is removed, and an article the model cannot tell
// apart from the mean (generic) stays alone; see mean.go. An article joins the active event whose centroid is the most similar, if that
// cosine similarity reaches Options.Threshold; otherwise it opens a new event.
// An event stays active while it has been seen within Options.Window.
//
// For each event the clusterer keeps the distinct outlets, outlet countries,
// languages and places, picks a representative headline, guesses a topic and
// computes a score (see Score) and whether the event is rising (see
// Options.RisingSources). Importance always counts distinct outlets, never
// articles, so one outlet repeating itself does not make a story big, and a
// title already run by another outlet of the event (syndicated copy) does not
// count a new outlet.
//
// cmd/clustereval replays a real database's articles through the clusterer
// and prints the top events, to judge a change on real data.
package cluster
