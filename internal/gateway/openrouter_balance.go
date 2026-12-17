package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// OpenRouter's account balance is independent of the per-key limit: GET
// /api/v1/credits returns total_credits - total_usage (the account's real
// remaining balance), while GET /api/v1/key returns limit_remaining (the
// key's own cap). On 2026-12-17 the key still reported $364.61 remaining while
// the account had only $19.84, so one endpoint alone can hide a top-up need.
// The checker reads both every 30 minutes and uses the lower present reading.
//
// The threshold is a fixed constant, not a switch: $5.00 is well above $0 and
// about a week of OpenRouter usage at the observed rate.
const (
	openRouterBalanceEvery        = 30 * time.Minute
	openRouterBalanceTimeout      = 10 * time.Second
	openRouterLowBalanceUSD       = 5.00
	openRouterBalanceProvider     = "openrouter"
	openRouterBalanceUnknownAfter = 2
)

type openRouterBalanceChecker struct {
	apiKey  string
	baseURL string
	client  *http.Client
	every   time.Duration
	lowUSD  float64
	logf    func(string, ...any)

	mu              sync.Mutex
	low             bool
	healthyReported bool
	degradedRuns    int
	unknownReported bool
}

// NewOpenRouterBalanceCheckerFromEnv builds the checker from OPENROUTER_API_KEY
// and the optional OPENROUTER_BASE_URL. It returns nil when no key is set.
// The key is never logged.
func NewOpenRouterBalanceCheckerFromEnv() *openRouterBalanceChecker {
	apiKey := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
	if apiKey == "" {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("OPENROUTER_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	return &openRouterBalanceChecker{
		apiKey:  apiKey,
		baseURL: baseURL,
		client:  &http.Client{Timeout: openRouterBalanceTimeout},
		every:   openRouterBalanceEvery,
		lowUSD:  openRouterLowBalanceUSD,
		logf:    log.Printf,
	}
}

// Run does one check shortly after startup and then one every 30 minutes until
// ctx ends.
func (c *openRouterBalanceChecker) Run(ctx context.Context) {
	if c == nil {
		return
	}
	if err := c.Check(ctx); err != nil {
		c.logf("gateway: openrouter balance check failed: %v", err)
	}
	every := c.every
	if every <= 0 {
		every = openRouterBalanceEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.Check(ctx); err != nil {
				c.logf("gateway: openrouter balance check failed: %v", err)
			}
		}
	}
}

type openRouterCreditsResponse struct {
	Data struct {
		TotalCredits *float64 `json:"total_credits"`
		TotalUsage   *float64 `json:"total_usage"`
	} `json:"data"`
}

type openRouterKeyResponse struct {
	Data struct {
		LimitRemaining *float64 `json:"limit_remaining"`
	} `json:"data"`
}

func usdOrDash(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func formatSupplyCreditLow(remaining, threshold float64, account, key *float64) string {
	return fmt.Sprintf("gateway: SUPPLY-CREDIT-LOW provider=%s remaining_usd=%.2f threshold_usd=%.2f account_remaining_usd=%s key_remaining_usd=%s",
		openRouterBalanceProvider, remaining, threshold, usdOrDash(account), usdOrDash(key))
}

func formatSupplyCreditOK(remaining, threshold float64) string {
	return fmt.Sprintf("gateway: SUPPLY-CREDIT-OK provider=%s remaining_usd=%.2f threshold_usd=%.2f",
		openRouterBalanceProvider, remaining, threshold)
}

func formatSupplyCreditUnknown(endpoint string, failures int) string {
	return fmt.Sprintf("gateway: SUPPLY-CREDIT-UNKNOWN provider=%s endpoint=%s failures=%d",
		openRouterBalanceProvider, endpoint, failures)
}

func balanceFailureReason(err error, missingFields bool) string {
	if err != nil {
		return err.Error()
	}
	if missingFields {
		return "missing balance fields"
	}
	return "unknown"
}

func (c *openRouterBalanceChecker) fetch(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("build %s request: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("User-Agent", "choir-gateway/0.1")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Never include the body: an upstream error may echo headers or a key.
		return fmt.Errorf("GET %s: status %s (sanitized)", path, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode %s response: %w", path, err)
	}
	return nil
}

// Check performs one bounded (10 s) pair of GETs and writes the structured
// SUPPLY-CREDIT-LOW / SUPPLY-CREDIT-OK journal line. It returns an error only
// when neither endpoint gave a usable balance; one missing reading is shown as
// "-" and the other is still used.
func (c *openRouterBalanceChecker) Check(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if c.client == nil {
		c.client = &http.Client{Timeout: openRouterBalanceTimeout}
	}
	if c.lowUSD <= 0 {
		c.lowUSD = openRouterLowBalanceUSD
	}
	if c.logf == nil {
		c.logf = log.Printf
	}
	// One 10 s bound around both GETs, independent of the caller's context.
	checkCtx, cancel := context.WithTimeout(ctx, openRouterBalanceTimeout)
	defer cancel()

	var credits openRouterCreditsResponse
	var key openRouterKeyResponse
	errCredits := c.fetch(checkCtx, "/credits", &credits)
	errKey := c.fetch(checkCtx, "/key", &key)

	var account, keyRem *float64
	if errCredits == nil && credits.Data.TotalCredits != nil && credits.Data.TotalUsage != nil {
		v := *credits.Data.TotalCredits - *credits.Data.TotalUsage
		account = &v
	}
	if errKey == nil && key.Data.LimitRemaining != nil {
		v := *key.Data.LimitRemaining
		keyRem = &v
	}
	creditsBad := errCredits != nil || account == nil
	keyBad := errKey != nil
	degraded := creditsBad || keyBad
	endpoint := ""
	switch {
	case creditsBad && keyBad:
		endpoint = "both"
	case creditsBad:
		endpoint = "credits"
	case keyBad:
		endpoint = "key"
	}

	if account == nil && keyRem == nil {
		var unknownLine string
		c.mu.Lock()
		c.degradedRuns++
		if c.degradedRuns >= openRouterBalanceUnknownAfter {
			c.unknownReported = true
			unknownLine = formatSupplyCreditUnknown("both", c.degradedRuns)
		}
		c.mu.Unlock()
		if unknownLine != "" {
			c.logf("%s", unknownLine)
		}
		switch {
		case errCredits != nil && errKey != nil:
			return fmt.Errorf("both endpoints failed: %v; %v", errCredits, errKey)
		case errCredits != nil:
			return fmt.Errorf("credits endpoint failed (%v) and key endpoint returned no limit_remaining", errCredits)
		case errKey != nil:
			return fmt.Errorf("credits endpoint returned no balance fields and key endpoint failed (%v)", errKey)
		default:
			return fmt.Errorf("neither endpoint returned a usable balance")
		}
	}

	remaining := 0.0
	switch {
	case account != nil && keyRem != nil:
		remaining = *account
		if *keyRem < remaining {
			remaining = *keyRem
		}
	case account != nil:
		remaining = *account
	default:
		remaining = *keyRem
	}

	if degraded {
		// Log a sanitized diagnostic on every partial failure (status/decode
		// only, never upstream body or key). Never emit SUPPLY-CREDIT-OK while
		// degraded: if /credits fails while /key still shows a high per-key
		// limit, an open credit:openrouter incident must stay open and
		// persistent degradation escalates to SUPPLY-CREDIT-UNKNOWN.
		var reason string
		switch endpoint {
		case "credits":
			reason = balanceFailureReason(errCredits, account == nil)
		case "key":
			reason = balanceFailureReason(errKey, false)
		default:
			reason = fmt.Sprintf("credits=%s; key=%s", balanceFailureReason(errCredits, account == nil), balanceFailureReason(errKey, false))
		}
		c.logf("gateway: openrouter balance degraded endpoint=%s reason=%s", endpoint, reason)

		var line string
		c.mu.Lock()
		c.degradedRuns++
		if remaining < c.lowUSD {
			// Fail-safe: never hide a known low balance when the other endpoint fails.
			line = formatSupplyCreditLow(remaining, c.lowUSD, account, keyRem)
			c.low = true
		} else if c.degradedRuns >= openRouterBalanceUnknownAfter {
			c.unknownReported = true
			line = formatSupplyCreditUnknown(endpoint, c.degradedRuns)
		}
		c.mu.Unlock()
		if line != "" {
			c.logf("%s", line)
		}
		return nil
	}

	c.mu.Lock()
	c.degradedRuns = 0
	var line string
	if remaining < c.lowUSD {
		line = formatSupplyCreditLow(remaining, c.lowUSD, account, keyRem)
		c.low = true
	} else {
		if !c.healthyReported || c.low || c.unknownReported {
			line = formatSupplyCreditOK(remaining, c.lowUSD)
		}
		c.healthyReported = true
		c.low = false
		c.unknownReported = false
	}
	c.mu.Unlock()
	if line != "" {
		c.logf("%s", line)
	}
	return nil
}
