package center

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Router profiles carry subscription URLs and node secrets. The file is
// private, separate from the version-1 source list, and never copied into
// a view or an error.
const routerFileLimit = 2 << 20

type RouterRecord struct {
	Change   string
	Applied  bool
	Boot     bool
	Profile  json.RawMessage
	previous string
}

func (RouterRecord) String() string   { return "[private router]" }
func (RouterRecord) GoString() string { return "[private router]" }

func (s RouterRecord) valid() bool {
	return s.Change != "" && len(s.Change) <= 128 && s.Change != s.previous &&
		len(s.Profile) > 0 && len(s.Profile) <= 256<<10 && json.Valid(s.Profile)
}

func (f Files) Router(change string) (RouterRecord, error) {
	if change == "" {
		return RouterRecord{}, nil
	}
	return f.routerAt(change, 0)
}

func (f Files) RouterPrevious(change string) (RouterRecord, error) {
	return f.routerAt(change, 1)
}

func (f Files) routerAt(change string, offset int) (RouterRecord, error) {
	items, err := f.routerHistory(change)
	if err != nil || offset >= len(items) {
		return RouterRecord{}, denied
	}
	return items[offset], nil
}

func (f Files) routerHistory(change string) ([]RouterRecord, error) {
	if change == "" {
		return nil, nil
	}
	items, err := f.readRouter()
	if err != nil {
		return nil, err
	}
	for i, s := range items {
		if s.Change == change && s.valid() {
			return items[i:min(i+2, len(items))], nil
		}
	}
	return nil, denied
}

func (f Files) readRouter() ([]RouterRecord, error) {
	raw, err := read(filepath.Join(f.Home, "router"), routerFileLimit, 0)
	if err != nil {
		return nil, err
	}
	if len(raw) <= sha256.Size || sha256.Sum256(raw[sha256.Size:]) != [sha256.Size]byte(raw[:sha256.Size]) {
		return nil, denied
	}
	var items []RouterRecord
	if json.Unmarshal(raw[sha256.Size:], &items) != nil || len(items) == 0 || len(items) > 3 {
		return nil, denied
	}
	for _, s := range items {
		if !s.valid() {
			return nil, denied
		}
	}
	return items, nil
}

func (f Files) StageRouter(previous string, next RouterRecord) error {
	next.previous = previous
	prior, err := f.routerHistory(previous)
	if err != nil || !next.valid() {
		return denied
	}
	name := filepath.Join(f.Home, "router")
	if previous == "" {
		if _, e := read(name, routerFileLimit, 0); e != nil && !os.IsNotExist(e) {
			return denied
		}
	}
	body, err := sealRouter(append([]RouterRecord{next}, prior...))
	if err != nil || f.publishRouter(name, body) != nil {
		return denied
	}
	got, err := f.Router(next.Change)
	if err != nil || got.Change != next.Change || got.Applied != next.Applied || got.Boot != next.Boot || string(got.Profile) != string(next.Profile) {
		return denied
	}
	return nil
}

// SetRouterApplied updates only the applied bit of an existing generation.
// A failed write leaves the previous file in place.
func (f Files) SetRouterApplied(change string, applied bool) error {
	items, err := f.readRouter()
	if err != nil {
		return denied
	}
	found := false
	for i := range items {
		if items[i].Change == change {
			items[i].Applied = applied
			found = true
		}
	}
	if !found {
		return denied
	}
	body, err := sealRouter(items)
	if err != nil || f.publishRouter(filepath.Join(f.Home, "router"), body) != nil {
		return denied
	}
	got, err := f.Router(change)
	if err != nil || got.Applied != applied {
		return denied
	}
	return nil
}

func sealRouter(items []RouterRecord) ([]byte, error) {
	raw, err := json.Marshal(items)
	if err != nil || len(raw)+sha256.Size > routerFileLimit {
		return nil, denied
	}
	sum := sha256.Sum256(raw)
	return append(sum[:], raw...), nil
}

func (f Files) publishRouter(name string, payload []byte) error {
	dir, err := os.Open(f.Home)
	if err != nil {
		return denied
	}
	defer dir.Close()
	temp, err := os.CreateTemp(f.Home, ".pending-router-")
	if err != nil {
		return denied
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(payload)
	if errors.Join(err, temp.Chmod(0600), temp.Sync(), temp.Close()) != nil || os.Rename(temp.Name(), name) != nil || dir.Sync() != nil {
		return denied
	}
	got, err := read(name, routerFileLimit, 0)
	if err != nil || string(got) != string(payload) {
		return denied
	}
	return nil
}
