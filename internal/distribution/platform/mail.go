package distplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// MailConfig configures the newsletter publisher, which reuses maild's draft
// and send API as the sole sender. SourceKind is always distribution_draft
// and SourceRef the distribution draft id.
type MailConfig struct {
	MaildURL string
}

// MailPublisher creates (or reuses) a maild draft with
// SourceKind=distribution_draft, SourceRef=<draft id>, then sends it with the
// real maild version hash. The host call carries loopback hostauth and
// X-Authenticated-User, which maild treats as the owner session; never from
// a guest.
type MailPublisher struct {
	cfg    MailConfig
	client *http.Client
	now    func() time.Time
}

func NewMailPublisher(cfg MailConfig) *MailPublisher {
	cfg.MaildURL = strings.TrimRight(strings.TrimSpace(cfg.MaildURL), "/")
	return &MailPublisher{cfg: cfg, client: distribution.BoundedHTTPClient(30 * time.Second), now: time.Now}
}

func (p *MailPublisher) Platform() string { return distribution.PlatformNewsletter }

func (p *MailPublisher) Configured() bool { return strings.TrimSpace(p.cfg.MaildURL) != "" }

type maildDraftResponse struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	VersionHash string `json:"version_hash"`
}

func (p *MailPublisher) maildRequest(ctx context.Context, method, path, ownerID string, body any, out any) (int, error) {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return 0, err
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, p.cfg.MaildURL+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set("X-Authenticated-User", ownerID)
	httpReq.Header.Set("X-Internal-Caller", "true")
	hostauth.MarkInternal(httpReq)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return 0, &distribution.AdapterError{Platform: p.Platform(), Reason: "maild unreachable"}
	}
	respBody, err := distribution.ReadBoundedResponse(p.Platform(), resp)
	if err != nil {
		return resp.StatusCode, err
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return resp.StatusCode, &distribution.AdapterError{Platform: p.Platform(), Status: resp.StatusCode, Reason: "maild response invalid"}
		}
	}
	return resp.StatusCode, nil
}

func (p *MailPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	if !p.Configured() {
		return out, &distribution.NotConfiguredError{Platform: p.Platform()}
	}
	cut := req.Cut
	draftID := strings.TrimSpace(cut.MailDraftID)
	mailVersionHash := ""
	if draftID != "" {
		var existing maildDraftResponse
		status, err := p.maildRequest(ctx, http.MethodGet, "/api/email/drafts/"+draftID, req.OwnerID, nil, &existing)
		if err != nil {
			return out, err
		}
		if status != http.StatusOK || existing.ID == "" || existing.VersionHash == "" {
			return out, &distribution.AdapterError{Platform: p.Platform(), Status: status, Reason: "existing maild draft unreadable"}
		}
		if existing.Status == "sent" {
			return out, &distribution.AdapterError{Platform: p.Platform(), Status: status, Reason: "maild draft already sent"}
		}
		mailVersionHash = existing.VersionHash
	} else {
		to := cleanMailAddresses(cut.ToAddresses)
		if len(to) == 0 {
			return out, &distribution.AdapterError{Platform: p.Platform(), Reason: "newsletter cut has no to_addresses"}
		}
		subject := strings.TrimSpace(cut.Headline)
		if subject == "" {
			subject = strings.TrimSpace(req.Draft.Source.Title)
		}
		if subject == "" {
			subject = "Choir newsletter"
		}
		textBody := strings.TrimSpace(cut.BodyText)
		if textBody == "" {
			textBody = subject
		}
		createReq := map[string]any{
			"to_addresses": to,
			"subject":      subject,
			"text_body":    textBody,
			"source_kind":  "distribution_draft",
			"source_ref":   req.DraftID,
		}
		var created maildDraftResponse
		status, err := p.maildRequest(ctx, http.MethodPost, "/api/email/drafts", req.OwnerID, createReq, &created)
		if err != nil {
			return out, err
		}
		if status != http.StatusCreated || created.ID == "" || created.VersionHash == "" {
			return out, &distribution.AdapterError{Platform: p.Platform(), Status: status, Reason: "maild draft create failed"}
		}
		draftID = created.ID
		mailVersionHash = created.VersionHash
	}
	var sent struct {
		Status            string `json:"status"`
		MessageID         string `json:"message_id"`
		ProviderMessageID string `json:"provider_message_id"`
	}
	status, err := p.maildRequest(ctx, http.MethodPost, "/api/email/drafts/"+draftID+"/send", req.OwnerID, map[string]string{"version_hash": mailVersionHash}, &sent)
	if err != nil {
		return out, err
	}
	if status != http.StatusAccepted {
		return out, &distribution.AdapterError{Platform: p.Platform(), Status: status, Reason: "maild send failed"}
	}
	postID := strings.TrimSpace(sent.ProviderMessageID)
	if postID == "" {
		postID = strings.TrimSpace(sent.MessageID)
	}
	if postID == "" {
		postID = draftID
	}
	out.MailDraftID = draftID
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: postID,
		URL:            fmt.Sprintf("https://choir.news/?app=email&draft=%s", draftID),
		PublishedAt:    distribution.NowStamp(p.now().UTC()),
	}
	return out, nil
}

func cleanMailAddresses(in []string) []string {
	var out []string
	for _, addr := range in {
		if addr = strings.TrimSpace(addr); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}
