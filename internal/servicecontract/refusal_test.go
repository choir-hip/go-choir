package servicecontract

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"
)

// Failure list: a code constant missing from the table; a code in the table
// with no constant; a repeated code; a status that is not the plan's; a code
// that is not lower snake case; an unknown code that silently gets a success
// status; CodeOf on nil, on a foreign error and on a wrapped refusal.

var planStatus = map[string]int{ // I0.3, copied by hand from the plan
	"wrong_kind": 403, "principal_vm_mismatch": 403, "invalid_launch": 400, "reach_not_supported": 400,
	"service_not_declared": 403, "service_ceiling_exceeded": 403, "service_budget": 409, "release_missing": 409,
	"image_not_a_service": 409, "image_name_mismatch": 409, "launch_digest_mismatch": 409, "stale_epoch": 409,
	"below_stop_floor": 409, "boot_epoch_held": 409, "not_proven_down": 409, "disk_shrink": 409, "jailer_required": 409,
	"kept_not_supported": 400, "image_not_current": 409, "already_running": 409, "restart_required": 409,
	"nothing_to_restart": 409, "starting": 409, "site_change_refused": 409, "stopped_not_supported": 400, "boot_failed": 500, "image_create_failed": 503, "secret_missing": 409,
}

func TestRefusalTableMatchesThePlanAndTheConstants(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range RefusalTable {
		if seen[r.Code] {
			t.Errorf("code %q repeated", r.Code)
		}
		seen[r.Code] = true
		if want, ok := planStatus[r.Code]; !ok || want != r.Status {
			t.Errorf("code %q status %d, plan %d (known=%v)", r.Code, r.Status, want, ok)
		}
		if strings.ToLower(r.Code) != r.Code || strings.ContainsAny(r.Code, " -") {
			t.Errorf("code %q is not lower snake case", r.Code)
		}
	}
	for c := range planStatus {
		if !seen[c] {
			t.Errorf("plan code %q missing from the table", c)
		}
	}
	// Every Code* constant in refusal.go is in the table.
	f, err := parser.ParseFile(token.NewFileSet(), "refusal.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, sp := range g.Specs {
			vs := sp.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") {
					continue
				}
				n++
				lit := vs.Values[i].(*ast.BasicLit)
				if !seen[strings.Trim(lit.Value, `"`)] {
					t.Errorf("constant %s = %s is not in the table", name.Name, lit.Value)
				}
			}
		}
	}
	if n != len(RefusalTable) {
		t.Errorf("%d code constants, %d table rows", n, len(RefusalTable))
	}
}

func TestRefuseAndCodeOf(t *testing.T) {
	r := Refuse(CodeServiceBudget, "no room for %s", "x")
	if r.Status != http.StatusConflict || r.Code != "service_budget" || !strings.Contains(r.Error(), "no room for x") {
		t.Errorf("%+v", r)
	}
	if got := Refuse("made_up", "x").Status; got != http.StatusInternalServerError {
		t.Errorf("an unknown code has status %d", got)
	}
	if CodeOf(nil) != "" || CodeOf(errors.New("x")) != "" {
		t.Error("CodeOf on a non-refusal")
	}
	wrapped := errors.Join(errors.New("ctx"), r)
	if CodeOf(wrapped) != CodeServiceBudget {
		t.Error("CodeOf must see through wrapping")
	}
}

func TestApplied(t *testing.T) {
	for _, r := range RefusalTable {
		if Applied(r.Code) != (r.Code == CodeBootFailed) {
			t.Errorf("Applied(%q)", r.Code)
		}
	}
}
