package platform

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

func (h *Handler) HandleImageCorpusBlob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !trustedInternalCaller(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	id, variant, ok := imagecorpus.ParsePath(strings.TrimPrefix(r.URL.Path, ImageCorpusPath+"/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	item, err := h.service.readCorpusImage(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	v := item.Asset.Variants[variant]
	data, mime, err := h.service.imageCAS().Get("artifact:sha256:" + v.Digest)
	if err != nil || mime != v.MIME || len(data) != v.Bytes {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("ETag", `"`+v.Digest+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func decodeImageCorpusRequest(w http.ResponseWriter, r *http.Request, limit int64, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid image request"})
		return false
	}
	return true
}

func (h *Handler) HandleImageCorpusRegister(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var req ImageRegistration
	if !decodeImageCorpusRequest(w, r, provider.MaxImageGenerationResponseBytes, &req) {
		return
	}
	if err := req.Rights.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	item, err := h.service.registerCorpusImage(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "image could not be registered"})
		return
	}
	writeJSON(w, http.StatusOK, h.service.imageFields(item.Asset.ID(), "web", item.Alt, item.provenance(item.SourceKind, nil)))
}

func (h *Handler) HandleImageCorpusEnsure(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var subject ImageSubject
	if !decodeImageCorpusRequest(w, r, 16*1024, &subject) {
		return
	}
	if !subject.valid() || imagecorpus.IndexText(subject.Title, subject.Description, strings.Join(subject.Entities, " ")) == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid image subject or missing editorial context"})
		return
	}
	fields, err := h.service.EnsureImage(r.Context(), subject)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image attachment unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, fields)
}

func (h *Handler) HandleImageCorpusLookup(w http.ResponseWriter, r *http.Request) {
	if !trustedInternalCaller(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	query := imagecorpus.IndexText(r.URL.Query().Get("q"))
	if query == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "image query is required"})
		return
	}
	item, score, err := h.service.lookupCorpusImage(r.Context(), query)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image lookup unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, h.service.imageFields(item.Asset.ID(), "web", item.Alt, item.provenance("corpus-reuse", &score)))
}
