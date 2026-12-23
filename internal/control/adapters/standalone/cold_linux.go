package standalone

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
)

// These pins belong to the local release. Neither the profile nor a server
// response can change the executable, select an update or supply a digest.
const (
	assetURL   = "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-armv7-v1.19.35.gz"
	assetSHA   = "d25c93042cbb908e84b48a02eb048fd134954d275b79fbe60d1da726614c8a68"
	imageSHA   = "a1b30e5c4c5fb9107e091ce0b236a99ef41b7d7fb8ae9b9cf0dee7cc81624f73"
	assetSize  = 21064406
	tmpfsMagic = 0x01021994 // linux/magic.h
)

var (
	errAsset   = errors.New("unverified release or unavailable workspace")
	errWaiting = errors.New("release unreachable")
)

type coldRelease struct {
	client       *http.Client
	size         int64
	packed       string
	initialSetup bool
	recoveryID   string
}

// PinnedStatus uses the same release pin as the router's two launch paths.
func PinnedStatus(dir string) (Reply, error) {
	pin, _ := hex.DecodeString(imageSHA)
	return SavedStatus(dir, [32]byte(pin))
}

// ColdStart is opt-in. Ordinary Serve never requests a remote asset.
func ColdStart(ctx context.Context, dir, work string, watch Observe) error {
	return withRelease(ctx, dir, work, watch, false, "")
}

// PrepareInitial starts only an empty, stopped manager for an explicit
// first preview. It must never restore a previously saved forwarding profile.
func PrepareInitial(ctx context.Context, dir, work string, watch Observe) error {
	return withRelease(ctx, dir, work, watch, true, "")
}

// RecoverPinned requires the explicit readback of one interrupted commit.
// The saved side and intent are checked again under both locks in serve.
func RecoverPinned(ctx context.Context, dir, work string, watch Observe, recoveryID string) error {
	r, err := PinnedStatus(dir)
	if err != nil || recoveryID == "" || recoveryID != r.RecoveryID {
		return errState
	}
	return withRelease(ctx, dir, work, watch, r.Revision == 0, recoveryID)
}

func withRelease(ctx context.Context, dir, work string, watch Observe, initial bool, recoveryID string) error {
	if runtime.GOARCH != "arm" || work == "" || dir == work {
		return errState
	}
	pin, _ := hex.DecodeString(imageSHA)
	src := coreproc.Source{Binary: filepath.Join(work, "mihomo-v1.19.35.gz"), SHA256: [32]byte(pin), Gzip: new(coreproc.GzipImage)}
	defer src.Gzip.Close()
	// Reaching the pinned public release must not require a running proxy.
	client := assetClient(&http.Transport{
		DialContext:        (&net.Dialer{Timeout: 12 * time.Second}).DialContext,
		DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10,
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 25 * time.Second,
	})
	defer client.CloseIdleConnections()
	release := coldRelease{client: client, size: assetSize, packed: assetSHA, initialSetup: initial, recoveryID: recoveryID}
	return serve(ctx, dir, work, src, recoveryID, watch, &release)
}

func assetClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, Timeout: 3 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			u := req.URL
			if len(via) != 1 || u.Scheme != "https" || u.Host != "release-assets.githubusercontent.com" || u.User != nil || u.Fragment != "" || u.RawPath != "" ||
				!strings.HasPrefix(u.Path, "/github-production-release-asset/369178935/") || filepath.Clean(u.Path) != u.Path {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// Called with both directory locks held. Only interactive initial setup may
// fetch for an empty installation. It cannot recover an existing revision.
func (r coldRelease) prepare(ctx context.Context, dir, work string, src coreproc.Source) error {
	var fs syscall.Statfs_t
	if syscall.Statfs(work, &fs) != nil || fs.Type != tmpfsMagic {
		return errAsset
	}
	v, id, err := inspect(dir, src.SHA256)
	if err != nil || (v.Revision == 0) != r.initialSetup || id != r.recoveryID {
		return errState
	}
	if !r.initialSetup {
		if _, err := coreconfig.Compile(v.Current, randomID()); err != nil {
			return errState
		}
	}
	if err := r.ensure(ctx, src.Binary); err != nil {
		return err
	}
	check, id, err := inspect(dir, src.SHA256)
	if err != nil || id != r.recoveryID || !v.equal(check) {
		return errState
	}
	return ctx.Err()
}

func (r coldRelease) verifyCache(name string) error {
	cached, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer cached.Close()
	info, err := cached.Stat()
	if err != nil || info.Mode() != 0400 || info.Size() != r.size || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errAsset
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(cached, r.size+1))
	if err != nil || n != r.size || hex.EncodeToString(h.Sum(nil)) != r.packed {
		return errAsset
	}
	return nil
}

const cacheName = "mihomo-v1.19.35.gz"

// RestoreCache copies a previously saved verified image into the tmpfs work
// directory. A missing saved image is not an error; ColdStart can download it.
func RestoreCache(saved, work string) error {
	r := coldRelease{size: assetSize, packed: assetSHA}
	dst := filepath.Join(work, cacheName)
	if r.verifyCache(dst) == nil {
		return nil
	}
	src := filepath.Join(saved, cacheName)
	if err := r.verifyCache(src); err != nil {
		return nil
	}
	if err := os.MkdirAll(work, 0700); err != nil {
		return errAsset
	}
	return copyCache(src, dst)
}

// KeepCache stores the verified tmpfs image when the saved directory has room.
// A full disk leaves boot recovery on the existing download path.
func KeepCache(work, saved string) error {
	r := coldRelease{size: assetSize, packed: assetSHA}
	src := filepath.Join(work, cacheName)
	if err := r.verifyCache(src); err != nil {
		return nil
	}
	if err := os.MkdirAll(saved, 0700); err != nil {
		return errAsset
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(saved, &fs) != nil || int64(fs.Bavail)*int64(fs.Bsize) < r.size+(2<<20) {
		return nil
	}
	return copyCache(src, filepath.Join(saved, cacheName))
}

func copyCache(src, dst string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return errAsset
	}
	defer in.Close()
	tmp := dst + ".new"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errAsset
	}
	_, copyErr := io.Copy(out, in)
	modeErr := out.Chmod(0400)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || modeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return errAsset
	}
	if os.Rename(tmp, dst) != nil {
		_ = os.Remove(tmp)
		return errAsset
	}
	return nil
}

// ForgetCache removes only this release's verified temporary image once the
// software-center manager has shut down and released its workspace.
func ForgetCache(work string) error {
	guard, err := acquire(work)
	if err != nil {
		return err
	}
	defer guard.Close()
	name := filepath.Join(work, cacheName)
	r := coldRelease{size: assetSize, packed: assetSHA}
	err = r.verifyCache(name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errAsset
	}
	return os.Remove(name)
}

func (r coldRelease) ensure(parent context.Context, name string) error {
	ctx, cancel := context.WithTimeout(parent, 12*time.Minute)
	defer cancel()
	err := r.verifyCache(name)
	if err == nil {
		return nil
	}
	if !os.IsNotExist(err) {
		return errAsset
	}
	// A delayed WAN or clock can recover without downloading a full body on
	// each attempt. Never retry publication, a digest mismatch or a local error.
	bodies := 0
	for attempt := 0; attempt < 12 && bodies < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(min(1<<attempt, 60)) * time.Second):
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.fetch(ctx, name, &bodies); err != errWaiting {
			return err
		}
	}
	return errWaiting
}

func (r coldRelease) fetch(ctx context.Context, name string, bodies *int) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return errAsset
	}
	resp, err := r.client.Do(req)
	if err != nil {
		// Never propagate signed redirect URLs.
		return errWaiting
	}
	defer resp.Body.Close()
	if resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
		return errWaiting
	}
	if resp.StatusCode != 200 || resp.ContentLength != r.size || resp.Header.Get("Content-Encoding") != "" {
		return errAsset
	}
	(*bodies)++
	f, err := os.CreateTemp(filepath.Dir(name), ".release-")
	if err != nil {
		return errAsset
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, r.size+1))
	modeErr := f.Chmod(0400)
	if f.Close() != nil || modeErr != nil {
		return errAsset
	}
	var writeErr *os.PathError
	if errors.As(copyErr, &writeErr) {
		return errAsset
	}
	if copyErr != nil || n < r.size {
		return errWaiting
	}
	if n != r.size || hex.EncodeToString(h.Sum(nil)) != r.packed || ctx.Err() != nil {
		return errAsset
	}
	if os.Link(f.Name(), name) != nil {
		return errAsset
	}
	return nil
}
