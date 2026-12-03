package platform

import (
	"crypto/ed25519"
	"encoding/base64"
	"net"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// GuestRig exposes the boot rig to the external test package (platform_test),
// which can import the guest's own code (internal/selfdev imports platform, so an
// in-package test could not): the guest's verifiers run over what the real
// handlers return.
type GuestRig struct {
	r *bootRig
	t *testing.T
}

func NewGuestRig(t *testing.T, sites ...string) *GuestRig {
	t.Helper()
	g := &GuestRig{r: newBootRig(t, sites...), t: t}
	g.r.f.addSites(t, sites...)
	return g
}

func (g *GuestRig) ComputerID() string { return g.r.f.computerID }
func (g *GuestRig) HomeURL() string    { return g.r.front.URL }
func (g *GuestRig) SiteURL(site string) string {
	return g.r.sites[site].relay.URL
}
func (g *GuestRig) Store() *placement.Store { return g.r.f.places }

// PlaceHome is the state of every production computer: placed on home, epoch 1,
// with its tape's first event.
func (g *GuestRig) PlaceHome() {
	g.r.f.seedHead(g.t, g.r.f.computerID)
	g.r.f.place(g.t)
}

// Envelope mints the bootstrap envelope the host hands a guest started at epoch
// on site, encoded as the guest's file holds it.
func (g *GuestRig) Envelope(epoch int64, site, realization string) string {
	g.t.Helper()
	env, _, err := g.r.f.service.mintEnvelope(g.r.f.ctx, g.r.f.computerID, realization, "issue-"+realization, time.Time{}, time.Now().UTC().Add(4*time.Minute),
		placement.Admission{Present: true, Epoch: epoch, Site: site})
	if err != nil {
		g.t.Fatal(err)
	}
	raw, err := computerevent.CanonicalJSON(env)
	if err != nil {
		g.t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// NextAppend is the guest's next accepted event on top of head.
func (g *GuestRig) NextAppend(head computerevent.Head) computerevent.CASRequest {
	g.t.Helper()
	return accepted(g.t, head, AuthorityPlatformUpdate, "", digestOf('c'), nil, digestOf('0'))
}

// AsHomeGuest makes the rig's front door the door of a guest ON HOME (a call that
// is not the relay ingress's: the rig otherwise declares loopback to be the
// ingress). It returns the restore.
func (g *GuestRig) AsHomeGuest() func() {
	return guestident.SetIngressIPForTest(net.ParseIP("10.9.9.9"))
}

// ReceiptKeys resolves the key the fixture's event CAS signs head receipts with:
// what the guest's key resolver resolves in production.
func (g *GuestRig) ReceiptKeys() computerevent.KeyResolver {
	return platformTestKeyResolver{key: g.r.f.cas.signingKey.PrivateKey.Public().(ed25519.PublicKey)}
}
