package historyread

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
)

// historyLookupMaxResponseBytes bounds one opaque record response: a maximum
// encrypted payload (64 MiB) plus base64 JSON expansion and the two receipts.
const historyLookupMaxResponseBytes = 96 << 20

// HTTPHostLookup is the production guest transport for the authorized opaque
// history lookup. It sends only the computer id and one opaque handle through
// the guest's existing capability-authenticated corpusd client; it never sends
// a logical identity, run id, owner or host path. The guest still verifies
// every returned byte, receipt and decrypted payload itself in VerifyRecord.
type HTTPHostLookup struct {
	client *computerevent.HTTPClient
}

func NewHTTPHostLookup(client *computerevent.HTTPClient) (*HTTPHostLookup, error) {
	if client == nil {
		return nil, errors.New("history read: authorized host client is required")
	}
	return &HTTPHostLookup{client: client}, nil
}

func (l *HTTPHostLookup) Lookup(ctx context.Context, computerID, token string) (*historyarchive.VerifiedRecord, error) {
	if l == nil || l.client == nil {
		return nil, fmt.Errorf("%w: host lookup transport is not configured", historyarchive.ErrUnavailable)
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || strings.TrimSpace(token) == "" {
		return nil, historyarchive.ErrNotFound
	}
	if _, ok := historyarchive.RecordDigestFromHandle(token); !ok {
		return nil, historyarchive.ErrNotFound
	}
	query := url.Values{}
	query.Set("computer_id", computerID)
	query.Set("handle", token)
	var record historyarchive.VerifiedRecord
	status, err := l.client.AuthorizedGET(ctx, "/internal/computers/events/history?"+query.Encode(), &record, historyLookupMaxResponseBytes)
	if err != nil {
		switch status {
		case 403:
			return nil, fmt.Errorf("%w: host refused history capability", historyarchive.ErrForbidden)
		case 404:
			return nil, fmt.Errorf("%w: host does not hold the opaque handle", historyarchive.ErrNotFound)
		case 503:
			return nil, fmt.Errorf("%w: host history record unavailable: %v", historyarchive.ErrUnavailable, err)
		case 500:
			return nil, fmt.Errorf("%w: host history record corrupt: %v", historyarchive.ErrCorrupt, err)
		default:
			if status == 0 {
				return nil, fmt.Errorf("%w: host lookup transport: %v", historyarchive.ErrUnavailable, err)
			}
			return nil, fmt.Errorf("%w: host lookup status %d: %v", historyarchive.ErrUnavailable, status, err)
		}
	}
	if record.Locator.ComputerID != computerID {
		return nil, fmt.Errorf("%w: host record computer mismatch", historyarchive.ErrCorrupt)
	}
	return &record, nil
}
