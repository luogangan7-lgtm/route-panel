package provider

import (
	"context"
	"net"
	"net/netip"
	"strings"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

// HTTPApproval binds one explicitly requested plaintext transfer to the same
// source, address, expiry and public destination as the TLS path.
type HTTPApproval HTTPSApproval

func plainAddress(address string) bool {
	return strings.HasPrefix(address, "http://") && validFeedAddress(address, "80")
}

func ResolveHTTPFeed(ctx context.Context, address string, confirmed bool) (netip.Addr, error) {
	ip, problem := ResolveHTTPFeedProblem(ctx, address, confirmed)
	if problem != "" {
		return netip.Addr{}, application.ErrUnavailableCatalog
	}
	return ip, nil
}

func ResolveHTTPFeedProblem(ctx context.Context, address string, confirmed bool) (netip.Addr, FeedProblem) {
	if !confirmed {
		return netip.Addr{}, FeedDenied
	}
	return resolveFeedProblem(ctx, address, plainAddress)
}

func (a HTTPApproval) FetchFeed(ctx context.Context, id domain.SourceID, address string, confirmed bool) (*Feed, error) {
	return a.fetchFeed(ctx, id, address, confirmed, httpsNetwork{dial: new(net.Dialer).DialContext})
}

func (a HTTPApproval) fetchFeed(ctx context.Context, id domain.SourceID, address string, confirmed bool, n httpsNetwork) (*Feed, error) {
	if !confirmed {
		return nil, application.ErrUnavailableCatalog
	}
	return HTTPSApproval(a).receiveFeed(ctx, id, address, n, plainAddress)
}
