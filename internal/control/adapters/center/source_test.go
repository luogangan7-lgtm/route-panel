package center

import (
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
