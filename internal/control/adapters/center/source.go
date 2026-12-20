package center

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// A transfer can finish before its reply reaches the browser. The manager's
// read-back ID selects the corresponding link, never the time of a write.
type Source struct {
	Change   string
	Link     string
	Local    bool `json:",omitempty"`
	Protocol string
	Count    int
	Selected int
}

func (Source) String() string   { return "[private source]" }
func (Source) GoString() string { return "[private source]" }

func (s Source) validOrigin() bool {
	return s.Local == (s.Link == "") && len(s.Link) <= 8192
}

func (f Files) Source(change string) (Source, error) {
	if change == "" {
		return Source{}, nil
	}
	return f.source(change, 0)
}

func (f Files) Previous(change string) (Source, error) {
	return f.source(change, 1)
}

func (f Files) source(change string, offset int) (Source, error) {
	items, err := f.history(change)
	if err != nil || offset >= len(items) {
		return Source{}, denied
	}
	return items[offset], nil
}

func (f Files) history(change string) ([]Source, error) {
	if change == "" {
		return nil, nil
	}
	items, err := f.readSources()
	if err != nil {
		return nil, err
	}
	for i, s := range items {
		if s.Change == change {
			return items[i:min(i+2, len(items))], nil
		}
	}
	return nil, denied
}

func (f Files) readSources() ([]Source, error) {
	raw, err := read(filepath.Join(f.Home, "sources"), 48<<10, 0)
	if err != nil || len(raw) <= sha256.Size || sha256.Sum256(raw[sha256.Size:]) != [sha256.Size]byte(raw[:sha256.Size]) {
		return nil, denied
	}
	var items []Source
	if json.Unmarshal(raw[sha256.Size:], &items) != nil || len(items) > 3 {
		return nil, denied
	}
	for _, s := range items {
		if s.Change == "" || !s.validOrigin() {
			return nil, denied
		}
	}
	return items, nil
}

func (f Files) publishSources(items []Source) error {
	raw, err := json.Marshal(items)
	if err != nil || len(raw)+sha256.Size > 48<<10 {
		return denied
	}
	sum := sha256.Sum256(raw)
	raw = append(sum[:], raw...)
	dir, err := os.Open(f.Home)
	if err != nil {
		return denied
	}
	defer dir.Close()
	temp, err := os.CreateTemp(f.Home, ".pending-source-")
	if err != nil {
		return denied
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(raw)
	if errors.Join(err, temp.Sync(), temp.Close()) != nil || os.Rename(temp.Name(), filepath.Join(f.Home, "sources")) != nil || dir.Sync() != nil {
		return denied
	}
	return nil
}

func (f Files) StageSource(previous string, next Source) error {
	prior, err := f.history(previous)
	if err != nil || next.Change == "" || next.Change == previous || !next.validOrigin() {
		return denied
	}
	if previous == "" {
		if _, e := read(filepath.Join(f.Home, "sources"), 48<<10, 0); e != nil && !os.IsNotExist(e) {
			return denied
		}
	}
	// Until publication the old revision needs its own rollback source.
	if f.publishSources(append([]Source{next}, prior...)) != nil {
		return denied
	}
	if got, err := f.Source(next.Change); err != nil || got != next {
		return denied
	}
	return nil
}

// KeepSource shortens the private source list to the confirmed generation and
// its rollback source. Callers must pass the generation read back from the
// manager, never a guess from the list order. A list without extra entries is
// left untouched so no flash write happens on the common path.
func (f Files) KeepSource(change string) error {
	if change == "" {
		if _, err := read(filepath.Join(f.Home, "sources"), 48<<10, 0); os.IsNotExist(err) {
			return nil
		}
	}
	items, err := f.readSources()
	if err != nil {
		return denied
	}
	if change == "" {
		if len(items) == 0 {
			return nil
		}
		if f.publishSources([]Source{}) != nil {
			return denied
		}
	} else {
		index := -1
		for i, s := range items {
			if s.Change == change {
				if index >= 0 {
					return denied
				}
				index = i
			}
		}
		if index < 0 {
			return denied
		}
		if index == 0 && len(items) <= 2 {
			return nil
		}
		kept := items[index:min(index+2, len(items))]
		if f.publishSources(kept) != nil {
			return denied
		}
		if got, err := f.readSources(); err != nil || len(got) != len(kept) {
			return denied
		} else {
			for i := range kept {
				if got[i] != kept[i] {
					return denied
				}
			}
		}
	}
	return nil
}
