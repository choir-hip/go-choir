package gateway

import (
	"context"
	"crypto/sha256"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/provider"
)

// SetImageProvider installs the owner-configured model at startup.
func (h *Handler) SetImageProvider(p provider.ImageGenProvider, model string) {
	h.imageProvider, h.imageModel = p, strings.TrimSpace(model)
}

func (h *Handler) HandleHostImageGeneration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGatewayJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method not allowed"})
		return
	}
	if !isAuthorizedCredentialCaller(r) || r.Header.Get(hostCallerHeader) != provider.ImageCorpusCaller {
		writeGatewayJSON(w, http.StatusForbidden, ErrorResponse{Error: "operator route"})
		return
	}
	if h.imageProvider == nil || h.imageModel == "" || h.paidSpend == nil {
		writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{
			"code": "image_generation_unconfigured", "error": "image generation is not configured",
		})
		return
	}
	const caller = "host:" + provider.ImageCorpusCaller
	var request provider.ImageGenRequest
	if err := h.decodeBody(w, r, bodyRouteImage, caller, &request, true); err != nil {
		if status, ok := bodyRefusal(w, err); ok {
			writeGatewayJSON(w, status, ErrorResponse{Error: err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid image generation request"})
		return
	}
	if strings.TrimSpace(request.Prompt) == "" || len(request.Prompt) > 4000 ||
		request.Width < 256 || request.Width > 2048 || request.Height < 256 || request.Height > 2048 ||
		(request.Model != "" && request.Model != h.imageModel) {
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid prompt, dimensions or model"})
		return
	}
	request.Model = h.imageModel
	name := h.imageProvider.Name()
	if err := h.paidSpend.Refusal(name, request.Model); err != nil {
		writeGatewayJSON(w, http.StatusTooManyRequests, ErrorResponse{Error: "image provider daily budget exhausted"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 80*time.Second)
	defer cancel()
	start := time.Now()
	result, err := h.imageProvider.Generate(ctx, request)
	var usage provider.Usage
	var cost *float64
	if result != nil {
		usage, cost = result.Usage, result.CostUSD
	}
	usd := h.paidSpend.recordImage(name, caller, request.Model, usage, cost)
	size := 0
	if result != nil {
		size = len(result.Data)
	}
	log.Printf("gateway: host image caller=%s model=%q prompt_sha256=%x duration_ms=%d bytes=%d usd=%.6f",
		caller, request.Model, sha256.Sum256([]byte(request.Prompt)), time.Since(start).Milliseconds(), size, usd)
	if err != nil || result == nil || size > provider.MaxImageInputBytes || provider.SniffImageType(result.Data) == "" {
		writeGatewayJSON(w, http.StatusBadGateway, ErrorResponse{Error: "image provider unavailable or returned invalid data"})
		return
	}
	result.MediaType = provider.SniffImageType(result.Data)
	result.Provider = name
	if result.Model == "" {
		result.Model = request.Model
	}
	w.Header().Set("Cache-Control", "no-store")
	writeGatewayJSON(w, http.StatusOK, result)
}
