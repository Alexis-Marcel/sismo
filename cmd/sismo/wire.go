package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/cluster"
	"github.com/Alexis-Marcel/sismo/internal/embed"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/source"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// The parts sismo is made of; tests replace them with fakes.
var (
	openStore = func(path string) (model.Store, error) {
		s, err := store.Open(path)
		if err != nil {
			return nil, err // not a typed nil in the interface
		}
		return s, nil
	}
	newSources = func(cfg Config) []model.Source {
		if cfg.FeedsFile == "" {
			return source.Defaults(cfg.Version)
		}
		b, err := os.ReadFile(cfg.FeedsFile)
		if err != nil {
			log.Fatalf("feeds: %v", err)
		}
		var feeds []source.Feed
		if err := json.Unmarshal(b, &feeds); err != nil {
			log.Fatalf("feeds %s: %v", cfg.FeedsFile, err)
		}
		v := source.WithVersion(cfg.Version)
		return []model.Source{source.NewGDELT(v), source.NewRSS(feeds, v), source.NewHN(v), source.NewArxiv(v)}
	}
	newEmbedder = func(cfg Config) model.Embedder {
		if cfg.EmbedURL == "" {
			return embed.NewHash(512)
		}
		var opts []embed.Option
		if cfg.EmbedPrefix != "" {
			opts = append(opts, embed.WithPrefix(cfg.EmbedPrefix))
		}
		return embed.NewHTTP(cfg.EmbedURL, cfg.EmbedModel, cfg.EmbedKey, &http.Client{Timeout: 5 * time.Minute}, opts...)
	}
	newClusterer = func(st model.Store, e model.Embedder) Clusterer {
		return cluster.New(st, e, cluster.Options{})
	}
)
