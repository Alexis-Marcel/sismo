package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/brief"
	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/news"
	"github.com/Alexis-Marcel/sismo/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type briefIn struct {
	Profile   string   `json:"profile,omitempty" jsonschema:"a saved profile's name (world_profile): it fills what is not given here"`
	Country   string   `json:"country,omitempty" jsonschema:"the person's country (ISO alpha-2, e.g. FR): the stories that matter there, even small worldwide"`
	Neighbors bool     `json:"neighbors,omitempty" jsonschema:"add a section for the neighbouring countries"`
	Interests []string `json:"interests,omitempty" jsonschema:"the person's interests, each expanded by you into aliases split by '|' (fr, en, de, es…, proper names, key terms): 'Formula 1|F1|Formule 1|Grand Prix|Verstappen'; the first is the title"`
	Since     string   `json:"since,omitempty" jsonschema:"seen in the last: 6h, 3d; default 24h"`
	Per       int      `json:"per,omitempty" jsonschema:"stories per section, default 5, at most 15"`
}

type briefItemOut struct {
	eventBrief
	Why          string `json:"why,omitempty"`
	LocalSources int    `json:"local_sources,omitempty"`
}

type briefSectionOut struct {
	Key      string         `json:"key"`
	Kind     string         `json:"kind"`
	Title    string         `json:"title"`
	Code     string         `json:"code,omitempty"`
	Interest string         `json:"interest,omitempty"`
	Events   []briefItemOut `json:"events"`
}

type briefOut struct {
	Profile   string            `json:"profile,omitempty"`
	Country   string            `json:"country,omitempty"`
	Neighbors []string          `json:"neighbors,omitempty"`
	Sections  []briefSectionOut `json:"sections"`
}

type profileIn struct {
	Action    string   `json:"action" jsonschema:"get, set, list or delete"`
	Name      string   `json:"name,omitempty" jsonschema:"the profile's name (get, set, delete)"`
	Country   string   `json:"country,omitempty" jsonschema:"set: the person's country (ISO alpha-2)"`
	Neighbors *bool    `json:"neighbors,omitempty" jsonschema:"set: add the neighbouring countries' section"`
	Interests []string `json:"interests,omitempty" jsonschema:"set: the whole new list of interests, stored as given (aliases split by '|', as world_brief takes them); to add one, send the old list plus it"`
	Since     string   `json:"since,omitempty" jsonschema:"set: the briefing's window, 6h, 3d"`
	Per       int      `json:"per,omitempty" jsonschema:"set: stories per section"`
}

type profileOut struct {
	Name      string   `json:"name"`
	Country   string   `json:"country,omitempty"`
	Neighbors bool     `json:"neighbors"`
	Interests []string `json:"interests"`
	Since     string   `json:"since,omitempty"`
	Per       int      `json:"per,omitempty"`
	Updated   string   `json:"updated"`
}

type profileResult struct {
	Profiles []profileOut `json:"profiles,omitempty"`
	Deleted  bool         `json:"deleted,omitempty"`
}

// profileStorer is a store that keeps profiles: sismo's SQLite store.
type profileStorer interface {
	Profiles(ctx context.Context) ([]store.Profile, error)
	Profile(ctx context.Context, name string) (store.Profile, error)
	SaveProfile(ctx context.Context, p store.Profile) error
	DeleteProfile(ctx context.Context, name string) error
}

func (s *Server) addBrief() {
	tool(s, "world_brief", "A person's briefing",
		"The briefing for one person: pass their country and interests (the caller keeps the person's preferences), "+
			"or the name of a profile saved with world_profile. Sections: world (the top stories), country (what matters "+
			"in their country, ranked by its own outlets, even small worldwide), neighbors (the countries around), then one "+
			"per interest, matched on its aliases in articles' titles, then its topic, then meaning. "+
			"A story shows in one section only; each says why it is there.",
		func(ctx context.Context, in briefIn) (briefOut, error) {
			p := brief.Params{Profile: strings.TrimSpace(in.Profile), Country: country(in.Country), Neighbors: in.Neighbors,
				Interests: in.Interests, Per: limit(in.Per, 0, 15)}
			if in.Since != "" {
				d, err := news.ParseDuration(in.Since)
				if err != nil {
					return briefOut{}, err
				}
				p.Since = d
			}
			b, err := brief.Build(ctx, s.st, s.emb, p)
			if err != nil {
				return briefOut{}, err
			}
			return s.briefOut(ctx, b), nil
		})

	no := false
	mcp.AddTool(s.mcp, &mcp.Tool{Name: "world_profile", Title: "Briefing profiles",
		Description: "The people's briefing profiles on this instance (a family, friends): list, get, set or delete one. " +
			"set merges: only the fields given change (interests is the whole new list). world_brief takes a profile's name.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in profileIn) (*mcp.CallToolResult, any, error) {
			start := time.Now()
			out, err := s.profile(ctx, in)
			log.Printf("tool=world_profile action=%s ms=%d err=%v", in.Action, time.Since(start).Milliseconds(), err)
			return nil, out, err
		})
}

func (s *Server) briefOut(ctx context.Context, b brief.Brief) briefOut {
	var evs []model.Event
	for _, sec := range b.Sections {
		for _, it := range sec.Events {
			evs = append(evs, it.Event)
		}
	}
	arts := s.articlesOf(ctx, evs)
	now := s.now()
	out := briefOut{Profile: b.Profile, Country: b.Country, Neighbors: b.Neighbors, Sections: make([]briefSectionOut, 0, len(b.Sections))}
	for _, sec := range b.Sections {
		so := briefSectionOut{Key: sec.Key, Kind: sec.Kind, Title: sec.Title, Code: sec.Code, Interest: sec.Interest, Events: make([]briefItemOut, 0, len(sec.Events))}
		for _, it := range sec.Events {
			so.Events = append(so.Events, briefItemOut{eventBrief: briefOf(it.Event, arts[it.ID], now), Why: it.Why, LocalSources: it.LocalSources})
		}
		out.Sections = append(out.Sections, so)
	}
	return out
}

func (s *Server) profile(ctx context.Context, in profileIn) (profileResult, error) {
	ps, ok := s.st.(profileStorer)
	if !ok {
		return profileResult{}, errors.New("this store keeps no profiles")
	}
	name := strings.TrimSpace(in.Name)
	if in.Action != "list" && name == "" {
		return profileResult{}, errors.New("give the profile's name")
	}
	switch in.Action {
	case "list":
		all, err := ps.Profiles(ctx)
		if err != nil {
			return profileResult{}, err
		}
		out := profileResult{Profiles: make([]profileOut, 0, len(all))}
		for _, p := range all {
			out.Profiles = append(out.Profiles, profileOf(p))
		}
		return out, nil
	case "get":
		p, err := ps.Profile(ctx, name)
		if err != nil {
			return profileResult{}, err
		}
		return profileResult{Profiles: []profileOut{profileOf(p)}}, nil
	case "set":
		p, err := ps.Profile(ctx, name)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return profileResult{}, err
		}
		p.Name = name
		if in.Country != "" {
			p.Country = country(in.Country)
		}
		if in.Neighbors != nil {
			p.Neighbors = *in.Neighbors
		}
		if in.Interests != nil {
			p.Interests = in.Interests
		}
		if in.Since != "" {
			if p.Since, err = news.ParseDuration(in.Since); err != nil {
				return profileResult{}, err
			}
		}
		if in.Per > 0 {
			p.Per = in.Per // SaveProfile holds it to store.MaxPer
		}
		if err := ps.SaveProfile(ctx, p); err != nil {
			return profileResult{}, err
		}
		p, err = ps.Profile(ctx, name)
		return profileResult{Profiles: []profileOut{profileOf(p)}}, err
	case "delete":
		if err := ps.DeleteProfile(ctx, name); err != nil {
			return profileResult{}, err
		}
		return profileResult{Deleted: true}, nil
	}
	return profileResult{}, fmt.Errorf("unknown action %q: get, set, list or delete", in.Action)
}

func profileOf(p store.Profile) profileOut {
	o := profileOut{Name: p.Name, Country: p.Country, Neighbors: p.Neighbors, Interests: p.Interests, Per: p.Per, Updated: stamp(p.Updated)}
	if o.Interests == nil {
		o.Interests = []string{}
	}
	if p.Since > 0 {
		o.Since = p.Since.String()
	}
	return o
}
