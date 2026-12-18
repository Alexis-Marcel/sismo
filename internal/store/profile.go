package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Profile is one person's briefing preferences, named, on an instance shared
// by a family or friends.
type Profile struct {
	Name      string
	Country   string
	Neighbors bool
	Interests []string
	Since     time.Duration // 0: the briefing's default
	Per       int           // 0: the briefing's default
	Updated   time.Time
}

// Profile limits, the same whoever saves the profile (MCP or the page).
const (
	MaxPer       = 15  // stories per section
	MaxInterests = 20  // interests per profile
	maxInterest  = 300 // bytes of one interest (an alias list)
)

// Normalized trims a profile and holds it to the limits.
func (p Profile) Normalized() Profile {
	p.Name = strings.TrimSpace(p.Name)
	p.Country = strings.ToUpper(strings.TrimSpace(p.Country))
	p.Per = min(max(p.Per, 0), MaxPer)
	var in []string
	for _, x := range p.Interests {
		if x = strings.TrimSpace(x); x != "" && len(x) <= maxInterest && len(in) < MaxInterests {
			in = append(in, x)
		}
	}
	p.Interests = in
	return p
}

// profileSchema stands apart from the migrated schema: made when first asked for.
const profileSchema = `
CREATE TABLE IF NOT EXISTS profiles (
	name      TEXT PRIMARY KEY,
	country   TEXT NOT NULL DEFAULT '',
	neighbors INTEGER NOT NULL DEFAULT 0,
	interests TEXT NOT NULL DEFAULT '[]',
	since     INTEGER NOT NULL DEFAULT 0,
	per       INTEGER NOT NULL DEFAULT 0,
	updated   INTEGER NOT NULL
);`

func (s *Store) profiles(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, profileSchema); err != nil {
		return fmt.Errorf("store: profiles table: %w", err)
	}
	return nil
}

const profileCols = `name, country, neighbors, interests, since, per, updated`

// Profiles lists the profiles by name.
func (s *Store) Profiles(ctx context.Context) ([]Profile, error) {
	if err := s.profiles(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+profileCols+` FROM profiles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Profile returns one profile, ErrNotFound when there is none of that name.
func (s *Store) Profile(ctx context.Context, name string) (Profile, error) {
	if err := s.profiles(ctx); err != nil {
		return Profile{}, err
	}
	p, err := scanProfile(s.db.QueryRowContext(ctx, `SELECT `+profileCols+` FROM profiles WHERE name = ?`, name).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{}, fmt.Errorf("store: profile %q: %w", name, ErrNotFound)
	}
	return p, err
}

// SaveProfile inserts or replaces a profile; Updated is set to now.
func (s *Store) SaveProfile(ctx context.Context, p Profile) error {
	p = p.Normalized()
	if p.Name == "" {
		return errors.New("store: a profile needs a name")
	}
	if err := s.profiles(ctx); err != nil {
		return err
	}
	in := p.Interests
	if in == nil {
		in = []string{}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO profiles (`+profileCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Country, p.Neighbors, string(raw), int64(p.Since/time.Second), p.Per, ms(time.Now()))
	return err
}

// DeleteProfile removes a profile; ErrNotFound when there is none.
func (s *Store) DeleteProfile(ctx context.Context, name string) error {
	if err := s.profiles(ctx); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM profiles WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: profile %q: %w", name, ErrNotFound)
	}
	return nil
}

func scanProfile(scan func(...any) error) (Profile, error) {
	var p Profile
	var interests string
	var since, updated int64
	if err := scan(&p.Name, &p.Country, &p.Neighbors, &interests, &since, &p.Per, &updated); err != nil {
		return Profile{}, err
	}
	if err := json.Unmarshal([]byte(interests), &p.Interests); err != nil {
		return Profile{}, err
	}
	p.Since, p.Updated = time.Duration(since)*time.Second, fromMs(updated)
	return p, nil
}
