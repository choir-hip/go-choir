package newsroom

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"sort"
	"strconv"
	"strings"
	"time"

	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	durableBatchIndexNodeKind   = "newsroom_batch_index_node"
	durableBatchIndexNodeSchema = "choir.newsroom-batch-index-node.v1"
	durableBatchIndexStatusOK   = "committed"
	durableBatchIndexStatusInt  = "interrupted"
)

// durableBatchIndexEntry is the checkpoint-authenticated identity record for
// one accepted (committed or crash-interrupted) durable newsroom batch.
type durableBatchIndexEntry struct {
	BatchID        string `json:"batch_id"`
	BatchDigest    string `json:"batch_digest,omitempty"`
	Status         string `json:"status"`
	InputRecordID  string `json:"input_record_id,omitempty"`
	IntentInbox    string `json:"intent_inbox,omitempty"`
	IntentInboxSeq int64  `json:"intent_inbox_seq,omitempty"`
	StateVersion   uint64 `json:"state_version"`
	Legacy         bool   `json:"legacy,omitempty"`
}

// durableBatchIndexNode is an immutable, content-addressed compressed radix-16
// Merkle Patricia Trie node persisted as a CommitmentRecord under
// newsroom:batch-index:node:<sha256(json)>.
type durableBatchIndexNode struct {
	Schema   string                  `json:"schema"`
	Kind     string                  `json:"kind"` // "leaf" or "branch"
	Prefix   string                  `json:"prefix,omitempty"`
	Count    uint64                  `json:"count"`
	Entry    *durableBatchIndexEntry `json:"entry,omitempty"`
	Children map[string]string       `json:"children,omitempty"`
}

func batchIndexKey(batchID string) string {
	return shaHex([]byte("choir.newsroom.batch-index-key.v1:" + batchID))
}

func batchIndexNodeRecordID(nodeHash string) string {
	return "newsroom:batch-index:node:" + nodeHash
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func commonHexPrefixLen(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// nextNoOpAuditChainDigest extends the domain-separated SHA-256 hash chain
// binding every newsroom-noops audit record's content, order, version, and
// scope to the engine checkpoint, periodic anchors, and front trajectory refs.
func nextNoOpAuditChainDigest(prevDigest, ownerID, computerID, inbox string, seq int64, version uint64, recID, payloadDigest string) string {
	type step struct {
		Domain        string `json:"domain"`
		PrevDigest    string `json:"prev_digest"`
		OwnerID       string `json:"owner_id"`
		ComputerID    string `json:"computer_id"`
		Inbox         string `json:"inbox"`
		InboxSeq      int64  `json:"inbox_seq"`
		StateVersion  uint64 `json:"state_version"`
		RecordID      string `json:"record_id"`
		PayloadDigest string `json:"payload_digest"`
	}
	return shaHex(mustJSON(step{
		Domain:        "choir.newsroom.noop-audit-chain.v1",
		PrevDigest:    prevDigest,
		OwnerID:       ownerID,
		ComputerID:    computerID,
		Inbox:         inbox,
		InboxSeq:      seq,
		StateVersion:  version,
		RecordID:      recID,
		PayloadDigest: payloadDigest,
	}))
}

func decodeStrictNoOpSlice(raw []byte) ([]NoOpRecord, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("expected JSON array")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var out []NoOpRecord
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing JSON data")
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty noop audit payload")
	}
	return out, nil
}

// verifyBatchIntentRecord validates every envelope, scope, inbox, sequence,
// SourceRef, subject ref, and body-digest invariant on a newsroom:batch:<id>
// commitment record.
func verifyBatchIntentRecord(
	rec types.CommitmentRecord,
	ownerID, computerID, wantBatchID string,
	expInbox string,
	expSeq int64,
	requireSequenced bool,
) (durableBatchIntent, error) {
	if rec.Kind != types.CommitmentKindReport {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has unexpected kind %q", rec.RecordID, rec.Kind)
	}
	if rec.EmitterKind != types.CommitmentEmitterSystem {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has unexpected emitter %q", rec.RecordID, rec.EmitterKind)
	}
	if strings.TrimSpace(computerID) != "" && rec.ComputerID != computerID {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s computer_id %q does not match %q", rec.RecordID, rec.ComputerID, computerID)
	}
	if rec.Provenance.AgentID != durableLearningSender || rec.Provenance.Desk != "newsroom:coordinator" {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s provenance %q/%q invalid", rec.RecordID, rec.Provenance.AgentID, rec.Provenance.Desk)
	}
	var intent durableBatchIntent
	if err := json.Unmarshal([]byte(rec.Observation.Excerpt), &intent); err != nil {
		return durableBatchIntent{}, fmt.Errorf("decode batch intent %s: %w", rec.RecordID, err)
	}
	if strings.TrimSpace(intent.BatchID) == "" {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has no batch id", rec.RecordID)
	}
	if wantBatchID != "" && intent.BatchID != wantBatchID {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s carries batch_id %q, want %q", rec.RecordID, intent.BatchID, wantBatchID)
	}
	if wantRecID := "newsroom:batch:" + intent.BatchID; rec.RecordID != wantRecID {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s does not match canonical record id %s", rec.RecordID, wantRecID)
	}
	if rec.SubjectRefs["record_kind"] != durableBatchIntentKind {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has unexpected record_kind %q", rec.RecordID, rec.SubjectRefs["record_kind"])
	}
	if rec.SubjectRefs["batch_id"] != intent.BatchID {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s subject batch_id %q does not match %q", rec.RecordID, rec.SubjectRefs["batch_id"], intent.BatchID)
	}
	if !isValidSHA256Hex(intent.BatchDigest) {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has malformed batch_digest %q", rec.RecordID, intent.BatchDigest)
	}
	if got := shaHex(mustJSON(intent.Batch)); got != intent.BatchDigest {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s digest %s does not match input %s", rec.RecordID, intent.BatchDigest, got)
	}
	if rec.SubjectRefs["batch_digest"] != intent.BatchDigest {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s subject batch_digest %q does not match %s", rec.RecordID, rec.SubjectRefs["batch_digest"], intent.BatchDigest)
	}
	if rec.Observation.SourceRef != intent.BatchDigest {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s source_ref %q does not match %s", rec.RecordID, rec.Observation.SourceRef, intent.BatchDigest)
	}
	wantInbox := expInbox
	if wantInbox == "" {
		wantInbox = newsroomIntentInbox(ownerID, computerID)
	}
	if requireSequenced {
		if rec.Inbox != wantInbox || rec.Addressee != wantInbox || rec.SenderInbox != durableLearningSender {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s inbox/addressee/sender %q/%q/%q does not match %q", rec.RecordID, rec.Inbox, rec.Addressee, rec.SenderInbox, wantInbox)
		}
		if rec.InboxSeq <= 0 {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s missing inbox sequence", rec.RecordID)
		}
		if expSeq > 0 && rec.InboxSeq != expSeq {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s inbox seq %d does not match expected %d", rec.RecordID, rec.InboxSeq, expSeq)
		}
	} else if rec.Inbox != "" {
		if rec.Inbox != wantInbox || rec.Addressee != wantInbox || rec.SenderInbox != durableLearningSender {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s inbox/addressee/sender %q/%q/%q does not match %q", rec.RecordID, rec.Inbox, rec.Addressee, rec.SenderInbox, wantInbox)
		}
		if rec.InboxSeq <= 0 {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s has inbox %q with non-positive seq %d", rec.RecordID, rec.Inbox, rec.InboxSeq)
		}
		if expSeq > 0 && rec.InboxSeq != expSeq {
			return durableBatchIntent{}, fmt.Errorf("batch intent %s inbox seq %d does not match expected %d", rec.RecordID, rec.InboxSeq, expSeq)
		}
	} else if rec.InboxSeq != 0 {
		return durableBatchIntent{}, fmt.Errorf("batch intent %s has seq %d without inbox", rec.RecordID, rec.InboxSeq)
	}
	return intent, nil
}

func canonicalBatchID(id string) bool {
	return id != "" && id == strings.TrimSpace(id)
}

func validateBatchIndexEntry(entry *durableBatchIndexEntry, ownerID, computerID string) error {
	if entry == nil {
		return fmt.Errorf("nil batch index entry")
	}
	if !canonicalBatchID(entry.BatchID) {
		return fmt.Errorf("invalid batch index entry batch_id %q", entry.BatchID)
	}
	if entry.Status != durableBatchIndexStatusOK && entry.Status != durableBatchIndexStatusInt {
		return fmt.Errorf("invalid batch index entry status %q for %q", entry.Status, entry.BatchID)
	}
	if entry.StateVersion == 0 {
		return fmt.Errorf("batch index entry %q has zero state_version", entry.BatchID)
	}
	if entry.BatchDigest != "" && !isValidSHA256Hex(entry.BatchDigest) {
		return fmt.Errorf("batch index entry %q has malformed batch_digest %q", entry.BatchID, entry.BatchDigest)
	}
	if entry.BatchDigest == "" && !entry.Legacy {
		return fmt.Errorf("non-legacy batch index entry %q missing batch_digest", entry.BatchID)
	}
	if entry.InputRecordID != "" {
		wantID := "newsroom:batch:" + entry.BatchID
		if entry.InputRecordID != wantID {
			return fmt.Errorf("batch index entry %q input_record_id %q != %q", entry.BatchID, entry.InputRecordID, wantID)
		}
	} else if !entry.Legacy || entry.Status == durableBatchIndexStatusInt {
		return fmt.Errorf("batch index entry %q missing input_record_id", entry.BatchID)
	}
	wantInbox := newsroomIntentInbox(ownerID, computerID)
	if entry.IntentInbox != "" {
		if entry.IntentInbox != wantInbox {
			return fmt.Errorf("batch index entry %q intent_inbox %q != %q", entry.BatchID, entry.IntentInbox, wantInbox)
		}
		if entry.IntentInboxSeq <= 0 {
			return fmt.Errorf("batch index entry %q has intent_inbox without positive seq", entry.BatchID)
		}
	} else {
		if entry.IntentInboxSeq != 0 {
			return fmt.Errorf("batch index entry %q has intent_inbox_seq %d without inbox", entry.BatchID, entry.IntentInboxSeq)
		}
		if !entry.Legacy {
			return fmt.Errorf("non-legacy batch index entry %q missing intent_inbox", entry.BatchID)
		}
	}
	return nil
}

func validateBatchIndexNode(node *durableBatchIndexNode, ownerID, computerID string) error {
	if node == nil {
		return fmt.Errorf("nil batch index node")
	}
	if node.Schema != durableBatchIndexNodeSchema {
		return fmt.Errorf("batch index node schema %q != %q", node.Schema, durableBatchIndexNodeSchema)
	}
	if !isLowerHex(node.Prefix) || len(node.Prefix) > 64 {
		return fmt.Errorf("batch index node has invalid prefix %q", node.Prefix)
	}
	switch node.Kind {
	case "leaf":
		if node.Count != 1 || node.Entry == nil || len(node.Children) != 0 {
			return fmt.Errorf("malformed batch index leaf node (count=%d entry=%v children=%d)", node.Count, node.Entry != nil, len(node.Children))
		}
		return validateBatchIndexEntry(node.Entry, ownerID, computerID)
	case "branch":
		if node.Entry != nil || len(node.Children) < 2 || len(node.Children) > 16 || node.Count < uint64(len(node.Children)) {
			return fmt.Errorf("malformed batch index branch node (count=%d entry=%v children=%d)", node.Count, node.Entry != nil, len(node.Children))
		}
		for nibble, h := range node.Children {
			if len(nibble) != 1 || !isLowerHex(nibble) || !isValidSHA256Hex(h) {
				return fmt.Errorf("malformed batch index child (%q -> %q)", nibble, h)
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown batch index node kind %q", node.Kind)
	}
}

func marshalBatchIndexNode(node *durableBatchIndexNode) ([]byte, string, error) {
	raw, err := json.Marshal(node)
	if err != nil {
		return nil, "", err
	}
	return raw, shaHex(raw), nil
}

func newBatchIndexNodeRecord(ownerID, computerID, nodeHash string, raw []byte, stamp time.Time) types.CommitmentRecord {
	atStr := stamp.UTC().Format(time.RFC3339Nano)
	recID := batchIndexNodeRecordID(nodeHash)
	return types.CommitmentRecord{
		SchemaID:    types.CommitmentRecordSchemaV1,
		RecordID:    recID,
		Kind:        types.CommitmentKindReport,
		Prediction:  types.CommitmentPrediction{Hypothesis: "durable newsroom authenticated batch index node", CommittedAt: atStr},
		Observation: types.CommitmentObservation{Excerpt: string(raw), SourceRef: nodeHash, ObservedAt: atStr},
		Scores:      []types.CommitmentScore{}, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: durableLearningSender, ModelID: "offline-newsroom-policy",
			CommittedAt: atStr, Desk: durableEngineDeskID,
		},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: computerID,
		Addressee: durableEngineDeskID,
		SubjectRefs: map[string]string{
			"record_kind": durableBatchIndexNodeKind,
			"node_hash":   nodeHash,
			"owner_id":    ownerID,
			"computer_id": computerID,
		},
	}
}

func loadBatchIndexNode(ctx context.Context, guest *choirstore.Store, ownerID, computerID, wantHash string) (*durableBatchIndexNode, error) {
	if !isValidSHA256Hex(wantHash) {
		return nil, fmt.Errorf("durable newsroom: invalid batch index node hash %q", wantHash)
	}
	wantRecID := batchIndexNodeRecordID(wantHash)
	rec, err := guest.GetCommitmentRecord(ctx, ownerID, computerID, wantRecID)
	if err != nil {
		return nil, fmt.Errorf("durable newsroom: load batch index node %s: %w", wantRecID, err)
	}
	if rec == nil {
		return nil, fmt.Errorf("durable newsroom: missing authenticated batch index node %s", wantRecID)
	}
	if rec.RecordID != wantRecID {
		return nil, fmt.Errorf("durable newsroom: batch index node record_id %q != %q", rec.RecordID, wantRecID)
	}
	if rec.Kind != types.CommitmentKindReport || rec.EmitterKind != types.CommitmentEmitterSystem {
		return nil, fmt.Errorf("durable newsroom: batch index node %s has unexpected kind/emitter %q/%q", wantRecID, rec.Kind, rec.EmitterKind)
	}
	if rec.ComputerID != computerID {
		return nil, fmt.Errorf("durable newsroom: batch index node %s computer_id %q != %q", wantRecID, rec.ComputerID, computerID)
	}
	if rec.Provenance.AgentID != durableLearningSender || rec.Provenance.Desk != durableEngineDeskID {
		return nil, fmt.Errorf("durable newsroom: batch index node %s provenance %q/%q invalid", wantRecID, rec.Provenance.AgentID, rec.Provenance.Desk)
	}
	if rec.Inbox != "" || rec.InboxSeq != 0 {
		return nil, fmt.Errorf("durable newsroom: batch index node %s unexpectedly carries inbox %q/%d", wantRecID, rec.Inbox, rec.InboxSeq)
	}
	if rec.SubjectRefs["record_kind"] != durableBatchIndexNodeKind ||
		rec.SubjectRefs["node_hash"] != wantHash ||
		rec.SubjectRefs["owner_id"] != ownerID ||
		rec.SubjectRefs["computer_id"] != computerID ||
		rec.Observation.SourceRef != wantHash {
		return nil, fmt.Errorf("durable newsroom: batch index node %s metadata/scope mismatch", wantRecID)
	}
	raw := []byte(rec.Observation.Excerpt)
	if gotHash := shaHex(raw); gotHash != wantHash {
		return nil, fmt.Errorf("durable newsroom: batch index node %s content hash %s != expected %s", wantRecID, gotHash, wantHash)
	}
	var node durableBatchIndexNode
	if err := decodeStrictJSON(raw, &node); err != nil {
		return nil, fmt.Errorf("durable newsroom: decode batch index node %s: %w", wantRecID, err)
	}
	if err := validateBatchIndexNode(&node, ownerID, computerID); err != nil {
		return nil, fmt.Errorf("durable newsroom: validate batch index node %s: %w", wantRecID, err)
	}
	return &node, nil
}

// verifyBatchIndexRoot performs an O(1) (1 point read) verification of the
// checkpoint-bound batch index root node and its total entry count on reopen.
func verifyBatchIndexRoot(ctx context.Context, guest *choirstore.Store, ownerID, computerID, rootHash string, wantCount uint64) (int, error) {
	if wantCount == 0 {
		if rootHash != "" {
			return 0, fmt.Errorf("durable newsroom: non-empty batch_index_root %s with zero count", rootHash)
		}
		return 0, nil
	}
	if !isValidSHA256Hex(rootHash) {
		return 0, fmt.Errorf("durable newsroom: invalid batch_index_root %q for count %d", rootHash, wantCount)
	}
	node, err := loadBatchIndexNode(ctx, guest, ownerID, computerID, rootHash)
	if err != nil {
		return 1, err
	}
	if node.Count != wantCount {
		return 1, fmt.Errorf("durable newsroom: batch index root %s count %d != checkpoint count %d", rootHash, node.Count, wantCount)
	}
	if node.Kind == "leaf" {
		if node.Prefix != batchIndexKey(node.Entry.BatchID) {
			return 1, fmt.Errorf("durable newsroom: batch index root leaf prefix does not match batch %q", node.Entry.BatchID)
		}
	}
	return 1, nil
}

// lookupBatchIndexEntry walks the authenticated Merkle Patricia Trie from
// rootHash in O(log_16 N) point reads, cryptographically proving either
// membership (returning the checkpoint-bound entry) or absence (returning
// found=false, err=nil). Any missing or tampered node fails closed.
func lookupBatchIndexEntry(ctx context.Context, guest *choirstore.Store, ownerID, computerID, rootHash string, batchID string) (*durableBatchIndexEntry, bool, int, error) {
	if rootHash == "" {
		return nil, false, 0, nil
	}
	key := batchIndexKey(batchID)
	curHash := rootHash
	remaining := key
	consumed := ""
	reads := 0
	for depth := 0; depth <= 64; depth++ {
		node, err := loadBatchIndexNode(ctx, guest, ownerID, computerID, curHash)
		reads++
		if err != nil {
			return nil, false, reads, err
		}
		switch node.Kind {
		case "leaf":
			fullKey := consumed + node.Prefix
			if len(fullKey) != 64 || fullKey != batchIndexKey(node.Entry.BatchID) {
				return nil, false, reads, fmt.Errorf("durable newsroom: batch index leaf %s path mismatch for %q", curHash, node.Entry.BatchID)
			}
			if remaining != node.Prefix {
				return nil, false, reads, nil
			}
			if node.Entry.BatchID != batchID {
				return nil, false, reads, fmt.Errorf("durable newsroom: batch index key collision %q vs %q", node.Entry.BatchID, batchID)
			}
			cp := *node.Entry
			return &cp, true, reads, nil
		case "branch":
			if !strings.HasPrefix(remaining, node.Prefix) {
				return nil, false, reads, nil
			}
			consumed += node.Prefix
			remaining = remaining[len(node.Prefix):]
			if len(remaining) == 0 {
				return nil, false, reads, fmt.Errorf("durable newsroom: batch index branch %s exhausted 64-nibble key", curHash)
			}
			nibble := remaining[:1]
			childHash, ok := node.Children[nibble]
			if !ok {
				return nil, false, reads, nil
			}
			consumed += nibble
			remaining = remaining[1:]
			curHash = childHash
		}
	}
	return nil, false, reads, fmt.Errorf("durable newsroom: batch index exceeded max depth")
}

// insertBatchIndexEntries performs path-copying inserts into the persistent
// authenticated Merkle Patricia Trie and stages ONLY the newly created
// content-addressed nodes inside tx (preserving all historical roots and nodes).
func insertBatchIndexEntries(
	ctx context.Context,
	guest *choirstore.Store,
	tx *choirstore.GuestTx,
	ownerID, computerID string,
	rootHash string,
	rootCount uint64,
	entries []durableBatchIndexEntry,
	stamp time.Time,
) (newRoot string, newCount uint64, nodesStaged int, err error) {
	if len(entries) == 0 {
		return rootHash, rootCount, 0, nil
	}
	overlay := map[string]*durableBatchIndexNode{}
	newRecords := map[string]types.CommitmentRecord{}
	var newOrder []string

	loadNode := func(h string) (*durableBatchIndexNode, error) {
		if n, ok := overlay[h]; ok {
			return n, nil
		}
		return loadBatchIndexNode(ctx, guest, ownerID, computerID, h)
	}
	stageNode := func(n *durableBatchIndexNode) (string, error) {
		if err := validateBatchIndexNode(n, ownerID, computerID); err != nil {
			return "", err
		}
		raw, h, err := marshalBatchIndexNode(n)
		if err != nil {
			return "", err
		}
		cp := *n
		if n.Entry != nil {
			ecp := *n.Entry
			cp.Entry = &ecp
		}
		if len(n.Children) > 0 {
			cp.Children = make(map[string]string, len(n.Children))
			for k, v := range n.Children {
				cp.Children[k] = v
			}
		}
		overlay[h] = &cp
		if _, exists := newRecords[h]; !exists {
			newRecords[h] = newBatchIndexNodeRecord(ownerID, computerID, h, raw, stamp)
			newOrder = append(newOrder, h)
		}
		return h, nil
	}

	var insertAt func(curHash, consumed, remaining string, entry durableBatchIndexEntry) (string, uint64, error)
	insertAt = func(curHash, consumed, remaining string, entry durableBatchIndexEntry) (string, uint64, error) {
		if curHash == "" {
			leaf := &durableBatchIndexNode{
				Schema: durableBatchIndexNodeSchema,
				Kind:   "leaf",
				Prefix: remaining,
				Count:  1,
				Entry:  &entry,
			}
			h, err := stageNode(leaf)
			return h, 1, err
		}
		node, err := loadNode(curHash)
		if err != nil {
			return "", 0, err
		}
		switch node.Kind {
		case "leaf":
			fullExisting := consumed + node.Prefix
			if len(fullExisting) != 64 || fullExisting != batchIndexKey(node.Entry.BatchID) {
				return "", 0, fmt.Errorf("durable newsroom: batch index leaf %s path mismatch for %q", curHash, node.Entry.BatchID)
			}
			if remaining == node.Prefix {
				if node.Entry.BatchID != entry.BatchID {
					return "", 0, fmt.Errorf("durable newsroom: batch index key collision %q vs %q", node.Entry.BatchID, entry.BatchID)
				}
				if node.Entry.BatchDigest != entry.BatchDigest || node.Entry.Status != entry.Status {
					return "", 0, fmt.Errorf("durable newsroom: batch index entry conflict for %q", entry.BatchID)
				}
				return curHash, 0, nil
			}
			cpl := commonHexPrefixLen(node.Prefix, remaining)
			common := node.Prefix[:cpl]
			existingNibble := node.Prefix[cpl : cpl+1]
			existingRest := node.Prefix[cpl+1:]
			newNibble := remaining[cpl : cpl+1]
			newRest := remaining[cpl+1:]

			existingEntryCopy := *node.Entry
			existingLeaf := &durableBatchIndexNode{
				Schema: durableBatchIndexNodeSchema,
				Kind:   "leaf",
				Prefix: existingRest,
				Count:  1,
				Entry:  &existingEntryCopy,
			}
			existingHash, err := stageNode(existingLeaf)
			if err != nil {
				return "", 0, err
			}
			newLeaf := &durableBatchIndexNode{
				Schema: durableBatchIndexNodeSchema,
				Kind:   "leaf",
				Prefix: newRest,
				Count:  1,
				Entry:  &entry,
			}
			newHash, err := stageNode(newLeaf)
			if err != nil {
				return "", 0, err
			}
			branch := &durableBatchIndexNode{
				Schema: durableBatchIndexNodeSchema,
				Kind:   "branch",
				Prefix: common,
				Count:  2,
				Children: map[string]string{
					existingNibble: existingHash,
					newNibble:      newHash,
				},
			}
			branchHash, err := stageNode(branch)
			return branchHash, 1, err

		case "branch":
			cpl := commonHexPrefixLen(node.Prefix, remaining)
			if cpl < len(node.Prefix) {
				common := node.Prefix[:cpl]
				oldNibble := node.Prefix[cpl : cpl+1]
				oldRest := node.Prefix[cpl+1:]
				newNibble := remaining[cpl : cpl+1]
				newRest := remaining[cpl+1:]

				oldChildren := make(map[string]string, len(node.Children))
				for k, v := range node.Children {
					oldChildren[k] = v
				}
				trimmedOld := &durableBatchIndexNode{
					Schema:   durableBatchIndexNodeSchema,
					Kind:     "branch",
					Prefix:   oldRest,
					Count:    node.Count,
					Children: oldChildren,
				}
				trimmedOldHash, err := stageNode(trimmedOld)
				if err != nil {
					return "", 0, err
				}
				newLeaf := &durableBatchIndexNode{
					Schema: durableBatchIndexNodeSchema,
					Kind:   "leaf",
					Prefix: newRest,
					Count:  1,
					Entry:  &entry,
				}
				newLeafHash, err := stageNode(newLeaf)
				if err != nil {
					return "", 0, err
				}
				parent := &durableBatchIndexNode{
					Schema: durableBatchIndexNodeSchema,
					Kind:   "branch",
					Prefix: common,
					Count:  node.Count + 1,
					Children: map[string]string{
						oldNibble: trimmedOldHash,
						newNibble: newLeafHash,
					},
				}
				parentHash, err := stageNode(parent)
				return parentHash, 1, err
			}
			nextConsumed := consumed + node.Prefix
			nextRemaining := remaining[len(node.Prefix):]
			if len(nextRemaining) == 0 {
				return "", 0, fmt.Errorf("durable newsroom: batch index branch %s exhausted key", curHash)
			}
			nibble := nextRemaining[:1]
			childHash := node.Children[nibble]
			updatedChildHash, added, err := insertAt(childHash, nextConsumed+nibble, nextRemaining[1:], entry)
			if err != nil {
				return "", 0, err
			}
			if added == 0 && updatedChildHash == childHash {
				return curHash, 0, nil
			}
			nextChildren := make(map[string]string, len(node.Children)+1)
			for k, v := range node.Children {
				nextChildren[k] = v
			}
			nextChildren[nibble] = updatedChildHash
			updatedBranch := &durableBatchIndexNode{
				Schema:   durableBatchIndexNodeSchema,
				Kind:     "branch",
				Prefix:   node.Prefix,
				Count:    node.Count + added,
				Children: nextChildren,
			}
			updatedHash, err := stageNode(updatedBranch)
			return updatedHash, added, err
		default:
			return "", 0, fmt.Errorf("durable newsroom: unknown batch index node kind %q", node.Kind)
		}
	}

	curRoot := rootHash
	curCount := rootCount
	for _, entry := range entries {
		if err := validateBatchIndexEntry(&entry, ownerID, computerID); err != nil {
			return "", 0, 0, fmt.Errorf("durable newsroom: invalid batch index entry %q: %w", entry.BatchID, err)
		}
		key := batchIndexKey(entry.BatchID)
		nextRoot, added, err := insertAt(curRoot, "", key, entry)
		if err != nil {
			return "", 0, 0, err
		}
		curRoot = nextRoot
		curCount += added
	}

	// Stage only nodes reachable from the final root (avoid writing dead
	// intermediate nodes when multiple entries are inserted in one commit,
	// e.g. legacy upgrade).
	reachable := map[string]bool{}
	var markReachable func(h string) error
	markReachable = func(h string) error {
		if h == "" || reachable[h] {
			return nil
		}
		if _, isNew := newRecords[h]; !isNew {
			return nil
		}
		reachable[h] = true
		n := overlay[h]
		if n != nil && n.Kind == "branch" {
			nibbles := make([]string, 0, len(n.Children))
			for k := range n.Children {
				nibbles = append(nibbles, k)
			}
			sort.Strings(nibbles)
			for _, k := range nibbles {
				if err := markReachable(n.Children[k]); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := markReachable(curRoot); err != nil {
		return "", 0, 0, err
	}
	for _, h := range newOrder {
		if !reachable[h] {
			continue
		}
		if _, err := tx.AppendCommitmentRecord(ctx, ownerID, computerID, newRecords[h], stamp); err != nil {
			return "", 0, nodesStaged, fmt.Errorf("stage batch index node %s: %w", h, err)
		}
		nodesStaged++
	}
	return curRoot, curCount, nodesStaged, nil
}

// collectLegacyBatchIndexEntries gathers all verified legacy inline accepted
// batch IDs and retained interrupted batches on the first upgrading commit so
// they become checkpoint-bound in the authenticated Merkle Patricia Trie.
func (e *Engine) collectLegacyBatchIndexEntries(ctx context.Context, upgradeVer uint64, skip map[string]bool) ([]durableBatchIndexEntry, error) {
	idSet := map[string]bool{}
	for id := range e.processedIDs {
		if id != "" && !skip[id] {
			idSet[id] = true
		}
	}
	for id := range e.batchDigests {
		if id != "" && !skip[id] {
			idSet[id] = true
		}
	}
	for id := range e.interruptedBatches {
		if id != "" && !skip[id] {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]durableBatchIndexEntry, 0, len(ids))
	for _, id := range ids {
		ib, isInterrupted := e.interruptedBatches[id]
		inlineDigest := e.batchDigests[id]
		if isInterrupted && inlineDigest != "" && ib.Digest != "" && inlineDigest != ib.Digest {
			return nil, fmt.Errorf("durable newsroom: legacy batch %q digest conflict (%s vs interrupted %s)", id, inlineDigest, ib.Digest)
		}
		if isInterrupted && inlineDigest == "" {
			inlineDigest = ib.Digest
		}
		recID := "newsroom:batch:" + id
		rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, recID)
		if err != nil {
			return nil, fmt.Errorf("durable newsroom: load legacy batch intent %s for upgrade: %w", recID, err)
		}
		status := durableBatchIndexStatusOK
		if isInterrupted {
			status = durableBatchIndexStatusInt
		}
		if rec == nil {
			if isInterrupted {
				return nil, fmt.Errorf("durable newsroom: missing legacy retained interrupted intent record %s", recID)
			}
			out = append(out, durableBatchIndexEntry{
				BatchID:      id,
				BatchDigest:  inlineDigest,
				Status:       status,
				StateVersion: upgradeVer,
				Legacy:       true,
			})
			continue
		}
		intent, err := verifyBatchIntentRecord(*rec, e.sc.OwnerID, e.sc.ComputerID, id, "", 0, false)
		if err != nil {
			return nil, fmt.Errorf("durable newsroom: verify legacy batch intent %s for upgrade: %w", recID, err)
		}
		if inlineDigest != "" && intent.BatchDigest != inlineDigest {
			return nil, fmt.Errorf("durable newsroom: legacy batch %q intent digest %s conflicts with checkpoint digest %s", id, intent.BatchDigest, inlineDigest)
		}
		out = append(out, durableBatchIndexEntry{
			BatchID:        id,
			BatchDigest:    intent.BatchDigest,
			Status:         status,
			InputRecordID:  rec.RecordID,
			IntentInbox:    rec.Inbox,
			IntentInboxSeq: rec.InboxSeq,
			StateVersion:   upgradeVer,
			Legacy:         true,
		})
	}
	return out, nil
}

func parseStrictPositiveVersionRef(raw string) (uint64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty state_version")
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("invalid state_version %q", raw)
	}
	return v, nil
}

// Empty inbox and sequence zero are an exact position for legacy records.
func (entry durableBatchIndexEntry) matchesIntentPosition(rec types.CommitmentRecord) bool {
	return entry.InputRecordID != "" && rec.RecordID == entry.InputRecordID && rec.Inbox == entry.IntentInbox && rec.InboxSeq == entry.IntentInboxSeq
}

// Interrupted IDs may also appear in the old processed list. Only distinct
// identities count. Indexed checkpoints need no historical enumeration.
func checkBatchCoverage(processed int, indexed uint64, ids iter.Seq[string], interrupted map[string]InterruptedBatchRecord) error {
	if processed < 0 {
		return fmt.Errorf("durable newsroom: negative processed batch count")
	}
	// Receipts use the map key and recovery looks up the record ID.
	// Equality with a canonical key also proves record IDs are distinct.
	var retained uint64
	for key, record := range interrupted {
		if !canonicalBatchID(key) || record.ID != key {
			return fmt.Errorf("durable newsroom: invalid interrupted batch key %q for record %q", key, record.ID)
		}
		retained++
	}
	if indexed != 0 {
		if indexed < uint64(processed) || indexed < retained {
			return fmt.Errorf("durable newsroom: batch_index_count %d insufficient for %d processed and %d interrupted batches", indexed, processed, retained)
		}
		return nil
	}
	seen := make(map[string]struct{})
	for id := range ids {
		if !canonicalBatchID(id) {
			return fmt.Errorf("durable newsroom: invalid legacy batch ID %q", id)
		}
		seen[id] = struct{}{}
	}
	for id := range interrupted {
		seen[id] = struct{}{}
	}
	if len(seen) < processed {
		return fmt.Errorf("durable newsroom: only %d distinct legacy batch identities for %d processed batches", len(seen), processed)
	}
	return nil
}
