// Package standalone owns one local instance. It never modifies a system service.
package standalone

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const profileLimit = 256 << 10

var errState = errors.New("unavailable or changed private state")

func privateHome(dir string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsAbs(dir) || real != dir {
		return false
	}
	fi, err := os.Lstat(dir)
	return err == nil && fi.Mode() == os.ModeDir|0700 && fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func acquire(dir string) (*os.File, error) {
	if !privateHome(dir) {
		return nil, errState
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errState
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errState
	}
	return f, nil
}

func readPrivate(name string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Mode() != 0600 && fi.Mode() != 0400 || fi.Size() <= 0 || fi.Size() > limit {
		return nil, errState
	}
	st := fi.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return nil, errState
	}
	return readAtStatSize(f, fi.Size())
}

func readAtStatSize(f *os.File, size int64) ([]byte, error) {
	// One spare byte distinguishes the advertised length from a growing file.
	b := make([]byte, size+1)
	n, err := io.ReadFull(f, b)
	if err != io.ErrUnexpectedEOF || int64(n) != size {
		return nil, errState
	}
	return b[:n], nil
}

type version struct {
	Revision          uint64
	LastChange        string
	Pin               [32]byte
	Current, Previous []byte
}

func (a version) equal(b version) bool {
	return a.Revision == b.Revision && a.LastChange == b.LastChange && a.Pin == b.Pin && bytes.Equal(a.Current, b.Current) && bytes.Equal(a.Previous, b.Previous)
}

func load(name string, pin [32]byte) (version, error) {
	raw, err := readPrivate(name, 3*profileLimit)
	if os.IsNotExist(err) {
		return version{Pin: pin}, nil
	}
	var v version
	if err != nil || len(raw) <= sha256.Size || sha256.Sum256(raw[sha256.Size:]) != [sha256.Size]byte(raw[:sha256.Size]) ||
		json.Unmarshal(raw[sha256.Size:], &v) != nil || v.Revision == 0 || v.Pin != pin || len(v.Current) == 0 || len(v.Current) > profileLimit ||
		len(v.Previous) > profileLimit || (v.Revision == 1) != (len(v.Previous) == 0) {
		return version{}, errState
	}
	if _, err := hex.DecodeString(v.LastChange); err != nil || len(v.LastChange) != 64 {
		return version{}, errState
	}
	return v, nil
}

// Record both possible versions before the rename. The record contains only
// digests, so a crash cannot require guessing which profile was published.
func intent(v version) [32]byte {
	data, _ := json.Marshal(v) // version contains only integers, strings and bytes.
	return sha256.Sum256(data)
}

func mark(dir *os.File, before, after version) error {
	a, b := intent(before), intent(after)
	return writePending(dir, append(a[:], b[:]...), false)
}

func writePending(dir *os.File, data []byte, restoring bool) error {
	name := filepath.Join(dir.Name(), "pending")
	f, err := os.OpenFile(name, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return errState
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); e != nil || err != nil || dir.Sync() != nil {
		if !restoring {
			os.Remove(name)
		}
		return errState
	}
	return nil
}

func inspect(dir string, pin [32]byte) (version, string, error) {
	v, err := load(filepath.Join(dir, "current"), pin)
	if err != nil {
		return version{}, "", errState
	}
	p, err := readPrivate(filepath.Join(dir, "pending"), 64)
	if os.IsNotExist(err) {
		return v, "", nil
	}
	if err != nil || len(p) != 64 {
		return version{}, "", errState
	}
	d := intent(v)
	if !bytes.Equal(d[:], p[:32]) && !bytes.Equal(d[:], p[32:]) {
		return version{}, "", errState
	}
	id := sha256.Sum256(append(p, d[:]...))
	return v, hex.EncodeToString(id[:]), nil
}

// SavedStatus runs with the writer excluded and never opens a controller.
func SavedStatus(dir string, pin [32]byte) (Reply, error) {
	lock, err := acquire(dir)
	if err != nil {
		return Reply{}, err
	}
	defer lock.Close()
	v, id, err := inspect(dir, pin)
	if err != nil {
		return Reply{}, err
	}
	r := (&manager{saved: v}).reply("saved")
	if id != "" {
		r.Status = "readback_required"
		r.RecoveryID = id
	}
	return r, nil
}

// Without the second directory sync a power cut can bring pending back
// after the caller has already received a successful commit or recovery.
func clearPending(dir *os.File) error {
	name := filepath.Join(dir.Name(), "pending")
	data, err := readPrivate(name, 64)
	if err != nil || len(data) != 64 {
		return errState
	}
	if err := os.Remove(name); err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		// Keep the same recovery ID visible even if the second sync fails too.
		return errors.Join(err, writePending(dir, data, true))
	}
	return nil
}

// A failure after rename is ambiguous. Never restart a possibly superseded version.
func save(name string, v version) (published bool, err error) {
	data, err := json.Marshal(v)
	if err != nil {
		return false, errState
	}
	digest := sha256.Sum256(data)
	dir, err := os.Open(filepath.Dir(name))
	if err != nil {
		return false, errState
	}
	defer dir.Close()
	f, err := os.CreateTemp(dir.Name(), ".candidate-")
	if err != nil {
		return false, errState
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(digest[:], data...))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err != nil || cerr != nil {
		return false, errState
	}
	before, err := load(name, v.Pin)
	if err != nil || before.Revision+1 != v.Revision || !bytes.Equal(before.Current, v.Previous) || mark(dir, before, v) != nil {
		return false, errState
	}
	if os.Rename(f.Name(), name) != nil {
		if clearPending(dir) != nil {
			return true, errState
		}
		return false, errState
	}
	got, err := load(name, v.Pin)
	if dir.Sync() != nil || err != nil || !v.equal(got) || clearPending(dir) != nil {
		return true, errState
	}
	return true, nil
}
