// Package embedder is the client of the host's EmbeddingGemma 2 server
// (nix/embedder.nix, docs/reference/EMBEDDINGGEMMA.md "The server") and the
// arithmetic around its vectors: the prompt strings, the cut to 256
// Matryoshka dimensions and the cosine.
//
// There is no rate bucket, in-flight cap or call counter here: the server
// refuses nothing and counts nothing (CLAUDE.md, no limits on our own model
// calls). A caller puts as many texts in one call as it has.
package embedder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	// ModelHash is the SHA-256 of the GGUF the server loads
	// (embeddinggemma-2-Q8_0.gguf). Every stored vector carries it, and a
	// vector file made elsewhere is refused unless it names it.
	ModelHash = "2188ac1deca4b77dffefd603c2776a9d76d9d74ec01841392982ebb840b09135"
	// Dim is the stored dimension: the model's first 256 Matryoshka values,
	// normalised again (quality 60.4 against 61.4 at 768).
	Dim = 256
	// DefaultURL is the host unit's address (nix/embedder.nix).
	DefaultURL = "http://127.0.0.1:8090"
)

// DocumentInput is the text the model reads for a document: the card's titled
// form. An empty title is "none", as the card says.
func DocumentInput(title, text string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "none"
	}
	return "title: " + title + " | text: " + text
}

// QueryInput is the text the model reads for a search query.
func QueryInput(query string) string {
	return "task: search result | query: " + strings.TrimSpace(query)
}

// TextSHA names a passage's text as UTF-8 (not the prompt around it). A stored
// vector records it, so a vector is never taken for another text's, and a
// vector file made elsewhere is checked against the passage this host cuts.
func TextSHA(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// CallUsage carries server-reported token counts from one POST /v1/embeddings
// call. PromptTokensReported and TotalTokensReported distinguish fields the
// server explicitly returned from omitted fields — missing fields are never
// synthesized from the other. Reported is true when at least one valid
// non-negative token field was returned by the server.
type CallUsage struct {
	PromptTokens         int64
	PromptTokensReported bool
	TotalTokens          int64
	TotalTokensReported  bool
	Reported             bool
	ServedModel          string
}

// UsageEmbedder is an optional extension implemented by embedders that return
// server-reported usage alongside vectors from the same single /v1/embeddings
// request, without making a second call.
type UsageEmbedder interface {
	EmbedWithUsage(ctx context.Context, inputs []string) ([][]float32, CallUsage, error)
}

// Embedder makes vectors. Embed takes ready inputs (DocumentInput or
// QueryInput) and returns one Dim-length unit vector for each, in order.
type Embedder interface {
	Embed(ctx context.Context, inputs []string) ([][]float32, error)
	// Health is nil when the server can answer now.
	Health(ctx context.Context) error
}

// Reduce cuts a full vector to its first Dim values and normalises them. It
// refuses a vector shorter than Dim or with no length.
func Reduce(v []float32) ([]float32, error) {
	if len(v) < Dim {
		return nil, fmt.Errorf("embedder: vector of %d values, want at least %d", len(v), Dim)
	}
	out := make([]float32, Dim)
	var sum float64
	for i := 0; i < Dim; i++ {
		x := float64(v[i])
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, errors.New("embedder: vector holds a non-finite value")
		}
		sum += x * x
	}
	if sum == 0 {
		return nil, errors.New("embedder: zero vector")
	}
	n := float32(math.Sqrt(sum))
	for i := range out {
		out[i] = v[i] / n
	}
	return out, nil
}

// Cosine is the cosine of two vectors of equal length (0 for different
// lengths or a zero vector).
func Cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// Client talks to the llama.cpp server.
type Client struct {
	// BaseURL is the server's address, without a trailing slash.
	BaseURL string
	HTTP    *http.Client
}

// NewClient returns a client for the server at baseURL (DefaultURL when empty).
// A call ends when the caller's context does, and in any case after ten
// minutes (a bound on one HTTP exchange, far above a batch of four passages;
// not a limit on how many calls are made).
func NewClient(baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultURL
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Timeout: 10 * time.Minute}}
}

// Health reads GET /health: 200 when the model is loaded, 503 while loading.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("embedder health: status %d", resp.StatusCode)
	}
	return nil
}

type embeddingsRequest struct {
	Input []string `json:"input"`
	Model string   `json:"model,omitempty"`
}

type embeddingsResponse struct {
	Model string `json:"model,omitempty"`
	Data  []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage json.RawMessage `json:"usage,omitempty"`
}

func parseNonNegativeInt64(raw json.RawMessage) (val int64, present bool, valid bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, false, true
	}
	var n int64
	if err := json.Unmarshal([]byte(trimmed), &n); err != nil || n < 0 {
		return 0, true, false
	}
	return n, true, true
}

// parseEmbeddingUsage extracts server-reported token counts from raw JSON
// without ever failing a valid vector response on malformed usage shapes or
// non-integer/negative/overflowing fields, and without synthesizing omitted
// prompt_tokens or total_tokens from each other. If any present token field
// is malformed or negative, the entire usage object fails closed to unreported.
func parseEmbeddingUsage(raw json.RawMessage, model string) CallUsage {
	usage := CallUsage{ServedModel: strings.TrimSpace(model)}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return usage
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &fields); err != nil || fields == nil {
		return usage
	}
	if pRaw, ok := fields["prompt_tokens"]; ok {
		n, present, valid := parseNonNegativeInt64(pRaw)
		if !valid {
			return CallUsage{ServedModel: usage.ServedModel}
		}
		if present {
			usage.PromptTokens = n
			usage.PromptTokensReported = true
		}
	}
	if tRaw, ok := fields["total_tokens"]; ok {
		n, present, valid := parseNonNegativeInt64(tRaw)
		if !valid {
			return CallUsage{ServedModel: usage.ServedModel}
		}
		if present {
			usage.TotalTokens = n
			usage.TotalTokensReported = true
		}
	}
	if usage.PromptTokensReported || usage.TotalTokensReported {
		usage.Reported = true
	}
	return usage
}

// Embed sends every input in one call to POST /v1/embeddings and reduces
// each returned vector to Dim values.
func (c *Client) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	vecs, _, err := c.EmbedWithUsage(ctx, inputs)
	return vecs, err
}

// EmbedWithUsage sends every input in one call to POST /v1/embeddings,
// reduces each returned vector to Dim values, and returns any server-reported
// usage without making a second request. When the server omits usage or sends
// malformed/negative counts, the affected fields stay unreported and valid
// vectors are still returned.
func (c *Client) EmbedWithUsage(ctx context.Context, inputs []string) ([][]float32, CallUsage, error) {
	if len(inputs) == 0 {
		return nil, CallUsage{}, nil
	}
	body, err := json.Marshal(embeddingsRequest{Input: inputs, Model: "embeddinggemma-2"})
	if err != nil {
		return nil, CallUsage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, CallUsage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, CallUsage{}, fmt.Errorf("embedder: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, CallUsage{}, fmt.Errorf("embedder: read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, CallUsage{}, classifyStatus(resp.StatusCode, strings.TrimSpace(string(raw[:min(len(raw), 600)])))
	}
	var out embeddingsResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, CallUsage{}, fmt.Errorf("embedder: decode: %w", err)
	}
	// Extract server-reported model and usage BEFORE validating vector shapes so
	// an HTTP 200 response that fails client validation (wrong count, bad index,
	// Reduce error) still preserves truthful usage for the call the server ran.
	usage := parseEmbeddingUsage(out.Usage, out.Model)
	if len(out.Data) != len(inputs) {
		return nil, usage, fmt.Errorf("embedder: %d vectors for %d inputs", len(out.Data), len(inputs))
	}
	vecs := make([][]float32, len(inputs))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(inputs) || vecs[d.Index] != nil {
			return nil, usage, fmt.Errorf("embedder: bad index %d", d.Index)
		}
		v, err := Reduce(d.Embedding)
		if err != nil {
			return nil, usage, err
		}
		vecs[d.Index] = v
	}
	return vecs, usage, nil
}

// StatusError is a non-200 answer that does not identify an input as the
// cause: a 5xx, a 503 while loading, a 429, a 404 from a route that is not
// there are the server's state, whatever the code, and the caller retries.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string { return fmt.Sprintf("embedder: status %d: %s", e.Code, e.Body) }

// InputRefusedError is the server saying this input, and not the server, is
// the problem: the one condition the client identifies. llama.cpp b12259
// answers an embedding input over its batch or its slot's context with
// "input (N tokens) is too large to process. increase the physical batch size"
// or "input (N tokens) is larger than the max context size (M tokens)"
// (tools/server/server-context.cpp:4076-4098; docs/reference/EMBEDDINGGEMMA.md
// 0.11.2). Only these two messages are an input refusal; a caller may record
// one durably. Everything else is a StatusError or a transport error and is
// retried.
type InputRefusedError struct {
	Code   int
	Reason string
}

func (e *InputRefusedError) Error() string {
	return fmt.Sprintf("embedder: input refused (status %d): %s", e.Code, e.Reason)
}

// classifyStatus turns a non-200 answer into an InputRefusedError when its body
// is one of the two too-large messages, else a StatusError.
func classifyStatus(code int, body string) error {
	if strings.Contains(body, "is too large to process") || strings.Contains(body, "is larger than the max context size") {
		return &InputRefusedError{Code: code, Reason: body}
	}
	return &StatusError{Code: code, Body: body}
}
