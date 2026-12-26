package platform

// Four-stroke editorial image forecasts and non-author outcome settlement (VIS-2,
// docs/design/podcast-discourse-object-graph-2026-12-25.md).
//
// Research and Texture desks record precommitment forecasts (choir.image_forecast
// in Store B og_objects) before and/or after calling choir.ViewImage: expected
// visual fit, expected multi-photo suitability, and predicted action.
//
// Learning Engine Rule 1 (no self-settlement):
//   - Texture's SelectPublicationImage / RefuseStoryImage automatically settles
//     open Research forecasts on the same (owner_id, computer_id, doc_id) because
//     Texture is a non-author desk (oracle_kind="texture_decision").
//   - Texture's own open forecasts are NOT settled by Texture's decision; only
//     action_taken and selected_image_id are recorded until a non-author oracle
//     (verifier, management, engagement, or owner) settles them via
//     POST /internal/platform/images/forecast-settle.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	ImageForecastPath       = "/internal/platform/images/forecast"
	ImageForecastSettlePath = "/internal/platform/images/forecast-settle"
	ImagePriorsPath         = "/internal/platform/images/priors"

	ogKindImageForecast = objectgraph.ObjectKind("choir.image_forecast")

	imageForecastMaxIDRunes          = 512
	imageForecastMaxSectionRunes     = 128
	imageForecastMaxRationaleRunes   = 1000
	imageForecastMaxEvidenceRefRunes = 512
	imageForecastMaxCandidates       = 6
	imageForecastMaxEntities         = 16
	imageForecastDocScanLimit        = 64
	imageForecastPriorsDefaultLimit  = 200
	imageForecastPriorsMaxLimit      = 1000
)

var (
	errImageForecastInvalid   = errors.New("image forecast request is invalid")
	errImageForecastForbidden = errors.New("image forecast request is forbidden")
	errImageForecastNotFound  = errors.New("image forecast not found")
	errImageForecastConflict  = errors.New("image forecast already settled with a different outcome")
)

type ImageForecastRequest struct {
	OwnerID            string   `json:"owner_id"`
	ComputerID         string   `json:"computer_id"`
	DocID              string   `json:"doc_id"`
	Desk               string   `json:"desk"`
	Stage              string   `json:"stage"`
	Section            string   `json:"section,omitempty"`
	Entities           []string `json:"entities,omitempty"`
	CandidateIDs       []string `json:"candidate_ids,omitempty"`
	ExpectedFit        float64  `json:"expected_fit"`
	ExpectedMultiPhoto float64  `json:"expected_multi_photo"`
	PredictedAction    string   `json:"predicted_action"`
	Rationale          string   `json:"rationale,omitempty"`
	IdempotencyKey     string   `json:"idempotency_key,omitempty"`
}

type ImageForecastRecord struct {
	ForecastID         string   `json:"forecast_id"`
	OwnerID            string   `json:"owner_id"`
	ComputerID         string   `json:"computer_id"`
	DocID              string   `json:"doc_id"`
	Desk               string   `json:"desk"`
	Stage              string   `json:"stage"`
	Section            string   `json:"section,omitempty"`
	Entities           []string `json:"entities,omitempty"`
	CandidateIDs       []string `json:"candidate_ids,omitempty"`
	ExpectedFit        float64  `json:"expected_fit"`
	ExpectedMultiPhoto float64  `json:"expected_multi_photo"`
	PredictedAction    string   `json:"predicted_action"`
	Rationale          string   `json:"rationale,omitempty"`
	IdempotencyKey     string   `json:"idempotency_key,omitempty"`
	Status             string   `json:"status"`
	Settled            bool     `json:"settled"`
	ActionTaken        string   `json:"action_taken,omitempty"`
	SelectedImageID    string   `json:"selected_image_id,omitempty"`
	FitActual          *bool    `json:"fit_actual,omitempty"`
	MultiPhotoActual   *bool    `json:"multi_photo_actual,omitempty"`
	OutcomeAction      string   `json:"outcome_action,omitempty"`
	OracleKind         string   `json:"oracle_kind,omitempty"`
	SettlerDesk        string   `json:"settler_desk,omitempty"`
	EvidenceRef        string   `json:"evidence_ref,omitempty"`
	Brier              *float64 `json:"brier,omitempty"`
	MultiBrier         *float64 `json:"multi_brier,omitempty"`
	CreatedAt          string   `json:"created_at"`
	SettledAt          string   `json:"settled_at,omitempty"`
}

// imageForecastMetadata carries the JSON keys queried by
// status-podcast-discourse (status='open'|'settled', settled_at)
// alongside the forecast scope and settlement state.
type imageForecastMetadata struct {
	ForecastID      string `json:"forecast_id"`
	DocID           string `json:"doc_id"`
	Desk            string `json:"desk"`
	Stage           string `json:"stage"`
	Section         string `json:"section,omitempty"`
	PredictedAction string `json:"predicted_action"`
	Status          string `json:"status"`
	Settled         bool   `json:"settled"`
	OracleKind      string `json:"oracle_kind,omitempty"`
	SettlerDesk     string `json:"settler_desk,omitempty"`
	CreatedAt       string `json:"created_at"`
	SettledAt       string `json:"settled_at,omitempty"`
}

type ImageForecastResult struct {
	ForecastID string              `json:"forecast_id"`
	Created    bool                `json:"created"`
	Forecast   ImageForecastRecord `json:"forecast"`
}

type ImageForecastSettleRequest struct {
	OwnerID          string `json:"owner_id"`
	ComputerID       string `json:"computer_id"`
	ForecastID       string `json:"forecast_id"`
	FitActual        *bool  `json:"fit_actual"`
	MultiPhotoActual *bool  `json:"multi_photo_actual,omitempty"`
	OracleKind       string `json:"oracle_kind"`
	ActorDesk        string `json:"actor_desk"`
	EvidenceRef      string `json:"evidence_ref,omitempty"`
}

type ImagePriorsRequest struct {
	OwnerID    string `json:"owner_id"`
	ComputerID string `json:"computer_id"`
	Desk       string `json:"desk,omitempty"`
	Section    string `json:"section,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

type ImagePriorsGroup struct {
	Desk            string  `json:"desk"`
	Section         string  `json:"section"`
	SettledCount    int     `json:"settled_count"`
	OpenCount       int     `json:"open_count"`
	HitRate         float64 `json:"hit_rate"`
	MeanBrier       float64 `json:"mean_brier"`
	MultiPhotoCount int     `json:"multi_photo_count"`
	MultiPhotoRate  float64 `json:"multi_photo_rate"`
}

type ImagePriorsResult struct {
	OwnerID         string             `json:"owner_id"`
	Desk            string             `json:"desk,omitempty"`
	Section         string             `json:"section,omitempty"`
	Total           int                `json:"total"`
	SettledCount    int                `json:"settled_count"`
	OpenCount       int                `json:"open_count"`
	HitRate         float64            `json:"hit_rate"`
	MeanBrier       float64            `json:"mean_brier"`
	MultiPhotoCount int                `json:"multi_photo_count"`
	MultiPhotoRate  float64            `json:"multi_photo_rate"`
	Groups          []ImagePriorsGroup `json:"groups"`
}

func validImageForecastProb(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

func normalizeForecastDesk(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func validForecastDesk(s string) bool {
	return deskmanifest.Holds(s, "image.search")
}

func validForecastStage(s string) bool {
	return s == "pre_view" || s == "post_view"
}

func validForecastPredictedAction(s string) bool {
	return s == "select" || s == "refuse" || s == "multi_figure"
}

func expectedActorDeskForOracle(oracle string) (string, bool) {
	switch oracle {
	case "verifier":
		return "verifier", true
	case "engagement":
		return "engagement", true
	case "owner":
		return "owner", true
	default:
		if oracle == deskmanifest.AdmitterName() {
			return oracle, true
		}
		return "", false
	}
}

func validExternalForecastOracle(s string) bool {
	_, ok := expectedActorDeskForOracle(s)
	return ok
}

func guestAllowedForecastOracle(s string) bool {
	return s == "verifier" || s == deskmanifest.AdmitterName()
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func forecastRequestMatches(existing, candidate ImageForecastRecord) bool {
	return existing.DocID == candidate.DocID &&
		existing.Desk == candidate.Desk &&
		existing.Stage == candidate.Stage &&
		existing.Section == candidate.Section &&
		existing.ExpectedFit == candidate.ExpectedFit &&
		existing.ExpectedMultiPhoto == candidate.ExpectedMultiPhoto &&
		existing.PredictedAction == candidate.PredictedAction &&
		stringSlicesEqual(existing.CandidateIDs, candidate.CandidateIDs)
}

func cleanForecastStrings(in []string, maxCount, maxRunes int, label string) ([]string, error) {
	if len(in) > maxCount {
		return nil, fmt.Errorf("%w: at most %d %s are allowed", errImageForecastInvalid, maxCount, label)
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if !validEditorialText(v, maxRunes) {
			return nil, fmt.Errorf("%w: %s entry is too long or malformed", errImageForecastInvalid, label)
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func imageForecastMetaFromRecord(rec ImageForecastRecord) json.RawMessage {
	status := "open"
	if rec.Settled {
		status = "settled"
	}
	raw, _ := json.Marshal(imageForecastMetadata{
		ForecastID:      rec.ForecastID,
		DocID:           rec.DocID,
		Desk:            rec.Desk,
		Stage:           rec.Stage,
		Section:         rec.Section,
		PredictedAction: rec.PredictedAction,
		Status:          status,
		Settled:         rec.Settled,
		OracleKind:      rec.OracleKind,
		SettlerDesk:     rec.SettlerDesk,
		CreatedAt:       rec.CreatedAt,
		SettledAt:       rec.SettledAt,
	})
	return raw
}

func buildImageForecastObject(rec ImageForecastRecord, createdAt, updatedAt time.Time) (objectgraph.Object, error) {
	if rec.Settled {
		rec.Status = "settled"
	} else {
		rec.Status = "open"
		rec.SettledAt = ""
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return objectgraph.Object{}, err
	}
	meta := imageForecastMetaFromRecord(rec)
	return objectgraph.Object{
		CanonicalID: rec.ForecastID,
		ObjectKind:  ogKindImageForecast,
		OwnerID:     rec.OwnerID,
		ComputerID:  rec.ComputerID,
		ContentHash: objectgraph.ContentHash(ogKindImageForecast, body, meta),
		Body:        body,
		Metadata:    meta,
		CreatedAt:   createdAt.UTC(),
		UpdatedAt:   updatedAt.UTC(),
	}, nil
}

func decodeImageForecastRecord(obj objectgraph.Object) (ImageForecastRecord, error) {
	var rec ImageForecastRecord
	if err := json.Unmarshal(obj.Body, &rec); err != nil {
		return rec, err
	}
	if rec.ForecastID == "" {
		rec.ForecastID = obj.CanonicalID
	}
	return rec, nil
}

func imageForecastCanonicalID(ownerID, computerID, docID, desk, stage, idempotencyKey string) (string, error) {
	var key string
	if idempotencyKey != "" {
		key = ownerID + "\x00" + computerID + "\x00" + docID + "\x00" + desk + "\x00" + stage + "\x00" + idempotencyKey
	} else {
		var rnd [16]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", fmt.Errorf("image forecast: generate id: %w", err)
		}
		key = ownerID + "\x00" + computerID + "\x00" + docID + "\x00" + desk + "\x00" + stage + "\x00" + hex.EncodeToString(rnd[:])
	}
	return objectgraph.BuildCanonicalID(ogKindImageForecast, ownerID, objectgraph.StableSuffixFromKey(key))
}

func brierScore(prob float64, actual bool) float64 {
	y := 0.0
	if actual {
		y = 1.0
	}
	d := prob - y
	return d * d
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func (s *Service) getImageForecast(ctx context.Context, forecastID string) (ImageForecastRecord, error) {
	og := s.ogStore()
	if og == nil {
		return ImageForecastRecord{}, errors.New("image forecast: object graph store unavailable")
	}
	obj, err := og.GetObject(ctx, forecastID)
	if err != nil {
		return ImageForecastRecord{}, err
	}
	return decodeImageForecastRecord(obj)
}

// RecordImageForecast writes Stroke 1 of a four-stroke editorial image forecast
// into Store B (og_objects, kind choir.image_forecast). Retries sharing an
// idempotency_key are idempotent via InsertObjectIfAbsent.
func (s *Service) RecordImageForecast(ctx context.Context, req ImageForecastRequest) (ImageForecastResult, error) {
	req.OwnerID = strings.TrimSpace(req.OwnerID)
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	req.DocID = strings.TrimSpace(req.DocID)
	req.Desk = normalizeForecastDesk(req.Desk)
	req.Stage = strings.ToLower(strings.TrimSpace(req.Stage))
	req.Section = strings.TrimSpace(req.Section)
	req.PredictedAction = strings.ToLower(strings.TrimSpace(req.PredictedAction))
	req.Rationale = strings.TrimSpace(req.Rationale)
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)

	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) || !validEditorialID(req.DocID, editorialMaxIDRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: owner_id, computer_id, and doc_id are required and bounded", errImageForecastInvalid)
	}
	if !validForecastDesk(req.Desk) {
		return ImageForecastResult{}, fmt.Errorf("%w: desk must be research or texture", errImageForecastInvalid)
	}
	if !validForecastStage(req.Stage) {
		return ImageForecastResult{}, fmt.Errorf("%w: stage must be pre_view or post_view", errImageForecastInvalid)
	}
	if !validForecastPredictedAction(req.PredictedAction) {
		return ImageForecastResult{}, fmt.Errorf("%w: predicted_action must be select, refuse, or multi_figure", errImageForecastInvalid)
	}
	if !validImageForecastProb(req.ExpectedFit) {
		return ImageForecastResult{}, fmt.Errorf("%w: expected_fit must be a finite number in [0, 1]", errImageForecastInvalid)
	}
	if !validImageForecastProb(req.ExpectedMultiPhoto) {
		return ImageForecastResult{}, fmt.Errorf("%w: expected_multi_photo must be a finite number in [0, 1]", errImageForecastInvalid)
	}
	if req.Section != "" && !validEditorialText(req.Section, imageForecastMaxSectionRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: section must be at most %d characters with no control characters", errImageForecastInvalid, imageForecastMaxSectionRunes)
	}
	if req.Rationale != "" && !validEditorialText(req.Rationale, imageForecastMaxRationaleRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: rationale must be at most %d characters with no control characters", errImageForecastInvalid, imageForecastMaxRationaleRunes)
	}
	if req.IdempotencyKey != "" && !validEditorialID(req.IdempotencyKey, editorialMaxIDRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: idempotency_key is too long or malformed", errImageForecastInvalid)
	}
	entities, err := cleanForecastStrings(req.Entities, imageForecastMaxEntities, editorialMaxEntityRunes, "entities")
	if err != nil {
		return ImageForecastResult{}, err
	}
	candidateIDs, err := cleanForecastStrings(req.CandidateIDs, imageForecastMaxCandidates, editorialMaxCandidateRunes, "candidate_ids")
	if err != nil {
		return ImageForecastResult{}, err
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return ImageForecastResult{}, err
	}
	og := s.ogStore()
	if og == nil {
		return ImageForecastResult{}, errors.New("image forecast: object graph store unavailable")
	}
	canonicalID, err := imageForecastCanonicalID(req.OwnerID, req.ComputerID, req.DocID, req.Desk, req.Stage, req.IdempotencyKey)
	if err != nil {
		return ImageForecastResult{}, err
	}
	now := time.Now().UTC()
	rec := ImageForecastRecord{
		ForecastID:         canonicalID,
		OwnerID:            req.OwnerID,
		ComputerID:         req.ComputerID,
		DocID:              req.DocID,
		Desk:               req.Desk,
		Stage:              req.Stage,
		Section:            req.Section,
		Entities:           entities,
		CandidateIDs:       candidateIDs,
		ExpectedFit:        req.ExpectedFit,
		ExpectedMultiPhoto: req.ExpectedMultiPhoto,
		PredictedAction:    req.PredictedAction,
		Rationale:          req.Rationale,
		IdempotencyKey:     req.IdempotencyKey,
		Status:             "open",
		Settled:            false,
		CreatedAt:          now.Format(time.RFC3339Nano),
	}
	obj, err := buildImageForecastObject(rec, now, now)
	if err != nil {
		return ImageForecastResult{}, err
	}
	inserted, err := og.InsertObjectIfAbsent(corpusdWriter(ctx), obj)
	if err != nil {
		return ImageForecastResult{}, err
	}
	if !inserted {
		existingObj, gErr := og.GetObject(ctx, canonicalID)
		if gErr != nil {
			return ImageForecastResult{}, gErr
		}
		existing, dErr := decodeImageForecastRecord(existingObj)
		if dErr != nil {
			return ImageForecastResult{}, dErr
		}
		if !forecastRequestMatches(existing, rec) {
			return ImageForecastResult{}, fmt.Errorf("%w: idempotency_key %q was already used for a different forecast payload", errImageForecastConflict, req.IdempotencyKey)
		}
		return ImageForecastResult{ForecastID: existing.ForecastID, Created: false, Forecast: existing}, nil
	}
	return ImageForecastResult{ForecastID: rec.ForecastID, Created: true, Forecast: rec}, nil
}

// recordEditorialOutcomeForForecasts runs inside SelectPublicationImage and
// RefuseStoryImage while s.writeMu is ALREADY held. It NEVER re-locks s.writeMu
// and logs rather than failing the main publication image write.
//
// Rule 1 enforcement:
//   - Open Research forecasts are settled by Texture's non-author decision.
//   - Open Texture forecasts record action_taken / selected_image_id only and
//     remain unsettled (status="open", settled=false) awaiting an external oracle.
func (s *Service) recordEditorialOutcomeForForecasts(ctx context.Context, ownerID, computerID, docID, action, selectedImageID string) {
	og := s.ogStore()
	if og == nil || docID == "" {
		return
	}
	objs, err := og.ListObjectsByMetadataForOwner(ctx, string(ogKindImageForecast), "$.doc_id", docID, ownerID, imageForecastDocScanLimit)
	if err != nil {
		log.Printf("corpusd: image forecast outcome scan owner=%s computer=%s doc=%s err=%v", ownerID, computerID, docID, err)
		return
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	fitActual := action == "select"
	settlerDesk := deskmanifest.DocumentCustodianName()
	for _, obj := range objs {
		if obj.Tombstone || obj.ObjectKind != ogKindImageForecast || obj.ComputerID != computerID {
			continue
		}
		rec, dErr := decodeImageForecastRecord(obj)
		if dErr != nil {
			log.Printf("corpusd: image forecast decode id=%s err=%v", obj.CanonicalID, dErr)
			continue
		}
		if rec.Settled {
			continue
		}
		if !deskmanifest.IsDocumentCustodian(rec.Desk) {
			rec.ActionTaken = action
			if action == "refuse" {
				rec.SelectedImageID = ""
			} else if selectedImageID != "" {
				rec.SelectedImageID = selectedImageID
			}
			fa := fitActual
			b := brierScore(rec.ExpectedFit, fa)
			rec.Settled = true
			rec.Status = "settled"
			rec.SettlerDesk = settlerDesk
			rec.OracleKind = "texture_decision"
			rec.OutcomeAction = action
			rec.FitActual = &fa
			rec.Brier = &b
			rec.SettledAt = nowStr
		} else {
			// The document custodian (author desk) cannot self-settle.
			// Record only the first decision so later edits cannot rewrite history
			// or leave a stale SelectedImageID after a refuse.
			if rec.ActionTaken != "" {
				continue
			}
			rec.ActionTaken = action
			if action == "refuse" {
				rec.SelectedImageID = ""
			} else if selectedImageID != "" {
				rec.SelectedImageID = selectedImageID
			}
			rec.Settled = false
			rec.Status = "open"
			rec.SettledAt = ""
		}
		updated, bErr := buildImageForecastObject(rec, obj.CreatedAt, now)
		if bErr != nil {
			log.Printf("corpusd: image forecast build id=%s err=%v", obj.CanonicalID, bErr)
			continue
		}
		if pErr := og.PutObject(corpusdWriter(ctx), updated); pErr != nil {
			log.Printf("corpusd: image forecast update id=%s err=%v", obj.CanonicalID, pErr)
		}
	}
}

// SettleImageForecast records non-author settlement for an image forecast
// (oracle_kind in verifier, management, engagement, owner). Rejects self-
// settlement and author-desk calls with errImageForecastForbidden. Replays of
// the identical outcome return Created=false idempotently; conflicting replays
// return errImageForecastConflict.
func (s *Service) SettleImageForecast(ctx context.Context, req ImageForecastSettleRequest) (ImageForecastResult, error) {
	req.OwnerID = strings.TrimSpace(req.OwnerID)
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	req.ForecastID = strings.TrimSpace(req.ForecastID)
	req.OracleKind = strings.ToLower(strings.TrimSpace(req.OracleKind))
	req.ActorDesk = normalizeForecastDesk(req.ActorDesk)
	req.EvidenceRef = strings.TrimSpace(req.EvidenceRef)

	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) || !validEditorialID(req.ForecastID, imageForecastMaxIDRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: owner_id, computer_id, and forecast_id are required and bounded", errImageForecastInvalid)
	}
	if req.FitActual == nil {
		return ImageForecastResult{}, fmt.Errorf("%w: fit_actual is required", errImageForecastInvalid)
	}
	if req.EvidenceRef != "" && !validEditorialText(req.EvidenceRef, imageForecastMaxEvidenceRefRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: evidence_ref is too long or malformed", errImageForecastInvalid)
	}
	expectedActor, ok := expectedActorDeskForOracle(req.OracleKind)
	if !ok {
		return ImageForecastResult{}, fmt.Errorf("%w: oracle_kind must be verifier, management, engagement, or owner", errImageForecastForbidden)
	}
	if req.ActorDesk == "" || !validEditorialID(req.ActorDesk, editorialMaxLabelRunes) {
		return ImageForecastResult{}, fmt.Errorf("%w: actor_desk is required and bounded", errImageForecastForbidden)
	}
	// Tie actor_desk strictly to oracle_kind so no author desk or spoofed
	// sub-address (e.g. texture:doc-ext, research-web) can self-settle or
	// impersonate another oracle (Learning Engine Rule 1).
	if req.ActorDesk != expectedActor {
		return ImageForecastResult{}, fmt.Errorf("%w: actor_desk %q does not match oracle_kind %q", errImageForecastForbidden, req.ActorDesk, req.OracleKind)
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return ImageForecastResult{}, err
	}
	og := s.ogStore()
	if og == nil {
		return ImageForecastResult{}, errors.New("image forecast: object graph store unavailable")
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	obj, err := og.GetObject(ctx, req.ForecastID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return ImageForecastResult{}, fmt.Errorf("%w: %s", errImageForecastNotFound, req.ForecastID)
		}
		return ImageForecastResult{}, err
	}
	if obj.Tombstone || obj.ObjectKind != ogKindImageForecast {
		return ImageForecastResult{}, fmt.Errorf("%w: %s", errImageForecastNotFound, req.ForecastID)
	}
	if obj.OwnerID != req.OwnerID || obj.ComputerID != req.ComputerID {
		return ImageForecastResult{}, fmt.Errorf("%w: forecast belongs to another owner or computer", errImageForecastForbidden)
	}
	rec, err := decodeImageForecastRecord(obj)
	if err != nil {
		return ImageForecastResult{}, err
	}
	if strings.EqualFold(req.ActorDesk, rec.Desk) {
		return ImageForecastResult{}, fmt.Errorf("%w: desk %q cannot self-settle its own forecast", errImageForecastForbidden, req.ActorDesk)
	}
	if rec.Settled {
		if rec.FitActual != nil && *rec.FitActual == *req.FitActual &&
			boolPtrEqual(rec.MultiPhotoActual, req.MultiPhotoActual) &&
			rec.OracleKind == req.OracleKind &&
			strings.EqualFold(rec.SettlerDesk, req.ActorDesk) {
			return ImageForecastResult{ForecastID: rec.ForecastID, Created: false, Forecast: rec}, nil
		}
		return ImageForecastResult{}, fmt.Errorf("%w: forecast %s was already settled by %s", errImageForecastConflict, rec.ForecastID, rec.SettlerDesk)
	}
	now := time.Now().UTC()
	fa := *req.FitActual
	b := brierScore(rec.ExpectedFit, fa)
	rec.Settled = true
	rec.Status = "settled"
	rec.FitActual = &fa
	rec.Brier = &b
	if req.MultiPhotoActual != nil {
		mp := *req.MultiPhotoActual
		mb := brierScore(rec.ExpectedMultiPhoto, mp)
		rec.MultiPhotoActual = &mp
		rec.MultiBrier = &mb
	}
	rec.OracleKind = req.OracleKind
	rec.SettlerDesk = req.ActorDesk
	if req.EvidenceRef != "" {
		rec.EvidenceRef = req.EvidenceRef
	}
	rec.SettledAt = now.Format(time.RFC3339Nano)
	updated, err := buildImageForecastObject(rec, obj.CreatedAt, now)
	if err != nil {
		return ImageForecastResult{}, err
	}
	if err := og.PutObject(corpusdWriter(ctx), updated); err != nil {
		return ImageForecastResult{}, err
	}
	return ImageForecastResult{ForecastID: rec.ForecastID, Created: true, Forecast: rec}, nil
}

// ImagePriors returns aggregate desk/section calibration metrics over recent
// choir.image_forecast rows for owner_id (zero hidden per-user dossiers).
func (s *Service) ImagePriors(ctx context.Context, req ImagePriorsRequest) (ImagePriorsResult, error) {
	req.OwnerID = strings.TrimSpace(req.OwnerID)
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	req.Desk = normalizeForecastDesk(req.Desk)
	req.Section = strings.TrimSpace(req.Section)

	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) {
		return ImagePriorsResult{}, fmt.Errorf("%w: owner_id and computer_id are required and bounded", errImageForecastInvalid)
	}
	if req.Desk != "" && !validForecastDesk(req.Desk) {
		return ImagePriorsResult{}, fmt.Errorf("%w: desk must be research or texture", errImageForecastInvalid)
	}
	if req.Section != "" && !validEditorialText(req.Section, imageForecastMaxSectionRunes) {
		return ImagePriorsResult{}, fmt.Errorf("%w: section is too long or malformed", errImageForecastInvalid)
	}
	limit := req.Limit
	if limit == 0 {
		limit = imageForecastPriorsDefaultLimit
	}
	if limit < 0 || limit > imageForecastPriorsMaxLimit {
		return ImagePriorsResult{}, fmt.Errorf("%w: limit must be between 1 and %d", errImageForecastInvalid, imageForecastPriorsMaxLimit)
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return ImagePriorsResult{}, err
	}
	og := s.ogStore()
	if og == nil {
		return ImagePriorsResult{}, errors.New("image forecast: object graph store unavailable")
	}
	notTombstone := false
	scanLimit := limit
	if req.Desk != "" || req.Section != "" || req.ComputerID != "" {
		scanLimit = imageForecastPriorsMaxLimit
	}
	objs, err := og.ListObjects(ctx, objectgraph.ListFilter{
		Kind:      ogKindImageForecast,
		OwnerID:   req.OwnerID,
		Tombstone: &notTombstone,
		Limit:     scanLimit,
	})
	if err != nil {
		return ImagePriorsResult{}, err
	}

	type accum struct {
		desk, section             string
		settled, open             int
		hits                      int
		brierSum                  float64
		multiCount, multiPositive int
	}
	add := func(a *accum, rec ImageForecastRecord) {
		if !rec.Settled {
			a.open++
			return
		}
		a.settled++
		if rec.FitActual != nil && *rec.FitActual {
			a.hits++
		}
		if rec.Brier != nil {
			a.brierSum += *rec.Brier
		}
		if rec.MultiPhotoActual != nil {
			a.multiCount++
			if *rec.MultiPhotoActual {
				a.multiPositive++
			}
		}
	}
	finish := func(a *accum) ImagePriorsGroup {
		g := ImagePriorsGroup{
			Desk:            a.desk,
			Section:         a.section,
			SettledCount:    a.settled,
			OpenCount:       a.open,
			MultiPhotoCount: a.multiCount,
		}
		if a.settled > 0 {
			g.HitRate = float64(a.hits) / float64(a.settled)
			g.MeanBrier = a.brierSum / float64(a.settled)
		}
		if a.multiCount > 0 {
			g.MultiPhotoRate = float64(a.multiPositive) / float64(a.multiCount)
		}
		return g
	}

	var total accum
	groups := map[string]*accum{}
	matched := 0
	for _, obj := range objs {
		if matched >= limit {
			break
		}
		if obj.Tombstone || obj.ObjectKind != ogKindImageForecast || obj.OwnerID != req.OwnerID {
			continue
		}
		if req.ComputerID != "" && obj.ComputerID != req.ComputerID {
			continue
		}
		rec, dErr := decodeImageForecastRecord(obj)
		if dErr != nil {
			continue
		}
		if req.Desk != "" && rec.Desk != req.Desk {
			continue
		}
		if req.Section != "" && rec.Section != req.Section {
			continue
		}
		matched++
		add(&total, rec)
		gKey := rec.Desk + "\x00" + rec.Section
		ga := groups[gKey]
		if ga == nil {
			ga = &accum{desk: rec.Desk, section: rec.Section}
			groups[gKey] = ga
		}
		add(ga, rec)
	}
	overall := finish(&total)
	groupList := make([]ImagePriorsGroup, 0, len(groups))
	for _, ga := range groups {
		groupList = append(groupList, finish(ga))
	}
	sort.Slice(groupList, func(i, j int) bool {
		if groupList[i].Desk != groupList[j].Desk {
			return groupList[i].Desk < groupList[j].Desk
		}
		return groupList[i].Section < groupList[j].Section
	})
	return ImagePriorsResult{
		OwnerID:         req.OwnerID,
		Desk:            req.Desk,
		Section:         req.Section,
		Total:           overall.SettledCount + overall.OpenCount,
		SettledCount:    overall.SettledCount,
		OpenCount:       overall.OpenCount,
		HitRate:         overall.HitRate,
		MeanBrier:       overall.MeanBrier,
		MultiPhotoCount: overall.MultiPhotoCount,
		MultiPhotoRate:  overall.MultiPhotoRate,
		Groups:          groupList,
	}, nil
}

func forecastHTTPStatus(err error) int {
	switch {
	case errors.Is(err, errImageForecastForbidden), errors.Is(err, errStoryImageForbidden):
		return http.StatusForbidden
	case errors.Is(err, errImageForecastNotFound):
		return http.StatusNotFound
	case errors.Is(err, errImageForecastConflict):
		return http.StatusConflict
	case errors.Is(err, errImageForecastInvalid), errors.Is(err, errStoryImageUnavailable):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

// HandleImageForecast serves POST /internal/platform/images/forecast.
func (h *ObjectGraphHandler) HandleImageForecast(w http.ResponseWriter, r *http.Request) {
	var req ImageForecastRequest
	if !decodeEditorialImageRequest(w, r, &req) {
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image forecast unavailable"})
		return
	}
	res, err := h.readyService.RecordImageForecast(r.Context(), req)
	if err != nil {
		status := forecastHTTPStatus(err)
		if status == http.StatusInternalServerError {
			log.Printf("corpusd: image forecast failed owner=%s computer=%s doc=%q err=%v", req.OwnerID, req.ComputerID, req.DocID, err)
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// HandleImageForecastSettle serves POST /internal/platform/images/forecast-settle.
func (h *ObjectGraphHandler) HandleImageForecastSettle(w http.ResponseWriter, r *http.Request) {
	var req ImageForecastSettleRequest
	if !decodeEditorialImageRequest(w, r, &req) {
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	oracle := strings.ToLower(strings.TrimSpace(req.OracleKind))
	if !trustedInternalCaller(r) && !guestAllowedForecastOracle(oracle) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "guest callers may only settle with oracle_kind verifier or management"})
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image forecast settlement unavailable"})
		return
	}
	res, err := h.readyService.SettleImageForecast(r.Context(), req)
	if err != nil {
		status := forecastHTTPStatus(err)
		if status == http.StatusInternalServerError {
			log.Printf("corpusd: image forecast settle failed owner=%s computer=%s id=%q err=%v", req.OwnerID, req.ComputerID, req.ForecastID, err)
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// HandleImagePriors serves GET /internal/platform/images/priors.
func (h *ObjectGraphHandler) HandleImagePriors(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	q := r.URL.Query()
	ownerID := strings.TrimSpace(q.Get("owner_id"))
	computerID := strings.TrimSpace(q.Get("computer_id"))
	if ownerID == "" || computerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, ownerID, computerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	limit := 0
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 || n > imageForecastPriorsMaxLimit {
			writeJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("limit must be an integer between 1 and %d", imageForecastPriorsMaxLimit)})
			return
		}
		limit = n
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image priors unavailable"})
		return
	}
	res, err := h.readyService.ImagePriors(r.Context(), ImagePriorsRequest{
		OwnerID:    ownerID,
		ComputerID: computerID,
		Desk:       q.Get("desk"),
		Section:    q.Get("section"),
		Limit:      limit,
	})
	if err != nil {
		status := forecastHTTPStatus(err)
		if status == http.StatusInternalServerError {
			log.Printf("corpusd: image priors failed owner=%s computer=%s err=%v", ownerID, computerID, err)
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
