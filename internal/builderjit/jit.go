// Package builderjit mints the builder VM's just-in-time runner registration (station BV3, re-aimed;
// docs/design/builder-jit-runner-2026-12-09.md). It runs on the HOST as root, reads the GitHub App's
// private key from a host-only file, and writes one single-use JIT config where the site's secrets
// disk picks it up. The key never leaves this process: it signs a short JWT, the JWT buys an
// installation token, the token buys the config. Standard library only.
//
// Nothing here prints, logs or returns a token, the JWT, the key or the config: an error names the
// step and the HTTP status, never a response body.
package builderjit

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Config is everything a mint needs; nothing in it is a secret (the key is a path).
type Config struct {
	APIBase       string // https://api.github.com
	Org           string
	AppID         int64
	RunnerGroupID int64
	Labels        []string
	WorkFolder    string
	NamePrefix    string // default "choir-builder"
	KeyFile       string // the App's private key, PEM, owner-only
	OutFile       string // absolute: where the encoded config goes
	IfAbsent      bool   // do nothing, and call nothing, when OutFile exists
	Now           func() time.Time
	HTTP          *http.Client
}

var orgRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)

const maxResponse = 1 << 20

func (c Config) validate() error {
	switch {
	case !orgRE.MatchString(c.Org):
		return errors.New("builderjit: the org name is not valid")
	case c.AppID <= 0:
		return errors.New("builderjit: the App id is not set")
	case c.RunnerGroupID <= 0:
		return errors.New("builderjit: the runner group id is not set")
	case len(c.Labels) == 0:
		return errors.New("builderjit: no labels")
	case !filepath.IsAbs(c.OutFile) || !filepath.IsAbs(c.KeyFile):
		return errors.New("builderjit: the key file and the output file must be absolute paths")
	case !strings.HasPrefix(c.APIBase, "https://") && !strings.HasPrefix(c.APIBase, "http://127.0.0.1"):
		return errors.New("builderjit: the API base must be https")
	}
	return nil
}

// Mint makes one JIT config and writes it atomically, mode 0400, to cfg.OutFile.
func Mint(cfg Config) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	if cfg.IfAbsent {
		if _, err := os.Lstat(cfg.OutFile); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("builderjit: cannot look at the output file: %w", underlying(err))
		}
	}
	now := time.Now
	if cfg.Now != nil {
		now = cfg.Now
	}
	cl := cfg.HTTP
	if cl == nil {
		cl = &http.Client{Timeout: 30 * time.Second}
	}
	key, err := readKey(cfg.KeyFile)
	if err != nil {
		return err
	}
	jwt, err := signJWT(key, cfg.AppID, now())
	if err != nil {
		return err
	}
	org := url.PathEscape(cfg.Org)

	var inst struct {
		ID int64 `json:"id"`
	}
	if err := call(cl, cfg.APIBase, "GET", "/orgs/"+org+"/installation", jwt, nil, 200, &inst); err != nil {
		return err
	}
	if inst.ID <= 0 {
		return errors.New("builderjit: the org's installation has no id")
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := call(cl, cfg.APIBase, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), jwt, nil, 201, &tok); err != nil {
		return err
	}
	if tok.Token == "" {
		return errors.New("builderjit: the access token response has no token")
	}
	prefix := cfg.NamePrefix
	if prefix == "" {
		prefix = "choir-builder"
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return errors.New("builderjit: no randomness")
	}
	body := map[string]any{
		"name":            fmt.Sprintf("%s-%d-%s", prefix, now().Unix(), hex.EncodeToString(rnd[:])),
		"runner_group_id": cfg.RunnerGroupID,
		"labels":          cfg.Labels,
	}
	if cfg.WorkFolder != "" {
		body["work_folder"] = cfg.WorkFolder
	}
	var out struct {
		Encoded string `json:"encoded_jit_config"`
	}
	if err := call(cl, cfg.APIBase, "POST", "/orgs/"+org+"/actions/runners/generate-jitconfig", tok.Token, body, 201, &out); err != nil {
		return err
	}
	if out.Encoded == "" {
		return errors.New("builderjit: the response has no encoded JIT config")
	}
	return writeAtomic(cfg.OutFile, []byte(out.Encoded))
}

func ownedBy(fi os.FileInfo, uid uint32) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uid
}

// underlying drops the path from an *os.PathError so a message carries the cause only.
func underlying(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func readKey(path string) (*rsa.PrivateKey, error) {
	euid := uint32(os.Geteuid()) // root in production: the key is the running user's own file
	// the directory first: owner-only, owned by the user, so no one else can swap the file
	dst, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dst.IsDir() || dst.Mode().Perm()&0o077 != 0 || !ownedBy(dst, euid) {
		return nil, errors.New("builderjit: the App key's directory must be a directory owned by the running user with no group or other access")
	}
	// the file by its own name, never through a link, and never opened if it is not a regular file (a FIFO would block)
	lst, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("builderjit: cannot look at the App key: %w", underlying(err))
	}
	if !lst.Mode().IsRegular() {
		return nil, fmt.Errorf("builderjit: the App key must be a regular file, not %v", lst.Mode().Type())
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("builderjit: cannot open the App key: %w", underlying(err))
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, errors.New("builderjit: cannot stat the App key")
	}
	if !os.SameFile(lst, st) || !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 || !ownedBy(st, euid) {
		return nil, fmt.Errorf("builderjit: the App key must be a regular file owned by the running user with mode 0400 or 0600, not %v", st.Mode())
	}
	raw, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, errors.New("builderjit: cannot read the App key")
	}
	blk, _ := pem.Decode(raw)
	if blk == nil {
		return nil, errors.New("builderjit: the App key is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
	}
	return nil, errors.New("builderjit: the App key is not an RSA private key")
}

func signJWT(key *rsa.PrivateKey, appID int64, now time.Time) (string, error) {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." +
		enc(map[string]any{"iss": fmt.Sprint(appID), "iat": now.Unix() - 60, "exp": now.Unix() + 540})
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("builderjit: cannot sign the JWT")
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// call makes one request. A status other than want refuses with the step and the status only.
func call(cl *http.Client, base, method, path, bearer string, body any, want int, into any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, strings.TrimRight(base, "/")+path, rd)
	if err != nil {
		return errors.New("builderjit: cannot build a request")
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "choir-builder-jit")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cl.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("builderjit: %s %s: %w", method, stepName(path), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return fmt.Errorf("builderjit: %s %s refused: HTTP %d", method, stepName(path), resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(into); err != nil {
		return fmt.Errorf("builderjit: %s %s: the response is not the expected JSON", method, stepName(path))
	}
	return nil
}

// stepName is the endpoint's shape, never its ids.
func stepName(path string) string {
	switch {
	case strings.HasSuffix(path, "/installation"):
		return "org installation"
	case strings.Contains(path, "/access_tokens"):
		return "installation access token"
	default:
		return "generate-jitconfig"
	}
}

// writeAtomic writes data to a new file in path's directory (0600 while open, O_EXCL), syncs it, makes
// it 0400, and renames it over path: a reader sees the old file or the whole new one.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	var rnd [6]byte
	rand.Read(rnd[:])
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+hex.EncodeToString(rnd[:])+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("builderjit: cannot create the temporary file: %w", underlying(err))
	}
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return errors.New("builderjit: cannot write the config")
	}
	if err := f.Chmod(0o400); err != nil {
		f.Close()
		return errors.New("builderjit: cannot set the mode")
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return errors.New("builderjit: cannot sync the config")
	}
	if err := f.Close(); err != nil {
		return errors.New("builderjit: cannot close the config")
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("builderjit: cannot replace the config: %w", underlying(err))
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
