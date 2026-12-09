package builderjit

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// BV3 re-aim failure list (the minting unit, against a fake GitHub API):
//
//	J-1 the App JWT: RS256 over the key, iss = the App id, iat 60 s back, exp within 10 min of now,
//	    and it verifies with the public key
//	J-2 the order and the endpoints: GET the org's installation (JWT), POST its access token (JWT),
//	    POST generate-jitconfig (the installation token), each with the Bearer scheme
//	J-3 the body: runner_group_id 3 (a number), the labels self-hosted, linux, x64 and the choir label, a
//	    unique name per mint, the work folder
//	J-4 the file: the encoded config exactly, mode 0400, in the directory, atomic (no temp file left, an
//	    old file replaced whole, never half), nothing written on a refusal
//	J-5 no secret in any output: the token, the JWT, the key and the config are in no error and no log
//	J-6 a 4xx or a 5xx at any step refuses with an error, and writes nothing
//	J-7 the key file must be a file only its owner reads (0400/0600), a key that is not an RSA key refuses
//	J-8 IfAbsent: a present file is left alone and the API is not called
//	J-9 a response with no encoded config refuses
const testConfig = "ZW5jb2RlZC1qaXQtY29uZmlnLXNlY3JldA=="

type fake struct {
	mu     sync.Mutex
	pub    *rsa.PublicKey
	calls  []string
	bodies map[string]map[string]any
	failAt string
	status int
	t      *testing.T
	jwt    string
	empty  bool
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	f.calls = append(f.calls, key)
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		f.t.Errorf("%s: authorization %q is not the Bearer scheme", key, "<redacted>")
	}
	tok := strings.TrimPrefix(auth, "Bearer ")
	if f.jwt == "" {
		f.jwt = tok // the first request carries the JWT, so a failure of that step can echo it
	}
	if f.failAt == key {
		w.WriteHeader(f.status)
		io.WriteString(w, `{"message":"boom `+tok+`"}`) // a server that echoes the token must not leak it through us
		return
	}
	body, _ := io.ReadAll(r.Body)
	if len(body) > 0 {
		m := map[string]any{}
		if err := json.Unmarshal(body, &m); err != nil {
			f.t.Errorf("%s: body is not json", key)
		}
		f.bodies[key] = m
	}
	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "GET /orgs/choir-hip/installation":
		io.WriteString(w, `{"id":777}`)
	case "POST /app/installations/777/access_tokens":
		if tok != f.jwt {
			f.t.Errorf("the token request does not carry the App JWT")
		}
		w.WriteHeader(201)
		io.WriteString(w, `{"token":"ghs_installation_token_secret"}`)
	case "POST /orgs/choir-hip/actions/runners/generate-jitconfig":
		if tok != "ghs_installation_token_secret" {
			f.t.Errorf("generate-jitconfig does not carry the installation token")
		}
		w.WriteHeader(201)
		if f.empty {
			io.WriteString(w, `{"runner":{"id":5}}`)
			return
		}
		io.WriteString(w, `{"runner":{"id":5},"encoded_jit_config":"`+testConfig+`"}`)
	default:
		w.WriteHeader(404)
	}
}

func setup(t *testing.T) (*fake, Config, *rsa.PrivateKey, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "key")
	os.Mkdir(keyDir, 0o700)
	keyPath := filepath.Join(keyDir, "app-key.pem")
	der := x509.MarshalPKCS1PrivateKey(priv)
	os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: der}), 0o400)
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o700)
	f := &fake{pub: &priv.PublicKey, bodies: map[string]map[string]any{}, t: t}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := Config{
		APIBase: srv.URL, Org: "choir-hip", AppID: 6132472, RunnerGroupID: 3,
		Labels: []string{"self-hosted", "linux", "x64", "choir-builder"}, WorkFolder: "_work",
		KeyFile: keyPath, OutFile: filepath.Join(out, "jit-config"), Now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		HTTP: srv.Client(),
	}
	return f, cfg, priv, out
}

func TestMintsAndWrites(t *testing.T) {
	f, cfg, priv, out := setup(t)
	if err := Mint(cfg); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /orgs/choir-hip/installation", "POST /app/installations/777/access_tokens", "POST /orgs/choir-hip/actions/runners/generate-jitconfig"}
	if strings.Join(f.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("J-2 calls %v", f.calls)
	}
	// J-1
	parts := strings.Split(f.jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", "<redacted>")
	}
	dec := func(s string) map[string]any {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		json.Unmarshal(b, &m)
		return m
	}
	if h := dec(parts[0]); h["alg"] != "RS256" || h["typ"] != "JWT" {
		t.Fatalf("J-1 header %v", h)
	}
	c := dec(parts[1])
	now := float64(1_800_000_000)
	if c["iss"] != "6132472" || c["iat"] != now-60 || c["exp"].(float64) > now+600 || c["exp"].(float64) <= now {
		t.Fatalf("J-1 claims %v", c)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&priv.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("J-1 signature: %v", err)
	}
	// J-3
	b := f.bodies["POST /orgs/choir-hip/actions/runners/generate-jitconfig"]
	if b["runner_group_id"] != float64(3) || b["work_folder"] != "_work" {
		t.Fatalf("J-3 body %v", b)
	}
	labels := b["labels"].([]any)
	if len(labels) != 4 || labels[0] != "self-hosted" || labels[1] != "linux" || labels[2] != "x64" || labels[3] != "choir-builder" {
		t.Fatalf("J-3 labels %v", labels)
	}
	name, _ := b["name"].(string)
	if !strings.HasPrefix(name, "choir-builder-") || len(name) < len("choir-builder-")+12 {
		t.Fatalf("J-3 name %q", name)
	}
	// J-4
	got, err := os.ReadFile(cfg.OutFile)
	if err != nil || string(got) != testConfig {
		t.Fatalf("J-4 content: %v", err)
	}
	st, _ := os.Stat(cfg.OutFile)
	if st.Mode().Perm() != 0o400 {
		t.Fatalf("J-4 mode %v", st.Mode())
	}
	ents, _ := os.ReadDir(out)
	if len(ents) != 1 {
		t.Fatalf("J-4 leftovers %v", ents)
	}
	// J-3 unique per mint; J-4 replaced whole
	f.calls = nil
	if err := Mint(cfg); err != nil {
		t.Fatal(err)
	}
	if n2 := f.bodies["POST /orgs/choir-hip/actions/runners/generate-jitconfig"]["name"]; n2 == name {
		t.Fatalf("J-3 the name repeats: %v", n2)
	}
	ents, _ = os.ReadDir(out)
	if len(ents) != 1 {
		t.Fatalf("J-4 leftovers after a replace %v", ents)
	}
}

func TestRefusals(t *testing.T) {
	for _, step := range []string{"GET /orgs/choir-hip/installation", "POST /app/installations/777/access_tokens", "POST /orgs/choir-hip/actions/runners/generate-jitconfig"} {
		for _, code := range []int{400, 401, 403, 404, 409, 422, 500, 503} {
			f, cfg, _, out := setup(t)
			f.failAt, f.status = step, code
			os.WriteFile(cfg.OutFile, []byte("old"), 0o400)
			err := Mint(cfg)
			if err == nil {
				t.Fatalf("J-6 %s %d: no error", step, code)
			}
			// J-5: the echoed token, the installation token, the config and the key are in no error
			for _, secret := range []string{f.jwt, "ghs_installation_token_secret", testConfig, "PRIVATE KEY"} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Fatalf("J-5 the error carries a secret: %v", err)
				}
			}
			if b, _ := os.ReadFile(cfg.OutFile); string(b) != "old" {
				t.Fatalf("J-6 %s %d: the file changed", step, code)
			}
			ents, _ := os.ReadDir(out)
			if len(ents) != 1 {
				t.Fatalf("J-6 leftovers %v", ents)
			}
		}
	}
}

func TestNoEncodedConfigRefuses(t *testing.T) {
	f, cfg, _, _ := setup(t)
	f.empty = true
	if err := Mint(cfg); err == nil { // J-9
		t.Fatal("J-9 no error")
	}
	if _, err := os.Stat(cfg.OutFile); err == nil {
		t.Fatal("J-9 a file was written")
	}
}

func TestKeyFileRefusals(t *testing.T) {
	_, cfg, _, _ := setup(t)
	os.Chmod(cfg.KeyFile, 0o444) // J-7
	if err := Mint(cfg); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("J-7 world-readable key: %v", err)
	}
	os.Chmod(cfg.KeyFile, 0o600)
	os.WriteFile(cfg.KeyFile, []byte("not a key"), 0o600)
	if err := Mint(cfg); err == nil || strings.Contains(err.Error(), "not a key") {
		t.Fatalf("J-7 junk key: %v", err)
	}
	cfg.KeyFile = cfg.KeyFile + ".missing"
	if err := Mint(cfg); err == nil {
		t.Fatal("J-7 missing key")
	}
}

// J-7 a key that is a symlink, a directory or a FIFO, or sits in a directory others can enter, is refused
// (a FIFO must not block the open).
func TestKeyFileKindsAndParent(t *testing.T) {
	_, cfg, _, _ := setup(t)
	dir := filepath.Dir(cfg.KeyFile)
	real := cfg.KeyFile
	link := filepath.Join(dir, "link.pem")
	os.Symlink(real, link)
	fifo := filepath.Join(dir, "fifo.pem")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub.pem")
	os.Mkdir(sub, 0o700)
	for name, path := range map[string]string{"symlink": link, "fifo": fifo, "directory": sub} {
		c := cfg
		c.KeyFile = path
		done := make(chan error, 1)
		go func() { done <- Mint(c) }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("J-7 %s: no error", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("J-7 %s: blocked", name)
		}
	}
	os.Chmod(dir, 0o755) // J-7 the parent directory must be owner-only
	if err := Mint(cfg); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("J-7 open parent: %v", err)
	}
	os.Chmod(dir, 0o700)
}

// J-4 a reader of the output file, running while a large replacement is written, sees the old content or the whole
// new content, never a part of it.
func TestWriteAtomicNeverShowsAPart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "jit-config")
	os.WriteFile(path, []byte("old"), 0o400)
	big := []byte(strings.Repeat("x", 32<<20))
	stop := make(chan struct{})
	bad := make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(path)
			if err == nil && string(b) != "old" && len(b) != len(big) {
				select {
				case bad <- "a partial file of " + fmt.Sprint(len(b)) + " bytes":
				default:
				}
				return
			}
		}
	}()
	if err := writeAtomic(path, big); err != nil {
		t.Fatal(err)
	}
	close(stop)
	select {
	case m := <-bad:
		t.Fatal(m)
	default:
	}
}

func TestIfAbsent(t *testing.T) {
	f, cfg, _, _ := setup(t)
	os.WriteFile(cfg.OutFile, []byte("present"), 0o400)
	cfg.IfAbsent = true
	if err := Mint(cfg); err != nil || len(f.calls) != 0 { // J-8
		t.Fatalf("J-8 %v %v", err, f.calls)
	}
	os.Remove(cfg.OutFile)
	if err := Mint(cfg); err != nil || len(f.calls) != 3 {
		t.Fatalf("J-8 absent: %v %v", err, f.calls)
	}
}

func TestConfigValidation(t *testing.T) {
	_, cfg, _, _ := setup(t)
	for name, mod := range map[string]func(*Config){
		"no org": func(c *Config) { c.Org = "" }, "bad org": func(c *Config) { c.Org = "a/b" },
		"no group": func(c *Config) { c.RunnerGroupID = 0 }, "no labels": func(c *Config) { c.Labels = nil },
		"no app": func(c *Config) { c.AppID = 0 }, "relative out": func(c *Config) { c.OutFile = "jit" },
	} {
		c := cfg
		mod(&c)
		if err := Mint(c); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
