package main

import (
	"errors"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The parts sismo is made of. They are stubs until the packages are merged;
// at integration they become:
//
//	openStore = func(path string) (model.Store, error) {
//		s, err := store.Open(path)
//		if err != nil {
//			return nil, err // not a typed nil in the interface
//		}
//		return s, nil
//	}
//	newSources = func(cfg Config) []model.Source { return source.Defaults(cfg.Version) } // + cfg.FeedsFile
//	newEmbedder = func(cfg Config) model.Embedder {
//		if cfg.EmbedURL == "" {
//			return embed.NewHash(256)
//		}
//		return embed.NewHTTP(cfg.EmbedURL, cfg.EmbedModel, cfg.EmbedKey, http.DefaultClient) // + cfg.EmbedPrefix
//	}
//	newClusterer = func(st model.Store, e model.Embedder) Clusterer { return cluster.New(st, e, cluster.Options{}) }
var (
	openStore = func(path string) (model.Store, error) {
		return nil, errors.New("sismo is built without its store: wire cmd/sismo/wire.go")
	}
	newSources   = func(cfg Config) []model.Source { return nil }
	newEmbedder  func(cfg Config) model.Embedder
	newClusterer func(st model.Store, e model.Embedder) Clusterer
)
