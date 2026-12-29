package storeoffline

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const shrinkSummarySchema = "choir.store-offline-shrink-summary"

// compactCopySpaceFactor mirrors internal/store/compact.go's compactSpaceFactor
// (1.2x live size free disk required to stage VACUUM INTO beside state.db).
const compactCopySpaceFactor = 1.2

// ShrinkSummary separates physical file bytes, reusable freelist pages,
// intra-page unused bytes (which incremental_vacuum cannot reclaim), and
// logical stored-column payload estimates from one validated offline report.
// It is a read-only diagnostic derivation and authorizes no retention or deletion.
type ShrinkSummary struct {
	Schema                  string `json:"schema"`
	ReportSchema            string `json:"report_schema"`
	SnapshotID              string `json:"snapshot_id"`
	ComputerID              string `json:"computer_id"`
	HeadSequence            uint64 `json:"head_sequence"`
	CanonicalEventHead      string `json:"canonical_event_head"`
	ContentSHA256           string `json:"content_sha256"`
	ReportSHA256            string `json:"report_sha256"`
	AutoVacuum              int64  `json:"auto_vacuum"`
	AutoVacuumMode          string `json:"auto_vacuum_mode"`
	IncrementalVacuumCapable bool  `json:"incremental_vacuum_capable"`

	// Physical file geometry and exact page-level accounting.
	PhysicalFileBytes          int64 `json:"physical_file_bytes"`
	ReusableFreelistPages      int64 `json:"reusable_freelist_pages"`
	ReusableFreelistBytes      int64 `json:"reusable_freelist_bytes"`
	ImmediatelyTruncatableBytes int64 `json:"immediately_truncatable_bytes"`
	LivePhysicalBytes          int64 `json:"live_physical_bytes"`
	TableBTreeBytes            int64 `json:"table_btree_bytes"`
	IndexBTreeBytes            int64 `json:"index_btree_bytes"`
	TableOverflowBytes         int64 `json:"table_overflow_bytes"`
	IndexOverflowBytes         int64 `json:"index_overflow_bytes"`
	AttributedPayloadBytes     int64 `json:"attributed_payload_bytes"`
	IntraPageUnusedBytes       int64 `json:"intra_page_unused_bytes"`
	CellOverheadBytes          int64 `json:"cell_overhead_bytes"`
	OtherPhysicalBytes         int64 `json:"other_physical_bytes"`

	// Free disk required by PrepareCompactCopy (VACUUM INTO) beside state.db.
	VacuumIntoRequiredFreeBytes int64 `json:"vacuum_into_required_free_bytes"`

	// Logical stored-column payload estimates (never physical page bytes).
	LogicalNonShadowPayloadBytes int64   `json:"logical_non_shadow_payload_bytes"`
	LogicalShadowPayloadBytes    int64   `json:"logical_shadow_payload_bytes"`
	LogicalSharedExpandedBytes   int64   `json:"logical_shared_expanded_bytes"`
	PhysicalToLogicalRatio       float64 `json:"physical_to_logical_ratio"`

	// Ranked physical tables and logical kinds for bottleneck attribution.
	TopPhysicalTables []TablePhysical `json:"top_physical_tables"`
	TopLogicalKinds   []LogicalKind   `json:"top_logical_kinds"`

	ShrinkBlockers []string `json:"shrink_blockers"`
	Notes          []string `json:"notes"`
}

// SummarizeShrink derives a ShrinkSummary from any validated offline report
// (file-backed or sealed-chunk). It refuses invalid or incomplete reports.
func SummarizeShrink(rep *Report) (ShrinkSummary, error) {
	if err := ValidateAnyReport(rep); err != nil {
		return ShrinkSummary{}, err
	}
	p := rep.Physical
	avMode, err := autoVacuumModeLabel(p.AutoVacuum)
	if err != nil {
		return ShrinkSummary{}, err
	}
	incCapable := p.AutoVacuum == 2
	truncatable := int64(0)
	if incCapable {
		truncatable = p.FreelistBytes
	}
	livePhysical := p.FileBytes - p.FreelistBytes
	if livePhysical < 0 {
		return ShrinkSummary{}, errors.New("storeoffline: freelist bytes exceed physical file bytes")
	}
	vacuumFree := int64(math.Ceil(compactCopySpaceFactor * float64(livePhysical)))

	nonShadow := rep.Logical.Denominator.NonShadowPayloadBytes
	shadow := rep.Logical.Denominator.ShadowPayloadBytes
	sharedExpanded := int64(0)
	if rep.Logical.Objects != nil {
		sharedExpanded = rep.Logical.Objects.SharedLogicalBytes
	}
	ratio := 0.0
	if nonShadow > 0 {
		ratio = float64(p.FileBytes) / float64(nonShadow)
	}

	topTables := append([]TablePhysical(nil), p.TableBreakdown...)
	sort.Slice(topTables, func(i, j int) bool {
		if topTables[i].TotalBytes != topTables[j].TotalBytes {
			return topTables[i].TotalBytes > topTables[j].TotalBytes
		}
		return topTables[i].Table < topTables[j].Table
	})
	if len(topTables) > 10 {
		topTables = topTables[:10]
	}

	var allKinds []LogicalKind
	if rep.Logical.Objects != nil {
		allKinds = append(allKinds, rep.Logical.Objects.Kinds...)
	}
	if rep.Logical.Events != nil {
		allKinds = append(allKinds, rep.Logical.Events.Kinds...)
	}
	sort.Slice(allKinds, func(i, j int) bool {
		if allKinds[i].LogicalPayloadBytes != allKinds[j].LogicalPayloadBytes {
			return allKinds[i].LogicalPayloadBytes > allKinds[j].LogicalPayloadBytes
		}
		return allKinds[i].Kind < allKinds[j].Kind
	})
	if len(allKinds) > 10 {
		allKinds = allKinds[:10]
	}

	var blockers []string
	if !incCapable {
		blockers = append(blockers, fmt.Sprintf("auto_vacuum=%s (%d): PRAGMA incremental_vacuum is a no-op; deleted rows remain reusable freelist pages inside state.db until VACUUM INTO compaction", avMode, p.AutoVacuum))
	}
	if p.FreelistBytes > 0 && !incCapable {
		blockers = append(blockers, fmt.Sprintf("%d reusable freelist bytes (%d pages) cannot be truncated without auto_vacuum=incremental or VACUUM INTO", p.FreelistBytes, p.FreelistPages))
	}
	if p.UnusedBytes > 0 {
		blockers = append(blockers, fmt.Sprintf("%d intra-page unused bytes inside allocated B-tree/overflow pages are not on the freelist and cannot be reclaimed by incremental_vacuum; reclaiming them requires VACUUM INTO (needing ~%d bytes free beside state.db)", p.UnusedBytes, vacuumFree))
	}
	if p.IndexBTreeBytes+p.IndexOverflowBytes > 0 {
		blockers = append(blockers, fmt.Sprintf("%d physical bytes are secondary index pages (%d b-tree + %d overflow); row deletions free index space only when whole index pages empty or during VACUUM INTO", p.IndexBTreeBytes+p.IndexOverflowBytes, p.IndexBTreeBytes, p.IndexOverflowBytes))
	}
	if sharedExpanded > 0 {
		blockers = append(blockers, fmt.Sprintf("shared content manifests present (%d reconstructed logical revision bytes): logical revision totals exceed stored og_bodies bytes", sharedExpanded))
	}

	notes := []string{
		"physical_file_bytes equals page_count * page_size; reusable_freelist_bytes are whole free pages inside state.db, not returned to the filesystem until truncated",
		"immediately_truncatable_bytes equals reusable_freelist_bytes only when auto_vacuum=incremental (2), and 0 otherwise; active WAL readers still defer physical truncation until checkpoint",
		"intra_page_unused_bytes live inside non-empty allocated pages and are never reclaimed by PRAGMA incremental_vacuum",
		"logical_non_shadow_payload_bytes is stored-column byte length only (excluding page, cell and index overhead) and must never be conflated with physical_file_bytes",
		"one snapshot reading establishes composition at that head only, never growth or live Paper relief without a real sealed Paper snapshot",
	}

	return ShrinkSummary{
		Schema:                       shrinkSummarySchema,
		ReportSchema:                 rep.Schema,
		SnapshotID:                   rep.Snapshot.ID,
		ComputerID:                   rep.Snapshot.ComputerID,
		HeadSequence:                 rep.Snapshot.HeadSequence,
		CanonicalEventHead:           rep.Snapshot.CanonicalEventHead,
		ContentSHA256:                rep.Snapshot.ContentSHA256,
		ReportSHA256:                 rep.ReportSHA256,
		AutoVacuum:                   p.AutoVacuum,
		AutoVacuumMode:               avMode,
		IncrementalVacuumCapable:     incCapable,
		PhysicalFileBytes:            p.FileBytes,
		ReusableFreelistPages:        p.FreelistPages,
		ReusableFreelistBytes:        p.FreelistBytes,
		ImmediatelyTruncatableBytes:  truncatable,
		LivePhysicalBytes:            livePhysical,
		TableBTreeBytes:              p.TableBTreeBytes,
		IndexBTreeBytes:              p.IndexBTreeBytes,
		TableOverflowBytes:           p.TableOverflowBytes,
		IndexOverflowBytes:           p.IndexOverflowBytes,
		AttributedPayloadBytes:       p.PayloadBytes,
		IntraPageUnusedBytes:         p.UnusedBytes,
		CellOverheadBytes:            p.CellOverheadBytes,
		OtherPhysicalBytes:           p.OtherBytes,
		VacuumIntoRequiredFreeBytes:  vacuumFree,
		LogicalNonShadowPayloadBytes: nonShadow,
		LogicalShadowPayloadBytes:    shadow,
		LogicalSharedExpandedBytes:   sharedExpanded,
		PhysicalToLogicalRatio:       ratio,
		TopPhysicalTables:            topTables,
		TopLogicalKinds:              allKinds,
		ShrinkBlockers:               blockers,
		Notes:                        notes,
	}, nil
}

func autoVacuumModeLabel(mode int64) (string, error) {
	switch mode {
	case 0:
		return "none", nil
	case 1:
		return "full", nil
	case 2:
		return "incremental", nil
	default:
		return "", fmt.Errorf("storeoffline: unknown auto_vacuum mode %d", mode)
	}
}
