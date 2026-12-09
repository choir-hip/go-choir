package vmctl

// Station W2, the controller's half (design 6.2, 6.5): the names of the ceiling
// reach the manager, a secret the site lacks is secret_missing with nothing
// recorded (the shared case "a secret the site does not hold is secret_missing"
// runs it on the fake endpoint and on this real controller), a start that fails
// before the boot removes the disk, and a launch body that names a secret is
// refused (W2-7). The manager's own half (the files, the disk, the removals,
// W2-2..W2-5) is internal/vmmanager/service_secrets_test.go.
//
//	C1  StartService hands the ceiling's secret NAMES to the host's boot config, and
//	    a ceiling with none hands none. Fails if the names are dropped.
//	C2  secret_missing: no record, no epoch raised, no boot (W2-6, the pre-effect half).
//	C3  a start that dies after the image step and before the boot (the record cannot be
//	    written) tells the host to remove the disk. Fails if the call is missing.
//	C4  W2-7: a launch (or start body) with a `secrets` field is invalid_launch and nothing happens.

import (
	"net/http"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func w2Rig(t *testing.T, secrets ...string) *realServiceRig {
	return newRealServiceRig(t, func(c *FakeServiceSite) { grantProbeSecrets(secrets...)(c) })
}

func w2Start(r *realServiceRig, boot int64) error {
	return r.StartWithID(nil, "service:probe", 1, sc.ServiceStartSpec{Launch: caseLaunch("probe", caseImageProbe, 1, 256, 1), BootEpoch: boot})
}

func TestW2ControllerPassesNamesOnly(t *testing.T) {
	r := w2Rig(t, "alpha-key", "beta-key")
	r.SetSecret("probe", "alpha-key", true)
	r.SetSecret("probe", "beta-key", true)
	if err := w2Start(r, 1); err != nil {
		t.Fatal(err)
	}
	if got := r.host.boots[0].Service.Secrets; strings.Join(got, ",") != "alpha-key,beta-key" {
		t.Fatalf("boot config secrets = %v", got)
	}
	none := newRealServiceRig(t, nil)
	if err := w2Start(none, 1); err != nil {
		t.Fatal(err)
	}
	if got := none.host.boots[0].Service.Secrets; len(got) != 0 {
		t.Fatalf("a ceiling with no secret handed %v", got)
	}
}

func TestW2SecretMissingRecordsNothingAndBootsNothing(t *testing.T) {
	r := w2Rig(t, "api-key")
	err := w2Start(r, 1)
	if sc.CodeOf(err) != sc.CodeSecretMissing {
		t.Fatalf("start: %v, want secret_missing", err)
	}
	r.ctl.hc.mu.Lock()
	rec, ep := r.ctl.hc.st.VMs["service-probe"], r.ctl.hc.st.Epochs["service:probe"]
	r.ctl.hc.mu.Unlock()
	if rec != nil || ep != 0 {
		t.Fatalf("a record %v or an epoch %d after secret_missing", rec, ep)
	}
	for _, e := range r.host.eventsCopy() {
		if e == "boot" {
			t.Fatal("secret_missing booted")
		}
	}
	r.SetSecret("probe", "api-key", true)
	if err := w2Start(r, 1); err != nil {
		t.Fatalf("after the file appeared: %v", err)
	}
}

func TestW2AStartThatDiesBeforeTheBootRemovesTheDisk(t *testing.T) {
	r := w2Rig(t, "api-key")
	r.SetSecret("probe", "api-key", true)
	r.host.onImage = func(string) { // another instruction raises the epoch while the image step runs
		r.ctl.hc.mu.Lock()
		r.ctl.hc.st.Epochs["service:probe"] = 9
		r.ctl.hc.mu.Unlock()
	}
	err := w2Start(r, 1)
	if err == nil {
		t.Fatal("the start stood behind a raised epoch")
	}
	var removed bool
	for _, e := range r.host.eventsCopy() {
		if e == "remove_secrets" {
			removed = true
		}
		if e == "boot" {
			t.Fatal("booted")
		}
	}
	if !removed {
		t.Fatalf("no removal of the disk (%v)", err)
	}
}

// The image step and the boot are given one config: the stamp of the disk (boot
// epoch and names) is the boot's own, never an epoch assigned later.
func TestW2TheImageStepAndTheBootGetTheSameEpochAndNames(t *testing.T) {
	r := w2Rig(t, "api-key")
	r.SetSecret("probe", "api-key", true)
	if err := w2Start(r, 7); err != nil {
		t.Fatal(err)
	}
	if len(r.host.imageCfgs) != 1 || len(r.host.boots) != 1 {
		t.Fatalf("image steps %d, boots %d", len(r.host.imageCfgs), len(r.host.boots))
	}
	a, b := r.host.imageCfgs[0].Service, r.host.boots[0].Service
	if a.BootEpoch != 7 || a.BootEpoch != b.BootEpoch || strings.Join(a.Secrets, ",") != strings.Join(b.Secrets, ",") {
		t.Fatalf("image step %+v, boot %+v", a, b)
	}
}

// A failed boot that cannot be proven down keeps its record AND its disk: the
// controller removes the disk only after the proof.
func TestW2AFailedBootThatIsNotProvenDownKeepsTheDisk(t *testing.T) {
	r := w2Rig(t, "api-key")
	r.SetSecret("probe", "api-key", true)
	r.host.smu.Lock()
	r.host.failBootAlive["probe"] = true
	r.host.failStop["probe"] = true
	r.host.smu.Unlock()
	err := w2Start(r, 1)
	if sc.CodeOf(err) != sc.CodeStarting {
		t.Fatalf("start: %v, want starting (unproven)", err)
	}
	for _, e := range r.host.eventsCopy() {
		if e == "remove_secrets" {
			t.Fatal("the disk was removed although the process was not proven down")
		}
	}
	r.host.smu.Lock()
	_, built := r.host.secretsBuilt["probe"]
	r.host.smu.Unlock()
	if !built {
		t.Fatal("the disk (modelled) is gone")
	}
}

func TestW2AFailedBootRemovesTheDiskAfterProvenDown(t *testing.T) {
	r := w2Rig(t, "api-key")
	r.SetSecret("probe", "api-key", true)
	r.FailNextBoot("probe")
	if err := w2Start(r, 1); sc.CodeOf(err) != sc.CodeBootFailed {
		t.Fatalf("start: %v, want boot_failed", err)
	}
	var removed bool
	for _, e := range r.host.eventsCopy() {
		removed = removed || e == "remove_secrets"
	}
	if !removed {
		t.Fatal("a failed boot did not remove the secrets disk")
	}
	r.host.smu.Lock()
	_, built := r.host.secretsBuilt["probe"]
	r.host.smu.Unlock()
	if built {
		t.Fatal("the (modelled) disk is still there after the failed boot")
	}
}

func TestW2ALaunchBodyThatNamesASecretIsRefused(t *testing.T) {
	r := w2Rig(t, "api-key")
	r.SetSecret("probe", "api-key", true)
	good := `"launch":{"name":"probe","image":"` + caseImageProbe + `","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{}}`
	for name, body := range map[string]string{
		"in the launch": strings.Replace(good, `"reach":{}`, `"reach":{},"secrets":["api-key"]`, 1),
		"beside":        `{` + good + `,"boot_epoch":1,"secrets":["api-key"]}`,
		"in the reach":  strings.Replace(good, `"reach":{}`, `"reach":{"secrets":["api-key"]}`, 1),
	} {
		if !strings.HasPrefix(body, "{") {
			body = `{` + body + `,"boot_epoch":1}`
		}
		_, err := r.do("service_start", http.MethodPost, "/internal/site/service/start", []byte(body), "service:probe", 1)
		if sc.CodeOf(err) != sc.CodeInvalidLaunch {
			t.Errorf("%s: %v, want invalid_launch", name, err)
		}
	}
	for _, e := range r.host.eventsCopy() {
		if e == "create_image" || e == "boot" {
			t.Fatalf("a refused body reached the host: %s", e)
		}
	}
}
