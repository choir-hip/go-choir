package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	distplatform "github.com/yusefmosiah/go-choir/internal/distribution/platform"
	"github.com/yusefmosiah/go-choir/internal/imageblob"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	// DistributionPath is the internal host route prefix of the distribution
	// desk.
	DistributionPath = "/internal/platform/distribution"
	// PublicDistributionCardsPrefix is the public square card route.
	PublicDistributionCardsPrefix = "/api/platform/distribution/cards/"
	distributionCardsNamespace    = "distribution-cards"
	distributionAudioNamespace    = "distribution-audio"

	// Built-in Store B record kinds (registered in objectgraph.DefaultRegistry
	// and claimed by kernel service corpusd).
	ogKindDistributionDraft      objectgraph.ObjectKind = "choir.distribution_draft"
	ogKindDistributionApproval   objectgraph.ObjectKind = "choir.distribution_approval"
	ogKindDistributionMetric     objectgraph.ObjectKind = "choir.distribution_metric"
	ogKindDistributionLesson     objectgraph.ObjectKind = "choir.distribution_lesson"
	distributionCreateDraftLimit                        = 256 << 10
)

type distributionRuntime struct {
	repo *distributionRepo
	svc  *distribution.Service
}

// ConfigureDistributionPublishers installs adapter overrides (tests and host
// wiring). It is not a feature switch: every platform still publishes only
// after a verified owner-act approval, and an unconfigured adapter refuses 503.
func (s *Service) ConfigureDistributionPublishers(pubs map[string]distribution.CutPublisher) {
	s.distMu.Lock()
	defer s.distMu.Unlock()
	s.distPublishers = map[string]distribution.CutPublisher{}
	for k, v := range pubs {
		if v != nil {
			s.distPublishers[k] = v
		}
	}
}

// ConfigureDistributionMaildURL sets the maild base URL the newsletter
// adapter uses (CORPUSD_MAILD_URL by default).
func (s *Service) ConfigureDistributionMaildURL(url string) {
	s.distMu.Lock()
	defer s.distMu.Unlock()
	s.distMaildURL = strings.TrimRight(strings.TrimSpace(url), "/")
}

func (s *Service) ensureDistributionRuntimeLocked() *distributionRuntime {
	if s.dist != nil {
		return s.dist
	}
	repo := newDistributionRepo(s.store)
	svc := distribution.NewService(repo, distribution.Options{
		Now:           func() time.Time { return time.Now().UTC() },
		ForecastModel: distribution.DefaultForecastModel,
	})
	s.dist = &distributionRuntime{repo: repo, svc: svc}
	return s.dist
}

// distributionRuntimeReady returns the runtime when StartDistribution has
// been called (or lazily creates the service without adapters, which then
// refuse unconfigured).
func (s *Service) distributionRuntimeReady() *distributionRuntime {
	s.distMu.Lock()
	defer s.distMu.Unlock()
	return s.ensureDistributionRuntimeLocked()
}

func (s *Service) distributionStarted() bool {
	s.distMu.Lock()
	defer s.distMu.Unlock()
	return s.dist != nil
}

// StartDistribution registers the schema-backed runtime, fails in-flight
// publishing rows from a prior process as interrupted by a restart (standing
// scheduled_at approved intents survive), and wires env-driven platform
// adapters. It never resumes work from a prior process.
func (s *Service) StartDistribution(ctx context.Context) error {
	if s == nil || s.store == nil {
		return errors.New("corpusd distribution: service unavailable")
	}
	if _, err := s.store.corpus().ExecContext(ctx, `UPDATE distribution_drafts
		SET state='failed', error='interrupted by a restart', updated_at=NOW()
		WHERE state='publishing'`); err != nil {
		return fmt.Errorf("corpusd distribution: close interrupted drafts: %w", err)
	}
	s.distMu.Lock()
	rt := s.ensureDistributionRuntimeLocked()
	mailURL := strings.TrimSpace(s.distMaildURL)
	if mailURL == "" {
		mailURL = strings.TrimSpace(os.Getenv("CORPUSD_MAILD_URL"))
	}
	if mailURL == "" {
		mailURL = "http://127.0.0.1:8087"
	}
	pubs := map[string]distribution.CutPublisher{
		distribution.PlatformBluesky:    distplatform.BlueskyFromEnv(),
		distribution.PlatformMastodon:   distplatform.MastodonFromEnv(),
		distribution.PlatformX:          distplatform.XFromEnv(),
		distribution.PlatformLinkedIn:   distplatform.LinkedInFromEnv(),
		distribution.PlatformNewsletter: distplatform.NewMailPublisher(distplatform.MailConfig{MaildURL: mailURL}),
		distribution.PlatformCard:       &distributionCardPublisher{svc: s, repo: rt.repo},
	}
	for k, v := range s.distPublishers {
		if v != nil {
			pubs[k] = v
		}
	}
	rt.svc.SetPublishers(pubs)
	s.distMu.Unlock()
	return nil
}

// StartDistributionScheduler runs the scheduled-publish timer (standing
// scheduled_at intents only; a crash leaves publishing rows failed).
func (s *Service) StartDistributionScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	s.distMu.Lock()
	if s.distSchedulerCancel != nil {
		s.distSchedulerCancel()
	}
	schedCtx, cancel := context.WithCancel(ctx)
	s.distSchedulerCancel = cancel
	s.distMu.Unlock()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-schedCtx.Done():
				return
			case <-ticker.C:
				runCtx, runCancel := context.WithTimeout(schedCtx, 2*time.Minute)
				n, err := s.PublishScheduledDistribution(runCtx)
				runCancel()
				if err != nil {
					log.Printf("corpusd: distribution scheduler: %v", err)
				} else if n > 0 {
					log.Printf("corpusd: distribution scheduler: published %d scheduled draft(s)", n)
				}
			}
		}
	}()
}

// PublishScheduledDistribution publishes approved drafts whose scheduled_at
// is due.
func (s *Service) PublishScheduledDistribution(ctx context.Context) (int, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.PublishScheduledDistribution(ctx)
}

// distributionCardPublisher renders and stores the 1080x1080 PNG card in the
// platform CAS and records it in distribution_cards. Card publication is
// internal (no external platform).
type distributionCardPublisher struct {
	svc  *Service
	repo *distributionRepo
}

func (p *distributionCardPublisher) Platform() string { return distribution.PlatformCard }
func (p *distributionCardPublisher) Configured() bool { return true }

func (p *distributionCardPublisher) Publish(ctx context.Context, req distribution.PublishRequest) (distribution.PublishResult, error) {
	var out distribution.PublishResult
	imageData := p.svc.distributionCardImage(ctx, req.Draft, req.Cut)
	cardIn := distribution.CardInputForDraft(req.Draft, req.Cut, imageData)
	data, err := distribution.RenderCard(cardIn)
	if err != nil {
		return out, &distribution.AdapterError{Platform: distribution.PlatformCard, Reason: "card render failed"}
	}
	if len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		return out, &distribution.AdapterError{Platform: distribution.PlatformCard, Reason: "card renderer did not produce PNG"}
	}
	digest := sha256Hex(data)
	cas := imageblob.New(filepath.Join(p.svc.artifactsRoot, distributionCardsNamespace))
	ref, mime, err := cas.Put(data)
	if err != nil || mime != "image/png" || ref != "artifact:sha256:"+digest {
		return out, &distribution.AdapterError{Platform: distribution.PlatformCard, Reason: "card CAS store failed"}
	}
	if err := p.repo.SaveCard(ctx, digest, req.DraftID, req.Cut.CutID, len(data), distribution.CardSize, distribution.CardSize); err != nil {
		return out, &distribution.AdapterError{Platform: distribution.PlatformCard, Reason: "card record failed"}
	}
	assetURL := p.svc.publicBase() + PublicDistributionCardsPrefix + digest + ".png"
	out.Card = &distribution.CardAsset{AssetURL: assetURL, Width: distribution.CardSize, Height: distribution.CardSize, Format: "png"}
	out.PublishedRef = distribution.PublishedRef{
		PlatformPostID: "card-" + digest, URL: assetURL, PublishedAt: distribution.NowStamp(time.Now().UTC()),
	}
	return out, nil
}

func distributionCardImageID(img *distribution.ImageFields, publicBase string) string {
	if img == nil {
		return ""
	}
	if img.ImageProvenance != nil {
		if id := strings.TrimSpace(img.ImageProvenance.ImageID); id != "" {
			return id
		}
	}
	if img.ImageURL == "" {
		return ""
	}
	for _, prefix := range []string{publicBase + PublicImageCorpusPrefix, PublicImageCorpusPrefix} {
		if !strings.HasPrefix(img.ImageURL, prefix) {
			continue
		}
		if parsedID, _, ok := imagecorpus.ParsePath(strings.TrimPrefix(img.ImageURL, prefix)); ok {
			return parsedID
		}
	}
	return ""
}

func (s *Service) distributionCardImage(ctx context.Context, d distribution.DistributionDraft, cut distribution.DistributionCut) []byte {
	img := cut.Image
	if img == nil {
		img = d.Source.Image
	}
	if img == nil {
		return nil
	}
	id := distributionCardImageID(img, s.publicBase())
	if id == "" {
		return nil
	}
	item, err := s.readCorpusImage(ctx, id)
	if err != nil {
		return nil
	}
	v := item.Asset.Variants["square"]
	data, mime, err := s.imageCAS().Get("artifact:sha256:" + v.Digest)
	if err != nil || mime != v.MIME {
		return nil
	}
	return data
}

// distributionCreateDraftRequest is the public/internal POST drafts body.
// Manual input may supply a nested source or the top-level source fields.
type distributionCreateDraftRequest struct {
	SourceKind string                           `json:"source_kind,omitempty"`
	SourceID   string                           `json:"source_id,omitempty"`
	Source     *distribution.DistributionSource `json:"source,omitempty"`
	Cuts       []distribution.DistributionCut   `json:"cuts,omitempty"`
	Platforms  []string                         `json:"platforms,omitempty"`
	Model      string                           `json:"model,omitempty"`
	State      string                           `json:"state,omitempty"`
	Title      string                           `json:"title,omitempty"`
	Excerpt    string                           `json:"excerpt,omitempty"`
	Route      string                           `json:"route,omitempty"`
	DeepLink   string                           `json:"deep_link,omitempty"`
	Image      *distribution.ImageFields        `json:"image,omitempty"`
	Audio      *distribution.SourceAudio        `json:"audio,omitempty"`
}

type distributionEditDraftRequest struct {
	Source    *distribution.DistributionSource `json:"source,omitempty"`
	Cuts      []distribution.DistributionCut   `json:"cuts,omitempty"`
	Platforms []string                         `json:"platforms,omitempty"`
	Model     string                           `json:"model,omitempty"`
}

func toDistributionImageFields(f ImageFields) *distribution.ImageFields {
	if f.ImageURL == "" && f.ImageAlt == "" && f.ImageProvenance == nil {
		return nil
	}
	out := &distribution.ImageFields{ImageURL: f.ImageURL, ImageAlt: f.ImageAlt}
	if p := f.ImageProvenance; p != nil {
		out.ImageProvenance = &distribution.ImageProvenance{
			Rights: p.Rights, Attribution: p.Attribution, License: p.License, LicenseURL: p.LicenseURL,
			SourceURL: p.SourceURL, Creator: p.Creator, ImageID: p.ImageID, SourceKind: p.SourceKind,
			AI: p.AI, Disclosure: p.Disclosure, MatchScore: p.MatchScore,
		}
	}
	return out
}

// CreateDistributionDraft resolves the source (Store B, a Seam 3 payload, or
// Seam 2 image ensure), then validates/inserts the draft. choir_beat_release
// returns the explicit typed 422 SourceError.
func (s *Service) CreateDistributionDraft(ctx context.Context, ownerID string, req distributionCreateDraftRequest) (distribution.DistributionDraft, bool, error) {
	var zero distribution.DistributionDraft
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return zero, false, &distribution.InvalidError{Field: "owner_id", Reason: "is required"}
	}
	sourceKind := strings.TrimSpace(req.SourceKind)
	sourceID := strings.TrimSpace(req.SourceID)
	if sourceKind == distribution.SourceChoirBeatRelease {
		return zero, false, &distribution.SourceError{Kind: sourceKind}
	}
	if req.Source != nil && strings.TrimSpace(req.Source.Kind) == distribution.SourceChoirBeatRelease {
		return zero, false, &distribution.SourceError{Kind: distribution.SourceChoirBeatRelease}
	}
	var src distribution.DistributionSource
	sourceKey := ""
	publicationVersionID := ""
	switch {
	case req.Source != nil:
		src = *req.Source
		if strings.TrimSpace(src.Kind) == "" {
			src.Kind = sourceKind
		}
		if strings.TrimSpace(src.ID) == "" {
			src.ID = sourceID
		}
		if src.Kind == distribution.SourceTextureStory && src.Title != "" && src.Excerpt == "" {
			// caller supplied a manual texture story source
		}
		sourceKey = strings.TrimSpace(src.Kind) + ":" + strings.TrimSpace(src.ID)
	case sourceKind == distribution.SourceTextureStory:
		if sourceID == "" {
			return zero, false, &distribution.InvalidError{Field: "source_id", Reason: "is required for texture_story"}
		}
		resolved, key, versionID, err := s.resolveTextureDistributionSource(ctx, ownerID, sourceID)
		if err != nil {
			return zero, false, err
		}
		src, sourceKey, publicationVersionID = resolved, key, versionID
	case sourceKind == distribution.SourceSpokenTake:
		if sourceID == "" {
			return zero, false, &distribution.InvalidError{Field: "source_id", Reason: "is required for spoken_take"}
		}
		resolved, key, err := s.resolveSpokenTakeDistributionSource(ctx, ownerID, sourceID)
		if err != nil {
			return zero, false, err
		}
		src, sourceKey = resolved, key
	case sourceKind == distribution.SourceAutoradioSegment || (sourceKind == "" && strings.TrimSpace(req.Title) != ""):
		// Manual / autoradio segment input carries its source fields inline.
		if strings.TrimSpace(req.Title) == "" {
			return zero, false, &distribution.InvalidError{Field: "source", Reason: "autoradio_segment requires a source payload with title and excerpt"}
		}
		kind := sourceKind
		if kind == "" {
			kind = distribution.SourceTextureStory
		}
		id := sourceID
		if id == "" {
			id = "manual-" + strings.TrimSpace(req.Title)
		}
		src = distribution.DistributionSource{
			Kind: kind, ID: id, Route: req.Route, Title: req.Title, Excerpt: req.Excerpt,
			DeepLink: req.DeepLink, Image: req.Image, Audio: req.Audio,
		}
		sourceKey = kind + ":" + id
	case sourceKind == "":
		return zero, false, &distribution.InvalidError{Field: "source_kind", Reason: "is required"}
	default:
		if !distribution.ValidSourceKind(sourceKind) {
			return zero, false, &distribution.InvalidError{Field: "source_kind", Reason: "is not a supported distribution source kind"}
		}
		return zero, false, &distribution.InvalidError{Field: "source", Reason: "is required"}
	}
	return s.createDistributionDraftFromResolvedSource(ctx, ownerID, src, sourceKey, publicationVersionID, req)
}

func distributionImageMissing(img *distribution.ImageFields) bool {
	return img == nil || strings.TrimSpace(img.ImageURL) == ""
}

func distributionDraftLacksImage(draft distribution.DistributionDraft) bool {
	if distributionImageMissing(draft.Source.Image) {
		return true
	}
	for i := range draft.Cuts {
		if distributionImageMissing(draft.Cuts[i].Image) {
			return true
		}
	}
	return false
}

// distributionDraftImageRepairable reports whether a draft returned by an
// idempotent create can still take a newly ready source image. Approved,
// publishing and published drafts are immutable and keep their old hash.
func distributionDraftImageRepairable(state string) bool {
	return state == distribution.StateDraft || state == distribution.StatePendingApproval
}

func (s *Service) createDistributionDraftFromResolvedSource(ctx context.Context, ownerID string, src distribution.DistributionSource, sourceKey, publicationVersionID string, req distributionCreateDraftRequest) (distribution.DistributionDraft, bool, error) {
	draftID := distribution.NewDraftID()
	if src.Kind == distribution.SourceTextureStory && strings.TrimSpace(publicationVersionID) != "" && distributionImageMissing(src.Image) {
		// Wait for any in-flight publication image generation before reading
		// the attachment so concurrent publish + distribution draft never
		// races into a second paid image generation for the same story.
		s.waitPublicationImage(ctx, publicationVersionID)
		if fields := s.readImageAttachment(ctx, publicationImageSubject, publicationVersionID); fields.ImageURL != "" {
			src.Image = toDistributionImageFields(fields)
		}
	}
	// Only standalone drafts without a backing publication version generate
	// their own artwork; texture stories own image generation (and its
	// allowPaid policy) on publication_version.
	if src.Image == nil && strings.TrimSpace(src.Title) != "" && !(src.Kind == distribution.SourceTextureStory && strings.TrimSpace(publicationVersionID) != "") {
		fields, err := s.ensureImage(ctx, ImageSubject{
			Kind: "distribution_draft", ID: draftID, Title: src.Title, Description: src.Excerpt,
		}, true)
		if err != nil {
			// Artwork is best-effort; drafting never fails on image generation.
			log.Printf("corpusd: distribution image unavailable for draft %s: %v", draftID, err)
		} else if fields.ImageURL != "" {
			src.Image = toDistributionImageFields(fields)
		}
	}
	input := distribution.CreateDraftInput{
		DraftID: draftID, Source: src, SourceKey: sourceKey, Platforms: req.Platforms,
		Cuts: req.Cuts, Model: req.Model, State: req.State,
	}
	rt := s.distributionRuntimeReady()
	stored, created, err := rt.svc.CreateDraft(ctx, ownerID, input)
	if err != nil {
		return stored, created, err
	}
	if stored.Source.Kind == distribution.SourceTextureStory && strings.TrimSpace(publicationVersionID) != "" &&
		distributionDraftLacksImage(stored) && distributionDraftImageRepairable(stored.State) {
		image := src.Image
		if distributionImageMissing(image) {
			if fields := s.readImageAttachment(ctx, publicationImageSubject, publicationVersionID); fields.ImageURL != "" {
				image = toDistributionImageFields(fields)
			}
		}
		if !distributionImageMissing(image) {
			repairedSrc := stored.Source
			repairedSrc.Image = image
			repaired, rerr := rt.svc.EditDraft(ctx, ownerID, stored.DraftID, distribution.EditDraftInput{
				Source: &repairedSrc,
				Cuts:   distributionCutsWithImage(stored.Cuts, image),
			})
			if rerr == nil {
				stored = repaired
			} else if errors.Is(rerr, distribution.ErrConflict) {
				if latest, gerr := rt.svc.GetDraft(ctx, ownerID, stored.DraftID); gerr == nil && latest != nil {
					stored = *latest
				}
			} else {
				log.Printf("corpusd: distribution draft %s image refresh: %v", stored.DraftID, rerr)
			}
		}
	}
	return stored, created, nil
}

func distributionCutsWithImage(cuts []distribution.DistributionCut, image *distribution.ImageFields) []distribution.DistributionCut {
	out := append([]distribution.DistributionCut(nil), cuts...)
	for i := range out {
		if distributionImageMissing(out[i].Image) {
			cp := *image
			out[i].Image = &cp
		}
	}
	return out
}

func (s *Service) resolveTextureDistributionSource(ctx context.Context, ownerID, sourceID string) (distribution.DistributionSource, string, string, error) {
	var zero distribution.DistributionSource
	var bundle *PublicationBundle
	var err error
	if strings.HasPrefix(sourceID, "/pub/") {
		bundle, err = s.GetPublicationBundleByRoute(ctx, sourceID)
	} else if strings.HasPrefix(sourceID, "pub-") {
		meta, merr := s.lookupPublicationVersionMeta(ctx, ownerID, sourceID)
		if merr != nil {
			return zero, "", "", merr
		}
		route := meta.PermalinkPath
		if route == "" && meta.RoutePath != "" {
			route = strings.TrimRight(meta.RoutePath, "/") + "/v" + strconv.Itoa(meta.Revision)
		}
		if route == "" {
			return zero, "", "", distribution.ErrNotFound
		}
		bundle, err = s.GetPublicationBundleByRoute(ctx, route)
	} else {
		return zero, "", "", &distribution.InvalidError{Field: "source_id", Reason: "texture_story source_id must be a /pub/... route or publication/version id"}
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, objectgraph.ErrNotFound) {
			return zero, "", "", distribution.ErrNotFound
		}
		return zero, "", "", err
	}
	if bundle == nil {
		return zero, "", "", distribution.ErrNotFound
	}
	excerpt := distributionTextExcerpt(bundle.Artifact.Content, 600)
	if excerpt == "" {
		excerpt = distributionTextExcerpt(bundle.Publication.Title, 600)
	}
	title := strings.TrimSpace(bundle.Publication.Title)
	if title == "" {
		title = "Untitled story"
	}
	permalink := bundle.Route.Permalink
	if permalink == "" {
		permalink = bundle.Route.Bare
	}
	src := distribution.DistributionSource{
		Kind:     distribution.SourceTextureStory,
		ID:       bundle.Publication.ID,
		Route:    permalink,
		Title:    title,
		Excerpt:  excerpt,
		DeepLink: s.publicBase() + permalink,
		Image:    toDistributionImageFields(s.readImageAttachment(ctx, publicationImageSubject, bundle.Version.ID)),
	}
	key := distribution.SourceTextureStory + ":" + bundle.Publication.ID + ":" + bundle.Version.ID
	return src, key, bundle.Version.ID, nil
}

func (s *Service) lookupPublicationVersionMeta(ctx context.Context, ownerID, sourceID string) (versionMetadata, error) {
	if canonical, err := publicationVersionCanonicalID(ownerID, sourceID); err == nil {
		if obj, err := s.ogStore().GetObject(ctx, canonical); err == nil {
			return decodeVersionMetadata(obj)
		}
	}
	var metaRaw string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT metadata FROM og_objects
		WHERE object_kind='choir.publication_version' AND owner_id=? AND tombstone=FALSE
		AND metadata::jsonb->>'publication_id'=?
		ORDER BY (metadata::jsonb->>'revision')::int DESC LIMIT 1`, ownerID, sourceID).Scan(&metaRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return versionMetadata{}, distribution.ErrNotFound
	}
	if err != nil {
		// sourceID may itself be a publication version id that is not this
		// owner's or does not exist.
		return versionMetadata{}, distribution.ErrNotFound
	}
	var meta versionMetadata
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		return versionMetadata{}, err
	}
	return meta, nil
}

func distributionTextExcerpt(text string, max int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

func (s *Service) resolveSpokenTakeDistributionSource(ctx context.Context, ownerID, sourceID string) (distribution.DistributionSource, string, error) {
	var zero distribution.DistributionSource
	sourceID = strings.TrimSpace(sourceID)
	if distribution.ValidTakeRecordID(sourceID) {
		rec, err := newDistributionRepo(s.store).GetTake(ctx, ownerID, sourceID)
		if err != nil {
			return zero, "", err
		}
		if rec == nil {
			return zero, "", distribution.ErrNotFound
		}
		return distributionSourceFromTake(*rec, s.publicBase()), distribution.SourceSpokenTake + ":" + rec.TakeRecordID, nil
	}
	if types.TakeIDRe.MatchString(sourceID) {
		og, err := s.takeStore()
		if err != nil {
			return zero, "", err
		}
		row, err := s.getTakeRow(ctx, og, sourceID)
		if err != nil {
			return zero, "", err
		}
		if row == nil || row.State != TakeStateLive {
			return zero, "", distribution.ErrNotFound
		}
		if row.PublisherKey != types.TakePublisherKey(ownerID) {
			return zero, "", distribution.ErrForbidden
		}
		var image *distribution.ImageFields
		if fields := s.readImageAttachment(ctx, "take", sourceID); fields.ImageURL != "" {
			image = toDistributionImageFields(fields)
		}
		var responds *distribution.TakeRespondsTo
		if row.RespondsTo != nil {
			responds = &distribution.TakeRespondsTo{Route: row.RespondsTo.Route, Title: row.RespondsTo.Title}
		}
		src := distribution.DistributionSource{
			Kind: distribution.SourceSpokenTake, ID: sourceID,
			Title: "Spoken take by " + row.Publisher, Excerpt: distributionTextExcerpt(row.Transcript, 600),
			Audio: &distribution.SourceAudio{URL: s.publicBase() + "/api/platform/takes/" + sourceID + "/audio", EndSeconds: min(row.DurationSeconds, 15), MimeType: "audio/mp4"},
			Image: image,
		}
		if responds != nil && responds.Route != "" {
			src.Route = responds.Route
			src.DeepLink = s.publicBase() + responds.Route
		}
		return src, distribution.SourceSpokenTake + ":" + sourceID, nil
	}
	return zero, "", &distribution.InvalidError{Field: "source_id", Reason: "spoken_take source_id must be a distribution take_record_id or live platform take id"}
}

func distributionSourceFromTake(rec distribution.TakeRecord, publicBase string) distribution.DistributionSource {
	if strings.TrimSpace(publicBase) == "" {
		publicBase = "https://choir.news"
	}
	src := distribution.DistributionSource{
		Kind:    distribution.SourceSpokenTake,
		ID:      rec.TakeRecordID,
		Title:   rec.Title,
		Excerpt: distributionTextExcerpt(rec.Transcript, 600),
		Image:   rec.Image,
		Audio: &distribution.SourceAudio{
			URL: rec.AudioURL, StartSeconds: 0, EndSeconds: min(rec.DurationSeconds, 15), MimeType: rec.MimeType,
		},
	}
	if rec.RespondsTo != nil && strings.TrimSpace(rec.RespondsTo.Route) != "" {
		src.Route = rec.RespondsTo.Route
		if strings.HasPrefix(rec.RespondsTo.Route, "https://") {
			src.DeepLink = rec.RespondsTo.Route
		} else if strings.HasPrefix(rec.RespondsTo.Route, "/") {
			src.DeepLink = strings.TrimRight(publicBase, "/") + rec.RespondsTo.Route
		}
	}
	return src
}

// distributionTakeInput is the internal/API body of POST /distribution/takes.
type distributionTakeInput struct {
	OwnerID         string                       `json:"owner_id,omitempty"`
	TakeRecordID    string                       `json:"take_record_id,omitempty"`
	SourceTakeID    *string                      `json:"source_take_id,omitempty"`
	PublisherHandle *string                      `json:"publisher_handle,omitempty"`
	RecordedAt      string                       `json:"recorded_at,omitempty"`
	DurationSeconds float64                      `json:"duration_seconds,omitempty"`
	AudioURL        string                       `json:"audio_url,omitempty"`
	MimeType        string                       `json:"mime_type,omitempty"`
	SHA256          string                       `json:"sha256,omitempty"`
	Transcript      string                       `json:"transcript,omitempty"`
	Title           string                       `json:"title,omitempty"`
	RespondsTo      *distribution.TakeRespondsTo `json:"responds_to,omitempty"`
	Rights          distribution.TakeRights      `json:"rights,omitempty"`
	State           string                       `json:"state,omitempty"`
	Image           *distribution.ImageFields    `json:"image,omitempty"`
	AudioBase64     string                       `json:"audio_base64,omitempty"`
}

// CreateDistributionTake validates and stores a Seam 3 TakeRecord from
// either a live platform take (audio read via TakeAudio) or uploaded audio
// (stored in the platform CAS under distribution-audio). It is idempotent on
// the source key. A created record also queues a spoken_take draft.
func (s *Service) CreateDistributionTake(ctx context.Context, in distributionTakeInput) (distribution.TakeRecord, bool, error) {
	var zero distribution.TakeRecord
	ownerID := strings.TrimSpace(in.OwnerID)
	if ownerID == "" {
		return zero, false, &distribution.InvalidError{Field: "owner_id", Reason: "is required"}
	}
	if in.SourceTakeID != nil && strings.TrimSpace(*in.SourceTakeID) != "" && strings.TrimSpace(in.AudioBase64) != "" {
		return zero, false, &distribution.InvalidError{Field: "source_take_id", Reason: "provide either source_take_id or uploaded audio, not both"}
	}
	rec := distribution.TakeRecord{
		TakeRecordID: in.TakeRecordID, SourceTakeID: in.SourceTakeID, PublisherHandle: in.PublisherHandle,
		RecordedAt: in.RecordedAt, DurationSeconds: in.DurationSeconds, AudioURL: in.AudioURL,
		MimeType: in.MimeType, SHA256: in.SHA256, Transcript: in.Transcript, Title: in.Title,
		RespondsTo: in.RespondsTo, Rights: in.Rights, State: in.State, Image: in.Image,
	}
	if rec.TakeRecordID == "" {
		rec.TakeRecordID = distribution.NewTakeRecordID()
	}
	audioRef := ""
	if rec.SourceTakeID != nil && strings.TrimSpace(*rec.SourceTakeID) != "" {
		sourceTakeID := strings.TrimSpace(*rec.SourceTakeID)
		if !types.TakeIDRe.MatchString(sourceTakeID) {
			return zero, false, &distribution.InvalidError{Field: "source_take_id", Reason: "must be take-<16 hex>"}
		}
		og, err := s.takeStore()
		if err != nil {
			return zero, false, err
		}
		row, err := s.getTakeRow(ctx, og, sourceTakeID)
		if err != nil {
			return zero, false, err
		}
		if row == nil || row.State != TakeStateLive {
			return zero, false, distribution.ErrNotFound
		}
		if row.PublisherKey != types.TakePublisherKey(ownerID) {
			return zero, false, distribution.ErrForbidden
		}
		audio, err := s.TakeAudio(ctx, sourceTakeID)
		if err != nil || len(audio) == 0 {
			return zero, false, &distribution.InvalidError{Field: "source_take_id", Reason: "platform take has no audio"}
		}
		sum := sha256.Sum256(audio)
		if rec.SHA256 == "" {
			rec.SHA256 = hex.EncodeToString(sum[:])
		}
		if rec.DurationSeconds == 0 {
			rec.DurationSeconds = row.DurationSeconds
		}
		if rec.Transcript == "" {
			rec.Transcript = row.Transcript
		}
		if rec.Title == "" {
			rec.Title = "Spoken take by " + row.Publisher
		}
		if rec.AudioURL == "" {
			rec.AudioURL = s.publicBase() + "/api/platform/takes/" + sourceTakeID + "/audio"
		}
		if rec.MimeType == "" {
			rec.MimeType = "audio/mp4"
		}
		if rec.RecordedAt == "" {
			rec.RecordedAt = row.PublishedAt
		}
		if rec.RespondsTo == nil && row.RespondsTo != nil {
			rec.RespondsTo = &distribution.TakeRespondsTo{Route: row.RespondsTo.Route, Title: row.RespondsTo.Title}
		}
		if rec.PublisherHandle == nil {
			h := row.Publisher
			rec.PublisherHandle = &h
		}
	} else {
		audio, err := base64.StdEncoding.DecodeString(in.AudioBase64)
		if err != nil || len(audio) == 0 {
			return zero, false, &distribution.InvalidError{Field: "audio_base64", Reason: "uploaded audio is required"}
		}
		if len(audio) > TakeMaxBytes {
			return zero, false, &distribution.InvalidError{Field: "audio_base64", Reason: "audio is over 524288 bytes"}
		}
		sum := sha256.Sum256(audio)
		if rec.SHA256 == "" {
			rec.SHA256 = hex.EncodeToString(sum[:])
		}
		if rec.SHA256 != hex.EncodeToString(sum[:]) {
			return zero, false, &distribution.InvalidError{Field: "sha256", Reason: "audio does not match its sha256"}
		}
		secs, err := takeAudioSeconds(audio)
		if err != nil {
			return zero, false, err
		}
		if secs < TakeHeaderMinSeconds || secs > TakeHeaderMaxSeconds {
			return zero, false, &distribution.InvalidError{Field: "duration_seconds", Reason: "audio header length is outside the bound"}
		}
		if rec.DurationSeconds != 0 && (rec.DurationSeconds < 3 || rec.DurationSeconds > 60) {
			return zero, false, &distribution.InvalidError{Field: "duration_seconds", Reason: "must be 3 to 60"}
		}
		if rec.DurationSeconds != 0 && (rec.DurationSeconds-secs > takeDurationSlack || secs-rec.DurationSeconds > takeDurationSlack) {
			return zero, false, &distribution.InvalidError{Field: "duration_seconds", Reason: "does not match the audio header"}
		}
		rec.DurationSeconds = secs
		if rec.RecordedAt == "" {
			rec.RecordedAt = time.Now().UTC().Format(time.RFC3339)
		}
		if rec.MimeType == "" {
			rec.MimeType = "audio/mp4"
		}
		if rec.Title == "" {
			return zero, false, &distribution.InvalidError{Field: "title", Reason: "is required"}
		}
		if rec.AudioURL == "" {
			rec.AudioURL = s.publicBase() + "/api/distribution/takes/" + rec.TakeRecordID + "/audio"
		}
		if rec.Rights.Basis == "" {
			rec.Rights.Basis = "owner-recorded"
		}
		audioRef = filepath.Join(distributionAudioNamespace, "sha256", rec.SHA256+".m4a")
		if err := s.writeBlob(audioRef, audio); err != nil {
			return zero, false, err
		}
	}
	rec.AudioRef = audioRef
	rt := s.distributionRuntimeReady()
	stored, created, err := rt.svc.CreateTakeRecord(ctx, ownerID, rec)
	if err != nil {
		return zero, false, err
	}
	if created {
		// C3: a new spoken take queues a draft. Drafting failure never fails
		// the take record itself.
		if _, _, derr := s.createDistributionDraftFromResolvedSource(ctx, ownerID,
			distributionSourceFromTake(stored, s.publicBase()), distribution.SourceSpokenTake+":"+stored.TakeRecordID, "",
			distributionCreateDraftRequest{}); derr != nil && !errors.Is(derr, distribution.ErrConflict) {
			log.Printf("corpusd: distribution draft from take %s unavailable: %v", stored.TakeRecordID, derr)
		}
	}
	return stored, created, nil
}

func (s *Service) GetDistributionTake(ctx context.Context, ownerID, takeRecordID string) (*distribution.TakeRecord, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.GetTake(ctx, ownerID, takeRecordID)
}

func (s *Service) ListDistributionTakes(ctx context.Context, ownerID string, limit int) ([]distribution.TakeRecord, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.ListTakes(ctx, ownerID, limit)
}

// DistributionTakeAudio returns the audio bytes of an owned take record: the
// stored upload from the platform CAS, or the live platform take's bytes.
func (s *Service) DistributionTakeAudio(ctx context.Context, ownerID, takeRecordID string) ([]byte, string, error) {
	rec, err := s.GetDistributionTake(ctx, ownerID, takeRecordID)
	if err != nil {
		return nil, "", err
	}
	if rec == nil {
		return nil, "", distribution.ErrNotFound
	}
	if rec.AudioRef != "" {
		data, err := s.readBlob(rec.AudioRef)
		if err != nil {
			return nil, "", err
		}
		return data, "audio/mp4", nil
	}
	if rec.SourceTakeID != nil {
		data, err := s.TakeAudio(ctx, *rec.SourceTakeID)
		if err != nil {
			return nil, "", err
		}
		if len(data) == 0 {
			return nil, "", distribution.ErrNotFound
		}
		return data, "audio/mp4", nil
	}
	return nil, "", distribution.ErrNotFound
}

func (s *Service) GetDistributionDraft(ctx context.Context, ownerID, draftID string) (*distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.GetDraft(ctx, ownerID, draftID)
}

func (s *Service) ListDistributionDrafts(ctx context.Context, ownerID, state string, limit int) ([]distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.ListDrafts(ctx, ownerID, state, limit)
}

func (s *Service) EditDistributionDraft(ctx context.Context, ownerID, draftID string, in distributionEditDraftRequest) (distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.EditDraft(ctx, ownerID, draftID, distribution.EditDraftInput{
		Source: in.Source, Cuts: in.Cuts, Platforms: in.Platforms, Model: in.Model,
	})
}

func (s *Service) SubmitDistributionDraft(ctx context.Context, ownerID, draftID string) (distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.SubmitDraft(ctx, ownerID, draftID)
}

func (s *Service) ApproveDistributionDraft(ctx context.Context, ownerID, draftID string, in distribution.ApproveInput) (distribution.DistributionDraft, distribution.ApprovalRow, bool, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.ApproveDraft(ctx, ownerID, draftID, in)
}

func (s *Service) RejectDistributionDraft(ctx context.Context, ownerID, draftID, reason string) (distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.RejectDraft(ctx, ownerID, draftID, reason)
}

func (s *Service) PublishDistributionDraft(ctx context.Context, ownerID, draftID string) (distribution.DistributionDraft, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.PublishDraft(ctx, ownerID, draftID)
}

func (s *Service) IngestDistributionMetric(ctx context.Context, ownerID string, m distribution.MetricSnapshot) (distribution.MetricSnapshot, []distribution.Lesson, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.IngestMetric(ctx, ownerID, m)
}

func (s *Service) ListDistributionMetrics(ctx context.Context, ownerID, draftID string) ([]distribution.MetricSnapshot, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.ListMetrics(ctx, ownerID, draftID)
}

func (s *Service) DistributionCalibration(ctx context.Context, ownerID string) (distribution.CalibrationSummary, error) {
	rt := s.distributionRuntimeReady()
	return rt.svc.CalibrationDigest(ctx, ownerID)
}

// distributionCardBytes reads a stored card by digest, re-verifying its
// SHA-256 and PNG signature/1080 dimensions.
func (s *Service) distributionCardBytes(ctx context.Context, digest string) ([]byte, error) {
	if !distribution.ValidSHA256(digest) {
		return nil, distribution.ErrNotFound
	}
	ok, err := newDistributionRepo(s.store).GetCard(ctx, digest)
	if err != nil || !ok {
		return nil, distribution.ErrNotFound
	}
	cas := imageblob.New(filepath.Join(s.artifactsRoot, distributionCardsNamespace))
	data, mime, err := cas.Get("artifact:sha256:" + digest)
	if err != nil || mime != "image/png" || sha256Hex(data) != digest {
		return nil, errors.New("distribution card digest mismatch")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != distribution.CardSize || cfg.Height != distribution.CardSize {
		return nil, errors.New("distribution card dimensions invalid")
	}
	return data, nil
}

// queueDistributionFromPublication enqueues a draft for a newly published
// texture story version off the publish response path. Idempotent on
// (publication_id, version_id). A failure is logged and never fails publish.
func (s *Service) queueDistributionFromPublication(ownerID, versionID string) {
	if !s.distributionStarted() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		src, key, resolvedVersionID, err := s.resolveTextureDistributionSource(ctx, ownerID, versionID)
		if err != nil {
			log.Printf("corpusd: distribution draft for publication version %s unavailable: %v", versionID, err)
			return
		}
		if resolvedVersionID == "" {
			resolvedVersionID = versionID
		}
		if _, _, err := s.createDistributionDraftFromResolvedSource(ctx, ownerID, src, key, resolvedVersionID, distributionCreateDraftRequest{}); err != nil {
			log.Printf("corpusd: distribution draft for publication version %s unavailable: %v", versionID, err)
		}
	}()
}
