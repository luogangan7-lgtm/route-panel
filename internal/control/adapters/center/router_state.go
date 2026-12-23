package center

import (
	"bytes"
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

// KeepRouter drops staged router generations newer than change. A failed
// source stage uses it so the saved head stays on the generation the manager
// still reports.
func (f Files) KeepRouter(change string) error {
	if change == "" {
		return denied
	}
	items, err := f.readRouter()
	if err != nil {
		return denied
	}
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
	body, err := sealRouter(kept)
	if err != nil || f.publishRouter(filepath.Join(f.Home, "router"), body) != nil {
		return denied
	}
	got, err := f.readRouter()
	if err != nil || len(got) != len(kept) {
		return denied
	}
	for i := range kept {
		if got[i].Change != kept[i].Change || got[i].Applied != kept[i].Applied || got[i].Boot != kept[i].Boot || string(got[i].Profile) != string(kept[i].Profile) {
			return denied
		}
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

// ClearRouter removes the last saved router generation only when change still
// matches the head. A stale change cannot erase a newer confirmed profile.
func (f Files) ClearRouter(change string) error {
	if change == "" {
		return denied
	}
	items, err := f.readRouter()
	if err != nil || len(items) == 0 || items[0].Change != change {
		return denied
	}
	return os.Remove(filepath.Join(f.Home, "router"))
}

func sealRouter(items []RouterRecord) ([]byte, error) {
	raw, err := json.Marshal(items)
	if err != nil || len(raw)+sha256.Size > routerFileLimit {
		return nil, denied
	}
	sum := sha256.Sum256(raw)
	return append(sum[:], raw...), nil
}

// Rename is the commit. Anything before it leaves the previous file in place
// and returns an error. A directory sync failure after Rename does not report
// that committed file as unsaved. A mismatched read-back restores the previous
// bytes so the error and the disk describe the same generation.
var (
	routerCreate   = os.CreateTemp
	routerWrite    = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
	routerSyncFile = func(f *os.File) error { return f.Sync() }
	routerRename   = os.Rename
	routerSyncDir  = func(f *os.File) error { return f.Sync() }
	routerRead     = read
)

func (f Files) publishRouter(name string, payload []byte) error {
	dir, err := os.Open(f.Home)
	if err != nil {
		return denied
	}
	defer dir.Close()
	previous, had, err := snapshotRouter(name)
	if err != nil {
		return denied
	}
	temp, err := routerCreate(f.Home, ".pending-router-")
	if err != nil {
		return denied
	}
	defer os.Remove(temp.Name())
	if _, err = routerWrite(temp, payload); err != nil {
		return denied
	}
	if temp.Chmod(0600) != nil || routerSyncFile(temp) != nil || temp.Close() != nil {
		return denied
	}
	if routerRename(temp.Name(), name) != nil {
		return denied
	}
	_ = routerSyncDir(dir)
	got, err := routerRead(name, routerFileLimit, 0)
	if err == nil && bytes.Equal(got, payload) {
		return nil
	}
	if !had {
		if raw, rerr := os.ReadFile(name); rerr == nil && bytes.Equal(raw, payload) {
			return nil
		}
		_ = os.Remove(name)
		return denied
	}
	if writeRouterFile(name, previous) == nil {
		return denied
	}
	if raw, rerr := os.ReadFile(name); rerr == nil && bytes.Equal(raw, payload) {
		return nil
	}
	return denied
}

func snapshotRouter(name string) ([]byte, bool, error) {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, false, denied
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, false, denied
	}
	return raw, true, nil
}

func writeRouterFile(name string, payload []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(name), ".restore-router-")
	if err != nil {
		return denied
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(payload); err != nil {
		return denied
	}
	if temp.Chmod(0600) != nil || temp.Sync() != nil || temp.Close() != nil || os.Rename(temp.Name(), name) != nil {
		return denied
	}
	return nil
}
