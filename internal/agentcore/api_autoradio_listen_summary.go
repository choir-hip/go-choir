package agentcore

// Deterministic per-listener listen-vs-skip summary derived solely from the
// listener's own settled Autoradio forecasts and settling run-sheet ops
// (docs/learning-engine.md rule 2: transparent, empirical counts with no
// hidden dossier and no invented nudges). Shown both on GET
// /api/autoradio/learning (to the listener) and in the volatile fenced block
// of POST /api/autoradio/programme (to the DJ).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	listenSummaryMaxClaims   = 200
	listenSummaryMaxShows    = 12
	listenSummaryMaxExamples = 8
)

type kindListenStats struct {
	Kind  string `json:"kind"`
	Heard int    `json:"heard"`
	Total int    `json:"total"`
}

type clipBandListenStats struct {
	Band              string   `json:"band"`
	Label             string   `json:"label"`
	Heard             int      `json:"heard"`
	Total             int      `json:"total"`
	Kept              int      `json:"kept,omitempty"`
	MeanSecondsHeard  *float64 `json:"mean_seconds_heard,omitempty"`
	MeanFractionHeard *float64 `json:"mean_fraction_heard,omitempty"`
}

type showListenStats struct {
	Show  string `json:"show"`
	Heard int    `json:"heard"`
	Total int    `json:"total"`
	Kept  int    `json:"kept,omitempty"`
}

type listenExample struct {
	Kind          string   `json:"kind"`
	Title         string   `json:"title"`
	Show          string   `json:"show,omitempty"`
	ClipSeconds   float64  `json:"clip_seconds,omitempty"`
	SecondsHeard  *float64 `json:"seconds_heard,omitempty"`
	FractionHeard *float64 `json:"fraction_heard,omitempty"`
	KeepEnd       bool     `json:"keep_end,omitempty"`
}

type listenSummary struct {
	TotalSettled   int                   `json:"total_settled"`
	TotalHeard     int                   `json:"total_heard"`
	ByKind         []kindListenStats     `json:"by_kind"`
	ByClipBand     []clipBandListenStats `json:"by_clip_band"`
	ByShow         []showListenStats     `json:"by_show"`
	RecentFinished []listenExample       `json:"recent_finished"`
	RecentSkipped  []listenExample       `json:"recent_skipped"`
}

func clipBandLabel(band string) string {
	switch band {
	case "short":
		return "<60s"
	case "medium":
		return "60-120s"
	case "long":
		return "120s+"
	default:
		return band
	}
}

type opPlaybackInfo struct {
	SecondsHeard    *float64
	PositionSeconds *float64
	KeepEnd         bool
}

func readOpPlaybackInfo(ctx context.Context, led autoradioLedger, ownerID, computer, opID string) opPlaybackInfo {
	if opID == "" {
		return opPlaybackInfo{}
	}
	rec, err := led.GetCommitmentRecord(ctx, ownerID, computer, sheetOpRecordPrefix+opID)
	if err != nil || rec == nil || rec.Directive == nil {
		return opPlaybackInfo{}
	}
	var b sheetOpBody
	if json.Unmarshal([]byte(rec.Directive.Body), &b) != nil {
		return opPlaybackInfo{}
	}
	var info opPlaybackInfo
	if b.Op.Ended != nil {
		info.KeepEnd = b.Op.Ended.KeepEnd
		if b.Op.Ended.SecondsHeard != nil {
			v := *b.Op.Ended.SecondsHeard
			info.SecondsHeard = &v
		}
	}
	if b.Op.PositionSeconds != nil {
		v := *b.Op.PositionSeconds
		info.PositionSeconds = &v
	}
	return info
}

func settlingOpID(g calibration.SettlementView) string {
	for _, ev := range g.Evidence {
		if id, ok := strings.CutPrefix(ev, "air:"); ok {
			return id
		}
	}
	return ""
}

// buildListenSummary computes a deterministic per-listener listen-vs-skip
// summary from settled Autoradio claims (newest first).
func buildListenSummary(ctx context.Context, led autoradioLedger, ownerID, computer string, claims []calibration.ClaimView, segCache map[string]types.CommitmentRecord) listenSummary {
	out := listenSummary{
		ByKind:         []kindListenStats{},
		ByClipBand:     []clipBandListenStats{},
		ByShow:         []showListenStats{},
		RecentFinished: []listenExample{},
		RecentSkipped:  []listenExample{},
	}
	if len(claims) == 0 {
		return out
	}

	type kindAcc struct{ heard, total int }
	type bandAcc struct {
		heard, total, kept int
		secSum, fracSum    float64
		secN, fracN        int
	}
	type showAcc struct{ heard, total, kept int }

	kinds := map[string]*kindAcc{}
	bands := map[string]*bandAcc{}
	shows := map[string]*showAcc{}

	seenSettled := 0
	for _, v := range claims {
		if v.Agent != calibration.AutoradioAgent {
			continue
		}
		g, ok := calibration.Governing(v.Settlements, "")
		if !ok {
			continue
		}
		seenSettled++
		if seenSettled > listenSummaryMaxClaims {
			break
		}
		heard := g.Outcome == "true"
		out.TotalSettled++
		if heard {
			out.TotalHeard++
		}
		ka := kinds[v.Project]
		if ka == nil {
			ka = &kindAcc{}
			kinds[v.Project] = ka
		}
		ka.total++
		if heard {
			ka.heard++
		}

		stretch, segID := tagOf(v.Tags, "stretch:"), tagOf(v.Tags, "seg:")
		var segRec *types.CommitmentRecord
		if segKey := segmentRecordID(stretch, segID); segCache != nil {
			if r, ok := segCache[segKey]; ok {
				cp := r
				segRec = &cp
			}
		}
		if segRec == nil && stretch != "" && segID != "" {
			if r, err := led.GetCommitmentRecord(ctx, ownerID, computer, segmentRecordID(stretch, segID)); err == nil && r != nil {
				segRec = r
			}
		}
		title := ""
		if segRec != nil && segRec.Directive != nil {
			title = strings.TrimSpace(segRec.Directive.Objective)
		}

		opInfo := readOpPlaybackInfo(ctx, led, ownerID, computer, settlingOpID(g))
		if v.Project != calibration.AutoradioKindClip && opInfo.SecondsHeard == nil && opInfo.PositionSeconds != nil {
			val := *opInfo.PositionSeconds
			opInfo.SecondsHeard = &val
		}

		var show string
		var clipSec float64
		var clipStart float64
		var hasClipStart bool
		var band string
		if v.Project == calibration.AutoradioKindClip {
			if segRec != nil {
				show = strings.TrimSpace(segRec.SubjectRefs["clip_show"])
				if raw := segRec.SubjectRefs["clip_seconds"]; raw != "" {
					if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
						clipSec = f
					}
				}
				if raw := segRec.SubjectRefs["clip_start"]; raw != "" {
					if f, err := strconv.ParseFloat(raw, 64); err == nil && f >= 0 {
						clipStart, hasClipStart = f, true
					}
				}
			}
			if !hasClipStart {
				if raw := tagOf(v.Tags, "clip_start:"); raw != "" {
					if f, err := strconv.ParseFloat(raw, 64); err == nil && f >= 0 {
						clipStart, hasClipStart = f, true
					}
				}
			}
			if show == "" {
				show = tagOf(v.Tags, "show:")
			}
			if clipSec <= 0 {
				if raw := tagOf(v.Tags, "clip_sec:"); raw != "" {
					if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
						clipSec = f
					}
				}
			}
			band = tagOf(v.Tags, "clip_band:")
			if opInfo.SecondsHeard == nil && opInfo.PositionSeconds != nil && hasClipStart {
				elapsed := *opInfo.PositionSeconds - clipStart
				if elapsed < 0 {
					elapsed = 0
				}
				opInfo.SecondsHeard = &elapsed
			}
			// Infer keep_end when clip-relative elapsed seconds clearly exceeded
			// the clip's own duration (standard phone ops do not yet emit explicit
			// keep_end when clearEnd lets the episode run past clip end).
			if !opInfo.KeepEnd && opInfo.SecondsHeard != nil && clipSec > 0 && *opInfo.SecondsHeard > clipSec+2.0 {
				opInfo.KeepEnd = true
			}
			if band == "" && clipSec > 0 {
				band = calibration.ClipDurationBand(clipSec)
			}
			if band != "" {
				ba := bands[band]
				if ba == nil {
					ba = &bandAcc{}
					bands[band] = ba
				}
				ba.total++
				if heard {
					ba.heard++
				}
				if opInfo.KeepEnd {
					ba.kept++
				}
				if opInfo.SecondsHeard != nil {
					sec := *opInfo.SecondsHeard
					ba.secSum += sec
					ba.secN++
					if clipSec > 0 {
						frac := sec / clipSec
						if frac > 1 {
							frac = 1
						}
						if frac < 0 {
							frac = 0
						}
						ba.fracSum += frac
						ba.fracN++
					}
				}
			}
			if show != "" {
				sa := shows[show]
				if sa == nil {
					sa = &showAcc{}
					shows[show] = sa
				}
				sa.total++
				if heard {
					sa.heard++
				}
				if opInfo.KeepEnd {
					sa.kept++
				}
			}
		}

		var fracPtr *float64
		if opInfo.SecondsHeard != nil && clipSec > 0 {
			f := math.Min(1, math.Max(0, *opInfo.SecondsHeard/clipSec))
			f = math.Round(f*100) / 100
			fracPtr = &f
		}
		if title != "" {
			ex := listenExample{
				Kind:          v.Project,
				Title:         boundText(safeLine(title), 120),
				Show:          boundText(safeLine(show), 80),
				ClipSeconds:   clipSec,
				SecondsHeard:  opInfo.SecondsHeard,
				FractionHeard: fracPtr,
				KeepEnd:       opInfo.KeepEnd,
			}
			if heard && len(out.RecentFinished) < listenSummaryMaxExamples {
				out.RecentFinished = append(out.RecentFinished, ex)
			} else if !heard && len(out.RecentSkipped) < listenSummaryMaxExamples {
				out.RecentSkipped = append(out.RecentSkipped, ex)
			}
		}
	}

	// Deterministic kind order.
	kindNames := make([]string, 0, len(kinds))
	for k := range kinds {
		kindNames = append(kindNames, k)
	}
	sort.Strings(kindNames)
	for _, k := range kindNames {
		a := kinds[k]
		out.ByKind = append(out.ByKind, kindListenStats{Kind: k, Heard: a.heard, Total: a.total})
	}

	// Deterministic clip duration band order: short, medium, long.
	for _, b := range []string{"short", "medium", "long"} {
		a, ok := bands[b]
		if !ok || a.total == 0 {
			continue
		}
		row := clipBandListenStats{Band: b, Label: clipBandLabel(b), Heard: a.heard, Total: a.total, Kept: a.kept}
		if a.secN > 0 {
			m := math.Round((a.secSum/float64(a.secN))*10) / 10
			row.MeanSecondsHeard = &m
		}
		if a.fracN > 0 {
			m := math.Round((a.fracSum/float64(a.fracN))*100) / 100
			row.MeanFractionHeard = &m
		}
		out.ByClipBand = append(out.ByClipBand, row)
	}

	// Deterministic show order: highest total settled, then highest heard count, then name.
	for name, a := range shows {
		out.ByShow = append(out.ByShow, showListenStats{Show: name, Heard: a.heard, Total: a.total, Kept: a.kept})
	}
	sort.Slice(out.ByShow, func(i, j int) bool {
		if out.ByShow[i].Total != out.ByShow[j].Total {
			return out.ByShow[i].Total > out.ByShow[j].Total
		}
		if out.ByShow[i].Heard != out.ByShow[j].Heard {
			return out.ByShow[i].Heard > out.ByShow[j].Heard
		}
		return out.ByShow[i].Show < out.ByShow[j].Show
	})
	if len(out.ByShow) > listenSummaryMaxShows {
		out.ByShow = out.ByShow[:listenSummaryMaxShows]
	}

	return out
}

// listenSummaryRows formats a compact, factual, fence-safe summary for the DJ
// prompt. Returns nil when no settled forecasts exist.
func (s listenSummary) rows() []string {
	if s.TotalSettled == 0 {
		return nil
	}
	var out []string
	if len(s.ByKind) > 0 {
		parts := make([]string, 0, len(s.ByKind))
		for _, k := range s.ByKind {
			parts = append(parts, fmt.Sprintf("%s %d/%d", safeLine(k.Kind), k.Heard, k.Total))
		}
		out = append(out, "by kind (heard/settled): "+strings.Join(parts, ", "))
	}
	if len(s.ByClipBand) > 0 {
		parts := make([]string, 0, len(s.ByClipBand))
		for _, b := range s.ByClipBand {
			item := fmt.Sprintf("%s (%s): heard %d of %d", b.Band, b.Label, b.Heard, b.Total)
			if b.Kept > 0 {
				item += fmt.Sprintf(", %d kept listening", b.Kept)
			}
			if b.MeanFractionHeard != nil {
				item += fmt.Sprintf(", avg %.0f%% heard", *b.MeanFractionHeard*100)
			} else if b.MeanSecondsHeard != nil {
				item += fmt.Sprintf(", avg %.0fs heard", *b.MeanSecondsHeard)
			}
			parts = append(parts, item)
		}
		out = append(out, "podcast clips by length: "+strings.Join(parts, "; "))
	}
	if len(s.ByShow) > 0 {
		parts := make([]string, 0, len(s.ByShow))
		for _, sh := range s.ByShow {
			item := fmt.Sprintf("%s: heard %d of %d", boundText(safeLine(sh.Show), 60), sh.Heard, sh.Total)
			if sh.Kept > 0 {
				item += fmt.Sprintf(" (%d kept)", sh.Kept)
			}
			parts = append(parts, item)
		}
		out = append(out, "podcast shows: "+strings.Join(parts, "; "))
	}
	formatEx := func(prefix string, list []listenExample) {
		for _, ex := range list {
			meta := safeLine(ex.Kind)
			if ex.Kind == calibration.AutoradioKindClip {
				if ex.Show != "" && ex.ClipSeconds > 0 {
					meta = fmt.Sprintf("podcast_clip %.0fs, %s", ex.ClipSeconds, ex.Show)
				} else if ex.ClipSeconds > 0 {
					meta = fmt.Sprintf("podcast_clip %.0fs", ex.ClipSeconds)
				}
			}
			line := fmt.Sprintf("%s: [%s] %s", prefix, meta, ex.Title)
			if ex.SecondsHeard != nil && ex.ClipSeconds > 0 {
				line += fmt.Sprintf(" (heard %.0fs of %.0fs)", *ex.SecondsHeard, ex.ClipSeconds)
			} else if ex.SecondsHeard != nil {
				line += fmt.Sprintf(" (heard %.0fs)", *ex.SecondsHeard)
			}
			if ex.KeepEnd {
				line += " [kept listening]"
			}
			out = append(out, line)
		}
	}
	formatEx("finished", s.RecentFinished)
	formatEx("skipped", s.RecentSkipped)
	return out
}

// loadListenSummary populates in.listenSummary from an already-read scorecard
// (or reads the scorecard when none was loaded yet, e.g. when no Texture
// notebook is bound). A failed read logs and continues without silencing radio.
func (c *programmeCall) loadListenSummary(ctx context.Context, in *programmeInput, card *calibration.Scorecard) {
	if c.req.Cause == "open" {
		return
	}
	if card == nil {
		sc, err := calibration.Reader{Ledger: c.ledger}.Scorecard(ctx, c.ownerID, c.rt.cfg.ComputerID, time.Now())
		if err != nil {
			return
		}
		card = &sc
	}
	in.listenSummary = buildListenSummary(ctx, c.ledger, c.ownerID, c.rt.cfg.ComputerID, card.Claims, c.segRecs)
}
