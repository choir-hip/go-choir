package gateway

import (
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

// SetShadowMeter gives the handler the K20 shadow meter (station C1). The meter
// is observation only: a served call emits one event of identifiers and token
// counts into a non-blocking spool, and nothing here reads the shadow table.
// No hook refuses, delays or rate-limits a call (CLAUDE.md "no limits on our
// own model calls"); a missing, full, stalled or panicking sink changes
// nothing the caller sees. Set it before the handler serves.
func (h *Handler) SetShadowMeter(sink shadowmeter.Sink) { h.shadowMeter = sink }

// meterServed records one finished model call. It sits beside calls.Served and
// has the same inputs: the computer, the provider the call was admitted to and
// the response with the provider that served it. It returns nothing and cannot
// panic its caller.
func (h *Handler) meterServed(computerID, admitted string, resp *provider.LLMResponse) {
	if h == nil || h.shadowMeter == nil || resp == nil {
		return
	}
	defer func() { _ = recover() }()
	served := resp.ProviderName
	if served == "" {
		served = admitted
	}
	h.shadowMeter.Emit(shadowmeter.Event{
		Kind:         shadowmeter.KindGatewayTokens,
		Subject:      computerID,
		Provider:     served,
		Model:        resp.Model,
		InputTokens:  int64(resp.Usage.InputTokens),
		OutputTokens: int64(resp.Usage.OutputTokens),
		CachedTokens: int64(resp.Usage.CachedInputTokens),
	})
}
