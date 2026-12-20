package center

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalSourceHistory(t *testing.T) {
	f := isolated(t)
	remote := Source{Change: "remote", Link: "https://example.invalid/one"}
	local := Source{Local: true, Protocol: "ss", Count: 3, Selected: 1, Change: "local"}
	if f.StageSource("", remote) != nil || f.StageSource(remote.Change, local) != nil {
		t.Fatal("local import requires no URL")
	}
	if s, err := f.Source(local.Change); err != nil || s != local || s.Link != "" {
		t.Fatal("cannot restore local metadata")
	}
	if previous, err := f.Previous(local.Change); err != nil || previous != remote {
		t.Fatal("lost previous remote")
	}
	for _, bad := range []Source{{Change: "missing"}, {Change: "mixed", Link: remote.Link, Local: true}} {
		if f.StageSource(local.Change, bad) == nil {
			t.Fatal("ambiguous source")
		}
	}
	remote.Change = "again"
	if f.StageSource(local.Change, remote) != nil {
		t.Fatal("remote update")
	}
	if previous, err := f.Previous(remote.Change); err != nil || previous != local {
		t.Fatal("lost previous local import")
	}
}

func TestSelectOnlyConfirmedSource(t *testing.T) {
	f := isolated(t)
	a := Source{Change: "a", Link: "https://example.invalid/a"}
	b := Source{Change: "b", Link: "https://example.invalid/b"}
	if f.StageSource("", a) != nil || f.StageSource("a", b) != nil {
		t.Fatal("prepare")
	}
	for _, want := range []Source{a, b, {}} {
		got, err := f.Source(want.Change)
		if err != nil || got != want {
			t.Fatal("source does not match manager")
		}
	}
	c := Source{Change: "c", Link: "https://example.invalid/c"}
	if f.StageSource(b.Change, c) != nil {
		t.Fatal("preparing c")
	}
	if _, err := f.Source(a.Change); err != nil {
		t.Fatal("lost b's rollback source before c was committed")
	}
	if p, err := f.Previous(b.Change); err != nil || p != a {
		t.Fatal("wrong previous version")
	}
	if p, err := f.Previous(c.Change); err != nil || p != b {
		t.Fatal("wrong rollback after publication")
	}
	if _, err := f.Previous(a.Change); err == nil {
		t.Fatal("invented previous state")
	}
	if f.StageSource("unknown", b) == nil {
		t.Fatal("unknown base")
	}
	path := filepath.Join(f.Home, "sources")
	if os.Chmod(path, 0644) != nil {
		t.Fatal("chmod")
	}
	if _, err := f.Source("b"); err == nil || f.StageSource("a", b) == nil {
		t.Fatal("accepted non-private source")
	}
	if os.Chmod(path, 0600) != nil {
		t.Fatal("chmod")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 1
	if os.WriteFile(path, data, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err := f.Source("b"); err == nil {
		t.Fatal("corrupt source")
	}
}

func TestKeepConfirmedSource(t *testing.T) {
	f := isolated(t)
	a := Source{Change: "a", Link: "https://example.invalid/a"}
	b := Source{Change: "b", Link: "https://example.invalid/b"}
	c := Source{Change: "c", Link: "https://example.invalid/c"}
	if f.KeepSource("") != nil {
		t.Fatal("empty home rejected")
	}
	if f.StageSource("", a) != nil || f.KeepSource("") != nil {
		t.Fatal("drop unconfirmed first link")
	}
	if _, err := f.Source(a.Change); err == nil {
		t.Fatal("kept link that was never published")
	}
	if f.StageSource("", a) != nil || f.KeepSource(a.Change) != nil {
		t.Fatal("confirm a")
	}
	if _, err := f.Previous(a.Change); err == nil {
		t.Fatal("invented rollback source")
	}
	path := filepath.Join(f.Home, "sources")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.KeepSource(a.Change) != nil {
		t.Fatal("confirmed list")
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("rewrote a list without extra links")
	}
	if f.StageSource(a.Change, b) != nil {
		t.Fatal("stage b")
	}
	if got, err := f.Previous(b.Change); err != nil || got != a {
		t.Fatal("rollback source disappeared before publication")
	}
	if f.KeepSource(a.Change) != nil {
		t.Fatal("drop unconfirmed b")
	}
	if _, err := f.Source(b.Change); err == nil {
		t.Fatal("kept rejected candidate")
	}
	if got, err := f.Source(a.Change); err != nil || got != a {
		t.Fatal("lost confirmed source")
	}
	if f.StageSource(a.Change, b) != nil || f.KeepSource(b.Change) != nil {
		t.Fatal("publish b")
	}
	if got, err := f.Previous(b.Change); err != nil || got != a {
		t.Fatal("lost rollback source after publication")
	}
	if f.StageSource(b.Change, c) != nil {
		t.Fatal("stage c")
	}
	if got, err := f.Source(a.Change); err != nil || got != a {
		t.Fatal("lost a while c was pending")
	}
	if f.KeepSource(b.Change) != nil {
		t.Fatal("drop unpublished c")
	}
	if _, err := f.Source(c.Change); err == nil {
		t.Fatal("kept pending c")
	}
	if got, err := f.Source(a.Change); err != nil || got != a {
		t.Fatal("lost rollback source while dropping c")
	}
	if f.KeepSource("unknown") == nil {
		t.Fatal("accepted unknown generation")
	}
	if got, err := f.Source(b.Change); err != nil || got != b {
		t.Fatal("changed list on refusal")
	}
	if f.StageSource(b.Change, c) != nil || f.KeepSource(c.Change) != nil {
		t.Fatal("publish c")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var items []Source
	if json.Unmarshal(raw[sha256.Size:], &items) != nil || len(items) != 2 || items[0] != c || items[1] != b {
		t.Fatal("confirmed list was not trimmed to current and rollback")
	}
	raw[0] ^= 1
	if os.WriteFile(path, raw, 0600) != nil || f.KeepSource(c.Change) == nil {
		t.Fatal("trimmed a corrupt file")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(raw) {
		t.Fatal("overwrote corrupt file")
	}
}
