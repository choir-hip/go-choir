package auth

import "testing"

// The host command reads the same two settings the service does; with them
// unset it has the compiled-in paths it always had.
func TestDemoHostPathsFollowTheServiceSettings(t *testing.T) {
	t.Setenv("AUTH_DEMO_CREDENTIAL_FILE", "")
	t.Setenv("AUTH_DEMO_ACCOUNT_ID_FILE", "")
	if DemoCredentialFile() != DemoCredentialPath || DemoAccountIDFile() != DemoAccountIDPath || StaleDemoCredentialFile() != StaleDemoCredentialPath {
		t.Fatalf("unset: %q %q %q", DemoCredentialFile(), DemoAccountIDFile(), StaleDemoCredentialFile())
	}
	t.Setenv("AUTH_DEMO_CREDENTIAL_FILE", "/k/signing/demo/demo-credential")
	t.Setenv("AUTH_DEMO_ACCOUNT_ID_FILE", "/k/signing/demo/demo-account-id")
	if DemoCredentialFile() != "/k/signing/demo/demo-credential" || DemoAccountIDFile() != "/k/signing/demo/demo-account-id" {
		t.Fatalf("set: %q %q", DemoCredentialFile(), DemoAccountIDFile())
	}
	// the pre-demo/ location is beside the demo directory, as before
	if got := StaleDemoCredentialFile(); got != "/k/signing/demo-credential" {
		t.Fatalf("stale: %q", got)
	}
	// a file that is not <dir>/demo/<file> has no stale sibling: the command removes nothing
	t.Setenv("AUTH_DEMO_CREDENTIAL_FILE", "/k/other/cred")
	if got := StaleDemoCredentialFile(); got != "" {
		t.Fatalf("stale for another shape: %q", got)
	}
}
