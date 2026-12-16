package platform

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestHandleWorldMachineAnonAggregatesStoresOnlyAnonymousBuckets(t *testing.T) {
	svc, _ := newVersionTestService(t)
	h := NewHandler(svc)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.50": {Found: true, UserID: "alice-owner-secret-77", ComputerID: "computer-alice-secret-88"},
		"10.200.1.51": {Found: true, UserID: "bob-owner-secret-99", ComputerID: "computer-bob-secret-66"},
	}); err != nil {
		t.Fatal(err)
	}

	today := time.Now().UTC().Format("2006-01-02")

	post := func(from string, internal bool, raw []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, types.WorldMachineAnonAggregatesPath, bytes.NewReader(raw))
		if internal {
			req.RemoteAddr = "127.0.0.1:40000"
			req.Header.Set("X-Internal-Caller", "true")
		} else {
			req.RemoteAddr = from + ":40000"
		}
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.HandleWorldMachineAnonAggregates(rec, req)
		return rec
	}

	skill1 := 0.14
	carry1 := 0.65
	rep1 := worldmachine.AnonAggregateReport{
		SchemaVersion:        worldmachine.AnonAggregateSchemaVersion,
		DayBucket:            today,
		MinK:                 5,
		TotalSettledCount:    6,
		SuppressedClassCount: 1,
		CorpusBrierSkill:     &skill1,
		LearnedCarryWeight:   &carry1,
		DeskClasses: []worldmachine.AnonDeskClassBucket{{
			DeskClass:     worldmachine.AnonDeskClassNewsroom,
			SettledCount:  6,
			MeanBrier:     0.11,
			BaseRate:      0.50,
			BaseRateBrier: 0.25,
			SkillOverBase: 0.14,
		}},
	}
	rep1Bytes, _ := json.Marshal(rep1)

	// Unbound caller -> 403.
	if rec := post("10.200.9.99", false, rep1Bytes); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound caller = %d %s, want 403", rec.Code, rec.Body)
	}
	// Direct bound-guest POST on corpusd:8086 MUST be refused (403) — guests must
	// go through proxy:8082 so host-signed owner-act opt-in and per-day dedup
	// cannot be bypassed!
	if rec := post("10.200.1.50", false, rep1Bytes); rec.Code != http.StatusForbidden {
		t.Fatalf("direct bound guest on corpusd:8086 = %d %s, want 403", rec.Code, rec.Body)
	}
	// GET method -> 405.
	getReq := httptest.NewRequest(http.MethodGet, types.WorldMachineAnonAggregatesPath, nil)
	getReq.RemoteAddr = "127.0.0.1:40000"
	getReq.Header.Set("X-Internal-Caller", "true")
	getRec := httptest.NewRecorder()
	h.HandleWorldMachineAnonAggregates(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d, want 405", getRec.Code)
	}

	// Host-internal schema/bounds rejections -> 400 / 413.
	badPayloads := map[string]string{
		"unknown field": `{"schema_version":1,"day_bucket":"` + today + `","min_k":5,"total_settled_count":6,"computer_id":"computer-alice","desk_classes":[{"desk_class":"newsroom","settled_count":6,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"sub-k":         `{"schema_version":1,"day_bucket":"` + today + `","min_k":5,"total_settled_count":4,"desk_classes":[{"desk_class":"newsroom","settled_count":4,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"count>100k":    `{"schema_version":1,"day_bucket":"` + today + `","min_k":5,"total_settled_count":100001,"desk_classes":[{"desk_class":"newsroom","settled_count":100001,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"off-grid":      `{"schema_version":1,"day_bucket":"` + today + `","min_k":5,"total_settled_count":6,"desk_classes":[{"desk_class":"newsroom","settled_count":6,"mean_brier":0.1123,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"date 0001":     `{"schema_version":1,"day_bucket":"0001-01-01","min_k":5,"total_settled_count":6,"desk_classes":[{"desk_class":"newsroom","settled_count":6,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"date 9999":     `{"schema_version":1,"day_bucket":"9999-12-31","min_k":5,"total_settled_count":6,"desk_classes":[{"desk_class":"newsroom","settled_count":6,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
		"date 1850":     `{"schema_version":1,"day_bucket":"1850-06-01","min_k":5,"total_settled_count":6,"desk_classes":[{"desk_class":"newsroom","settled_count":6,"mean_brier":0.11,"base_rate":0.5,"base_rate_brier":0.25,"skill_over_base":0.14}]}`,
	}
	for name, body := range badPayloads {
		if rec := post("", true, []byte(body)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	// Oversize (> 16 KiB) -> 413.
	if rec := post("", true, bytes.Repeat([]byte(" "), (16<<10)+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize = %d %s, want 413", rec.Code, rec.Body)
	}

	// Submit two trustedInternalCaller (proxy-stripped) reports -> merge into ONE day bucket!
	if rec := post("", true, rep1Bytes); rec.Code != http.StatusOK {
		t.Fatalf("proxy submit 1 = %d %s", rec.Code, rec.Body)
	}
	rep2 := worldmachine.AnonAggregateReport{
		SchemaVersion:     worldmachine.AnonAggregateSchemaVersion,
		DayBucket:         today,
		MinK:              7,
		TotalSettledCount: 8,
		DeskClasses: []worldmachine.AnonDeskClassBucket{{
			DeskClass:     worldmachine.AnonDeskClassNewsroom,
			SettledCount:  8,
			MeanBrier:     0.20,
			BaseRate:      0.50,
			BaseRateBrier: 0.25,
			SkillOverBase: 0.05,
		}},
	}
	rep2Bytes, _ := json.Marshal(rep2)
	if rec := post("", true, rep2Bytes); rec.Code != http.StatusOK {
		t.Fatalf("proxy submit 2 = %d %s", rec.Code, rec.Body)
	}

	// Verify stored object holds ONLY anonymous aggregated totals and ZERO owner/computer identifiers!
	objs, err := svc.ogStore().ListObjects(t.Context(), objectgraph.ListFilter{Kind: ogKindWMAnonAggregate, Limit: 20})
	if err != nil {
		t.Fatalf("ListObjects: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("stored objects = %d, want 1 daily aggregate", len(objs))
	}
	obj := objs[0]
	if obj.OwnerID != wmAnonAggregateOwner || obj.ComputerID != "" {
		t.Fatalf("stored object identity leaked: owner=%q computer=%q", obj.OwnerID, obj.ComputerID)
	}
	if !strings.HasSuffix(obj.CanonicalID, ":day-"+today) {
		t.Fatalf("unexpected canonical ID %q (want :day-%s suffix)", obj.CanonicalID, today)
	}
	rawObj, _ := json.Marshal(obj)
	for _, secret := range []string{"alice", "bob", "secret-77", "secret-88", "secret-99", "secret-66", "10.200"} {
		if strings.Contains(string(rawObj), secret) {
			t.Fatalf("identity leak %q found in stored choir.wm_anon_aggregate object: %s", secret, rawObj)
		}
	}
	totals, err := svc.GetAnonAggregateTotals(t.Context(), today)
	if err != nil {
		t.Fatalf("GetAnonAggregateTotals: %v", err)
	}
	if totals.ReportsMerged != 2 || totals.TotalSettledCount != 14 || totals.DeskClasses[worldmachine.AnonDeskClassNewsroom].SettledCount != 14 {
		t.Fatalf("merged totals mismatch: %+v", totals)
	}
}

func TestHandleWorldMachineAnonAggregatesRejectsInt64Overflow(t *testing.T) {
	svc, _ := newVersionTestService(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	day := "2026-12-16"

	// Seed a day bucket right near math.MaxInt64.
	cid, err := wmAnonAggregateCanonicalID(day)
	if err != nil {
		t.Fatalf("canonical id: %v", err)
	}
	seeded := AnonAggregateBucketTotals{
		SchemaVersion:     worldmachine.AnonAggregateSchemaVersion,
		DayBucket:         day,
		MinK:              5,
		ReportsMerged:     1,
		TotalSettledCount: math.MaxInt64 - 2,
		DeskClasses: map[worldmachine.AnonDeskClass]AnonAggregateDeskClassTotals{
			worldmachine.AnonDeskClassNewsroom: {SettledCount: math.MaxInt64 - 2},
		},
	}
	body, _ := json.Marshal(seeded)
	if err := svc.ogStore().PutObject(t.Context(), objectgraph.Object{
		CanonicalID: cid,
		ObjectKind:  ogKindWMAnonAggregate,
		OwnerID:     wmAnonAggregateOwner,
		ContentHash: "sha256:seed",
		Body:        body,
		Metadata:    json.RawMessage(`{}`),
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("seed object: %v", err)
	}

	rep := worldmachine.AnonAggregateReport{
		SchemaVersion:     worldmachine.AnonAggregateSchemaVersion,
		DayBucket:         day,
		MinK:              5,
		TotalSettledCount: 5,
		DeskClasses: []worldmachine.AnonDeskClassBucket{{
			DeskClass:     worldmachine.AnonDeskClassNewsroom,
			SettledCount:  5,
			MeanBrier:     0.10,
			BaseRate:      0.50,
			BaseRateBrier: 0.25,
			SkillOverBase: 0.15,
		}},
	}
	if _, err := svc.RecordAnonAggregateAt(t.Context(), rep, now); err == nil {
		t.Fatal("RecordAnonAggregateAt succeeded on int64 overflow, want error")
	}
}
