package mihomo

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

type Client struct {
	dialer   net.Dialer
	addr     string
	token    string
	salt     [32]byte
	preferMu sync.Mutex
	prefer   []string
}

func New(port int, token string) (*Client, error) {
	if port < 1 || port > 65535 || len(token) == 0 || len(token) > 2048 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil, errors.New("invalid local controller settings")
	}
	c := &Client{
		addr:  "127.0.0.1:" + strconv.Itoa(port),
		token: token,
	}
	rand.Read(c.salt[:])
	return c, nil
}

// PreferProviders names the subscriptions the running pools actually use.
// Shared node names stay unresolved unless exactly one of those pools owns the tie.
func (c *Client) PreferProviders(ids []string) {
	next := append([]string(nil), ids...)
	c.preferMu.Lock()
	same := len(c.prefer) == len(next)
	if same {
		for i := range next {
			if c.prefer[i] != next[i] {
				same = false
				break
			}
		}
	}
	c.prefer = next
	c.preferMu.Unlock()
	if same {
		return
	}
	m := memo(c)
	m.mu.Lock()
	m.seen = time.Time{}
	m.mu.Unlock()
}

func (c *Client) preferred() map[string]bool {
	c.preferMu.Lock()
	defer c.preferMu.Unlock()
	if len(c.prefer) == 0 {
		return nil
	}
	out := make(map[string]bool, len(c.prefer))
	for _, id := range c.prefer {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

func missing[T any](why string) domain.Reading[T] {
	state := domain.Unavailable
	switch why {
	case "invalid", "unsupported", "not_observed", "unresolved", "ambiguous":
		state = domain.Unknown
	}
	return domain.Reading[T]{State: state, Reason: why}
}

func empty(reason string) domain.Snapshot {
	return domain.Snapshot{
		Source:     "mihomo",
		Controller: missing[string](reason), Mode: missing[string]("not_observed"),
		Groups: missing[[]domain.Group]("not_observed"), Providers: missing[[]domain.Provider]("not_observed"),
		Rules: missing[domain.RuleStats]("not_observed"), Traffic: missing[domain.Traffic]("not_observed"),
		Forwarding: domain.Unknown, EffectiveExit: domain.Unknown, Reachability: domain.Unknown, Privacy: domain.Unknown,
	}
}

func (c *Client) Read(parent context.Context) (s domain.Snapshot) {
	return c.read(parent, false, nil)
}

func ProcessChanged() domain.Snapshot {
	s := empty("process_changed")
	s.AtMS = time.Now().UnixMilli()
	return s
}

// ReadActive is opt-in. An ordinary snapshot never requests connection metadata.
func (c *Client) ReadActive(parent context.Context) domain.Snapshot {
	return c.read(parent, true, nil)
}

// ReadActiveCounters returns per-connection evidence for the caller's in-memory window.
func (c *Client) ReadActiveCounters(ctx context.Context) (domain.Snapshot, []domain.ConnectionCounter, time.Time) {
	var sample counterSample
	s := c.read(ctx, true, &sample)
	return s, sample.records, sample.at
}

func (c *Client) read(parent context.Context, active bool, sample *counterSample) (s domain.Snapshot) {
	budget := 4 * time.Second
	if active {
		budget = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	defer func() { s.AtMS = time.Now().UnixMilli() }()
	session, why := c.connect(ctx)
	if why != "" {
		return empty(why)
	}
	defer session.close()

	if !active {
		s = session.inspect(nil)
		if s.Controller.Reason != "" {
			return s
		}
		if session.clipped {
			s.Traffic = c.liveTraffic(ctx)
		} else {
			s.Traffic = session.traffic()
		}
		if rejected(s.Traffic.Reason) {
			return empty(s.Traffic.Reason)
		}
	} else {
		// Only a verified lane may degrade independently. Preserve the first
		// failed handshake or denial before canceling the other requests.
		var wg sync.WaitGroup
		var failed sync.Once
		var failure string
		start := func(read func(*exchange) string) {
			wg.Go(func() {
				lane, why := c.connect(ctx)
				if why == "" {
					defer lane.close()
					why = read(lane)
					if !rejected(why) {
						return
					}
				}
				failed.Do(func() {
					failure = why
					cancel()
				})
			})
		}
		var rate domain.Reading[domain.Traffic]
		var list connectionList
		var connectionErr string
		start(func(lane *exchange) string {
			rate = lane.traffic()
			return rate.Reason
		})
		start(func(lane *exchange) string {
			list, connectionErr = lane.connections()
			return connectionErr
		})
		var providers proxyReply
		s = session.inspect(&providers)
		if s.Controller.Reason != "" {
			cancel()
		}
		wg.Wait()
		if s.Controller.Reason != "" {
			return empty(s.Controller.Reason)
		}
		if failure != "" {
			return empty(failure)
		}
		s.Traffic = rate
		a := missing[domain.Activity](connectionErr)
		if connectionErr == "" {
			a = domain.Known(c.countExits(list.rows, providers, sample))
			if sample != nil {
				sample.at = list.at
			}
			if len(a.Value.Nodes) > 0 {
				s.EffectiveExit = domain.Observed
			}
		}
		s.Active = &a
	}
	return s
}

func rejected(why string) bool {
	return why == "denied" || why == "unprotected" || why == "unsupported"
}

func (c *Client) liveTraffic(ctx context.Context) domain.Reading[domain.Traffic] {
	session, why := c.connect(ctx)
	if why != "" {
		return missing[domain.Traffic](why)
	}
	defer session.close()
	return session.traffic()
}

func (x *exchange) traffic() domain.Reading[domain.Traffic] {
	var t trafficReply
	if why := x.get("/traffic", true, 1024, &t); why != "" {
		return missing[domain.Traffic](why)
	}
	return t.reading()
}

func (x *exchange) inventory(s *domain.Snapshot) (proxyReply, targets) {
	var p proxyReply
	if why := x.get("/providers/proxies", true, 512<<10, &p); why != "" {
		s.Providers = missing[[]domain.Provider](why)
		return proxyReply{}, nil
	}
	var owners targets
	s.Providers, owners = x.client.providers(p)
	if s.Providers.State != domain.Observed {
		return proxyReply{}, nil
	}
	return p, owners
}

func (session *exchange) inspect(earlyInventory *proxyReply) domain.Snapshot {
	c := session.client
	s := empty("not_observed")
	s.Controller = domain.Known("v1.19.35")
	var owners targets
	if earlyInventory != nil {
		*earlyInventory, owners = session.inventory(&s)
		if s.Providers.Reason == "denied" {
			return empty("denied")
		}
	}
	var config struct{ Mode string }
	if why := session.get("/configs", true, 64<<10, &config); why != "" {
		if why == "denied" {
			return empty(why)
		}
		s.Mode = missing[string](why)
	} else {
		switch config.Mode {
		case "rule", "global", "direct":
			s.Mode = domain.Known(config.Mode)
		default:
			s.Mode = missing[string]("unsupported")
		}
	}

	var groups groupReply
	groupErr := session.get("/group", true, 256<<10, &groups)
	if groupErr == "denied" {
		return empty(groupErr)
	}
	if earlyInventory == nil {
		_, owners = session.inventory(&s)
		if s.Providers.Reason == "denied" {
			return empty("denied")
		}
	}
	if groupErr == "" {
		s.Groups = c.groups(groups, owners)
	} else {
		s.Groups = missing[[]domain.Group](groupErr)
	}

	var rules ruleReply
	if why := session.get("/providers/rules", true, 256<<10, &rules); why != "" {
		if why == "denied" {
			return empty(why)
		}
		s.Rules = missing[domain.RuleStats](why)
	} else {
		s.Rules = rules.stats()
	}

	return s
}

func (c *Client) connect(ctx context.Context) (*exchange, string) {
	host, _, err := net.SplitHostPort(c.addr)
	if err != nil || host != "127.0.0.1" {
		return nil, "invalid"
	}
	conn, err := c.dialer.DialContext(ctx, "tcp4", c.addr)
	if err != nil {
		return nil, transportReason(ctx)
	}
	if tcp, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || tcp.IP == nil || !tcp.IP.IsLoopback() {
		conn.Close()
		return nil, "invalid"
	}
	if source, ok := c.dialer.LocalAddr.(*net.TCPAddr); ok {
		if !conn.LocalAddr().(*net.TCPAddr).IP.Equal(source.IP) || !conn.RemoteAddr().(*net.TCPAddr).IP.Equal(source.IP) {
			conn.Close()
			return nil, "invalid"
		}
	}
	x := &exchange{ctx: ctx, conn: conn, client: c}
	x.stop = context.AfterFunc(ctx, func() { conn.Close() })
	x.wire.R = conn
	x.reader = bufio.NewReader(&x.wire)
	if why := x.authenticate(); why != "" {
		x.close()
		return nil, why
	}
	return x, ""
}

func (x *exchange) close() { x.stop(); x.conn.Close() }

func (x *exchange) authenticate() string {
	var challenge struct{ Message string }
	if why := x.get("/version", false, 1024, &challenge); why != "" {
		return why
	}
	if challenge.Message != "Unauthorized" {
		return "invalid"
	}
	var version struct {
		Meta    bool
		Version string
	}
	if why := x.get("/version", true, 1024, &version); why != "" {
		return why
	}
	if version.Version == "" {
		return "invalid"
	}
	if !version.Meta || strings.TrimPrefix(version.Version, "v") != "1.19.35" {
		return "unsupported"
	}
	return ""
}

func transportReason(ctx context.Context) string {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "timeout"
	case context.Canceled:
		return "canceled"
	default:
		return "disconnected"
	}
}

type exchange struct {
	stop    func() bool
	ctx     context.Context
	conn    net.Conn
	client  *Client
	wire    io.LimitedReader
	reader  *bufio.Reader
	clipped bool
}

func (x *exchange) get(path string, auth bool, limit int, dst any) (reason string) {
	if x.clipped {
		return "disconnected"
	}
	req, err := http.NewRequestWithContext(x.ctx, http.MethodGet, "http://"+x.client.addr+path, nil)
	if err != nil {
		return "invalid"
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+x.client.token)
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
		// ADR 0001: close the socket before Body.Close can drain the unbounded traffic feed.
		if resp.Close || path == "/traffic" {
			x.conn.Close()
		}
		err := resp.Body.Close()
		unusable := resp.Close || err != nil || x.reader.Buffered() != 0
		x.clipped = x.wire.N == 0 || (reason == "too_large" && unusable)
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
	case !auth && resp.StatusCode != http.StatusUnauthorized || auth && resp.StatusCode != http.StatusOK:
		return "http_status"
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.Header.Get("Content-Encoding") != "" {
		return "invalid"
	}
	var data []byte
	if path == "/traffic" {
		data, err = bufio.NewReaderSize(resp.Body, limit).ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return "too_large"
		}
	} else {
		data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		if len(data) > limit {
			return "too_large"
		}
	}
	if err != nil {
		return transportReason(x.ctx)
	}
	if !utf8.Valid(data) || json.Unmarshal(data, dst) != nil {
		return "invalid"
	}
	return ""
}
