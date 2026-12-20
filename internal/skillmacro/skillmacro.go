// Package skillmacro is the one authority for slash skill macros (design
// 2026-12-20, section 4.3): repo skills from RUNTIME_SKILLS_ROOT are read-only
// entries (source "repo"), and the owner's macros are the same SKILL.md format
// under the listener's computer files at /skills/macros/<slug>/SKILL.md
// (source "owner"). Nothing here executes code; a macro is plain text that the
// server resolves at turn time and fences as instructions.
package skillmacro

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

const (
	MaxSlugBytes        = 40
	MaxNameBytes        = 80
	MaxDescriptionBytes = 200
	MaxBodyBytes        = 8 << 10
	MaxArgsBytes        = 2000
	MaxImportTextBytes  = 32 << 10
	MaxZipBytes         = 1 << 20
	MaxZipFiles         = 200

	// MacrosDir is the slash-separated path under the computer files root.
	MacrosDir = "skills/macros"
)

// Error kinds let the HTTP handler map a refusal to its status.
const (
	KindInvalid  = "invalid"
	KindSecret   = "secret"
	KindTooLarge = "too_large"
	KindNotFound = "not_found"
	KindConflict = "conflict"
)

// Error is a validation refusal with a kind and a message that never echoes a
// secret value.
type Error struct {
	Kind    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(kind, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

// ErrKind returns the Error kind, or "" for a non-skillmacro error.
func ErrKind(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

var slugRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// Skill is one macro. Body is the prompt text and is never in JSON list output.
type Skill struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Target      string `json:"target"`
	Args        string `json:"args"`
	Body        string `json:"-"`
}

// Files is the computer files surface this package reads and writes. Paths are
// slash-separated relative paths without a leading slash (for example
// "skills/macros/weekly-brief/SKILL.md"). The agentcore implementation writes
// through internal/ownerfiles atomically.
type Files interface {
	ListDir(rel string) ([]string, error)
	ReadFile(rel string) ([]byte, error)
	WriteFile(rel string, data []byte) error
}

// ValidSlug reports whether s is a valid macro slug: lowercase letter first,
// then 0..39 of [a-z0-9_-].
func ValidSlug(s string) bool { return slugRE.MatchString(s) }

// NormalizeSlug turns a human name into a valid slug (Scripta workflowName
// shape): lowercase ASCII letters/digits, separators collapsed to '-', trimmed
// to 40 bytes, and prefixed with "s" when it does not start with a letter.
func NormalizeSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if (r == '-' || r == '_') && b.Len() > 0 && !lastDash {
			b.WriteByte('-')
			lastDash = true
		} else if r != '-' && r != '_' && !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return ""
	}
	if out[0] < 'a' || out[0] > 'z' {
		out = "s" + out
	}
	if len(out) > MaxSlugBytes {
		out = strings.TrimRight(out[:MaxSlugBytes], "-")
	}
	if !ValidSlug(out) {
		return ""
	}
	return out
}

// Normalize trims fields, defaults Source to owner and Args to optional, and
// trims the body. It does not validate.
func Normalize(s Skill) Skill {
	s.Slug = strings.TrimSpace(s.Slug)
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	s.Target = strings.TrimSpace(s.Target)
	s.Args = strings.TrimSpace(s.Args)
	s.Body = strings.TrimSpace(s.Body)
	if s.Source == "" {
		s.Source = "owner"
	}
	if s.Args == "" {
		s.Args = "optional"
	}
	return s
}

func hasControl(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func clipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

func validateShape(s Skill, scanSecrets bool) error {
	if !ValidSlug(s.Slug) {
		return errf(KindInvalid, "slug must be 1 to 40 characters: a lowercase letter then a-z, 0-9, _ or -")
	}
	if n := len(s.Name); n < 1 || n > MaxNameBytes {
		return errf(KindInvalid, "name must be 1 to %d bytes", MaxNameBytes)
	}
	if hasControl(s.Name) {
		return errf(KindInvalid, "name must be one line")
	}
	if len(s.Description) > MaxDescriptionBytes {
		return errf(KindInvalid, "description must be at most %d bytes", MaxDescriptionBytes)
	}
	if hasControl(s.Description) {
		return errf(KindInvalid, "description must be one line")
	}
	if s.Target != "" {
		if !strings.HasPrefix(s.Target, "desk:") || !ValidSlug(strings.TrimPrefix(s.Target, "desk:")) {
			return errf(KindInvalid, "target must be empty or desk:<slug>")
		}
	}
	if s.Args != "required" && s.Args != "optional" {
		return errf(KindInvalid, "args must be required or optional")
	}
	if s.Body == "" {
		return errf(KindInvalid, "body must not be empty")
	}
	if len(s.Body) > MaxBodyBytes {
		return errf(KindTooLarge, "body must be at most %d bytes", MaxBodyBytes)
	}
	if scanSecrets {
		payload := s.Name + "\n" + s.Description + "\n" + s.Body
		if kinds := computerevent.DetectRefusalSecrets([]byte(payload)); len(kinds) > 0 {
			return errf(KindSecret, "skill content looks like a secret (%s)", strings.Join(kinds, ", "))
		}
	}
	return nil
}

// Validate checks an owner macro's shape, bounds and secret-shaped content.
func Validate(s Skill) error { return validateShape(Normalize(s), true) }

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func parseRaw(defaultSlug, raw string) (Skill, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if len(raw) > MaxImportTextBytes {
		return Skill{}, errf(KindTooLarge, "SKILL.md must be at most %d bytes", MaxImportTextBytes)
	}
	fields := map[string]string{}
	body := raw
	if strings.HasPrefix(raw, "---\n") {
		rest := raw[len("---\n"):]
		if idx := strings.Index(rest, "\n---"); idx >= 0 {
			front := rest[:idx]
			after := rest[idx+len("\n---"):]
			// Only a closing fence line ends the frontmatter.
			if nl := strings.IndexByte(after, '\n'); nl >= 0 {
				if strings.TrimSpace(after[:nl]) != "" {
					// Not a clean fence; treat the whole text as the body.
				} else {
					body = after[nl+1:]
					for _, line := range strings.Split(front, "\n") {
						key, value, ok := strings.Cut(line, ":")
						if !ok {
							continue
						}
						fields[strings.TrimSpace(key)] = unquote(value)
					}
				}
			} else {
				// File ends with the closing fence (empty body).
				body = ""
				for _, line := range strings.Split(front, "\n") {
					key, value, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					fields[strings.TrimSpace(key)] = unquote(value)
				}
			}
		}
	}
	slug := strings.TrimSpace(defaultSlug)
	if slug == "" {
		slug = NormalizeSlug(fields["name"])
	}
	name := strings.TrimSpace(fields["name"])
	if name == "" {
		name = slug
	}
	s := Normalize(Skill{
		Slug:        slug,
		Name:        name,
		Description: fields["description"],
		Target:      fields["target"],
		Args:        fields["args"],
		Body:        body,
		Source:      "owner",
	})
	if s.Slug == "" {
		return Skill{}, errf(KindInvalid, "a skill needs a valid slug")
	}
	return s, nil
}

// Parse parses SKILL.md text (frontmatter name, description, optional target,
// args, body) and validates it as an owner macro, including the secret scan.
func Parse(defaultSlug, raw string) (Skill, error) {
	if kinds := computerevent.DetectRefusalSecrets([]byte(raw)); len(kinds) > 0 {
		return Skill{}, errf(KindSecret, "skill content looks like a secret (%s)", strings.Join(kinds, ", "))
	}
	s, err := parseRaw(defaultSlug, raw)
	if err != nil {
		return Skill{}, err
	}
	s.Source = "owner"
	if err := validateShape(s, true); err != nil {
		return Skill{}, err
	}
	return s, nil
}

// Render writes a SKILL.md with the standard frontmatter and the body.
func Render(s Skill) string {
	s = Normalize(s)
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", s.Name)
	fmt.Fprintf(&b, "description: %s\n", s.Description)
	if s.Target != "" {
		fmt.Fprintf(&b, "target: %s\n", s.Target)
	}
	fmt.Fprintf(&b, "args: %s\n", s.Args)
	b.WriteString("---\n\n")
	b.WriteString(s.Body)
	b.WriteString("\n")
	return b.String()
}

// ListRepo reads the read-only repo skills under root. Existing repo skills
// may be longer than an owner macro; their description and body are clipped to
// the macro bounds for listing and resolution. Invalid slugs are skipped.
func ListRepo(root string) ([]Skill, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Skill
	for _, e := range entries {
		name := e.Name()
		if !ValidSlug(name) || e.IsDir() == false {
			continue
		}
		if info, err := os.Lstat(filepath.Join(root, name)); err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name, "SKILL.md"))
		if err != nil {
			continue
		}
		s, err := parseRaw(name, string(data))
		if err != nil {
			continue
		}
		s.Slug = name
		s.Source = "repo"
		s.Name = clipUTF8(s.Name, MaxNameBytes)
		s.Description = clipUTF8(s.Description, MaxDescriptionBytes)
		s.Body = clipUTF8(s.Body, MaxBodyBytes)
		if err := validateShape(s, false); err != nil {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// ListOwner reads the owner's macros under /skills/macros/<slug>/SKILL.md
// through the computer files custodian. Invalid owner macros are skipped.
func ListOwner(files Files) ([]Skill, error) {
	if files == nil {
		return nil, nil
	}
	names, err := files.ListDir(MacrosDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Skill
	for _, name := range names {
		if !ValidSlug(name) {
			continue
		}
		data, err := files.ReadFile(MacrosDir + "/" + name + "/SKILL.md")
		if err != nil {
			continue
		}
		s, err := Parse(name, string(data))
		if err != nil {
			continue
		}
		s.Source = "owner"
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// List merges repo skills (read-only) and owner macros, sorted by slug. A repo
// slug wins over an owner macro with the same slug.
func List(repoRoot string, files Files) ([]Skill, error) {
	repo, err := ListRepo(repoRoot)
	if err != nil {
		return nil, err
	}
	owner, err := ListOwner(files)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(repo))
	out := make([]Skill, 0, len(repo)+len(owner))
	for _, s := range repo {
		if seen[s.Slug] {
			continue
		}
		seen[s.Slug] = true
		out = append(out, s)
	}
	for _, s := range owner {
		if seen[s.Slug] {
			continue
		}
		seen[s.Slug] = true
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// HasRepoSlug reports whether a repo skill with slug exists under root.
func HasRepoSlug(root, slug string) bool {
	root = strings.TrimSpace(root)
	if root == "" || !ValidSlug(slug) {
		return false
	}
	info, err := os.Stat(filepath.Join(root, slug, "SKILL.md"))
	return err == nil && info.Mode().IsRegular()
}

// Resolve finds a skill by slug and returns it with bounded args (trimmed, at
// most MaxArgsBytes).
func Resolve(repoRoot string, files Files, slug, args string) (Skill, string, error) {
	if !ValidSlug(slug) {
		return Skill{}, "", errf(KindInvalid, "slug must be 1 to 40 characters: a lowercase letter then a-z, 0-9, _ or -")
	}
	args = strings.TrimSpace(args)
	if len(args) > MaxArgsBytes {
		return Skill{}, "", errf(KindTooLarge, "args must be at most %d bytes", MaxArgsBytes)
	}
	list, err := List(repoRoot, files)
	if err != nil {
		return Skill{}, "", err
	}
	for _, s := range list {
		if s.Slug == slug {
			return s, args, nil
		}
	}
	return Skill{}, "", errf(KindNotFound, "no skill with that slug")
}

// Save validates and atomically writes the owner macro to
// skills/macros/<slug>/SKILL.md through Files. It never executes anything.
func Save(files Files, s Skill) error {
	if files == nil {
		return errf(KindInvalid, "no files store")
	}
	s = Normalize(s)
	s.Source = "owner"
	if err := validateShape(s, true); err != nil {
		return err
	}
	return files.WriteFile(MacrosDir+"/"+s.Slug+"/SKILL.md", []byte(Render(s)))
}

// SaveText parses and saves one SKILL.md as an owner macro.
func SaveText(files Files, slug, raw string) (Skill, error) {
	s, err := Parse(slug, raw)
	if err != nil {
		return Skill{}, err
	}
	if err := Save(files, s); err != nil {
		return Skill{}, err
	}
	return s, nil
}

func safeZipName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
		return errf(KindInvalid, "unsafe path in zip")
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) {
		return errf(KindInvalid, "unsafe path in zip")
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return errf(KindInvalid, "unsafe path in zip")
		}
	}
	return nil
}

// UnpackZip returns the SKILL.md text from a small skill zip, refusing path
// traversal, absolute paths, backslashes, drive letters, symlinks, duplicate
// entries, missing SKILL.md and entries over the zip/text bounds.
func UnpackZip(data []byte) ([]byte, error) {
	if len(data) > MaxZipBytes {
		return nil, errf(KindTooLarge, "zip must be at most %d bytes", MaxZipBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errf(KindInvalid, "not a zip archive")
	}
	type entry struct {
		name string
		file *zip.File
	}
	var entries []entry
	seen := map[string]bool{}
	var total uint64
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") || f.FileInfo().IsDir() {
			// A directory entry is never extracted, but a traversal in its name
			// still marks the archive unsafe.
			dirName := strings.TrimSuffix(name, "/")
			if dirName != "" {
				if err := safeZipName(dirName); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := safeZipName(name); err != nil {
			return nil, err
		}
		if strings.HasPrefix(name, "__MACOSX/") || strings.Contains(name, "/.DS_Store") || name == ".DS_Store" {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, errf(KindInvalid, "zip contains a symbolic link")
		}
		if seen[name] {
			return nil, errf(KindInvalid, "zip has a duplicate entry")
		}
		seen[name] = true
		if f.UncompressedSize64 > MaxZipBytes {
			return nil, errf(KindTooLarge, "zip entry is too large")
		}
		total += f.UncompressedSize64
		if total > MaxZipBytes {
			return nil, errf(KindTooLarge, "zip contents are too large")
		}
		entries = append(entries, entry{name: name, file: f})
		if len(entries) > MaxZipFiles {
			return nil, errf(KindTooLarge, "zip has too many files")
		}
	}
	target := ""
	if seen["SKILL.md"] {
		target = "SKILL.md"
	} else {
		// A folder zipped from outside ("my-skill/SKILL.md") is the same skill
		// when every entry is under that one top folder.
		top := ""
		for _, e := range entries {
			head, _, ok := strings.Cut(e.name, "/")
			if !ok {
				top = ""
				break
			}
			if top == "" {
				top = head
			} else if top != head {
				top = ""
				break
			}
		}
		if top != "" && seen[top+"/SKILL.md"] {
			target = top + "/SKILL.md"
		}
	}
	if target == "" {
		return nil, errf(KindInvalid, "a skill zip needs a SKILL.md at its top")
	}
	for _, e := range entries {
		if e.name != target {
			continue
		}
		rc, err := e.file.Open()
		if err != nil {
			return nil, errf(KindInvalid, "zip archive is damaged")
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, MaxImportTextBytes+1))
		if err != nil {
			return nil, errf(KindInvalid, "zip archive is damaged")
		}
		if len(b) > MaxImportTextBytes {
			return nil, errf(KindTooLarge, "SKILL.md must be at most %d bytes", MaxImportTextBytes)
		}
		return b, nil
	}
	return nil, errf(KindInvalid, "a skill zip needs a SKILL.md at its top")
}
