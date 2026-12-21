package deskmanifest

import "testing"

// The enforce flip (section 7.3, 8.2): a role's parent is the holder of the
// sole-holder grant its Parent field names, never a name prefix.
func TestParentOfResolvesByGrantHolder(t *testing.T) {
	for role, grant := range map[string]string{
		ManagementTask:  GrantAdmitAssignment,
		ResearchWeb:     GrantResearchSpawn,
		ResearchTexture: GrantResearchSpawn,
	} {
		p, ok := ParentOf(role)
		if !ok {
			t.Fatalf("%s has no parent", role)
		}
		h, _ := GrantHolder(grant)
		if p.Name != h.Name || p.Kind != KindSystem {
			t.Errorf("%s parent = %s, want holder of %s (%s)", role, p.Name, grant, h.Name)
		}
	}
	if p, ok := ParentOf(Beat); !ok || p.Name != Front || p.Kind != KindSystem {
		t.Errorf("beat parent = %+v, %v; want front", p, ok)
	}
	for _, name := range []string{Management, Texture, Research, Engineering, Conductor, Mail, "nonexistent"} {
		if _, ok := ParentOf(name); ok {
			t.Errorf("%s is no role and must have no parent", name)
		}
	}
}

func TestParentIsRefusedOnNonRolesAndNonSoleGrants(t *testing.T) {
	d := Desk{Name: "x", Kind: KindSystem, Parent: GrantAdmitAssignment, Restart: RestartContract, Taint: TaintPrivileged}
	if err := validateStructure(d); err == nil {
		t.Error("a system desk named a parent grant")
	}
	r := Desk{Name: "x", Kind: KindRole, Parent: "act.cast", Restart: RestartContract, Taint: TaintPrivileged,
		Carrier: CarrierDeskWorker, Sandbox: Sandbox{Profile: "desk_cell", UID: 61009}, Memory: Memory{WorkerMaxBytes: 1 << 20}}
	if err := validateStructure(r); err == nil {
		t.Error("a role named a non-sole-holder grant as its parent")
	}
	// beat.spawn is the recursive parent grant: its role may carry a subject
	// instance (one beat node per subject).
	beat := Desk{Name: "probe_beat", Kind: KindRole, Parent: GrantBeatSpawn, Instance: InstanceSubject,
		Identity: IdentitySubject, Restart: RestartContract, Taint: TaintPrivileged,
		Carrier: CarrierDeskWorker, Sandbox: Sandbox{Profile: "desk_cell", UID: 61009}, Memory: Memory{WorkerMaxBytes: 1 << 20}}
	if err := validateStructure(beat); err != nil {
		t.Errorf("a beat role with InstanceSubject was refused: %v", err)
	}
	beat.Instance = InstancePerOwner
	if err := validateStructure(beat); err == nil {
		t.Error("a beat role with a per-owner inbox was accepted")
	}
}

func TestParentIsPartOfAuthorityEquality(t *testing.T) {
	a, _ := Lookup(ManagementTask)
	b := a
	b.Parent = GrantResearchSpawn
	if a.Equal(b) {
		t.Error("Equal ignores Parent")
	}
}
