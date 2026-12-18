// Package source reads articles from the world's news: GDELT's Global
// Knowledge Graph (every outlet GDELT monitors, in any language), a list of
// RSS and Atom feeds, the Hacker News front page and arXiv's AI listings.
//
// Each source implements model.Source. Fetch returns what the source published
// since its last fetch, with canonical URLs (see Canonical), the outlet as a
// domain, its country and language when known, and the countries an article
// is about when the source says. Sources are polite: one request at a time,
// conditional GET where the server allows it, and a "sismo/<version>"
// User-Agent. They are careful too, since they read the open web: a response
// is capped (64 MiB, a GDELT file once unzipped too, so a zip bomb stops
// there), titles and summaries are cut, and a redirect from a public address
// into the private network, or to a scheme other than http and https, is
// refused. Defaults builds them all; each constructor takes options so
// tests point them at local servers.
package source
