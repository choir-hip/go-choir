package main

// Default computer selection and friendly-name resolution for the choir CLI.
// Ways this could fail:
//   D1 an existing credentials file without default_computer stops loading.
//   D2 the target precedence is wrong: -computer must beat $CHOIR_COMPUTER,
//      which must beat $CHOIR_REPORTS_COMPUTER, which must beat the saved
//      default_computer.
//   D3 `choir use` loses the saved key/host or writes a loose credentials file.
//   D4 `primary`, `personal` or a friendly name picks the wrong computer, or
//      guesses when a name is ambiguous or unknown.
//   D5 `choir login` selects a protected (public_platform/critical_protected)
//      Paper computer, or selects anything when the choice is ambiguous, or
//      overwrites an existing default.
//   D6 `choir files put` with no -computer flag fails to send the saved
//      default computer as X-Choir-Computer.
//   D7 `choir computers` does not show the owners computers, their warmness
//      and active state, or which one is the current default.
//   D8 output leaks the API key.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateComputerEnv(t *testing.T) string {
	t.Helper()
	path := isolateCredentials(t)
	t.Setenv("CHOIR_COMPUTER", "")
	t.Setenv("CHOIR_REPORTS_COMPUTER", "")
	return path
}

func computerJSON(id, desktop, warmness, state string) map[string]any {
	return map[string]any{
		"computer_id":    id,
		"desktop_id":     desktop,
		"role":           "primary",
		"kind":           "interactive",
		"state":          state,
		"warmness_class": warmness,
		"lookup_status":  "ok",
	}
}

func computeServer(t *testing.T, computers []map[string]any, extra func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/compute/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if got := r.Header.Get("X-Choir-Computer"); got != "" {
			t.Errorf("GET /api/compute/status sent X-Choir-Computer %q; the list read names no target", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "computers": computers, "current_computer": map[string]any{}})
	})
	if extra != nil {
		mux.HandleFunc("/api/files/", extra)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// D1.
func TestCredentialsWithoutDefaultComputerLoadBackwardCompatible(t *testing.T) {
	credPath := isolateComputerEnv(t)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	// A file written before default_computer existed.
	raw := `{"host":"https://choir.example","api_key":"choir_sk_saved","key_id":"ak_saved","label":"old login"}`
	if err := os.WriteFile(credPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(credPath, 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := loadCredentials()
	if err != nil {
		t.Fatalf("loadCredentials: %v", err)
	}
	if creds.APIKey != "choir_sk_saved" || creds.Host != "https://choir.example" || creds.DefaultComputer != "" {
		t.Fatalf("creds = %+v", creds)
	}
	c, err := resolveClient(t)
	if err != nil {
		t.Fatalf("resolveClient: %v", err)
	}
	if c.apiKey != "choir_sk_saved" || c.host != "https://choir.example" || c.computerID != "" {
		t.Fatalf("client = %+v", c)
	}
}

// D2.
func TestComputerTargetPrecedence(t *testing.T) {
	credPath := isolateComputerEnv(t)
	writeCreds(t, credPath, storedCredentials{
		Host:            "https://choir.example",
		APIKey:          "choir_sk_saved",
		DefaultComputer: "computer-creds",
	}, 0o600)

	cases := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{name: "credentials default_computer", want: "computer-creds"},
		{name: "CHOIR_REPORTS_COMPUTER beats credentials", env: map[string]string{"CHOIR_REPORTS_COMPUTER": "computer-reports"}, want: "computer-reports"},
		{name: "CHOIR_COMPUTER beats CHOIR_REPORTS_COMPUTER", env: map[string]string{"CHOIR_COMPUTER": "computer-env", "CHOIR_REPORTS_COMPUTER": "computer-reports"}, want: "computer-env"},
		{name: "explicit flag beats env and credentials", env: map[string]string{"CHOIR_COMPUTER": "computer-env", "CHOIR_REPORTS_COMPUTER": "computer-reports"}, args: []string{"--computer", "computer-flag"}, want: "computer-flag"},
		{name: "explicit flag beats credentials", args: []string{"--computer", "computer-flag"}, want: "computer-flag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			c, err := resolveClient(t, tc.args...)
			if err != nil {
				t.Fatalf("resolveClient: %v", err)
			}
			if c.computerID != tc.want {
				t.Fatalf("computerID = %q, want %q", c.computerID, tc.want)
			}
		})
	}
}

// D4: pure resolution of IDs, aliases and friendly names.
func TestResolveComputerSelectorByIDAliasAndName(t *testing.T) {
	primary := computerEntry{ComputerID: "computer-primary", DesktopID: "primary", Role: "primary", WarmnessClass: "primary", State: "active"}
	laptop := computerEntry{ComputerID: "computer-laptop", DesktopID: "laptop", Name: "My Laptop", Role: "primary", WarmnessClass: "primary", State: "active"}
	studio := computerEntry{ComputerID: "computer-studio", DesktopID: "studio", Label: "Studio", Role: "primary", WarmnessClass: "premium_always_on", State: "stopped"}
	paper := computerEntry{ComputerID: "computer-paper", DesktopID: "paper", Role: "primary", WarmnessClass: "critical_protected", State: "active"}
	list := []computerEntry{primary, laptop, studio, paper}

	resolve := func(selector string, entries []computerEntry) (string, error) {
		got, err := resolveComputerSelector(selector, entries)
		return got.ComputerID, err
	}
	okCases := []struct {
		selector string
		list     []computerEntry
		want     string
	}{
		{"computer-laptop", list, "computer-laptop"},
		{"LAPTOP", list, "computer-laptop"},
		{"my laptop", list, "computer-laptop"},
		{"Studio", list, "computer-studio"},
		{"primary", list, "computer-primary"},
		{"personal", []computerEntry{primary, paper}, "computer-primary"},
		{"personal", []computerEntry{laptop, paper}, "computer-laptop"},
	}
	for _, tc := range okCases {
		got, err := resolve(tc.selector, tc.list)
		if err != nil {
			t.Fatalf("resolve(%q): %v", tc.selector, err)
		}
		if got != tc.want {
			t.Fatalf("resolve(%q) = %q, want %q", tc.selector, got, tc.want)
		}
	}

	// Ambiguous friendly name: fail closed and list every match.
	sharedA := computerEntry{ComputerID: "computer-shared-a", DesktopID: "shared", Role: "primary", WarmnessClass: "primary", State: "active"}
	sharedB := computerEntry{ComputerID: "computer-shared-b", DesktopID: "shared", Role: "primary", WarmnessClass: "primary", State: "stopped"}
	if _, err := resolve("shared", []computerEntry{sharedA, sharedB}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "ambiguous") ||
		!strings.Contains(err.Error(), "computer-shared-a") || !strings.Contains(err.Error(), "computer-shared-b") {
		t.Fatalf("ambiguous name error = %v", err)
	}
	// Ambiguous personal alias: two personal computers and no desktop named personal.
	laptop2 := computerEntry{ComputerID: "computer-laptop-2", DesktopID: "laptop-2", Role: "primary", WarmnessClass: "primary", State: "stopped"}
	if _, err := resolve("personal", []computerEntry{laptop, laptop2, paper}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "ambiguous") ||
		!strings.Contains(err.Error(), "computer-laptop") || !strings.Contains(err.Error(), "computer-laptop-2") {
		t.Fatalf("personal ambiguous error = %v", err)
	}
	// `primary` never falls back to an unrelated personal computer when no
	// primary desktop exists.
	if _, err := resolve("primary", []computerEntry{laptop, paper}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown") {
		t.Fatalf("primary without primary desktop error = %v", err)
	}
	// A protected primary desktop fails cleanly and does not pick a laptop.
	protectedPrimary := computerEntry{ComputerID: "computer-paper", DesktopID: "primary", Role: "primary", WarmnessClass: "critical_protected", State: "active"}
	if _, err := resolve("primary", []computerEntry{protectedPrimary, laptop}); err == nil ||
		!strings.Contains(strings.ToLower(err.Error()), "protected") || !strings.Contains(err.Error(), "computer-paper") {
		t.Fatalf("primary on protected desktop error = %v", err)
	}
	// Unknown name: fail closed and list what does exist.
	if _, err := resolve("no-such-computer", list); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown") ||
		!strings.Contains(err.Error(), "computer-primary") || !strings.Contains(err.Error(), "laptop") {
		t.Fatalf("unknown name error = %v", err)
	}
}

// D3: `choir use` saves the resolved ID, preserving the login and 0600 mode.
func TestChoirUseSavesDefaultComputerPreservingCredentials(t *testing.T) {
	credPath := isolateComputerEnv(t)
	var statusAuth string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/compute/status", func(w http.ResponseWriter, r *http.Request) {
		statusAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "computers": []map[string]any{
			computerJSON("computer-primary", "primary", "primary", "active"),
			computerJSON("computer-laptop", "laptop", "primary", "stopped"),
			computerJSON("computer-paper", "paper", "critical_protected", "active"),
		}})
	})
	useSrv := httptest.NewServer(mux)
	defer useSrv.Close()
	writeCreds(t, credPath, storedCredentials{
		Host: useSrv.URL, APIKey: "choir_sk_saved", KeyID: "ak_saved", Label: "my login", CreatedAt: "2026-12-01T00:00:00Z",
	}, 0o600)

	var out, errOut bytes.Buffer
	if code := run([]string{"use", "Laptop"}, &out, &errOut); code != 0 {
		t.Fatalf("choir use Laptop exit %d: %s", code, errOut.String())
	}
	if strings.Contains(out.String()+errOut.String(), "choir_sk_") {
		t.Fatalf("choir use printed the API key: %q %q", out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "computer-laptop") || !strings.Contains(out.String(), "laptop") {
		t.Fatalf("choir use output = %q", out.String())
	}
	if statusAuth != "Bearer choir_sk_saved" {
		t.Fatalf("computers list auth = %q", statusAuth)
	}
	creds, err := loadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if creds.DefaultComputer != "computer-laptop" || creds.APIKey != "choir_sk_saved" || creds.Host != useSrv.URL ||
		creds.KeyID != "ak_saved" || creds.Label != "my login" || creds.CreatedAt != "2026-12-01T00:00:00Z" {
		t.Fatalf("creds after use = %+v", creds)
	}
	info, err := os.Stat(credPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode = %v %v, want 0600", info, err)
	}
	dirInfo, _ := os.Stat(filepath.Dir(credPath))
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("credentials dir mode = %v, want 0700", dirInfo.Mode().Perm())
	}

	// `primary` resolves the desktop named primary even though laptop is also personal.
	out.Reset()
	errOut.Reset()
	if code := run([]string{"use", "primary"}, &out, &errOut); code != 0 {
		t.Fatalf("choir use primary exit %d: %s", code, errOut.String())
	}
	creds, _ = loadCredentials()
	if creds.DefaultComputer != "computer-primary" {
		t.Fatalf("default after primary = %q", creds.DefaultComputer)
	}
	// Saved JSON carries default_computer.
	raw, _ := os.ReadFile(credPath)
	if !strings.Contains(string(raw), `"default_computer": "computer-primary"`) {
		t.Fatalf("credentials file = %s", raw)
	}
}

// D4: an unknown or ambiguous `choir use` changes nothing.
func TestChoirUseRejectsUnknownAndAmbiguousWithoutWriting(t *testing.T) {
	credPath := isolateComputerEnv(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/compute/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "computers": []map[string]any{
			computerJSON("computer-a", "shared", "primary", "active"),
			computerJSON("computer-b", "shared", "primary", "stopped"),
		}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	writeCreds(t, credPath, storedCredentials{Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-old"}, 0o600)
	before, _ := os.ReadFile(credPath)

	var out, errOut bytes.Buffer
	if code := run([]string{"use", "shared"}, &out, &errOut); code == 0 {
		t.Fatalf("ambiguous choir use succeeded: %s", out.String())
	}
	if !strings.Contains(strings.ToLower(errOut.String()), "ambiguous") || !strings.Contains(errOut.String(), "computer-a") || !strings.Contains(errOut.String(), "computer-b") {
		t.Fatalf("ambiguous stderr = %q", errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"use", "missing"}, &out, &errOut); code == 0 {
		t.Fatalf("unknown choir use succeeded: %s", out.String())
	}
	if !strings.Contains(strings.ToLower(errOut.String()), "unknown") || !strings.Contains(errOut.String(), "computer-a") {
		t.Fatalf("unknown stderr = %q", errOut.String())
	}
	after, _ := os.ReadFile(credPath)
	if string(before) != string(after) {
		t.Fatalf("failed choir use rewrote credentials:\nbefore %s\nafter %s", before, after)
	}
	if creds, _ := loadCredentials(); creds.DefaultComputer != "computer-old" {
		t.Fatalf("default computer changed to %q", creds.DefaultComputer)
	}
}

// D4, D6: an explicit friendly name on a computer-targeted command resolves
// through the computers list and fails closed when ambiguous or unknown.
func TestComputerFlagResolvesFriendlyNameAndFailsClosed(t *testing.T) {
	credPath := isolateComputerEnv(t)
	_ = credPath
	var putHeaders []string
	var listHeaders []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/compute/status", func(w http.ResponseWriter, r *http.Request) {
		listHeaders = append(listHeaders, r.Header.Get("X-Choir-Computer"))
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "computers": []map[string]any{
			computerJSON("computer-primary", "primary", "primary", "active"),
			map[string]any{"computer_id": "computer-laptop", "desktop_id": "laptop", "name": "My Laptop", "role": "primary", "state": "active", "warmness_class": "primary"},
			computerJSON("computer-shared-a", "shared", "primary", "active"),
			computerJSON("computer-shared-b", "shared", "primary", "stopped"),
		}})
	})
	mux.HandleFunc("/api/files/", func(w http.ResponseWriter, r *http.Request) {
		putHeaders = append(putHeaders, r.Header.Get("X-Choir-Computer"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"operation":"updated"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv(hostEnvVar, srv.URL)
	t.Setenv(apiKeyEnvVar, "choir_sk_test")
	local := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(local, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := runFiles([]string{"put", "--computer", "My Laptop", "--local", local, "Reports/report.pdf"}, &out, &errOut); code != 0 {
		t.Fatalf("files put --computer friendly name exit %d: %s", code, errOut.String())
	}
	if len(putHeaders) != 1 || putHeaders[0] != "computer-laptop" {
		t.Fatalf("put headers = %v, want [computer-laptop]", putHeaders)
	}
	if len(listHeaders) != 1 || listHeaders[0] != "" {
		t.Fatalf("computers list headers = %v, want one empty target", listHeaders)
	}

	// Ambiguous: no write reaches the files route; the error lists both matches.
	putHeaders = nil
	out.Reset()
	errOut.Reset()
	if code := runFiles([]string{"put", "--computer", "shared", "--local", local, "Reports/report.pdf"}, &out, &errOut); code == 0 {
		t.Fatalf("ambiguous --computer succeeded: %s", out.String())
	}
	if len(putHeaders) != 0 {
		t.Fatalf("ambiguous selector still wrote files: %v", putHeaders)
	}
	if !strings.Contains(strings.ToLower(errOut.String()), "ambiguous") || !strings.Contains(errOut.String(), "computer-shared-a") || !strings.Contains(errOut.String(), "computer-shared-b") {
		t.Fatalf("ambiguous stderr = %q", errOut.String())
	}

	// Unknown: fail closed and list what exists.
	out.Reset()
	errOut.Reset()
	if code := runFiles([]string{"put", "--computer", "no-such", "--local", local, "Reports/report.pdf"}, &out, &errOut); code == 0 {
		t.Fatalf("unknown --computer succeeded: %s", out.String())
	}
	if !strings.Contains(strings.ToLower(errOut.String()), "unknown") || !strings.Contains(errOut.String(), "computer-primary") {
		t.Fatalf("unknown stderr = %q", errOut.String())
	}
}

// D6: with default_computer in credentials, files put needs zero target flags,
// and env overrides still win.
func TestFilesPutUsesDefaultComputerWithZeroFlags(t *testing.T) {
	credPath := isolateComputerEnv(t)
	var gotPaths, gotComputers, gotAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		gotComputers = append(gotComputers, r.Header.Get("X-Choir-Computer"))
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"operation":"updated"}`))
	}))
	defer srv.Close()
	writeCreds(t, credPath, storedCredentials{
		Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-default",
	}, 0o600)
	local := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(local, []byte("report bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := runFiles([]string{"put", "--local", local, "Reports/report.pdf"}, &out, &errOut); code != 0 {
		t.Fatalf("zero-flag files put exit %d: %s", code, errOut.String())
	}
	if len(gotPaths) != 1 || gotPaths[0] != "PUT /api/files/Reports/report.pdf" {
		t.Fatalf("requests = %v", gotPaths)
	}
	if gotComputers[0] != "computer-default" {
		t.Fatalf("X-Choir-Computer = %q, want computer-default", gotComputers[0])
	}
	if gotAuth[0] != "Bearer choir_sk_saved" {
		t.Fatalf("Authorization = %q", gotAuth[0])
	}

	// CHOIR_REPORTS_COMPUTER overrides the saved default (Reporter path).
	t.Setenv("CHOIR_REPORTS_COMPUTER", "computer-reports")
	out.Reset()
	errOut.Reset()
	if code := runFiles([]string{"put", "--local", local, "Reports/report.pdf"}, &out, &errOut); code != 0 {
		t.Fatalf("reports env files put exit %d: %s", code, errOut.String())
	}
	if gotComputers[1] != "computer-reports" {
		t.Fatalf("X-Choir-Computer with CHOIR_REPORTS_COMPUTER = %q", gotComputers[1])
	}
	// CHOIR_COMPUTER beats CHOIR_REPORTS_COMPUTER.
	t.Setenv("CHOIR_COMPUTER", "computer-env")
	out.Reset()
	errOut.Reset()
	if code := runFiles([]string{"put", "--local", local, "Reports/report.pdf"}, &out, &errOut); code != 0 {
		t.Fatalf("env files put exit %d: %s", code, errOut.String())
	}
	if gotComputers[2] != "computer-env" {
		t.Fatalf("X-Choir-Computer with CHOIR_COMPUTER = %q", gotComputers[2])
	}
}

// D7: `choir computers` lists the owners computers with markers.
func TestComputersCommandListsAndMarksDefault(t *testing.T) {
	credPath := isolateComputerEnv(t)
	srv := computeServer(t, []map[string]any{
		computerJSON("computer-primary", "primary", "primary", "active"),
		computerJSON("computer-paper", "paper", "critical_protected", "stopped"),
	}, nil)
	writeCreds(t, credPath, storedCredentials{
		Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-primary",
	}, 0o600)

	var out, errOut bytes.Buffer
	if code := run([]string{"computers"}, &out, &errOut); code != 0 {
		t.Fatalf("choir computers exit %d: %s", code, errOut.String())
	}
	text := out.String()
	if strings.Contains(text+errOut.String(), "choir_sk_") {
		t.Fatalf("choir computers printed the API key: %q", text)
	}
	for _, want := range []string{"computer-primary", "computer-paper", "primary", "critical_protected", "active", "stopped"} {
		if !strings.Contains(text, want) {
			t.Fatalf("choir computers output lacks %q:\n%s", want, text)
		}
	}
	var defaultLine, paperLine string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "computer-primary") {
			defaultLine = line
		}
		if strings.Contains(line, "computer-paper") {
			paperLine = line
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(defaultLine), "*") {
		t.Fatalf("default computer is not marked: %q", defaultLine)
	}
	if strings.HasPrefix(strings.TrimSpace(paperLine), "*") {
		t.Fatalf("non-default computer is marked: %q", paperLine)
	}
}

// D5: login selects a single personal computer, never a protected Paper
// computer, and preserves an existing default.
func TestLoginAutoSelectsSinglePersonalComputer(t *testing.T) {
	credPath := isolateCredentials(t)
	t.Setenv("CHOIR_COMPUTER", "")
	t.Setenv("CHOIR_REPORTS_COMPUTER", "")
	f := &fakeDeviceServer{
		states: []string{"approved"},
		computers: []map[string]any{
			computerJSON("computer-paper", "paper", "critical_protected", "active"),
			computerJSON("computer-mine", "primary", "primary", "active"),
		},
	}
	code, out, errOut := runLoginAgainst(t, f)
	if code != 0 {
		t.Fatalf("login exit %d: %s", code, errOut)
	}
	creds, err := loadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if creds.DefaultComputer != "computer-mine" {
		t.Fatalf("default_computer = %q, want computer-mine", creds.DefaultComputer)
	}
	if f.computerStatusCalls != 1 {
		t.Fatalf("compute status calls = %d, want 1", f.computerStatusCalls)
	}
	if !strings.Contains(errOut, "computer-mine") {
		t.Fatalf("login stderr did not print the selected computer: %s", errOut)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res["default_computer"] != "computer-mine" {
		t.Fatalf("login stdout default_computer = %v", res["default_computer"])
	}
	if strings.Contains(out+errOut, "choir_sk_new") {
		t.Fatalf("login printed the key: %s %s", out, errOut)
	}
	info, _ := os.Stat(credPath)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode = %v", info.Mode().Perm())
	}
}

func TestLoginDoesNotAutoSelectProtectedOrAmbiguous(t *testing.T) {
	t.Run("multiple personal computers", func(t *testing.T) {
		isolateCredentials(t)
		t.Setenv("CHOIR_COMPUTER", "")
		t.Setenv("CHOIR_REPORTS_COMPUTER", "")
		f := &fakeDeviceServer{
			states: []string{"approved"},
			computers: []map[string]any{
				computerJSON("computer-one", "one", "primary", "active"),
				computerJSON("computer-two", "two", "primary", "stopped"),
				computerJSON("computer-paper", "paper", "critical_protected", "active"),
			},
		}
		code, out, errOut := runLoginAgainst(t, f)
		if code != 0 {
			t.Fatalf("login exit %d: %s", code, errOut)
		}
		creds, _ := loadCredentials()
		if creds.DefaultComputer != "" {
			t.Fatalf("default_computer = %q, want none when ambiguous", creds.DefaultComputer)
		}
		if !strings.Contains(errOut, "choir use") || !strings.Contains(errOut, "computer-one") || !strings.Contains(errOut, "computer-two") {
			t.Fatalf("hint stderr = %s", errOut)
		}
		if strings.Contains(errOut, "computer-paper") {
			t.Fatalf("personal hint mentioned protected paper computer: %s", errOut)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(out), &res); err == nil {
			if v, ok := res["default_computer"]; ok && v != "" {
				t.Fatalf("login chose a default: %v", v)
			}
		}
	})
	t.Run("only protected paper computer", func(t *testing.T) {
		isolateCredentials(t)
		t.Setenv("CHOIR_COMPUTER", "")
		t.Setenv("CHOIR_REPORTS_COMPUTER", "")
		f := &fakeDeviceServer{
			states: []string{"approved"},
			computers: []map[string]any{
				computerJSON("computer-paper", "paper", "critical_protected", "active"),
				computerJSON("computer-platform", "platform", "public_platform", "active"),
			},
		}
		code, out, errOut := runLoginAgainst(t, f)
		if code != 0 {
			t.Fatalf("login exit %d: %s", code, errOut)
		}
		creds, _ := loadCredentials()
		if creds.DefaultComputer != "" {
			t.Fatalf("default_computer = %q, want none for protected computers", creds.DefaultComputer)
		}
		if !strings.Contains(errOut, "choir use") {
			t.Fatalf("hint stderr = %s", errOut)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(out), &res); err == nil {
			if v, ok := res["default_computer"]; ok && v != "" {
				t.Fatalf("login chose a protected default: %v", v)
			}
		}
	})
}

func TestLoginPreservesExistingDefaultComputerOnlyWhenInNewAccountList(t *testing.T) {
	t.Run("present in account list", func(t *testing.T) {
		credPath := isolateCredentials(t)
		f := &fakeDeviceServer{
			states: []string{"approved"},
			computers: []map[string]any{
				computerJSON("computer-kept", "kept", "primary", "active"),
				computerJSON("computer-other", "other", "primary", "stopped"),
			},
		}
		srv := httptest.NewServer(f.handler(t))
		defer srv.Close()
		writeCreds(t, credPath, storedCredentials{
			Host: srv.URL, APIKey: "choir_sk_old", KeyID: "ak_old", DefaultComputer: "computer-kept",
		}, 0o600)
		var out, errOut bytes.Buffer
		if code := run([]string{"login", "--host", srv.URL, "--label", "t"}, &out, &errOut); code != 0 {
			t.Fatalf("login exit %d: %s", code, errOut.String())
		}
		creds, _ := loadCredentials()
		if creds.DefaultComputer != "computer-kept" {
			t.Fatalf("default_computer = %q, want preserved computer-kept", creds.DefaultComputer)
		}
		if f.computerStatusCalls != 1 {
			t.Fatalf("compute status calls = %d, want 1 to verify membership", f.computerStatusCalls)
		}
	})
	t.Run("absent from account list is cleared and not blindly carried", func(t *testing.T) {
		credPath := isolateCredentials(t)
		f := &fakeDeviceServer{
			states: []string{"approved"},
			computers: []map[string]any{
				computerJSON("computer-other", "other", "primary", "active"),
				computerJSON("computer-paper", "paper", "critical_protected", "active"),
			},
		}
		srv := httptest.NewServer(f.handler(t))
		defer srv.Close()
		writeCreds(t, credPath, storedCredentials{
			Host: srv.URL, APIKey: "choir_sk_old", KeyID: "ak_old", DefaultComputer: "computer-kept",
		}, 0o600)
		var out, errOut bytes.Buffer
		if code := run([]string{"login", "--host", srv.URL, "--label", "t"}, &out, &errOut); code != 0 {
			t.Fatalf("login exit %d: %s", code, errOut.String())
		}
		creds, _ := loadCredentials()
		if creds.DefaultComputer != "computer-other" {
			t.Fatalf("default_computer = %q, want newly selectable computer-other", creds.DefaultComputer)
		}
		if !strings.Contains(errOut.String(), "computer-kept") || !strings.Contains(errOut.String(), "not in this account") {
			t.Fatalf("stderr did not report clearing the old default: %s", errOut.String())
		}
		if strings.Contains(out.String()+errOut.String(), "choir_sk_") {
			t.Fatalf("login printed the key: %s %s", out.String(), errOut.String())
		}
	})
}

func TestLoginSkipsAutoSelectionForComputerScopedKey(t *testing.T) {
	isolateCredentials(t)
	t.Setenv("CHOIR_COMPUTER", "")
	t.Setenv("CHOIR_REPORTS_COMPUTER", "")
	f := &fakeDeviceServer{
		states:          []string{"approved"},
		tokenComputerID: "computer-scoped",
		computers:       []map[string]any{computerJSON("computer-other", "other", "primary", "active")},
	}
	code, _, errOut := runLoginAgainst(t, f)
	if code != 0 {
		t.Fatalf("login exit %d: %s", code, errOut)
	}
	creds, _ := loadCredentials()
	if creds.DefaultComputer != "" {
		t.Fatalf("default_computer = %q, want none for a computer-scoped key", creds.DefaultComputer)
	}
	if f.computerStatusCalls != 0 {
		t.Fatalf("compute status calls = %d, want 0 for a computer-scoped key", f.computerStatusCalls)
	}
}

// B1: `choir paper` is the platform operator path. A saved personal
// default_computer or $CHOIR_REPORTS_COMPUTER must not be inherited: restart
// still reads the roster and posts to the platform computer.
func TestPaperRestartIgnoresSavedDefaultAndReportsComputer(t *testing.T) {
	credPath := isolateComputerEnv(t)
	var requests, headers []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+paperComputersRoute, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		headers = append(headers, r.Header.Get("X-Choir-Computer"))
		id := paperID1
		_ = json.NewEncoder(w).Encode(map[string]any{"computers": []map[string]string{{"computer_id": id}}})
	})
	mux.HandleFunc("POST "+paperComputersRoute+"/"+paperID1+"/restart", func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		headers = append(headers, r.Header.Get("X-Choir-Computer"))
		_, _ = w.Write([]byte(`{"outcome":"refreshed","receipt":"evt-r1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	writeCreds(t, credPath, storedCredentials{
		Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-personal",
	}, 0o600)
	t.Setenv("CHOIR_REPORTS_COMPUTER", "computer-personal")

	var out, errOut bytes.Buffer
	if code := run([]string{"paper", "restart", "--reason", "pick up the policy"}, &out, &errOut); code != 0 {
		t.Fatalf("paper restart exit %d: %s", code, errOut.String())
	}
	want := []string{"GET " + paperComputersRoute, "POST " + paperComputersRoute + "/" + paperID1 + "/restart"}
	if strings.Join(requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paper requests = %v, want %v", requests, want)
	}
	for i, h := range headers {
		if h != "" {
			t.Fatalf("paper request %d sent X-Choir-Computer %q", i, h)
		}
	}
}

// B2: computer-targeted commands put the resolved ComputerID in the URL
// path/body and in X-Choir-Computer, including for aliases/friendly names
// and a saved default_computer.
func TestComputerTargetResolvesInPathBodyAndHeader(t *testing.T) {
	listReply := map[string]any{
		"status": "ok",
		"computers": []map[string]any{
			computerJSON("computer-primary", "primary", "primary", "active"),
			map[string]any{"computer_id": "computer-laptop", "desktop_id": "laptop", "name": "My Laptop", "role": "primary", "state": "active", "warmness_class": "primary"},
		},
	}
	type seenReq struct {
		method, path, query, header, body string
	}
	for _, tc := range []struct {
		name      string
		defaultID string
		args      []string
		wantPath  string
		wantID    string
	}{
		{name: "explicit primary alias", args: []string{"computer", "status", "--computer", "primary"}, wantPath: "/api/computers/computer-primary/lifecycle/status", wantID: "computer-primary"},
		{name: "saved default stable id", defaultID: "computer-primary", args: []string{"computer", "status"}, wantPath: "/api/computers/computer-primary/lifecycle/status", wantID: "computer-primary"},
		{name: "saved default friendly name", defaultID: "laptop", args: []string{"computer", "status"}, wantPath: "/api/computers/computer-laptop/lifecycle/status", wantID: "computer-laptop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credPath := isolateComputerEnv(t)
			var seen []seenReq
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				seen = append(seen, seenReq{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header.Get("X-Choir-Computer"), body: string(raw)})
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/compute/status" {
					_ = json.NewEncoder(w).Encode(listReply)
					return
				}
				_, _ = w.Write([]byte(`{"state":"active"}`))
			}))
			defer srv.Close()
			writeCreds(t, credPath, storedCredentials{
				Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: tc.defaultID,
			}, 0o600)
			var out, errOut bytes.Buffer
			if code := run(tc.args, &out, &errOut); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut.String())
			}
			if len(seen) == 0 {
				t.Fatal("no requests")
			}
			last := seen[len(seen)-1]
			if last.path != tc.wantPath {
				t.Fatalf("path = %q, want %q (requests: %+v)", last.path, tc.wantPath, seen)
			}
			if last.header != tc.wantID {
				t.Fatalf("X-Choir-Computer = %q, want %q", last.header, tc.wantID)
			}
		})
	}

	t.Run("request body carries resolved id", func(t *testing.T) {
		credPath := isolateComputerEnv(t)
		var gotPath, gotHeader, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/compute/status" {
				_ = json.NewEncoder(w).Encode(listReply)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			gotPath, gotHeader, gotBody = r.Method+" "+r.URL.Path, r.Header.Get("X-Choir-Computer"), string(raw)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()
		writeCreds(t, credPath, storedCredentials{Host: srv.URL, APIKey: "choir_sk_saved"}, 0o600)
		var out, errOut bytes.Buffer
		if code := run([]string{"package", "request-force", "--computer", "laptop", "--release", "ABCDEF", "--note", "please"}, &out, &errOut); code != 0 {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		if gotPath != "POST /api/catalog/records/abcdef/force-request" {
			t.Fatalf("path = %q", gotPath)
		}
		if gotHeader != "computer-laptop" {
			t.Fatalf("X-Choir-Computer = %q", gotHeader)
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
			t.Fatalf("body = %q: %v", gotBody, err)
		}
		if body["computer_id"] != "computer-laptop" || body["note"] != "please" {
			t.Fatalf("body = %s", gotBody)
		}
	})

	t.Run("mcp tool resolves alias and saved default", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			defaultID string
			args      string
			wantID    string
		}{
			{name: "explicit alias", args: `{"computer":"primary"}`, wantID: "computer-primary"},
			{name: "saved default", defaultID: "laptop", args: `{}`, wantID: "computer-laptop"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				credPath := isolateComputerEnv(t)
				var seen []seenReq
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					seen = append(seen, seenReq{method: r.Method, path: r.URL.EscapedPath(), header: r.Header.Get("X-Choir-Computer")})
					if r.URL.Path == "/api/compute/status" {
						_ = json.NewEncoder(w).Encode(listReply)
						return
					}
					_, _ = w.Write([]byte(`{"state":"active"}`))
				}))
				defer srv.Close()
				writeCreds(t, credPath, storedCredentials{
					Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: tc.defaultID,
				}, 0o600)
				line := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"computer_status","arguments":` + tc.args + `}}`
				cliStdin = strings.NewReader(line + "\n")
				defer func() { cliStdin = os.Stdin }()
				var out, errOut bytes.Buffer
				if code := run([]string{"mcp"}, &out, &errOut); code != 0 {
					t.Fatalf("mcp exit %d: %s", code, errOut.String())
				}
				var found bool
				for _, req := range seen {
					if req.path == "/api/computers/"+tc.wantID+"/lifecycle/status" {
						found = true
						if req.header != tc.wantID {
							t.Fatalf("MCP path target header = %q, want %q", req.header, tc.wantID)
						}
					}
				}
				if !found {
					t.Fatalf("MCP did not request /api/computers/%s/lifecycle/status: %+v", tc.wantID, seen)
				}
			})
		}
	})
}

// B3: a degraded or partial /api/compute/status list must refuse selection
// and name resolution, reporting the server warning instead of "none".
func TestPartialOrDegradedComputerListFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		warnings []string
	}{
		{name: "degraded status", status: "degraded", warnings: []string{"current computer lookup failed", "user computer list unavailable"}},
		{name: "ok status with incomplete-list warning", status: "ok", warnings: []string{"user computer list unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credPath := isolateComputerEnv(t)
			var targetCalls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/compute/status" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": tc.status, "warnings": tc.warnings,
						"computers": []map[string]any{
							computerJSON("computer-primary", "primary", "primary", "active"),
						},
					})
					return
				}
				targetCalls++
				_, _ = w.Write([]byte(`{"state":"active"}`))
			}))
			defer srv.Close()
			writeCreds(t, credPath, storedCredentials{Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-old"}, 0o600)

			var out, errOut bytes.Buffer
			if code := run([]string{"computer", "status", "--computer", "primary"}, &out, &errOut); code == 0 {
				t.Fatalf("degraded list resolved computer: %s", out.String())
			}
			if !strings.Contains(errOut.String(), "user computer list unavailable") {
				t.Fatalf("stderr lacks the server warning: %q", errOut.String())
			}
			if strings.Contains(errOut.String(), "available: none") {
				t.Fatalf("stderr fell back to available: none: %q", errOut.String())
			}
			if targetCalls != 0 {
				t.Fatalf("degraded list still called the target route %d times", targetCalls)
			}

			out.Reset()
			errOut.Reset()
			if code := run([]string{"use", "primary"}, &out, &errOut); code == 0 {
				t.Fatalf("choir use accepted a degraded list: %s", out.String())
			}
			if !strings.Contains(errOut.String(), "user computer list unavailable") {
				t.Fatalf("choir use stderr lacks the warning: %q", errOut.String())
			}
			if creds, _ := loadCredentials(); creds.DefaultComputer != "computer-old" {
				t.Fatalf("choir use changed default on degraded list to %q", creds.DefaultComputer)
			}
		})
	}

	for _, tc := range []struct {
		name     string
		status   string
		warnings []string
	}{
		{name: "login degraded status", status: "degraded", warnings: []string{"user computer list unavailable"}},
		{name: "login ok with incomplete-list warning", status: "ok", warnings: []string{"user computer list unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateCredentials(t)
			t.Setenv("CHOIR_COMPUTER", "")
			t.Setenv("CHOIR_REPORTS_COMPUTER", "")
			f := &fakeDeviceServer{
				states:          []string{"approved"},
				computeStatus:   tc.status,
				computeWarnings: tc.warnings,
				computers:       []map[string]any{computerJSON("computer-mine", "primary", "primary", "active")},
			}
			code, out, errOut := runLoginAgainst(t, f)
			if code != 0 {
				t.Fatalf("login exit %d: %s", code, errOut)
			}
			creds, _ := loadCredentials()
			if creds.DefaultComputer != "" {
				t.Fatalf("login selected %q from an incomplete list", creds.DefaultComputer)
			}
			if !strings.Contains(errOut, "user computer list unavailable") {
				t.Fatalf("login stderr lacks the warning: %q", errOut)
			}
			var res map[string]any
			if err := json.Unmarshal([]byte(out), &res); err != nil {
				t.Fatal(err)
			}
			if _, ok := res["default_computer"]; ok {
				t.Fatalf("login reported default_computer from incomplete list: %v", res["default_computer"])
			}
		})
	}
}

// Polish 2: an env/flag-supplied API key never inherits the credentials
// file's saved default_computer.
func TestAPIKeyOverrideDoesNotSendSavedDefaultComputer(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(t *testing.T, srvURL, credPath string) []string
		key  string
	}{
		{
			name: "CHOIR_API_KEY",
			args: func(t *testing.T, srvURL, credPath string) []string {
				t.Setenv(apiKeyEnvVar, "choir_sk_override")
				return []string{"files", "put", "--host", srvURL, "--local", writeTempFile(t), "Reports/x.pdf"}
			},
			key: "choir_sk_override",
		},
		{
			name: "--api-key-file",
			args: func(t *testing.T, srvURL, credPath string) []string {
				return []string{"files", "put", "--host", srvURL, "--api-key-file", writeKeyFile(t, "choir_sk_file"), "--local", writeTempFile(t), "Reports/x.pdf"}
			},
			key: "choir_sk_file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credPath := isolateComputerEnv(t)
			var gotHeader, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotHeader = r.Header.Get("X-Choir-Computer")
				gotAuth = r.Header.Get("Authorization")
				_, _ = w.Write([]byte(`{"operation":"updated"}`))
			}))
			defer srv.Close()
			writeCreds(t, credPath, storedCredentials{
				Host: srv.URL, APIKey: "choir_sk_saved", DefaultComputer: "computer-saved",
			}, 0o600)
			var out, errOut bytes.Buffer
			if code := run(tc.args(t, srv.URL, credPath), &out, &errOut); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut.String())
			}
			if gotHeader != "" {
				t.Fatalf("override key sent credentials default X-Choir-Computer %q", gotHeader)
			}
			if gotAuth != "Bearer "+tc.key {
				t.Fatalf("Authorization = %q, want override key", gotAuth)
			}
		})
	}
}

func writeTempFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.bin")
	if err := os.WriteFile(path, []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
