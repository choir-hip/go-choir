package storeoffline

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/storecomposition"
	"github.com/yusefmosiah/go-choir/internal/storetables"
)

// ClaimPaperOfflineAttributionID names the calibration claim tested by the
// first isolated sealed Paper measurement.
const ClaimPaperOfflineAttributionID = "20261227T1520Z-paper-offline-sealed-measurement-attribution"

const claimAttributionNote = "logical payload shares are stored column bytes divided by non_shadow_table_stored_column_bytes; logical payload is not physical kind size, and one reading never measures growth"

// ClaimAttribution is the deterministic evaluation of claim
// 20261227T1520Z-paper-offline-sealed-measurement-attribution against one
// validated offline sealed measurement report.
type ClaimAttribution struct {
	ClaimID              string  `json:"claim_id"`
	SnapshotID           string  `json:"snapshot_id"`
	ComputerID           string  `json:"computer_id"`
	HeadSequence         uint64  `json:"head_sequence"`
	CanonicalEventHead   string  `json:"canonical_event_head"`
	ContentSHA256        string  `json:"content_sha256"`
	ReportSHA256         string  `json:"report_sha256"`
	PhysicalReconciled   bool    `json:"physical_reconciled"`
	DenominatorName      string  `json:"denominator_name"`
	DenominatorBytes     int64   `json:"denominator_bytes"`
	EventBytes           int64   `json:"choir_event_logical_bytes"`
	SourceRefBytes       int64   `json:"choir_source_ref_logical_bytes"`
	TextureRevisionBytes int64   `json:"choir_texture_revision_logical_bytes"`
	RunMemoryBytes       int64   `json:"run_memory_entries_logical_bytes"`
	CombinedBytes        int64   `json:"combined_logical_bytes"`
	CombinedShare        float64 `json:"combined_logical_share"`
	AboveFiftyPercent    bool    `json:"above_fifty_percent"`
	Note                 string  `json:"note"`
}

func addInt64Checked(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, errors.New("storeoffline: negative count or byte value")
	}
	if a > math.MaxInt64-b {
		return 0, errors.New("storeoffline: integer overflow")
	}
	return a + b, nil
}

func validateReportDeep(rep *Report) error {
	if err := validateSnapshotAndBounds(rep); err != nil {
		return err
	}
	if err := validatePhysicalMetadata(rep.Physical); err != nil {
		return err
	}
	if err := validateLogicalDeep(rep.Logical); err != nil {
		return err
	}
	return nil
}

func validateSnapshotAndBounds(rep *Report) error {
	sid := strings.TrimSpace(rep.Snapshot.ID)
	if sid == "" || sid != rep.Snapshot.ID || strings.ContainsAny(sid, "\r\n") || len(sid) > 256 {
		return errors.New("storeoffline: report snapshot id is empty or malformed")
	}
	if strings.TrimSpace(rep.Snapshot.ComputerID) == "" {
		return errors.New("storeoffline: report snapshot computer_id is empty")
	}
	if strings.TrimSpace(rep.Snapshot.CanonicalEventHead) == "" {
		return errors.New("storeoffline: report snapshot canonical_event_head is empty")
	}
	if rep.Bounds.PerTreeCapMillis != 0 {
		return fmt.Errorf("storeoffline: offline report must not have a per-tree cap (%d ms)", rep.Bounds.PerTreeCapMillis)
	}
	if rep.Bounds.BatchRows <= 0 {
		return fmt.Errorf("storeoffline: report batch_rows must be positive (%d)", rep.Bounds.BatchRows)
	}
	if rep.Bounds.StartedAt.IsZero() || rep.Bounds.FinishedAt.IsZero() {
		return errors.New("storeoffline: report bounds timestamps must be set")
	}
	if rep.Bounds.FinishedAt.Before(rep.Bounds.StartedAt) {
		return errors.New("storeoffline: report finished_at precedes started_at")
	}
	if want := rep.Bounds.FinishedAt.Sub(rep.Bounds.StartedAt).Milliseconds(); rep.Bounds.ElapsedMillis != want {
		return fmt.Errorf("storeoffline: report elapsed_ms %d disagrees with timestamps %d", rep.Bounds.ElapsedMillis, want)
	}
	return nil
}

func validatePhysicalMetadata(p Physical) error {
	if p.AutoVacuum < 0 || p.AutoVacuum > 2 {
		return fmt.Errorf("storeoffline: invalid auto_vacuum mode %d", p.AutoVacuum)
	}
	if len(p.Trees) == 0 {
		return errors.New("storeoffline: report has no physical trees")
	}
	seenNames := make(map[string]bool, len(p.Trees))
	tableTrees := make(map[string]bool, len(p.Trees))
	for _, tr := range p.Trees {
		if err := validateTreeMetadata(tr); err != nil {
			return err
		}
		if seenNames[tr.Name] {
			return fmt.Errorf("storeoffline: duplicate physical tree %q", tr.Name)
		}
		seenNames[tr.Name] = true
		if tr.Type == "table" {
			tableTrees[tr.Name] = true
		}
	}
	for _, req := range RequiredLogicalTables {
		if !tableTrees[req] {
			return fmt.Errorf("storeoffline: required physical table tree %q is missing", req)
		}
	}
	return nil
}

func validateTreeMetadata(tr storetables.Tree) error {
	if tr.Type != "table" && tr.Type != "index" {
		return fmt.Errorf("storeoffline: physical tree %q has invalid type %q", tr.Name, tr.Type)
	}
	if tr.Name == "" || tr.Table == "" {
		return errors.New("storeoffline: physical tree has empty name or table")
	}
	if tr.Type == "table" && tr.Name != tr.Table {
		return fmt.Errorf("storeoffline: table tree %q has mismatched table %q", tr.Name, tr.Table)
	}
	if !tr.Complete || tr.Partial || tr.Error != "" {
		return fmt.Errorf("storeoffline: physical tree %q is not cleanly complete (complete=%v partial=%v error=%q)", tr.Name, tr.Complete, tr.Partial, tr.Error)
	}
	return nil
}

func uniqueStringSet(list []string, label string) (map[string]bool, error) {
	out := make(map[string]bool, len(list))
	for _, s := range list {
		if s == "" {
			return nil, fmt.Errorf("storeoffline: %s contains an empty name", label)
		}
		if out[s] {
			return nil, fmt.Errorf("storeoffline: %s contains duplicate %q", label, s)
		}
		out[s] = true
	}
	return out, nil
}

func equalStringSets(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func validateLogicalDeep(l Logical) error {
	if !l.Coverage.Complete || !l.Coverage.ObjectsPaired || !l.Coverage.EventsPaired || !l.Coverage.RunMemoryTable {
		return fmt.Errorf("storeoffline: logical coverage flags incomplete: %+v", l.Coverage)
	}
	reqSet, err := uniqueStringSet(l.Coverage.RequiredTables, "coverage.required_tables")
	if err != nil {
		return err
	}
	for _, req := range RequiredLogicalTables {
		if !reqSet[req] {
			return fmt.Errorf("storeoffline: coverage.required_tables omits %q", req)
		}
	}
	tableMap := make(map[string]storecomposition.TableStat, len(l.Tables))
	tableNames := make(map[string]bool, len(l.Tables))
	for _, t := range l.Tables {
		if t.Table == "" {
			return errors.New("storeoffline: logical table has empty name")
		}
		if tableNames[t.Table] {
			return fmt.Errorf("storeoffline: duplicate logical table %q", t.Table)
		}
		if !t.Complete || t.Failure != "" {
			return fmt.Errorf("storeoffline: logical table %q is incomplete or failed", t.Table)
		}
		if t.Rows < 0 || t.PayloadBytes < 0 {
			return fmt.Errorf("storeoffline: logical table %q has negative rows or bytes", t.Table)
		}
		tableNames[t.Table] = true
		tableMap[t.Table] = t
	}
	for _, req := range RequiredLogicalTables {
		if !tableNames[req] {
			return fmt.Errorf("storeoffline: required logical table %q is missing", req)
		}
	}
	presentSet, err := uniqueStringSet(l.Coverage.PresentTables, "coverage.present_tables")
	if err != nil {
		return err
	}
	if !equalStringSets(presentSet, tableNames) {
		return errors.New("storeoffline: coverage.present_tables disagrees with logical.tables")
	}
	covShadowSet, err := uniqueStringSet(l.Coverage.ShadowTables, "coverage.shadow_tables")
	if err != nil {
		return err
	}
	denomShadowSet, err := uniqueStringSet(l.Denominator.ShadowTables, "denominator.shadow_tables")
	if err != nil {
		return err
	}
	if !equalStringSets(covShadowSet, denomShadowSet) {
		return errors.New("storeoffline: coverage.shadow_tables disagrees with denominator.shadow_tables")
	}
	denomNonShadowSet, err := uniqueStringSet(l.Denominator.NonShadowTables, "denominator.non_shadow_tables")
	if err != nil {
		return err
	}
	for name := range denomShadowSet {
		if denomNonShadowSet[name] {
			return fmt.Errorf("storeoffline: table %q appears in both shadow and non-shadow denominator sets", name)
		}
	}
	union := make(map[string]bool, len(denomNonShadowSet)+len(denomShadowSet))
	for name := range denomNonShadowSet {
		union[name] = true
	}
	for name := range denomShadowSet {
		union[name] = true
	}
	if !equalStringSets(union, tableNames) {
		return errors.New("storeoffline: denominator table sets do not partition logical.tables")
	}
	for _, req := range RequiredLogicalTables {
		if !denomNonShadowSet[req] {
			return fmt.Errorf("storeoffline: required table %q must be in non_shadow_tables", req)
		}
	}
	var nonShadow, shadow, all int64
	for _, t := range l.Tables {
		if all, err = addInt64Checked(all, t.PayloadBytes); err != nil {
			return fmt.Errorf("storeoffline: all tables payload sum: %w", err)
		}
		if denomShadowSet[t.Table] {
			if shadow, err = addInt64Checked(shadow, t.PayloadBytes); err != nil {
				return fmt.Errorf("storeoffline: shadow payload sum: %w", err)
			}
		} else {
			if nonShadow, err = addInt64Checked(nonShadow, t.PayloadBytes); err != nil {
				return fmt.Errorf("storeoffline: non-shadow payload sum: %w", err)
			}
		}
	}
	if l.Denominator.AllTablesPayloadBytes != all || l.Denominator.NonShadowPayloadBytes != nonShadow || l.Denominator.ShadowPayloadBytes != shadow {
		return errors.New("storeoffline: denominator payload sums disagree with logical.tables")
	}
	if err := validateLogicalPair(l.Objects, "og_objects", "og_bodies", tableMap); err != nil {
		return err
	}
	if err := validateLogicalPair(l.Events, "choir_events", "choir_event_bodies", tableMap); err != nil {
		return err
	}
	if l.Objects.SharedBodies > 0 && l.Coverage.ContentSharingMarker != "texture_revision_manifests_v1" {
		return errors.New("storeoffline: reconstructed bodies without a recognized sharing marker")
	}
	if err := validateRunMemory(l.RunMemory, tableMap["run_memory_entries"]); err != nil {
		return err
	}
	return nil
}

func validateLogicalKind(k LogicalKind, allowTotal bool) error {
	if allowTotal {
		if k.Kind != "total" {
			return fmt.Errorf("storeoffline: logical total kind %q is not \"total\"", k.Kind)
		}
	} else if !kindOK.MatchString(k.Kind) {
		return fmt.Errorf("storeoffline: invalid logical kind label %q", k.Kind)
	}
	for _, v := range []int64{
		k.Objects, k.Current, k.Superseded, k.Tombstoned,
		k.HeaderBytes, k.BodyCount, k.BodyBytes,
		k.BodyMin, k.BodyMax, k.BodyMedianAtMost,
		k.LogicalPayloadBytes, k.CurrentBytes, k.SupersededBytes, k.TombstonedBytes,
	} {
		if v < 0 {
			return fmt.Errorf("storeoffline: kind %q has negative count or byte value", k.Kind)
		}
	}
	sumObj, err := addInt64Checked(k.Current, k.Superseded)
	if err == nil {
		sumObj, err = addInt64Checked(sumObj, k.Tombstoned)
	}
	if err != nil || sumObj != k.Objects {
		return fmt.Errorf("storeoffline: kind %q object states do not sum to objects", k.Kind)
	}
	payload, err := addInt64Checked(k.HeaderBytes, k.BodyBytes)
	if err != nil || payload != k.LogicalPayloadBytes {
		return fmt.Errorf("storeoffline: kind %q header+body does not equal logical_payload_bytes", k.Kind)
	}
	sumStateBytes, err := addInt64Checked(k.CurrentBytes, k.SupersededBytes)
	if err == nil {
		sumStateBytes, err = addInt64Checked(sumStateBytes, k.TombstonedBytes)
	}
	if err != nil || sumStateBytes != k.LogicalPayloadBytes {
		return fmt.Errorf("storeoffline: kind %q state bytes do not sum to logical_payload_bytes", k.Kind)
	}
	if k.BodyCount > k.Objects {
		return fmt.Errorf("storeoffline: kind %q body_count %d exceeds objects %d", k.Kind, k.BodyCount, k.Objects)
	}
	if k.BodyCount == 0 {
		if k.BodyBytes != 0 || k.BodyMin != 0 || k.BodyMax != 0 || k.BodyMedianAtMost != 0 {
			return fmt.Errorf("storeoffline: kind %q has zero bodies with non-zero body stats", k.Kind)
		}
		return nil
	}
	if k.BodyMin > k.BodyMedianAtMost || k.BodyMedianAtMost > k.BodyMax {
		return fmt.Errorf("storeoffline: kind %q body min/median/max out of order (%d/%d/%d)", k.Kind, k.BodyMin, k.BodyMedianAtMost, k.BodyMax)
	}
	if k.BodyMin > k.BodyBytes/k.BodyCount {
		return fmt.Errorf("storeoffline: kind %q body_min %d exceeds mean body size", k.Kind, k.BodyMin)
	}
	if k.BodyMax == 0 {
		if k.BodyBytes != 0 {
			return fmt.Errorf("storeoffline: kind %q body_max is 0 with non-zero body_bytes %d", k.Kind, k.BodyBytes)
		}
	} else if k.BodyBytes/k.BodyCount > k.BodyMax || (k.BodyBytes/k.BodyCount == k.BodyMax && k.BodyBytes%k.BodyCount != 0) {
		return fmt.Errorf("storeoffline: kind %q body_bytes %d exceeds body_count*body_max", k.Kind, k.BodyBytes)
	}
	return nil
}

func validateLogicalPair(obj *LogicalObjects, header, body string, tableMap map[string]storecomposition.TableStat) error {
	if obj == nil || !obj.Complete {
		return fmt.Errorf("storeoffline: logical %s pair is missing or incomplete", header)
	}
	if obj.HeaderTable != header || obj.BodyTable != body {
		return fmt.Errorf("storeoffline: logical pair tables (%q,%q) do not match (%q,%q)", obj.HeaderTable, obj.BodyTable, header, body)
	}
	if err := validateLogicalKind(obj.Total, true); err != nil {
		return err
	}
	seenKinds := make(map[string]bool, len(obj.Kinds))
	var sum LogicalKind
	minBody := int64(-1)
	var maxBody int64
	for _, k := range obj.Kinds {
		if err := validateLogicalKind(k, false); err != nil {
			return err
		}
		if seenKinds[k.Kind] {
			return fmt.Errorf("storeoffline: duplicate logical kind %q in %s", k.Kind, header)
		}
		seenKinds[k.Kind] = true
		var err error
		for _, pair := range [][2]*int64{
			{&sum.Objects, &k.Objects},
			{&sum.Current, &k.Current},
			{&sum.Superseded, &k.Superseded},
			{&sum.Tombstoned, &k.Tombstoned},
			{&sum.HeaderBytes, &k.HeaderBytes},
			{&sum.BodyCount, &k.BodyCount},
			{&sum.BodyBytes, &k.BodyBytes},
			{&sum.LogicalPayloadBytes, &k.LogicalPayloadBytes},
			{&sum.CurrentBytes, &k.CurrentBytes},
			{&sum.SupersededBytes, &k.SupersededBytes},
			{&sum.TombstonedBytes, &k.TombstonedBytes},
		} {
			*pair[0], err = addInt64Checked(*pair[0], *pair[1])
			if err != nil {
				return fmt.Errorf("storeoffline: sum %s kinds: %w", header, err)
			}
		}
		if k.BodyCount > 0 {
			if minBody < 0 || k.BodyMin < minBody {
				minBody = k.BodyMin
			}
			if k.BodyMax > maxBody {
				maxBody = k.BodyMax
			}
		}
	}
	if minBody < 0 {
		minBody = 0
	}
	t := obj.Total
	if t.Objects != sum.Objects || t.Current != sum.Current || t.Superseded != sum.Superseded || t.Tombstoned != sum.Tombstoned ||
		t.HeaderBytes != sum.HeaderBytes || t.BodyCount != sum.BodyCount || t.BodyBytes != sum.BodyBytes ||
		t.LogicalPayloadBytes != sum.LogicalPayloadBytes || t.CurrentBytes != sum.CurrentBytes ||
		t.SupersededBytes != sum.SupersededBytes || t.TombstonedBytes != sum.TombstonedBytes ||
		t.BodyMin != minBody || t.BodyMax != maxBody {
		return fmt.Errorf("storeoffline: %s total disagrees with sum of kinds", header)
	}
	ht := tableMap[header]
	bt := tableMap[body]
	if t.Objects != ht.Rows || t.HeaderBytes != ht.PayloadBytes {
		return fmt.Errorf("storeoffline: %s total (%d rows, %d bytes) disagrees with logical.tables (%d rows, %d bytes)", header, t.Objects, t.HeaderBytes, ht.Rows, ht.PayloadBytes)
	}
	// Shared revision bodies are reconstructed logical bytes. The body
	// table holds their references, so only the inline portion fits here.
	var revisions LogicalKind
	if header == "og_objects" {
		for _, k := range obj.Kinds {
			if k.Kind == "choir.texture_revision" {
				revisions = k
			}
		}
	}
	count, expanded := obj.SharedBodies, obj.SharedLogicalBytes
	if count < 0 || expanded < 0 || count > revisions.BodyCount || expanded > revisions.BodyBytes ||
		(count == 0) != (expanded == 0) || (count == revisions.BodyCount && expanded != revisions.BodyBytes) {
		return fmt.Errorf("storeoffline: invalid shared revision totals in %s", header)
	}
	if t.BodyCount > bt.Rows || t.BodyBytes-expanded > bt.PayloadBytes {
		return fmt.Errorf("storeoffline: %s bodies (%d rows, %d bytes) exceed %s table (%d rows, %d bytes)", header, t.BodyCount, t.BodyBytes, body, bt.Rows, bt.PayloadBytes)
	}
	return nil
}

func validRunMemoryAge(age string) bool {
	switch age {
	case storecomposition.AgeDay, storecomposition.AgeWeek, storecomposition.AgeOlder, storecomposition.AgeUnknown:
		return true
	}
	return false
}

func validateRunMemory(rm *storecomposition.RunMemory, table storecomposition.TableStat) error {
	if rm == nil || !rm.Complete {
		return errors.New("storeoffline: run_memory coverage is missing or incomplete")
	}
	type cellKey struct{ kind, age string }
	seenCells := make(map[cellKey]bool, len(rm.Cells))
	byKindWant := map[string][2]int64{}
	byAgeWant := map[string][2]int64{}
	var totalRows, totalBytes int64
	for _, c := range rm.Cells {
		if !kindOK.MatchString(c.Kind) {
			return fmt.Errorf("storeoffline: run_memory cell has invalid kind %q", c.Kind)
		}
		if !validRunMemoryAge(c.Age) {
			return fmt.Errorf("storeoffline: run_memory cell has invalid age %q", c.Age)
		}
		if c.Rows < 0 || c.Bytes < 0 {
			return errors.New("storeoffline: run_memory cell has negative rows or bytes")
		}
		ck := cellKey{c.Kind, c.Age}
		if seenCells[ck] {
			return fmt.Errorf("storeoffline: duplicate run_memory cell (%s, %s)", c.Kind, c.Age)
		}
		seenCells[ck] = true
		var err error
		if totalRows, err = addInt64Checked(totalRows, c.Rows); err != nil {
			return err
		}
		if totalBytes, err = addInt64Checked(totalBytes, c.Bytes); err != nil {
			return err
		}
		bk := byKindWant[c.Kind]
		if bk[0], err = addInt64Checked(bk[0], c.Rows); err != nil {
			return err
		}
		if bk[1], err = addInt64Checked(bk[1], c.Bytes); err != nil {
			return err
		}
		byKindWant[c.Kind] = bk

		ba := byAgeWant[c.Age]
		if ba[0], err = addInt64Checked(ba[0], c.Rows); err != nil {
			return err
		}
		if ba[1], err = addInt64Checked(ba[1], c.Bytes); err != nil {
			return err
		}
		byAgeWant[c.Age] = ba
	}
	if err := checkRunMemoryRollup(rm.ByKind, byKindWant, "by_kind"); err != nil {
		return err
	}
	if err := checkRunMemoryRollup(rm.ByAge, byAgeWant, "by_age"); err != nil {
		return err
	}
	if totalRows != table.Rows || totalBytes != table.PayloadBytes {
		return fmt.Errorf("storeoffline: run_memory totals (%d rows, %d bytes) disagree with run_memory_entries table (%d rows, %d bytes)", totalRows, totalBytes, table.Rows, table.PayloadBytes)
	}
	return nil
}

func checkRunMemoryRollup(got []storecomposition.RMCell, want map[string][2]int64, label string) error {
	if len(got) != len(want) {
		return fmt.Errorf("storeoffline: run_memory %s count %d disagrees with cells %d", label, len(got), len(want))
	}
	seen := make(map[string]bool, len(got))
	for _, item := range got {
		if seen[item.Label] {
			return fmt.Errorf("storeoffline: duplicate run_memory %s label %q", label, item.Label)
		}
		seen[item.Label] = true
		exp, ok := want[item.Label]
		if !ok || item.Rows != exp[0] || item.Bytes != exp[1] {
			return fmt.Errorf("storeoffline: run_memory %s %q disagrees with cells", label, item.Label)
		}
	}
	return nil
}

// CheckExpectedReport verifies optional caller expectations (snapshot id,
// computer id, head sequence, canonical event head, sealed input SHA-256)
// against an already-decoded Report (file-backed or sealed-chunk).
func CheckExpectedReport(rep *Report, opts Options) error {
	if err := ValidateAnyReport(rep); err != nil {
		return err
	}
	if want := strings.TrimSpace(opts.SnapshotID); want != "" && rep.Snapshot.ID != want {
		return fmt.Errorf("storeoffline: snapshot id %q is not expected %q", rep.Snapshot.ID, want)
	}
	return checkExpected(rep.Snapshot, opts)
}

// EvaluateClaimAttribution computes the disjoint logical payload attribution
// defined in claim 20261227T1520Z-paper-offline-sealed-measurement-attribution
// from one validated offline measurement report (file-backed or sealed-chunk).
// It refuses invalid reports.
func EvaluateClaimAttribution(rep *Report) (ClaimAttribution, error) {
	if err := ValidateAnyReport(rep); err != nil {
		return ClaimAttribution{}, err
	}
	if rep.Logical.Objects.SharedBodies != 0 {
		return ClaimAttribution{}, errors.New("storeoffline: reconstructed revisions cannot be attributed against a stored-column denominator")
	}
	var sourceRefBytes, textureRevBytes, runMemoryBytes int64
	for _, k := range rep.Logical.Objects.Kinds {
		switch k.Kind {
		case "choir.source_ref":
			sourceRefBytes = k.LogicalPayloadBytes
		case "choir.texture_revision":
			textureRevBytes = k.LogicalPayloadBytes
		}
	}
	for _, tbl := range rep.Logical.Tables {
		if tbl.Table == "run_memory_entries" {
			runMemoryBytes = tbl.PayloadBytes
			break
		}
	}
	eventBytes := rep.Logical.Events.Total.LogicalPayloadBytes
	combined, err := addInt64Checked(eventBytes, sourceRefBytes)
	if err == nil {
		combined, err = addInt64Checked(combined, textureRevBytes)
	}
	if err == nil {
		combined, err = addInt64Checked(combined, runMemoryBytes)
	}
	if err != nil {
		return ClaimAttribution{}, fmt.Errorf("storeoffline: attribution sum: %w", err)
	}
	denom := rep.Logical.Denominator.NonShadowPayloadBytes
	var share float64
	var aboveHalf bool
	if denom > 0 {
		share = float64(combined) / float64(denom)
		aboveHalf = combined > denom-combined
	}
	return ClaimAttribution{
		ClaimID:              ClaimPaperOfflineAttributionID,
		SnapshotID:           rep.Snapshot.ID,
		ComputerID:           rep.Snapshot.ComputerID,
		HeadSequence:         rep.Snapshot.HeadSequence,
		CanonicalEventHead:   rep.Snapshot.CanonicalEventHead,
		ContentSHA256:        rep.Snapshot.ContentSHA256,
		ReportSHA256:         rep.ReportSHA256,
		PhysicalReconciled:   rep.Physical.Reconciliation.Exact,
		DenominatorName:      rep.Logical.Denominator.Name,
		DenominatorBytes:     denom,
		EventBytes:           eventBytes,
		SourceRefBytes:       sourceRefBytes,
		TextureRevisionBytes: textureRevBytes,
		RunMemoryBytes:       runMemoryBytes,
		CombinedBytes:        combined,
		CombinedShare:        share,
		AboveFiftyPercent:    aboveHalf,
		Note:                 claimAttributionNote,
	}, nil
}
