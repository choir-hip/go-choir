package vmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// How home trusts what a site answers (checksums, status, image bytes): the
// instruction is signed, the response is not. The peer is authenticated by the
// tunnel: station N2's WireGuard interface (`nix/choir-site-seam.nix`,
// docs/changes/2026-12-02-site-tunnel-and-relay.md) carries one configured peer
// whose public key is the other host's, admits UDP from that peer's address
// only, and drops everything else, so a response on the site's URL comes from
// the site's host. Bytes the site sends are also checked end to end: the image
// is hashed by the target on arrival against the checksum the source gave, and
// a lying source can at worst send a different image under a checksum of its
// own, which is the source host's own data. SiteEndpoints must name the
// tunnel address, never a public one.
//
// SiteClient is a site as the mover reaches it: home's vmctl calling the
// site's vmctl over the tunnel, every request signed (site_instruction.go).
// It implements MoveEndpoint.
type SiteClient struct {
	Site    string
	BaseURL string
	Signer  *InstructionSigner
	HTTP    *http.Client
	// RetryWait is the pause before a signed request is retried after the site
	// said it started after the instruction was issued (default 2 s).
	RetryWait time.Duration
	// Timeout bounds an ordinary call (default 2 minutes); HashTimeout bounds
	// the calls in which the site hashes a whole image (default
	// siteHashTimeout). See timeoutFor.
	Timeout     time.Duration
	HashTimeout time.Duration
}

// ErrSiteRedirect is a site that answered with a redirect: refused, never followed.
var ErrSiteRedirect = errors.New("the site answered with a redirect")

func (c *SiteClient) SiteID() string            { return c.Site }
func (c *SiteClient) MintsOwnCredentials() bool { return false }
func (c *SiteClient) client() *http.Client {
	if c.HTTP != nil {
		// A client the caller supplied never follows a redirect either.
		hc := *c.HTTP
		hc.Timeout = 0 // each call carries its own bound (timeoutFor)
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &hc
	}
	// No redirects: a signed instruction, with the credentials in its body, goes
	// to the address configured for the site and nowhere else.
	// No client-wide timeout: each call carries its own bound (timeoutFor).
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// siteHashTimeout bounds the two calls in which a site hashes a whole image
// before it answers: the checksum, and the finish of a copy. It is a deadline
// for a dead site, sized so that no real image meets it: 128 GiB (the paper's
// image, the largest) at 64 MiB/s is 34 minutes. Under the 2 minutes every
// other call has, any image a host hashes in more than 2 minutes (about
// 40 GiB on these hosts, measured 92 s for 32 GiB on 2026-12-05) could not
// be moved at all.
const siteHashTimeout = 90 * time.Minute

// timeoutFor is how long one call of op may take.
func (c *SiteClient) timeoutFor(op string) time.Duration {
	switch op {
	case "checksum", "image_finish":
		if c.HashTimeout > 0 {
			return c.HashTimeout
		}
		return siteHashTimeout
	}
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 2 * time.Minute
}

// do sends one instructed request and returns the status and body.
func (c *SiteClient) do(ctx context.Context, op, method, path string, q url.Values, mc MoveComputer, epoch int64, body []byte) (int, http.Header, []byte, error) {
	// A site that just restarted refuses, for the clock skew, an instruction
	// issued before it started: "home signs a new one". Each retry is signed
	// again; the wait is bounded by the skew.
	wait := c.RetryWait
	if wait <= 0 {
		wait = 2 * time.Second
	}
	deadline := time.Now().Add(instructionSkew + 10*time.Second)
	for {
		status, h, raw, err := c.doOnce(ctx, op, method, path, q, mc, epoch, body)
		if err != nil || status != http.StatusUnauthorized || answerCode(raw) != CodeIssuedBeforeStart || time.Now().After(deadline) {
			return status, h, raw, err
		}
		select {
		case <-ctx.Done():
			return 0, nil, nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (c *SiteClient) doOnce(ctx context.Context, op, method, path string, q url.Values, mc MoveComputer, epoch int64, body []byte) (int, http.Header, []byte, error) {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeoutFor(op))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	if len(body) > 0 && method != http.MethodPut {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := c.Signer.Sign(req, op, mc.ComputerID, epoch, c.Site, body); err != nil {
		return 0, nil, nil, err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Never followed: a signed instruction goes to the configured address only.
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("%w: %d from %s", ErrSiteRedirect, resp.StatusCode, c.Site)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, siteBodyLimit))
	return resp.StatusCode, resp.Header, raw, err
}

// answerCode is the typed code of a site's error answer ("" when there is none).
func answerCode(raw []byte) string {
	var e vmctlErrorResponse
	_ = json.Unmarshal(raw, &e)
	return e.Code
}

func siteError(status int, raw []byte) error {
	var e vmctlErrorResponse
	_ = json.Unmarshal(raw, &e)
	if e.Error == "" {
		e.Error = strings.TrimSpace(string(raw))
	}
	return fmt.Errorf("site answered %d: %s", status, e.Error)
}

func (c *SiteClient) json(ctx context.Context, op, method, path string, q url.Values, mc MoveComputer, epoch int64, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	status, _, raw, err := c.do(ctx, op, method, path, q, mc, epoch, body)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return siteError(status, raw)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *SiteClient) Preflight(ctx context.Context, mc MoveComputer, epoch int64, need PreflightNeed) (PreflightResult, error) {
	var res PreflightResult
	err := c.json(ctx, "preflight", http.MethodPost, "/internal/site/preflight", nil, mc, epoch, need, &res)
	return res, err
}

func (c *SiteClient) Status(ctx context.Context, mc MoveComputer, epoch int64) (EndpointStatus, error) {
	var st EndpointStatus
	err := c.json(ctx, "status", http.MethodGet, "/internal/site/status", url.Values{"vm_id": {mc.VMID}}, mc, epoch, nil, &st)
	return st, err
}

// StatusWithGuestHealth is Status with the site's read of the guest's /health
// (EndpointStatus.GuestHealth). A site that does not know the question answers
// without it.
func (c *SiteClient) StatusWithGuestHealth(ctx context.Context, mc MoveComputer, epoch int64) (EndpointStatus, error) {
	var st EndpointStatus
	err := c.json(ctx, "status", http.MethodGet, "/internal/site/status", url.Values{"vm_id": {mc.VMID}, "guest_health": {"1"}}, mc, epoch, nil, &st)
	return st, err
}

// QuiesceAndHold stops the computer on the site and holds its image aside under
// the move epoch, as one instructed operation.
func (c *SiteClient) QuiesceAndHold(ctx context.Context, mc MoveComputer, epoch, moveEpoch int64, allowBusy bool) (ImageInfo, error) {
	var info ImageInfo
	status, _, raw, err := c.do(ctx, "quiesce", http.MethodPost, "/internal/site/quiesce", nil, mc, epoch, mustJSON(siteVMRequest{VMID: mc.VMID, AllowBusy: allowBusy, MoveEpoch: moveEpoch}))
	if err != nil {
		return ImageInfo{}, err
	}
	if status == http.StatusConflict && answerCode(raw) == CodeBusy {
		return ImageInfo{}, fmt.Errorf("%w: %s", ErrComputerBusy, siteError(status, raw))
	}
	if status != http.StatusOK {
		return ImageInfo{}, siteError(status, raw)
	}
	return info, json.Unmarshal(raw, &info)
}

func (c *SiteClient) Checksum(ctx context.Context, mc MoveComputer, epoch int64) (string, error) {
	var out struct {
		SHA256 string `json:"sha256"`
	}
	err := c.json(ctx, "checksum", http.MethodPost, "/internal/site/checksum", nil, mc, epoch, siteVMRequest{VMID: mc.VMID}, &out)
	return out.SHA256, err
}

func (c *SiteClient) ReadChunk(ctx context.Context, mc MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	q := url.Values{"vm_id": {mc.VMID}, "offset": {strconv.FormatInt(off, 10)}, "length": {strconv.Itoa(n)}}
	status, h, raw, err := c.do(ctx, "image_read", http.MethodGet, "/internal/site/image/read", q, mc, epoch, nil)
	if err != nil {
		return nil, false, 0, err
	}
	if status != http.StatusOK {
		return nil, false, 0, siteError(status, raw)
	}
	length, err := strconv.Atoi(h.Get("X-Chunk-Length"))
	if err != nil {
		return nil, false, 0, errors.New("site sent a chunk with no length")
	}
	if h.Get("X-Chunk-Hole") == "1" {
		return nil, true, length, nil
	}
	if len(raw) != length {
		return nil, false, 0, fmt.Errorf("site sent %d bytes, said %d", len(raw), length)
	}
	return raw, false, length, nil
}

// ErrWarmUnsupported: the site does not know the warm copy's routes (it runs an
// older version). The move goes on cold.
var ErrWarmUnsupported = errors.New("the site does not know the warm copy's routes")

// warmStatus turns a site's non-OK answer into an error; a 404 is a site that
// does not know the route (the warm routes answer 400, 409 or 5xx for every
// refusal of their own, and never 404).
func warmStatus(status int, raw []byte) error {
	if status == http.StatusNotFound {
		return ErrWarmUnsupported
	}
	return siteError(status, raw)
}

// ReadChunkLive reads the image of a computer that still runs there: a head
// start for the warm copy, never trusted.
func (c *SiteClient) ReadChunkLive(ctx context.Context, mc MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	q := url.Values{"vm_id": {mc.VMID}, "offset": {strconv.FormatInt(off, 10)}, "length": {strconv.Itoa(n)}}
	status, h, raw, err := c.do(ctx, "image_read_live", http.MethodGet, "/internal/site/image/read-live", q, mc, epoch, nil)
	if err != nil {
		return nil, false, 0, err
	}
	if status != http.StatusOK {
		return nil, false, 0, warmStatus(status, raw)
	}
	length, err := strconv.Atoi(h.Get("X-Chunk-Length"))
	if err != nil {
		return nil, false, 0, errors.New("site sent a chunk with no length")
	}
	if h.Get("X-Chunk-Hole") == "1" {
		return nil, true, length, nil
	}
	if len(raw) != length {
		return nil, false, 0, fmt.Errorf("site sent %d bytes, said %d", len(raw), length)
	}
	return raw, false, length, nil
}

// BlockDigests asks the site for the digest of each 64 KiB block of a range.
func (c *SiteClient) BlockDigests(ctx context.Context, mc MoveComputer, epoch int64, incoming bool, imageEpoch, size, off, length int64, live bool) ([]byte, error) {
	q := url.Values{"vm_id": {mc.VMID}, "image_epoch": {strconv.FormatInt(imageEpoch, 10)}, "size": {strconv.FormatInt(size, 10)},
		"offset": {strconv.FormatInt(off, 10)}, "length": {strconv.FormatInt(length, 10)}}
	if incoming {
		q.Set("incoming", "1")
	}
	if live {
		q.Set("live", "1")
	}
	status, _, raw, err := c.do(ctx, "image_digests", http.MethodGet, "/internal/site/image/digests", q, mc, epoch, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, warmStatus(status, raw)
	}
	if int64(len(raw)) != blockCount(length)*32 {
		return nil, fmt.Errorf("site sent %d bytes of digests for %d bytes of image", len(raw), length)
	}
	return raw, nil
}

// WriteBlocks rewrites blocks of the complete incoming image on the site.
func (c *SiteClient) WriteBlocks(ctx context.Context, mc MoveComputer, epoch, size int64, blocks []BlockWrite) error {
	q := url.Values{"vm_id": {mc.VMID}, "size": {strconv.FormatInt(size, 10)}}
	status, _, raw, err := c.do(ctx, "image_write_blocks", http.MethodPut, "/internal/site/image/write-blocks", q, mc, epoch, encodeBlockWrites(blocks))
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return warmStatus(status, raw)
	}
	return nil
}

func (c *SiteClient) ImageReceived(ctx context.Context, mc MoveComputer, epoch, size int64) (int64, error) {
	var out struct {
		Received int64 `json:"received"`
	}
	err := c.json(ctx, "image_received", http.MethodGet, "/internal/site/image/received", url.Values{"vm_id": {mc.VMID}, "size": {strconv.FormatInt(size, 10)}}, mc, epoch, nil, &out)
	return out.Received, err
}

func (c *SiteClient) WriteChunk(ctx context.Context, mc MoveComputer, epoch, size, off int64, data []byte, hole bool, n int64) error {
	q := url.Values{"vm_id": {mc.VMID}, "size": {strconv.FormatInt(size, 10)}, "offset": {strconv.FormatInt(off, 10)}}
	if hole {
		q.Set("hole", "1")
		q.Set("length", strconv.FormatInt(n, 10))
		data = nil
	}
	status, _, raw, err := c.do(ctx, "image_write", http.MethodPut, "/internal/site/image/write", q, mc, epoch, data)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return siteError(status, raw)
	}
	return nil
}

func (c *SiteClient) FinishImage(ctx context.Context, mc MoveComputer, epoch, size int64, sha string) error {
	status, _, raw, err := c.do(ctx, "image_finish", http.MethodPost, "/internal/site/image/finish", nil, mc, epoch,
		mustJSON(siteFinishRequest{VMID: mc.VMID, Size: size, SHA256: sha}))
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnprocessableEntity:
		return ErrChecksumMismatch
	}
	return siteError(status, raw)
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func (c *SiteClient) Start(ctx context.Context, spec StartSpec) error {
	return c.json(ctx, "start", http.MethodPost, "/internal/site/start", nil, spec.Computer, spec.PlacementEpoch, spec, nil)
}

func (c *SiteClient) Stop(ctx context.Context, mc MoveComputer, epoch int64) error {
	return c.json(ctx, "stop", http.MethodPost, "/internal/site/stop", nil, mc, epoch, siteVMRequest{VMID: mc.VMID}, nil)
}

// StopForRestart is the planned stop of a refresh in place, of the one boot
// named: the site leaves no stop floor, so a start at this placement epoch
// follows. A busy guest is
// ErrComputerBusy unless allowBusy.
func (c *SiteClient) StopForRestart(ctx context.Context, mc MoveComputer, epoch, bootEpoch int64, target string, allowBusy bool) error {
	status, _, raw, err := c.do(ctx, "stop_for_restart", http.MethodPost, "/internal/site/stop-for-restart", nil, mc, epoch, mustJSON(siteVMRequest{VMID: mc.VMID, AllowBusy: allowBusy, Target: target, BootEpoch: bootEpoch}))
	if err != nil {
		return err
	}
	if status == http.StatusConflict && answerCode(raw) == CodeBusy {
		return fmt.Errorf("%w: %s", ErrComputerBusy, siteError(status, raw))
	}
	if status != http.StatusOK {
		return siteError(status, raw)
	}
	return nil
}

// StopIfUnwritable is StopForRestart of a guest that answers that its disk is
// read-only, and of no other. A site built before it refuses the request (and
// reports no such disk).
func (c *SiteClient) StopIfUnwritable(ctx context.Context, mc MoveComputer, epoch, bootEpoch int64) error {
	return c.json(ctx, "stop_for_restart", http.MethodPost, "/internal/site/stop-for-restart", nil, mc, epoch, siteVMRequest{VMID: mc.VMID, BootEpoch: bootEpoch, OnlyUnwritable: true}, nil)
}

func (c *SiteClient) Supersede(ctx context.Context, mc MoveComputer, epoch int64) error {
	return c.json(ctx, "supersede", http.MethodPost, "/internal/site/supersede", nil, mc, epoch, siteVMRequest{VMID: mc.VMID}, nil)
}

// Restore puts the image held for moveEpoch back. The instruction carries the
// placement epoch (the NEW one on an abandon: a site refuses an instruction behind
// what it has obeyed), the body the move epoch.
func (c *SiteClient) Restore(ctx context.Context, mc MoveComputer, epoch, moveEpoch int64) error {
	return c.json(ctx, "restore", http.MethodPost, "/internal/site/restore", nil, mc, epoch, siteVMRequest{VMID: mc.VMID, MoveEpoch: moveEpoch}, nil)
}
