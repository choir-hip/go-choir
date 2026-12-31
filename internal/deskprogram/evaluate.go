// Package deskprogram runs the release's Exact desk program on a typed paper surface.
package deskprogram

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/types"
	"os"
	"os/exec"
	"path/filepath"
)

//go:embed desk.contract
var source string

func Revision() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(source))) }

type Vote struct {
	Publication string  `json:"publication"`
	Revision    string  `json:"revision"`
	Beat        string  `json:"beat"`
	Rank        int     `json:"rank"`
	Prominence  float64 `json:"prominence"`
	Weight      float64 `json:"weight"`
	Allowed     bool    `json:"allowed"`
}

type Snapshot struct {
	Fingerprint string `json:"fingerprint"`
	Lead        string `json:"lead"`
	Until       int64  `json:"until"`
	Cutoff      int64  `json:"cutoff"`
	Clock       int64  `json:"clock"`
	Rows        []Vote `json:"rows"`
}

type Selection struct {
	Publication, Revision, Beat string
	Visible                     bool
	Score                       float64
	Origins                     []Vote
}

var errInvalid = errors.New("invalid Exact ranking result")

func (s Snapshot) Evaluate(ctx context.Context) ([]Selection, error) {
	bin := os.Getenv("CHOIR_RANK_BINARY")
	if !filepath.IsAbs(bin) {
		return nil, errors.New("missing absolute Exact evaluator path")
	}
	return evaluate(ctx, bin, s)
}

func evaluate(ctx context.Context, bin string, s Snapshot) ([]Selection, error) {
	if s.Rows == nil {
		s.Rows = []Vote{}
	}
	surface, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(surface) > 16<<20 {
		return nil, errors.New("Exact surface exceeds 16 MiB")
	}
	req, err := json.Marshal([2]string{source, string(surface)})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdin = bytes.NewReader(req)
	cmd.Env = []string{}
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return s.validate(data)
}

func (s Snapshot) validate(data []byte) ([]Selection, error) {
	var out struct {
		Digest                      string
		Observed                    *float64
		IDs, Versions, Beats, Slots []string
		Ranks, Scores               []*float64
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	n := len(out.IDs)
	if out.Digest != s.Fingerprint || s.Cutoff < 0 || s.Cutoff > 1<<53-1 || out.Observed == nil || *out.Observed != float64(s.Cutoff) || out.Beats == nil || len(out.Beats) != n || out.Slots == nil || len(out.Slots) != min(types.MaxNewsroomEditorialEntries, n) || out.IDs == nil || out.Versions == nil || out.Ranks == nil || out.Scores == nil || len(out.Versions) != n || len(out.Ranks) != n || len(out.Scores) != n {
		return nil, errInvalid
	}
	paths := map[string][]Vote{}
	for _, v := range s.Rows {
		if v.Publication == "" || v.Revision == "" || v.Beat == "" || v.Prominence > 1 || (v.Prominence < 0 && v.Prominence != -1) || v.Rank < 0 || v.Weight < 0 {
			return nil, errInvalid
		}
		paths[v.Publication] = append(paths[v.Publication], v)
	}
	result := make([]Selection, n)
	for i, id := range out.IDs {
		origins := paths[id]
		if len(origins) == 0 || out.Ranks[i] == nil || *out.Ranks[i] != float64(i+1) || out.Scores[i] == nil || *out.Scores[i] > 1 || *out.Scores[i] < 0 {
			return nil, errInvalid
		}
		found := false
		for _, v := range origins {
			found = found || v.Beat == out.Beats[i]
			if !v.Allowed || v.Revision != out.Versions[i] {
				return nil, errInvalid
			}
		}
		visible := i < len(out.Slots)
		if !found || visible && out.Slots[i] != id {
			return nil, errInvalid
		}
		result[i] = Selection{id, out.Versions[i], out.Beats[i], visible, *out.Scores[i], origins}
		delete(paths, id)
	}
	for _, votes := range paths {
		valid := true
		for _, v := range votes {
			valid = valid && v.Allowed && v.Revision == votes[0].Revision
		}
		if valid {
			return nil, errInvalid
		}
	}
	return result, nil
}
