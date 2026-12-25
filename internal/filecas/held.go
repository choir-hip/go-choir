package filecas

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// HeldChunksBatch is how many digests one held-chunks request asks about. The
// host accepts 4096 (platform maxHeldChunkDigests); the client asks about a
// quarter of that, so one request is about 70 KB and the host's stat loop is
// short.
const HeldChunksBatch = 1024

// ErrHeldChunksUnsupported: the host does not have the batch route: an older
// home answers 404 or 405, an older relay answers 403 with the code
// "service_restricted" (siterelay.RefusalFor) for a route it does not carry.
// Any other 403 is a refusal of this guest, not an old host.
// The caller falls back to what it did before, once, and does not retry the
// batch in a loop. A refusal such as 503 is not this error.
var ErrHeldChunksUnsupported = errors.New("the host has no batch held-chunks route")

// HeldChunks asks the host which of the digests the computer's namespace holds
// (the batch form of HEAD on a chunk; the host claims each held chunk), in
// requests of HeldChunksBatch digests. The result lists the held ones.
func HeldChunks(ctx context.Context, client *http.Client, baseURL, computerID, bearer string, digests []string) (map[string]bool, error) {
	return heldChunks(ctx, client, baseURL, computerID, bearer, digests, "")
}

// RestorableChunks is HeldChunks for a restore: it also counts the chunks the
// host can read back from S3 (an older restore point). An uploader must not use
// it. A host that does not know the question answers with what it holds.
func RestorableChunks(ctx context.Context, client *http.Client, baseURL, computerID, bearer string, digests []string) (map[string]bool, error) {
	return heldChunks(ctx, client, baseURL, computerID, bearer, digests, "?cold=1")
}

func heldChunks(ctx context.Context, client *http.Client, baseURL, computerID, bearer string, digests []string, query string) (map[string]bool, error) {
	held := make(map[string]bool)
	for start := 0; start < len(digests); start += HeldChunksBatch {
		end := min(start+HeldChunksBatch, len(digests))
		body, err := json.Marshal(map[string]any{"computer_id": computerID, "digests": digests[start:end]})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/internal/computers/files/held-chunks"+query, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(bearer) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearer))
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			return nil, ErrHeldChunksUnsupported
		case http.StatusForbidden:
			var refusal struct {
				Code string `json:"code"`
			}
			if json.Unmarshal(data, &refusal) == nil && refusal.Code == "service_restricted" {
				return nil, ErrHeldChunksUnsupported
			}
			return nil, fmt.Errorf("held chunks: refused (status 403)")
		default:
			return nil, fmt.Errorf("held chunks: status %d", resp.StatusCode)
		}
		if readErr != nil {
			return nil, readErr
		}
		var out struct {
			Held []string `json:"held"`
			Cold []string `json:"cold"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("held chunks: %w", err)
		}
		asked := make(map[string]struct{}, end-start)
		for _, d := range digests[start:end] {
			asked[d] = struct{}{}
		}
		for _, d := range append(out.Held, out.Cold...) {
			if _, ok := asked[d]; ok { // an extra the host lists is ignored
				held[d] = true
			}
		}
	}
	return held, nil
}
