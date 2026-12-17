package center

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func routerFixture(change string, secret string) RouterRecord {
	return RouterRecord{Change: change, Profile: json.RawMessage(`{"url":"` + secret + `","id":"home"}`)}
}

func TestRouterHistoryKeepsPrevious(t *testing.T) {
	f := isolated(t)
	secret := "https://user:TOPSECRET@example.invalid/feed"
	first := routerFixture("one", secret)
	second := routerFixture("two", secret)
	second.Boot = true
	if f.StageRouter("", first) != nil || f.StageRouter(first.Change, second) != nil {
		t.Fatal("save")
	}
	got, err := f.Router(second.Change)
	if err != nil || got.Change != second.Change || !got.Boot || string(got.Profile) != string(second.Profile) {
		t.Fatal("head")
	}
	prev, err := f.RouterPrevious(second.Change)
	if err != nil || prev.Change != first.Change || string(prev.Profile) != string(first.Profile) {
		t.Fatal("rollback copy")
	}
	if f.SetRouterApplied(second.Change, true) != nil {
		t.Fatal("applied")
	}
	if got, err = f.Router(second.Change); err != nil || !got.Applied || string(got.Profile) != string(second.Profile) {
		t.Fatal("applied bit changed the profile")
	}
	if f.SetRouterApplied(second.Change, false) != nil {
		t.Fatal("clear")
	}
	if got, err = f.Router(second.Change); err != nil || got.Applied {
		t.Fatal("still applied")
	}
	st, err := os.Stat(filepath.Join(f.Home, "router"))
	if err != nil || st.Mode() != 0600 {
		t.Fatal("private mode")
	}
	if text := first.String() + first.GoString(); bytes.Contains([]byte(text), []byte("TOPSECRET")) {
		t.Fatal("string form exposed the profile")
	}
}

func TestRouterSaveKeepsLastGood(t *testing.T) {
	f := isolated(t)
	source := Source{Change: "v1", Link: "https://example.invalid/keep"}
	if f.StageSource("", source) != nil {
		t.Fatal("source")
	}
	before, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil {
		t.Fatal(err)
	}
	good := routerFixture("kept", "https://example.invalid/router")
	if f.StageRouter("", good) != nil {
		t.Fatal("router")
	}
	path := filepath.Join(f.Home, "router")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.Chmod(path, 0644) != nil {
		t.Fatal("chmod")
	}
	next := routerFixture("next", "https://example.invalid/next")
	if f.StageRouter(good.Change, next) == nil || f.SetRouterApplied(good.Change, true) == nil {
		t.Fatal("accepted a public file")
	}
	if os.Chmod(path, 0600) != nil {
		t.Fatal("restore mode")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, saved) {
		t.Fatal("failed save replaced the last good router file")
	}
	if got, err := f.Router(good.Change); err != nil || got.Change != good.Change {
		t.Fatal("last good record")
	}
	if _, err := f.Router("missing"); err == nil || f.StageRouter("missing", next) == nil || f.StageRouter(good.Change, RouterRecord{Change: "bad"}) == nil {
		t.Fatal("accepted a broken record")
	}
	after, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("router save changed version-1 sources")
	}
	if got, err := f.Source(source.Change); err != nil || got != source {
		t.Fatal("version-1 source")
	}
}
