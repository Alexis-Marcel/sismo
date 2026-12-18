// Package cluster groups articles that tell the same story, in any language,
// into events, as they arrive (online clustering).
//
// Each article is embedded (its title and the first sentence of its summary)
// and joins the active event whose centroid is the most similar, if that
// cosine similarity reaches Options.Threshold; otherwise it opens a new event.
// An event stays active while it has been seen within Options.Window.
//
// For each event the clusterer keeps the distinct outlets, outlet countries,
// languages and places, picks a representative headline, guesses a topic and
// computes a score (see Score) and whether the event is rising (see
// Options.RisingSources). Importance always counts distinct outlets, never
// articles, so one outlet repeating itself does not make a story big.
package cluster
