//go:build routepanel_center && !routepanel_trial

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/routernet"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
)

// Ports match the version-1 loopback profile. Nothing in the document can move
// the controller off 127.0.0.1.
const (
	routerMixed      = 28741
	routerController = 28742
)

// firewallRestoreBudget bounds Restore after a firewall reload so a hung
// adapter cannot stall the single-threaded listener. Tests may shorten it.
var firewallRestoreBudget = 35 * time.Second

var routerShareScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// networkLifecycle is the seam for a later routernet adapter. A nil value
// fails closed with network_unavailable and does not change routes or boot
// entries. Errors from an implementation are not shown to the browser.
type networkLifecycle interface {
	Apply(context.Context, networkPlan) error
	Cleanup(context.Context) error
	SetBoot(context.Context, bool) error
	Restore(context.Context, networkPlan) error
	Wired(context.Context) bool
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
	profile       json.RawMessage
	summary       routerPublic
	source        center.Source
	confirm       string
	expires       int64
	revision      uint64
	boot          bool
	checked       bool
	rollback      bool
	toV1          bool
	suggestedName string
}

type routerSourceView struct {
	ID, Type  string
	Label     string `json:",omitempty"`
	UserNamed bool   `json:",omitempty"`
	Nodes     int    `json:",omitempty"`
}

var sourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// autoSourceName derives a stable private source ID and a sanitized display
// label from the subscription's Content-Disposition or hostname. The ID never
// contains the raw name or address, so database and config files cannot leak
// credentials even when a provider puts them in a header.
func autoSourceName(header, address string) (string, string) {
	label := provider.SuggestedName(header, address)
	if label == "" {
		return "", ""
	}
	sum := sha256.Sum256([]byte(label + "\x00" + address))
	return "sub-" + hex.EncodeToString(sum[:4]), label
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
	Boot, Applied, DNS, Wired bool
	DNSHost                   string `json:",omitempty"`
	DNSPort                   int    `json:",omitempty"`
	DNSEnhancedMode           string `json:",omitempty"`
	DNSEncrypted              bool   `json:",omitempty"`
	DNSRespectRules           bool   `json:",omitempty"`
	PrivacyGuard              bool   `json:",omitempty"`
	SuggestedName             string `json:",omitempty"`
	Rules                     int
	Sources                   []routerSourceView
	Pools                     []routerPoolView
	Groups, Providers         []string          `json:",omitempty"`
	Listen                    *routerListenView `json:",omitempty"`
	NodeGroups                []routerNodeGroup `json:",omitempty"`
	RuleSets                  []routerRuleView  `json:",omitempty"`
	ActiveNodeGroup           *routerNodeGroup  `json:",omitempty"`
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
	PrivacyGuard      bool            `json:"privacyGuard,omitempty"`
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
	PrivacyGuard      bool            `json:"privacyGuard,omitempty"`
}

func newPanel(ctx context.Context, files center.Files, net networkLifecycle) *panel {
	return &panel{ctx: ctx, files: files, network: net}
}

// restoreEngineCache copies the saved kernel image into tmpfs. Manual start
// does not go through boot restore, and a reboot clears /tmp.
var restoreEngineCache = func(saved, work string) {
	_ = standalone.RestoreCache(saved, work)
}

func (p *panel) holdCore(initial bool) bool {
	if p.engine == nil {
		restoreEngineCache(filepath.Join(p.files.Home, "engine"), p.work())
	}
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
	if p.network != nil {
		if err := p.network.SetBoot(p.ctx, false); err != nil {
			return networkCode(err)
		}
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

func (p *panel) needsResume() bool {
	r, err := p.inspect()
	if err != nil || r.Revision == 0 || r.Running || r.LastChange == "" {
		return false
	}
	rec, err := p.files.Router(r.LastChange)
	return err == nil && rec.Applied
}

// resumeRouter starts a generation that was still applied when the router
// stopped. A user stop clears that bit, so reboot leaves the service stopped.
func (p *panel) resumeRouter() string {
	if !p.needsResume() {
		return ""
	}
	if p.engine == nil {
		_ = standalone.RestoreCache(filepath.Join(p.files.Home, "engine"), p.work())
	}
	if overcommitMemory() == "2" {
		if err := fixMemoryPrecondition(); err != nil {
			return "precondition_failed"
		}
	}
	r, err := p.inspect()
	if err != nil {
		return "unknown"
	}
	code := p.execute(panelCommand{Action: "router_start", Revision: r.Revision})
	if code == "network_conflict" {
		if err := fixConflictPrecondition(); err != nil {
			return "precondition_failed"
		}
		r, err = p.inspect()
		if err != nil {
			return "unknown"
		}
		code = p.execute(panelCommand{Action: "router_start", Revision: r.Revision})
	}
	return code
}

// restoreFirewall reinstalls takeover rules when a firewall reload removed them
// and the current generation is still applied and running. A stopped service stays stopped.
func (p *panel) restoreFirewall() string {
	r, err := p.inspect()
	if err != nil || !r.Running || r.LastChange == "" {
		return "idle"
	}
	rec, err := p.files.Router(r.LastChange)
	if err != nil || rec.Change == "" || !rec.Applied {
		return "idle"
	}
	if p.network == nil {
		return "network_unavailable"
	}
	pub, code := summarize(rec.Profile)
	if code != "" {
		return code
	}
	ctx, cancel := context.WithTimeout(p.ctx, firewallRestoreBudget)
	defer cancel()
	if err := p.network.Restore(ctx, planFrom(pub, r.Revision, rec.Change)); err != nil {
		return networkCode(err)
	}
	return "restored"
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
	// A running router generation resumes after reboot. The document boot flag
	// stays in the saved profile; the hook follows the applied service.
	if err := p.network.SetBoot(p.ctx, true); err != nil {
		_ = p.cleanupNetwork()
		return networkCode(err)
	}
	if p.engine == nil {
		_ = standalone.KeepCache(p.work(), filepath.Join(p.files.Home, "engine"))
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
		"router_source_add", "router_share_add", "router_source_remove", "router_source_rename", "router_source_update_url", "router_pool_set", "router_rule_add", "router_rule_chain", "router_auto_enable", "router_use_source", "router_use_group", "router_privacy_harden", "router_memory_fix", "router_conflict_fix":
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

func (p *panel) dropBoot() {
	if p.network != nil {
		_ = p.network.SetBoot(p.ctx, false)
	}
}

func (p *panel) reclaim(change string) {
	p.stopCore()
	_ = p.cleanupNetwork()
	if change != "" {
		_ = p.files.SetRouterApplied(change, false)
	}
	p.dropBoot()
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
	p.dropBoot()
	_ = p.files.KeepSource(applied.LastChange)
	return true
}

const wiredProbeBudget = 2 * time.Second

// probeWired bounds the status-path Wired check. A slow iptables or ip
// probe must not hold the software-center broker; timeout keeps Wired false.
func (p *panel) probeWired() bool {
	if p.network == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(p.ctx, wiredProbeBudget)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- p.network.Wired(ctx) }()
	select {
	case ok := <-done:
		return ok
	case <-ctx.Done():
		return false
	}
}

func (p *panel) decorate(v *panelView, change string) {
	rec, err := p.files.Router(change)
	if err == nil && rec.Change != "" {
		// A preview document does not carry the saved generation's applied/wired
		// state. Keep it on the view so the preview page never reports the saved
		// service as "stopped after reboot" or "not wired".
		v.SavedBoot, v.SavedApplied = rec.Boot, rec.Applied
		if rec.Applied && p.network != nil {
			v.SavedWired = p.probeWired()
		}
	}
	if p.router != nil {
		if time.Now().UnixMilli() >= p.router.expires {
			p.router = nil
			if v.Code == "preview" {
				v.Code = "expired"
			}
		} else {
			pub := p.router.summary
			pub.SuggestedName = p.router.suggestedName
			pub.Confirm, pub.Expires = p.router.confirm, p.router.expires
			pub.Checked, pub.Rollback = p.router.checked, p.router.rollback
			pub.Boot = p.router.boot
			v.Router = &pub
			if v.Preview == nil {
				v.Preview = &pendingView{Confirm: pub.Confirm, Expires: pub.Expires, Checked: pub.Checked, Rollback: pub.Rollback, SuggestedName: pub.SuggestedName}
			} else {
				v.Preview.SuggestedName = pub.SuggestedName
			}
			return
		}
	}
	if err != nil || rec.Change == "" {
		return
	}
	pub, code := summarize(rec.Profile)
	if code != "" {
		return
	}
	pub.Boot, pub.Applied, pub.Change = rec.Boot, rec.Applied, rec.Change
	if pub.Applied && p.network != nil {
		pub.Wired = v.SavedWired
	}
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
	case "router_share_add":
		return p.routerShareAdd(c, prev)
	case "router_source_remove":
		return p.routerSourceRemove(c, prev)
	case "router_source_rename":
		return p.routerSourceRename(c, prev)
	case "router_source_update_url":
		return p.routerSourceUpdateURL(c, prev)
	case "router_pool_set":
		return p.routerPoolSet(c, prev)
	case "router_rule_add":
		return p.routerRuleAdd(c, prev)
	case "router_rule_chain":
		return p.routerRuleChain(c, prev)
	case "router_auto_enable":
		return p.routerAutoEnable(c, prev)
	case "router_use_source":
		return p.routerUseSource(c, prev)
	case "router_use_group":
		return p.routerUseGroup(c, prev)
	case "router_privacy_harden":
		return p.routerPrivacyHarden(c, prev)
	case "router_rollback", "rollback":
		return p.routerRollback(prev)
	case "router_apply", "apply":
		return p.routerApply(c, prev)
	default:
		return "conflict"
	}
}

// routerShareAdd turns exactly one pasted share URI into a one-node inline source.
// It never treats the share URI as an HTTP feed and preserves the confirmed profile.
func (p *panel) routerShareAdd(c panelCommand, prev standalone.Reply) string {
	link := strings.TrimSpace(c.ShareLink)
	if link == "" || len(link) > 8192 || strings.ContainsAny(link, "\r\n") || !routerShareScheme.MatchString(link) {
		return "share_invalid"
	}
	if strings.HasPrefix(strings.ToLower(link), "http://") || strings.HasPrefix(strings.ToLower(link), "https://") {
		return "share_invalid"
	}
	feed, err := provider.ImportFeed(application.SourceRevision{Source: "share", Revision: prev.Revision + 1}, []byte(link))
	if err != nil || feed == nil || feed.Excluded() != 0 || len(feed.Protocol(0)) == 0 {
		return "share_invalid"
	}
	node, err := feed.PrivateNode(p.ctx, 0)
	if err != nil || !json.Valid(node) {
		return "share_invalid"
	}
	var fields map[string]any
	if json.Unmarshal(node, &fields) != nil || len(fields) == 0 {
		return "share_invalid"
	}
	// Provider display names are untrusted; the compiler receives a fixed name.
	fields["name"] = "share-node"
	node, err = json.Marshal(fields)
	if err != nil {
		return "share_invalid"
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
	if json.Unmarshal(prof.Sources, &sources) != nil || len(sources) >= 64 {
		return "router_source"
	}
	used := make(map[string]bool, len(sources))
	for _, raw := range sources {
		var source struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &source) == nil {
			used[source.ID] = true
		}
	}
	id := "share"
	for i := 2; used[id]; i++ {
		id = "share-" + strconv.Itoa(i)
	}
	source, err := json.Marshal(map[string]any{"id": id, "type": "inline", "nodes": []json.RawMessage{node}})
	if err != nil {
		return "unknown"
	}
	sources = append(sources, source)
	prof.Sources, err = json.Marshal(sources)
	if err != nil {
		return "unknown"
	}
	if next, enabled := p.routerDefaultAutoCached(prof, id, prev.Revision, prev.PID); enabled {
		prof = next
	}
	return p.routerSourcePreview(prof, rec.Boot, false, prev)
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
	profile, summary, boot, code := prepareRouter(p.withSavedPrivacyGuard(c.Data, prev), c.AllowHTTP)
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
	suggestedName := ""
	if c.SourceName != "" {
		suggestedName = provider.SanitizeLabel(c.SourceName)
		if suggestedName == "" {
			return "router_source"
		}
	}
	if c.SourceID == "" && c.SourceURL != "" {
		receipt, err := p.load(panelCommand{Action: "router_source_add", Link: c.SourceURL, AllowHTTP: c.AllowHTTP, Revision: prev.Revision})
		if err != nil {
			return feedFailureCode(p.problem)
		}
		id, label := autoSourceName(receipt.preview.SuggestedName, c.SourceURL)
		if id == "" {
			return "router_source"
		}
		c.SourceID = id
		if c.SourceName == "" {
			suggestedName = label
		}
	}
	if len(sources) >= 64 || c.SourceID == "" || !sourceIDPattern.MatchString(c.SourceID) || c.SourceURL == "" || c.SourceInterval < 300 || c.SourceInterval > 86400 {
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
	source := map[string]any{"id": c.SourceID, "type": "http", "url": c.SourceURL, "interval": c.SourceInterval}
	if c.SourceName != "" {
		source["label"], source["userNamed"] = suggestedName, true
	} else if suggestedName != "" {
		source["label"], source["userNamed"] = suggestedName, false
	}
	src, err := json.Marshal(source)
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
	if len(c.SourcePools) == 0 {
		if next, enabled := p.routerDefaultAutoCached(prof, c.SourceID, prev.Revision, prev.PID); enabled {
			prof = next
		}
	}
	code := p.routerSourcePreview(prof, rec.Boot, c.AllowHTTP, prev)
	if code == "preview" && p.router != nil {
		p.router.suggestedName = suggestedName
	}
	return code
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

func (p *panel) routerSourceRename(c panelCommand, prev standalone.Reply) string {
	label := provider.SanitizeLabel(c.SourceName)
	if c.SourceID == "" || label == "" {
		return "router_source"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	var sources []map[string]any
	if json.Unmarshal(prof.Sources, &sources) != nil {
		return "router_rejected"
	}
	found := false
	for _, src := range sources {
		if src["id"] == c.SourceID {
			src["label"], src["userNamed"] = label, true
			found = true
			break
		}
	}
	if !found {
		return "router_source"
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return "router_rejected"
	}
	prof.Sources = raw
	code = p.routerSourcePreview(prof, boot, prof.AllowInsecureHTTP, prev)
	if code == "preview" && p.router != nil {
		p.router.suggestedName = label
	}
	return code
}

// routerSourceFetch validates and fetches a subscription feed via p.load.
// Tests may replace it to verify in-place URL updates without external network access.
var routerSourceFetch = func(p *panel, c panelCommand) error {
	_, err := p.load(c)
	return err
}

// routerSourceUpdateURL replaces only the URL of an existing HTTP source in the
// confirmed router profile after validating and fetching the new feed, keeping
// source identity, label, userNamed, interval, pools, groups, and AUTO state.
func (p *panel) routerSourceUpdateURL(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL == "" || len(c.SourceURL) > 2048 || c.SourceName != "" || c.ShareLink != "" || c.Link != "" || c.SourceInterval != 0 || len(c.SourcePools) != 0 || c.Confirm != "" || c.Index != 0 {
		return "router_source"
	}
	if prev.Revision > 0 && !prev.Running {
		return "start_first"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	var sources []map[string]json.RawMessage
	if json.Unmarshal(prof.Sources, &sources) != nil {
		return "router_rejected"
	}
	idx := -1
	for i, src := range sources {
		var id, typ string
		if json.Unmarshal(src["id"], &id) != nil || id != c.SourceID {
			continue
		}
		if json.Unmarshal(src["type"], &typ) != nil || typ != "http" {
			return "router_source"
		}
		idx = i
		break
	}
	if idx < 0 {
		return "router_source"
	}
	isPlain := strings.HasPrefix(strings.ToLower(c.SourceURL), "http://")
	if isPlain && !c.AllowHTTP {
		return "http_denied"
	}
	if !isPlain && !strings.HasPrefix(strings.ToLower(c.SourceURL), "https://") {
		return "feed_address"
	}
	if err := routerSourceFetch(p, panelCommand{
		Action:    "router_source_update_url",
		Link:      c.SourceURL,
		AllowHTTP: isPlain && c.AllowHTTP,
		Revision:  prev.Revision,
	}); err != nil {
		return feedFailureCode(p.problem)
	}
	var urlBuf bytes.Buffer
	urlEnc := json.NewEncoder(&urlBuf)
	urlEnc.SetEscapeHTML(false)
	if urlEnc.Encode(c.SourceURL) != nil {
		return "router_rejected"
	}
	sources[idx]["url"] = bytes.TrimRight(urlBuf.Bytes(), "\n")
	var srcBuf bytes.Buffer
	srcEnc := json.NewEncoder(&srcBuf)
	srcEnc.SetEscapeHTML(false)
	if srcEnc.Encode(sources) != nil {
		return "router_rejected"
	}
	prof.Sources = bytes.TrimRight(srcBuf.Bytes(), "\n")
	if !isPlain && !jsonHasHTTP(prof.Sources) && !jsonHasHTTP(prof.RuleProviders) {
		prof.AllowInsecureHTTP = false
	}
	return p.routerSourcePreview(prof, boot, isPlain && c.AllowHTTP, prev)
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

// routerPoolSet replaces one pool's members. The page sends the expected
// revision, the pool id in SourceID, and the selected source ids. URLs stay
// on the saved profile and are never required from the browser.
func (p *panel) routerPoolSet(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL != "" || c.SourceInterval != 0 {
		return "router_pool"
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
	known := make(map[string]bool, len(sources))
	for _, raw := range sources {
		var id struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &id) == nil && id.ID != "" {
			known[id.ID] = true
		}
	}
	pools, code := routerSetPool(prof.Pools, c.SourceID, c.SourcePools, known)
	if code != "" {
		return code
	}
	prof.Pools = pools
	return p.routerSourcePreview(prof, rec.Boot, false, prev)
}

// routerSetPool writes the selected sources onto one named pool.
func routerSetPool(raw json.RawMessage, pool string, want []string, known map[string]bool) (json.RawMessage, string) {
	if pool == "" || len(want) == 0 || len(want) > 64 {
		return nil, "router_pool"
	}
	seen := make(map[string]bool, len(want))
	for _, id := range want {
		if id == "" || !known[id] || seen[id] {
			return nil, "router_pool"
		}
		seen[id] = true
	}
	var pools []map[string]json.RawMessage
	if json.Unmarshal(raw, &pools) != nil {
		return nil, "router_pool"
	}
	found := false
	for i := range pools {
		var id string
		if json.Unmarshal(pools[i]["id"], &id) != nil || id != pool {
			continue
		}
		found = true
		b, err := json.Marshal(want)
		if err != nil {
			return nil, "router_pool"
		}
		pools[i]["sources"] = b
	}
	if !found {
		return nil, "router_pool"
	}
	out, err := json.Marshal(pools)
	if err != nil {
		return nil, "router_pool"
	}
	return out, ""
}

func (p *panel) loadRouterProfile(prev standalone.Reply) (routerProfile, bool, string) {
	rec, err := p.files.Router(prev.LastChange)
	if err != nil || rec.Change == "" {
		return routerProfile{}, false, "conflict"
	}
	var prof routerProfile
	if json.Unmarshal(rec.Profile, &prof) != nil {
		return routerProfile{}, false, "unknown"
	}
	return prof, rec.Boot, ""
}

func routerKnownSources(raw json.RawMessage) (map[string]bool, string) {
	var sources []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &sources) != nil {
		return nil, "router_rejected"
	}
	known := make(map[string]bool, len(sources))
	for _, src := range sources {
		if src.ID != "" {
			known[src.ID] = true
		}
	}
	return known, ""
}

// routerRuleAdd appends one rule provider and its RULE-SET line to the saved profile.
func (p *panel) routerRuleAdd(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL == "" || c.SourceInterval < 300 || c.SourceInterval > 86400 || len(c.SourcePools) != 3 {
		return "router_provider"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	var providers []map[string]any
	if len(prof.RuleProviders) > 0 && json.Unmarshal(prof.RuleProviders, &providers) != nil {
		return "router_rejected"
	}
	for _, item := range providers {
		if id, _ := item["id"].(string); id == c.SourceID {
			return "router_provider"
		}
	}
	providers = append(providers, map[string]any{
		"id": c.SourceID, "behavior": c.SourcePools[0], "format": c.SourcePools[1],
		"url": c.SourceURL, "interval": c.SourceInterval,
	})
	var rules []map[string]any
	if len(prof.Rules) > 0 && json.Unmarshal(prof.Rules, &rules) != nil {
		return "router_rejected"
	}
	rules = append(rules, map[string]any{"type": "RULE-SET", "value": c.SourceID, "target": c.SourcePools[2]})
	var err error
	if prof.RuleProviders, err = json.Marshal(providers); err != nil {
		return "router_provider"
	}
	if prof.Rules, err = json.Marshal(rules); err != nil {
		return "router_rule"
	}
	return p.routerSourcePreview(prof, boot, c.AllowHTTP, prev)
}

// routerAutoEnable adds a url-test pool for one subscription and a selector that can point at it.
func (p *panel) routerAutoEnable(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL != "" || c.SourceInterval != 0 || len(c.SourcePools) != 0 {
		return "router_pool"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	known, code := routerKnownSources(prof.Sources)
	if code != "" {
		return code
	}
	if !known[c.SourceID] {
		return "router_source"
	}
	next, code := routerEnsureAuto(prof, c.SourceID)
	if code != "" {
		return code
	}
	next, code = setAutoFilter(next, c.SourceID, "")
	if code != "" {
		return code
	}
	return p.routerSourcePreview(next, boot, false, prev)
}

// routerDefaultAuto gives a newly added subscription the same "AUTO picks the
// fastest node" policy as standard Clash clients, but only when the confirmed
// profile has no url-test pool yet. Existing auto policies are never replaced.
func routerDefaultAuto(prof routerProfile, source string) (routerProfile, bool) {
	var pools []map[string]any
	if json.Unmarshal(prof.Pools, &pools) != nil {
		return prof, false
	}
	for _, pool := range pools {
		if pool["type"] == "url-test" {
			if sources, _ := pool["sources"].([]any); len(sources) > 0 {
				for _, member := range sources {
					if member == source {
						return prof, false
					}
				}
			}
		}
	}
	next, code := routerEnsureAuto(prof, source)
	if code != "" {
		// An existing selector or an occupied "auto" id can prevent the
		// generic helper from adding a second pool. Keep the selector and add
		// a source-specific url-test member instead; never add DIRECT here.
		id := "auto-" + source
		used := map[string]bool{}
		for _, pool := range pools {
			if got, _ := pool["id"].(string); got != "" {
				used[got] = true
			}
		}
		for used[id] {
			id += "-x"
		}
		if len(pools) >= 64 {
			return prof, false
		}
		pools = append(pools, map[string]any{"id": id, "type": "url-test", "sources": []any{source}, "interval": 300, "tolerance": 50, "timeout": 5000})
		groups := []map[string]any{}
		if len(prof.Groups) == 0 || json.Unmarshal(prof.Groups, &groups) != nil {
			return prof, false
		}
		attached := false
		for _, group := range groups {
			if group["id"] != prof.Fallback {
				continue
			}
			proxies, _ := group["proxies"].([]any)
			proxies = append([]any{id}, proxies...)
			group["proxies"] = proxies
			attached = true
		}
		if !attached {
			return prof, false
		}
		var err error
		if prof.Pools, err = json.Marshal(pools); err != nil {
			return prof, false
		}
		if prof.Groups, err = json.Marshal(groups); err != nil {
			return prof, false
		}
		next = prof
	}
	next, code = setAutoFilter(next, source, "")
	if code != "" {
		return prof, false
	}
	return next, true
}

func (p *panel) routerDefaultAutoCached(prof routerProfile, source string, rev uint64, pid int) (routerProfile, bool) {
	feed, ok := p.readProviderCache(source, rev, pid)
	return routerDefaultAutoWithFeed(prof, source, feed, ok)
}

func routerDefaultAutoWithFeed(prof routerProfile, source string, feed cachedFeed, ok bool) (routerProfile, bool) {
	next, enabled := routerDefaultAuto(prof, source)
	if !enabled {
		if !routerHasSourceURLTest(prof, source) {
			return prof, false
		}
		next, enabled = prof, true
	}
	if !ok {
		return next, true
	}
	idx, count := -1, 0
	for i, group := range feed.groups {
		if group.kind == "url-test" {
			idx, count = i, count+1
		}
	}
	if count != 1 {
		return next, true
	}
	filter, ok := feed.filterFor(idx)
	if !ok {
		return next, true
	}
	filtered, code := setAutoFilter(next, source, filter)
	if code != "" {
		return next, true
	}
	return filtered, true
}

func routerHasSourceURLTest(prof routerProfile, source string) bool {
	var pools []map[string]any
	if json.Unmarshal(prof.Pools, &pools) != nil {
		return false
	}
	for _, pool := range pools {
		sources, _ := pool["sources"].([]any)
		if pool["type"] == "url-test" && len(sources) == 1 && sources[0] == source {
			return true
		}
	}
	return false
}

func routerEnsureAuto(prof routerProfile, source string) (routerProfile, string) {
	var pools []map[string]any
	if json.Unmarshal(prof.Pools, &pools) != nil || len(pools) == 0 {
		return prof, "router_pool"
	}
	autoID := ""
	used := map[string]bool{}
	for _, pool := range pools {
		id, _ := pool["id"].(string)
		used[id] = true
		sources, _ := pool["sources"].([]any)
		if pool["type"] == "url-test" && len(sources) == 1 && sources[0] == source {
			autoID = id
		}
	}
	if autoID == "" {
		if used["auto"] || len(pools) >= 64 {
			return prof, "router_pool"
		}
		autoID = "auto"
		pools = append(pools, map[string]any{"id": autoID, "type": "url-test", "sources": []any{source}, "interval": 300, "tolerance": 50, "timeout": 5000})
	}
	rawPools, err := json.Marshal(pools)
	if err != nil {
		return prof, "router_pool"
	}
	prof.Pools = rawPools
	var groups []map[string]any
	if len(prof.Groups) > 0 && json.Unmarshal(prof.Groups, &groups) != nil {
		return prof, "router_group"
	}
	for _, group := range groups {
		if group["id"] == prof.Fallback {
			if proxies, _ := group["proxies"].([]any); len(proxies) > 0 && proxies[0] == autoID {
				return prof, ""
			}
		}
	}
	entry := "entry"
	for _, group := range groups {
		if group["id"] == entry {
			return prof, "router_group"
		}
	}
	if used[entry] || len(groups) >= 64 {
		return prof, "router_group"
	}
	proxies := []any{autoID}
	if prof.Fallback != "" && prof.Fallback != autoID && prof.Fallback != entry {
		proxies = append(proxies, prof.Fallback)
	}
	groups = append(groups, map[string]any{"id": entry, "type": "select", "proxies": proxies})
	if prof.Groups, err = json.Marshal(groups); err != nil {
		return prof, "router_group"
	}
	prof.Fallback = entry
	return prof, ""
}

// routerUseSource moves every pool that only used the previous subscription onto the new one.
func (p *panel) routerUseSource(c panelCommand, prev standalone.Reply) string {
	if c.SourceID == "" || c.SourceURL != "" || c.SourceInterval != 0 || len(c.SourcePools) != 1 || c.SourcePools[0] == "" || c.SourcePools[0] == c.SourceID {
		return "router_pool"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	known, code := routerKnownSources(prof.Sources)
	if code != "" {
		return code
	}
	if !known[c.SourceID] || !known[c.SourcePools[0]] {
		return "router_pool"
	}
	var pools []map[string]any
	if json.Unmarshal(prof.Pools, &pools) != nil {
		return "router_pool"
	}
	changed := false
	for _, pool := range pools {
		sources, _ := pool["sources"].([]any)
		if len(sources) == 1 && sources[0] == c.SourcePools[0] {
			pool["sources"] = []any{c.SourceID}
			delete(pool, "filter")
			changed = true
		}
	}
	if !changed {
		return "router_pool"
	}
	raw, err := json.Marshal(pools)
	if err != nil {
		return "router_pool"
	}
	prof.Pools = raw
	if next, enabled := p.routerDefaultAutoCached(prof, c.SourceID, prev.Revision, prev.PID); enabled {
		prof = next
	}
	return p.routerSourcePreview(prof, boot, false, prev)
}

func routerPrivacyHardenFields(c panelCommand) bool {
	return c.SourceID != "" || c.SourceURL != "" || c.SourceName != "" || c.ShareLink != "" || c.Link != "" || c.AllowHTTP || c.SourceInterval != 0 || len(c.SourcePools) != 0 || c.Confirm != "" || c.Index != 0 || c.ObserveGroup != "" || c.ObserveNode != "" || c.ObserveProvider != "" || len(c.Data) != 0
}

func (p *panel) withSavedPrivacyGuard(raw []byte, prev standalone.Reply) []byte {
	var probe struct {
		PrivacyGuard *bool `json:"privacyGuard"`
	}
	if json.Unmarshal(raw, &probe) != nil || probe.PrivacyGuard != nil {
		return raw
	}
	saved, _, code := p.loadRouterProfile(prev)
	if code != "" || !saved.PrivacyGuard {
		return raw
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return raw
	}
	doc["privacyGuard"] = json.RawMessage("true")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(doc) != nil {
		return raw
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func routerPrivacyLANListen() string {
	if ip, err := nvramExec("get", "lan_ipaddr"); err == nil {
		if addr, parseErr := netip.ParseAddr(strings.TrimSpace(ip)); parseErr == nil {
			addr = addr.Unmap()
			if addr.Is4() && addr.IsPrivate() && !addr.IsLoopback() {
				return addr.String() + ":23453"
			}
		}
	}
	return "192.168.50.1:23453"
}

func routerPrivacyListen(prof routerProfile) string {
	if len(prof.DNS) > 0 && string(bytes.TrimSpace(prof.DNS)) != "null" {
		var dns struct {
			Enable bool   `json:"enable"`
			Listen string `json:"listen"`
		}
		if json.Unmarshal(prof.DNS, &dns) == nil {
			if listen := strings.TrimSpace(dns.Listen); listen != "" {
				return listen
			}
			if dns.Enable {
				return "127.0.0.1:23453"
			}
		}
	}
	if len(prof.Listen) > 0 && string(bytes.TrimSpace(prof.Listen)) != "null" {
		var listen struct {
			AllowLan bool `json:"allowLan"`
		}
		if json.Unmarshal(prof.Listen, &listen) == nil && listen.AllowLan {
			return routerPrivacyLANListen()
		}
	}
	return "127.0.0.1:23453"
}

// routerPrivacyHarden upgrades DNS to fake-ip with encrypted nameservers and
// turns on privacyGuard, then enters the usual preview/confirm flow.
func (p *panel) routerPrivacyHarden(c panelCommand, prev standalone.Reply) string {
	if routerPrivacyHardenFields(c) {
		return "router_rejected"
	}
	prof, boot, code := p.loadRouterProfile(prev)
	if code != "" {
		return code
	}
	dns := map[string]any{
		"enable":                true,
		"listen":                routerPrivacyListen(prof),
		"ipv6":                  false,
		"enhancedMode":          "fake-ip",
		"respectRules":          true,
		"defaultNameserver":     []string{"udp://1.1.1.1:53", "udp://8.8.8.8:53"},
		"proxyServerNameserver": []string{"udp://1.1.1.1:53", "udp://8.8.8.8:53"},
		"nameserver":            []string{"tls://1.1.1.1:853", "tls://8.8.8.8:853"},
	}
	if len(prof.DNS) > 0 {
		var existing map[string]json.RawMessage
		if json.Unmarshal(prof.DNS, &existing) == nil {
			if raw, ok := existing["directNameserver"]; ok && len(bytes.TrimSpace(raw)) > 0 && string(raw) != "null" {
				var direct any
				if json.Unmarshal(raw, &direct) == nil {
					dns["directNameserver"] = direct
				}
			}
			if raw, ok := existing["nameserverPolicy"]; ok && len(bytes.TrimSpace(raw)) > 0 && string(raw) != "null" {
				var policy any
				if json.Unmarshal(raw, &policy) == nil {
					dns["nameserverPolicy"] = policy
				}
			}
		}
	}
	raw, err := json.Marshal(dns)
	if err != nil {
		return "router_dns"
	}
	prof.DNS = raw
	prof.PrivacyGuard = true
	return p.routerSourcePreview(prof, boot, false, prev)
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
		PrivacyGuard:      prof.PrivacyGuard,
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
	if sourceBase != "" {
		if _, err := p.files.Source(sourceBase); err != nil {
			if _, rerr := p.files.Router(prev.LastChange); rerr == nil {
				sourceBase = ""
			}
		}
	}
	if p.files.StageRouter(base, rec) != nil {
		return "save_failed"
	}
	if p.files.StageSource(sourceBase, marker) != nil {
		if prev.LastChange != "" {
			_ = p.files.KeepRouter(prev.LastChange)
		}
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
	p.dropBoot()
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
		Fallback: in.Fallback, Listen: in.Listen, DNS: in.DNS, PrivacyGuard: in.PrivacyGuard,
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
			ID        string            `json:"id"`
			Type      string            `json:"type"`
			Label     string            `json:"label"`
			UserNamed bool              `json:"userNamed"`
			Nodes     []json.RawMessage `json:"nodes"`
		} `json:"sources"`
		Groups []struct {
			ID string `json:"id"`
		} `json:"groups"`
		RuleProviders []struct {
			ID       string `json:"id"`
			Behavior string `json:"behavior"`
			Format   string `json:"format"`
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
			Enable       bool            `json:"enable"`
			Listen       json.RawMessage `json:"listen"`
			EnhancedMode string          `json:"enhancedMode"`
			Nameserver   []string        `json:"nameserver"`
			RespectRules *bool           `json:"respectRules"`
		} `json:"dns"`
		PrivacyGuard bool `json:"privacyGuard"`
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
		if src.Label != "" && provider.SanitizeLabel(src.Label) != src.Label {
			return routerPublic{}, "router_rejected"
		}
		pub.Sources = append(pub.Sources, routerSourceView{ID: src.ID, Type: src.Type, Label: src.Label, UserNamed: src.UserNamed, Nodes: len(src.Nodes)})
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
	targets := map[string]string{}
	for _, raw := range doc.Rules {
		var rule struct {
			Type, Value, Target string
		}
		if json.Unmarshal(raw, &rule) == nil && rule.Type == "RULE-SET" && rule.Value != "" {
			targets[rule.Value] = rule.Target
		}
	}
	for _, provider := range doc.RuleProviders {
		pub.Providers = append(pub.Providers, provider.ID)
		pub.RuleSets = append(pub.RuleSets, routerRuleView{ID: provider.ID, Behavior: provider.Behavior, Format: provider.Format, Target: targets[provider.ID]})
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
			mode := doc.DNS.EnhancedMode
			if mode != "fake-ip" && mode != "redir-host" {
				mode = "redir-host"
			}
			pub.DNSEnhancedMode = mode
			encrypted := len(doc.DNS.Nameserver) > 0
			for _, server := range doc.DNS.Nameserver {
				if !strings.HasPrefix(strings.ToLower(server), "tls://") {
					encrypted = false
					break
				}
			}
			pub.DNSEncrypted = encrypted
			pub.DNSRespectRules = doc.DNS.RespectRules == nil || *doc.DNS.RespectRules
		} else if len(bytes.TrimSpace(doc.DNS.Listen)) != 0 && string(doc.DNS.Listen) != "null" {
			return routerPublic{}, "router_rejected"
		}
	}
	pub.PrivacyGuard = doc.PrivacyGuard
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
