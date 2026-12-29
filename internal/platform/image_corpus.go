package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/imageblob"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	ImageCorpusPath         = "/internal/platform/images"
	PublicImageCorpusPrefix = "/api/platform/images/"
	imageCorpusNamespace    = "image-corpus"
	publicationImageSubject = "publication_version"
	// Starting editorial threshold. See the identical-query claim in
	// docs/calibration/claims/20261219T0929Z-image-corpus-identical-query-reuses-artwork.md.
	imageCorpusReuseMinScore = 0.80
)

type ImageFields struct {
	ImageURL        string           `json:"image_url,omitempty"`
	ImageAlt        string           `json:"image_alt,omitempty"`
	ImageProvenance *ImageProvenance `json:"image_provenance,omitempty"`
}

type ImageProvenance struct {
	Rights      string   `json:"rights"`
	Attribution string   `json:"attribution"`
	License     string   `json:"license,omitempty"`
	LicenseURL  string   `json:"license_url,omitempty"`
	SourceURL   string   `json:"source_url,omitempty"`
	Creator     string   `json:"creator,omitempty"`
	ImageID     string   `json:"corpus_image_id"`
	SourceKind  string   `json:"source_kind"`
	AI          bool     `json:"ai_generated"`
	Disclosure  string   `json:"disclosure,omitempty"`
	MatchScore  *float64 `json:"match_score,omitempty"`
	// Label says how the picture relates to the story ("File photo") when
	// it was not chosen for it.
	Label string `json:"label,omitempty"`
	// Caption is the editorial caption stored with the attachment.
	Caption string `json:"caption,omitempty"`
}

type ImageSubject struct {
	Kind        string   `json:"subject_kind"`
	ID          string   `json:"subject_id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Entities    []string `json:"entities,omitempty"`
}

func (s ImageSubject) valid() bool {
	switch s.Kind {
	case publicationImageSubject, "autoradio_segment", "take", "distribution_draft":
		return strings.TrimSpace(s.ID) != "" && len(s.ID) <= 512
	default:
		return false
	}
}

type ImageRegistration struct {
	imagecorpus.Rights
	Data        []byte `json:"data_base64"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Alt         string `json:"alt_text,omitempty"`
	Caption     string `json:"caption,omitempty"`
}

type corpusImage struct {
	Asset      imagecorpus.Asset
	Rights     imagecorpus.Rights
	Alt        string
	SourceKind string
}

const imageCorpusColumns = `i.sha256,i.mime,i.width,i.height,i.bytes,i.variants_json,i.alt_text,i.source_kind,
	i.rights,i.attribution_text,i.license_name,i.license_url,i.creator,i.source_url,
	i.ai_generated,i.disclosure,i.provider,i.model,i.prompt_sha256`

func (i *corpusImage) scan(row interface{ Scan(...any) error }, extra ...any) error {
	var variants string
	a, p := &i.Asset, &i.Rights
	cols := []any{&a.Digest, &a.MIME, &a.Width, &a.Height, &a.Bytes, &variants, &i.Alt, &i.SourceKind,
		&p.Kind, &p.Attribution, &p.License, &p.LicenseURL, &p.Creator, &p.SourceURL,
		&p.AI, &p.Disclosure, &p.Provider, &p.Model, &p.PromptSHA}
	if err := row.Scan(append(cols, extra...)...); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(variants), &a.Variants); err != nil {
		return err
	}
	if err := p.Validate(); err != nil {
		return err
	}
	for _, name := range []string{"web", "thumb", "square"} {
		if v := a.Variants[name]; !imagecorpus.ValidDigest(v.Digest) || v.MIME != "image/jpeg" {
			return errors.New("invalid corpus image variants")
		}
	}
	return nil
}

func (s *Service) imageCAS() *imageblob.Store {
	return imageblob.New(filepath.Join(s.artifactsRoot, imageCorpusNamespace))
}

func (s *Service) readCorpusImage(ctx context.Context, id string) (corpusImage, error) {
	var item corpusImage
	err := item.scan(s.store.corpus().QueryRowContext(ctx, `SELECT `+imageCorpusColumns+
		` FROM image_corpus_items i WHERE i.image_id=? AND NOT i.tombstone`, id))
	return item, err
}

func (s *Service) registerCorpusImage(ctx context.Context, req ImageRegistration) (corpusImage, error) {
	p := req.Rights
	if err := p.Validate(); err != nil {
		return corpusImage{}, err
	}
	id := "img-" + sha256Hex(req.Data)
	if item, err := s.readCorpusImage(ctx, id); !errors.Is(err, sql.ErrNoRows) {
		if err == nil {
			s.tryIndexCorpusImage(ctx, id)
		}
		return item, err
	}
	a, err := imagecorpus.Store(s.imageCAS(), req.Data)
	if err != nil {
		return corpusImage{}, err
	}
	source := "upload"
	switch {
	case p.Kind == "cc-by" || p.Kind == "source-licensed" || (p.Kind == "cc0" && p.SourceURL != ""):
		source = "source-licensed"
	case p.Kind == "generated":
		source = "generated"
	}
	text := imagecorpus.IndexText(req.Title, req.Description, req.Alt)
	_, err = s.store.corpus().ExecContext(ctx, `INSERT INTO image_corpus_items (
		image_id,sha256,rights,attribution_text,license_name,license_url,creator,source_url,source_kind,
		ai_generated,disclosure,provider,model,prompt_sha256,width,height,mime,bytes,variants_json,alt_text,caption,index_text
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT (sha256) DO NOTHING`,
		id, a.Digest, p.Kind, p.Attribution, p.License, p.LicenseURL, p.Creator, p.SourceURL, source,
		p.AI, p.Disclosure, p.Provider, p.Model, p.PromptSHA, a.Width, a.Height, a.MIME, a.Bytes, mustJSON(a.Variants),
		req.Alt, req.Caption, text)
	if err != nil {
		return corpusImage{}, err
	}
	s.tryIndexCorpusImage(ctx, id)
	return s.readCorpusImage(ctx, id)
}

func (s *Store) corpusVector(ctx context.Context, emb embedder.Embedder, opts embedCallOpts, input string) ([]float32, error) {
	if emb == nil {
		return nil, errors.New("no image corpus embedder is configured")
	}
	vs, err := s.embedWithUsage(ctx, emb, opts, []string{input})
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("image corpus embedder returned the wrong vector count")
	}
	return embedder.Reduce(vs[0])
}

// Both registration and the worker derive their input from the metadata
// that won deduplication. index_text already includes the title when supplied.
const corpusImagesMissingVector = `FROM image_corpus_items i
	LEFT JOIN vec_image_corpus v ON v.image_id=i.image_id AND v.model=? AND v.embedding IS NOT NULL
	WHERE NOT i.tombstone AND v.image_id IS NULL`

func (s *Service) tryIndexCorpusImage(ctx context.Context, id string) {
	emb := s.store.embedder()
	if emb == nil {
		return
	}
	var indexText string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT i.index_text `+corpusImagesMissingVector+
		` AND i.image_id=?`, embedder.ModelHash, id).Scan(&indexText)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err == nil {
		input := embedder.DocumentInput("", indexText)
		var vector []float32
		vector, err = s.store.corpusVector(ctx, emb, embedCallOpts{
			Shape: "image_index", Caller: "image_register", Unit: EmbedderUnitBulk, Attempt: 1,
		}, input)
		if err == nil {
			err = s.writeCorpusImageVector(ctx, id, input, vector)
		}
	}
	if err != nil {
		log.Printf("corpusd: image index %s unavailable: %v", id, err)
	}
}

func (s *Service) writeCorpusImageVector(ctx context.Context, id, input string, vector []float32) error {
	_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO vec_image_corpus (image_id,text_sha,model,embedding)
		VALUES (?,?,?,?::halfvec) ON CONFLICT (image_id) DO UPDATE SET
		text_sha=excluded.text_sha, model=excluded.model, embedding=excluded.embedding, refused='', embedded_on=CURRENT_DATE
		WHERE vec_image_corpus.embedding IS NULL OR vec_image_corpus.model<>excluded.model`,
		id, sha256Hex([]byte(input)), embedder.ModelHash, vecLiteral(vector))
	return err
}

func (s *Service) backfillCorpusImageVectors(ctx context.Context, emb embedder.Embedder) error {
	afterID := ""
	for {
		rows, err := s.store.corpus().QueryContext(ctx, `SELECT i.image_id,i.index_text `+corpusImagesMissingVector+
			` AND i.image_id>? ORDER BY i.image_id LIMIT ?`, embedder.ModelHash, afterID, vectorBatch)
		if err != nil {
			return err
		}
		var ids, inputs []string
		for rows.Next() {
			var id, indexText string
			if err := rows.Scan(&id, &indexText); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			inputs = append(inputs, embedder.DocumentInput("", indexText))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		afterID = ids[len(ids)-1]
		vectors, err := s.store.embedWithUsage(ctx, emb, embedCallOpts{
			Shape: "image_backfill", Caller: "image_backfill", Unit: EmbedderUnitBulk, Attempt: 1,
		}, inputs)
		if err != nil {
			return fmt.Errorf("%w: %v", errEmbedderDown, err)
		}
		if len(vectors) != len(ids) {
			return fmt.Errorf("%w: image corpus embedder returned the wrong vector count", errEmbedderDown)
		}
		for i, id := range ids {
			vector, err := embedder.Reduce(vectors[i])
			if err != nil {
				return fmt.Errorf("%w: image corpus vector: %v", errEmbedderDown, err)
			}
			if err := s.writeCorpusImageVector(ctx, id, inputs[i], vector); err != nil {
				return err
			}
		}
	}
}

func (s *Service) lookupCorpusImage(ctx context.Context, query string) (corpusImage, float64, error) {
	var item corpusImage
	emb, unit := s.store.searchEmbedderWithUnit()
	v, err := s.store.corpusVector(ctx, emb, embedCallOpts{
		Shape: "image_query", Caller: "image_lookup", Unit: unit, Attempt: 1,
	}, embedder.QueryInput(query))
	if err != nil {
		return item, 0, fmt.Errorf("%w: %v", errEmbedderDown, err)
	}
	var score float64
	literal := vecLiteral(v)
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT `+imageCorpusColumns+`,1-(v.embedding <=> ?::halfvec)
		FROM vec_image_corpus v JOIN image_corpus_items i USING(image_id)
		WHERE v.model=? AND v.embedding IS NOT NULL AND NOT i.tombstone
		ORDER BY v.embedding <=> ?::halfvec LIMIT 24`, literal, embedder.ModelHash, literal)
	if err != nil {
		return item, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := item.scan(rows, &score); err == nil && score >= imageCorpusReuseMinScore && score <= 1.000001 {
			web := item.Asset.Variants["web"]
			if _, mime, err := s.imageCAS().Get("artifact:sha256:" + web.Digest); err == nil && mime == web.MIME {
				return item, min(score, 1), nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return item, 0, err
	}
	return corpusImage{}, 0, sql.ErrNoRows
}

// StartImageCorpus closes unfinished work and readies the image vector table
// before the listener can accept requests. Boot never resumes a prior claim.
// It starts no background AI image generation: owner ruling, 2026-12-21
// (Autopaper stories never get automatic AI illustrations; researched real
// images are registered and attached explicitly).
func (s *Service) StartImageCorpus(ctx context.Context, gatewayURL string) error {
	if _, err := s.store.corpus().ExecContext(ctx, `UPDATE image_attachments
		SET status='failed',error='interrupted by a restart',updated_at=NOW() WHERE status='pending'`); err != nil {
		return fmt.Errorf("close interrupted image attachments: %w", err)
	}
	if err := s.store.ensureVectorExtension(ctx); err != nil {
		if !errors.Is(err, errVectorExtensionUnavailable) {
			return err
		}
		log.Printf("corpusd: image corpus vector table unavailable: %v", err)
	} else if err := s.store.ensureImageCorpusVectorTable(ctx); err != nil {
		return err
	}
	s.imageGateway = newImageGateway(gatewayURL)
	if s.wikimedia == nil {
		s.wikimedia = newWikimediaClient()
	}
	return nil
}

// EnsureImage claims the subject before doing any lookups or paid work. A
// concurrent caller sees the existing attachment or an empty result while
// the first caller works. A failed lookup releases its claim before paid work.
func (s *Service) EnsureImage(ctx context.Context, subject ImageSubject) (ImageFields, error) {
	return s.ensureImage(ctx, subject, true)
}

func (s *Service) ensureImage(ctx context.Context, subject ImageSubject, allowPaid bool) (fields ImageFields, err error) {
	query := imagecorpus.IndexText(subject.Title, subject.Description, strings.Join(subject.Entities, " "))
	if !subject.valid() || query == "" {
		return fields, errors.New("invalid image subject or missing editorial context")
	}
	result, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments (subject_kind,subject_id,status)
		VALUES (?,?,'pending') ON CONFLICT (subject_kind, subject_id) DO NOTHING`, subject.Kind, subject.ID)
	if err != nil {
		return fields, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fields, err
	}
	if n == 0 {
		return s.readImageAttachment(ctx, subject.Kind, subject.ID), nil
	}

	failure := ""
	defer func() {
		if err == nil && failure != "" {
			return
		}
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if failure == "" {
			if releaseErr := s.releaseImageClaim(save, subject); releaseErr != nil {
				log.Printf("corpusd: image attachment claim could not be released: %v", releaseErr)
				err = errors.Join(err, releaseErr)
			}
			return
		}
		if _, saveErr := s.store.corpus().ExecContext(save, `UPDATE image_attachments SET status='failed',error=?,updated_at=NOW()
			WHERE subject_kind=? AND subject_id=? AND status='pending'`, failure, subject.Kind, subject.ID); saveErr != nil {
			log.Printf("corpusd: image attachment failure could not be recorded: %v", saveErr)
		}
	}()
	item, score, err := s.lookupCorpusImage(ctx, query)
	var match *float64
	source := "generated"
	switch {
	case err == nil:
		source, match = "corpus-reuse", &score
	case errors.Is(err, sql.ErrNoRows):
		// A rights-permitted real image (Wikimedia Commons) is preferred to
		// generated artwork and costs no model call, so it runs first even
		// when paid generation is not allowed.
		failure = "wikimedia image could not be stored"
		real, wmErr := s.fetchWikimediaImage(ctx, subject)
		if wmErr == nil {
			item, source = real, "wikimedia-commons"
			break
		}
		logWikimediaFailure(wmErr)
		failure = ""
		if !allowPaid {
			// A reuse-only miss has attempted no generation. The host may
			// still attach artwork to the subject explicitly.
			return fields, nil
		}
		failure = "image generation unavailable"
		prompt := imagecorpus.EditorialPrompt(query)
		generated, genErr := s.imageGateway.generate(ctx, prompt)
		if genErr != nil {
			return fields, genErr
		}
		failure = "generated image could not be stored"
		item, err = s.registerCorpusImage(ctx, ImageRegistration{
			Rights: imagecorpus.Rights{Kind: "generated", Attribution: "AI illustration generated by Choir",
				AI: true, Disclosure: imagecorpus.Disclosure, Provider: generated.Provider, Model: generated.Model,
				PromptSHA: sha256Hex([]byte(prompt))},
			Data: generated.Data, Title: subject.Title,
			Description: imagecorpus.IndexText(subject.Description, strings.Join(subject.Entities, " ")),
			Alt:         "Abstract illustration for " + imagecorpus.IndexText(subject.Title),
		})
		if err != nil {
			return fields, err
		}
		if item.Rights.Kind != "generated" || item.Rights.PromptSHA != sha256Hex([]byte(prompt)) {
			source = "corpus-reuse"
		}
	default:
		return fields, err
	}
	p := item.provenance(source, match)
	failure = "image attachment could not be written"
	result, err = s.store.corpus().ExecContext(ctx, `UPDATE image_attachments SET status='ready',image_id=?,alt_text=?,
		provenance_json=?,match_score=?,updated_at=NOW() WHERE subject_kind=? AND subject_id=? AND status='pending'`,
		item.Asset.ID(), item.Alt, mustJSON(p), match, subject.Kind, subject.ID)
	if err != nil {
		return fields, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fields, errors.New("image subject no longer has a pending claim")
	}
	return s.imageFields(item.Asset.ID(), "web", item.Alt, p), nil
}

func (s *Service) releaseImageClaim(ctx context.Context, subject ImageSubject) error {
	_, err := s.store.corpus().ExecContext(ctx, `DELETE FROM image_attachments
		WHERE subject_kind=? AND subject_id=? AND status='pending'`, subject.Kind, subject.ID)
	return err
}

func (i corpusImage) provenance(source string, match *float64) *ImageProvenance {
	p := i.Rights
	return &ImageProvenance{Rights: p.Kind, Attribution: p.Attribution, License: p.License, LicenseURL: p.LicenseURL,
		Creator: p.Creator, SourceURL: p.SourceURL, ImageID: i.Asset.ID(), SourceKind: source, AI: p.AI,
		Disclosure: p.Disclosure, MatchScore: match}
}

func (s *Service) imageFields(id, variant, alt string, p *ImageProvenance) ImageFields {
	return ImageFields{ImageURL: s.publicBase() + PublicImageCorpusPrefix + id + "/" + variant, ImageAlt: alt, ImageProvenance: p}
}

func (s *Service) readImageAttachment(ctx context.Context, kind, subjectID string) ImageFields {
	var id, variant, alt, raw string
	query := `SELECT a.image_id,a.variant,a.alt_text,a.provenance_json
		FROM image_attachments a JOIN image_corpus_items i USING(image_id)
		WHERE a.subject_kind=? AND a.subject_id=? AND a.status='ready' AND NOT i.tombstone`
	if kind == publicationImageSubject || kind == entityImageSubject {
		// Owner ruling, 2026-12-21: Autopaper stories never show automatic
		// AI-generated illustrations. Existing generated rows stay stored;
		// they are filtered from reads while researched real images remain
		// visible.
		query += ` AND NOT i.ai_generated AND i.rights <> 'generated'`
	}
	err := s.store.corpus().QueryRowContext(ctx, query, kind, subjectID).Scan(&id, &variant, &alt, &raw)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("corpusd: image attachment read: %v", err)
		}
		return ImageFields{}
	}
	var p ImageProvenance
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return ImageFields{}
	}
	if (kind == publicationImageSubject || kind == entityImageSubject) && (p.AI || p.Rights == "generated") {
		return ImageFields{}
	}
	return s.imageFields(id, variant, alt, &p)
}

// queuePublicationImage carries an existing non-AI artwork attachment from a
// superseded story version onto the new version. Owner ruling, 2026-12-21:
// publishing never generates AI illustrations or attaches artwork on its own;
// researched real images are registered and attached explicitly.
func (s *Service) queuePublicationImage(supersedesVersionID string, subject ImageSubject) {
	prev := strings.TrimSpace(supersedesVersionID)
	if prev == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if refused, err := s.publicationImageRefusalCarried(ctx, prev, subject.ID); err != nil {
		log.Printf("corpusd: no-image carryover from %s to %s failed: %v", prev, subject.ID, err)
		return
	} else if refused {
		return
	}
	if carried, err := s.carryOverPublicationImage(ctx, prev, subject); err != nil {
		log.Printf("corpusd: artwork carryover from %s to %s failed: %v", prev, subject.ID, err)
	} else if !carried {
		return
	}
}

func (s *Service) beginPublicationImage(versionID string) (chan struct{}, bool) {
	s.imageInFlightMu.Lock()
	defer s.imageInFlightMu.Unlock()
	if s.imageInFlight == nil {
		s.imageInFlight = make(map[string]chan struct{})
	}
	if _, exists := s.imageInFlight[versionID]; exists {
		return nil, false
	}
	done := make(chan struct{})
	s.imageInFlight[versionID] = done
	return done, true
}

func (s *Service) endPublicationImage(versionID string, done chan struct{}) {
	s.imageInFlightMu.Lock()
	if cur, ok := s.imageInFlight[versionID]; ok && cur == done {
		delete(s.imageInFlight, versionID)
	}
	s.imageInFlightMu.Unlock()
	close(done)
}

func (s *Service) waitPublicationImage(ctx context.Context, versionID string) {
	s.imageInFlightMu.Lock()
	done := s.imageInFlight[versionID]
	s.imageInFlightMu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// carryOverPublicationImage copies a ready, non-tombstoned, non-AI artwork
// attachment from a superseded story version onto the new version without
// making a model or embedder call.
func (s *Service) carryOverPublicationImage(ctx context.Context, fromVersionID string, to ImageSubject) (bool, error) {
	var imageID, variant, alt, provRaw string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT a.image_id,a.variant,a.alt_text,a.provenance_json
		FROM image_attachments a JOIN image_corpus_items i USING(image_id)
		WHERE a.subject_kind=? AND a.subject_id=? AND a.status='ready' AND NOT i.tombstone
		AND NOT i.ai_generated AND i.rights <> 'generated'`,
		publicationImageSubject, fromVersionID).Scan(&imageID, &variant, &alt, &provRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var p ImageProvenance
	if err := json.Unmarshal([]byte(provRaw), &p); err != nil {
		return false, nil
	}
	if p.AI || p.Rights == "generated" {
		return false, nil
	}
	p.SourceKind = "corpus-reuse"
	_, err = s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status)
		VALUES (?,?,?,?,?,?,'ready') ON CONFLICT (subject_kind, subject_id) DO NOTHING`,
		to.Kind, to.ID, imageID, variant, alt, mustJSON(&p))
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) imageCorpusLiveSet(ctx context.Context, live map[string]struct{}) error {
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT sha256,variants_json FROM image_corpus_items WHERE NOT tombstone`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var digest, raw string
		if err := rows.Scan(&digest, &raw); err != nil {
			return err
		}
		var variants map[string]imagecorpus.Blob
		if err := json.Unmarshal([]byte(raw), &variants); err != nil {
			return fmt.Errorf("invalid image corpus metadata: %w", err)
		}
		live[digest] = struct{}{}
		for _, v := range variants {
			live[v.Digest] = struct{}{}
		}
	}
	return rows.Err()
}

const (
	// imageBackfillFrontWindow is how many of the newest published Autopaper
	// stories one sweep checks for missing artwork.
	imageBackfillFrontWindow = 60
	// imageBackfillSweepInterval is how long a clean sweep rests before
	// checking the front window again.
	imageBackfillSweepInterval = 5 * time.Minute
	// imageBackfillInitialBackoff and imageBackfillMaxBackoff pace retries
	// after a provider/gateway refusal; backoff resets on success.
	imageBackfillInitialBackoff = 30 * time.Second
	imageBackfillMaxBackoff     = 15 * time.Minute
)

type publicationImageBackfillCandidate struct {
	publicationCanonicalID string
	versionID              string
	supersedesVersionID    string
	subject                ImageSubject
}

// BackfillMissingPublicationImages runs one sequential sweep over the newest
// published Autopaper stories, attaching artwork to current versions that
// lack a ready image.
func (s *Service) BackfillMissingPublicationImages(ctx context.Context, limit int) error {
	_, err := s.backfillMissingPublicationImagesSweep(ctx, limit)
	return err
}

func (s *Service) backfillMissingPublicationImagesOnce(ctx context.Context, limit int) error {
	_, err := s.backfillMissingPublicationImagesSweep(ctx, limit)
	return err
}

func (s *Service) startImageBackfill(ctx context.Context) {
	s.imageBackfillMu.Lock()
	if s.imageBackfillStarted {
		s.imageBackfillMu.Unlock()
		return
	}
	s.imageBackfillStarted = true
	s.imageBackfillMu.Unlock()
	go s.runImageBackfillLoop(ctx)
}

// runImageBackfillLoop is the single sequential background worker. It rests
// between clean sweeps and backs off only after a provider refusal.
func (s *Service) runImageBackfillLoop(ctx context.Context) {
	backoff := imageBackfillInitialBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		attached, err := s.backfillMissingPublicationImagesSweep(ctx, imageBackfillFrontWindow)
		if attached > 0 || err == nil {
			backoff = imageBackfillInitialBackoff
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, errImageGatewayUnavailable) || errors.Is(err, errEmbedderDown) {
				log.Printf("corpusd: image backfill backing off %s after provider refusal: %v", backoff, err)
				if !s.waitImageBackfill(ctx, backoff) {
					return
				}
				backoff = min(backoff*2, imageBackfillMaxBackoff)
				continue
			}
			log.Printf("corpusd: image backfill sweep: %v", err)
			if !s.waitImageBackfill(ctx, imageBackfillSweepInterval) {
				return
			}
			continue
		}
		if !s.waitImageBackfill(ctx, imageBackfillSweepInterval) {
			return
		}
	}
}

func (s *Service) waitImageBackfill(ctx context.Context, d time.Duration) bool {
	if s.imageBackfillSleep != nil {
		return s.imageBackfillSleep(ctx, d)
	}
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Service) backfillMissingPublicationImagesSweep(ctx context.Context, limit int) (int, error) {
	if s == nil || s.store == nil || s.store.db == nil {
		return 0, fmt.Errorf("platform service unavailable")
	}
	if limit <= 0 {
		limit = imageBackfillFrontWindow
	}
	og := s.ogStore()
	if og == nil {
		return 0, fmt.Errorf("platform service: object graph store unavailable")
	}
	candidates, err := s.missingPublicationImageCandidates(ctx, og, limit)
	if err != nil {
		return 0, err
	}
	attached := 0
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return attached, err
		}
		done, ok := s.beginPublicationImage(cand.versionID)
		if !ok {
			s.waitPublicationImage(ctx, cand.versionID)
			if ctx.Err() != nil {
				return attached, ctx.Err()
			}
			continue
		}
		resolved, procErr := s.backfillPublicationImage(ctx, og, cand)
		s.endPublicationImage(cand.versionID, done)
		if procErr != nil {
			if errors.Is(procErr, errImageGatewayUnavailable) || errors.Is(procErr, errEmbedderDown) {
				return attached, procErr
			}
			if ctx.Err() != nil {
				return attached, ctx.Err()
			}
			log.Printf("corpusd: image backfill skipped publication version %s: %v", cand.versionID, procErr)
			s.blockImageBackfill(cand.versionID)
			continue
		}
		if resolved {
			attached++
			s.clearImageBackfillBlock(cand.versionID)
		}
	}
	return attached, nil
}

func (s *Service) missingPublicationImageCandidates(ctx context.Context, og *ObjectGraphStore, limit int) ([]publicationImageBackfillCandidate, error) {
	var out []publicationImageBackfillCandidate
	var after *frontCursor
	stories := 0
	for stories < limit {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batchSize := publishedPieceBatch
		if batchSize < 1 {
			batchSize = 1
		}
		if left := limit - stories; batchSize > left {
			batchSize = left
		}
		batch, err := s.frontPublicationBatch(ctx, after, batchSize)
		if err != nil {
			return nil, fmt.Errorf("image backfill: list publications: %w", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, pub := range batch {
			after = frontCursorAt(pub)
			cand, isStory, err := s.backfillCandidateForPublication(ctx, og, pub)
			if err != nil {
				return nil, err
			}
			if !isStory {
				continue
			}
			stories++
			if cand != nil {
				out = append(out, *cand)
			}
			if stories >= limit {
				break
			}
		}
		if len(batch) < batchSize {
			break
		}
	}
	return out, nil
}

func (s *Service) backfillCandidateForPublication(ctx context.Context, og *ObjectGraphStore, pub frontPublicationRow) (*publicationImageBackfillCandidate, bool, error) {
	var meta frontPublicationMeta
	if err := json.Unmarshal(pub.Metadata, &meta); err != nil {
		return nil, false, nil
	}
	if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" || !s.isAutopaperStory(meta) {
		return nil, false, nil
	}
	versions, err := publishedVersions(ctx, og, pub.CanonicalID)
	if err != nil {
		return nil, false, fmt.Errorf("image backfill: versions of %s: %w", pub.CanonicalID, err)
	}
	if len(versions) == 0 {
		return nil, false, nil
	}
	latest := versions[len(versions)-1]
	versionObj, err := og.GetObject(ctx, latest.CanonicalID)
	if err != nil {
		if errors.Is(err, objectgraph.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("image backfill: get version of %s: %w", pub.CanonicalID, err)
	}
	versionMeta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		log.Printf("corpusd: image backfill: skip %s v%d: %v", pub.CanonicalID, latest.Revision, err)
		return nil, false, nil
	}
	versionID := strings.TrimSpace(versionMeta.PublicationVersionID)
	if versionID == "" {
		return nil, false, nil
	}
	manifest, err := s.frontManifest(ctx, og, versionObj.CanonicalID)
	if err != nil {
		log.Printf("corpusd: image backfill: skip %s v%d: %v", pub.CanonicalID, latest.Revision, err)
		return nil, false, nil
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return nil, false, nil
	}
	status, exists, err := s.publicationImageAttachmentStatus(ctx, versionID)
	if err != nil {
		return nil, true, fmt.Errorf("image backfill: attachment %s: %w", versionID, err)
	}
	if exists && status != "failed" {
		return nil, true, nil
	}
	if s.imageBackfillBlocked(versionID) {
		return nil, true, nil
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = strings.TrimSpace(manifest.Title)
	}
	dek := dekFromBodyDoc(manifest.BodyDoc)
	if dek == "" && manifest.StorageRef != "" {
		if content, err := s.readBlob(manifest.StorageRef); err == nil {
			dek = dekFromText(string(content))
		}
	}
	return &publicationImageBackfillCandidate{
		publicationCanonicalID: pub.CanonicalID,
		versionID:              versionID,
		supersedesVersionID:    versionMeta.SupersedesVersionID,
		subject: ImageSubject{
			Kind: publicationImageSubject, ID: versionID, Title: title, Description: dek,
		},
	}, true, nil
}

func (s *Service) backfillPublicationImage(ctx context.Context, og *ObjectGraphStore, cand publicationImageBackfillCandidate) (bool, error) {
	status, exists, err := s.publicationImageAttachmentStatus(ctx, cand.versionID)
	if err != nil {
		return false, err
	}
	if exists && status == "ready" {
		return true, nil
	}
	if exists && status == "pending" {
		return false, nil
	}
	if refused, err := s.publicationImageIsRefused(ctx, cand.versionID); err != nil || refused {
		return false, err
	}
	if exists && status == "failed" {
		if s.imageBackfillBlocked(cand.versionID) {
			return false, nil
		}
		if _, err := s.store.corpus().ExecContext(ctx, `DELETE FROM image_attachments
			WHERE subject_kind=? AND subject_id=? AND status='failed'`,
			publicationImageSubject, cand.versionID); err != nil {
			return false, err
		}
	}
	subject := cand.subject
	if prev := strings.TrimSpace(cand.supersedesVersionID); prev != "" {
		s.waitPublicationImage(ctx, prev)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if carried, err := s.carryOverPublicationImage(ctx, prev, subject); err != nil {
			log.Printf("corpusd: artwork carryover from %s to %s failed: %v", prev, subject.ID, err)
		} else if carried {
			return true, nil
		}
	}
	for _, entity := range storyCentralEntities(ctx, og, cand.publicationCanonicalID) {
		subject.Entities = append(subject.Entities, entity.Label)
	}
	fields, err := s.ensureImage(ctx, subject, true)
	if err != nil {
		return false, err
	}
	return fields.ImageURL != "", nil
}

func (s *Service) publicationImageAttachmentStatus(ctx context.Context, versionID string) (string, bool, error) {
	var status string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT status FROM image_attachments
		WHERE subject_kind=? AND subject_id=?`, publicationImageSubject, versionID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return status, true, nil
}

func (s *Service) imageBackfillBlocked(versionID string) bool {
	s.imageBackfillMu.Lock()
	defer s.imageBackfillMu.Unlock()
	if s.imageBackfillRetryAfter == nil {
		return false
	}
	at, ok := s.imageBackfillRetryAfter[versionID]
	if !ok {
		return false
	}
	if time.Now().Before(at) {
		return true
	}
	delete(s.imageBackfillRetryAfter, versionID)
	return false
}

func (s *Service) blockImageBackfill(versionID string) {
	s.imageBackfillMu.Lock()
	defer s.imageBackfillMu.Unlock()
	if s.imageBackfillRetryAfter == nil {
		s.imageBackfillRetryAfter = make(map[string]time.Time)
	}
	s.imageBackfillRetryAfter[versionID] = time.Now().Add(imageBackfillMaxBackoff)
}

func (s *Service) clearImageBackfillBlock(versionID string) {
	s.imageBackfillMu.Lock()
	defer s.imageBackfillMu.Unlock()
	delete(s.imageBackfillRetryAfter, versionID)
}

var errImageGatewayUnavailable = errors.New("image generation is not available")
