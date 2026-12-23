package center

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func routerFixture(change string, secret string) RouterRecord {
	return RouterRecord{Change: change, Profile: json.RawMessage(`{"url":"` + secret + `","id":"home"}`)}
}

func TestClearRouterGuardsHead(t *testing.T) {
	f := isolated(t)
	secret := "https://user:TOPSECRET@example.invalid/feed"
	first := routerFixture("one", secret)
	second := routerFixture("two", secret)
	if f.StageRouter("", first) != nil || f.StageRouter(first.Change, second) != nil {
		t.Fatal("save")
	}
	if err := f.ClearRouter(first.Change); err == nil {
		t.Fatal("stale change was allowed to clear the head")
	}
	if _, err := f.Router(second.Change); err != nil {
		t.Fatal("stale clear damaged head", err)
	}
	if err := f.ClearRouter(second.Change); err != nil {
		t.Fatal("clear head", err)
	}
	if _, err := f.Router(""); err != nil {
		t.Fatal("empty change read failed", err)
	}
	if _, err := f.Router(second.Change); err == nil {
		t.Fatal("cleared profile still readable")
	}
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

func TestKeepRouterDropsStagedHead(t *testing.T) {
	f := isolated(t)
	secret := "https://user:TOPSECRET@example.invalid/feed"
	first := routerFixture("one", secret)
	second := routerFixture("two", secret)
	staged := routerFixture("staged", secret)
	if f.StageRouter("", first) != nil || f.StageRouter(first.Change, second) != nil || f.StageRouter(second.Change, staged) != nil {
		t.Fatal("save")
	}
	if err := f.KeepRouter(second.Change); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Router(staged.Change); err == nil {
		t.Fatal("staged head remained")
	}
	got, err := f.Router(second.Change)
	if err != nil || string(got.Profile) != string(second.Profile) {
		t.Fatal("confirmed generation missing", err)
	}
	prev, err := f.RouterPrevious(second.Change)
	if err != nil || prev.Change != first.Change {
		t.Fatal("rollback copy missing", err)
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

func resetRouterDisk() {
	routerCreate = os.CreateTemp
	routerWrite = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
	routerSyncFile = func(f *os.File) error { return f.Sync() }
	routerRename = os.Rename
	routerSyncDir = func(f *os.File) error { return f.Sync() }
	routerRead = read
}

func assertRouterKept(t *testing.T, f Files, path string, saved []byte, head, prev string, err error) {
	t.Helper()
	if err == nil || strings.Contains(err.Error(), "TOPSECRET") || strings.Contains(err.Error(), "token=") || strings.Contains(err.Error(), "hidden.example") {
		t.Fatalf("error %v", err)
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil || !bytes.Equal(got, saved) {
		t.Fatal("disk changed on a failed save")
	}
	rec, rerr := f.Router(head)
	if rerr != nil || rec.Change != head {
		t.Fatal("head", rerr)
	}
	older, rerr := f.RouterPrevious(head)
	if rerr != nil || older.Change != prev {
		t.Fatal("previous", rerr)
	}
}

func TestRouterPublishCommitPoint(t *testing.T) {
	secret := "https://user:TOPSECRET@hidden.example/feed?token=SECRETTOKEN"
	f := isolated(t)
	source := Source{Change: "v1", Link: "https://example.invalid/keep"}
	if f.StageSource("", source) != nil {
		t.Fatal("source")
	}
	before, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil {
		t.Fatal(err)
	}
	first := routerFixture("one", secret)
	second := routerFixture("two", secret)
	if f.StageRouter("", first) != nil || f.StageRouter(first.Change, second) != nil {
		t.Fatal("seed")
	}
	path := filepath.Join(f.Home, "router")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	third := routerFixture("three", secret)
	third.Boot = true
	blank := isolated(t)
	t.Cleanup(resetRouterDisk)
	resetRouterDisk()
	routerWrite = func(*os.File, []byte) (int, error) { return 0, errors.New("write " + secret) }
	if err = blank.StageRouter("", routerFixture("new", secret)); err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(blank.Home, "router")); !os.IsNotExist(err) {
		t.Fatal("write failure created a router file")
	}
	assertRouterKept(t, f, path, saved, second.Change, first.Change, f.StageRouter(second.Change, third))

	resetRouterDisk()
	routerSyncFile = func(*os.File) error { return errors.New("file sync " + secret) }
	assertRouterKept(t, f, path, saved, second.Change, first.Change, f.StageRouter(second.Change, third))

	resetRouterDisk()
	routerRename = func(string, string) error { return errors.New("rename " + secret) }
	assertRouterKept(t, f, path, saved, second.Change, first.Change, f.StageRouter(second.Change, third))

	resetRouterDisk()
	routerRead = func(string, int64, time.Duration) ([]byte, error) { return []byte("mutated"), nil }
	assertRouterKept(t, f, path, saved, second.Change, first.Change, f.StageRouter(second.Change, third))

	resetRouterDisk()
	routerWrite = func(*os.File, []byte) (int, error) { return 0, errors.New("applied write " + secret) }
	if err = f.SetRouterApplied(second.Change, true); err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Fatal(err)
	}
	if rec, err := f.Router(second.Change); err != nil || rec.Applied {
		t.Fatal("applied bit changed before rename", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, saved) {
		t.Fatal("applied write replaced the file")
	}

	resetRouterDisk()
	routerSyncDir = func(*os.File) error { return errors.New("dir sync " + secret) }
	if err = f.StageRouter(second.Change, third); err != nil {
		t.Fatal("rename committed but sync reported failure", err)
	}
	rec, err := f.Router(third.Change)
	if err != nil || !rec.Boot || string(rec.Profile) != string(third.Profile) {
		t.Fatal("committed generation", err)
	}
	older, err := f.RouterPrevious(third.Change)
	if err != nil || older.Change != second.Change || string(older.Profile) != string(second.Profile) {
		t.Fatal("rollback after commit", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte(third.Change)) || !bytes.Contains(raw, []byte("TOPSECRET")) {
		t.Fatal("disk does not match the committed router file")
	}
	resetRouterDisk()
	routerSyncDir = func(*os.File) error { return errors.New("applied sync " + secret) }
	if err = f.SetRouterApplied(third.Change, true); err != nil {
		t.Fatal("applied rename reported sync failure", err)
	}
	if rec, err = f.Router(third.Change); err != nil || !rec.Applied || string(rec.Profile) != string(third.Profile) {
		t.Fatal("applied bit", err)
	}
	if older, err = f.RouterPrevious(third.Change); err != nil || older.Change != second.Change {
		t.Fatal("previous after applied sync", err)
	}
	after, err := os.ReadFile(filepath.Join(f.Home, "sources"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("router publication changed version-1 sources")
	}
	if got, err := f.Source(source.Change); err != nil || got != source {
		t.Fatal("version-1 source")
	}
}
