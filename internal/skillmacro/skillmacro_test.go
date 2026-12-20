package skillmacro

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The failure list for internal/skillmacro, written before the package:
//  S1 slug grammar: lowercase letter first, then [a-z0-9_-]{0,39}; 40 bytes max; rejects uppercase, spaces, slashes, empty, too long.
//  S2 size bounds: name 1..80 bytes, description <= 200 bytes, body <= 8 KB (non-empty), args <= 2000 bytes; target is empty or desk:<slug>; args is required|optional.
//  S3 secrets-shaped content is refused by the existing prompt-secret scan (api_key=..., private key header, provider tokens) without echoing the secret.
//  S4 Parse/Render round-trip: frontmatter name/description/target/args and body survive; optional fields default cleanly; extra frontmatter keys are ignored.
//  S5 List merges repo skills (read-only, source repo) and owner macros under skills/macros/<slug>/SKILL.md (source owner); invalid owner macros are skipped; a repo slug wins over an owner duplicate.
//  S6 Resolve finds a skill by slug and returns it with bounded args; unknown slug is not_found; overlong args refused.
//  S7 UnpackZip accepts a top-level SKILL.md or one shared top folder; refuses path traversal, absolute paths, backslashes, drive letters, symlinks, duplicates, missing SKILL.md, over-limit sizes and invalid archives.
//  S8 Save writes exactly skills/macros/<slug>/SKILL.md through Files (one atomic write of the rendered SKILL.md), and never executes anything.

type memFiles struct {
	dirs  map[string]bool
	files map[string][]byte
	writes []string
}

func newMemFiles() *memFiles { return &memFiles{dirs: map[string]bool{}, files: map[string][]byte{}} }

func (m *memFiles) ListDir(rel string) ([]string, error) {
	rel = strings.Trim(rel, "/")
	prefix := rel + "/"
	seen := map[string]bool{}
	for p := range m.files {
		if strings.HasPrefix(p, prefix) {
			rest := strings.TrimPrefix(p, prefix)
			if i := strings.IndexByte(rest, '/'); i > 0 {
				seen[rest[:i]] = true
			}
		}
	}
	for d := range m.dirs {
		if strings.HasPrefix(d, prefix) {
			rest := strings.TrimPrefix(d, prefix)
			if rest != "" && !strings.Contains(rest, "/") {
				seen[rest] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func (m *memFiles) ReadFile(rel string) ([]byte, error) {
	rel = strings.Trim(rel, "/")
	b, ok := m.files[rel]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (m *memFiles) WriteFile(rel string, data []byte) error {
	rel = strings.Trim(rel, "/")
	m.files[rel] = append([]byte(nil), data...)
	m.writes = append(m.writes, rel)
	return nil
}

func repoRootWith(t *testing.T, slug, raw string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, slug), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, slug, "SKILL.md"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func validSkill() Skill {
	return Skill{Slug: "weekly-brief", Name: "Weekly brief", Description: "Summarise the week.", Target: "desk:autoradio", Args: "optional", Body: "Summarise the top stories.\n", Source: "owner"}
}

func TestValidSlugAndNormalize(t *testing.T) {
	for _, ok := range []string{"a", "a1", "weekly-brief", "a_b-c", "x" + strings.Repeat("y", 39)} {
		if !ValidSlug(ok) {
			t.Errorf("ValidSlug(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", "A", "1a", "-a", "a b", "a/b", "a.b", "x" + strings.Repeat("y", 40), "å"} {
		if ValidSlug(bad) {
			t.Errorf("ValidSlug(%q) = true, want false", bad)
		}
	}
	if got := NormalizeSlug("Lease Summary!"); got != "lease-summary" {
		t.Fatalf("NormalizeSlug = %q, want lease-summary", got)
	}
	if got := NormalizeSlug("  Weekly Brief 2026  "); got != "weekly-brief-2026" {
		t.Fatalf("NormalizeSlug = %q", got)
	}
	if got := NormalizeSlug("1st thing"); !ValidSlug(got) {
		t.Fatalf("NormalizeSlug(%q) = %q, want valid slug", "1st thing", got)
	}
}

func TestValidateBoundsAndSecretScan(t *testing.T) {
	if err := Validate(Normalize(validSkill())); err != nil {
		t.Fatalf("valid skill refused: %v", err)
	}
	cases := map[string]func(*Skill){
		"bad slug":          func(s *Skill) { s.Slug = "Bad Slug" },
		"empty name":        func(s *Skill) { s.Name = "" },
		"long name":         func(s *Skill) { s.Name = strings.Repeat("n", 81) },
		"long description":  func(s *Skill) { s.Description = strings.Repeat("d", 201) },
		"long body":         func(s *Skill) { s.Body = strings.Repeat("b", MaxBodyBytes+1) },
		"empty body":        func(s *Skill) { s.Body = "   " },
		"bad target":        func(s *Skill) { s.Target = "management" },
		"bad target slug":   func(s *Skill) { s.Target = "desk:Bad Slug" },
		"bad args":          func(s *Skill) { s.Args = "sometimes" },
		"newline in name":   func(s *Skill) { s.Name = "Weekly\nBrief" },
	}
	for name, mutate := range cases {
		s := Normalize(validSkill())
		mutate(&s)
		err := Validate(s)
		if err == nil {
			t.Errorf("%s: Validate accepted, want error", name)
			continue
		}
		if name == "long body" && ErrKind(err) != KindTooLarge {
			t.Errorf("%s: kind = %q, want %q", name, ErrKind(err), KindTooLarge)
		}
	}
	for _, secret := range []string{
		"Use this api_key=abcdefghijklmnop when posting.",
		"-----BEGIN RSA PRIVATE KEY-----",
		"token ghp_abcdefghijklmnop1234",
	} {
		s := Normalize(validSkill())
		s.Body = secret
		err := Validate(s)
		if err == nil || ErrKind(err) != KindSecret {
			t.Fatalf("secret %q: err=%v kind=%q, want secret", secret, err, ErrKind(err))
		}
		if strings.Contains(err.Error(), "abcdefghijklmnop") || strings.Contains(err.Error(), "ghp_abcdefghijklmnop1234") {
			t.Fatalf("secret echoed in error: %v", err)
		}
	}
}

func TestParseRenderRoundTrip(t *testing.T) {
	raw := "---\nname: Weekly brief\ndescription: Summarise the week.\ntarget: desk:research\nargs: required\nlicense: MIT\n---\n\nSummarise the top stories.\n"
	s, err := Parse("weekly-brief", raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if s.Slug != "weekly-brief" || s.Name != "Weekly brief" || s.Description != "Summarise the week." || s.Target != "desk:research" || s.Args != "required" || !strings.Contains(s.Body, "Summarise the top stories.") {
		t.Fatalf("unexpected parse: %+v", s)
	}
	if s.Source != "owner" {
		t.Fatalf("source = %q", s.Source)
	}
	rendered := Render(s)
	s2, err := Parse("weekly-brief", rendered)
	if err != nil {
		t.Fatalf("Parse(render): %v", err)
	}
	if s2.Name != s.Name || s2.Description != s.Description || s2.Target != s.Target || s2.Args != s.Args || strings.TrimSpace(s2.Body) != strings.TrimSpace(s.Body) {
		t.Fatalf("round trip differs:\n%+v\n%+v", s, s2)
	}
	// No frontmatter: the default slug is the name and optional fields default cleanly.
	s3, err := Parse("plain-macro", "Do the thing.")
	if err != nil {
		t.Fatalf("Parse plain: %v", err)
	}
	if s3.Slug != "plain-macro" || s3.Name != "plain-macro" || s3.Args != "optional" || s3.Body != "Do the thing." {
		t.Fatalf("plain parse: %+v", s3)
	}
	// Empty default slug derives from the frontmatter name, normalised.
	s4, err := Parse("", "---\nname: Lease Summary\ndescription: Read a lease.\n---\nRead it.\n")
	if err != nil || s4.Slug != "lease-summary" {
		t.Fatalf("derived slug: %+v err=%v", s4, err)
	}
}

func TestListMergesRepoSkippedInvalidAndResolve(t *testing.T) {
	repo := repoRootWith(t, "repo-skill", "---\nname: Repo skill\ndescription: A repo skill.\n---\nRepo body.\n")
	files := newMemFiles()
	owner := Normalize(validSkill())
	if err := Save(files, owner); err != nil {
		t.Fatalf("Save: %v", err)
	}
	// Invalid owner macro is skipped by List.
	files.files["skills/macros/1bad/SKILL.md"] = []byte("---\nname: Bad\ndescription: x\n---\nBody\n")
	files.files["skills/macros/secret-macro/SKILL.md"] = []byte("---\nname: Secret\ndescription: x\n---\napi_key=abcdefghijklmnop\n")
	// Repo wins on a duplicate slug.
	dupRepo := repoRootWith(t, "weekly-brief", "---\nname: Repo weekly\ndescription: Repo wins.\n---\nRepo body.\n")
	// Merge both repo roots by copying repo-skill into dupRepo.
	raw, _ := os.ReadFile(filepath.Join(repo, "repo-skill", "SKILL.md"))
	if err := os.MkdirAll(filepath.Join(dupRepo, "repo-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dupRepo, "repo-skill", "SKILL.md"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := List(dupRepo, files)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	bySlug := map[string]Skill{}
	for _, s := range list {
		bySlug[s.Slug] = s
	}
	if len(list) != 2 {
		t.Fatalf("List = %+v, want 2 skills", list)
	}
	if bySlug["repo-skill"].Source != "repo" || bySlug["weekly-brief"].Source != "repo" || bySlug["weekly-brief"].Name != "Repo weekly" {
		t.Fatalf("repo merge wrong: %+v", bySlug)
	}
	if _, ok := bySlug["1bad"]; ok {
		t.Fatal("invalid owner macro listed")
	}
	if _, ok := bySlug["secret-macro"]; ok {
		t.Fatal("secret owner macro listed")
	}
	// Resolve repo and owner.
	s, args, err := Resolve(dupRepo, files, "repo-skill", "  now  ")
	if err != nil || s.Slug != "repo-skill" || args != "now" {
		t.Fatalf("Resolve repo: %+v args=%q err=%v", s, args, err)
	}
	if _, _, err := Resolve(dupRepo, files, "missing", ""); ErrKind(err) != KindNotFound {
		t.Fatalf("missing kind = %q, want not_found", ErrKind(err))
	}
	if _, _, err := Resolve(dupRepo, files, "repo-skill", strings.Repeat("a", MaxArgsBytes+1)); err == nil {
		t.Fatal("overlong args accepted")
	}
	// Owner-only resolve (no repo conflict).
	files2 := newMemFiles()
	if err := Save(files2, Normalize(validSkill())); err != nil {
		t.Fatal(err)
	}
	s, args, err = Resolve("", files2, "weekly-brief", "topic: weather")
	if err != nil || s.Source != "owner" || args != "topic: weather" {
		t.Fatalf("Resolve owner: %+v args=%q err=%v", s, args, err)
	}
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.symlink {
			h.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name    string
	body    string
	symlink bool
}

func TestUnpackZipSafetyAndBounds(t *testing.T) {
	md := "---\nname: Zipped\ndescription: From a zip.\n---\nZip body.\n"
	ok, err := UnpackZip(makeZip(t, []zipEntry{{name: "SKILL.md", body: md}}))
	if err != nil || string(ok) != md {
		t.Fatalf("top-level zip: %q err=%v", ok, err)
	}
	ok, err = UnpackZip(makeZip(t, []zipEntry{{name: "my-skill/SKILL.md", body: md}, {name: "my-skill/refs/a.md", body: "ref"}}))
	if err != nil || string(ok) != md {
		t.Fatalf("folder zip: %q err=%v", ok, err)
	}
	badCases := map[string][]zipEntry{
		"traversal":      {{name: "../evil/SKILL.md", body: md}},
		"nested escape":  {{name: "ok/../../evil/SKILL.md", body: md}},
		"absolute":       {{name: "/etc/SKILL.md", body: md}},
		"backslash":      {{name: "a\\b\\SKILL.md", body: md}},
		"drive":          {{name: "C:/skill/SKILL.md", body: md}},
		"dot segment":    {{name: "./SKILL.md", body: md}},
		"symlink":        {{name: "SKILL.md", body: md, symlink: true}},
		"duplicate":      {{name: "SKILL.md", body: md}, {name: "SKILL.md", body: md}},
		"missing md":     {{name: "my-skill/README.md", body: "x"}},
		"two top levels": {{name: "a/SKILL.md", body: md}, {name: "b/other.md", body: "x"}},
	}
	for name, entries := range badCases {
		if _, err := UnpackZip(makeZip(t, entries)); err == nil {
			t.Errorf("%s: UnpackZip accepted, want refusal", name)
		}
	}
	if _, err := UnpackZip([]byte("not a zip")); err == nil {
		t.Error("not a zip accepted")
	}
	if _, err := UnpackZip(makeZip(t, []zipEntry{{name: "SKILL.md", body: strings.Repeat("a", MaxImportTextBytes+1)}})); ErrKind(err) != KindTooLarge {
		t.Errorf("oversize SKILL.md kind = %q, want too_large", ErrKind(err))
	}
	big := make([]byte, MaxZipBytes+1)
	if _, err := UnpackZip(big); ErrKind(err) != KindTooLarge {
		t.Errorf("oversize zip kind = %q, want too_large", ErrKind(err))
	}
}

func TestSaveWritesOnlySkillMdAndNeverExecutes(t *testing.T) {
	files := newMemFiles()
	s := Normalize(validSkill())
	if err := Save(files, s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if len(files.writes) != 1 || files.writes[0] != "skills/macros/weekly-brief/SKILL.md" {
		t.Fatalf("writes = %v", files.writes)
	}
	if len(files.files) != 1 {
		t.Fatalf("files = %v", files.files)
	}
	got, err := Parse("weekly-brief", string(files.files["skills/macros/weekly-brief/SKILL.md"]))
	if err != nil || got.Name != s.Name || got.Description != s.Description || got.Target != s.Target {
		t.Fatalf("saved file parse: %+v err=%v", got, err)
	}
	if err := Save(files, Skill{Slug: "x", Name: "X", Body: "rm -rf /; echo $(whoami)", Args: "optional"}); err != nil {
		t.Fatalf("instructions with shell words should still be plain text: %v", err)
	}
	if files.files["skills/macros/x/SKILL.md"] == nil {
		t.Fatal("expected text saved, not executed")
	}
	// Save refuses an invalid skill and writes nothing.
	before := len(files.writes)
	if err := Save(files, Skill{Slug: "Bad Slug", Name: "X", Body: "x"}); err == nil {
		t.Fatal("invalid slug saved")
	}
	if len(files.writes) != before {
		t.Fatal("invalid skill wrote a file")
	}
}

func TestErrorKindsAndHasRepoSlug(t *testing.T) {
	root := repoRootWith(t, "repo-skill", "---\nname: Repo\ndescription: d\n---\nbody\n")
	if !HasRepoSlug(root, "repo-skill") || HasRepoSlug(root, "other") || HasRepoSlug("", "repo-skill") {
		t.Fatal("HasRepoSlug wrong")
	}
	err := &Error{Kind: KindConflict, Message: "conflict"}
	if !errors.As(err, new(*Error)) || ErrKind(err) != KindConflict {
		t.Fatal("Error kind lookup failed")
	}
}
