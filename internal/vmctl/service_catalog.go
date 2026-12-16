package vmctl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Home's catalog reader (build plan I0.12, S5a1; F13).
//
// The file MUST be replaced atomically by its writer (nix: a store path behind a
// symlink, or write-then-rename): a catalog that decodes is authoritative and a
// valid but partial or skeleton file would remove services. The reader cannot
// tell a partial write that happens to be valid JSON from a deliberate one.
//
// The file named by VMCTL_SERVICE_CATALOG is written by home's nix and read
// ONCE, at start; there is no hot reload (a services change restarts vmctl).
// An unset variable or an absent file is an empty catalog: data, not a switch
// (the code always runs). Whatever else is wrong with the file, the reader
// returns a value and never fails the process: computers keep serving. The
// reading says what it found (Status) and only an AUTHORITATIVE reading may
// lead to a removal: a file that is absent, unreadable or corrupt is
// "I do not know what the catalog says", never "the catalog is empty".

// Reading statuses.
const (
	CatalogUnset       = "unset"       // VMCTL_SERVICE_CATALOG is not set
	CatalogAbsent      = "absent"      // the file does not exist
	CatalogUnreadable  = "unreadable"  // the path could not be opened or read
	CatalogCorrupt     = "corrupt"     // the bytes are not a catalog (bad top level, oversize, empty)
	CatalogUnavailable = "unavailable" // the sites it is checked against could not be read
	CatalogOK          = "ok"          // decoded; rows that failed are in Skipped
)

// MaxServiceCatalogBytes bounds the file. A real catalog is a few KiB.
const MaxServiceCatalogBytes = 1 << 20

// ServiceCatalogReading is the one status reading of the catalog.
type ServiceCatalogReading struct {
	Path    string
	Status  string
	Err     error // the reason, for every status but unset, absent and ok
	Entries []sc.CatalogEntry
	Skipped []sc.CatalogSkip
}

// Authoritative: the file decoded, so its entries are the whole truth (a
// catalog with no entries is then a deliberate empty one). Only such a
// reading may remove anything.
func (r ServiceCatalogReading) Authoritative() bool { return r.Status == CatalogOK }

// Line is the one log line that reports the reading.
func (r ServiceCatalogReading) Line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "vmctl: service catalog: status=%s entries=%d skipped=%d", r.Status, len(r.Entries), len(r.Skipped))
	if r.Err != nil {
		fmt.Fprintf(&b, " err=%q", r.Err.Error())
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "\nvmctl: service catalog: skipped row %d name=%q code=%s: %s", s.Index, s.Name, s.Code, s.Reason)
	}
	switch r.Status {
	case CatalogUnset, CatalogAbsent:
		b.WriteString(" (an empty catalog; no service action)")
	case CatalogOK:
	default:
		b.WriteString(" (NO SERVICE ACTION; computers are unaffected)")
	}
	return b.String()
}

// readCatalogFile reads the file once: the bytes, or a reading that says why not.
func readCatalogFile(path string) ([]byte, ServiceCatalogReading) {
	path = strings.TrimSpace(path)
	r := ServiceCatalogReading{Path: path}
	if path == "" {
		r.Status = CatalogUnset
		return nil, r
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		r.Status = CatalogAbsent
		return nil, r
	}
	if err != nil {
		r.Status, r.Err = CatalogUnreadable, err
		return nil, r
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxServiceCatalogBytes+1))
	if err != nil { // a directory fails here
		r.Status, r.Err = CatalogUnreadable, err
		return nil, r
	}
	if len(raw) > MaxServiceCatalogBytes {
		r.Status, r.Err = CatalogCorrupt, fmt.Errorf("the file is over %d bytes", MaxServiceCatalogBytes)
		return nil, r
	}
	return raw, r
}

func decodeCatalogReading(raw []byte, r ServiceCatalogReading, siteActive func(string) bool) ServiceCatalogReading {
	entries, skipped, err := sc.DecodeCatalog(raw, siteActive)
	if err != nil {
		r.Status, r.Err = CatalogCorrupt, err
		return r
	}
	r.Status, r.Entries, r.Skipped = CatalogOK, entries, skipped
	return r
}

// ReadServiceCatalog reads path once. siteActive says whether a site is an
// active site in `sites`; nil refuses every site. It never panics and never
// exits.
func ReadServiceCatalog(path string, siteActive func(string) bool) ServiceCatalogReading {
	raw, r := readCatalogFile(path)
	if r.Status != "" {
		return r
	}
	return decodeCatalogReading(raw, r, siteActive)
}

// ReadServiceCatalogWithSites is ReadServiceCatalog with the site check read
// from the store's sites: every active site, including home's own site (S5b).
// The file is read first, so a store error never masks the file's own status; a
// store that cannot list sites matters only for a file that decoded, and then
// nothing loads and nothing follows.
func ReadServiceCatalogWithSites(ctx context.Context, path, homeID string, sites func(context.Context) ([]placement.Site, error)) ServiceCatalogReading {
	raw, r := readCatalogFile(path)
	if r.Status != "" {
		return r
	}
	// The sites are read lazily, on the first row that needs them: a file that
	// does not decode, or has no rows, never asks.
	var active map[string]bool
	var sitesErr error
	check := func(id string) bool {
		if active == nil && sitesErr == nil {
			list, err := sites(ctx)
			if err != nil {
				sitesErr = fmt.Errorf("read sites: %w", err)
				return false
			}
			active = map[string]bool{}
			for _, s := range list {
				if s.State == placement.SiteActive {
					active[s.ID] = true
				}
			}
		}
		return active[id]
	}
	out := decodeCatalogReading(raw, r, check)
	if sitesErr != nil && out.Status == CatalogOK {
		// Rows were refused only because the sites could not be read: not a
		// statement about the catalog.
		return ServiceCatalogReading{Path: r.Path, Status: CatalogUnavailable, Err: sitesErr}
	}
	return out
}

// ServiceHome is what home holds for services after its start (S5a1): the one
// catalog reading and the way to reach a site. The placer needs the service
// store of S1 and the supervisor that acts on a tick is S5a2; neither runs at
// start, so home's behaviour with any catalog, empty or not, is unchanged.
type ServiceHome struct {
	Reading   ServiceCatalogReading
	Endpoints func(siteID string) (ServiceEndpoint, error)

	homeID string
	mu     sync.Mutex
	placer *ServicePlacer
}

// NewServiceHome reads the catalog once, logs the reading (loudly when it is
// not usable) and builds the endpoint factory. It never fails: whatever is
// wrong is in the reading, and computers serve regardless.
func NewServiceHome(ctx context.Context, path string, sites func(context.Context) ([]placement.Site, error), lookup siteLookup, homeID string, signer *InstructionSigner, logf func(string, ...any)) *ServiceHome {
	return NewServiceHomeWithLocal(ctx, path, sites, lookup, homeID, nil, signer, logf)
}

// NewServiceHomeWithLocal is NewServiceHome with home's local service endpoint
// wired so home supervises services placed on homeID directly (station S5b).
func NewServiceHomeWithLocal(ctx context.Context, path string, sites func(context.Context) ([]placement.Site, error), lookup siteLookup, homeID string, local ServiceEndpoint, signer *InstructionSigner, logf func(string, ...any)) *ServiceHome {
	h := &ServiceHome{homeID: homeID, Reading: ReadServiceCatalogWithSites(ctx, path, homeID, sites)}
	h.Endpoints = NewServiceSiteEndpointsWithLocal(lookup, homeID, local, signer)
	if logf != nil {
		switch h.Reading.Status {
		case CatalogUnset, CatalogAbsent, CatalogOK:
			logf("%s", h.Reading.Line())
		default:
			logf("<3>%s", h.Reading.Line())
		}
	}
	return h
}

// Placer is THE placer of this home: the first call builds it over store and
// every later call returns the same one, so its mutex serializes every pass
// (a placer built per call would serialize nothing).
func (h *ServiceHome) Placer(store ServiceStore, logf func(string, ...any)) *ServicePlacer {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.placer == nil {
		h.placer = &ServicePlacer{Store: store, Logf: logf, HomeID: h.homeID}
	}
	return h.placer
}
