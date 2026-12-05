package siteforward

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The wire contract between home's proxy and a site: what a signature covers,
// and what a site's verifier refuses before anything else looks at the request.

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// signed builds the request a site receives: the signed guest path under Prefix.
func signed(priv ed25519.PrivateKey, site, computer string, epoch int64, method, guestPath, query string, now time.Time, nonce string) *http.Request {
	h := http.Header{"X-Authenticated-User": {"u"}, "X-Authenticated-Email": {"u@example.invalid"}}
	Sign(priv, "", site, computer, epoch, method, guestPath, query, h, now, nonce)
	target := Prefix + guestPath
	if query != "" {
		target += "?" + query
	}
	r := httptest.NewRequest(method, target, nil)
	r.Header = h
	return r
}

func TestVerifyAcceptsWhatTheProxySigned(t *testing.T) {
	pub, priv := keys(t)
	now := time.Now()
	v := NewVerifier(pub, "site-a")
	f, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/a%2Fb", "x=1", now, "n1"))
	if ref != nil {
		t.Fatalf("refused: %+v", ref)
	}
	if f.ComputerID != "c1" || f.Epoch != 3 || f.Path != "/a%2Fb" || f.RawQuery != "x=1" {
		t.Fatalf("forward = %+v", f)
	}
}

func TestVerifyRefusesEverythingElse(t *testing.T) {
	pub, priv := keys(t)
	_, otherPriv := keys(t)
	now := time.Now()
	cases := map[string]func() *http.Request{
		"signed by another key":   func() *http.Request { return signed(otherPriv, "site-a", "c1", 3, "GET", "/x", "", now, "a1") },
		"signed for another site": func() *http.Request { return signed(priv, "site-b", "c1", 3, "GET", "/x", "", now, "a2") },
		"stale timestamp": func() *http.Request {
			return signed(priv, "site-a", "c1", 3, "GET", "/x", "", now.Add(-2*time.Minute), "a3")
		},
		"future timestamp": func() *http.Request {
			return signed(priv, "site-a", "c1", 3, "GET", "/x", "", now.Add(2*time.Minute), "a4")
		},
		"no signature": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "a5")
			r.Header.Del(HeaderSignature)
			return r
		},
		"epoch changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "a6")
			r.Header.Set(HeaderEpoch, "4")
			return r
		},
		"computer changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "a7")
			r.Header.Set(HeaderComputer, "c2")
			return r
		},
		"user changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "a8")
			r.Header.Set("X-Authenticated-User", "root")
			return r
		},
		"scopes added": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "a9")
			r.Header.Set("X-Authenticated-Scopes", "admin")
			return r
		},
		"query changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "q=1", now, "b1")
			r.URL.RawQuery = "q=2"
			return r
		},
		"method changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "b2")
			r.Method = "DELETE"
			return r
		},
		"path changed": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "b3")
			r.URL.Path = Prefix + "/y"
			return r
		},
		"not under the prefix": func() *http.Request {
			r := signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "b4")
			r.URL.Path = "/x"
			return r
		},
		"dot segments":         func() *http.Request { return signed(priv, "site-a", "c1", 3, "GET", "/a/../../status", "", now, "b5") },
		"encoded dot segments": func() *http.Request { return signed(priv, "site-a", "c1", 3, "GET", "/a/%2e%2e/status", "", now, "b6") },
		"epoch zero":           func() *http.Request { return signed(priv, "site-a", "c1", 0, "GET", "/x", "", now, "b7") },
	}
	v := NewVerifier(pub, "site-a")
	for name, mk := range cases {
		if f, ref := v.Verify(mk()); ref == nil {
			t.Errorf("%s: verified as %+v", name, f)
		} else if ref.Status != http.StatusForbidden && ref.Status != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, ref.Status)
		}
	}
}

func TestVerifyRefusesAReplayAndRemembersOnlyVerifiedNonces(t *testing.T) {
	pub, priv := keys(t)
	now := time.Now()
	v := NewVerifier(pub, "site-a")
	v.Now = func() time.Time { return now }
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "n")); ref != nil {
		t.Fatal(ref)
	}
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "n")); ref == nil {
		t.Fatal("a replayed nonce verified")
	}
	// A forged request that reuses a fresh nonce does not burn it.
	_, otherPriv := keys(t)
	if _, ref := v.Verify(signed(otherPriv, "site-a", "c1", 3, "GET", "/x", "", now, "m")); ref == nil {
		t.Fatal("forged request verified")
	}
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", now, "m")); ref != nil {
		t.Fatalf("a forger burned a real nonce: %+v", ref)
	}
}

func TestVerifierWithNoKeyRefusesEverything(t *testing.T) {
	_, priv := keys(t)
	for _, v := range []*Verifier{nil, NewVerifier(nil, "site-a"), NewVerifier(make(ed25519.PublicKey, 3), "site-a")} {
		if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", time.Now(), "n")); ref == nil || ref.Status != http.StatusForbidden {
			t.Fatalf("verifier %+v: %+v", v, ref)
		}
	}
}

// The nonces are in memory only: a request signed before this site started is
// refused, so a restart opens no replay window (the instruction verifier's rule).
func TestVerifierRefusesWhatWasSignedBeforeItStarted(t *testing.T) {
	pub, priv := keys(t)
	start := time.Now()
	v := NewVerifier(pub, "site-a")
	v.NotBefore = start
	at := start.Add(10 * time.Second)
	v.Now = func() time.Time { return at }
	_, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", start.Add(-5*time.Second), "n1"))
	if ref == nil || ref.Kind != KindStarting || ref.Status != http.StatusServiceUnavailable {
		t.Fatalf("signed before start: %+v", ref)
	}
	at = start.Add(time.Minute)
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", start.Add(45*time.Second), "n2")); ref != nil {
		t.Fatalf("signed after start+skew: %+v", ref)
	}
}

func TestNonceSetPrunesByTimeAndStaysBounded(t *testing.T) {
	s := &nonceSet{max: 100, m: map[string]time.Time{}}
	now := time.Now()
	for i := 0; i < 100; i++ {
		if !s.add(string(rune('a'+i%26))+time.Duration(i).String(), now, time.Minute) {
			t.Fatalf("refused nonce %d under the cap", i)
		}
	}
	if s.add("overflow", now, time.Minute) {
		t.Fatal("a full window accepted another nonce")
	}
	if !s.add("later", now.Add(2*time.Minute), time.Minute) || len(s.m) != 1 || len(s.order) != 1 {
		t.Fatalf("expired nonces were not dropped: %d %d", len(s.m), len(s.order))
	}
	if s.add("later", now.Add(2*time.Minute), time.Minute) {
		t.Fatal("a replay was accepted")
	}
}

// The boundary is inclusive: a request signed at exactly NotBefore plus the skew
// is still refused (the clocks of home and the site may differ by the skew).
func TestVerifierRefusesWhatWasSignedAtExactlyTheBoundary(t *testing.T) {
	pub, priv := keys(t)
	start := time.Unix(time.Now().Unix(), 0)
	v := NewVerifier(pub, "site-a")
	v.NotBefore = start
	v.Now = func() time.Time { return start.Add(40 * time.Second) }
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", start.Add(Skew), "e1")); ref == nil || ref.Kind != KindStarting {
		t.Fatalf("signed at exactly start+skew: %+v", ref)
	}
	if _, ref := v.Verify(signed(priv, "site-a", "c1", 3, "GET", "/x", "", start.Add(Skew+time.Second), "e2")); ref != nil {
		t.Fatalf("signed one second after the boundary: %+v", ref)
	}
}
