package provider

import (
	"context"
	"net"
	"net/netip"
	"regexp"

	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/application"
	"github.com/luogangan7-lgtm/route-panel/internal/subscriptions/domain"
)

// HTTPApproval binds one explicitly requested plaintext transfer to the same
// source, address, expiry and public destination as the TLS path.
type HTTPApproval HTTPSApproval

var plainURL = regexp.MustCompile(`^http://` + feedHost + `(:80)?` + feedPath)

func plainAddress(address string) bool {
	return validFeedAddress(address, plainURL)
}

func ResolveHTTPFeed(ctx context.Context, address string, confirmed bool) (netip.Addr, error) {
	if !confirmed {
		return netip.Addr{}, application.ErrUnavailableCatalog
	}
	return resolveFeed(ctx, address, plainAddress)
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
