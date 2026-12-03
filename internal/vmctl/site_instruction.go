package vmctl

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Home's instruction to a site (station M5, docs/design/multi-host-2026-12-02.md
// sections 2.2 and 5).
//
// A site's vmctl holds no authority. It starts, stops or receives a computer's
// data image only on an instruction from the home's vmctl: a request that
// carries a signed statement of what is asked, for which computer, at which
// admitted placement epoch, on which site. The signature is Ed25519 under the
// home's instruction key; the site holds only the public half, so a site that
// is compromised cannot instruct another site. The tunnel (N2) is the transport
// and authenticates nothing by itself: a request on it with no valid
// instruction is refused.
//
// What the signature covers: the operation, the method and the request URI
// (so a chunk's offset and the VM id cannot be altered), the SHA-256 of the
// body (so the credentials in a start cannot be swapped), the computer, the
// admitted epoch, the site that must act, a validity window and a nonce the
// site remembers (a replay inside the window is refused).

const (
	HeaderSiteInstruction    = "X-Choir-Site-Instruction"
	HeaderSiteInstructionSig = "X-Choir-Site-Instruction-Sig"

	// InstructionLifetime is how long a signed instruction is valid. Each
	// request signs its own, so a retry of a chunk is a new instruction.
	InstructionLifetime = 2 * time.Minute
	// instructionSkew is the clock difference the site tolerates between its
	// clock and home's.
	instructionSkew = 30 * time.Second
)

// SiteInstruction is the signed statement.
type SiteInstruction struct {
	Op             string `json:"op"`
	Method         string `json:"method"`
	URI            string `json:"uri"`
	ComputerID     string `json:"computer_id"`
	PlacementEpoch int64  `json:"placement_epoch"`
	Site           string `json:"site"`
	IssuedAt       int64  `json:"issued_at"`
	ExpiresAt      int64  `json:"expires_at"`
	Nonce          string `json:"nonce"`
	BodySHA256     string `json:"body_sha256"`
}

// InstructionError is a refusal of an instruction: Status is 401 for no valid
// instruction (absent, malformed, bad signature, expired, replayed) and 403
// for one that is valid but is not for this site or this operation.
type InstructionError struct {
	Status int
	Reason string
	Code   string
}

func (e *InstructionError) Error() string { return e.Reason }

// InstructionSigner is home's side: it holds the private key.
type InstructionSigner struct {
	key ed25519.PrivateKey
	now func() time.Time
}

// NewInstructionSigner returns a signer for key.
func NewInstructionSigner(key ed25519.PrivateKey) *InstructionSigner {
	return &InstructionSigner{key: key, now: time.Now}
}

// Sign marks req with an instruction for op on computerID at the admitted
// epoch, for the site `site`, over body (nil for none).
func (s *InstructionSigner) Sign(req *http.Request, op, computerID string, epoch int64, site string, body []byte) error {
	if s == nil || len(s.key) != ed25519.PrivateKeySize {
		return errors.New("no instruction key")
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	now := s.now()
	in := SiteInstruction{
		Op: op, Method: req.Method, URI: req.URL.RequestURI(), ComputerID: computerID,
		PlacementEpoch: epoch, Site: site,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(InstructionLifetime).Unix(),
		Nonce: hex.EncodeToString(nonce), BodySHA256: hex.EncodeToString(sum[:]),
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req.Header.Set(HeaderSiteInstruction, base64.RawURLEncoding.EncodeToString(raw))
	req.Header.Set(HeaderSiteInstructionSig, base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.key, raw)))
	return nil
}

// InstructionVerifier is a site's side: it holds the public key and its own
// site id. A verifier with no key refuses everything.
type InstructionVerifier struct {
	pub    ed25519.PublicKey
	siteID string
	now    func() time.Time
	// NotBefore refuses an instruction issued before this moment plus the clock
	// skew (the site's own start): the nonces seen are in memory ONLY, so a
	// restart forgets them, and an instruction captured before it must not be
	// replayable after it. Home signs with its clock and the site judges with its
	// own, so the skew is added: an instruction issued in the first 30 s after a
	// restart is refused and home signs a new one.
	NotBefore time.Time

	mu   sync.Mutex
	seen map[string]time.Time
}

// NewInstructionVerifier returns the verifier of the site siteID.
func NewInstructionVerifier(pub ed25519.PublicKey, siteID string) *InstructionVerifier {
	return &InstructionVerifier{pub: pub, siteID: siteID, now: time.Now, seen: make(map[string]time.Time)}
}

// Verify checks r (whose body is body) and returns the instruction. op is the
// operation the route performs.
func (v *InstructionVerifier) Verify(r *http.Request, op string, body []byte) (SiteInstruction, *InstructionError) {
	deny := func(status int, format string, args ...any) (SiteInstruction, *InstructionError) {
		return SiteInstruction{}, &InstructionError{Status: status, Reason: fmt.Sprintf(format, args...)}
	}
	if v == nil || len(v.pub) != ed25519.PublicKeySize || v.siteID == "" {
		return deny(http.StatusUnauthorized, "this site holds no home instruction key: it starts nothing")
	}
	rawB64, sigB64 := r.Header.Get(HeaderSiteInstruction), r.Header.Get(HeaderSiteInstructionSig)
	if rawB64 == "" || sigB64 == "" {
		return deny(http.StatusUnauthorized, "no instruction from home")
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(rawB64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigB64)
	if err1 != nil || err2 != nil || !ed25519.Verify(v.pub, raw, sig) {
		return deny(http.StatusUnauthorized, "the instruction is not signed by home")
	}
	var in SiteInstruction
	if err := json.Unmarshal(raw, &in); err != nil {
		return deny(http.StatusUnauthorized, "the instruction is malformed")
	}
	now := v.now()
	if now.Unix() > in.ExpiresAt+int64(instructionSkew/time.Second) || now.Unix() < in.IssuedAt-int64(instructionSkew/time.Second) ||
		in.ExpiresAt-in.IssuedAt > int64(InstructionLifetime/time.Second) || in.ExpiresAt < in.IssuedAt {
		return deny(http.StatusUnauthorized, "the instruction is outside its validity window")
	}
	sum := sha256.Sum256(body)
	if in.BodySHA256 != hex.EncodeToString(sum[:]) || in.Method != r.Method || in.URI != r.URL.RequestURI() {
		return deny(http.StatusUnauthorized, "the instruction does not cover this request")
	}
	if !v.NotBefore.IsZero() && in.IssuedAt < v.NotBefore.Add(instructionSkew).Unix() {
		e := &InstructionError{Status: http.StatusUnauthorized, Reason: "the instruction was issued before this site started; home signs a new one", Code: CodeIssuedBeforeStart}
		return SiteInstruction{}, e
	}
	if in.Op != op {
		return deny(http.StatusForbidden, "the instruction is for another operation")
	}
	if in.Site != v.siteID {
		return deny(http.StatusForbidden, "the instruction is for another site")
	}
	if in.ComputerID == "" || in.PlacementEpoch < 1 || in.Nonce == "" {
		return deny(http.StatusUnauthorized, "the instruction names no computer or epoch")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for n, until := range v.seen {
		if now.After(until) {
			delete(v.seen, n)
		}
	}
	if _, replay := v.seen[in.Nonce]; replay {
		return deny(http.StatusUnauthorized, "the instruction was already used")
	}
	v.seen[in.Nonce] = time.Unix(in.ExpiresAt, 0).Add(2 * instructionSkew)
	return in, nil
}

// LoadInstructionPrivateKey reads home's key: a PKCS#8 PEM Ed25519 key.
func LoadInstructionPrivateKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("instruction key: not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("instruction key: %w", err)
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("instruction key: not Ed25519")
	}
	return priv, nil
}

// LoadInstructionPublicKey reads the key a site trusts: a PKIX PEM Ed25519
// public key.
func LoadInstructionPublicKey(path string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(strings.TrimSpace(string(raw))))
	if block == nil {
		return nil, errors.New("instruction public key: not PEM")
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("instruction public key: %w", err)
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("instruction public key: not Ed25519")
	}
	return pub, nil
}

// Typed answer codes (vmctlErrorResponse.Code).
const (
	// CodeIssuedBeforeStart: the instruction predates this site's start plus the
	// skew; home signs a new one.
	CodeIssuedBeforeStart = "issued_before_start"
	// CodeBusy: the guest refused its planned-restart marker (it is working).
	CodeBusy = "busy"
)
