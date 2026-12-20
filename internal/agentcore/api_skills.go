package agentcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/ownerfiles"
	"github.com/yusefmosiah/go-choir/internal/skillmacro"
)

// GET/POST /api/skills and POST /api/skills/import (design 2026-12-20, 4.3).
// One authority for skills: internal/skillmacro merges the repo's
// RUNTIME_SKILLS_ROOT skills (read-only) with the owner's macros under the
// listener's computer files at /skills/macros/<slug>/SKILL.md. This handler
// only authenticates, bounds, maps refusals and writes through the files
// custodian (ownerfiles). It never executes a skill's text.

const (
	skillsMaxBody       = 64 << 10
	skillsImportMaxBody = skillmacro.MaxZipBytes + (skillmacro.MaxZipBytes*4)/3 + (64 << 10)
)

type skillsResponse struct {
	Skills   []skillmacro.Skill `json:"skills"`
	Revision string             `json:"revision"`
}

type skillSaveRequest struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Target      string `json:"target"`
	Args        string `json:"args"`
	Text        string `json:"text"`
	Content     string `json:"content"`
}

type skillImportRequest struct {
	Text       string `json:"text"`
	Zip        string `json:"zip"`
	ZipBase64  string `json:"zip_base64"`
	Slug       string `json:"slug"`
	Filename   string `json:"filename"`
}

type skillSaveResponse struct {
	Skill    skillmacro.Skill `json:"skill"`
	Revision string           `json:"revision"`
}

// skillsFiles adapts the computer's files root to skillmacro.Files. Reads and
// listings refuse symlinked parents; writes go through internal/ownerfiles so
// the replacement is atomic and holds the files snapshot lock.
type skillsFiles struct{ root string }

func cleanSkillsRel(rel string) (string, error) {
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "/")
	if rel == "" || strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("unsafe skills path")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("unsafe skills path")
		}
	}
	return rel, nil
}

func (f skillsFiles) abs(rel string) (string, string, error) {
	root := strings.TrimSpace(f.root)
	if root == "" {
		return "", "", fmt.Errorf("no files root")
	}
	clean, err := cleanSkillsRel(rel)
	if err != nil {
		return "", "", err
	}
	// No parent component may be a symlink: a link could carry a read or write
	// out of the files root (the Files handler's resolvePath rule).
	cur := root
	parts := strings.Split(clean, "/")
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("skills path crosses a symlink")
		}
	}
	return filepath.Join(root, filepath.FromSlash(clean)), clean, nil
}

func (f skillsFiles) ListDir(rel string) ([]string, error) {
	clean, err := cleanSkillsRel(rel)
	if err != nil {
		return nil, err
	}
	root := strings.TrimSpace(f.root)
	if root == "" {
		return nil, nil
	}
	// Check parent components for symlinks (same rule as abs, for a directory).
	cur := root
	parts := strings.Split(clean, "/")
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("skills path crosses a symlink")
		}
	}
	abs := filepath.Join(root, filepath.FromSlash(clean))
	info, err := os.Lstat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("skills path is not a plain directory")
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() == false {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

func (f skillsFiles) ReadFile(rel string) ([]byte, error) {
	abs, clean, err := f.abs(rel)
	if err != nil {
		return nil, err
	}
	if clean != skillmacro.MacrosDir+"/"+path.Base(path.Dir(clean))+"/SKILL.md" {
		return nil, fmt.Errorf("only macro SKILL.md files are readable")
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a plain file")
	}
	if info.Size() > skillmacro.MaxImportTextBytes {
		return nil, &skillmacro.Error{Kind: skillmacro.KindTooLarge, Message: "macro file is too large"}
	}
	return os.ReadFile(abs)
}

func (f skillsFiles) WriteFile(rel string, data []byte) error {
	abs, clean, err := f.abs(rel)
	if err != nil {
		return err
	}
	dirRel := path.Dir(clean)
	root := strings.TrimSpace(f.root)
	if root == "" {
		return fmt.Errorf("no files root")
	}
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		if err := ownerfiles.MkdirAll(root, 0o755); err != nil {
			return err
		}
	}
	if _, err := mkdirBeneath(root, dirRel); err != nil {
		return err
	}
	return ownerfiles.WriteFile(abs, data, 0o644)
}

func skillsRevision(skills []skillmacro.Skill) string {
	h := sha256.New()
	for _, s := range skills {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", s.Slug, s.Name, s.Description, s.Source, s.Target, s.Args)
		h.Write([]byte(s.Body))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func skillsErrorStatus(err error) int {
	switch skillmacro.ErrKind(err) {
	case skillmacro.KindTooLarge:
		return http.StatusRequestEntityTooLarge
	case skillmacro.KindSecret:
		return http.StatusUnprocessableEntity
	case skillmacro.KindConflict:
		return http.StatusConflict
	case skillmacro.KindNotFound:
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}

func skillsWriteError(w http.ResponseWriter, err error) {
	status := skillsErrorStatus(err)
	if skillmacro.ErrKind(err) == "" {
		status = http.StatusInternalServerError
	}
	writeAPIJSON(w, status, apiError{Error: err.Error()})
}

func (h *APIHandler) skillsFiles() skillsFiles {
	root := ""
	if h != nil && h.rt != nil {
		root = h.rt.filesRoot()
	}
	return skillsFiles{root: root}
}

func (h *APIHandler) skillsRepoRoot() string {
	if h == nil || h.rt == nil {
		return ""
	}
	return strings.TrimSpace(h.rt.cfg.SkillsRoot)
}

func (h *APIHandler) skillsList() ([]skillmacro.Skill, string, error) {
	list, err := skillmacro.List(h.skillsRepoRoot(), h.skillsFiles())
	if err != nil {
		return nil, "", err
	}
	return list, skillsRevision(list), nil
}

// HandleSkills serves GET /api/skills (list) and POST /api/skills (save or
// update one owner macro).
func (h *APIHandler) HandleSkills(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if _, err := authenticateUser(r); err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	if r.Method == http.MethodGet {
		list, rev, err := h.skillsList()
		if err != nil {
			skillsWriteError(w, err)
			return
		}
		if list == nil {
			list = []skillmacro.Skill{}
		}
		writeAPIJSON(w, http.StatusOK, skillsResponse{Skills: list, Revision: rev})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, skillsMaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("body exceeds %d bytes", skillsMaxBody)})
			return
		}
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "cannot read the body"})
		return
	}
	var req skillSaveRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("decode the request: %v", err)})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: trailing data"})
		return
	}
	var skill skillmacro.Skill
	rawText := strings.TrimSpace(req.Text)
	if rawText == "" {
		rawText = strings.TrimSpace(req.Content)
	}
	if rawText != "" {
		skill, err = skillmacro.Parse(req.Slug, rawText)
		if err != nil {
			skillsWriteError(w, err)
			return
		}
	} else {
		skill = skillmacro.Normalize(skillmacro.Skill{
			Slug: req.Slug, Name: req.Name, Description: req.Description, Body: req.Body,
			Target: req.Target, Args: req.Args, Source: "owner",
		})
		if err := skillmacro.Validate(skill); err != nil {
			skillsWriteError(w, err)
			return
		}
	}
	if skillmacro.HasRepoSlug(h.skillsRepoRoot(), skill.Slug) {
		writeAPIJSON(w, http.StatusConflict, apiError{Error: "a repo skill already uses this slug; choose another slug"})
		return
	}
	if err := skillmacro.Save(h.skillsFiles(), skill); err != nil {
		skillsWriteError(w, err)
		return
	}
	saved := skill
	saved.Source = "owner"
	_, rev, err := h.skillsList()
	if err != nil {
		skillsWriteError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, skillSaveResponse{Skill: saved, Revision: rev})
}

// HandleSkillsImport serves POST /api/skills/import: SKILL.md text or a small
// zip manifest (bounded 32 KB text / 1 MB zip, zero path traversal). Only
// SKILL.md is read; other zip files are validated and ignored, never run.
func (h *APIHandler) HandleSkillsImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if _, err := authenticateUser(r); err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, skillsImportMaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("body exceeds %d bytes", skillsImportMaxBody)})
			return
		}
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "cannot read the body"})
		return
	}

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	slug := strings.TrimSpace(r.URL.Query().Get("slug"))
	filename := strings.TrimSpace(r.URL.Query().Get("filename"))
	var text string
	if strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json") {
		if len(body) > skillmacro.MaxImportTextBytes {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("SKILL.md exceeds %d bytes", skillmacro.MaxImportTextBytes)})
			return
		}
		text = string(body)
	} else if strings.Contains(ct, "zip") || (len(body) >= 4 && bytes.HasPrefix(body, []byte("PK\x03\x04")) && !strings.Contains(ct, "json")) {
		if len(body) > skillmacro.MaxZipBytes {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("zip exceeds %d bytes", skillmacro.MaxZipBytes)})
			return
		}
		md, err := skillmacro.UnpackZip(body)
		if err != nil {
			skillsWriteError(w, err)
			return
		}
		text = string(md)
	} else {
		var req skillImportRequest
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("decode the request: %v", err)})
			return
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: trailing data"})
			return
		}
		slug = strings.TrimSpace(req.Slug)
		if slug == "" {
			slug = strings.TrimSpace(r.URL.Query().Get("slug"))
		}
		filename = strings.TrimSpace(req.Filename)
		if filename == "" {
			filename = strings.TrimSpace(r.URL.Query().Get("filename"))
		}
		switch {
		case strings.TrimSpace(req.Text) != "":
			if len(req.Text) > skillmacro.MaxImportTextBytes {
				writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("SKILL.md exceeds %d bytes", skillmacro.MaxImportTextBytes)})
				return
			}
			text = req.Text
		case strings.TrimSpace(req.ZipBase64) != "" || strings.TrimSpace(req.Zip) != "":
			enc := strings.TrimSpace(req.ZipBase64)
			if enc == "" {
				enc = strings.TrimSpace(req.Zip)
			}
			raw, err := base64.StdEncoding.DecodeString(enc)
			if err != nil {
				raw, err = base64.RawStdEncoding.DecodeString(enc)
			}
			if err != nil {
				raw, err = base64.URLEncoding.DecodeString(enc)
			}
			if err != nil {
				writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "zip_base64 is not valid base64"})
				return
			}
			if len(raw) > skillmacro.MaxZipBytes {
				writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("zip exceeds %d bytes", skillmacro.MaxZipBytes)})
				return
			}
			md, err := skillmacro.UnpackZip(raw)
			if err != nil {
				skillsWriteError(w, err)
				return
			}
			text = string(md)
		default:
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "give SKILL.md text or a zip"})
			return
		}
	}

	skill, err := skillmacro.Parse(slug, text)
	if err != nil && slug == "" && filename != "" {
		base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
		skill, err = skillmacro.Parse(skillmacro.NormalizeSlug(base), text)
	}
	if err != nil {
		skillsWriteError(w, err)
		return
	}
	if skillmacro.HasRepoSlug(h.skillsRepoRoot(), skill.Slug) {
		writeAPIJSON(w, http.StatusConflict, apiError{Error: "a repo skill already uses this slug; choose another slug"})
		return
	}
	if err := skillmacro.Save(h.skillsFiles(), skill); err != nil {
		skillsWriteError(w, err)
		return
	}
	_, rev, err := h.skillsList()
	if err != nil {
		skillsWriteError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, skillSaveResponse{Skill: skill, Revision: rev})
}
