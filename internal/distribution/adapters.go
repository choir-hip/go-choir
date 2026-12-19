package distribution

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// PublishRequest is what a CutPublisher receives. Only the platform service
// calls it, and only after corpusd has recorded a verified
// owneract.ActDistributionPublish approval for this exact draft version and
// platform.
type PublishRequest struct {
	OwnerID      string
	DraftID      string
	VersionHash  string
	Platform     string
	Cut          DistributionCut
	Draft        DistributionDraft
	ApprovedBy   string
	ApprovalTime string
}

// PublishResult is a platform post reference plus optional server-side ids
// the publisher created (a maild draft id for newsletter, a rendered card
// asset for card).
type PublishResult struct {
	PublishedRef PublishedRef
	MailDraftID  string
	Card         *CardAsset
}

// CutPublisher is one platform adapter. Unconfigured returns an error that
// wraps ErrNotConfigured (typed 503) and must never report false success.
type CutPublisher interface {
	Platform() string
	Configured() bool
	Publish(ctx context.Context, req PublishRequest) (PublishResult, error)
}

// ComposePostText builds the exact text an adapter sends from a cut: body,
// then hashtags and a missing link while the platform bound has room. The
// draft validator already bounded body_text itself.
func ComposePostText(cut DistributionCut, maxChars int) string {
	text := strings.TrimSpace(cut.BodyText)
	if text == "" {
		text = strings.TrimSpace(cut.Headline)
	}
	appendPart := func(part string) {
		part = strings.TrimSpace(part)
		if part == "" || strings.Contains(text, part) {
			return
		}
		candidate := text
		if candidate != "" {
			candidate += "\n"
		}
		candidate += part
		if maxChars <= 0 || len([]rune(candidate)) <= maxChars {
			text = candidate
		}
	}
	for _, tag := range cut.Hashtags {
		appendPart(tag)
	}
	if cut.LinkURL != "" {
		appendPart(cut.LinkURL)
	}
	if maxChars > 0 {
		r := []rune(text)
		if len(r) > maxChars {
			text = string(r[:maxChars])
		}
	}
	return text
}

// BoundedHTTPClient returns the host-side platform adapter client: strict
// timeout, no redirects (a redirect could leak the bearer token), no proxy
// from the environment.
func BoundedHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// MaxAdapterResponseBytes caps every platform adapter response body.
const MaxAdapterResponseBytes = 256 << 10

// AdapterError is a sanitized error: it carries the platform, HTTP status
// and a short safe reason, never the response body, headers, token or URL
// query that could contain a credential.
type AdapterError struct {
	Platform string
	Status   int
	Reason   string
}

func (e *AdapterError) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s publish failed: HTTP %d %s", e.Platform, e.Status, e.Reason)
	}
	return fmt.Sprintf("%s publish failed: %s", e.Platform, e.Reason)
}

// ReadBoundedResponse drains at most MaxAdapterResponseBytes and reports a
// typed sanitized error on oversize or read failure.
func ReadBoundedResponse(platform string, resp *http.Response) ([]byte, error) {
	if resp == nil {
		return nil, &AdapterError{Platform: platform, Reason: "no response"}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxAdapterResponseBytes+1))
	if err != nil {
		return nil, &AdapterError{Platform: platform, Status: resp.StatusCode, Reason: "response read failed"}
	}
	if len(raw) > MaxAdapterResponseBytes {
		return nil, &AdapterError{Platform: platform, Status: resp.StatusCode, Reason: "response too large"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &AdapterError{Platform: platform, Status: resp.StatusCode, Reason: "upstream refused"}
	}
	return raw, nil
}

// IsNotConfigured reports whether err is the typed unconfigured refusal.
func IsNotConfigured(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotConfigured) {
		return true
	}
	var nce *NotConfiguredError
	return errors.As(err, &nce)
}

// NowStamp formats now as canonical UTC RFC3339.
func NowStamp(now time.Time) string { return now.UTC().Format(time.RFC3339) }

// SanitizedError strips control characters and bounds an error string for
// storage/response. Adapters already return sanitized errors.
func SanitizedError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == '\r' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, err.Error())
	if len(s) > 300 {
		s = s[:300]
	}
	return strings.TrimSpace(s)
}
