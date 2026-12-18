package cluster

import (
	"context"
	"fmt"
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
		protos[n] = vs[i]
	}
	c.mu.Lock()
	c.protos = protos
	c.mu.Unlock()
	return nil
}

// topic picks the event's topic: the topic most hinted by its articles' sources
// when any hint was given (ties go to the one closest to the centroid), else
// the prototype closest to the centroid.
func (c *Clusterer) topic(s *state) string {
	var cands []string
	most := 0
	for t, n := range s.hints {
		switch {
		case n > most:
			most, cands = n, []string{t}
		case n == most:
			cands = append(cands, t)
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
	for _, t := range cands {
		p, ok := c.protos[t]
		if !ok {
			continue
		}
		if sim := embed.Cosine(c.space.center(p, "en"), s.ev.Centroid); sim > bestSim {
			best, bestSim = t, sim
		}
	}
	return best
}
