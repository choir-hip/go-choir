package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// latestLifecycleRunByAgent decoded every run header's metadata into a map and
// loaded every matching body to return the newest one (6.22% of the live
// Paper VM's CPU, boot46). It now stops at the first match. Ways that can
// fail, written before the code:
//
//  1. The newest matching run fails the state predicate and an older one is
//     returned (today: ErrNotFound, never an older run).
//  2. A header matches and its body does not (owner, computer, agent): the
//     walk stops there instead of trying the next header.
//  3. The metadata agent_id is read differently: whitespace, numbers, bools,
//     null, missing, a differently-cased key, a non-object document.
//  4. Metadata that does not decode is skipped instead of failing the read.
//  5. The scan cap is not honoured (a match beyond the newest 8192 headers).
//  6. A tombstone, another computer or another owner is returned.
//  7. The read leaves the primary store (I26) or a missing body is silent.

func latestByAgentScan(ctx context.Context, s *Store, ownerID, computerID, agentID string, match func(types.RunState) bool) (types.RunRecord, error) {
	objs, err := s.ogStore.ListObjectsByKindOwnerWhere(ctx, string(ogKindRun), ownerID, latestRunByAgentScanCap, func(ref objectgraph.HeaderRow) (bool, error) {
		if ref.Tombstone {
			return false, nil
		}
		if strings.TrimSpace(ref.ComputerID) != "" && strings.TrimSpace(ref.ComputerID) != computerID {
			return false, nil
		}
		meta := map[string]any{}
		if len(ref.Metadata) > 0 {
			if err := json.Unmarshal(ref.Metadata, &meta); err != nil {
				return false, fmt.Errorf("latest lifecycle run: decode metadata %s: %w", ref.CanonicalID, err)
			}
		}
		return ogMetadataText(meta, "agent_id") == agentID, nil
	})
	if err != nil {
		return types.RunRecord{}, err
	}
	for _, obj := range objs {
		rec, err := decodeLifecycleObject[types.RunRecord](obj)
		if err != nil {
			return types.RunRecord{}, err
		}
		if rec.OwnerID != ownerID || rec.ComputerID != computerID || rec.AgentID != agentID {
			continue
		}
		if match != nil && !match(rec.State) {
			return types.RunRecord{}, ErrNotFound
		}
		return rec, nil
	}
	return types.RunRecord{}, ErrNotFound
}

const laOwner, laComputer = "owner-latest", "computer-latest"

type laRun struct {
	id        string
	age       int    // seconds after the epoch: larger is newer
	agent     string // body agent
	owner     string // body owner
	computer  string // body computer
	header    string // header computer
	state     types.RunState
	meta      string // raw metadata; "" means the usual object
	tombstone bool
}

func laObject(t testing.TB, r laRun) objectgraph.Object {
	t.Helper()
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(r.age) * time.Second)
	rec := types.RunRecord{RunID: r.id, AgentID: r.agent, OwnerID: r.owner, ComputerID: r.computer, State: r.state, CreatedAt: at, UpdatedAt: at}
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	meta := r.meta
	if meta == "" {
		raw, err := json.Marshal(map[string]any{"run_id": r.id, "agent_id": r.agent})
		if err != nil {
			t.Fatal(err)
		}
		meta = string(raw)
	}
	id, err := objectgraph.BuildCanonicalID(ogKindRun, laOwner, objectgraph.StableSuffixFromKey(r.id))
	if err != nil {
		t.Fatal(err)
	}
	return objectgraph.Object{CanonicalID: id, ObjectKind: ogKindRun, OwnerID: laOwner, ComputerID: r.header, VersionID: r.id,
		ContentHash: objectgraph.ContentHash(ogKindRun, body, []byte(meta)), Body: body, Metadata: json.RawMessage(meta),
		CreatedAt: at, UpdatedAt: at, Tombstone: r.tombstone}
}

func laPut(t testing.TB, s *Store, runs ...laRun) {
	t.Helper()
	var objs []objectgraph.Object
	for _, r := range runs {
		objs = append(objs, laObject(t, r))
	}
	for lo := 0; lo < len(objs); lo += 500 {
		if err := s.ogStore.PutBatch(context.Background(), objectgraph.Batch{Objects: objs[lo:min(lo+500, len(objs))]}); err != nil {
			t.Fatal(err)
		}
	}
}

func goodRun(id string, age int, agent string, state types.RunState) laRun {
	return laRun{id: id, age: age, agent: agent, owner: laOwner, computer: laComputer, header: laComputer, state: state}
}

func checkLatest(t *testing.T, s *Store, agent string) (types.RunRecord, error) {
	t.Helper()
	ctx := context.Background()
	preds := []func(types.RunState) bool{nil, types.RunState.Active, func(st types.RunState) bool { return st == types.RunPassivated }}
	var first types.RunRecord
	var firstErr error
	for i, match := range preds {
		want, wantErr := latestByAgentScan(ctx, s, laOwner, laComputer, agent, match)
		got, gotErr := s.latestLifecycleRunByAgent(ctx, laOwner, laComputer, agent, match)
		if (wantErr == nil) != (gotErr == nil) || errors.Is(wantErr, ErrNotFound) != errors.Is(gotErr, ErrNotFound) || want.RunID != got.RunID {
			t.Fatalf("agent %q predicate %d: scan (%q, %v), lookup (%q, %v)", agent, i, want.RunID, wantErr, got.RunID, gotErr)
		}
		if i == 0 {
			first, firstErr = got, gotErr
		}
	}
	return first, firstErr
}

func TestLatestLifecycleRunNewestMatchAndPredicate(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	laPut(t, s, goodRun("old", 1, "a", types.RunRunning), goodRun("new", 2, "a", types.RunCompleted), goodRun("other", 3, "b", types.RunRunning))
	rec, err := checkLatest(t, s, "a")
	if err != nil || rec.RunID != "new" {
		t.Fatalf("newest = %q, %v", rec.RunID, err)
	}
	// The newest is not active: the older active run is NOT returned.
	if _, err := s.GetLatestActiveLifecycleRunByAgent(ctx, laOwner, laComputer, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active = %v", err)
	}
	if _, err := s.GetLatestPassivatedLifecycleRunByAgent(ctx, laOwner, laComputer, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("passivated = %v", err)
	}
}

func TestLatestLifecycleRunHeaderMatchBodyMismatchFallsThrough(t *testing.T) {
	s := openTestStore(t)
	wrongAgent := goodRun("wrong-agent", 9, "b", types.RunRunning)
	wrongAgent.meta = `{"agent_id":"a"}`
	wrongOwner := goodRun("wrong-owner", 8, "a", types.RunRunning)
	wrongOwner.owner = "someone-else"
	wrongComputer := goodRun("wrong-computer", 7, "a", types.RunRunning)
	wrongComputer.computer, wrongComputer.header = "computer-x", ""
	tomb := goodRun("tomb", 6, "a", types.RunRunning)
	tomb.tombstone = true
	otherHeader := goodRun("other-header", 5, "a", types.RunRunning)
	otherHeader.header = "computer-x"
	legacy := goodRun("legacy-header", 4, "a", types.RunRunning)
	legacy.header = ""
	laPut(t, s, wrongAgent, wrongOwner, wrongComputer, tomb, otherHeader, legacy, goodRun("older", 1, "a", types.RunRunning))
	rec, err := checkLatest(t, s, "a")
	if err != nil || rec.RunID != "legacy-header" {
		t.Fatalf("got %q, %v", rec.RunID, err)
	}
}

func TestLatestLifecycleRunAgentIDMetadataParity(t *testing.T) {
	cases := []struct{ meta, bodyAgent, query string }{
		{`{"agent_id":"  padded  "}`, "padded", "padded"},
		{`{"agent_id":5}`, "5", "5"},
		{`{"agent_id":true}`, "true", "true"},
		{`{"agent_id":1e3}`, "1000", "1000"},
		{`{"agent_id":null}`, "null-agent", "null-agent"},
		{`{}`, "missing", "missing"},
		{`{"Agent_ID":"cased"}`, "cased", "cased"},
		{`{"agent_id":"esc\u0061ped"}`, "escaped", "escaped"},
		{`{"agent\u005fid":"escaped-key"}`, "escaped-key", "escaped-key"},
		{`{"agent_id":"first","agent_id":"last"}`, "last", "last"},
		{`{"nested":{"agent_id":"nested"}}`, "nested", "nested"},
		{`null`, "nil-doc", "nil-doc"},
		{`{"agent_id":{"a":"b"}}`, "map[a:b]", "map[a:b]"},
	}
	s := openTestStore(t)
	for i, c := range cases {
		r := goodRun(fmt.Sprintf("m%02d", i), i+1, c.bodyAgent, types.RunRunning)
		r.meta = c.meta
		laPut(t, s, r)
	}
	for _, c := range cases {
		checkLatest(t, s, c.query)
	}
	checkLatest(t, s, "absent:agent")
}

func TestLatestLifecycleRunMalformedMetadataFails(t *testing.T) {
	s := openTestStore(t)
	bad := goodRun("bad", 5, "a", types.RunRunning)
	bad.meta = `["not","an","object"]`
	laPut(t, s, goodRun("old", 1, "a", types.RunRunning), bad)
	if _, err := checkLatest(t, s, "a"); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "decode metadata") {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.latestLifecycleRunByAgent(context.Background(), laOwner, laComputer, "nobody", nil); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("no-match walk over bad metadata: %v", err)
	}
}

func TestLatestLifecycleRunScanCap(t *testing.T) {
	s := openTestStore(t)
	runs := []laRun{goodRun("beyond", 1, "beyond", types.RunRunning), goodRun("inside", 2, "inside", types.RunRunning)}
	for i := 0; i < latestRunByAgentScanCap-1; i++ {
		runs = append(runs, goodRun(fmt.Sprintf("f%05d", i), 10+i, "filler", types.RunRunning))
	}
	laPut(t, s, runs...)
	if rec, err := checkLatest(t, s, "inside"); err != nil || rec.RunID != "inside" {
		t.Fatalf("at the cap: %q, %v", rec.RunID, err)
	}
	if _, err := checkLatest(t, s, "beyond"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("beyond the cap: %v", err)
	}
}

func TestLatestLifecycleRunMissingBodyFails(t *testing.T) {
	s := openTestStore(t)
	laPut(t, s, goodRun("gone", 1, "a", types.RunRunning))
	if _, err := s.db.Exec(`DELETE FROM og_bodies`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.latestLifecycleRunByAgent(context.Background(), laOwner, laComputer, "a", nil); !errors.Is(err, objectgraph.ErrMissingBody) {
		t.Fatalf("err = %v", err)
	}
}

func TestLatestLifecycleRunRandomParity(t *testing.T) {
	s := openTestStore(t)
	rng := rand.New(rand.NewSource(1226))
	agents := []string{"a", "b", "management:x", "none"}
	states := []types.RunState{types.RunRunning, types.RunCompleted, types.RunPassivated, types.RunFailed}
	var runs []laRun
	for i := 0; i < 200; i++ {
		r := goodRun(fmt.Sprintf("r%03d", i), rng.Intn(80), agents[rng.Intn(3)], states[rng.Intn(len(states))])
		switch rng.Intn(10) {
		case 0:
			r.computer = "computer-x"
			r.header = []string{"", "computer-x", laComputer}[rng.Intn(3)]
		case 1:
			r.tombstone = true
		case 2:
			r.meta = `{"agent_id":"a"}`
		}
		runs = append(runs, r)
		laPut(t, s, r)
		if i%20 == 0 {
			for _, a := range agents {
				checkLatest(t, s, a)
			}
		}
	}
	for _, a := range agents {
		checkLatest(t, s, a)
	}
}
