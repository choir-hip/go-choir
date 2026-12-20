// Package v2lock is the lock of the choir.texture_doc.v2 vocabulary, in the style of internal/deskprotocol (owner, 2026-11-04: a locked, versioned protocol is
// enforced regardless of the rest of the architecture; design 2.3). The surface is extracted from the Go types and constants internal/texturedoc validates with
// (texturedoc.SpecV2), sealed with its own SHA-256, stored as internal/texturedoc/lock/<texturedoc.V2Version>.json, and classified by the desk protocol's rules when
// it changes: a field, enum value or block that leaves is major, a value added to a closed enum is major, a required field added is major (an older writer does
// not send it), an optional field or a raised bound is minor, a lowered bound is major. Locks are only ever added. cmd/texturedoc-lock writes them and checks
// history; the tests here run in `go test`. The package is apart from texturedoc because texturedoc is a guest floor package and must not import the desk protocol.
//
// Failure modes, written before the code:
//
//	L1  the surface changes and texturedoc.V2Version does not move
//	L2  V2Version moves by less than the change needs (a closed enum gaining a value is major)
//	L3  a lock is edited in place, renamed or deleted
//	L4  a broken extractor yields a small surface that matches a small lock (the floor)
//	L5  the extraction depends on the machine or on map order
//	L6  the vocabulary the validator uses and the vocabulary the lock records are two lists (the spec is the one list)
package v2lock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskprotocol"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// LockDir is where the locks live, relative to the repository root.
const LockDir = "internal/texturedoc/lock"

// SurfaceSchema is the schema id of a lock file.
const SurfaceSchema = "choir.texture-doc-surface/v1"

// MinNames is the floor that stops a broken extractor from producing a small surface that matches a small lock.
const MinNames = 60

// Surface extracts the surface from the vocabulary the validator checks against. It depends on nothing but the source: no path, no GOOS, no map order (the
// lock is canonical JSON with sorted keys).
func Surface() *deskprotocol.Surface {
	spec := texturedoc.SpecV2()
	s := &deskprotocol.Surface{
		Schema: SurfaceSchema, Version: texturedoc.V2Version,
		Names: map[string]deskprotocol.Name{}, Verbs: map[string]deskprotocol.Verb{}, Desks: map[string]deskprotocol.DeskRow{},
		Transitions: map[string][]string{}, Enforced: []string{},
	}
	for _, t := range spec.Structs {
		fields := map[string]deskprotocol.Field{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			parts := strings.Split(f.Tag.Get("json"), ",")
			fields[f.Name] = deskprotocol.Field{Type: f.Type.String(), JSON: parts[0], Optional: len(parts) > 1 && parts[1] == "omitempty"}
		}
		s.Names["texturedoc."+t.Name()] = deskprotocol.Name{Kind: "struct", Direction: deskprotocol.Both, Fields: fields}
	}
	for name, values := range spec.Enums {
		m := map[string]string{}
		for _, v := range values {
			m[v] = v
		}
		s.Names["texturedoc."+name] = deskprotocol.Name{Kind: "enum", Direction: deskprotocol.Both, Underlying: "string", Values: m}
	}
	for name, v := range spec.Quotas {
		s.Names["texturedoc."+name] = deskprotocol.Name{Kind: "const", Direction: deskprotocol.Both, Quota: true, Underlying: "number", Value: strconv.FormatFloat(v, 'g', -1, 64)}
	}
	for name, v := range spec.Rules {
		s.Names["texturedoc."+name] = deskprotocol.Name{Kind: "const", Direction: deskprotocol.Both, Underlying: "string", Value: v}
	}
	if err := s.Seal(); err != nil {
		panic(err) // a surface of strings and numbers always marshals
	}
	return s
}

// LoadLocks reads every lock in dir, sorted by version. Each must carry its own name as its version and a body that matches its hash.
func LoadLocks(dir string) ([]*deskprotocol.Surface, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []*deskprotocol.Surface
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var s deskprotocol.Surface
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if s.Schema != SurfaceSchema {
			return nil, fmt.Errorf("%s: schema %q, want %q", e.Name(), s.Schema, SurfaceSchema)
		}
		if _, err := deskprotocol.ParseVersion(s.Version); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if err := s.VerifySeal(); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if want := strings.TrimSuffix(e.Name(), ".json"); s.Version != want {
			return nil, fmt.Errorf("%s: the file is named for version %s but holds version %s", e.Name(), want, s.Version)
		}
		out = append(out, &s)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := deskprotocol.ParseVersion(out[i].Version)
		b, _ := deskprotocol.ParseVersion(out[j].Version)
		return deskprotocol.CompareVersions(a, b) < 0
	})
	return out, nil
}

// CheckLockSet verifies every lock is above the floor and every adjacent pair is stepped by at least the bump its change needs.
func CheckLockSet(locks []*deskprotocol.Surface) []string {
	var problems []string
	for i, l := range locks {
		if len(l.Names) < MinNames {
			problems = append(problems, fmt.Sprintf("lock %s is below the floor (%d names, want %d)", l.Version, len(l.Names), MinNames))
		}
		if i == 0 {
			continue
		}
		prev := locks[i-1]
		got, err := deskprotocol.Bump(prev.Version, l.Version)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if res := deskprotocol.Classify(prev, l); got < res.Level {
			problems = append(problems, fmt.Sprintf("%s -> %s is a %s bump but the change is %s:\n%s", prev.Version, l.Version, got, res.Level, deskprotocol.FormatChanges(res)))
		}
	}
	return problems
}
