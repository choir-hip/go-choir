package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/filecas"
)

// maxChunkBytes bounds one sealed chunk read: the platform accepts 8 MiB.
const maxChunkBytes = 8<<20 + 1

var (
	_ ChunkStore    = HTTPChunks{}
	_ RootRegistrar = HTTPChunks{}
)

// HTTPChunks is the ChunkStore over the platform's file CAS routes, on the
// guest's authenticated connection (the same routes file sync uses).
type HTTPChunks struct {
	BaseURL    string
	ComputerID string
	// Capability returns the bearer token for the guest's platform calls.
	Capability func(context.Context) (string, error)
	Client     *http.Client
}

func (h HTTPChunks) client() *http.Client {
	if h.Client != nil {
		return h.Client
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func (h HTTPChunks) request(ctx context.Context, method, digest string, body io.Reader) (*http.Request, error) {
	endpoint := strings.TrimRight(h.BaseURL, "/") + "/internal/computers/files/chunks/" + digest + "?computer_id=" + url.QueryEscape(h.ComputerID)
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	if h.Capability != nil {
		token, err := h.Capability(ctx)
		if err != nil {
			return nil, fmt.Errorf("capability: %w", err)
		}
		if strings.TrimSpace(token) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
		}
	}
	return req, nil
}

// PutChunk stores one sealed chunk. The route is immutable and idempotent.
func (h HTTPChunks) PutChunk(ctx context.Context, digest string, sealed []byte) error {
	req, err := h.request(ctx, http.MethodPut, digest, bytes.NewReader(sealed))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := h.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// HasChunk asks the host whether the computer's own namespace holds the chunk
// (HEAD on the chunk route; the host also claims it against the sweep's grace
// window). 200 is held, 404 is not; anything else, including an older host
// that does not know HEAD, is an error and the caller uploads.
func (h HTTPChunks) HasChunk(ctx context.Context, digest string) (bool, error) {
	req, err := h.request(ctx, http.MethodHead, digest, nil)
	if err != nil {
		return false, err
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("status %d", resp.StatusCode)
}

// HoldsChunks asks the host, in one request, which of the digests (at most
// filecas.HeldChunksBatch) the computer's namespace holds; the host claims each
// held chunk as HEAD does. This is the one place that handles an older host: if
// the route is not there (filecas.ErrHeldChunksUnsupported) it probes one chunk
// per request with HEAD, stopping at the first failure. A newer host is asked
// again at the next call, so a home that is updated is used at once.
func (h HTTPChunks) HoldsChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return h.askChunks(ctx, digests, captureInventory)
}

// An inventory dial was refused near a host restart 18 minutes into a page
// stream. Repeat only that unconnected probe, once, using the first PUT
// backoff. Keep the same guest, batch and deadline. A response (including
// refusal), a capability failure and a restore probe never take this path.
func captureInventory(ctx context.Context, client *http.Client, base, computer, token string, digests []string) (map[string]bool, error) {
	held, err := filecas.HeldChunks(ctx, client, base, computer, token, digests)
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" || !errors.Is(op.Err, syscall.ECONNREFUSED) {
		return held, err
	}
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-time.After(putBackoff):
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return filecas.HeldChunks(ctx, client, base, computer, token, digests)
}

// RestorableChunks is HoldsChunks for a restore: it also counts what the host
// can read back from S3.
func (h HTTPChunks) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return h.askChunks(ctx, digests, filecas.RestorableChunks)
}

func (h HTTPChunks) askChunks(ctx context.Context, digests []string, ask func(context.Context, *http.Client, string, string, string, []string) (map[string]bool, error)) (map[string]bool, error) {
	token := ""
	if h.Capability != nil {
		var err error
		if token, err = h.Capability(ctx); err != nil {
			return nil, fmt.Errorf("capability: %w", err)
		}
	}
	held, err := ask(ctx, h.client(), h.BaseURL, h.ComputerID, token, digests)
	if !errors.Is(err, filecas.ErrHeldChunksUnsupported) {
		return held, err
	}
	held = make(map[string]bool, len(digests))
	for _, digest := range digests {
		has, err := h.HasChunk(ctx, digest)
		if err != nil {
			return nil, err
		}
		if has {
			held[digest] = true
		}
	}
	return held, nil
}

// RegisterSnapshotRoot declares the snapshot's chunk digests to the platform
// in plaintext (digests are not content), so the file-CAS chunk sweep keeps
// them live; the manifest itself is sealed in the snapshot_recorded event.
func (h HTTPChunks) RegisterSnapshotRoot(ctx context.Context, root string, headSequence uint64, chunks []string) error {
	body, err := json.Marshal(map[string]any{"computer_id": h.ComputerID, "root": root, "head_sequence": headSequence, "chunks": chunks})
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(h.BaseURL, "/") + "/internal/computers/files/snapshot-root"
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if h.Capability != nil {
		token, err := h.Capability(ctx)
		if err != nil {
			return fmt.Errorf("capability: %w", err)
		}
		if strings.TrimSpace(token) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
		}
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	reason, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusGone {
		// The computer was destroyed: not retryable, and not a missing chunk.
		return fmt.Errorf("%w (%s)", ErrSnapshotComputerDeleted, strings.TrimSpace(string(reason)))
	}
	if resp.StatusCode == http.StatusConflict {
		// The host does not hold a chunk the root names: this attempt
		// recorded nothing, and the next one re-probes and re-uploads it.
		var apiErr struct {
			Error string `json:"error"`
		}
		if _ = json.Unmarshal(reason, &apiErr); strings.TrimSpace(apiErr.Error) != "" {
			return fmt.Errorf("%w: %s", ErrSnapshotChunkMissing, strings.TrimSpace(apiErr.Error))
		}
		return fmt.Errorf("%w (the host answered 409 without a reason)", ErrSnapshotChunkMissing)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// GetChunk fetches one sealed chunk.
func (h HTTPChunks) GetChunk(ctx context.Context, digest string) ([]byte, error) {
	req, err := h.request(ctx, http.MethodGet, digest, nil)
	if err != nil {
		return nil, err
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChunkBytes))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) >= maxChunkBytes {
		return nil, fmt.Errorf("chunk %s has an invalid size %d", digest, len(data))
	}
	return data, nil
}

// ErrSnapshotChunkMissing is the host's refusal of a snapshot root whose
// chunks it does not hold.
var ErrSnapshotChunkMissing = errors.New("snapshot root refused: the host does not hold a chunk it names")

// ErrSnapshotComputerDeleted is the host's refusal of a snapshot root for a
// computer whose tape is archived or deleted: not retryable.
var ErrSnapshotComputerDeleted = errors.New("snapshot root refused: the computer was destroyed")
