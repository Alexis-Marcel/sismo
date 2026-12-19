package cluster

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
)

// TopicDescriptions describe each topic in a few words; their embeddings are
// the prototypes an event's centroid is compared with.
var TopicDescriptions = map[string]string{
	"geopolitics": "geopolitics: war, armed conflict, military, diplomacy, sanctions, international relations, summit between countries",
	"politics":    "politics: government, elections, parliament, president, prime minister, political parties, law, protests",
	"economy":     "economy: markets, stocks, inflation, central bank, interest rates, trade, companies, jobs, earnings",
	"tech":        "technology: software, smartphones, internet, cybersecurity, startups, big tech companies, chips, gadgets",
	"ai":          "artificial intelligence: AI models, machine learning, large language models, chatbots, neural networks",
	"science":     "science: research, discovery, space, physics, biology, astronomy, scientists, study published",
	"climate":     "climate and environment: global warming, emissions, energy transition, extreme weather, floods, wildfires, earthquakes, natural disasters",
	"health":      "health: disease, epidemic, hospitals, medicine, vaccines, public health, drugs",
	"culture":     "culture: film, music, art, books, celebrities, television, festivals, entertainment",
	"sport":       "sport: football, match, tournament, olympics, tennis, championship, athletes, team wins",
	"other":       "other news: crime, accidents, local news, lifestyle, people, miscellaneous",
}

// loadProtos embeds the topic descriptions once.
func (c *Clusterer) loadProtos(ctx context.Context) error {
	c.mu.Lock()
	ok := c.protos != nil
	c.mu.Unlock()
	if ok {
		return nil
	}
	names := make([]string, 0, len(model.Topics))
	texts := make([]string, 0, len(model.Topics))
	for _, t := range model.Topics {
		if d, ok := TopicDescriptions[t]; ok {
			names = append(names, t)
			texts = append(texts, d)
		}
	}
	vs, err := c.emb.Embed(ctx, texts)
	if err != nil {
		return fmt.Errorf("cluster: embed topics: %w", err)
	}
	if len(vs) != len(texts) {
		return fmt.Errorf("cluster: %d vectors for %d topics", len(vs), len(texts))
	}
	protos := make(map[string][]float32, len(names))
	for i, n := range names {
		protos[n] = embed.Normalize(vs[i])
	}
	c.mu.Lock()
	c.protos = protos
	c.mu.Unlock()
	return nil
}

// centreProtos centres the prototypes with the English mean (the
// descriptions are English), as the articles are with theirs.
func (c *Clusterer) centreProtos() {
	c.cprotos = make(map[string][]float32, len(c.protos))
	for t, p := range c.protos {
		c.cprotos[t] = c.space.center(p, "en")
	}
}

// nearestTopic is the topic whose prototype is the closest to a (centred)
// article vector.
func (c *Clusterer) nearestTopic(v []float32) string {
	best, bestSim := "other", -2.0
	for _, t := range model.Topics {
		if p, ok := c.cprotos[t]; ok {
			if sim := dot(p, v); sim > bestSim {
				best, bestSim = t, sim
			}
		}
	}
	return best
}

// topic picks the event's topic by the vote of its articles: each votes for
// the topic it is closest to, and once more for its source's hint (a world
// news feed hints "geopolitics" for a mudslide; the text says climate). Ties go to the prototype closest to the centroid (the only
// guide for an event reloaded without its vectors).
func (c *Clusterer) topic(t *tally, centroid []float32) string {
	counts := maps.Clone(t.votes)
	if counts == nil {
		counts = map[string]int{}
	}
	for h, n := range t.hints {
		counts[h] += n
	}
	var cands []string
	most := 0
	for k, n := range counts {
		switch {
		case n > most:
			most, cands = n, []string{k}
		case n == most:
			cands = append(cands, k)
		}
	}
	if len(cands) == 1 {
		return cands[0]
	}
	if len(cands) == 0 {
		cands = slices.Clone(model.Topics)
	}
	slices.Sort(cands)
	best, bestSim := "other", -2.0
	for _, k := range cands {
		p, ok := c.cprotos[k]
		if !ok {
			continue
		}
		if sim := embed.Cosine(p, centroid); sim > bestSim {
			best, bestSim = k, sim
		}
	}
	return best
}
