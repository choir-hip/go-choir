package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// runFenceAudit is `vmctl fence-audit --state-dir <dir>`: a read-only pass of
// the site fence (internal/vmctl.AuditFence) over the state files a controller
// keeps in its VM state directory. It prints one line per record and bound pair
// (ids as a kind and a short hash, never in clear) and a summary, writes
// nothing, starts no service and takes no lock. Exit 0: no existing record or
// pair would be refused on a SITE; 1: at least one would; 2: the audit could
// not run (usage, an unreadable directory or an unparseable file). Exit 0 says
// nothing of the HOME role, which refuses to start on a service that runs or is not proven stopped:
// the line home_role_would_refuse=yes|no is the home guard's own answer on the
// same directory, with the manager's process proof. --ids prints the ids in clear
// (key, principal) after each line: for the operator on the host only, never
// for a pasted report. A line's reason= is the audit's first finding, not
// necessarily the code a handler answers first (the handler checks the principal
// and VM pair before the record).
func runFenceAudit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fence-audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("state-dir", "", "the controller's VM state directory (VM_STATE_DIR; holds host-ops-state.json and/or .site-instructions.json)")
	ids := fs.Bool("ids", false, "print each record's VM id and principal in clear (on the host only; off by default)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dir == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: vmctl fence-audit --state-dir <dir> [--ids]")
		return 2
	}
	a, err := vmctl.AuditFence(*dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	byLine := map[int]vmctl.AuditEntry{}
	for _, e := range a.Entries {
		byLine[e.LineIndex] = e
	}
	for i, l := range a.Lines {
		if e, ok := byLine[i]; ok && *ids {
			fmt.Fprintf(stdout, "%s id=%s principal=%s\n", l, e.Key, e.Principal)
			continue
		}
		fmt.Fprintln(stdout, l)
	}
	// the boot guard's own function, over the directories the controller uses
	// (the explicit one replacing VM_STATE_DIR), with the manager's process proof:
	// a host whose /proc cannot be read says it would refuse
	home, dirs := "no", controllerStateDirs(*dir)
	if herr := refuseHomeWithServicesIn(dirs); herr != nil {
		home = "yes"
	}
	fmt.Fprintf(stdout, "home_role_would_refuse=%s home_dirs_scanned=%d\n", home, len(dirs))
	if a.Refused > 0 {
		return 1
	}
	return 0
}
