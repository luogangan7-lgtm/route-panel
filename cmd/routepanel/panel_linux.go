//go:build routepanel_center && !routepanel_trial

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/center"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreconfig"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type panelCommand struct {
	Action                                     string
	Operation                                  string
	Link                                       string
	AllowHTTP                                  bool
	Gzip                                       bool
	Digest                                     string
	Data                                       []byte
	Size, Offset                               int
	Index                                      int
	Confirm                                    string
	Revision                                   uint64
	ObserveGroup, ObserveNode, ObserveProvider string
	SourceID                                   string
	SourceName                                 string
	SourceURL                                  string
	ShareLink                                  string
	SourceInterval                             int
	SourcePools                                []string
}

type pendingView struct {
	Protocols       []string
	Index, Excluded int
	Expires         int64
	Confirm         string
	Checked, Risk   bool
	Rollback        bool
	Local, HTTP     bool
	SuggestedName   string `json:",omitempty"`
}

type panelView struct {
	Code                                string
	Offset                              int `json:",omitempty"`
	Operation                           string
	Revision                            uint64
	Running, Ready, Known               bool
	Protocol                            string
	Count, Selected                     int
	Rollback                            bool
	Local, HTTP                         bool
	Recovery                            string
	Preview                             *pendingView
	SavedBoot, SavedApplied, SavedWired bool                 `json:",omitempty"`
	Router                              *routerPublic        `json:",omitempty"`
	Observe                             *domain.CenterStatus `json:",omitempty"`
	Events                              []domain.CenterEvent `json:",omitempty"`
	DelayMS                             *int                 `json:",omitempty"`
	Measure                             *domain.Measure      `json:",omitempty"`
}

type pendingFeed struct {
	feed    *provider.Feed
	source  center.Source
	profile []byte
	preview pendingView
	expiry  int64
}

type panel struct {
	ctx        context.Context
	files      center.Files
	draft      *pendingFeed
	router     *routerDraft
	network    networkLifecycle
	launchFn   func(bool, string) bool
	restoring  bool
	engine     func(standalone.Request) (standalone.Reply, error)
	problem    provider.FeedProblem
	done       chan error
	cancel     context.CancelFunc
	centerTest centerAPI
	centerLive centerAPI
	centerSum  [32]byte
	events     []domain.CenterEvent
	eventsOn   bool
	eventMu    sync.Mutex
}

func (p *panel) state() string { return filepath.Join(p.files.Home, "state") }
func (p *panel) work() string  { return filepath.Join(p.files.Run, "engine") }

func (p *panel) manager(r standalone.Request) (standalone.Reply, error) {
	budget := 90 * time.Second
	if r.Action == "status" {
		budget = panelRequestBudget
	}
	if p.engine != nil {
		return p.engineWithin(r, budget)
	}
	ctx, cancel := context.WithTimeout(p.ctx, budget)
	defer cancel()
	return standalone.Call(ctx, p.state(), r, "", io.Discard)
}

func (p *panel) engineWithin(r standalone.Request, budget time.Duration) (standalone.Reply, error) {
	type outcome struct {
		reply standalone.Reply
		err   error
	}
	ch := make(chan outcome, 1)
	go func() {
		reply, err := p.engine(r)
		ch <- outcome{reply, err}
	}()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case got := <-ch:
		return got.reply, got.err
	case <-timer.C:
		return standalone.Reply{}, errors.New("not ready")
	case <-p.ctx.Done():
		return standalone.Reply{}, p.ctx.Err()
	}
}

func (p *panel) inspect() (standalone.Reply, error) {
	if p.engine != nil {
		return p.manager(standalone.Request{Action: "status"})
	}
	if p.done != nil {
		select {
		case <-p.done:
			p.done = nil
			p.cancel()
		default:
		}
	}
	if p.done != nil {
		r, err := p.manager(standalone.Request{Action: "status"})
		if err == nil && (r.Status == "ok" || r.Status == "exited") {
			return r, nil
		}
		return standalone.Reply{}, errors.New("not ready")
	}
	return standalone.PinnedStatus(p.state())
}

func (p *panel) view(code string) panelView {
	r, err := p.inspect()
	if err != nil {
		v := panelView{Code: "unknown"}
		p.attachEvents(&v)
		return v
	}
	return p.viewFrom(code, r)
}

// viewFrom builds a view from an already verified status reply. Read-only
// observe actions reuse the reply they validated before contacting the
// controller: a second status round-trip can fail while the measurement
// window is open and would turn a successful reading into "unknown".
func (p *panel) viewFrom(code string, r standalone.Reply) panelView {
	v := panelView{Code: code, Revision: r.Revision, Running: r.Running, Ready: p.done != nil, Known: true}
	if r.Status == "readback_required" {
		v.Code, v.Recovery, v.Known = "recovery", r.RecoveryID, false
	}
	if r.Status == "exited" {
		v.Code = "exited"
	}
	if r.Revision > 0 {
		v.Rollback = r.Running && r.Rollback
		s, err := p.files.Source(r.LastChange)
		if err != nil {
			if _, rerr := p.files.Router(r.LastChange); rerr != nil {
				v := panelView{Code: "unknown", Running: r.Running, Ready: p.done != nil}
				p.attachEvents(&v)
				return v
			}
		} else {
			v.Protocol, v.Count, v.Selected = s.Protocol, s.Count, s.Selected
			v.Local, v.HTTP = s.Local, strings.HasPrefix(s.Link, "http://")
		}
	}
	if p.draft != nil {
		if p.done == nil && p.draft.preview.Checked || time.Now().UnixMilli() >= p.draft.preview.Expires {
			p.draft = nil
			if v.Code == "preview" {
				v.Code = "expired"
			}
		} else {
			v.Preview = &p.draft.preview
		}
	}
	p.decorate(&v, r.LastChange)
	p.attachRuntime(&v, r)
	p.attachNodeGroups(&v, r)
	return v
}

func (p *panel) launch(initial bool, recovery string) bool {
	if p.done != nil {
		return false
	}
	ctx, cancel := context.WithCancel(p.ctx)
	done := make(chan error, 1)
	p.cancel, p.done = cancel, done
	launch := standalone.ColdStart
	if initial {
		launch = standalone.PrepareInitial
	}
	go func() {
		if recovery != "" {
			done <- standalone.RecoverPinned(ctx, p.state(), p.work(), observeChild, recovery)
		} else {
			done <- launch(ctx, p.state(), p.work(), observeChild)
		}
	}()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			p.done = nil
			cancel()
			return false
		case <-ctx.Done():
			return false
		case <-ticker.C:
			r, err := p.manager(standalone.Request{Action: "status"})
			if err == nil {
				return r.Status == "ok" && r.Running != initial
			}
		}
	}
}

// Only a deliberate remote preview may resolve a provider address.
func (p *panel) load(c panelCommand) (*pendingFeed, error) {
	p.problem = ""
	id := application.SourceRevision{Source: "home", Revision: c.Revision + 1}
	var feed *provider.Feed
	var err error
	if c.Action == "import" {
		feed, err = provider.ImportFeed(id, c.Data)
	} else {
		var ip netip.Addr
		var problem provider.FeedProblem
		if c.AllowHTTP {
			ip, problem = provider.ResolveHTTPFeedProblem(p.ctx, c.Link, c.AllowHTTP)
		} else {
			ip, problem = provider.ResolveFeedProblem(p.ctx, c.Link)
		}
		if problem != "" {
			p.problem = problem
			return nil, application.ErrUnavailableCatalog
		}
		a := provider.HTTPSApproval{Catalog: id, AddressSHA256: sha256.Sum256([]byte(c.Link)), Destination: ip, ValidUntil: time.Now().Add(10 * time.Second)}
		a.ReportFeedProblem = func(problem provider.FeedProblem) { p.problem = problem }
		if c.AllowHTTP {
			feed, err = provider.HTTPApproval(a).FetchFeed(p.ctx, id.Source, c.Link, c.AllowHTTP)
		} else {
			feed, err = a.FetchFeed(p.ctx, id.Source, c.Link)
		}
	}
	if err != nil {
		return nil, err
	}
	receipt, err := feed.ReadSubscription(id.Source)
	if err != nil {
		return nil, err
	}
	n := len(receipt.Catalog.Nodes)
	d := &pendingFeed{feed: feed, source: center.Source{Link: c.Link, Local: c.Action == "import", Count: n}, expiry: receipt.ExpiresUnixMilli}
	d.preview.Local, d.preview.HTTP = d.source.Local, strings.HasPrefix(c.Link, "http://")
	d.preview.SuggestedName = receipt.SuggestedName
	d.preview.Excluded = feed.Excluded()
	for i := 0; i < n; i++ {
		d.preview.Protocols = append(d.preview.Protocols, feed.Protocol(i))
	}
	return d, nil
}

func feedFailureCode(problem provider.FeedProblem) string {
	switch problem {
	case provider.FeedAddress:
		return "feed_address"
	case provider.FeedConnect:
		return "feed_connect"
	case provider.FeedCertificate:
		return "feed_certificate"
	case provider.FeedRedirect:
		return "feed_redirect"
	case provider.FeedDenied:
		return "feed_denied"
	case provider.FeedStatus:
		return "feed_status"
	case provider.FeedTooLarge:
		return "feed_size"
	case provider.FeedIncomplete:
		return "feed_incomplete"
	case provider.FeedEncoding:
		return "feed_encoding"
	case provider.FeedUsage:
		return "feed_usage"
	case provider.FeedExpired:
		return "feed_expired"
	case provider.FeedFormat:
		return "feed_format"
	case provider.FeedNoNodes:
		return "feed_nodes"
	}
	return "source_failed"
}

func makeProfile(node []byte) ([]byte, error) {
	if !json.Valid(node) {
		return nil, errors.New("expected one node")
	}
	// Only the node is supplied by the subscription. Listener scope, the one
	// source, the explicit pool and the absence of direct fallback are ours.
	raw := []byte(`{"version":1,"mixedPort":28741,"controllerPort":28742,"sources":[{"id":"home","nodes":[`)
	raw = append(raw, node...)
	raw = append(raw, `]}],"pools":[{"id":"default","sources":["home"]}],"rules":[],"fallback":"default"}`...)
	var key [32]byte
	rand.Read(key[:])
	_, err := coreconfig.Compile(raw, hex.EncodeToString(key[:]))
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (p *panel) choose(d *pendingFeed, index int) string {
	p.draft = nil
	p.router = nil
	if index < 0 || index >= len(d.preview.Protocols) || d.expiry != 0 && d.expiry <= time.Now().UnixMilli() {
		return "expired"
	}
	// Let the user select a different node when the first is unchanged or
	// fails validation. Never resolve the rest of the feed automatically.
	d.profile = nil
	d.preview.Index, d.preview.Checked = index, false
	d.preview.Risk = d.feed.Risk(index)
	d.preview.Confirm, d.preview.Expires = rand.Text(), time.Now().Add(2*time.Minute).UnixMilli()
	if d.expiry != 0 {
		d.preview.Expires = min(d.preview.Expires, d.expiry)
	}
	p.draft = d
	node, err := d.feed.PrivateNode(p.ctx, index)
	if err != nil {
		return "node_failed"
	}
	profile, err := makeProfile(node)
	if err != nil {
		return "unsupported"
	}
	if p.done == nil && !p.launch(true, "") {
		return "engine_failed"
	}
	r, err := p.manager(standalone.Request{Action: "preview", Profile: profile})
	if err != nil {
		return "unknown"
	}
	if r.Status == "no_change" {
		return "unchanged"
	}
	if r.Status != "preview" || r.Preview == nil || r.Preview.Direct {
		return "check_failed"
	}
	d.source.Change = r.Preview.Confirm
	d.source.Protocol = d.feed.Protocol(index)
	d.source.Selected = index
	d.preview.Checked, d.preview.Confirm, d.preview.Expires = true, r.Preview.Confirm, r.Preview.Expires
	if d.expiry != 0 {
		d.preview.Expires = min(d.preview.Expires, d.expiry)
	}
	if d.preview.Expires <= time.Now().UnixMilli() {
		return "expired"
	}
	d.profile = profile
	return "preview"
}

func (p *panel) execute(c panelCommand) (code string) {
	defer func() { p.remember(c.Action, code) }()
	if c.Action == "stop" || c.Action == "router_stop" {
		if p.done != nil {
			current, err := p.inspect()
			if err != nil || p.done == nil || current.Revision != c.Revision {
				return "unknown"
			}
			p.draft = nil
			p.router = nil
			r, e := p.manager(standalone.Request{Action: "stop"})
			if e != nil || r.Status != "stopped" {
				return "unknown"
			}
			if p.engine != nil {
				if p.cancel != nil {
					p.cancel()
				}
				p.done = nil
			} else {
				select {
				case err := <-p.done:
					p.cancel()
					p.done = nil
					if err != nil {
						return "unknown"
					}
				case <-time.After(10 * time.Second):
					return "unknown"
				}
			}
			if code := p.releaseNetwork(current.LastChange); code != "" {
				return code
			}
			return "stopped"
		}
		if c.Action == "router_stop" {
			if code := p.releaseIfApplied(); code != "" {
				return code
			}
			return "stopped"
		}
	}
	prev, e := p.inspect()
	if e != nil || prev.Revision != c.Revision {
		if e == nil && prev.Revision != c.Revision && routerRevision(c.Action, p.router != nil) {
			return "conflict"
		}
		return "unknown"
	}
	if prev.Revision > 0 {
		if _, err := p.files.Source(prev.LastChange); err != nil {
			if _, rerr := p.files.Router(prev.LastChange); rerr != nil {
				return "unknown"
			}
		}
	}
	if prev.Status != "readback_required" {
		// A confirmed read-back settles any link left from an earlier unknown outcome.
		_ = p.files.KeepSource(prev.LastChange)
	}
	if prev.Status == "readback_required" {
		if c.Action != "recover" || c.Confirm == "" || c.Confirm != prev.RecoveryID || !p.launch(prev.Revision == 0, c.Confirm) {
			return "unknown"
		}
		return "recovered"
	}
	switch c.Action {
	case "start", "router_start", "router_memory_fix", "router_conflict_fix":
		if prev.Revision == 0 || p.done != nil {
			return "conflict"
		}
		if c.Action == "router_memory_fix" {
			if _, err := p.files.Router(prev.LastChange); err != nil {
				return "conflict"
			}
			if err := fixMemoryPrecondition(); err != nil {
				return "precondition_failed"
			}
			c.Action = "router_start"
		}
		if c.Action == "router_conflict_fix" {
			if _, err := p.files.Router(prev.LastChange); err != nil {
				return "conflict"
			}
			if err := fixConflictPrecondition(); err != nil {
				return "precondition_failed"
			}
			c.Action = "router_start"
		}
		if c.Action == "router_start" {
			if _, err := p.files.Router(prev.LastChange); err != nil {
				return "conflict"
			}
			// Strict accounting is a precondition, not a core failure. Checking it
			// before holdCore keeps the reply inside the panel RPC budget: on the
			// RT-AX82U V2 the launch itself blocks under overcommit=2, so waiting
			// for it to fail turns the actionable engine_memory guide into unknown.
			if overcommitMemory() == "2" {
				return "engine_memory"
			}
		}
		if !p.holdCore(false) {
			return p.failAttach(prev, prev.LastChange, engineFailureCode())
		}
		current, err := p.inspect()
		if err != nil || !current.Running || current.Revision != prev.Revision || current.LastChange != prev.LastChange {
			if err != nil {
				p.reclaim(prev.LastChange)
				return "engine_failed"
			}
			p.reclaim(current.LastChange)
			return "engine_failed"
		}
		if code := p.attachRouter(prev.LastChange); code != "" {
			return p.failAttach(prev, prev.LastChange, code)
		}
		return "started"
	case "import", "preview", "refresh":
		if prev.Revision > 0 && !prev.Running {
			return "start_first"
		}
		if c.Action == "refresh" {
			saved, e := p.files.Source(prev.LastChange)
			if e != nil || saved.Local || saved.Link == "" {
				return "unknown"
			}
			c.Link = saved.Link
		}
		p.draft = nil
		p.router = nil
		d, err := p.load(c)
		if err != nil {
			if p.problem != "" {
				return feedFailureCode(p.problem)
			}
			return "source_failed"
		}
		return p.choose(d, 0)
	case "rollback":
		if _, err := p.files.Router(prev.LastChange); err == nil {
			return p.routerRollback(prev)
		}
		if !prev.Running || !prev.Rollback {
			return "conflict"
		}
		p.draft = nil
		p.router = nil
		source, err := p.files.Previous(prev.LastChange)
		if err != nil {
			return "unknown"
		}
		r, err := p.manager(standalone.Request{Action: "rollback"})
		if err != nil || r.Status != "preview" || r.Preview == nil || r.Preview.Direct {
			return "check_failed"
		}
		source.Change = r.Preview.Confirm
		p.draft = &pendingFeed{source: source, preview: pendingView{
			Local: source.Local, HTTP: strings.HasPrefix(source.Link, "http://"),
			Index: source.Selected, Protocols: []string{source.Protocol}, Confirm: r.Preview.Confirm,
			Expires: r.Preview.Expires, Checked: true, Rollback: true,
		}}
		return "preview"
	case "router_preview", "router_apply", "router_cancel", "router_rollback", "router_source_add", "router_share_add", "router_source_remove", "router_source_rename", "router_source_update_url", "router_pool_set", "router_rule_add", "router_rule_chain", "router_auto_enable", "router_use_source", "router_use_group", "router_privacy_harden":
		return p.routerCommand(c, prev)
	case "select", "apply", "cancel":
		if p.draft == nil && p.router != nil {
			if c.Action == "select" {
				return "conflict"
			}
			action := "router_cancel"
			if c.Action == "apply" {
				action = "router_apply"
			}
			return p.routerCommand(panelCommand{Action: action, Confirm: c.Confirm, Revision: c.Revision}, prev)
		}
		d := p.draft
		if d == nil || c.Confirm != d.preview.Confirm || time.Now().UnixMilli() >= d.preview.Expires {
			return "expired"
		}
		if c.Action == "cancel" {
			p.draft = nil
			return "canceled"
		}
		if c.Action == "select" {
			if d.preview.Rollback {
				return "conflict"
			}
			return p.choose(d, c.Index)
		}
		if !d.preview.Checked {
			return "check_failed"
		}
		p.draft = nil
		if p.files.StageSource(prev.LastChange, d.source) != nil {
			return "save_failed"
		}
		if time.Now().UnixMilli() >= d.preview.Expires {
			_ = p.files.KeepSource(prev.LastChange)
			return "expired"
		}
		req := standalone.Request{Action: "apply", Profile: d.profile, Confirm: c.Confirm}
		if d.preview.Rollback {
			req.Action = "rollback"
		}
		r, err := p.manager(req)
		if err != nil {
			return "unknown"
		}
		if r.Status == "restored" {
			_ = p.files.KeepSource(prev.LastChange)
			return "restored"
		}
		if r.Status != "applied" || r.Revision != prev.Revision+1 || r.LastChange != c.Confirm || !r.Running {
			return "unknown"
		}
		after, err := p.inspect()
		if err != nil || after.LastChange != r.LastChange || after.Revision != r.Revision || !after.Running {
			return "unknown"
		}
		if clean := p.releaseNetwork(prev.LastChange); clean != "" {
			p.reclaim(prev.LastChange)
			return clean
		}
		_ = p.files.KeepSource(r.LastChange)
		return "applied"
	}
	return "conflict"
}

func viewBytes(v panelView) []byte {
	raw, _ := json.Marshal(v)
	if len(raw) <= 16384 {
		return raw
	}

	// The broker has a fixed 16 KiB frame limit. Trim a copy so publishing a
	// large observation never mutates the view retained by the panel.
	copyView := v
	if v.Observe != nil {
		observe := *v.Observe
		copyView.Observe = &observe
		if v.Observe.Providers != nil {
			providers := *v.Observe.Providers
			providers.Items = append([]domain.CenterProvider(nil), v.Observe.Providers.Items...)
			observe.Providers = &providers
			for i := range providers.Items {
				providers.Items[i].Health = append([]domain.CenterHealth(nil), providers.Items[i].Health...)
				for j := range providers.Items[i].Health {
					providers.Items[i].Health[j].CheckedMS = 0
				}
			}
		}
	}
	if copyView.Router != nil {
		router := *copyView.Router
		copyView.Router = &router
		router.NodeGroups = append([]routerNodeGroup(nil), copyView.Router.NodeGroups...)
		for i := range router.NodeGroups {
			router.NodeGroups[i].Members = append([]int(nil), router.NodeGroups[i].Members...)
		}
	}
	marshal := func() []byte { b, _ := json.Marshal(copyView); return b }
	if raw = marshal(); len(raw) <= 16384 {
		return raw
	}
	if len(copyView.Events) > 8 {
		copyView.Events = append([]domain.CenterEvent(nil), copyView.Events[len(copyView.Events)-8:]...)
	}
	if raw = marshal(); len(raw) <= 16384 {
		return raw
	}
	if copyView.Router != nil {
		for i := range copyView.Router.NodeGroups {
			copyView.Router.NodeGroups[i].Members = nil
		}
	}
	if raw = marshal(); len(raw) <= 16384 {
		return raw
	}

	active := ""
	if copyView.Observe != nil && copyView.Observe.Exit != nil {
		active = copyView.Observe.Exit.Now
	}
	if copyView.Observe != nil && copyView.Observe.Providers != nil {
		items := copyView.Observe.Providers.Items
		activeProvider := false
		for i := range items {
			if active != "" && strings.HasPrefix(active, items[i].ID+":") {
				activeProvider = true
				break
			}
		}
		if activeProvider {
			sort.SliceStable(items, func(i, j int) bool {
				return strings.HasPrefix(active, items[i].ID+":") && !strings.HasPrefix(active, items[j].ID+":")
			})
			for i := range items {
				p := &items[i]
				if !strings.HasPrefix(active, p.ID+":") {
					p.Health = nil
				}
			}
		}

		for i := range items {
			p := &items[i]
			if p.Health == nil {
				continue
			}
			health := p.Health
			sort.SliceStable(health, func(a, b int) bool {
				aActive, bActive := active != "" && health[a].ID == active, active != "" && health[b].ID == active
				if aActive != bActive {
					return aActive
				}
				aMeasured, bMeasured := health[a].DelayMS != nil, health[b].DelayMS != nil
				if aMeasured != bMeasured {
					return aMeasured
				}
				return false
			})
		}
		snapshots := make([][]domain.CenterHealth, len(items))
		for i := range items {
			snapshots[i] = append([]domain.CenterHealth(nil), items[i].Health...)
		}
		total := totalHealth(items)
		if total > 0 {
			setHealth(items, snapshots, 0)
			if raw = marshal(); len(raw) <= 16384 {
				best, low, high := 0, 1, total
				for low <= high {
					keep := low + (high-low)/2
					setHealth(items, snapshots, keep)
					if candidate := marshal(); len(candidate) <= 16384 {
						best, low = keep, keep+1
					} else {
						high = keep - 1
					}
				}
				setHealth(items, snapshots, best)
				return marshal()
			}
		}
	}
	return marshalPanelFallback(v)
}

func totalHealth(items []domain.CenterProvider) int {
	n := 0
	for _, p := range items {
		n += len(p.Health)
	}
	return n
}
func trimHealth(items []domain.CenterProvider, keep int) {
	for i := range items {
		if keep <= 0 {
			items[i].Health = nil
			continue
		}
		if len(items[i].Health) > keep {
			items[i].Health = items[i].Health[:keep]
		}
		keep -= len(items[i].Health)
	}
}
func setHealth(items []domain.CenterProvider, snapshots [][]domain.CenterHealth, keep int) {
	for i := range items {
		items[i].Health = append([]domain.CenterHealth(nil), snapshots[i]...)
	}
	trimHealth(items, keep)
}
func marshalPanelFallback(v panelView) []byte {
	b, _ := json.Marshal(panelView{Code: "view_too_large", Running: v.Running, Ready: v.Ready, Revision: v.Revision, Operation: v.Operation})
	return b
}
