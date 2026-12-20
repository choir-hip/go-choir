package agentcore

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/skillmacro"
)

// Failure list for GET/POST /api/skills and POST /api/skills/import, written before the handler:
//  K1 owner authentication: no host-sourced identity is 401 on all three routes; a GET is 405 on import and DELETE is 405 on /api/skills.
//  K2 GET lists repo skills (source repo, read-only) merged with owner macros under files /skills/macros/<slug>/SKILL.md (source owner) and a deterministic revision.
//  K3 POST saves/updates an owner macro atomically under the files custodian, returns the saved skill and a new revision; GET then lists it; skillmacro.Resolve round-trips it.
//  K4 POST validation: bad slug, name > 80 bytes, description > 200 bytes, body > 8 KB, bad target/args -> 400; secrets-shaped content -> 422, never echoing the secret.
//  K5 POST refuses a slug that conflicts with a repo skill with 409 and writes nothing.
//  K6 POST /api/skills/import accepts SKILL.md text (<= 32 KB) or a zip (<= 1 MB): valid saves; oversize -> 413; secrets -> 422; repo conflict -> 409.
//  K7 zip path traversal, absolute paths, symlinks and duplicate entries are refused (400) and nothing is written outside /skills/macros.
//  K8 atomic write: the saved file is the rendered SKILL.md and no temporary file remains in the macro folder.

func skillsRequest(t *testing.T, rt *Runtime, method, path string, body []byte, auth bool, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if auth {
		req.Header.Set("X-Authenticated-User", "owner-1")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h := NewAPIHandler(rt)
	if path == "/api/skills" {
		h.HandleSkills(rec, req)
	} else {
		h.HandleSkillsImport(rec, req)
	}
	return rec
}

func skillsRuntime(t *testing.T) (*Runtime, string, string) {
	t.Helper()
	rt, _ := testRuntime(t)
	filesRoot := t.TempDir()
	repoRoot := t.TempDir()
	t.Setenv("AUTOPUTER_FILES_ROOT", filesRoot)
	rt.cfg.SkillsRoot = repoRoot
	if err := os.MkdirAll(filepath.Join(repoRoot, "repo-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "repo-skill", "SKILL.md"), []byte("---\nname: Repo skill\ndescription: A read-only repo skill.\n---\nRepo body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return rt, filesRoot, repoRoot
}

func decodeSkills(t *testing.T, rec *httptest.ResponseRecorder) ([]skillmacro.Skill, string) {
	t.Helper()
	var out struct {
		Skills   []skillmacro.Skill `json:"skills"`
		Revision string             `json:"revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode skills: %v body=%s", err, rec.Body.String())
	}
	return out.Skills, out.Revision
}

func makeSkillZip(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSkillsAuthAndMethods(t *testing.T) {
	rt, _, _ := skillsRuntime(t)
	for _, tc := range []struct{ method, path string }{{"GET", "/api/skills"}, {"POST", "/api/skills"}, {"POST", "/api/skills/import"}} {
		rec := skillsRequest(t, rt, tc.method, tc.path, []byte(`{}`), false)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	if rec := skillsRequest(t, rt, http.MethodGet, "/api/skills/import", nil, true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET import = %d, want 405", rec.Code)
	}
	if rec := skillsRequest(t, rt, http.MethodDelete, "/api/skills", nil, true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE skills = %d, want 405", rec.Code)
	}
}

func TestSkillsListSaveUpdateAndResolveRoundTrip(t *testing.T) {
	rt, filesRoot, repoRoot := skillsRuntime(t)
	rec := skillsRequest(t, rt, http.MethodGet, "/api/skills", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
	}
	list, rev0 := decodeSkills(t, rec)
	if len(list) != 1 || list[0].Slug != "repo-skill" || list[0].Source != "repo" || rev0 == "" {
		t.Fatalf("initial list = %+v rev=%q", list, rev0)
	}
	body, _ := json.Marshal(map[string]any{
		"slug": "weekly-brief", "name": "Weekly brief", "description": "Summarise the week.",
		"target": "desk:autoradio", "args": "optional", "body": "Summarise the top stories.\n",
	})
	rec = skillsRequest(t, rt, http.MethodPost, "/api/skills", body, true)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Skill    skillmacro.Skill `json:"skill"`
		Revision string           `json:"revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode save: %v %s", err, rec.Body.String())
	}
	if saved.Skill.Slug != "weekly-brief" || saved.Skill.Source != "owner" || saved.Revision == rev0 {
		t.Fatalf("saved = %+v rev=%q rev0=%q", saved.Skill, saved.Revision, rev0)
	}
	// File is under the files root, atomically written, with no temp files left.
	dir := filepath.Join(filesRoot, "skills", "macros", "weekly-brief")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read macro dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "SKILL.md" {
		t.Fatalf("macro dir entries = %v, want only SKILL.md", entries)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil || !strings.Contains(string(raw), "name: Weekly brief") || !strings.Contains(string(raw), "Summarise the top stories.") {
		t.Fatalf("saved file = %q err=%v", raw, err)
	}
	// GET lists both and revision matches.
	rec = skillsRequest(t, rt, http.MethodGet, "/api/skills", nil, true)
	list, rev1 := decodeSkills(t, rec)
	if rev1 != saved.Revision {
		t.Fatalf("GET revision %q != saved %q", rev1, saved.Revision)
	}
	if len(list) != 2 || list[1].Slug != "weekly-brief" || list[1].Source != "owner" || list[1].Target != "desk:autoradio" || list[1].Args != "optional" {
		t.Fatalf("list after save = %+v", list)
	}
	// Update the same owner slug.
	body2, _ := json.Marshal(map[string]any{"slug": "weekly-brief", "name": "Weekly brief", "description": "Updated.", "body": "Updated body.\n"})
	if rec := skillsRequest(t, rt, http.MethodPost, "/api/skills", body2, true); rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if !strings.Contains(string(raw), "Updated body.") {
		t.Fatalf("update did not replace file: %q", raw)
	}
	// Resolve round-trip against the same files root and repo root.
	skill, args, err := skillmacro.Resolve(repoRoot, skillsFiles{root: filesRoot}, "weekly-brief", "topic: weather")
	if err != nil || skill.Name != "Weekly brief" || args != "topic: weather" || !strings.Contains(skill.Body, "Updated body.") {
		t.Fatalf("Resolve = %+v args=%q err=%v", skill, args, err)
	}
	// Repo skill resolves read-only.
	repoSkill, _, err := skillmacro.Resolve(repoRoot, skillsFiles{root: filesRoot}, "repo-skill", "")
	if err != nil || repoSkill.Source != "repo" {
		t.Fatalf("Resolve repo = %+v err=%v", repoSkill, err)
	}
}

func TestSkillsSaveValidationAndRepoConflict(t *testing.T) {
	rt, filesRoot, _ := skillsRuntime(t)
	post := func(m map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(m)
		return skillsRequest(t, rt, http.MethodPost, "/api/skills", b, true)
	}
	base := func() map[string]any {
		return map[string]any{"slug": "weekly-brief", "name": "Weekly brief", "description": "d", "body": "b\n"}
	}
	cases := map[string]struct {
		mutate func(map[string]any)
		want   int
	}{
		"bad slug":          {func(m map[string]any) { m["slug"] = "Bad Slug" }, http.StatusBadRequest},
		"long name":         {func(m map[string]any) { m["name"] = strings.Repeat("n", 81) }, http.StatusBadRequest},
		"long description":  {func(m map[string]any) { m["description"] = strings.Repeat("d", 201) }, http.StatusBadRequest},
		"long body":         {func(m map[string]any) { m["body"] = strings.Repeat("b", skillmacro.MaxBodyBytes+1) }, http.StatusRequestEntityTooLarge},
		"empty body":        {func(m map[string]any) { m["body"] = "  " }, http.StatusBadRequest},
		"bad target":        {func(m map[string]any) { m["target"] = "management" }, http.StatusBadRequest},
		"bad args":          {func(m map[string]any) { m["args"] = "sometimes" }, http.StatusBadRequest},
		"secret assignment": {func(m map[string]any) { m["body"] = "api_key=abcdefghijklmnop" }, http.StatusUnprocessableEntity},
		"secret key header": {func(m map[string]any) { m["body"] = "-----BEGIN RSA PRIVATE KEY-----" }, http.StatusUnprocessableEntity},
	}
	for name, tc := range cases {
		m := base()
		tc.mutate(m)
		rec := post(m)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.want, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "abcdefghijklmnop") {
			t.Errorf("%s: secret echoed: %s", name, rec.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "skills", "macros", "weekly-brief", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("invalid saves wrote a file")
	}
	// Repo slug conflict is 409 and writes nothing under owner macros.
	m := base()
	m["slug"] = "repo-skill"
	rec := post(m)
	if rec.Code != http.StatusConflict {
		t.Fatalf("repo conflict = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "skills", "macros", "repo-skill")); !os.IsNotExist(err) {
		t.Fatal("repo-conflict save wrote an owner file")
	}
	// Bad JSON / unknown field is 400.
	if rec := skillsRequest(t, rt, http.MethodPost, "/api/skills", []byte(`{"slug":"ok","name":"Ok","body":"b","extra":1}`), true); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
}

func TestSkillsImportTextZipAndTraversal(t *testing.T) {
	rt, filesRoot, _ := skillsRuntime(t)
	importJSON := func(m map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(m)
		return skillsRequest(t, rt, http.MethodPost, "/api/skills/import", b, true, "Content-Type", "application/json")
	}
	md := "---\nname: Imported skill\ndescription: Imported text.\n---\nImported body.\n"
	rec := importJSON(map[string]any{"text": md, "slug": "imported-skill"})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("import text = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "skills", "macros", "imported-skill", "SKILL.md")); err != nil {
		t.Fatalf("imported file missing: %v", err)
	}
	// Oversize text 413.
	rec = importJSON(map[string]any{"text": strings.Repeat("a", skillmacro.MaxImportTextBytes+1)})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize text = %d, want 413", rec.Code)
	}
	// Secret 422.
	rec = importJSON(map[string]any{"text": "---\nname: Secret\ndescription: d\n---\napi_key=abcdefghijklmnop\n", "slug": "secret-skill"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("secret import = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	// Repo conflict 409.
	rec = importJSON(map[string]any{"text": md, "slug": "repo-skill"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("repo conflict import = %d, want 409", rec.Code)
	}
	// Valid zip with a shared top folder.
	z := makeSkillZip(t, [][2]string{{"zipped/SKILL.md", "---\nname: Zipped\ndescription: Zip.\n---\nZip body.\n"}, {"zipped/ref.md", "ref"}})
	rec = importJSON(map[string]any{"zip_base64": base64.StdEncoding.EncodeToString(z), "slug": "zipped-skill"})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("import zip = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "skills", "macros", "zipped-skill", "SKILL.md")); err != nil {
		t.Fatalf("zipped file missing: %v", err)
	}
	// Oversize zip 413.
	big := make([]byte, skillmacro.MaxZipBytes+1)
	rec = importJSON(map[string]any{"zip_base64": base64.StdEncoding.EncodeToString(big)})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize zip = %d, want 413", rec.Code)
	}
	// Traversal zip refused and nothing written.
	evil := makeSkillZip(t, [][2]string{{"../evil/SKILL.md", md}})
	rec = importJSON(map[string]any{"zip_base64": base64.StdEncoding.EncodeToString(evil), "slug": "evil-skill"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal zip = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "evil")); !os.IsNotExist(err) {
		t.Fatal("traversal zip wrote outside skills/macros")
	}
	if _, err := os.Stat(filepath.Join(filesRoot, "skills", "macros", "evil-skill")); !os.IsNotExist(err) {
		t.Fatal("traversal zip wrote a macro")
	}
	// Absolute path zip refused.
	abs := makeSkillZip(t, [][2]string{{"/tmp/SKILL.md", md}})
	rec = importJSON(map[string]any{"zip_base64": base64.StdEncoding.EncodeToString(abs), "slug": "abs-skill"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("absolute zip = %d, want 400", rec.Code)
	}
	// Raw zip body with application/zip is accepted too.
	z2 := makeSkillZip(t, [][2]string{{"SKILL.md", "---\nname: Raw zip\ndescription: Raw.\n---\nRaw body.\n"}})
	rec = skillsRequest(t, rt, http.MethodPost, "/api/skills/import", z2, true, "Content-Type", "application/zip")
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("raw zip = %d %s", rec.Code, rec.Body.String())
	}
	// GET lists all four valid skills plus the repo skill.
	rec = skillsRequest(t, rt, http.MethodGet, "/api/skills", nil, true)
	list, _ := decodeSkills(t, rec)
	slugs := map[string]string{}
	for _, s := range list {
		slugs[s.Slug] = s.Source
	}
	for slug, source := range map[string]string{"repo-skill": "repo", "imported-skill": "owner", "zipped-skill": "owner", "raw-zip": "owner"} {
		if slugs[slug] != source {
			t.Errorf("list[%s] = %q, want %q (all=%v)", slug, slugs[slug], source, slugs)
		}
	}
}
