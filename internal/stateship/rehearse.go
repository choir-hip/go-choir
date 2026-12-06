package stateship

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Rehearse proves the newest complete snapshot (the last received, not the
// latest by name), touching nothing live: a writable snapshot of it, PostgreSQL
// started on that in a network namespace with no route out, and the checks
// below. It starts no service and needs no key: nothing in it reads a key, so
// none is mounted. The result is recorded in the status file with the
// snapshot's identifier: "pass" only if every required check passed; a check
// that timed out or was skipped makes it "inconclusive", which the readings
// alert on like a failure. The writable snapshot is deleted on every path
// that returns, and what a killed rehearsal leaves (a writable snapshot, a
// namespace, a process) is swept at the start of the next one.
func Rehearse(ctx context.Context, cfg *Config, d *Deps) (err error) {
	if err := cfg.needReplica(); err != nil {
		return err
	}
	if err := cfg.ensureReplicaDirs(); err != nil {
		return err
	}
	lk, err := lockFile(filepath.Join(cfg.ReplicaRoot, ".rehearse.lock"), true, 0)
	if err != nil {
		return err
	}
	defer lk.Close()
	cleanCtx := context.WithoutCancel(ctx)
	// what a killed rehearsal left behind
	if err := d.PG.Sweep(cleanCtx); err != nil {
		return fmt.Errorf("rehearse: sweep of the previous run: %w", err)
	}
	if err := sweepRehearsalDir(cleanCtx, cfg, d); err != nil {
		return err
	}
	rec := &Rehearsal{Started: d.now()}
	add := func(name, result, detail string) {
		rec.Checks = append(rec.Checks, RehearsalCheck{Name: name, Result: result, Detail: detail})
	}
	var id, w string
	// choose the target and snapshot it under the complete set's lock, so a
	// prune cannot delete it between the two
	err = withCompleteLock(cfg, func(set *completeRecord) (bool, error) {
		if len(set.Entries) == 0 {
			return false, errors.New("rehearse: no complete snapshot to rehearse")
		}
		id = set.Entries[len(set.Entries)-1].ID
		rec.SnapshotID = id
		src := filepath.Join(cfg.complete(), id)
		// the copy PostgreSQL writes into must not share extents it can
		// overwrite in place
		if bad := FSProblems(d, src, cfg.ReplicaRoot); len(bad) > 0 {
			add("standing", "fail", strings.Join(bad, "; "))
			return false, nil
		}
		add("standing", "pass", "")
		w = filepath.Join(cfg.rehearsalDir(), "w-"+id)
		if serr := d.Btrfs.SnapshotRW(ctx, src, w); serr != nil {
			add("snapshot", "fail", serr.Error())
			w = ""
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if w == "" {
		return finishRehearsal(cfg, d, rec)
	}
	var inst PGInstance
	defer func() {
		if inst != nil {
			if serr := inst.Stop(cleanCtx); serr != nil {
				add("stop", "fail", serr.Error())
			}
		}
		if serr := d.PG.Sweep(cleanCtx); serr != nil {
			add("cleanup", "fail", "namespace: "+serr.Error())
		}
		if derr := d.Btrfs.Delete(cleanCtx, w); derr != nil {
			add("cleanup", "fail", derr.Error())
		}
		err = finishRehearsal(cfg, d, rec)
	}()

	dataDir := filepath.Join(w, cfg.PGDataRel)
	// The copy's own settings must not steer the rehearsal: ALTER SYSTEM
	// writes postgresql.auto.conf, which wins over the configuration file,
	// and a signal file makes the server a standby. The critical settings are
	// also given on the command line (internal/stateship/real_pg.go).
	removed, nerr := neutralise(dataDir)
	if nerr != nil {
		add("start", "fail", "cannot neutralise the copy's settings: "+nerr.Error())
	} else if err := os.Remove(filepath.Join(dataDir, "postmaster.pid")); err != nil && !errors.Is(err, os.ErrNotExist) {
		add("start", "fail", "cannot remove the leftover process file: "+err.Error())
	} else {
		var serr error
		inst, serr = d.PG.Start(ctx, dataDir, cfg.PGPort)
		if serr != nil {
			inst = nil
			add("start", "fail", serr.Error())
		} else {
			add("start", "pass", "set aside: "+strings.Join(removed, ","))
		}
	}
	ready := false
	if inst != nil {
		rctx, cancel := context.WithTimeout(ctx, orDur(cfg.RecoveryTimeout, 30*time.Minute))
		if rerr := inst.WaitReady(rctx); rerr != nil {
			add("recovery", "fail", rerr.Error())
		} else {
			add("recovery", "pass", "")
			ready = true
		}
		cancel()
	}
	if ready {
		sctx, cancel := context.WithTimeout(ctx, orDur(cfg.StructureTimeout, 2*time.Hour))
		out, serr := inst.Structure(sctx)
		timedOut := errors.Is(sctx.Err(), context.DeadlineExceeded)
		cancel()
		switch {
		case timedOut:
			add("structure", "timed_out", "the time box ended before the check did: inconclusive, which is not a pass")
		case serr != nil:
			add("structure", "fail", trim(serr.Error()+" "+out))
		default:
			add("structure", "pass", "")
		}
	} else {
		add("structure", "skipped", "no running database")
	}
	sqliteChecks(ctx, cfg, d, w, add)
	if ready {
		res, rerr := ReferenceCheck(ctx, inst, filepath.Join(w, cfg.ArtifactsRel), id, cfg.TapeSample)
		switch {
		case rerr != nil:
			add("references", "fail", rerr.Error())
		case !res.Pass():
			rec.References = res
			add("references", "fail", fmt.Sprintf("objects: %d missing, %d wrong size; capture bodies: %d missing; tape: %d unreadable newest events, %d unnamed directories, %d scan errors", res.OGMissing, res.OGSizeMismatch, res.CaptureMissing, res.TapeEventMissing, res.TapeUnnamedDirs, res.TapeScanErrors))
		default:
			rec.References = res
			add("references", "pass", fmt.Sprintf("%d objects, %d capture bodies, %d computers; %d scanned whole", res.OGNamed, res.CaptureNamed, res.TapeComputersNamed, res.TapeScanned))
		}
	} else {
		add("references", "skipped", "no running database")
	}
	return nil
}

// neutralise sets aside the files in a copied data directory that can steer a
// server away from the rehearsal's own settings.
func neutralise(dataDir string) ([]string, error) {
	var removed []string
	ents, err := os.ReadDir(dataDir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		n := e.Name()
		// a configuration file that is a link (NixOS links postgresql.conf into
		// /nix/store) points at a path of the other host: dangling here
		if (n == "postgresql.conf" || n == "pg_hba.conf" || n == "pg_ident.conf") && e.Type()&os.ModeSymlink != 0 {
			if err := os.Remove(filepath.Join(dataDir, n)); err != nil {
				return removed, err
			}
			removed = append(removed, n)
			continue
		}
		if n == "postgresql.auto.conf" || n == "recovery.conf" || strings.HasSuffix(n, ".signal") {
			if err := os.Remove(filepath.Join(dataDir, n)); err != nil {
				return removed, err
			}
			removed = append(removed, n)
		}
	}
	return removed, nil
}

// sweepRehearsalDir deletes every writable snapshot a killed rehearsal left.
func sweepRehearsalDir(ctx context.Context, cfg *Config, d *Deps) error {
	ents, err := os.ReadDir(cfg.rehearsalDir())
	if err != nil {
		return err
	}
	for _, e := range ents {
		p := filepath.Join(cfg.rehearsalDir(), e.Name())
		if _, ierr := d.Btrfs.Info(ctx, p); ierr == nil {
			if err := d.Btrfs.Delete(ctx, p); err != nil {
				return fmt.Errorf("sweep rehearsal: %w", err)
			}
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("sweep rehearsal: %w", err)
		}
	}
	return nil
}

func orDur(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func trim(s string) string {
	if len(s) > 400 {
		return s[:400] + "..."
	}
	return s
}

// sqliteChecks runs the integrity check on every *.db under the configured
// directories of the writable snapshot.
func sqliteChecks(ctx context.Context, cfg *Config, d *Deps, root string, add func(name, result, detail string)) {
	var files []string
	for _, rel := range cfg.SQLiteDirs {
		base := filepath.Join(root, rel)
		if _, err := os.Stat(base); err != nil {
			add("sqlite", "fail", fmt.Sprintf("configured directory %s is absent from the copy", rel))
			return
		}
		if werr := filepath.WalkDir(base, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if de.Type().IsRegular() && strings.HasSuffix(p, ".db") {
				files = append(files, p)
			}
			return nil
		}); werr != nil {
			add("sqlite", "fail", fmt.Sprintf("cannot read %s: %v", rel, werr))
			return
		}
	}
	if len(files) == 0 {
		add("sqlite", "fail", "no *.db file found under the configured directories")
		return
	}
	sort.Strings(files)
	bad := 0
	for _, f := range files {
		out, err := d.SQLite.Integrity(ctx, f)
		if err != nil || out != "ok" {
			bad++
			rel, _ := filepath.Rel(root, f)
			msg := out
			if err != nil {
				msg = err.Error()
			}
			add("sqlite", "fail", fmt.Sprintf("%s: %s", rel, trim(msg)))
		}
	}
	if bad == 0 {
		add("sqlite", "pass", fmt.Sprintf("%d files", len(files)))
	}
}

// requiredChecks must each be present and "pass" for the rehearsal to pass.
var requiredChecks = []string{"standing", "start", "recovery", "structure", "sqlite", "references"}

func finishRehearsal(cfg *Config, d *Deps, rec *Rehearsal) error {
	rec.Finished = d.now()
	rec.Result = "pass"
	var bad []string
	byName := map[string][]string{}
	for _, c := range rec.Checks {
		byName[c.Name] = append(byName[c.Name], c.Result)
		if c.Result == "fail" {
			rec.Result = "fail"
			bad = append(bad, c.Name+" failed")
		}
	}
	for _, n := range requiredChecks {
		results := byName[n]
		if len(results) == 0 {
			if rec.Result == "pass" {
				rec.Result = "inconclusive"
			}
			bad = append(bad, n+" did not run")
			continue
		}
		for _, r := range results {
			if r != "pass" {
				if rec.Result == "pass" {
					rec.Result = "inconclusive"
				}
				if r != "fail" {
					bad = append(bad, n+" "+r)
				}
			}
		}
	}
	if rec.SnapshotID == "" {
		rec.Result = "fail"
	}
	if err := updateStatus(cfg, func(s *Status) { s.Rehearsal = rec }); err != nil {
		return fmt.Errorf("rehearsal result could not be recorded: %w", err)
	}
	if rec.Result != "pass" {
		return fmt.Errorf("rehearsal of %s is %s: %s", rec.SnapshotID, rec.Result, strings.Join(bad, ", "))
	}
	return nil
}
