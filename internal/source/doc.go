// Package source reads articles from the world's news: GDELT's Global
// Knowledge Graph (every outlet GDELT monitors, in any language), a list of
// RSS and Atom feeds, the Hacker News front page and arXiv's AI listings.
//
// Each source implements model.Source. Fetch returns what the source published
// since its last fetch, with canonical URLs (see Canonical), the outlet as a
// domain, its country and language when known, and the countries an article
// is about when the source says. Sources are polite: one request at a time,
// conditional GET where the server allows it, and a "sismo/<version>"
// User-Agent. Defaults builds them all; each constructor takes options so
// tests point them at local servers.
package source
