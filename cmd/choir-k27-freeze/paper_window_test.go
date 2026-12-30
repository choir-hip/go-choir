package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestPaperWindow(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, platform.PaperObservationsDirName)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	scope := platform.PaperObservationScope{ComputerID: "private-computer", OwnerSetSHA256: strings.Repeat("a", 64)}
	stamp := func(t time.Time) string { return t.Format(time.RFC3339Nano) }
	writeDay := func(day int, mutate func(*platform.PaperObservationRecord) bool) {
		t.Helper()
		var buf bytes.Buffer
		from := start.AddDate(0, 0, day)
		for i := 0; i < 288; i++ {
			slot := from.Add(time.Duration(i) * 5 * time.Minute)
			for _, kind := range []string{"backlog_sample", "edition_cutoff"} {
				if kind == "edition_cutoff" && i%12 != 0 {
					continue
				}
				sample := slot.Add(time.Second)
				r := platform.PaperObservationRecord{Schema: platform.PaperObservationSchema, Kind: kind, ObservationID: kind + ":" + stamp(slot), SlotClock: stamp(slot), SampleClock: stamp(sample), SlotDriftMS: 1000, Scope: scope}
				b := &platform.PaperBacklogObservation{Status: "observed", ObservedAt: r.SampleClock, ComputerID: scope.ComputerID, QueueDepth: new(int), QueueWaitMS: new(int64), QueueWaitExact: true}
				r.Backlog = b
				if kind == "edition_cutoff" {
					r.EditionID = "edition-" + slot.Format("20060102T1504Z")
					r.WindowStart = stamp(sample.Add(-time.Hour))
					r.Edition = &platform.PaperEditionObservation{Status: "observed", ClockNote: platform.PaperEditionClockNoteLiveSample, SampleClock: r.SampleClock, CanonicalDigest: fmt.Sprintf("%x", sha256.Sum256([]byte("null"))), QuietInterval: true}
				}
				if mutate != nil && (day == 0 && i == 0 || day != 0 && i == 144) && !mutate(&r) {
					continue
				}
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				r.ContentSHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
				r.RecordedAt = stamp(sample.Add(time.Second))
				if err := json.NewEncoder(&buf).Encode(r); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(dir, from.Format("2006-01-02")+".jsonl"), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for day := 0; day < 7; day++ {
		writeDay(day, nil)
	}
	invoke := func(t *testing.T, success bool, extra ...string) []byte {
		t.Helper()
		out := filepath.Join(t.TempDir(), "out.json")
		var stdout, stderr bytes.Buffer
		args := append([]string{"paper-window", "--root", root, "--from", stamp(start), "--computer", scope.ComputerID, "--owners-sha256", scope.OwnerSetSHA256, "--out", out}, extra...)
		code := run(args, &stdout, &stderr)
		data, err := os.ReadFile(out)
		if !success {
			if code == 0 || !os.IsNotExist(err) || stdout.Len() != 0 || strings.Contains(stderr.String(), "private-") {
				t.Fatal("failed window leaked output")
			}
			return nil
		}
		if code != 0 || err != nil || bytes.Contains(data, []byte("private-")) {
			t.Fatalf("export failed %d %s", code, stderr.String())
		}
		if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("unsafe file permissions")
		}
		if run(args, &stdout, &stderr) == 0 {
			t.Fatal("overwrote existing evidence")
		}
		return data
	}
	invoke(t, false, "--from", stamp(start))
	var got struct {
		Editions []newsroomfreeze.EditionCutoff `json:"editions"`
		Samples  []newsroomfreeze.BacklogSample `json:"backlog_samples"`
	}
	if err := json.Unmarshal(invoke(t, true), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Editions) != 168 || len(got.Samples) != 2016 || got.Editions[0].Clock != stamp(start.Add(time.Second)) || got.Samples[0].At != got.Editions[0].Clock {
		t.Fatal("lost grid or measured clock")
	}
	for _, lag := range []time.Duration{time.Minute, time.Minute + time.Nanosecond} {
		t.Run(lag.String(), func(t *testing.T) {
			writeDay(0, func(r *platform.PaperObservationRecord) bool {
				if r.Edition != nil {
					r.WindowStart = stamp(start.Add(-time.Hour + lag))
				}
				return true
			})
			invoke(t, lag == time.Minute)
		})
	}
	writeDay(0, nil)
	for name, edit := range map[string]func(*platform.PaperObservationRecord) bool{
		"missing_edition": func(r *platform.PaperObservationRecord) bool { return r.Edition == nil },
		"wrong_computer":  func(r *platform.PaperObservationRecord) bool { r.Scope.ComputerID = "other"; return true },
		"backlog_edition": func(r *platform.PaperObservationRecord) bool {
			if r.Edition == nil {
				r.EditionID = "stray"
			}
			return true
		},
		"backlog_window": func(r *platform.PaperObservationRecord) bool {
			if r.Edition == nil {
				r.WindowStart = r.SlotClock
			}
			return true
		},
		"missing":      func(r *platform.PaperObservationRecord) bool { return r.Edition != nil },
		"unknown_wait": func(r *platform.PaperObservationRecord) bool { r.Backlog.QueueWaitMS = nil; return true },
		"partial":      func(r *platform.PaperObservationRecord) bool { r.Backlog.Status = "partial"; return true },
		"scope": func(r *platform.PaperObservationRecord) bool {
			r.Scope.OwnerSetSHA256 = strings.Repeat("b", 64)
			return true
		},
		"drift": func(r *platform.PaperObservationRecord) bool { r.SlotDriftMS = 0; return true },
		"cut": func(r *platform.PaperObservationRecord) bool {
			if r.Edition != nil {
				r.WindowStart = r.SlotClock
			}
			return true
		},
		"unavailable": func(r *platform.PaperObservationRecord) bool {
			if r.Edition != nil {
				r.Edition.Status = "unavailable"
			}
			return true
		},
		"inexact": func(r *platform.PaperObservationRecord) bool { r.Backlog.QueueWaitExact = false; return true },
	} {
		t.Run(name, func(t *testing.T) { writeDay(3, edit); invoke(t, false) })
	}
	writeDay(3, nil)
	if err := os.WriteFile(filepath.Join(dir, "2026-01-07.jsonl"), []byte("{torn"), 0600); err != nil {
		t.Fatal(err)
	}
	invoke(t, false)
}
