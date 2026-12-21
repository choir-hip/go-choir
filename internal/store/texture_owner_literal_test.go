package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for Store.CreateRevision with WithOwnerLiteralHead (2026-12-21):
//  1. Without WithOwnerLiteralHead, CreateRevision refuses plain-text AuthorUser content containing "[1]" / "Source:" / "{{source:".
//  2. With WithOwnerLiteralHead, CreateRevision accepts plain-text AuthorUser content containing literal "[1]", "Source:" and "{{source:", stores a valid owner-literal BodyDoc, and IsOwnerLiteralRevision is true.
//  3. With WithOwnerLiteralHead, an AuthorAppAgent revision is still refused (body_doc required).
//  4. With WithOwnerLiteralHead, a structured BodyDoc containing "[1]" is still refused under strict Validate.
//  5. With WithOwnerLiteralHead, legacy source sidecars (Citations) are still refused.
func TestCreateRevisionOwnerLiteralHead(t *testing.T) {
	now := time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	literalText := "Fixed Kobo duplicate [1] [1] markers.\nSource: Overnight Campaign Briefing\nSee {{source: ref-1}}."

	seedDoc := func(t *testing.T, s *Store, docID string) {
		t.Helper()
		if err := s.CreateDocument(context.Background(), types.Document{
			DocID: docID, OwnerID: "user-1", Title: "Imported PDF", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("CreateDocument: %v", err)
		}
	}

	t.Run("plain CreateRevision without context flag still refuses [1]", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-strict")
		err := s.CreateRevision(context.Background(), types.Revision{
			RevisionID: "rev-strict", DocID: "doc-strict", OwnerID: "user-1",
			AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
			Content: literalText, CreatedAt: now,
		})
		if !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("CreateRevision without WithOwnerLiteralHead = %v, want ErrInvalidTextureRevision", err)
		}
	})

	t.Run("WithOwnerLiteralHead accepts plain-text AuthorUser with [1] and Source:", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-literal")
		rev := types.Revision{
			RevisionID: "rev-literal", DocID: "doc-literal", OwnerID: "user-1",
			AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
			Content: literalText, CreatedAt: now,
		}
		if err := s.CreateRevision(WithOwnerLiteralHead(context.Background()), rev); err != nil {
			t.Fatalf("CreateRevision with WithOwnerLiteralHead: %v", err)
		}
		got, err := s.GetTextureRevisionOG(context.Background(), "user-1", "rev-literal")
		if err != nil {
			t.Fatalf("GetTextureRevisionOG: %v", err)
		}
		if got.Content != literalText {
			t.Fatalf("stored content = %q, want %q", got.Content, literalText)
		}
		if !IsOwnerLiteralRevision(got) {
			t.Fatalf("stored revision is not recognized by IsOwnerLiteralRevision")
		}
	})

	t.Run("WithOwnerLiteralHead still refuses non-user AuthorKind", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-agent")
		err := s.CreateRevision(WithOwnerLiteralHead(context.Background()), types.Revision{
			RevisionID: "rev-agent", DocID: "doc-agent", OwnerID: "user-1",
			AuthorKind: types.AuthorAppAgent, AuthorLabel: "Texture",
			Content: literalText, CreatedAt: now,
		})
		if !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("agent CreateRevision with WithOwnerLiteralHead = %v, want ErrInvalidTextureRevision", err)
		}
	})

	t.Run("WithOwnerLiteralHead still strictly validates caller-supplied BodyDoc", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-bodydoc")
		doc := texturedoc.StructuredTextureDoc{
			Schema: texturedoc.SchemaV1,
			Doc: texturedoc.Node{
				Type:  "doc",
				Attrs: map[string]any{"id": "doc-node"},
				Content: []texturedoc.Node{{
					Type:    "paragraph",
					Attrs:   map[string]any{"id": "p-1"},
					Content: []texturedoc.Node{{Type: "text", Text: "A claim.[1]"}},
				}},
			},
		}
		bodyDoc, _ := json.Marshal(doc)
		err := s.CreateRevision(WithOwnerLiteralHead(context.Background()), types.Revision{
			RevisionID: "rev-bodydoc", DocID: "doc-bodydoc", OwnerID: "user-1",
			AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
			BodyDoc: bodyDoc, CreatedAt: now,
		})
		if !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("structured BodyDoc with [1] under WithOwnerLiteralHead = %v, want ErrInvalidTextureRevision", err)
		}
	})

	t.Run("WithOwnerLiteralHead still refuses legacy source sidecars", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-sidecar")
		citations := json.RawMessage(`[{"url":"https://example.test","title":"Legacy"}]`)
		err := s.CreateRevision(WithOwnerLiteralHead(context.Background()), types.Revision{
			RevisionID: "rev-sidecar", DocID: "doc-sidecar", OwnerID: "user-1",
			AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
			Content: literalText, Citations: citations, CreatedAt: now,
		})
		if !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("legacy citations sidecar under WithOwnerLiteralHead = %v, want ErrInvalidTextureRevision", err)
		}
	})

	t.Run("WithStrictInitialText overrides WithOwnerLiteralHead in ValidateCreateRevision and CreateRevision", func(t *testing.T) {
		s := textureTestStore(t)
		seedDoc(t, s, "doc-strict-wins")
		ctx := WithOwnerLiteralHead(WithStrictInitialText(context.Background()))
		rev := types.Revision{
			RevisionID: "rev-strict-wins", DocID: "doc-strict-wins", OwnerID: "user-1",
			AuthorKind: types.AuthorUser, AuthorLabel: "user-1",
			Content: literalText, CreatedAt: now,
		}
		if err := ValidateCreateRevision(ctx, rev); !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("ValidateCreateRevision(strict+ownerLiteral) = %v, want ErrInvalidTextureRevision", err)
		}
		if err := s.CreateRevision(ctx, rev); !errors.Is(err, ErrInvalidTextureRevision) {
			t.Fatalf("CreateRevision(strict+ownerLiteral) = %v, want ErrInvalidTextureRevision", err)
		}
	})
}
