package vmctl

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileReceipts keeps one journal-and-receipt file per computer on home:
// <dir>/<computer>.json. The placement row is the authority; this file holds
// what the receipt needs and is rebuilt from the world if lost.
type FileReceipts struct{ Dir string }

func (f FileReceipts) path(computerID string) (string, error) {
	if computerID == "" || filepath.Base(computerID) != computerID || computerID[0] == '.' {
		return "", fmt.Errorf("invalid computer id %q", computerID)
	}
	return filepath.Join(f.Dir, computerID+".json"), nil
}

func (f FileReceipts) Save(r MoveReceipt) error {
	p, err := f.path(r.ComputerID)
	if err != nil {
		return err
	}
	if r.MoveID != "" && (filepath.Base(r.MoveID) != r.MoveID || r.MoveID[0] == '.' || strings.ContainsAny(r.MoveID, `/\`)) {
		return fmt.Errorf("invalid move id %q", r.MoveID)
	}
	if err := os.MkdirAll(f.Dir, 0o750); err != nil {
		return err
	}
	if err := writeJSONAtomic(p, r); err != nil {
		return err
	}
	// The receipt of each move is also kept under its own id, so a second
	// move of the computer (there and back) does not overwrite the first.
	if r.MoveID != "" && (r.Outcome == "moved" || r.Outcome == "rolled_back" || r.Outcome == "stuck") {
		return writeJSONAtomic(filepath.Join(f.Dir, r.ComputerID+"."+r.MoveID+".json"), r)
	}
	return nil
}

func (f FileReceipts) Load(computerID string) (MoveReceipt, bool, error) {
	p, err := f.path(computerID)
	if err != nil {
		return MoveReceipt{}, false, err
	}
	var r MoveReceipt
	if err := readJSON(p, &r); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MoveReceipt{}, false, nil
		}
		return MoveReceipt{}, false, err
	}
	return r, true, nil
}

// List reads the latest receipt of every computer (the <computer>.json files,
// not the per-move archive <computer>.<move>.json).
func (f FileReceipts) List() ([]MoveReceipt, error) {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []MoveReceipt
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || strings.Count(name, ".") != 1 {
			continue
		}
		var rc MoveReceipt
		if err := readJSON(filepath.Join(f.Dir, name), &rc); err != nil {
			return nil, fmt.Errorf("receipt %s: %w", name, err)
		}
		out = append(out, rc)
	}
	return out, nil
}
