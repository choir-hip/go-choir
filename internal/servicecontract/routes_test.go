package servicecontract

import (
	"strings"
	"testing"
)

// Failure list for the route/kind table: a repeated op; a repeated pattern; a
// row with no pattern or method; a service row with a computer pattern or the
// reverse; an op whose name does not say its kind; an unknown, empty,
// mixed-case or padded op getting an answer; a computer op accepted for a
// service id and a service op for a computer id; any deferred (S8) service op
// being in the table.

// deferredServiceOps are the operations later stations add. They are NOT in
// the table (default deny); this list names them so a test can assert it.
var deferredServiceOps = []string{
	"service_quiesce", "service_checksum", "service_image_read", "service_image_read_live", "service_image_digests",
	"service_image_write_blocks", "service_image_received", "service_image_write", "service_image_finish",
	"service_supersede", "service_restore",
}

func TestRouteTableShape(t *testing.T) {
	ops, pats := map[string]bool{}, map[string]bool{}
	var c, s int
	for _, r := range SiteRoutes {
		if ops[r.Op] {
			t.Errorf("op %q appears twice", r.Op)
		}
		ops[r.Op] = true
		if pats[r.Pattern] {
			t.Errorf("pattern %q appears twice", r.Pattern)
		}
		pats[r.Pattern] = true
		if r.Pattern == "" || r.Method == "" || !strings.HasPrefix(r.Pattern, "/internal/site/") {
			t.Errorf("%s: pattern %q method %q", r.Op, r.Pattern, r.Method)
		}
		if r.Kind != KindComputer && r.Kind != KindService {
			t.Errorf("%s: kind %q", r.Op, r.Kind)
		}
		if strings.HasPrefix(r.Op, "service_") != (r.Kind == KindService) {
			t.Errorf("%s: the op name and the kind %s disagree", r.Op, r.Kind)
		}
		if strings.HasPrefix(r.Pattern, "/internal/site/service/") != (r.Kind == KindService) {
			t.Errorf("%s: pattern %q is in the wrong family", r.Op, r.Pattern)
		}
		if r.Kind == KindService {
			s++
		} else {
			c++
		}
	}
	// 17: the sixteen of the cold move and the switch's read of a site's process
	// table ("live", station B5).
	if c != 17 || s != 4 {
		t.Errorf("computer=%d service=%d, want 17 and 4", c, s)
	}
	for _, op := range deferredServiceOps {
		if ops[op] {
			t.Errorf("deferred op %s is in the table", op)
		}
		for _, id := range []string{"service:probe", "computer-1"} {
			if CodeOf(CheckOpKind(op, id)) != CodeWrongKind {
				t.Errorf("deferred op %s with %s is not denied", op, id)
			}
		}
	}
}

func TestCheckOpKind(t *testing.T) {
	for _, r := range SiteRoutes {
		ok, bad := "computer-1", "service:probe"
		if r.Kind == KindService {
			ok, bad = "service:probe", "computer-1"
		}
		if err := CheckOpKind(r.Op, ok); err != nil {
			t.Errorf("%s with %s: %v", r.Op, ok, err)
		}
		if CodeOf(CheckOpKind(r.Op, bad)) != CodeWrongKind {
			t.Errorf("%s with %s must be wrong_kind", r.Op, bad)
		}
	}
	for _, op := range []string{"", "START", "Start", "start ", " start", "start\n", "service_start2", "service_", "image_write_blocks_", "reboot"} {
		for _, id := range []string{"computer-1", "service:probe"} {
			if CodeOf(CheckOpKind(op, id)) != CodeWrongKind {
				t.Errorf("op %q id %q: not denied", op, id)
			}
		}
	}
	// The kind is the form of the id and nothing else: a lookalike is a computer
	// form, so a service operation refuses it.
	for _, id := range []string{"Service:probe", "service-probe", " service:probe", ""} {
		if CodeOf(CheckOpKind("service_start", id)) != CodeWrongKind {
			t.Errorf("service_start with %q must be wrong_kind", id)
		}
	}
}

// A computer route refuses every id that is not strictly a computer id: the
// lookalikes are not "computers".
func TestComputerRoutesRefuseLookalikeIDs(t *testing.T) {
	for _, op := range []string{"start", "stop", "status", "image_write", "supersede"} {
		for _, id := range []string{"Service:probe", "SERVICE:x", " service:probe", "", "a\x00b", "a\nb", "service:probe", strings.Repeat("a", 97)} {
			if CodeOf(CheckOpKind(op, id)) != CodeWrongKind {
				t.Errorf("computer op %q with id %q is not refused", op, id)
			}
		}
		if err := CheckOpKind(op, "service-probe"); err != nil {
			t.Errorf("a computer id that merely begins service- is a computer id for the route fence (the VM id check is CheckPrincipalVM's): %v", err)
		}
	}
}

func TestKindOfOp(t *testing.T) {
	if k, ok := KindOfOp("start"); !ok || k != KindComputer {
		t.Error("start")
	}
	if k, ok := KindOfOp("service_start"); !ok || k != KindService {
		t.Error("service_start")
	}
	if _, ok := KindOfOp("nope"); ok {
		t.Error("nope")
	}
}
