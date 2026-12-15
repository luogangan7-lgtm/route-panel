package standalone

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
)

func TestReadAtStatSize(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "state-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data := bytes.Repeat([]byte("x"), profileLimit)
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	read := func() ([]byte, error) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		return readAtStatSize(f, info.Size())
	}
	allocs := testing.AllocsPerRun(5, func() {
		got, err := read()
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("unchanged file not read exactly", err)
		}
	})
	if allocs != 1 {
		t.Fatalf("expected one data buffer, got %v allocations", allocs)
	}
	for _, delta := range []int64{1, -1} {
		if err := f.Truncate(info.Size() + delta); err != nil {
			t.Fatal(err)
		}
		if got, err := read(); err != errState || got != nil {
			t.Fatalf("accepted size change of %d bytes", delta)
		}
	}
}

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

func TestPendingDeletionRequiresDirectorySync(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	pin := [32]byte{4}
	v := version{Pin: pin, Revision: 1, Current: []byte("first"), LastChange: randomID()}
	if ok, err := save(filepath.Join(dir, "current"), v); !ok || err != nil {
		t.Fatal("save", err)
	}
	if err := mark(f, version{Pin: pin}, v); err != nil {
		t.Fatal(err)
	}
	before, err := SavedStatus(dir, pin)
	if err != nil || before.Status != "readback_required" || len(before.RecoveryID) != 64 {
		t.Fatal("missing recovery fixture")
	}
	// The pathname still works after close. Only the directory sync will fail.
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := clearPending(f); err == nil {
		t.Fatal("unsynced deletion reported success")
	}
	got, err := SavedStatus(dir, pin)
	if err != nil || got.Status != "readback_required" || got.RecoveryID != before.RecoveryID ||
		got.Revision != v.Revision || got.LastChange != v.LastChange {
		t.Fatalf("lost recovery after failed sync: status=%q revision=%d err=%v", got.Status, got.Revision, err)
	}
	if _, err := openManager(t.Context(), dir, dir, coreproc.Source{Binary: "/missing", SHA256: pin}, ""); err != errState {
		t.Fatal("unconfirmed restart")
	}
}

func TestPendingReadbackBindsPublishedSide(t *testing.T) {
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("chmod")
	}
	pin := [32]byte{4}
	before := version{Pin: pin}
	after := version{Pin: pin, Revision: 1, Current: []byte("first"), LastChange: randomID()}
	marker := filepath.Join(dir, "pending")
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var prev string
	for _, want := range []version{before, after} {
		if err := mark(f, before, after); err != nil {
			t.Fatal(err)
		}
		r, err := SavedStatus(dir, pin)
		if err != nil || r.Status != "readback_required" || r.Running || r.Revision != want.Revision || r.LastChange != want.LastChange || len(r.RecoveryID) != 64 || r.RecoveryID == prev {
			t.Fatalf("wrong readback %+v %v", r, err)
		}
		if _, err := openManager(t.Context(), dir, dir, coreproc.Source{Binary: "/missing", SHA256: pin}, ""); err != errState {
			t.Fatal("unconfirmed restart")
		}
		if _, err := SavedStatus(dir, [32]byte{7}); err == nil {
			t.Fatal("wrong core pin")
		}
		if prev != "" {
			if Serve(t.Context(), dir, "", coreproc.Source{Binary: "/missing", SHA256: pin}, prev, nil) != errState {
				t.Fatal("wrong recovery id")
			}
			break
		}
		prev = r.RecoveryID
		if os.Remove(marker) != nil {
			t.Fatal("remove fixture")
		}
		if ok, err := save(filepath.Join(dir, "current"), after); !ok || err != nil {
			t.Fatal("save", err)
		}
	}
	if os.WriteFile(marker, make([]byte, 64), 0600) != nil {
		t.Fatal("marker fixture")
	}
	if _, err := SavedStatus(dir, pin); err == nil {
		t.Fatal("unrelated marker accepted")
	}
}
