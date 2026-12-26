package mihomo

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

// centerMemo is keyed by client and referenced only from Center. The standalone
// link drops it, so the cold-upgrade budget does not pay for this view.
type centerMemo struct {
	mu   sync.Mutex
	busy bool
	seen time.Time
	last domain.CenterStatus
	bind centerBind
	now  func() time.Time
	hold time.Duration
}

var centerActionRead = func(c *Client, ctx context.Context) (domain.CenterStatus, centerBind) {
	readCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	return c.readCenter(readCtx)
}

var centerMemos sync.Map

func memo(c *Client) *centerMemo {
	if v, ok := centerMemos.Load(c); ok {
		return v.(*centerMemo)
	}
	m := &centerMemo{}
	actual, loaded := centerMemos.LoadOrStore(c, m)
	if !loaded {
		runtime.SetFinalizer(c, func(c *Client) { centerMemos.Delete(c) })
	}
	return actual.(*centerMemo)
}

const centerProbe = "https://www.gstatic.com/generate_204"

type providerRef struct{ name, vehicle string }
type groupRef struct {
	name, kind, auto string
	members          map[string]string
}
type centerBind struct {
	providers map[string]providerRef
	nodes     map[string]string
	groups    map[string]groupRef
}

type rawNode struct {
	name, kind, provider string
	delay                *int
	checked              int64
}
type rawProvider struct {
	name, vehicle string
	updated       int64
	listed        bool
	nodes         []rawNode
	usage         *domain.CenterUsage
	expires       int64
}
type rawGroup struct {
	name, kind, now string
	all             []string
}

func (m *centerMemo) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *centerMemo) fresh() bool {
	if m.last.State == "" || m.seen.IsZero() {
		return false
	}
	ttl := m.hold
	if ttl <= 0 {
		ttl = 2 * time.Second
	}
	now := m.clock()
	return !now.Before(m.seen) && now.Sub(m.seen) < ttl
}

// Center reads a short, cached view. A read already in flight returns the previous view or busy.
func (c *Client) Center(ctx context.Context) domain.CenterStatus {
	m := memo(c)
	m.mu.Lock()
	if !m.busy && m.fresh() {
		v := m.last
		m.mu.Unlock()
		return v
	}
	if m.busy {
		v := m.last
		m.mu.Unlock()
		if v.State == "" {
			return domain.CenterStatus{State: domain.Unavailable, Reason: "busy"}
		}
		return v
	}
	m.busy = true
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	view, bind := c.readCenter(ctx)
	m.mu.Lock()
	m.busy = false
	m.last = view
	m.bind = bind
	m.seen = m.clock()
	m.mu.Unlock()
	return view
}

// CenterAct runs one whitelisted change against the loopback controller.
// measure reads a bounded counter window on the same loopback controller and
// never opens an external connection. The fixed probe URL is never returned.
func (c *Client) CenterAct(ctx context.Context, op domain.CenterOp) domain.CenterResult {
	if !op.Valid() {
		return domain.CenterResult{Code: "rejected"}
	}
	if op.Kind == "measure" {
		return c.measure(ctx)
	}
	actBudget := 2 * time.Second
	if op.Kind == "refresh" {
		// A provider download on the router outlasts the short action budget.
		actBudget = 25 * time.Second
	}
	actCtx, stop := context.WithTimeout(ctx, actBudget)
	m := memo(c)
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		stop()
		return domain.CenterResult{Code: "unavailable", Reason: "busy"}
	}
	useMemo := m.last.State == domain.Observed && m.last.Providers != nil && m.last.Providers.State == domain.Observed &&
		m.last.Groups != nil && m.last.Groups.State == domain.Observed && m.fresh()
	view, bind := m.last, m.bind
	m.busy = true
	m.mu.Unlock()
	defer func() {
		stop()
		m.mu.Lock()
		m.busy = false
		m.seen = time.Time{}
		m.mu.Unlock()
	}()
	if !useMemo {
		view, bind = centerActionRead(c, actCtx)
		m.mu.Lock()
		m.last = view
		m.bind = bind
		m.mu.Unlock()
		if view.State != domain.Observed {
			reason := view.Reason
			if reason == "" {
				reason = "unavailable"
			}
			return domain.CenterResult{Code: "unavailable", Reason: reason}
		}
	}
	return c.perform(actCtx, op, bind)
}

// measure reads one bounded window from the loopback controller's own
// download counter and pairs it with the freshest known health delay. It
// changes no forwarding, opens no external connection, and never reports a
// value that was not observed.
func (c *Client) measure(ctx context.Context) domain.CenterResult {
	m := memo(c)
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return measureFail("unavailable", "busy")
	}
	m.busy = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.busy = false
		m.seen = time.Time{}
		m.mu.Unlock()
	}()
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	view, _ := c.readCenter(readCtx)
	cancel()
	m.mu.Lock()
	m.last = view
	m.mu.Unlock()
	if view.State != domain.Observed {
		reason := view.Reason
		if reason == "" {
			reason = "unavailable"
		}
		return measureFail(actCode(reason), reason)
	}
	delay := latestDelay(view.Providers)
	windowCtx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	session, why := c.connect(windowCtx)
	if why != "" {
		return measureFail(measureCode(why), why)
	}
	defer session.close()
	bytes, millis, why := trafficWindow(windowCtx, session)
	if why != "" {
		return measureFail(measureCode(why), why)
	}
	at := m.clock().UnixMilli()
	sample := domain.Measured(bytes, millis, delay, domain.MeasureSource, at)
	if sample.State != domain.Observed {
		return measureFail("invalid", "invalid")
	}
	return domain.CenterResult{Code: "ok", Measure: &sample}
}

func measureCode(why string) string {
	switch why {
	case "canceled", "timeout", "invalid", "denied", "too_large", "http_status", "rejected":
		return why
	default:
		return "unavailable"
	}
}

func measureFail(code, reason string) domain.CenterResult {
	sample := domain.MeasureFailure(code)
	return domain.CenterResult{Code: code, Reason: reason, Measure: &sample}
}

// latestDelay returns the freshest known health delay, or nil when none was
// observed. Nothing is inferred from missing health entries.
func latestDelay(providers *domain.CenterProviders) *int {
	if providers == nil || providers.State != domain.Observed {
		return nil
	}
	var delay *int
	var checked int64
	for _, p := range providers.Items {
		for _, h := range p.Health {
			if h.DelayMS == nil || *h.DelayMS <= 0 || *h.DelayMS > 60000 {
				continue
			}
			if delay == nil || h.CheckedMS > checked {
				d := *h.DelayMS
				delay, checked = &d, h.CheckedMS
			}
		}
	}
	return delay
}

// trafficWindow consumes at most two NDJSON samples of the loopback
// controller's /traffic stream and returns the download byte delta over the
// measured millisecond interval. The stream never ends on its own, so the
// socket is always closed when this returns.
func trafficWindow(ctx context.Context, x *exchange) (uint64, int64, string) {
	if x.clipped {
		return 0, 0, "disconnected"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+x.client.addr+"/traffic", nil)
	if err != nil {
		return 0, 0, "invalid"
	}
	req.Header.Set("Authorization", "Bearer "+x.client.token)
	if err := req.Write(x.conn); err != nil {
		return 0, 0, transportReason(ctx)
	}
	x.wire.N = 16 << 10
	resp, err := http.ReadResponse(x.reader, req)
	if err != nil {
		x.conn.Close()
		if x.wire.N == 0 {
			return 0, 0, "too_large"
		}
		return 0, 0, transportReason(ctx)
	}
	defer func() {
		x.conn.Close()
		_ = resp.Body.Close()
	}()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusUnauthorized:
		return 0, 0, "denied"
	default:
		return 0, 0, "http_status"
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.Header.Get("Content-Encoding") != "" {
		return 0, 0, "invalid"
	}
	lines := bufio.NewReaderSize(io.LimitReader(resp.Body, 4096), 1024)
	var prev domain.Traffic
	var at time.Time
	clock := memo(x.client).clock
	for i := 0; i < 2; i++ {
		line, err := lines.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return 0, 0, "too_large"
		}
		if err != nil && !(err == io.EOF && len(line) > 0) {
			return 0, 0, transportReason(ctx)
		}
		var sample trafficReply
		if !utf8.Valid(line) || json.Unmarshal(line, &sample) != nil {
			return 0, 0, "invalid"
		}
		reading := sample.reading()
		if reading.State != domain.Observed || reading.Value == nil {
			reason := reading.Reason
			if reason == "" {
				reason = "invalid"
			}
			return 0, 0, reason
		}
		now := clock()
		if i == 0 {
			prev, at = *reading.Value, now
		} else {
			if reading.Value.DownloadTotal < prev.DownloadTotal {
				return 0, 0, "invalid"
			}
			millis := now.Sub(at).Milliseconds()
			if millis <= 0 || millis > 60000 {
				return 0, 0, "invalid"
			}
			return reading.Value.DownloadTotal - prev.DownloadTotal, millis, ""
		}
		if err == io.EOF {
			return 0, 0, "disconnected"
		}
	}
	return 0, 0, "invalid"
}

func (c *Client) readCenter(ctx context.Context) (domain.CenterStatus, centerBind) {
	session, why := c.connect(ctx)
	if why != "" {
		return domain.CenterStatus{State: domain.Unavailable, Reason: why}, centerBind{}
	}
	out := domain.CenterStatus{State: domain.Observed, Version: "v1.19.35", AtMS: memo(c).clock().UnixMilli()}
	out.Mode = readMode(session)
	providers, pWhy := readProviders(session)
	groups, gWhy := readGroups(session)
	out.Traffic = centerTraffic(session.traffic())
	session.close()
	var bind centerBind
	out.Providers, out.Groups, out.Exit, bind = finishCenter(providers, groups, pWhy, gWhy, c.preferred())
	if out.Exit == nil {
		out.Exit = &domain.CenterExit{State: domain.Unknown}
	}
	lane, why := c.connect(ctx)
	if why != "" {
		out.Connections = &domain.CenterConnections{State: fieldState(why), Reason: why}
		return out, bind
	}
	out.Connections = readConnections(lane)
	lane.close()
	return out, bind
}

func finishCenter(providers []rawProvider, groups []rawGroup, pWhy, gWhy string, prefer map[string]bool) (*domain.CenterProviders, *domain.CenterGroups, *domain.CenterExit, centerBind) {
	if pWhy == "" && gWhy == "" {
		return projectCenter(providers, groups, prefer)
	}
	bind := centerBind{providers: map[string]providerRef{}, nodes: map[string]string{}, groups: map[string]groupRef{}}
	var prov *domain.CenterProviders
	var grp *domain.CenterGroups
	var exit *domain.CenterExit
	if pWhy != "" {
		prov = &domain.CenterProviders{State: fieldState(pWhy), Reason: pWhy}
	} else {
		prov, _, _, bind = projectCenter(providers, nil, prefer)
	}
	if gWhy != "" {
		grp = &domain.CenterGroups{State: fieldState(gWhy), Reason: gWhy}
		exit = &domain.CenterExit{State: domain.Unknown}
	} else {
		var gbind centerBind
		_, grp, exit, gbind = projectCenter(nil, groups, prefer)
		bind.groups = gbind.groups
	}
	return prov, grp, exit, bind
}

func fieldState(why string) domain.State {
	switch why {
	case "invalid", "unsupported", "not_observed", "unresolved", "ambiguous":
		return domain.Unknown
	default:
		return domain.Unavailable
	}
}

func readMode(x *exchange) *domain.CenterField {
	var config struct{ Mode string }
	if why := x.get("/configs", true, 64<<10, &config); why != "" {
		return &domain.CenterField{State: fieldState(why), Reason: why}
	}
	switch config.Mode {
	case "rule", "global", "direct":
		return &domain.CenterField{State: domain.Observed, Value: config.Mode}
	default:
		return &domain.CenterField{State: domain.Unknown, Reason: "unsupported"}
	}
}

func centerTraffic(r domain.Reading[domain.Traffic]) *domain.CenterTraffic {
	if r.State != domain.Observed || r.Value == nil {
		state := r.State
		if state == "" {
			state = domain.Unavailable
		}
		return &domain.CenterTraffic{State: state, Reason: r.Reason}
	}
	return &domain.CenterTraffic{State: domain.Observed, UploadBPS: r.Value.UploadBPS, DownloadBPS: r.Value.DownloadBPS}
}

type centerNodeWire struct {
	Name     string
	Type     string
	Provider *string `json:"provider-name"`
	History  []struct {
		Time  time.Time
		Delay int
	}
}
type centerProviderWire struct {
	Name, Type, VehicleType string
	UpdatedAt               time.Time       `json:"updatedAt"`
	SubscriptionInfo        json.RawMessage `json:"subscriptionInfo"`
	Proxies                 []centerNodeWire
}

// subscriptionQuota projects Mihomo's own Subscription-Userinfo reading onto
// the sanitized center quota contract. Only HTTP providers can report a
// subscription quota; absent, negative, overflowing, or unknown fields collapse
// to no reading rather than a fabricated zero.
func subscriptionQuota(raw json.RawMessage, vehicle string, updated int64) (*domain.CenterUsage, int64) {
	if vehicle != "HTTP" || len(raw) == 0 || len(raw) > 512 {
		return nil, 0
	}
	var info struct {
		Upload, Download, Total, Expire *int64
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&info) != nil || d.Decode(new(any)) != io.EOF || info.Upload == nil || info.Download == nil {
		return nil, 0
	}
	up, down := *info.Upload, *info.Download
	if up < 0 || down < 0 || uint64(up) > math.MaxUint64-uint64(down) {
		return nil, 0
	}
	var total, expire int64
	if info.Total != nil {
		total = *info.Total
		if total < 0 {
			return nil, 0
		}
	}
	if info.Expire != nil {
		expire = *info.Expire
		if expire < 0 || expire > math.MaxInt64/1000 {
			return nil, 0
		}
	}
	used := uint64(up) + uint64(down)
	if used == 0 && total == 0 && expire == 0 {
		return nil, 0
	}
	usage := &domain.CenterUsage{ObservedMS: updated}
	if used > 0 || total > 0 {
		usedCopy := used
		usage.UsedBytes = &usedCopy
	}
	if total > 0 {
		totalCopy := uint64(total)
		usage.TotalBytes = &totalCopy
	}
	if usage.UsedBytes == nil && usage.TotalBytes == nil {
		return nil, 0
	}
	return usage, expire * 1000
}

func readProviders(x *exchange) ([]rawProvider, string) {
	if x.clipped {
		return nil, "disconnected"
	}
	var body struct {
		Providers map[string]centerProviderWire
	}
	if why := x.get("/providers/proxies", true, 512<<10, &body); why != "" {
		return nil, why
	}
	if body.Providers == nil {
		return nil, "invalid"
	}
	if len(body.Providers) > 64 {
		return nil, "too_large"
	}
	out := make([]rawProvider, 0, len(body.Providers))
	for name, p := range body.Providers {
		if name == "" || p.Type != "Proxy" || p.VehicleType != "Compatible" && p.Name != name {
			return nil, "invalid"
		}
		switch p.VehicleType {
		case "HTTP", "File", "Inline", "Compatible":
		default:
			return nil, "unsupported"
		}
		item := rawProvider{name: name, vehicle: p.VehicleType, listed: p.Proxies != nil}
		if !p.UpdatedAt.IsZero() && p.UpdatedAt.UnixMilli() > 0 {
			item.updated = p.UpdatedAt.UnixMilli()
		}
		item.usage, item.expires = subscriptionQuota(p.SubscriptionInfo, p.VehicleType, item.updated)
		if p.Proxies != nil {
			if len(p.Proxies) > 256 {
				return nil, "too_large"
			}
			for _, n := range p.Proxies {
				node := rawNode{name: n.Name, kind: n.Type}
				if n.Provider != nil {
					node.provider = *n.Provider
				}
				if len(n.History) > 0 {
					last := n.History[len(n.History)-1]
					if last.Delay > 0 && last.Delay <= 60000 {
						d := last.Delay
						node.delay = &d
					}
					if !last.Time.IsZero() && last.Time.UnixMilli() > 0 {
						node.checked = last.Time.UnixMilli()
					}
				}
				item.nodes = append(item.nodes, node)
			}
		}
		out = append(out, item)
	}
	return out, ""
}

type centerGroupWire struct {
	Name, Type, Now string
	All             []string
}

func readGroups(x *exchange) ([]rawGroup, string) {
	if x.clipped {
		return nil, "disconnected"
	}
	var body struct {
		Proxies []centerGroupWire
	}
	if why := x.get("/group", true, 256<<10, &body); why != "" {
		return nil, why
	}
	if body.Proxies == nil {
		return nil, "invalid"
	}
	if len(body.Proxies) > 64 {
		return nil, "too_large"
	}
	out := make([]rawGroup, 0, len(body.Proxies))
	seen := map[string]bool{}
	for _, g := range body.Proxies {
		if g.Name == "" || seen[g.Name] || g.All == nil || len(g.All) > 64 || slices.Contains(g.All, "") {
			return nil, "invalid"
		}
		switch g.Type {
		case "Selector", "URLTest", "Fallback", "LoadBalance":
		default:
			return nil, "unsupported"
		}
		seen[g.Name] = true
		out = append(out, rawGroup{name: g.Name, kind: g.Type, now: g.Now, all: append([]string(nil), g.All...)})
	}
	return out, ""
}

func readConnections(x *exchange) *domain.CenterConnections {
	if x.clipped {
		return &domain.CenterConnections{State: domain.Unavailable, Reason: "disconnected"}
	}
	var body struct {
		Connections json.RawMessage
	}
	if why := x.get("/connections", true, 1<<20, &body); why != "" {
		return &domain.CenterConnections{State: fieldState(why), Reason: why}
	}
	n, why := countConnections(body.Connections)
	if why != "" {
		return &domain.CenterConnections{State: fieldState(why), Reason: why}
	}
	return &domain.CenterConnections{State: domain.Observed, Total: &n}
}

func countConnections(raw json.RawMessage) (int, string) {
	if len(raw) == 0 {
		return 0, "invalid"
	}
	if bytes.Equal(raw, []byte("null")) {
		return 0, ""
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return 0, "invalid"
	}
	n := 0
	for dec.More() {
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return 0, "invalid"
		}
		n++
		if n > 4096 {
			return 0, "too_large"
		}
	}
	tok, err = dec.Token()
	if err != nil || tok != json.Delim(']') {
		return 0, "invalid"
	}
	return n, ""
}

func safeID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '_' || r == '.' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func storeName(name string) bool {
	if name == "" || name == "DIRECT" || name == "REJECT" || name == "GLOBAL" || name == "." || name == ".." || len(name) > 256 || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '?' || r == '#' {
			return false
		}
	}
	return true
}

func pathSegment(name string) (string, bool) {
	if !storeName(name) {
		return "", false
	}
	return url.PathEscape(name), true
}

func projectCenter(providers []rawProvider, groups []rawGroup, prefer map[string]bool) (*domain.CenterProviders, *domain.CenterGroups, *domain.CenterExit, centerBind) {
	bind := centerBind{providers: map[string]providerRef{}, nodes: map[string]string{}, groups: map[string]groupRef{}}
	labels := map[string]string{}
	used := map[string]bool{}
	var unmatched []string
	if len(providers) > 64 {
		return &domain.CenterProviders{State: domain.Unavailable, Reason: "too_large"}, nil, nil, bind
	}
	for _, p := range providers {
		if rest, ok := strings.CutPrefix(p.name, "src:"); ok && safeID(rest) && !used[rest] {
			labels[p.name] = rest
			used[rest] = true
			continue
		}
		unmatched = append(unmatched, p.name)
	}
	slices.Sort(unmatched)
	n := 0
	for _, name := range unmatched {
		for n <= 63 && used["p"+strconv.Itoa(n)] {
			n++
		}
		if n > 63 || name == "" {
			return &domain.CenterProviders{State: domain.Unavailable, Reason: "too_large"}, nil, nil, centerBind{}
		}
		id := "p" + strconv.Itoa(n)
		labels[name] = id
		used[id] = true
		n++
	}
	items := make([]domain.CenterProvider, 0, len(providers))
	groupKinds := make(map[string]string, len(groups))
	for _, g := range groups {
		groupKinds[g.name] = g.kind
	}
	nodeNames := map[string]struct{ label string }{}
	nodeDup := map[string]bool{}
	nodeHits := map[string][]nodeHit{}
	providerNames := map[string][]string{}
	for _, p := range providers {
		id := labels[p.name]
		ref := providerRef{name: p.name, vehicle: p.vehicle}
		if storeName(p.name) {
			bind.providers[id] = ref
		}
		item := domain.CenterProvider{ID: id, Status: "missing"}
		switch p.vehicle {
		case "HTTP", "File", "Inline", "Compatible":
			item.Vehicle = p.vehicle
		}
		if p.updated > 0 {
			item.UpdatedMS = p.updated
		}
		if p.usage != nil {
			item.Usage = p.usage
			item.Expires = p.expires
		}
		if !p.listed {
			items = append(items, item)
			continue
		}
		var health []domain.CenterHealth
		for i, node := range p.nodes {
			if p.vehicle == "Compatible" && compatibleNonNode(node, groupKinds) {
				continue
			}
			if !storeName(node.name) {
				continue
			}
			label := id + ":" + strconv.Itoa(i)
			if _, ok := nodeNames[node.name]; ok {
				nodeDup[node.name] = true
			} else {
				nodeNames[node.name] = struct{ label string }{label}
			}
			nodeHits[node.name] = append(nodeHits[node.name], nodeHit{label: label, provider: id})
			providerNames[id] = append(providerNames[id], node.name)
			bind.nodes[label] = node.name
			h := domain.CenterHealth{ID: label, DelayMS: node.delay}
			if node.checked > 0 {
				h.CheckedMS = node.checked
			}
			health = append(health, h)
		}
		count := len(health)
		item.Nodes = &count
		if count == 0 {
			item.Status = "empty"
		} else {
			item.Status = "ready"
			item.Health = health
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b domain.CenterProvider) int { return cmp.Compare(a.ID, b.ID) })
	prov := &domain.CenterProviders{State: domain.Observed, Items: items}

	groupLabels := map[string]string{}
	var public []rawGroup
	for _, g := range groups {
		if !safeID(g.name) {
			continue
		}
		groupLabels[g.name] = g.name
		public = append(public, g)
	}
	gitems := make([]domain.CenterGroup, 0, len(public))
	for _, g := range public {
		members := map[string]string{}
		var autos []string
		for _, member := range g.all {
			switch member {
			case "DIRECT", "REJECT":
				if _, ok := members[member]; ok {
					delete(members, member)
					continue
				}
				members[member] = member
			default:
				if other, ok := groupLabels[member]; ok && other != "" {
					if prev, exists := members[other]; exists && prev != member {
						delete(members, other)
					} else if !exists {
						members[other] = member
					}
					for _, candidate := range groups {
						if candidate.name == member && candidate.kind == "URLTest" {
							autos = append(autos, member)
						}
					}
					continue
				}
				if nodeDup[member] {
					if label := nodeInGroup(member, g.all, nodeHits, providerNames, prefer); label != "" {
						members[label] = member
					}
					continue
				}
				if found, ok := nodeNames[member]; ok {
					if prev, exists := members[found.label]; exists && prev != member {
						delete(members, found.label)
						continue
					}
					members[found.label] = member
				}
			}
		}
		auto := ""
		if len(autos) >= 1 {
			auto = autos[0]
		}
		if storeName(g.name) {
			bind.groups[g.name] = groupRef{name: g.name, kind: g.kind, auto: auto, members: members}
		}
		now, nowState, _ := resolveNow(g.now, g.name, g.all, groupLabels, nodeNames, nodeDup, nodeHits, providerNames, prefer)
		gitems = append(gitems, domain.CenterGroup{ID: g.name, Kind: g.kind, Members: len(g.all), Now: now, NowState: nowState})
	}
	slices.SortFunc(gitems, func(a, b domain.CenterGroup) int { return cmp.Compare(a.ID, b.ID) })
	grp := &domain.CenterGroups{State: domain.Observed, Items: gitems}
	exit := chooseExit(gitems)
	return prov, grp, exit, bind
}

func compatibleNonNode(node rawNode, groupKinds map[string]string) bool {
	switch node.kind {
	case "Direct", "Reject", "RejectDrop", "Pass", "Compatible":
		return true
	case "Selector", "URLTest", "Fallback", "LoadBalance":
		if node.provider != "" {
			return false
		}
		return len(groupKinds) == 0 || groupKinds[node.name] == node.kind
	default:
		return false
	}
}

type nodeHit struct {
	label, provider string
}

func nodeInGroup(name string, all []string, hits map[string][]nodeHit, providerNames map[string][]string, prefer map[string]bool) string {
	found := hits[name]
	if len(found) == 1 {
		return found[0].label
	}
	if len(found) == 0 || len(all) == 0 {
		return ""
	}
	inGroup := map[string]bool{}
	for _, member := range all {
		inGroup[member] = true
	}
	best, bestScore, ties := "", -1, 0
	seen := map[string]bool{}
	tied := []string{}
	for _, hit := range found {
		if seen[hit.provider] {
			continue
		}
		seen[hit.provider] = true
		score := 0
		for _, node := range providerNames[hit.provider] {
			if inGroup[node] {
				score++
			}
		}
		if score > bestScore {
			best, bestScore, ties = hit.provider, score, 1
			tied = []string{hit.provider}
		} else if score == bestScore {
			ties++
			tied = append(tied, hit.provider)
		}
	}
	if bestScore <= 0 {
		return ""
	}
	if ties != 1 {
		best = ""
		for _, id := range tied {
			if !prefer[id] {
				continue
			}
			if best != "" {
				return ""
			}
			best = id
		}
		if best == "" {
			return ""
		}
	}
	label, count := "", 0
	for _, hit := range found {
		if hit.provider == best {
			label, count = hit.label, count+1
		}
	}
	if count != 1 {
		return ""
	}
	return label
}

func resolveNow(now, self string, all []string, groups map[string]string, nodes map[string]struct{ label string }, dup map[string]bool, hits map[string][]nodeHit, providerNames map[string][]string, prefer map[string]bool) (string, domain.State, string) {
	if now == "" || now == self {
		return "", domain.Unknown, ""
	}
	switch now {
	case "DIRECT":
		return "DIRECT", domain.Observed, "direct"
	case "REJECT":
		return "REJECT", domain.Observed, "reject"
	}
	if label, ok := groups[now]; ok && label != "" {
		if _, node := nodes[now]; node {
			return "", domain.Unknown, ""
		}
		return label, domain.Observed, "group"
	}
	if dup[now] {
		if label := nodeInGroup(now, all, hits, providerNames, prefer); label != "" {
			return label, domain.Observed, "node"
		}
		return "", domain.Unknown, ""
	}
	if found, ok := nodes[now]; ok {
		return found.label, domain.Observed, "node"
	}
	return "", domain.Unknown, ""
}

func chooseExit(groups []domain.CenterGroup) *domain.CenterExit {
	var best *domain.CenterExit
	for _, g := range groups {
		if g.NowState != domain.Observed || g.Now == "" {
			continue
		}
		kind := "group"
		switch g.Now {
		case "DIRECT":
			kind = "direct"
		case "REJECT":
			kind = "reject"
		default:
			if strings.Contains(g.Now, ":") {
				kind = "node"
			}
		}
		candidate := &domain.CenterExit{State: domain.Observed, Group: g.ID, Now: g.Now, Kind: kind}
		if best == nil || kind == "node" && best.Kind != "node" || kind == best.Kind && g.ID < best.Group {
			if best != nil && best.Kind == "node" && kind != "node" {
				continue
			}
			best = candidate
		}
	}
	if best == nil {
		return &domain.CenterExit{State: domain.Unknown}
	}
	return best
}

func (c *Client) perform(ctx context.Context, op domain.CenterOp, bind centerBind) domain.CenterResult {
	session, why := c.connect(ctx)
	if why != "" {
		return domain.CenterResult{Code: "unavailable", Reason: why}
	}
	defer session.close()
	switch op.Kind {
	case "delay":
		return delay(session, op, bind)
	case "refresh":
		return refresh(session, op, bind)
	case "select":
		return selectMember(session, op, bind)
	case "auto":
		return restoreAuto(session, op, bind)
	default:
		return domain.CenterResult{Code: "rejected"}
	}
}

func delay(x *exchange, op domain.CenterOp, bind centerBind) domain.CenterResult {
	if op.Provider != "" {
		p, ok := bind.providers[op.Provider]
		if !ok || p.vehicle != "HTTP" && p.vehicle != "File" && p.vehicle != "Inline" {
			return domain.CenterResult{Code: "rejected"}
		}
		seg, ok := pathSegment(p.name)
		if !ok {
			return domain.CenterResult{Code: "rejected"}
		}
		why := x.round(http.MethodGet, "/providers/proxies/"+seg+"/healthcheck", true, 1024, nil, nil, roundOpts{emptyOK: true})
		if why != "" {
			return domain.CenterResult{Code: actCode(why), Reason: why}
		}
		return domain.CenterResult{Code: "ok"}
	}
	name, ok := bind.nodes[op.Node]
	if !ok {
		return domain.CenterResult{Code: "rejected"}
	}
	seg, ok := pathSegment(name)
	if !ok {
		return domain.CenterResult{Code: "rejected"}
	}
	q := url.Values{}
	q.Set("timeout", "1500")
	q.Set("url", centerProbe)
	var box struct {
		Delay *int `json:"delay"`
	}
	why := x.round(http.MethodGet, "/proxies/"+seg+"/delay?"+q.Encode(), true, 1024, nil, &box, roundOpts{gatewayTimeout: true})
	if why != "" {
		return domain.CenterResult{Code: actCode(why), Reason: why}
	}
	if box.Delay == nil || *box.Delay <= 0 || *box.Delay > 60000 {
		return domain.CenterResult{Code: "invalid"}
	}
	d := *box.Delay
	return domain.CenterResult{Code: "ok", DelayMS: &d}
}

func refresh(x *exchange, op domain.CenterOp, bind centerBind) domain.CenterResult {
	p, ok := bind.providers[op.Provider]
	if !ok || p.vehicle != "HTTP" {
		return domain.CenterResult{Code: "rejected"}
	}
	seg, ok := pathSegment(p.name)
	if !ok {
		return domain.CenterResult{Code: "rejected"}
	}
	why := x.round(http.MethodPut, "/providers/proxies/"+seg, true, 1024, nil, nil, roundOpts{emptyOK: true})
	if why != "" {
		return domain.CenterResult{Code: actCode(why), Reason: why}
	}
	return domain.CenterResult{Code: "ok"}
}

func selectMember(x *exchange, op domain.CenterOp, bind centerBind) domain.CenterResult {
	g, ok := bind.groups[op.Group]
	if !ok || g.kind != "Selector" {
		return domain.CenterResult{Code: "rejected"}
	}
	member, ok := g.members[op.Node]
	if !ok {
		return domain.CenterResult{Code: "rejected"}
	}
	return putName(x, g.name, member)
}

func restoreAuto(x *exchange, op domain.CenterOp, bind centerBind) domain.CenterResult {
	g, ok := bind.groups[op.Group]
	if !ok || g.kind != "Selector" || g.auto == "" {
		return domain.CenterResult{Code: "rejected"}
	}
	return putName(x, g.name, g.auto)
}

func putName(x *exchange, group, member string) domain.CenterResult {
	gseg, ok := pathSegment(group)
	if !ok || !storeName(member) && member != "DIRECT" && member != "REJECT" {
		return domain.CenterResult{Code: "rejected"}
	}
	if member != "DIRECT" && member != "REJECT" {
		if _, ok = pathSegment(member); !ok {
			return domain.CenterResult{Code: "rejected"}
		}
	}
	body, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: member})
	if err != nil || len(body) > 512 {
		return domain.CenterResult{Code: "rejected"}
	}
	why := x.round(http.MethodPut, "/proxies/"+gseg, true, 1024, body, nil, roundOpts{emptyOK: true})
	if why != "" {
		return domain.CenterResult{Code: actCode(why), Reason: why}
	}
	flushConnections(x)
	return domain.CenterResult{Code: "ok"}
}

func flushConnections(x *exchange) {
	if !x.clipped {
		if why := x.round(http.MethodDelete, "/connections", true, 1024, nil, nil, roundOpts{emptyOK: true}); why != "disconnected" {
			return
		}
	}
	if x.client == nil {
		return
	}
	fresh, why := x.client.connect(x.ctx)
	if why != "" {
		return
	}
	defer fresh.close()
	_ = fresh.round(http.MethodDelete, "/connections", true, 1024, nil, nil, roundOpts{emptyOK: true})
}

func actCode(why string) string {
	switch why {
	case "timeout", "rejected", "invalid", "denied", "too_large", "http_status":
		return why
	default:
		return "unavailable"
	}
}

type roundOpts struct {
	emptyOK        bool
	gatewayTimeout bool
}

func (x *exchange) round(method, path string, auth bool, limit int, body []byte, dst any, opt roundOpts) (reason string) {
	if x.clipped {
		return "disconnected"
	}
	if !(method == http.MethodGet || method == http.MethodPut || (method == http.MethodDelete && path == "/connections")) || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " \r\n") {
		return "invalid"
	}
	var payload io.Reader
	if len(body) > 0 {
		payload = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(x.ctx, method, "http://"+x.client.addr+path, payload)
	if err != nil {
		return "invalid"
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+x.client.token)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if err = req.Write(x.conn); err != nil {
		return transportReason(x.ctx)
	}
	x.wire.N = 16 << 10
	resp, err := http.ReadResponse(x.reader, req)
	if err != nil {
		x.conn.Close()
		if x.wire.N == 0 {
			x.clipped = true
			return "too_large"
		}
		return transportReason(x.ctx)
	}
	x.wire.N = int64(limit) + (16 << 10)
	defer func() {
		if resp.Close || path == "/traffic" {
			x.conn.Close()
		}
		err := resp.Body.Close()
		unusable := resp.Close || err != nil || x.reader.Buffered() != 0
		x.clipped = x.clipped || x.wire.N == 0 || unusable
		if unusable || x.clipped {
			x.conn.Close()
		}
	}()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "redirect"
	case !auth && resp.StatusCode == http.StatusOK:
		return "unprotected"
	case resp.StatusCode == http.StatusForbidden || auth && resp.StatusCode == http.StatusUnauthorized:
		return "denied"
	case opt.emptyOK && resp.StatusCode == http.StatusNoContent:
		return ""
	case opt.gatewayTimeout && (resp.StatusCode == http.StatusGatewayTimeout || resp.StatusCode == http.StatusRequestTimeout):
		return "timeout"
	case !auth && resp.StatusCode != http.StatusUnauthorized || auth && resp.StatusCode != http.StatusOK:
		return "http_status"
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.Header.Get("Content-Encoding") != "" {
		return "invalid"
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if len(data) > limit {
		return "too_large"
	}
	if err != nil {
		return transportReason(x.ctx)
	}
	if dst == nil || !utf8.Valid(data) || json.Unmarshal(data, dst) != nil {
		return "invalid"
	}
	return ""
}
