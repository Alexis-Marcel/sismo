package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	newSources = func(cfg Config) ([]model.Source, error) {
		budget := source.WithGDELTBudget(cfg.GDELTBudget)
		if cfg.FeedsFile == "" {
			return source.Defaults(cfg.Version, budget), nil
		}
		b, err := os.ReadFile(cfg.FeedsFile)
		if err != nil {
			return nil, fmt.Errorf("SISMO_FEEDS_FILE: %w", err)
		}
		var feeds []source.Feed
		if err := json.Unmarshal(b, &feeds); err != nil {
			return nil, fmt.Errorf("SISMO_FEEDS_FILE %s: %w", cfg.FeedsFile, err)
		}
		v := source.WithVersion(cfg.Version)
		return []model.Source{source.NewGDELT(v, budget), source.NewRSS(feeds, v), source.NewHN(v), source.NewArxiv(v)}, nil
	}
	newEmbedder = func(cfg Config) model.Embedder {
		var opts []embed.Option
		if cfg.EmbedParallel > 0 {
			opts = append(opts, embed.WithParallel(cfg.EmbedParallel))
		}
		if cfg.EmbedPrefix != "" {
			opts = append(opts, embed.WithPrefix(cfg.EmbedPrefix))
		}
		if cfg.wakes() {
			// A machine just woken is found within half a minute, not ten:
			// a PC woken without anyone at it may sleep again after two.
			opts = append(opts, embed.WithBreaker(15*time.Second, 30*time.Second))
		}
		return embed.NewHTTP(cfg.EmbedURL, cfg.EmbedModel, cfg.EmbedKey, &http.Client{Timeout: 5 * time.Minute}, opts...)
	}
	newClusterer = func(st model.Store, e model.Embedder, cfg Config) Clusterer {
		return cluster.New(st, e, cluster.Options{MeansPath: strings.TrimSuffix(cfg.DB, filepath.Ext(cfg.DB)) + ".means.json"})
	}
)
