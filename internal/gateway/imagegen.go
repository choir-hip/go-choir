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

// SetImageProvider installs a single owner-configured image model at startup.
func (h *Handler) SetImageProvider(p provider.ImageGenProvider, model string) {
	model = strings.TrimSpace(model)
	h.imageProvider, h.imageModel = p, model
	if p == nil || model == "" {
		h.imagePool = nil
		return
	}
	if pool, err := provider.NewImageGenPool(provider.ImageGenPoolEntry{Provider: p, Model: model}); err == nil {
		h.imagePool = pool
	}
}

// SetImagePool installs an ordered pool of image generation models at startup.
func (h *Handler) SetImagePool(pool *provider.ImageGenPool) {
	h.imagePool = pool
	if pool == nil {
		h.imageProvider, h.imageModel = nil, ""
		return
	}
	entries := pool.Entries()
	if len(entries) > 0 {
		h.imageProvider = pool
		h.imageModel = entries[0].Model
	}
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
	entries := h.imagePoolEntries()
	if len(entries) == 0 || h.paidSpend == nil {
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
		request.Width < 256 || request.Width > 2048 || request.Height < 256 || request.Height > 2048 {
		writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid prompt, dimensions or model"})
		return
	}
	requestedModel := strings.TrimSpace(request.Model)
	candidates := entries
	if requestedModel != "" {
		candidates = nil
		for _, e := range entries {
			if requestedModel == e.Model || requestedModel == e.Provider.Name()+"/"+e.Model {
				candidates = append(candidates, e)
			}
		}
		if len(candidates) == 0 {
			writeGatewayJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid prompt, dimensions or model"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 80*time.Second)
	defer cancel()

	var budgetRefused int
	var attempted int
	for _, entry := range candidates {
		name := entry.Provider.Name()
		if err := h.paidSpend.Refusal(name, entry.Model); err != nil {
			budgetRefused++
			continue
		}
		attempted++
		callReq := request
		callReq.Model = entry.Model
		start := time.Now()
		result, err := entry.Provider.Generate(ctx, callReq)
		var usage provider.Usage
		var cost *float64
		if result != nil {
			usage, cost = result.Usage, result.CostUSD
		}
		usd := h.paidSpend.recordImage(name, caller, entry.Model, usage, cost)
		size := 0
		if result != nil {
			size = len(result.Data)
		}
		log.Printf("gateway: host image caller=%s provider=%s model=%q prompt_sha256=%x duration_ms=%d bytes=%d usd=%.6f",
			caller, name, entry.Model, sha256.Sum256([]byte(request.Prompt)), time.Since(start).Milliseconds(), size, usd)
		if err != nil || result == nil || size == 0 || size > provider.MaxImageInputBytes || provider.SniffImageType(result.Data) == "" {
			continue
		}
		result.MediaType = provider.SniffImageType(result.Data)
		result.Provider = name
		if result.Model == "" {
			result.Model = entry.Model
		}
		h.meterServed(caller, name, &provider.LLMResponse{
			ProviderName: name,
			Model:        result.Model,
			Usage:        usage,
		})
		w.Header().Set("Cache-Control", "no-store")
		writeGatewayJSON(w, http.StatusOK, result)
		return
	}
	if attempted == 0 && budgetRefused > 0 {
		writeGatewayJSON(w, http.StatusTooManyRequests, ErrorResponse{Error: "image provider daily budget exhausted"})
		return
	}
	writeGatewayJSON(w, http.StatusBadGateway, ErrorResponse{Error: "image provider unavailable or returned invalid data"})
}

func (h *Handler) imagePoolEntries() []provider.ImageGenPoolEntry {
	if h.imagePool != nil {
		return h.imagePool.Entries()
	}
	if h.imageProvider != nil && h.imageModel != "" {
		return []provider.ImageGenPoolEntry{{Provider: h.imageProvider, Model: h.imageModel}}
	}
	return nil
}
