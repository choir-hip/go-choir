package builderrunner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// SystemdUnits drives builder-job@<id>.service with systemctl. The runner is
// not root: a polkit rule (nix/services/builder.nix) lets its user start and
// stop that template and nothing else. systemctl is started with an empty
// environment but PATH, so nothing of the runner's reaches it.
type SystemdUnits struct {
	Systemctl string // path to systemctl
}

func unitName(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", errors.New("bad job id")
	}
	return "builder-job@" + id + ".service", nil
}

func (s SystemdUnits) run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Systemctl, append([]string{"--no-ask-password"}, args...)...)
	cmd.Env = []string{"PATH=/run/current-system/sw/bin"}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("systemctl %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Live lists the ids of the job units that are active, activating or deactivating (a failed or
// inactive instance has no process and its image is removed by its ExecStopPost, so it does not
// hold the queue).
func (s SystemdUnits) Live(ctx context.Context) ([]string, error) {
	out, err := s.run(ctx, "list-units", "--all", "--plain", "--no-legend", "--no-pager", "builder-job@*.service")
	if err != nil {
		return nil, err
	}
	return parseUnitList(out)
}

// parseUnitList reads `systemctl list-units --plain --no-legend` of the job units.
func parseUnitList(out string) ([]string, error) {
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(f[0], "builder-job@"), ".service")
		if !strings.HasPrefix(f[0], "builder-job@") || !idPattern.MatchString(name) {
			return nil, fmt.Errorf("unexpected unit %q in the list", f[0])
		}
		if len(f) < 3 {
			return nil, fmt.Errorf("unexpected line %q in the unit list", line)
		}
		switch f[2] { // the ACTIVE column
		case "active", "activating", "deactivating", "reloading":
			ids = append(ids, name)
		case "inactive", "failed":
		default:
			return nil, fmt.Errorf("unit %s is %q: not a state the runner knows", f[0], f[2])
		}
	}
	return ids, nil
}

// Start starts the job's unit.
func (s SystemdUnits) Start(ctx context.Context, id string) error {
	name, err := unitName(id)
	if err != nil {
		return err
	}
	_, err = s.run(ctx, "start", name)
	return err
}

// Stop stops the unit (its whole cgroup) and clears a failed state. A unit that
// is not loaded is stopped already.
func (s SystemdUnits) Stop(ctx context.Context, id string) error {
	name, err := unitName(id)
	if err != nil {
		return err
	}
	_, stopErr := s.run(ctx, "stop", name)
	s.run(ctx, "reset-failed", name) // a unit that never failed has nothing to clear
	if stopErr != nil {
		// "not loaded" is a unit that is gone; any other refusal is reported
		if st, showErr := s.run(ctx, "show", "-p", "LoadState", name); showErr == nil && strings.TrimSpace(st) == "LoadState=not-found" {
			return nil
		}
	}
	return stopErr
}

// State reads the unit's state.
func (s SystemdUnits) State(ctx context.Context, id string) (UnitState, error) {
	name, err := unitName(id)
	if err != nil {
		return UnitState{}, err
	}
	out, err := s.run(ctx, "show", "-p", "ActiveState", "-p", "SubState", "-p", "Result", "-p", "ExecMainStatus", name)
	if err != nil {
		return UnitState{}, err
	}
	return parseUnitShow(out)
}

// parseUnitShow reads `systemctl show` output of a job unit. The template has
// RemainAfterExit, so a unit whose command ended stays: "active/exited" for
// success, "failed" with the Result for anything else. A unit that is gone
// (inactive, dead) is an error here, not a finished job: the runner will not
// guess a status.
func parseUnitShow(text string) (UnitState, error) {
	kv := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[k] = strings.TrimSpace(v)
		}
	}
	active, sub, result := kv["ActiveState"], kv["SubState"], kv["Result"]
	switch {
	case active == "activating" || (active == "active" && (sub == "running" || sub == "start" || sub == "start-pre" || sub == "start-post")):
		return UnitState{Running: true}, nil
	case active == "active" && sub == "exited":
		return UnitState{}, nil
	case active == "failed":
		if result != "exit-code" {
			return UnitState{Signaled: true}, nil
		}
		code, err := strconv.Atoi(kv["ExecMainStatus"])
		if err != nil || code < 0 || code > 255 {
			return UnitState{}, fmt.Errorf("unit status %q is not an exit status", kv["ExecMainStatus"])
		}
		if code == 0 {
			// failed with status 0: a pre-start step (the workspace image) failed and the command never ran
			return UnitState{Signaled: true}, nil
		}
		return UnitState{ExitCode: code}, nil
	}
	return UnitState{}, fmt.Errorf("unit is %q/%q: not running and not finished", active, sub)
}
