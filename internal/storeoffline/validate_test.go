package storeoffline

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/storecomposition"
	"github.com/yusefmosiah/go-choir/internal/storetables"
)

// Failure list written before implementation of internal/storeoffline/validate.go:
//   - re-hashed reports with empty/malformed snapshot identity or non-zero per-tree cap pass ValidateReport;
//   - unknown Tree.Type silently counts as an index, duplicate tree names or Complete+Partial/Error trees pass;
//   - invalid AutoVacuum or missing required table physical trees pass ValidateReport;
//   - Logical.Coverage flags false, negative table rows/bytes, overlapping/incomplete denominator partitions,
//     or required tables hidden in ShadowTables pass ValidateReport;
//   - Logical.Objects / Logical.Events with negative counts, mismatched Total, impossible body min/max/median,
//     invalid/duplicate kinds, or totals contradicting Logical.Tables pass ValidateReport;
//   - Logical.RunMemory with ByKind/ByAge contradicting Cells, invalid age/kind, or totals contradicting
//     run_memory_entries in Logical.Tables pass ValidateReport;
//   - claim 20261227T1520Z logical attribution evaluation lacks an exact, overflow-safe helper over validated reports.

func cloneAndRehash(t *testing.T, rep *Report, mutate func(*Report)) *Report {
	t.Helper()
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var out Report
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	mutate(&out)
	digest, err := CanonicalReportSHA256(&out)
	if err != nil {
		t.Fatal(err)
	}
	out.ReportSHA256 = digest
	return &out
}

func fixedRunFixture(t *testing.T) *Report {
	t.Helper()
	f := buildFixture(t, false)
	ticks := []time.Time{
		time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 29, 12, 0, 1, 250_000_000, time.UTC),
	}
	i := 0
	rep, err := Run(context.Background(), Options{
		Path:                 f.path,
		SnapshotID:           "snap-validate-1",
		ExpectedHeadSequence: f.headSeq,
		ExpectedHead:         f.head,
		ExpectedComputerID:   f.computer,
		Now: func() time.Time {
			if i >= len(ticks) {
				return ticks[len(ticks)-1]
			}
			tm := ticks[i]
			i++
			return tm
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

func TestValidateReportRefusesBadSnapshotAndBounds(t *testing.T) {
	rep := fixedRunFixture(t)
	cases := map[string]func(*Report){
		"empty snapshot id":        func(r *Report) { r.Snapshot.ID = "" },
		"whitespace snapshot id":   func(r *Report) { r.Snapshot.ID = "   " },
		"newline snapshot id":      func(r *Report) { r.Snapshot.ID = "snap\n1" },
		"oversized snapshot id":    func(r *Report) { r.Snapshot.ID = strings.Repeat("s", 257) },
		"empty computer id":        func(r *Report) { r.Snapshot.ComputerID = "" },
		"empty canonical head":     func(r *Report) { r.Snapshot.CanonicalEventHead = "" },
		"non-zero per-tree cap":    func(r *Report) { r.Bounds.PerTreeCapMillis = 15000 },
		"zero batch rows":          func(r *Report) { r.Bounds.BatchRows = 0 },
		"zero started_at":          func(r *Report) { r.Bounds.StartedAt = time.Time{} },
		"zero finished_at":         func(r *Report) { r.Bounds.FinishedAt = time.Time{} },
		"finished before started":  func(r *Report) { r.Bounds.FinishedAt = r.Bounds.StartedAt.Add(-time.Second); r.Bounds.ElapsedMillis = -1000 },
		"wrong elapsed_ms":         func(r *Report) { r.Bounds.ElapsedMillis = r.Bounds.ElapsedMillis + 10 },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			bad := cloneAndRehash(t, rep, mut)
			if err := ValidateReport(bad); err == nil {
				t.Fatalf("accepted invalid snapshot/bounds (%s)", name)
			}
		})
	}
}

func TestValidateReportRefusesBadPhysicalTreeMetadata(t *testing.T) {
	rep := fixedRunFixture(t)
	rebuild := func(r *Report) {
		p := &r.Physical
		rebuilt, err := buildPhysical(&storetables.Reading{
			Header: storetables.Header{
				PageSize: p.PageSize, PageCount: p.PageCount, FileBytes: p.FileBytes,
				AutoVacuum: p.AutoVacuum, FreelistCount: p.FreelistPages, FreeBytes: p.FreelistBytes,
			},
			Trees:             p.Trees,
			Tables:            storetables.TableTotals(p.Trees),
			UnattributedBytes: p.OtherBytes,
		}, r.Snapshot.File.Bytes)
		if err == nil {
			r.Physical = rebuilt
		}
	}
	cases := map[string]func(*Report){
		"unknown tree type": func(r *Report) {
			for i := range r.Physical.Trees {
				if r.Physical.Trees[i].Type == "index" {
					r.Physical.Trees[i].Type = "bogus"
					break
				}
			}
		},
		"empty tree name": func(r *Report) {
			r.Physical.Trees[0].Name = ""
			rebuild(r)
		},
		"empty tree table": func(r *Report) {
			r.Physical.Trees[0].Table = ""
			rebuild(r)
		},
		"complete but partial tree": func(r *Report) {
			r.Physical.Trees[0].Partial = true
		},
		"complete with tree error": func(r *Report) {
			r.Physical.Trees[0].Error = "timeout"
		},
		"invalid auto_vacuum": func(r *Report) {
			r.Physical.AutoVacuum = 9
		},
		"duplicate tree name": func(r *Report) {
			// Split a 2+ page index or copy a zero-page impossible case; here duplicate an index name
			// by stealing 1 page from an existing table tree so total pages still match.
			for i := range r.Physical.Trees {
				if r.Physical.Trees[i].LeafPages >= 2 {
					tr := r.Physical.Trees[i]
					r.Physical.Trees[i].LeafPages--
					r.Physical.Trees[i].Bytes -= r.Physical.PageSize
					r.Physical.Trees[i].PayloadBytes = 0
					r.Physical.Trees[i].UnusedBytes = 0
					dup := storetables.Tree{
						Name:      tr.Name,
						Type:      "index",
						Table:     tr.Table,
						Complete:  true,
						LeafPages: 1,
						Bytes:     r.Physical.PageSize,
					}
					r.Physical.Trees = append(r.Physical.Trees, dup)
					rebuild(r)
					break
				}
			}
		},
		"missing required table tree": func(r *Report) {
			var filtered []storetables.Tree
			var droppedBytes int64
			for _, tr := range r.Physical.Trees {
				if tr.Type == "table" && tr.Name == "run_memory_entries" {
					droppedBytes += tr.Bytes
					continue
				}
				filtered = append(filtered, tr)
			}
			r.Physical.Trees = filtered
			r.Physical.OtherBytes += droppedBytes
			rebuild(r)
		},
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			bad := cloneAndRehash(t, rep, mut)
			if err := ValidateReport(bad); err == nil {
				t.Fatalf("accepted invalid physical metadata (%s)", name)
			}
		})
	}
}

func TestValidateReportRefusesLogicalCoverageAndDenominatorContradictions(t *testing.T) {
	rep := fixedRunFixture(t)
	cases := map[string]func(*Report){
		"objects_paired false": func(r *Report) {
			r.Logical.Coverage.ObjectsPaired = false
		},
		"events_paired false": func(r *Report) {
			r.Logical.Coverage.EventsPaired = false
		},
		"run_memory_table false": func(r *Report) {
			r.Logical.Coverage.RunMemoryTable = false
		},
		"missing required table in coverage": func(r *Report) {
			r.Logical.Coverage.RequiredTables = r.Logical.Coverage.RequiredTables[1:]
		},
		"negative rows in table": func(r *Report) {
			r.Logical.Tables[0].Rows = -1
		},
		"cancelling negative table payload bytes": func(r *Report) {
			// Subtract from one non-shadow table and add to another so sum stays equal.
			for i := range r.Logical.Tables {
				if r.Logical.Tables[i].Table == "og_key_index" {
					r.Logical.Tables[i].PayloadBytes = -10
					break
				}
			}
			for i := range r.Logical.Tables {
				if r.Logical.Tables[i].Table == "odd \"table" {
					r.Logical.Tables[i].PayloadBytes += 10
					break
				}
			}
		},
		"required table hidden in shadow tables": func(r *Report) {
			var movedBytes int64
			for _, tbl := range r.Logical.Tables {
				if tbl.Table == "run_memory_entries" {
					movedBytes = tbl.PayloadBytes
				}
			}
			var nextNon []string
			for _, name := range r.Logical.Denominator.NonShadowTables {
				if name != "run_memory_entries" {
					nextNon = append(nextNon, name)
				}
			}
			r.Logical.Denominator.NonShadowTables = nextNon
			r.Logical.Denominator.ShadowTables = append(r.Logical.Denominator.ShadowTables, "run_memory_entries")
			r.Logical.Coverage.ShadowTables = append(r.Logical.Coverage.ShadowTables, "run_memory_entries")
			r.Logical.Denominator.NonShadowPayloadBytes -= movedBytes
			r.Logical.Denominator.ShadowPayloadBytes += movedBytes
		},
		"duplicate logical table": func(r *Report) {
			r.Logical.Tables = append(r.Logical.Tables, storecomposition.TableStat{
				Table: "og_key_index", Rows: 0, PayloadBytes: 0, Complete: true,
			})
		},
		"denominator shadow overlaps non-shadow": func(r *Report) {
			r.Logical.Denominator.ShadowTables = append(r.Logical.Denominator.ShadowTables, "og_key_index")
			r.Logical.Coverage.ShadowTables = append(r.Logical.Coverage.ShadowTables, "og_key_index")
			for _, tbl := range r.Logical.Tables {
				if tbl.Table == "og_key_index" {
					r.Logical.Denominator.NonShadowPayloadBytes -= tbl.PayloadBytes
					r.Logical.Denominator.ShadowPayloadBytes += tbl.PayloadBytes
				}
			}
		},
		"present tables disagree with logical tables": func(r *Report) {
			r.Logical.Coverage.PresentTables = append(r.Logical.Coverage.PresentTables, "phantom_table")
		},
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			bad := cloneAndRehash(t, rep, mut)
			if err := ValidateReport(bad); err == nil {
				t.Fatalf("accepted logical coverage/denominator contradiction (%s)", name)
			}
		})
	}
}

func TestValidateReportRefusesLogicalObjectsAndEventsContradictions(t *testing.T) {
	rep := fixedRunFixture(t)
	cases := map[string]func(*Report){
		"wrong objects header table": func(r *Report) {
			r.Logical.Objects.HeaderTable = "other_objects"
		},
		"wrong events body table": func(r *Report) {
			r.Logical.Events.BodyTable = "other_bodies"
		},
		"invalid kind label": func(r *Report) {
			r.Logical.Objects.Kinds[0].Kind = "bad kind label"
		},
		"duplicate kind label": func(r *Report) {
			r.Logical.Objects.Kinds[1].Kind = r.Logical.Objects.Kinds[0].Kind
		},
		"objects state counts mismatch": func(r *Report) {
			r.Logical.Objects.Kinds[0].Current++
			r.Logical.Objects.Total.Current++
		},
		"logical payload != header + body": func(r *Report) {
			r.Logical.Objects.Kinds[0].LogicalPayloadBytes++
			r.Logical.Objects.Total.LogicalPayloadBytes++
		},
		"state bytes mismatch logical payload": func(r *Report) {
			r.Logical.Objects.Kinds[0].CurrentBytes++
			r.Logical.Objects.Total.CurrentBytes++
		},
		"body_count exceeds objects": func(r *Report) {
			r.Logical.Objects.Kinds[0].BodyCount = r.Logical.Objects.Kinds[0].Objects + 1
			r.Logical.Objects.Total.BodyCount++
		},
		"body_min exceeds body_max": func(r *Report) {
			r.Logical.Objects.Kinds[0].BodyMin = r.Logical.Objects.Kinds[0].BodyMax + 1
		},
		"body_median exceeds body_max": func(r *Report) {
			r.Logical.Objects.Kinds[0].BodyMedianAtMost = r.Logical.Objects.Kinds[0].BodyMax + 1
		},
		"total disagrees with kinds sum": func(r *Report) {
			r.Logical.Objects.Total.BodyBytes += 1
			r.Logical.Objects.Total.LogicalPayloadBytes += 1
			r.Logical.Objects.Total.CurrentBytes += 1
		},
		"total kind label wrong": func(r *Report) {
			r.Logical.Objects.Total.Kind = "sum"
		},
		"objects count contradicts og_objects table rows": func(r *Report) {
			r.Logical.Objects.Kinds[0].Objects++
			r.Logical.Objects.Kinds[0].Current++
			r.Logical.Objects.Total.Objects++
			r.Logical.Objects.Total.Current++
		},
		"objects header bytes contradicts og_objects payload": func(r *Report) {
			r.Logical.Objects.Kinds[0].HeaderBytes++
			r.Logical.Objects.Kinds[0].LogicalPayloadBytes++
			r.Logical.Objects.Kinds[0].CurrentBytes++
			r.Logical.Objects.Total.HeaderBytes++
			r.Logical.Objects.Total.LogicalPayloadBytes++
			r.Logical.Objects.Total.CurrentBytes++
		},
		"events body bytes exceed choir_event_bodies table payload": func(r *Report) {
			delta := int64(1 << 20)
			r.Logical.Events.Kinds[0].BodyBytes += delta
			r.Logical.Events.Kinds[0].LogicalPayloadBytes += delta
			r.Logical.Events.Kinds[0].CurrentBytes += delta
			r.Logical.Events.Kinds[0].BodyMax += delta
			r.Logical.Events.Total.BodyBytes += delta
			r.Logical.Events.Total.LogicalPayloadBytes += delta
			r.Logical.Events.Total.CurrentBytes += delta
			r.Logical.Events.Total.BodyMax += delta
		},
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			bad := cloneAndRehash(t, rep, mut)
			if err := ValidateReport(bad); err == nil {
				t.Fatalf("accepted logical objects/events contradiction (%s)", name)
			}
		})
	}
}

func TestValidateReportRefusesRunMemoryContradictions(t *testing.T) {
	rep := fixedRunFixture(t)
	cases := map[string]func(*Report){
		"negative run memory cell bytes": func(r *Report) {
			r.Logical.RunMemory.Cells[0].Bytes = -1
		},
		"invalid run memory age": func(r *Report) {
			r.Logical.RunMemory.Cells[0].Age = "century"
		},
		"invalid run memory kind": func(r *Report) {
			r.Logical.RunMemory.Cells[0].Kind = "bad kind"
		},
		"duplicate cell": func(r *Report) {
			dup := r.Logical.RunMemory.Cells[0]
			dup.Rows = 0
			dup.Bytes = 0
			r.Logical.RunMemory.Cells = append(r.Logical.RunMemory.Cells, dup)
		},
		"by_kind disagrees with cells": func(r *Report) {
			r.Logical.RunMemory.ByKind[0].Bytes++
		},
		"by_age disagrees with cells": func(r *Report) {
			r.Logical.RunMemory.ByAge[0].Rows++
		},
		"run memory total disagrees with run_memory_entries table": func(r *Report) {
			r.Logical.RunMemory.Cells[0].Bytes++
			for i := range r.Logical.RunMemory.ByKind {
				if r.Logical.RunMemory.ByKind[i].Label == r.Logical.RunMemory.Cells[0].Kind {
					r.Logical.RunMemory.ByKind[i].Bytes++
				}
			}
			for i := range r.Logical.RunMemory.ByAge {
				if r.Logical.RunMemory.ByAge[i].Label == r.Logical.RunMemory.Cells[0].Age {
					r.Logical.RunMemory.ByAge[i].Bytes++
				}
			}
		},
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			bad := cloneAndRehash(t, rep, mut)
			if err := ValidateReport(bad); err == nil {
				t.Fatalf("accepted run memory contradiction (%s)", name)
			}
		})
	}
}

func TestEvaluateClaimAttribution(t *testing.T) {
	rep := fixedRunFixture(t)
	attr, err := EvaluateClaimAttribution(rep)
	if err != nil {
		t.Fatalf("EvaluateClaimAttribution: %v", err)
	}
	if attr.ClaimID != ClaimPaperOfflineAttributionID {
		t.Fatalf("claim id = %q", attr.ClaimID)
	}
	if attr.DenominatorBytes != rep.Logical.Denominator.NonShadowPayloadBytes {
		t.Fatalf("denominator = %d, want %d", attr.DenominatorBytes, rep.Logical.Denominator.NonShadowPayloadBytes)
	}
	var wantRev int64
	for _, k := range rep.Logical.Objects.Kinds {
		if k.Kind == "choir.texture_revision" {
			wantRev = k.LogicalPayloadBytes
		}
	}
	var wantRM int64
	for _, tbl := range rep.Logical.Tables {
		if tbl.Table == "run_memory_entries" {
			wantRM = tbl.PayloadBytes
		}
	}
	wantEvents := rep.Logical.Events.Total.LogicalPayloadBytes
	wantCombined := wantEvents + 0 + wantRev + wantRM
	if attr.EventBytes != wantEvents || attr.SourceRefBytes != 0 || attr.TextureRevisionBytes != wantRev || attr.RunMemoryBytes != wantRM {
		t.Fatalf("components mismatch: got %+v want events=%d rev=%d rm=%d", attr, wantEvents, wantRev, wantRM)
	}
	if attr.CombinedBytes != wantCombined {
		t.Fatalf("combined = %d, want %d", attr.CombinedBytes, wantCombined)
	}
	if attr.AboveFiftyPercent != (wantCombined*2 > attr.DenominatorBytes) {
		t.Fatalf("above_fifty_percent = %v, combined=%d denom=%d", attr.AboveFiftyPercent, wantCombined, attr.DenominatorBytes)
	}
	if !attr.PhysicalReconciled || !strings.Contains(attr.Note, "logical") {
		t.Fatalf("attribution flags/note = %+v", attr)
	}
	// Invalid report must be refused.
	bad := cloneAndRehash(t, rep, func(r *Report) {
		r.Logical.RunMemory.ByAge[0].Bytes++
	})
	if _, err := EvaluateClaimAttribution(bad); err == nil {
		t.Fatal("EvaluateClaimAttribution accepted invalid report")
	}
}

func TestEvaluateClaimAttributionCountsSourceRefAndExactHalfBoundary(t *testing.T) {
	rep := fixedRunFixture(t)
	// Test exact 50% boundary by adding a synthetic non-shadow table whose payload
	// makes DenominatorBytes == 2*CombinedBytes (must be false: claim requires > 50%),
	// then reducing by 1 byte (must be true).
	baseAttr, err := EvaluateClaimAttribution(rep)
	if err != nil {
		t.Fatalf("base attribution: %v", err)
	}
	if baseAttr.CombinedBytes <= 0 {
		t.Fatalf("expected positive combined bytes, got %+v", baseAttr)
	}
	need := 2*baseAttr.CombinedBytes - baseAttr.DenominatorBytes
	if need < 0 {
		// Fixture is already <= 50%; skip adjustment check if negative (unexpected).
		t.Fatalf("fixture unexpectedly <= 50%%: %+v", baseAttr)
	}
	atExactHalf := cloneAndRehash(t, rep, func(r *Report) {
		for i := range r.Logical.Tables {
			if r.Logical.Tables[i].Table == "og_key_index" {
				r.Logical.Tables[i].PayloadBytes += need
				break
			}
		}
		r.Logical.Denominator.NonShadowPayloadBytes += need
		r.Logical.Denominator.AllTablesPayloadBytes += need
	})
	halfAttr, err := EvaluateClaimAttribution(atExactHalf)
	if err != nil {
		t.Fatalf("exact half attribution: %v", err)
	}
	if halfAttr.AboveFiftyPercent {
		t.Fatalf("exact 50%% must be AboveFiftyPercent=false: %+v", halfAttr)
	}
	if need > 0 {
		justOverHalf := cloneAndRehash(t, rep, func(r *Report) {
			for i := range r.Logical.Tables {
				if r.Logical.Tables[i].Table == "og_key_index" {
					r.Logical.Tables[i].PayloadBytes += need - 1
					break
				}
			}
			r.Logical.Denominator.NonShadowPayloadBytes += need - 1
			r.Logical.Denominator.AllTablesPayloadBytes += need - 1
		})
		overAttr, err := EvaluateClaimAttribution(justOverHalf)
		if err != nil {
			t.Fatalf("over half attribution: %v", err)
		}
		if !overAttr.AboveFiftyPercent {
			t.Fatalf("strictly over 50%% must be AboveFiftyPercent=true: %+v", overAttr)
		}
	}
}
