package engine

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// stateFile is the content of Options.StateFile: each stateful source's
// state, by source name, as the JSON the source gave, and the engine's own
// under engineKey.
type stateFile map[string]json.RawMessage

// engineKey holds the engine's state: the end of a cold start's quiet hours,
// so a restart within them stays quiet.
const engineKey = "_engine"

type engineState struct {
	QuietTill time.Time `json:"quiet_till,omitzero"`
}

func (e *Engine) readStates() (stateFile, error) {
	data, err := os.ReadFile(e.o.StateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return stateFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	sf := stateFile{}
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, err
	}
	return sf, nil
}

// restoreState gives each stateful source the state saved by the last run.
func (e *Engine) restoreState() {
	if e.o.StateFile == "" {
		return
	}
	sf, err := e.readStates()
	if err != nil {
		e.o.Logf("state %s error=%q: starting afresh", e.o.StateFile, err.Error())
		return
	}
	var es engineState
	if json.Unmarshal(sf[engineKey], &es) == nil && time.Now().Before(es.QuietTill) {
		e.quietTill = es.QuietTill
		e.o.Logf("restart within a cold start: nothing reported rising until %s", e.quietTill.Format(time.TimeOnly))
	}
	for _, s := range e.o.Sources {
		st, ok := s.(Stateful)
		if !ok || len(sf[s.Name()]) == 0 {
			continue
		}
		if err := st.Restore(sf[s.Name()]); err != nil {
			e.o.Logf("state source=%s error=%q: starting afresh", s.Name(), err.Error())
		}
	}
}

// saveState writes the source's state into the state file, keeping the
// others', through a temporary file so a crash never leaves half a file.
func (e *Engine) saveState(s model.Source) {
	st, ok := s.(Stateful)
	if e.o.StateFile == "" || !ok {
		return
	}
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	sf, err := e.readStates()
	if err != nil {
		sf = stateFile{} // a broken file is replaced
	}
	state := st.State()
	if !json.Valid(state) {
		e.o.Logf("state source=%s error=%q", s.Name(), "not JSON")
		return
	}
	sf[s.Name()] = state
	if time.Now().Before(e.quietTill) {
		sf[engineKey], _ = json.Marshal(engineState{QuietTill: e.quietTill})
	} else {
		delete(sf, engineKey)
	}
	if err := writeAtomic(e.o.StateFile, sf); err != nil {
		e.o.Logf("state %s error=%q", e.o.StateFile, err.Error())
	}
}

func writeAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
