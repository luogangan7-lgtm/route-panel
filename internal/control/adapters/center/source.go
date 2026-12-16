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
	raw, err := read(filepath.Join(f.Home, "sources"), 48<<10, 0)
	if err != nil || len(raw) <= sha256.Size || sha256.Sum256(raw[sha256.Size:]) != [sha256.Size]byte(raw[:sha256.Size]) {
		return nil, denied
	}
	var pair []Source
	if json.Unmarshal(raw[sha256.Size:], &pair) != nil || len(pair) > 3 {
		return nil, denied
	}
	for i, s := range pair {
		if s.Change == change && s.validOrigin() {
			return pair[i:min(i+2, len(pair))], nil
		}
	}
	return nil, denied
}

func (f Files) StageSource(previous string, next Source) error {
	prior, err := f.history(previous)
	if err != nil || next.Change == "" || next.Change == previous || !next.validOrigin() {
		return denied
	}
	dir, err := os.Open(f.Home)
	if err != nil {
		return denied
	}
	defer dir.Close()
	name := filepath.Join(f.Home, "sources")
	if previous == "" {
		if _, e := read(name, 48<<10, 0); e != nil && !os.IsNotExist(e) {
			return denied
		}
	}
	// Until publication the old revision needs its own rollback source.
	pair := append([]Source{next}, prior...)
	raw, err := json.Marshal(pair)
	if err != nil || len(raw)+sha256.Size > 48<<10 {
		return denied
	}
	sum := sha256.Sum256(raw)
	raw = append(sum[:], raw...)
	temp, err := os.CreateTemp(f.Home, ".pending-source-")
	if err != nil {
		return denied
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(raw)
	if errors.Join(err, temp.Sync(), temp.Close()) != nil || os.Rename(temp.Name(), name) != nil || dir.Sync() != nil {
		return denied
	}
	if got, err := f.Source(next.Change); err != nil || got != next {
		return denied
	}
	return nil
}
