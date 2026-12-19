package owneract

import (
	"crypto/ed25519"
	"crypto/rand"
	"reflect"
	"testing"
	"time"
)

// Failure list for ActDistributionPublish (Track 4b, Seam 3):
//   - the subject does not bind the trimmed draft id and version hash;
//   - platforms are not sorted and deduplicated, so a differently ordered
//     request would not match the signed subject;
//   - a distribution receipt verifies as a platform act for another owner or
//     version, or as another act kind.
func TestDistributionPublishSubjectBindsExactDraftVersionAndSortedPlatforms(t *testing.T) {
	subject := DistributionPublishSubject(" draft-1 ", " hash-1 ", []string{"x", "bluesky", " x ", "", "mastodon"})
	want := map[string]any{
		"draft_id":     "draft-1",
		"version_hash": "hash-1",
		"platforms":    []string{"bluesky", "mastodon", "x"},
	}
	if !reflect.DeepEqual(subject, want) {
		t.Fatalf("subject = %#v, want %#v", subject, want)
	}
}

func TestDistributionPublishReceiptVerifiesAsPlatformActOnly(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewSigner(private)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewVerifier(signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	receipt, err := signer.Mint(Act{
		Kind: ActDistributionPublish, OwnerUserID: "owner-a", AuthMethod: AuthMethodSession,
		CredentialRef: "session:test", ComputerID: PlatformComputerID,
		Subject: DistributionPublishSubject("draft-1", "hash-1", []string{"x", "bluesky"}),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := verifier.Verify(receipt, PlatformComputerID, ActDistributionPublish, now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if verified.SubjectString("draft_id") != "draft-1" || verified.SubjectString("version_hash") != "hash-1" {
		t.Fatalf("subject = %#v", verified.Subject)
	}
	switch platforms := verified.Subject["platforms"].(type) {
	case []any:
		if len(platforms) != 2 || platforms[0] != "bluesky" || platforms[1] != "x" {
			t.Fatalf("platforms = %#v", verified.Subject["platforms"])
		}
	case []string:
		if len(platforms) != 2 || platforms[0] != "bluesky" || platforms[1] != "x" {
			t.Fatalf("platforms = %#v", verified.Subject["platforms"])
		}
	default:
		t.Fatalf("platforms = %#v", verified.Subject["platforms"])
	}
	if _, err := verifier.Verify(receipt, "computer-a", ActDistributionPublish, now); err == nil {
		t.Fatal("distribution receipt verified as a computer act")
	}
	if _, err := verifier.Verify(receipt, PlatformComputerID, ActTexturePublish, now); err == nil {
		t.Fatal("distribution receipt verified as another act kind")
	}
}
