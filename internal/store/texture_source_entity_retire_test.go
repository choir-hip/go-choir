package store

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

type entityReplayProjection struct {
	*Store
	invalidated bool
}

func (p *entityReplayProjection) FinalizeReplayBatch(ctx context.Context, computerID, digest string, receipt computerevent.Receipt, batch *computerevent.ProjectionBatch) error {
	if batch != nil && len(batch.Ops) == 1 && batch.Ops[0].Kind == computerevent.ProjectionOpTextureSourceEntityRetire {
		for _, family := range []string{objectgraph.KeySourceRefPin, objectgraph.KeyTextureRevisionDependency} {
			p.derivedKeys().Invalidate(family, "test: missing B3 backfill")
			if _, err := p.DB().Exec("DELETE FROM og_key_index WHERE key_name=?", family); err != nil {
				return err
			}
		}
		p.invalidated = true
	}
	return p.Store.FinalizeReplayBatch(ctx, computerID, digest, receipt, batch)
}

func TestTextureSourceEntityRetireReplay(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	start.InitialDocument.DocID = "isolated"
	rev, _ := textureRetireSeedRevisionScoped(t, s, start.OwnerID, start.ComputerID, "isolated", "r-a", caller.RunID, "A.", []texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")}, []string{"src-a"})
	validateTextureRetireDerivedKeys(t, s)
	if n, err := s.RetireTextureSourceSets(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("B2 %d %v", n, err)
	}
	before := textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil)
	if len(before.Refs) != 1 || len(before.Pinned) != 1 || len(before.Batch.SourceEntities) != 1 {
		t.Fatal("missing source graph before retirement")
	}
	var objID int64
	if err := s.ReadDB().QueryRow("SELECT obj_id FROM og_objects WHERE object_kind='choir.source_entity'").Scan(&objID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RetireTextureSourceEntities(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("B3 %d %v", n, err)
	}
	if _, n := sourceRowCount(t, s, start.OwnerID, start.ComputerID); n != 0 {
		t.Fatalf("%d entities", n)
	}
	var bodies int
	if err := s.ReadDB().QueryRow("SELECT COUNT(*) FROM og_bodies WHERE obj_id=?", objID).Scan(&bodies); err != nil || bodies != 0 {
		t.Fatalf("remaining bodies %d: %v", bodies, err)
	}
	requireSameJSON(t, "V2 answers", textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil), before)
	replay := openProjectStore(t)
	proj := &entityReplayProjection{Store: replay}
	if err := h.appender.ReconstructInto(ctx, proj); err != nil {
		t.Fatal(err)
	}
	if !proj.invalidated || !entityKeysReady(replay.derivedKeys()) {
		t.Fatal("B3-only replay did not restore dependency families")
	}
	a, b := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if a.ContentRoot != b.ContentRoot || a.SchemaHash != b.SchemaHash || !reflect.DeepEqual(a.Tables, b.Tables) || !reflect.DeepEqual(a.TableSchemas, b.TableSchemas) {
		t.Fatal("logical replay witness differs")
	}
}

func TestTextureSourceEntityRetireRechecks(t *testing.T) {
	for _, reason := range []string{"cross-doc", "legacy-pin", "malformed-ref", "tombstone-ref", "body-scope", "unknown-scope", "unmarked", "tombstone-unmarked", "missing-origin", "tombstone-origin", "owner", "malformed-entity"} {
		t.Run(reason, func(t *testing.T) {
			withRetireKnobs(t)
			ctx := context.Background()
			h, start, caller := newTextureRetireHarness(t)
			s := h.live
			owner, c := start.OwnerID, start.ComputerID
			a := projectedEntity("src-a", "https://example.com/a")
			rev, g := textureRetireSeedRevisionScoped(t, s, owner, c, "doc-a", "r-a", caller.RunID, "A.", []texturedoc.SourceEntity{a}, []string{"src-a"})
			validateTextureRetireDerivedKeys(t, s)
			if n, err := s.RetireTextureSourceSets(ctx, time.Now()); err != nil || n != 1 {
				t.Fatalf("B2 %d %v", n, err)
			}
			rec := g.SourceEntities[0]
			id, _ := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, owner, c, rec.CanonicalID+"\x00"+rec.VersionID)
			p := computerevent.TextureSourceEntityRetireProjection{OwnerID: owner, ComputerID: c, ProofVersion: 1, CanonicalIDs: []string{id}}
			body, _ := json.Marshal(p)
			switch reason {
			case "cross-doc", "legacy-pin", "malformed-ref", "tombstone-ref", "body-scope", "unknown-scope":
				rev.DocID = "doc-other"
				ref := g.SourceRefs[0]
				ref.DocID = rev.DocID
				var meta map[string]any
				if err := json.Unmarshal(ref.Metadata, &meta); err != nil {
					t.Fatal(err)
				}
				meta["doc_id"] = rev.DocID
				ref.Metadata, _ = json.Marshal(meta)
				ref.VersionID = ""
				ref.ContentHash = ""
				objs, _, err := s.lifecycleSourceGraphBatch(ctx, rev, TextureSourceGraphWriteSet{SourceRefs: []TextureSourceRefGraphRecord{ref}}, rev.CreatedAt)
				if err != nil {
					t.Fatal(err)
				}
				if reason == "legacy-pin" {
					ref.SourceEntityCanonicalID, _ = objectgraph.BuildCanonicalID(TextureSourceEntityObjectKind, owner, objectgraph.StableSuffixFromKey(rec.CanonicalID+"\x00"+rec.VersionID))
					meta["source_entity_canonical_id"] = ref.SourceEntityCanonicalID
					ref.Metadata, _ = json.Marshal(meta)
					ref, err = normalizeTextureSourceRefGraphRecord(ref, rev, rev.CreatedAt)
					if err != nil {
						t.Fatal(err)
					}
					key := ref.CanonicalID + "\x00" + ref.VersionID
					objs[0], err = lifecycleSourceGraphObject(TextureSourceRefObjectKind, owner, c, key, ref, map[string]any{
						"canonical_id": ref.CanonicalID, "version_id": ref.VersionID, "ref_version_key": key, "doc_id": ref.DocID, "texture_revision_id": ref.TextureRevisionID, "created_at": ref.CreatedAt.UTC().Format(time.RFC3339Nano)}, rev.CreatedAt)
					if err != nil {
						t.Fatal(err)
					}
				}
				if reason == "malformed-ref" {
					objs[0].Body = []byte("{}")
				}
				if reason == "tombstone-ref" {
					objs[0].Tombstone = true
				}
				if reason == "body-scope" || reason == "unknown-scope" {
					objs[0].ComputerID = ""
				}
				if reason == "unknown-scope" {
					objs[0].Body = []byte(`"undecodable"`)
				}
				if err := s.ogStore.PutObject(ctx, objs[0]); err != nil {
					t.Fatal(err)
				}
				if reason != "malformed-ref" && reason != "unknown-scope" {
					hit, err := entityBlocked(ctx, s.ReadDB(), objectgraph.KeySourceRefPin, dependencyKey(owner, c, "pin", ref.SourceEntityCanonicalID, ref.SourceEntityVersionID))
					if err != nil || !hit {
						t.Fatalf("missing indexed pin: %v", err)
					}
				}
			case "missing-origin", "tombstone-origin":
				origin := textureRetireRevisionObject(t, s, owner, c, rev.RevisionID)
				if reason == "missing-origin" {
					if _, err := s.DB().Exec("DELETE FROM og_objects WHERE canonical_id=?", origin.CanonicalID); err != nil {
						t.Fatal(err)
					}
				} else {
					origin.Tombstone = true
					if err := s.ogStore.PutObject(ctx, origin); err != nil {
						t.Fatal(err)
					}
				}
			case "unmarked", "tombstone-unmarked":
				textureRetireSeedRevisionScoped(t, s, owner, c, "doc-a", "r-b", caller.RunID, "B.", nil, nil)
				if reason == "tombstone-unmarked" {
					sibling := textureRetireRevisionObject(t, s, owner, c, "r-b")
					sibling.Tombstone = true
					if err := s.ogStore.PutObject(ctx, sibling); err != nil {
						t.Fatal(err)
					}
				}
			case "owner", "malformed-entity":
				field := "metadata='{}'"
				if reason == "owner" {
					field = "computer_id=''"
				}
				if _, err := s.DB().Exec("UPDATE og_objects SET "+field+" WHERE canonical_id=?", id); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceEntityRetire, Body: body}}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ogStore.GetObject(ctx, id); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTextureSourceEntityRetireCursor(t *testing.T) {
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	for _, id := range []string{"a", "b", "c"} {
		textureRetireSeedRevisionScoped(t, s, start.OwnerID, start.ComputerID, "doc", id, caller.RunID, "A.", []texturedoc.SourceEntity{projectedEntity(id, "https://example.com/"+id)}, []string{id})
	}
	validateTextureRetireDerivedKeys(t, s)
	ctx := context.Background()
	if _, _, err := s.retireEntityPage(ctx, 1); err != nil {
		t.Fatal(err)
	}
	path := s.path
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err := fresh.BindProjectionTape(start.ComputerID, h.appender); err != nil {
		t.Fatal(err)
	}
	validateTextureRetireDerivedKeys(t, fresh)
	first, err := fresh.entityCursor()
	if err != nil || first == "" {
		t.Fatalf("cursor %q %v", first, err)
	}
	if _, _, err := fresh.retireEntityPage(ctx, 1); err != nil {
		t.Fatal(err)
	}
	second, err := fresh.entityCursor()
	if err != nil || second <= first {
		t.Fatalf("no progress %q %q %v", first, second, err)
	}
	if _, err := fresh.ogStore.GetObject(ctx, first); err != nil {
		t.Fatal(err)
	}
}

func TestTextureSourceEntityRetirePlans(t *testing.T) {
	h, start, caller := newTextureRetireHarness(t)
	db := h.live.DB()
	for _, analyzed := range []bool{false, true} {
		if analyzed {
			textureRetireSeedRevisionScoped(t, h.live, start.OwnerID, start.ComputerID, "doc", "r-plan", caller.RunID, "A.", []texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")}, []string{"src-a"})
			validateTextureRetireDerivedKeys(t, h.live)
			if _, err := db.Exec("ANALYZE"); err != nil {
				t.Fatal(err)
			}
		}
		nullPlan := dbxplan.Plan(t, db, entityNullSQL, objectgraph.KeySourceRefPin)
		if !strings.Contains(nullPlan, "idx_og_key_index_lookup") || !strings.Contains(nullPlan, "key_name=? AND key_value=?") {
			t.Fatal(nullPlan)
		}
		origin := dbxplan.Plan(t, db, entityOriginSQL, "v2", objectgraph.KeyTextureRevisionDependency, "origin")
		if strings.Count(origin, "SEARCH ") != 2 || strings.Contains(origin, "SCAN ") {
			t.Fatal(origin)
		}
		for _, plan := range []string{
			dbxplan.Plan(t, db, entityPageSQL, "", 256),
			nullPlan, origin,
			dbxplan.Plan(t, db, entityDependencySQL, objectgraph.KeySourceRefPin, "pin"),
		} {
			if !strings.Contains(plan, "SEARCH") || strings.Contains(plan, "SCAN og_") || strings.Contains(plan, "TEMP B-TREE") {
				t.Fatal(plan)
			}
		}
	}
}

func TestTextureSourceEntityRetireHeaderRepair(t *testing.T) {
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	textureRetireSeedRevisionScoped(t, s, start.OwnerID, start.ComputerID, "doc", "r", caller.RunID, "A.", []texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")}, []string{"src-a"})
	validateTextureRetireDerivedKeys(t, s)
	for _, family := range []string{objectgraph.KeySourceRefPin, objectgraph.KeyTextureRevisionDependency} {
		var id, hash, key string
		if err := s.DB().QueryRow("SELECT canonical_id,content_hash,key_value FROM og_key_index WHERE key_name=? AND key_value IS NOT NULL LIMIT 1", family).Scan(&id, &hash, &key); err != nil {
			t.Fatal(err)
		}
		for _, change := range []string{"tombstone=1", "tombstone=0", "computer_id='other'"} {
			s.derivedKeys().Invalidate(family, "test: header-only change")
			if _, err := s.DB().Exec("UPDATE og_objects SET "+change+" WHERE canonical_id=?", id); err != nil {
				t.Fatal(err)
			}
			if err := s.ValidateDerivedKeys(context.Background(), objectgraph.DerivedKeyValidation{OnlyNeeded: true, PageSize: 1}); err != nil {
				t.Fatal(err)
			}
			var got, value string
			if err := s.DB().QueryRow("SELECT content_hash,key_value FROM og_key_index WHERE canonical_id=? AND key_name=?", id, family).Scan(&got, &value); err != nil {
				t.Fatal(err)
			}
			wantKey := key
			if change == "computer_id='other'" {
				wantKey = dependencyKey(start.OwnerID, "other", "unsafe")
				if family == objectgraph.KeySourceRefPin {
					wantKey = dependencyKey(start.OwnerID, "", "unsafe")
				}
			}
			if got == hash || value != wantKey {
				t.Fatalf("%s stale after %s", family, change)
			}
			hash = got
		}
	}
}
