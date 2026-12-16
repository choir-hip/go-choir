package texturewrite_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

func TestFrameCaptureTrustBudgetRenderAndBounds(t *testing.T) {
	// Nil budget must leave Frame.Render clean of capture-trust header.
	plain := (texturewrite.Frame{
		DocID:      "doc-1",
		RevisionID: "rev-1",
	}).Render()
	if strings.Contains(plain, texturewrite.FrameCaptureTrustHeader) {
		t.Fatalf("unexpected capture-trust section when budget is nil:\n%s", plain)
	}

	// Normal budget renders share, floor, trust, accuracy, and spot checks.
	rendered := (texturewrite.Frame{
		DocID:      "doc-1",
		RevisionID: "rev-1",
		CaptureTrustBudget: &texturewrite.FrameCaptureTrustBudget{
			RawReadShare:        0.20,
			RawReadFloor:        0.05,
			CaptureTrustScore:   1.42,
			CompressionAccuracy: 0.88,
			AuditCount:          7,
			NTooSmall:           false,
			CandidateCount:      5,
			MinRawReads:         1,
			SpotCheckCaptureIDs: []string{"cap-alpha"},
			SpotCheckHandles:    []string{"r1.c1"},
		},
	}).Render()
	for _, want := range []string{
		texturewrite.FrameCaptureTrustHeader,
		"share=0.20 (floor=0.05)",
		"trust=1.42",
		"accuracy=0.88",
		"audits=7",
		"candidates=5 min_raw_reads=1",
		"r1.c1(cap-alpha)",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered frame missing %q:\n%s", want, rendered)
		}
	}

	// Oversized spot-check list must respect MaxFrameSpotChecks and MaxFrameCaptureTrustBytes.
	manyIDs := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		manyIDs = append(manyIDs, "cap-very-long-identifier-"+strconv.Itoa(i)+"-xxxxxxxxxxxx")
	}
	section := texturewrite.FormatFrameCaptureTrustBudget(&texturewrite.FrameCaptureTrustBudget{
		RawReadShare:        0.50,
		RawReadFloor:        0.05,
		CaptureTrustScore:   0.80,
		CompressionAccuracy: 0.45,
		AuditCount:          12,
		CandidateCount:      100,
		MinRawReads:         50,
		SpotCheckCaptureIDs: manyIDs,
	})
	if len(section) > texturewrite.MaxFrameCaptureTrustBytes {
		t.Fatalf("section length %d exceeds MaxFrameCaptureTrustBytes %d", len(section), texturewrite.MaxFrameCaptureTrustBytes)
	}
	if !strings.Contains(section, "+") || !strings.Contains(section, "more]") {
		t.Fatalf("expected truncated +N more indicator in bounded section:\n%s", section)
	}

	// N3: BoundFrameCaptureTrustBudget returns ONLY the exact rendered capture IDs (<= MaxFrameSpotChecks).
	renderedIDs, bounded := texturewrite.BoundFrameCaptureTrustBudget(&texturewrite.FrameCaptureTrustBudget{
		RawReadShare:        0.50,
		RawReadFloor:        0.05,
		CaptureTrustScore:   0.80,
		CompressionAccuracy: 0.45,
		AuditCount:          12,
		CandidateCount:      100,
		MinRawReads:         50,
		SpotCheckCaptureIDs: manyIDs,
	})
	if len(renderedIDs) == 0 || len(renderedIDs) > texturewrite.MaxFrameSpotChecks {
		t.Fatalf("expected rendered IDs in [1,%d], got %d", texturewrite.MaxFrameSpotChecks, len(renderedIDs))
	}
	if len(bounded) > texturewrite.MaxFrameCaptureTrustBytes {
		t.Fatalf("bounded section length %d exceeds MaxFrameCaptureTrustBytes %d", len(bounded), texturewrite.MaxFrameCaptureTrustBytes)
	}
	for _, id := range renderedIDs {
		if !strings.Contains(bounded, id) {
			t.Fatalf("rendered ID %q missing from formatted section:\n%s", id, bounded)
		}
	}

	// N6: ASCII control chars / newlines in capture IDs or handles must be stripped so
	// crafted IDs cannot inject fake lines into the Texture frame.
	_, sanitized := texturewrite.BoundFrameCaptureTrustBudget(&texturewrite.FrameCaptureTrustBudget{
		RawReadShare:        0.25,
		RawReadFloor:        0.05,
		CaptureTrustScore:   1.0,
		CompressionAccuracy: 0.5,
		CandidateCount:      1,
		MinRawReads:         1,
		SpotCheckCaptureIDs: []string{"cap-evil\nFAKE_HEADER\r\t\x00end"},
		SpotCheckHandles:    []string{"r1.c1\ninjected"},
	})
	if strings.Count(sanitized, "\n") != 3 {
		t.Fatalf("N6 violation: control/newline injection created extra lines (lines=%d):\n%q",
			strings.Count(sanitized, "\n"), sanitized)
	}
	if strings.ContainsAny(sanitized, "\r\t\x00") {
		t.Fatalf("N6 violation: control chars leaked into rendered section: %q", sanitized)
	}
}
