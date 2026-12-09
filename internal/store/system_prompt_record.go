package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// The system prompt record (K7 lane k7-desk-programs): the text of a desk's
// system prompt, kept once per distinct text. loop.progress carries only the
// prompt's sha256; this object is the text that hash names, so a model call
// read years later can be read with the words it was given.
//
// The record is an object of the kernel's kind choir.system_prompt, keyed by
// (owner, computer, sha256). One row per distinct text: the identity is the
// hash, so an unchanged prompt finds its row and writes nothing, and an edited
// prompt is a new row beside the old. A row is never changed or retired: it is
// an object, and the retirement ops name only choir.event. It rides the tape
// like every object: one tape op the first time a hash is written, and none
// after.
//
// It says what the words were. It does not say who may train on them, or on
// what a model said to them: the provider and model of each call are on that
// call's loop.progress line (llm_provider, llm_model, model) and in the
// activation's model.served line.

const ogKindSystemPrompt = objectgraph.ObjectKind("choir.system_prompt")

// maxSystemPromptBytes bounds one record. The largest prompt a desk sends is
// tens of KiB; a prompt over the bound is refused, loudly, rather than cut,
// because a cut text would sit under a hash it does not have.
const maxSystemPromptBytes = 1 << 20

// ErrSystemPromptPermanent marks a refusal that a retry cannot change (a text
// over the bound, not valid UTF-8, not of the hash it was given, or a row under
// the hash holding other text). The runtime does not retry it.
var ErrSystemPromptPermanent = errors.New("system prompt: permanent refusal")

// systemPromptBetweenCheckAndWrite is a test seam: it runs after the unlocked
// check and before the locked one, where another process's append can land.
// systemPromptAfterLockedCheck runs after the locked check and before the
// append, where only the append's condition can refuse. Both nil in the
// product.
var (
	systemPromptBetweenCheckAndWrite func()
	systemPromptAfterLockedCheck     func()
)

// SystemPrompt is the body of a system prompt record.
//
// A text the private-secret scan matches is not kept: Withheld is set, Text is
// empty and Reason names the pattern kinds, so a join by hash reads "withheld"
// and not a hole or a body that no longer hashes to its key (a snapshot blanks
// a column value that matches the scan, snapshot_to.go scanColumnForSecrets).
type SystemPrompt struct {
	SHA256   string `json:"sha256"`
	Text     string `json:"text,omitempty"`
	Withheld bool   `json:"withheld,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// withheldReason reports why text must not be kept, or "". The scan is the
// snapshot's own (LocatePrivateSecrets), run over the text and over the JSON
// body it would be stored in.
func withheldReason(text string) string {
	if len(computerevent.LocatePrivateSecrets([]byte(text))) > 0 {
		return "the text matches the private-secret scan"
	}
	if body, err := json.Marshal(SystemPrompt{Text: text}); err == nil && len(computerevent.LocatePrivateSecrets(body)) > 0 {
		return "the stored body matches the private-secret scan"
	}
	return ""
}

// RecordSystemPrompt keeps text under sha256Hex (the lowercase hex digest of
// the text, which is what loop.progress carries as system_sha256) for the
// owner's computer, and reports whether it wrote the record: false means the
// record was already there, and nothing was written.
//
// The check and the write run under one lock, and the write is conditional on
// the row's absence, so concurrent runs of one desk write one row, and a
// writer that races the check is refused by the condition and finds the row.
// What the store does not remember is whether a write happened: a refused or
// lost write is retried by the next caller, never read as written.
func (s *Store) RecordSystemPrompt(ctx context.Context, ownerID, computerID, sha256Hex, text string) (bool, error) {
	ownerID, computerID, sha256Hex = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(sha256Hex)
	switch {
	case s == nil || s.ogStore == nil:
		return false, errors.New("system prompt: object graph not initialized")
	case ownerID == "" || computerID == "":
		return false, errors.New("system prompt: owner and computer are required")
	case text == "":
		return false, fmt.Errorf("%w: the text is empty", ErrSystemPromptPermanent)
	case len(text) > maxSystemPromptBytes:
		return false, fmt.Errorf("%w: %d bytes is over the %d bound; not recorded", ErrSystemPromptPermanent, len(text), maxSystemPromptBytes)
	case !utf8.ValidString(text):
		// JSON would store U+FFFD for the bad bytes and the row would not hash
		// back to its key.
		return false, fmt.Errorf("%w: the text is not valid UTF-8", ErrSystemPromptPermanent)
	}
	sum := sha256.Sum256([]byte(text))
	if hex.EncodeToString(sum[:]) != sha256Hex {
		return false, fmt.Errorf("%w: the text does not have the sha256 %q it was given", ErrSystemPromptPermanent, sha256Hex)
	}
	ctx = objectgraph.WithReader(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), objectgraph.WriterKernel)

	// The common case, a hash already kept, takes no lock: a loop start never
	// waits for another loop's append.
	if existing, err := s.lifecycleGetObject(ctx, ogKindSystemPrompt, ownerID, computerID, sha256Hex); err == nil {
		return false, sameSystemPrompt(existing, sha256Hex, text)
	}

	if systemPromptBetweenCheckAndWrite != nil {
		systemPromptBetweenCheckAndWrite()
	}
	s.systemPromptMu.Lock()
	defer s.systemPromptMu.Unlock()
	existing, err := s.lifecycleGetObject(ctx, ogKindSystemPrompt, ownerID, computerID, sha256Hex)
	switch {
	case err == nil:
		return false, sameSystemPrompt(existing, sha256Hex, text)
	case !errors.Is(err, ErrNotFound):
		// An unreadable row is not an absent one.
		return false, fmt.Errorf("system prompt: read %s: %w", sha256Hex, err)
	}
	now := time.Now().UTC()
	body := SystemPrompt{SHA256: sha256Hex, Text: text}
	if reason := withheldReason(text); reason != "" {
		body = SystemPrompt{SHA256: sha256Hex, Withheld: true, Reason: reason}
		log.Printf("system prompt record: %s withheld (%s): a role prompt or skill holds credential-shaped text", sha256Hex, reason)
	}
	obj, err := lifecycleObject(ogKindSystemPrompt, ownerID, computerID, sha256Hex, body,
		map[string]any{"sha256": sha256Hex, "computer_id": computerID}, now, now)
	if err != nil {
		return false, err
	}
	if systemPromptAfterLockedCheck != nil {
		systemPromptAfterLockedCheck()
	}
	parts := []objectgraph.WriterBatch{{Writer: objectgraph.WriterKernel, Batch: objectgraph.Batch{Objects: []objectgraph.Object{obj}}}}
	err = s.ogStore.PutBatchSegments(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID}}, parts)
	if errors.Is(err, objectgraph.ErrConflict) {
		// Another writer put the row between the check and the write: it is
		// there, which is what was asked.
		existing, getErr := s.lifecycleGetObject(ctx, ogKindSystemPrompt, ownerID, computerID, sha256Hex)
		if getErr != nil {
			return false, fmt.Errorf("system prompt: read %s after a conflict: %w", sha256Hex, getErr)
		}
		return false, sameSystemPrompt(existing, sha256Hex, text)
	}
	if err != nil {
		return false, fmt.Errorf("system prompt: write %s: %w", sha256Hex, err)
	}
	return true, nil
}

// sameSystemPrompt reports a row under the hash that does not hold the text.
func sameSystemPrompt(obj objectgraph.Object, sha256Hex, text string) error {
	var have SystemPrompt
	if err := json.Unmarshal(obj.Body, &have); err != nil {
		return fmt.Errorf("system prompt: row %s is unreadable: %w", obj.CanonicalID, err)
	}
	if have.Withheld {
		if have.SHA256 == sha256Hex && withheldReason(text) != "" {
			return nil
		}
		return fmt.Errorf("%w: row %s is a withheld record for other text than the %s it is keyed by", ErrSystemPromptPermanent, obj.CanonicalID, sha256Hex)
	}
	if have.SHA256 != sha256Hex || have.Text != text {
		return fmt.Errorf("%w: row %s holds other text than the %s it is keyed by; not overwritten", ErrSystemPromptPermanent, obj.CanonicalID, sha256Hex)
	}
	return nil
}

// GetSystemPrompt reads the record of a system prompt by the sha256 a
// loop.progress line carries. A hash never recorded is ErrNotFound. HOST CODE
// ONLY: it declares the kernel as the reader over the caller's, so a guest- or
// desk-reachable caller would read the owner's prompt
// (TestSystemPromptStoreMethodsAreCalledFromHostCodeOnly).
func (s *Store) GetSystemPrompt(ctx context.Context, ownerID, computerID, sha256Hex string) (SystemPrompt, error) {
	ctx = objectgraph.WithReader(ctx, objectgraph.WriterKernel)
	obj, err := s.lifecycleGetObject(ctx, ogKindSystemPrompt, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(sha256Hex))
	if err != nil {
		return SystemPrompt{}, err
	}
	var out SystemPrompt
	if err := json.Unmarshal(obj.Body, &out); err != nil {
		return SystemPrompt{}, fmt.Errorf("system prompt: decode %s: %w", obj.CanonicalID, err)
	}
	// A row is never served as the text behind a hash it does not have.
	sum := sha256.Sum256([]byte(out.Text))
	if out.SHA256 != strings.TrimSpace(sha256Hex) || (!out.Withheld && hex.EncodeToString(sum[:]) != out.SHA256) {
		return SystemPrompt{}, fmt.Errorf("system prompt: row %s does not hash to its key; not served", obj.CanonicalID)
	}
	return out, nil
}
