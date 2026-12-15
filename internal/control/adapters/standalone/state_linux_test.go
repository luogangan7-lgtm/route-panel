package standalone

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateState(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pin := [32]byte{4}
	file := filepath.Join(dir, "current")
	empty, err := load(file, pin)
	if err != nil || empty.Revision != 0 {
		t.Fatal("fresh state")
	}
	first := version{Revision: 1, Pin: pin, LastChange: randomID(), Current: []byte("first")}
	next := version{Revision: 2, Pin: pin, LastChange: randomID(), Current: []byte("second"), Previous: first.Current}
	for _, want := range []version{first, next} {
		if committed, err := save(file, want); err != nil || !committed {
			t.Fatal("commit", err)
		}
		if got, err := load(file, pin); err != nil || !want.equal(got) {
			t.Fatal("readback", err)
		}
		if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0600 {
			t.Fatal("private mode")
		}
	}
	if _, err := load(file, [32]byte{5}); err == nil {
		t.Fatal("changed core pin accepted")
	}
	if _, err := readPrivate(file, 3); err == nil {
		t.Fatal("limit ignored")
	}
	link := filepath.Join(dir, "alias")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readPrivate(link, 1<<20); err == nil {
		t.Fatal("linked input accepted")
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(file, pin); err == nil {
		t.Fatal("nonprivate state accepted")
	}
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(raw, []byte("c2Vjb25k"), []byte("c2Vjb25l"), 1)
	if bytes.Equal(raw, bad) || os.WriteFile(file, bad, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err := load(file, pin); err == nil {
		t.Fatal("altered generation accepted")
	}
	if _, err := load(dir, pin); err == nil {
		t.Fatal("directory accepted")
	}
	if published, err := save(dir, next); published || err == nil {
		t.Fatal("failed publication")
	}
}

func TestExclusiveHome(t *testing.T) {
	dir := t.TempDir()
	if os.Chmod(dir, 0755) != nil {
		t.Fatal("chmod")
	}
	if _, err := acquire(dir); err == nil {
		t.Fatal("shared directory")
	}
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("chmod")
	}
	f, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquire(dir); err == nil {
		t.Fatal("simultaneous managers")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f, err = acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
