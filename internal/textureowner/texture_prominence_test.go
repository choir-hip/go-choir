package textureowner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestTextureRevisionColdProminence(t *testing.T) {
	rt, h := testAPISetup(t)
	now := time.Now().UTC()
	doc := types.Document{DocID: "story", OwnerID: "user-1", ComputerID: rt.TextureComputerID(), Title: "Story", CreatedAt: now, UpdatedAt: now}
	ctx := objectgraph.WithWriter(t.Context(), objectgraph.WriterTexture)
	if err := rt.Store().CreateDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{RevisionID: "rev", DocID: doc.DocID, OwnerID: doc.OwnerID, AuthorKind: types.AuthorUser, Content: "Story", CreatedAt: now}
	if err := rt.Store().CreateRevision(ctx, rev); err != nil {
		t.Fatal(err)
	}
	wm := rt.Store().WorldMachine(doc.OwnerID, doc.ComputerID)
	if _, err := worldmachine.RecordStoryProminenceForecasts(objectgraph.WithWriter(t.Context(), objectgraph.WriterKernel), wm, worldmachine.StoryProminenceInput{
		StoryDocID: doc.DocID, RevisionKey: rev.RevisionID, AuthorEntityID: worldmachine.NewsroomStoryEntityID(doc.DocID), CreatedAt: now, TopicalEntities: []string{"ent:grid"}, ValueProvenance: worldmachine.ProminenceValueDeclared,
		Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: .5}},
	}); err != nil {
		t.Fatal(err)
	}
	rt.Store().ResetWorldMachineSnapshotCacheForTests()
	req := textureRequest(t, http.MethodGet, textureRevisionsPathPrefix+rev.RevisionID, nil)
	w := httptest.NewRecorder()
	start := time.Now()
	h.HandleTextureRevision(w, req)
	var body struct {
		Prominence float64 `json:"prominence"`
	}
	if elapsed := time.Since(start); elapsed >= time.Second || w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Prominence != .5 {
		t.Fatalf("after %v: %d %s", elapsed, w.Code, w.Body.String())
	}
}
