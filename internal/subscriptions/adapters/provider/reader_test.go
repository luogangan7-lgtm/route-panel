package provider_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/adapters/provider"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

const node = `{"name":"日本 01","type":"http","server":"127.0.0.1","port":19191}`
const single = `{"proxies":[` + node + `]}`

func response(id domain.SourceID, rev uint64, at int64, body string, info ...string) provider.Reader {
	r := &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
	for _, v := range info {
		r.Header.Add("Subscription-Userinfo", v)
	}
	return provider.Reader{Approved: application.SourceRevision{Source: id, Revision: rev}, ObservedUnixMilli: at, Response: r}
}

func TestRefreshIsBoundToOneResponse(t *testing.T) {
	var home, travel application.SourceObservation
	first := func(id domain.SourceID, o *application.SourceObservation) application.SourceReading {
		r := response(id, 11, 10, single, "upload=0; download=0; total=100; expire=300")
		view, err := o.Refresh(application.SourceRevision{Source: id}, 11, nil, nil, r)
		got, ok := o.LastSuccess()
		if err != nil || !ok || view.CandidateSHA256 != sha256.Sum256([]byte(single)) || got.ContentSHA256 != view.CandidateSHA256 || len(view.Added) != 1 || got.Catalog.Nodes[0] != view.Added[0] ||
			got.Provider.UsedBytes != (application.ByteCount{Known: true}) || got.Provider.TotalBytes != (application.ByteCount{Known: true, Value: 100}) || got.ExpiresUnixMilli != 300000 || got.Local != (application.SubscriptionUsage{}) {
			t.Fatal("incomplete first reading", err, got)
		}
		return got
	}
	h, old := first("home", &home), first("travel", &travel)
	if h.Catalog.Nodes[0] == old.Catalog.Nodes[0] || strings.Contains(fmt.Sprint(old), "日本") || strings.Contains(fmt.Sprint(old), "127.0.0.1") {
		t.Fatal("raw or cross-source identity")
	}
	pools := map[string]application.PoolSnapshot{
		"both":   {MembershipRevision: 4, SourceRevisions: map[domain.SourceID]uint64{"travel": 11, "home": 11}},
		"home":   {MembershipRevision: 7, SourceRevisions: map[domain.SourceID]uint64{"home": 11}},
		"travel": {MembershipRevision: 5, SourceRevisions: map[domain.SourceID]uint64{"travel": 11}},
	}
	target := application.SourceRevision{Source: "travel", Revision: 11}
	active := old.Catalog
	refresh := func(at int64, reader provider.Reader) (application.SubscriptionPreview, error) {
		return travel.Refresh(target, at, &active, pools, reader)
	}
	r := response("travel", 11, 20, single, "Download=13; UPLOAD=7; total=0;")
	view, err := refresh(21, r)
	quota, _ := travel.LastSuccess()
	if err != nil || len(view.AffectedPools) != 0 || !slices.Equal(view.Unchanged, active.Nodes) || view.CandidateSHA256 != old.ContentSHA256 ||
		quota.Provider.UsedBytes != (application.ByteCount{Known: true, Value: 20}) || quota.Provider.TotalBytes != (application.ByteCount{Known: true}) || quota.ExpiresUnixMilli != 0 {
		t.Fatal("quota-only change", view, err)
	}
	if _, err = refresh(23, response("travel", 11, 22, single+"\n")); err != application.ErrStaleRevision {
		t.Fatal("same revision changed bytes", err)
	}
	if _, err = refresh(25, response("travel", 12, 24, single, "expire=1;upload=private")); err != application.ErrUnavailableCatalog {
		t.Fatal("malformed usage replaced the reading", err)
	}
	stale, _ := travel.LastSuccess()
	if !reflect.DeepEqual(stale, quota) || travel.LastSuccessUnixMilli != 21 || travel.LastAttemptError() != err {
		t.Fatal("failure replaced the last success")
	}
	updated := strings.Replace(single, "19191", "19192", 1)
	r = response("travel", 12, 26, updated, "upload=45")
	r.ExpectedSHA256 = sha256.Sum256([]byte(updated))
	r.Response.ContentLength = -1
	view, err = refresh(27, r)
	got, _ := travel.LastSuccess()
	stillHome, _ := home.LastSuccess()
	if err != nil || view.CandidateSHA256 != r.ExpectedSHA256 || len(view.Added) != 1 || !slices.Equal(view.Removed, active.Nodes) || view.Added[0] == active.Nodes[0] ||
		!slices.Equal(view.AffectedPools, []application.PoolRef{{ID: "both", MembershipRevision: 4}, {ID: "travel", MembershipRevision: 5}}) ||
		got.Provider.UsedBytes.Known || got.Provider.TotalBytes.Known || travel.LastFailureUnixMilli != 25 || travel.LastAttemptError() != nil ||
		!reflect.DeepEqual(h, stillHome) || pools["both"].SourceRevisions["travel"] != 11 || active.Revision != 11 {
		t.Fatal("wrong source, evidence or affected pools", view, err)
	}
}

func TestRejectsPartialOrForeignProviderData(t *testing.T) {
	for name, body := range map[string]string{
		"blank":           "",
		"empty":           `{"proxies":[]}`,
		"rules":           strings.Replace(single, "{", `{"rules":[],`, 1),
		"dns":             strings.TrimSuffix(single, "}") + `,"dns":{}}`,
		"controller":      strings.TrimSuffix(single, "}") + `,"external-controller":"private"}`,
		"duplicate list":  strings.TrimSuffix(single, "}") + `,"proxies":[]}`,
		"script":          strings.Replace(single, "19191", "19191,\"script\":\"private\"", 1),
		"duplicate field": strings.Replace(single, "19191", "19191,\"port\":1", 1),
		"case":            strings.Replace(single, "server", "Server", 1),
		"duplicate name":  strings.Replace(single, node, node+","+strings.Replace(node, "http", "socks5", 1), 1),
		"second document": single + single,
		"nonlocal":        strings.Replace(single, "127.0.0.1", "example.invalid", 1),
		"invalid port":    strings.Replace(single, "19191", "65536", 1),
		"credential":      strings.Replace(single, "19191", "19191,\"password\":\"private\"", 1),
		"broken unicode":  strings.Replace(single, "日本", "\xff", 1),
	} {
		t.Run(name, func(t *testing.T) { reject(t, response("home", 1, 10, body)) })
	}
	for _, meta := range [][]string{
		{"upload=1", "total=2"}, {"total=1;TOTAL=2"}, {"expire=9223372036854776"},
		{"download=18446744073709551615;upload=1"}, {"total=-1"}, {"upload=1.5"},
		{"expire=private"}, {"unknown=1"}, {strings.Repeat("0", 1025)},
	} {
		reject(t, response("home", 1, 10, single, meta...))
	}
	for _, edit := range []func(*provider.Reader){
		func(r *provider.Reader) { r.Approved.Source = "travel" },
		func(r *provider.Reader) { r.Response.StatusCode = 206 },
		func(r *provider.Reader) { r.Response.Uncompressed = true },
		func(r *provider.Reader) { r.Response.Header.Set("Content-Encoding", "gzip") },
		func(r *provider.Reader) { r.Response.Header.Set("Content-Range", "bytes 0-22/100") },
		func(r *provider.Reader) { r.Response.ContentLength++ },
		func(r *provider.Reader) { r.Response.ContentLength = -1 },
		func(r *provider.Reader) { r.ExpectedSHA256 = [32]byte{1} },
	} {
		r := response("home", 1, 10, single)
		edit(&r)
		reject(t, r)
	}
}

func reject(t *testing.T, r provider.Reader) {
	t.Helper()
	got, err := r.ReadSubscription("home")
	if err != application.ErrUnavailableCatalog || !reflect.DeepEqual(got, application.SourceReading{}) {
		t.Fatalf("partial result or unredacted error: %+v, %v", got, err)
	}
}

func TestLimitedResponseAndCatalog(t *testing.T) {
	var entries []string
	for i := 0; i < 257; i++ {
		entries = append(entries, strings.Replace(node, "日本 01", fmt.Sprintf("node-%d", i), 1))
	}
	body := func(n int) string { return `{"proxies":[` + strings.Join(entries[:n], ",") + `]}` }
	raw := body(256)
	raw += strings.Repeat(" ", provider.MaxBytes-len(raw))
	got, err := response("home", 1, 10, raw).ReadSubscription("home")
	if err != nil || len(got.Catalog.Nodes) != 256 || got.ContentSHA256 != sha256.Sum256([]byte(raw)) || got.Provider != (application.SubscriptionUsage{}) {
		t.Fatal("lost exact size boundary", err)
	}
	reject(t, response("home", 1, 10, body(257)))
	over := raw + "  "
	src := strings.NewReader(over)
	r := response("home", 1, 10, over)
	r.Response.ContentLength = -1
	r.Response.Body = io.NopCloser(src)
	r.ExpectedSHA256 = sha256.Sum256([]byte(over))
	reject(t, r)
	if src.Len() != 1 {
		t.Fatal("did not stop after the first excess byte")
	}
	r = response("home", 1, 10, single)
	r.Response.Body = io.NopCloser(io.MultiReader(strings.NewReader(single), brokenBody{}))
	reject(t, r)
}

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, fmt.Errorf("private transport error") }

func TestThreeAuthorizedResponsesKeepMembershipExplicit(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := map[string]int{"/home": 4, "/travel": 3, "/spare": 2}[r.URL.Path]
		w.Header().Set("Subscription-Userinfo", fmt.Sprintf("upload=1; download=%d; expire=1000", count))
		var nodes []string
		for i := 0; i < count; i++ {
			nodes = append(nodes, strings.Replace(node, "日本 01", fmt.Sprintf("日本 %02d", i+1), 1))
		}
		fmt.Fprintf(w, `{"proxies":[%s]}`, strings.Join(nodes, ","))
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	state := application.MembershipState{
		Pools:    map[string]application.PoolSnapshot{"both": {MembershipRevision: 6, SourceRevisions: map[domain.SourceID]uint64{"home": 2, "travel": 11}}},
		Eligible: map[domain.SourceID]bool{}, Catalogs: map[domain.SourceID]application.SourceCatalog{},
	}
	read := func(id domain.SourceID, version uint64, count int) {
		t.Helper()
		res, err := client.Get(server.URL + "/" + string(id))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		r := provider.Reader{Approved: application.SourceRevision{Source: id, Revision: version}, ObservedUnixMilli: 101, Response: res}
		var o application.SourceObservation
		view, err := o.Refresh(application.SourceRevision{Source: id}, 102, nil, nil, r)
		got, ok := o.LastSuccess()
		if err != nil || !ok || len(view.Added) != count || got.Provider.UsedBytes != (application.ByteCount{Known: true, Value: uint64(count + 1)}) || !got.UnexpiredAt(102) {
			t.Fatal("unexpected source observation", id, err)
		}
		state.Catalogs[id] = got.Catalog
		state.Eligible[id] = true
	}
	read("home", 2, 4)
	read("travel", 11, 3)
	plan, err := application.PlanPoolMembership(application.PoolRef{ID: "both", MembershipRevision: 6}, state, []domain.SourceID{"home", "travel"})
	if err != nil || len(plan.View().Candidates) != 7 {
		t.Fatal("combined pool", err)
	}
	read("spare", 1, 2)
	got, err := plan.Confirm(state)
	if err != nil || !slices.Equal(got.Candidates, plan.View().Candidates) || len(got.Candidates) != 7 || got.Candidates[0].Source != "home" || got.Candidates[4].Source != "travel" {
		t.Fatal("third source changed selection", err)
	}
	t.Logf("TLS catalogs=4+3+2 selected=%d memberships=%d", len(got.Candidates), len(got.Sources))
}

func TestReaderFallsBackToPublicHostnameWithoutDisposition(t *testing.T) {
	r := response("travel", 11, 20, single, "upload=0;download=0;total=100;expire=300")
	r.Address = "https://sub.example.org:8443/link?token=topsecret"
	got, err := r.ReadSubscription("travel")
	if err != nil || got.SuggestedName != "sub.example.org" || strings.Contains(fmt.Sprintf("%+v", got), "topsecret") {
		t.Fatalf("hostname fallback without Content-Disposition: err=%v suggested=%q", err, got.SuggestedName)
	}
}
