//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/routernet"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
)

// Ports match the version-1 loopback profile. Nothing in the document can move
// the controller off 127.0.0.1.
const (
	routerMixed      = 28741
	routerController = 28742
)

// networkLifecycle is the seam for a later routernet adapter. A nil value
// fails closed with network_unavailable and does not change routes or boot
// entries. Errors from an implementation are not shown to the browser.
type networkLifecycle interface {
	Apply(context.Context, networkPlan) error
	Cleanup(context.Context) error
	SetBoot(context.Context, bool) error
}

// networkPlan is the only data passed across the seam. It has no URL,
// header, node secret, or nameserver. DNSHost and DNSPort are the safe
// listen endpoint from the saved profile, not an upstream resolver.
type networkPlan struct {
	Revision           uint64
	Confirm            string
	Mixed, Controller  int
	Bind               string
	Redir, Tproxy      int
	AllowLan, Tun, DNS bool
	DNSHost            string
	DNSPort            int
}

var errNetworkUnavailable = errors.New("network_unavailable")

// overcommitMemory reads the kernel memory-accounting mode. "2" is strict
// accounting, which the product cannot start the 32-bit core under on this
// device without a larger memory budget (see ARMv7-GO-FIPS-OVERCOMMIT.md).
var overcommitMemory = func() string {
	b, err := os.ReadFile("/proc/sys/vm/overcommit_memory")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// engineFailureCode separates a strict-memory start failure from other engine
// failures so the page can show the memory-precondition guidance.
func engineFailureCode() string {
	if overcommitMemory() == "2" {
		return "engine_memory"
	}
	return "engine_failed"
}

// writeOvercommit is the one sysctl write needed after a strict-memory start
// failure. It is a variable so tests can observe it without touching /proc.
var writeOvercommit = func() error {
	return os.WriteFile("/proc/sys/vm/overcommit_memory", []byte("1\n"), 0o644)
}

// nvramExec is the injected nvram command runner for the conflict precondition fix.
var nvramExec = func(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := routernet.Exec().Run(ctx, append([]string{"nvram"}, args...))
	return strings.TrimSpace(string(out)), err
}

// fixConflictPrecondition turns off the router features that would conflict with
// the LAN forwarder (AiProtection/QoS/traffic analysis/flow cache) and commits
// the nvram values. Called only by the explicit router_conflict_fix action.
func fixConflictPrecondition() error {
	for _, kv := range []string{"wrs_protect_enable=0", "qos_enable=0", "bwdpi_enable=0", "fc_disable=1"} {
		if _, err := nvramExec("set", kv); err != nil {
			return err
		}
	}
	if v, err := nvramExec("get", "ctf_disable"); err == nil && v == "0" {
		if _, err := nvramExec("set", "ctf_disable=1"); err != nil {
			return err
		}
	}
	if _, err := nvramExec("commit"); err != nil {
		return err
	}
	return nil
}

// fixMemoryPrecondition makes the memory-accounting mode permissive enough for
// the 32-bit core to start. It is called only from the explicit
// router_memory_fix action (the page shows a button after engine_memory).
func fixMemoryPrecondition() error {
	if overcommitMemory() == "1" {
		return nil
	}
	if err := writeOvercommit(); err != nil {
		return err
	}
	if overcommitMemory() != "1" {
		return errors.New("overcommit memory was not applied")
	}
	return nil
}

var errNetworkConflict = errors.New("network_conflict")

type routerDraft struct {
	profile  json.RawMessage
	summary  routerPublic
	source   center.Source
	confirm  string
	expires  int64
	revision uint64
	boot     bool
	checked  bool
	rollback bool
	toV1     bool
}

type routerSourceView struct {
	ID, Type string
	Nodes    int `json:",omitempty"`
}

type routerPoolView struct {
	ID, Type                     string
	Sources                      []string
	Interval, Tolerance, Timeout int `json:",omitempty"`
}

type routerListenView struct {
	AllowLan      bool
	Bind          string
	Redir, Tproxy int
	Tun           bool
}

type routerPublic struct {
	Confirm, Change, Fallback string
	Expires                   int64 `json:",omitempty"`
	Checked, Rollback, HTTP   bool
	Boot, Applied, DNS        bool
	DNSHost                   string `json:",omitempty"`
	DNSPort                   int    `json:",omitempty"`
	Rules                     int
	Sources                   []routerSourceView
	Pools                     []routerPoolView
	Groups, Providers         []string          `json:",omitempty"`
	Listen                    *routerListenView `json:",omitempty"`
}

type routerInput struct {
	AllowInsecureHTTP bool            `json:"allowInsecureHTTP,omitempty"`
	Boot              bool            `json:"boot,omitempty"`
	Sources           json.RawMessage `json:"sources"`
	Pools             json.RawMessage `json:"pools"`
	Groups            json.RawMessage `json:"groups,omitempty"`
	RuleProviders     json.RawMessage `json:"ruleProviders,omitempty"`
	Rules             json.RawMessage `json:"rules,omitempty"`
	Fallback          string          `json:"fallback"`
	Listen            json.RawMessage `json:"listen,omitempty"`
	DNS               json.RawMessage `json:"dns,omitempty"`
}

type routerProfile struct {
	Version           int             `json:"version"`
	Mode              string          `json:"mode"`
	MixedPort         int             `json:"mixedPort"`
	ControllerPort    int             `json:"controllerPort"`
	AllowInsecureHTTP bool            `json:"allowInsecureHTTP,omitempty"`
	Sources           json.RawMessage `json:"sources"`
	Pools             json.RawMessage `json:"pools"`
	Groups            json.RawMessage `json:"groups,omitempty"`
	RuleProviders     json.RawMessage `json:"ruleProviders,omitempty"`
	Rules             json.RawMessage `json:"rules,omitempty"`
	Fallback          string          `json:"fallback"`
	Listen            json.RawMessage `json:"listen,omitempty"`
	DNS               json.RawMessage `json:"dns,omitempty"`
}

func newPanel(ctx context.Context, files center.Files, net networkLifecycle) *panel {
	return &panel{ctx: ctx, files: files, network: net}
}

func (p *panel) holdCore(initial bool) bool {
	if p.launchFn != nil {
		return p.launchFn(initial, "")
	}
	if p.engine != nil {
		if !initial {
			r, err := p.engine(standalone.Request{Action: "resume"})
			if err != nil || !r.Running {
				return false
			}
		}
		if p.done == nil {
			p.done = make(chan error, 1)
			p.cancel = func() {}
		}
		return true
	}
	if p.done != nil {
		return true
	}
	return p.launch(initial, "")
}

func networkCode(err error) string {
	if errors.Is(err, errNetworkConflict) {
		return "network_conflict"
	}
	if errors.Is(err, errNetworkUnavailable) {
		return "network_unavailable"
	}
	return "network_failed"
}

func (p *panel) applyNetwork(plan networkPlan) error {
	if p.network == nil {
		return errNetworkUnavailable
	}
	return p.network.Apply(p.ctx, plan)
}

func (p *panel) cleanupNetwork() string {
	if p.network == nil {
		return "network_unavailable"
	}
	if err := p.network.Cleanup(p.ctx); err != nil {
		return networkCode(err)
	}
	return ""
}

func (p *panel) releaseNetwork(change string) string {
	rec, err := p.files.Router(change)
	if err != nil || rec.Change == "" || !rec.Applied {
		return ""
	}
	if code := p.cleanupNetwork(); code != "" {
		return code
	}
	if p.files.SetRouterApplied(change, false) != nil {
		return "save_failed"
	}
	return ""
}

func (p *panel) releaseIfApplied() string {
	r, err := p.inspect()
	if err != nil {
		return "unknown"
	}
	return p.releaseNetwork(r.LastChange)
}

// settleRecovered trims staged links only after a confirmed read-back; a
// failed or pending read-back leaves the private list untouched.
func (p *panel) settleRecovered() {
	r, err := p.inspect()
	if err != nil || r.Status == "readback_required" {
		return
	}
	_ = p.files.KeepSource(r.LastChange)
}

func (p *panel) attachRouter(change string) string {
	rec, err := p.files.Router(change)
	if change == "" || err != nil || rec.Change == "" {
		return ""
	}
	pub, code := summarize(rec.Profile)
	if code != "" {
		return code
	}
	if code = p.cleanupNetwork(); code != "" {
		return code
	}
	plan := planFrom(pub, 0, rec.Change)
	if current, err := p.inspect(); err == nil {
		plan.Revision = current.Revision
	}
	if err := p.applyNetwork(plan); err != nil {
		_ = p.cleanupNetwork()
		return networkCode(err)
	}
	if rec.Boot {
		if err := p.network.SetBoot(p.ctx, true); err != nil {
			_ = p.cleanupNetwork()
			return networkCode(err)
		}
	}
	if p.files.SetRouterApplied(rec.Change, true) != nil {
		_ = p.cleanupNetwork()
		return "save_failed"
	}
	return ""
}

func routerRevision(action string, routerDraft bool) bool {
	switch action {
	case "router_preview", "router_apply", "router_cancel", "router_rollback", "router_start", "router_stop",
		"router_source_add", "router_source_remove", "router_memory_fix", "router_conflict_fix":
		return true
	case "apply", "rollback", "cancel", "start", "stop":
		return routerDraft
	default:
		return false
	}
}

// failAttach stops this attempt without the revision and running checks in
// execute(stop). A switch that already left a confirmed generation is put
// back when that rollback and its network apply both succeed. The returned
// category is the original failure, never applied or started.
func (p *panel) failAttach(prev standalone.Reply, change, code string) string {
	if code != "network_unavailable" && p.restorePrevious(prev, change) {
		return code
	}
	p.reclaim(change)
	return code
}

func (p *panel) stopCore() {
	if p.engine != nil || p.done != nil {
		_, _ = p.manager(standalone.Request{Action: "stop"})
	}
	if p.cancel != nil {
		p.cancel()
	}
	if p.engine == nil && p.done != nil {
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
		}
	}
	p.done = nil
}

func (p *panel) reclaim(change string) {
	p.stopCore()
	_ = p.cleanupNetwork()
	if change != "" {
		_ = p.files.SetRouterApplied(change, false)
	}
}

func (p *panel) restorePrevious(prev standalone.Reply, failed string) bool {
	if p.restoring || prev.Revision == 0 || prev.LastChange == "" || prev.LastChange == failed {
		return false
	}
	p.restoring = true
	defer func() { p.restoring = false }()
	_ = p.cleanupNetwork()
	if rec, err := p.files.Router(prev.LastChange); err == nil && rec.Change != "" {
		return p.restoreRouter(failed, rec)
	}
	return p.restoreSource(prev, failed)
}

func (p *panel) rollbackEngine() (standalone.Reply, bool) {
	preview, err := p.manager(standalone.Request{Action: "rollback"})
	if err != nil || preview.Status != "preview" || preview.Preview == nil || preview.Preview.Confirm == "" || preview.Preview.Expires <= time.Now().UnixMilli() {
		return standalone.Reply{}, false
	}
	applied, err := p.manager(standalone.Request{Action: "rollback", Confirm: preview.Preview.Confirm})
	if err != nil || applied.Status != "applied" || !applied.Running || applied.LastChange != preview.Preview.Confirm {
		return standalone.Reply{}, false
	}
	return applied, true
}

func (p *panel) restoreRouter(failed string, prior center.RouterRecord) bool {
	applied, ok := p.rollbackEngine()
	if !ok {
		return false
	}
	next := center.RouterRecord{Change: applied.LastChange, Boot: prior.Boot, Profile: append(json.RawMessage(nil), prior.Profile...)}
	if p.files.StageRouter(failed, next) != nil {
		return false
	}
	marker := center.Source{Change: applied.LastChange, Local: true, Protocol: "router"}
	if src, err := p.files.Source(prior.Change); err == nil {
		marker.Count = src.Count
	}
	if p.files.StageSource(failed, marker) != nil {
		return false
	}
	if p.attachRouter(applied.LastChange) != "" {
		return false
	}
	_ = p.files.KeepSource(applied.LastChange)
	return true
}

func (p *panel) restoreSource(prev standalone.Reply, failed string) bool {
	src, err := p.files.Source(prev.LastChange)
	if err != nil || src.Change == "" || src.Protocol == "router" {
		return false
	}
	applied, ok := p.rollbackEngine()
	if !ok {
		return false
	}
	src.Change = applied.LastChange
	if p.files.StageSource(failed, src) != nil {
		return false
	}
	if p.cleanupNetwork() != "" {
		return false
	}
	_ = p.files.SetRouterApplied(failed, false)
	_ = p.files.KeepSource(applied.LastChange)
	return true
}

func (p *panel) decorate(v *panelView, change string) {
	if p.router != nil {
		if time.Now().UnixMilli() >= p.router.expires {
			p.router = nil
			if v.Code == "preview" {
				v.Code = "expired"
			}
		} else {
			pub := p.router.summary
			pub.Confirm, pub.Expires = p.router.confirm, p.router.expires
			pub.Checked, pub.Rollback = p.router.checked, p.router.rollback
			pub.Boot = p.router.boot
			v.Router = &pub
			if v.Preview == nil {
				v.Preview = &pendingView{Confirm: pub.Confirm, Expires: pub.Expires, Checked: pub.Checked, Rollback: pub.Rollback}
			}
			return
		}
	}
	rec, err := p.files.Router(change)
	if err != nil || rec.Change == "" {
		return
	}
	pub, code := summarize(rec.Profile)
	if code != "" {
		return
	}
	pub.Boot, pub.Applied, pub.Change = rec.Boot, rec.Applied, rec.Change
	v.Router = &pub
}

func (p *panel) routerCommand(c panelCommand, prev standalone.Reply) string {
	switch c.Action {
	case "router_cancel", "cancel":
		return p.routerCancel(c.Confirm)
	case "router_preview":
		return p.routerPreview(c, prev)
	case "router_source_add":
		return p.routerSourceAdd(c, prev)
	case "router_source_remove":
		return p.routerSourceRemove(c, prev)
	case "router_rollback", "rollback":
		return p.routerRollback(prev)
	case "router_apply", "apply":
		return p.routerApply(c, prev)
	default:
		return "conflict"
	}
}

func (p *panel) routerCancel(confirm string) string {
	if p.router == nil || confirm != p.router.confirm || time.Now().UnixMilli() >= p.router.expires {
		return "expired"
	}
	p.router = nil
	return "canceled"
}

func (p *panel) routerPreview(c panelCommand, prev standalone.Reply) string {
	p.router = nil
	p.draft = nil
	if prev.Revision > 0 && !prev.Running {
		return "start_first"
	}
	profile, summary, boot, code := prepareRouter(c.Data, c.AllowHTTP)
	if code != "" {
		return code
	}
	if !p.holdCore(true) {
		return engineFailureCode()
	}
	r, err := p.manager(standalone.Request{Action: "preview", Profile: profile})
	if err != nil {
		return "unknown"
	}
	switch r.Status {
	case "no_change":
		return "unchanged"
	case "invalid_profile":
		return "router_rejected"
	case "preview":
		if r.Preview == nil || r.Preview.Confirm == "" || r.Preview.Expires <= time.Now().UnixMilli() {
			return "expired"
		}
	default:
		return "check_failed"
	}
	p.router = &routerDraft{
		profile: profile, summary: summary, confirm: r.Preview.Confirm, expires: r.Preview.Expires,
		revision: prev.Revision, boot: boot, checked: true,
	}
	return "preview"
}

// routerSourceAdd appends one HTTP source to the confirmed router profile and
// starts the usual preview/confirm flow without asking the page to rebuild the
// whole document (URLs are never sent back to the page).
func (p *panel) routerSourceAdd(c panelCommand, prev standalone.Reply) string {
	rec, err := p.files.Router(prev.LastChange)
	if err != nil || rec.Change == "" {
		return "conflict"
	}
	var prof routerProfile
	if json.Unmarshal(rec.Profile, &prof) != nil {
		return "unknown"
	}
	var sources []json.RawMessage
	if json.Unmarshal(prof.Sources, &sources) != nil {
		return "router_rejected"
	}
	if len(sources) >= 64 || c.SourceID == "" || c.SourceURL == "" || c.SourceInterval < 300 || c.SourceInterval > 86400 {
		return "router_source"
	}
	for _, raw := range sources {
		var id struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &id) == nil && id.ID == c.SourceID {
			return "router_source"
		}
	}
	src, err := json.Marshal(struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		URL      string `json:"url"`
		Interval int    `json:"interval"`
	}{c.SourceID, "http", c.SourceURL, c.SourceInterval})
	if err != nil {
		return "unknown"
	}
	sources = append(sources, src)
	merged, err := json.Marshal(sources)
	if err != nil {
		return "unknown"
	}
	prof.Sources = merged
	if len(c.SourcePools) != 0 {
		pools, code := routerSourcePools(prof.Pools, c.SourceID, c.SourcePools)
		if code != "" {
			return code
		}
		prof.Pools = pools
	}
	return p.routerSourcePreview(prof, rec.Boot, c.AllowHTTP, prev)
}

// routerSourceRemove removes one source from the confirmed router profile and
// from every pool that names it. A pool that would become empty keeps the
// removal from happening (router_pool).
func (p *panel) routerSourceRemove(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" {
		return "router_source"
	}
	rec, err := p.files.Router(prev.LastChange)
	if err != nil || rec.Change == "" {
		return "conflict"
	}
	var prof routerProfile
	if json.Unmarshal(rec.Profile, &prof) != nil {
		return "unknown"
	}
	var sources []json.RawMessage
	if json.Unmarshal(prof.Sources, &sources) != nil {
		return "router_rejected"
	}
	kept := make([]json.RawMessage, 0, len(sources))
	removed := false
	for _, raw := range sources {
		var id struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &id) == nil && id.ID == c.SourceID {
			removed = true
			continue
		}
		kept = append(kept, raw)
	}
	if !removed {
		return "router_source"
	}
	if len(kept) == 0 {
		return p.routerSourceClear(c, prev)
	}
	merged, err := json.Marshal(kept)
	if err != nil {
		return "unknown"
	}
	prof.Sources = merged
	remaining := make([]string, 0, len(kept))
	for _, raw := range kept {
		var id struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &id) == nil && id.ID != "" {
			remaining = append(remaining, id.ID)
		}
	}
	pools, code := routerDropSource(prof.Pools, c.SourceID, remaining)
	if code != "" {
		return code
	}
	prof.Pools = pools
	return p.routerSourcePreview(prof, rec.Boot, false, prev)
}

// routerSourceClear removes the last subscription, stops the core, releases
// router networking and clears the saved profile so the panel returns to the
// clean "add subscription" state instead of trapping the last source forever.
func (p *panel) routerSourceClear(c panelCommand, prev standalone.Reply) string {
	if code := p.execute(panelCommand{Action: "router_stop", Revision: c.Revision}); code != "stopped" {
		return code
	}
	p.draft, p.router = nil, nil
	if err := p.files.ClearRouter(prev.LastChange); err != nil {
		return "save_failed"
	}
	return "cleared"
}

// routerSourcePools appends source to the named pools (and only them).
func routerSourcePools(raw json.RawMessage, source string, want []string) (json.RawMessage, string) {
	var pools []map[string]json.RawMessage
	if json.Unmarshal(raw, &pools) != nil {
		return nil, "router_pool"
	}
	found := make(map[string]bool, len(want))
	for i := range pools {
		var id string
		if json.Unmarshal(pools[i]["id"], &id) != nil {
			continue
		}
		for _, w := range want {
			if w != id {
				continue
			}
			found[w] = true
			var members []string
			if json.Unmarshal(pools[i]["sources"], &members) != nil {
				return nil, "router_pool"
			}
			have := false
			for _, m := range members {
				if m == source {
					have = true
				}
			}
			if !have {
				members = append(members, source)
			}
			b, err := json.Marshal(members)
			if err != nil {
				return nil, "router_pool"
			}
			pools[i]["sources"] = b
		}
	}
	for _, w := range want {
		if !found[w] {
			return nil, "router_pool"
		}
	}
	out, err := json.Marshal(pools)
	if err != nil {
		return nil, "router_pool"
	}
	return out, ""
}

// routerDropSource removes source from every pool; a pool that would become
// empty is refilled with the remaining sources so removing a subscription
// never leaves an unusable pool or traps the user with router_pool.
func routerDropSource(raw json.RawMessage, source string, remaining []string) (json.RawMessage, string) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, ""
	}
	var pools []map[string]json.RawMessage
	if json.Unmarshal(raw, &pools) != nil {
		return nil, "router_pool"
	}
	for i := range pools {
		var members []string
		if json.Unmarshal(pools[i]["sources"], &members) != nil {
			continue
		}
		out := make([]string, 0, len(members))
		for _, m := range members {
			if m != source {
				out = append(out, m)
			}
		}
		if len(out) == 0 && len(members) != 0 {
			if len(remaining) == 0 {
				return nil, "router_pool"
			}
			out = append(out, remaining...)
		}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, "router_pool"
		}
		pools[i]["sources"] = b
	}
	out, err := json.Marshal(pools)
	if err != nil {
		return nil, "router_pool"
	}
	return out, ""
}

// routerSourcePreview rebuilds the document from the saved profile (adding only
// the requested source change) and enters the normal preview/confirm flow.
func (p *panel) routerSourcePreview(prof routerProfile, boot, allowHTTP bool, prev standalone.Reply) string {
	in := routerInput{
		AllowInsecureHTTP: prof.AllowInsecureHTTP || allowHTTP,
		Boot:              boot,
		Sources:           prof.Sources,
		Pools:             prof.Pools,
		Groups:            prof.Groups,
		RuleProviders:     prof.RuleProviders,
		Rules:             prof.Rules,
		Fallback:          prof.Fallback,
		Listen:            prof.Listen,
		DNS:               prof.DNS,
	}
	data, err := json.Marshal(in)
	if err != nil {
		return "unknown"
	}
	return p.routerPreview(panelCommand{Action: "router_preview", Data: data, AllowHTTP: in.AllowInsecureHTTP}, prev)
}
func (p *panel) routerRollback(prev standalone.Reply) string {
	p.router = nil
	p.draft = nil
	if !prev.Running || !prev.Rollback {
		return "conflict"
	}
	if !p.holdCore(true) {
		return engineFailureCode()
	}
	r, err := p.manager(standalone.Request{Action: "rollback"})
	if err != nil || r.Status != "preview" || r.Preview == nil || r.Preview.Confirm == "" || r.Preview.Expires <= time.Now().UnixMilli() {
		return "check_failed"
	}
	d := &routerDraft{confirm: r.Preview.Confirm, expires: r.Preview.Expires, revision: prev.Revision, checked: true, rollback: true}
	if prior, err := p.files.RouterPrevious(prev.LastChange); err == nil {
		pub, code := summarize(prior.Profile)
		if code != "" {
			return code
		}
		d.profile, d.summary, d.boot = prior.Profile, pub, prior.Boot
	} else {
		src, err := p.files.Previous(prev.LastChange)
		if err != nil || src.Protocol == "router" || r.Preview.Direct {
			return "check_failed"
		}
		d.toV1, d.source = true, src
	}
	p.router = d
	return "preview"
}

func (p *panel) routerApply(c panelCommand, prev standalone.Reply) string {
	d := p.router
	if d == nil || !d.checked || c.Confirm != d.confirm || c.Revision != d.revision || time.Now().UnixMilli() >= d.expires {
		return "expired"
	}
	if prev.Revision != d.revision {
		return "conflict"
	}
	p.router = nil
	if d.toV1 {
		return p.finishV1(c, prev, d)
	}
	rec := center.RouterRecord{Change: d.confirm, Boot: d.boot, Profile: append(json.RawMessage(nil), d.profile...)}
	marker := center.Source{Change: d.confirm, Local: true, Protocol: "router", Count: len(d.summary.Sources)}
	base := prev.LastChange
	sourceBase := prev.LastChange
	if prev.Revision == 0 {
		base, sourceBase = "", ""
	} else if !d.rollback {
		if _, err := p.files.Router(base); err != nil {
			base = ""
		}
	}
	if p.files.StageRouter(base, rec) != nil || p.files.StageSource(sourceBase, marker) != nil {
		return "save_failed"
	}
	if time.Now().UnixMilli() >= d.expires {
		_ = p.files.KeepSource(sourceBase)
		return "expired"
	}
	req := standalone.Request{Action: "apply", Profile: d.profile, Confirm: c.Confirm}
	if d.rollback {
		req = standalone.Request{Action: "rollback", Confirm: c.Confirm}
	}
	return p.finishEngine(req, prev, c.Confirm)
}

func (p *panel) finishV1(c panelCommand, prev standalone.Reply, d *routerDraft) string {
	src := d.source
	src.Change = d.confirm
	if p.files.StageSource(prev.LastChange, src) != nil {
		return "save_failed"
	}
	code := p.finishEngine(standalone.Request{Action: "rollback", Confirm: c.Confirm}, prev, c.Confirm)
	if code != "applied" {
		if code == "conflict" || code == "restored" {
			_ = p.files.KeepSource(prev.LastChange)
		}
		return code
	}
	if clean := p.cleanupNetwork(); clean != "" {
		p.reclaim(prev.LastChange)
		return clean
	}
	_ = p.files.SetRouterApplied(prev.LastChange, false)
	_ = p.files.KeepSource(d.confirm)
	return "applied"
}

func (p *panel) finishEngine(req standalone.Request, prev standalone.Reply, confirm string) string {
	r, err := p.manager(req)
	if err != nil {
		return "unknown"
	}
	switch r.Status {
	case "conflict":
		_ = p.files.KeepSource(prev.LastChange)
		return "conflict"
	case "restored":
		_ = p.files.KeepSource(prev.LastChange)
		return "restored"
	}
	if r.Status != "applied" || r.Revision != prev.Revision+1 || r.LastChange != confirm || !r.Running {
		return "unknown"
	}
	if code := p.attachRouter(r.LastChange); code != "" {
		return p.failAttach(prev, r.LastChange, code)
	}
	_ = p.files.KeepSource(r.LastChange)
	return "applied"
}

func prepareRouter(raw []byte, allowHTTP bool) (json.RawMessage, routerPublic, bool, string) {
	if len(raw) == 0 || len(raw) > 256<<10 {
		return nil, routerPublic{}, false, "router_rejected"
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var in routerInput
	if dec.Decode(&in) != nil || dec.More() {
		return nil, routerPublic{}, false, "router_rejected"
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, routerPublic{}, false, "router_rejected"
	}
	if code := httpGate(in, allowHTTP); code != "" {
		return nil, routerPublic{}, false, code
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(routerProfile{
		Version: 2, Mode: "router", MixedPort: routerMixed, ControllerPort: routerController,
		AllowInsecureHTTP: in.AllowInsecureHTTP, Sources: in.Sources, Pools: in.Pools,
		Groups: in.Groups, RuleProviders: in.RuleProviders, Rules: in.Rules,
		Fallback: in.Fallback, Listen: in.Listen, DNS: in.DNS,
	}) != nil {
		return nil, routerPublic{}, false, "router_rejected"
	}
	profile := bytes.TrimRight(buf.Bytes(), "\n")
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, routerPublic{}, false, "router_rejected"
	}
	if _, err := coreconfig.Compile(profile, hex.EncodeToString(key[:])); err != nil {
		return nil, routerPublic{}, false, routerCode(err)
	}
	pub, code := summarize(profile)
	if code != "" {
		return nil, routerPublic{}, false, code
	}
	pub.Boot = in.Boot
	return profile, pub, in.Boot, ""
}

func httpGate(in routerInput, allowHTTP bool) string {
	plain := jsonHasHTTP(in.Sources) || jsonHasHTTP(in.RuleProviders)
	if in.AllowInsecureHTTP != allowHTTP || plain && !allowHTTP {
		return "http_denied"
	}
	return ""
}

func jsonHasHTTP(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var items []struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		if strings.HasPrefix(strings.ToLower(item.URL), "http://") {
			return true
		}
	}
	return false
}

func routerCode(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "://") || strings.ContainsAny(msg, "\r\n") {
		return "router_rejected"
	}
	switch {
	case strings.HasPrefix(msg, "invalid source"):
		return "router_source"
	case strings.HasPrefix(msg, "invalid node"):
		return "router_node"
	case strings.HasPrefix(msg, "invalid pool"), strings.HasPrefix(msg, "invalid membership"):
		return "router_pool"
	case strings.HasPrefix(msg, "invalid group"):
		return "router_group"
	case strings.HasPrefix(msg, "invalid rule provider"):
		return "router_provider"
	case strings.HasPrefix(msg, "invalid rule"):
		return "router_rule"
	case strings.HasPrefix(msg, "invalid fallback"):
		return "router_fallback"
	case strings.HasPrefix(msg, "invalid dns"):
		return "router_dns"
	case strings.HasPrefix(msg, "invalid listener"):
		return "router_listen"
	default:
		return "router_rejected"
	}
}

func summarize(profile []byte) (routerPublic, string) {
	var doc struct {
		AllowInsecureHTTP bool `json:"allowInsecureHTTP"`
		Sources           []struct {
			ID    string            `json:"id"`
			Type  string            `json:"type"`
			Nodes []json.RawMessage `json:"nodes"`
		} `json:"sources"`
		Groups []struct {
			ID string `json:"id"`
		} `json:"groups"`
		RuleProviders []struct {
			ID string `json:"id"`
		} `json:"ruleProviders"`
		Rules    []json.RawMessage `json:"rules"`
		Fallback string            `json:"fallback"`
		Listen   *struct {
			AllowLan    bool   `json:"allowLan"`
			BindAddress string `json:"bindAddress"`
			RedirPort   int    `json:"redirPort"`
			TproxyPort  int    `json:"tproxyPort"`
			Tun         bool   `json:"tun"`
		} `json:"listen"`
		DNS *struct {
			Enable bool            `json:"enable"`
			Listen json.RawMessage `json:"listen"`
		} `json:"dns"`
	}
	if json.Unmarshal(profile, &doc) != nil || doc.Fallback == "" || len(doc.Sources) == 0 {
		return routerPublic{}, "router_rejected"
	}
	var pools []struct {
		ID        string   `json:"id"`
		Type      string   `json:"type"`
		Sources   []string `json:"sources"`
		Interval  int      `json:"interval"`
		Tolerance int      `json:"tolerance"`
		Timeout   int      `json:"timeout"`
	}
	var envelope struct {
		Pools json.RawMessage `json:"pools"`
	}
	if json.Unmarshal(profile, &envelope) != nil || json.Unmarshal(envelope.Pools, &pools) != nil || len(pools) == 0 {
		return routerPublic{}, "router_rejected"
	}
	pub := routerPublic{Fallback: doc.Fallback, HTTP: doc.AllowInsecureHTTP, Rules: len(doc.Rules)}
	for _, src := range doc.Sources {
		if src.ID == "" || src.Type == "" {
			return routerPublic{}, "router_rejected"
		}
		pub.Sources = append(pub.Sources, routerSourceView{ID: src.ID, Type: src.Type, Nodes: len(src.Nodes)})
	}
	for _, pool := range pools {
		pub.Pools = append(pub.Pools, routerPoolView{
			ID: pool.ID, Type: pool.Type, Sources: pool.Sources,
			Interval: pool.Interval, Tolerance: pool.Tolerance, Timeout: pool.Timeout,
		})
	}
	for _, group := range doc.Groups {
		pub.Groups = append(pub.Groups, group.ID)
	}
	for _, provider := range doc.RuleProviders {
		pub.Providers = append(pub.Providers, provider.ID)
	}
	if doc.Listen != nil {
		pub.Listen = &routerListenView{
			AllowLan: doc.Listen.AllowLan, Bind: doc.Listen.BindAddress,
			Redir: doc.Listen.RedirPort, Tproxy: doc.Listen.TproxyPort, Tun: doc.Listen.Tun,
		}
	}
	if doc.DNS != nil {
		if doc.DNS.Enable {
			host, port, ok := dnsEndpoint(doc.DNS.Listen)
			if !ok {
				return routerPublic{}, "router_rejected"
			}
			pub.DNS, pub.DNSHost, pub.DNSPort = true, host, port
		} else if len(bytes.TrimSpace(doc.DNS.Listen)) != 0 && string(doc.DNS.Listen) != "null" {
			return routerPublic{}, "router_rejected"
		}
	}
	return pub, ""
}

func planFrom(pub routerPublic, rev uint64, confirm string) networkPlan {
	plan := networkPlan{Revision: rev, Confirm: confirm, Mixed: routerMixed, Controller: routerController, DNS: pub.DNS, Bind: "127.0.0.1"}
	plan.DNSHost, plan.DNSPort = pub.DNSHost, pub.DNSPort
	if pub.Listen != nil {
		plan.AllowLan, plan.Bind = pub.Listen.AllowLan, pub.Listen.Bind
		plan.Redir, plan.Tproxy, plan.Tun = pub.Listen.Redir, pub.Listen.Tproxy, pub.Listen.Tun
	}
	return plan
}
