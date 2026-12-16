package servicecontract

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Persistence values (I0.12). Only "cache" loads in slice 1.
const (
	PersistenceCache = "cache"
	PersistenceKept  = "kept"
)

// Desired values of a catalog entry and of service_state.desired.
const (
	DesiredRunning = "running"
	DesiredStopped = "stopped"
)

// CatalogFile is the document: {"schema":1,"services":[...]}.
type CatalogFile struct {
	Schema   int            `json:"schema"`
	Services []CatalogEntry `json:"services"`
}

// CatalogEntry is one row of the catalog home's nix writes
// (VMCTL_SERVICE_CATALOG). Every field is required: a row that lacks any key
// (reach included) is skipped as invalid_launch.
type CatalogEntry struct {
	Name        string              `json:"name"`
	Image       string              `json:"image"` // the 32-character release id
	Site        string              `json:"site"`  // an active site in `sites`
	VCPU        int                 `json:"vcpu"`
	MemMiB      int                 `json:"mem_mib"`
	DiskGiB     int                 `json:"disk_gib"`
	GuestPort   int                 `json:"guest_port"`
	Persistence string              `json:"persistence"`            // "cache"; "kept" is refused (no mover)
	Reach       ServiceReach        `json:"reach"`                  // revision 7
	HTTPIngress *ServiceHTTPIngress `json:"http_ingress,omitempty"` // optional S7 inbound HTTP serving port
	Desired     string              `json:"desired"`                // slice 1: "running" only ("stopped" is stopped_not_supported)
}

// Launch is the ServiceLaunch home sends for this entry.
func (e CatalogEntry) Launch() ServiceLaunch {
	return ServiceLaunch{Name: e.Name, ImageID: e.Image, VCPU: e.VCPU, MemMiB: e.MemMiB, DiskGiB: e.DiskGiB, GuestPort: e.GuestPort, Reach: e.Reach, HTTPIngress: e.HTTPIngress.Clone()}
}

// Validate is the launch's Validate plus the catalog-only fields.
func (e CatalogEntry) Validate(siteActive func(string) bool) error {
	if err := e.Launch().Validate(); err != nil {
		return err
	}
	switch e.Persistence {
	case PersistenceCache:
	case PersistenceKept:
		return Refuse(CodeKeptNotSupported, "service %s asks for persistence \"kept\": there is no mover yet", e.Name)
	default:
		return Refuse(CodeInvalidLaunch, "service %s: persistence %q is not \"cache\"", e.Name, clip(e.Persistence))
	}
	switch e.Desired {
	case DesiredRunning:
	case DesiredStopped:
		// Slice 1: a service is stopped by REMOVING its entry (tombstone, one
		// service_stop with a floor); re-adding it revives the row at epoch+1 and
		// the start at that epoch passes the state machine. A catalog "stopped"
		// would leave a floor that nothing in slice 1 can end (EnsureService never
		// bumps and there is no operator epoch), so it is refused like "kept".
		return Refuse(CodeStoppedNotSupported, "service %s: desired \"stopped\" is not supported; remove the entry to stop the service", e.Name)
	default:
		return Refuse(CodeInvalidLaunch, "service %s: desired %q is not running", e.Name, clip(e.Desired))
	}
	if e.Site == "" || siteActive == nil || !siteActive(e.Site) {
		return Refuse(CodeInvalidLaunch, "service %s: site %q is not an active site", e.Name, clip(e.Site))
	}
	return nil
}

// CatalogSkip is a row that did not load, and why.
type CatalogSkip struct {
	Index  int // position in "services"
	Name   string
	Code   string
	Reason string
}

// DecodeCatalog reads the catalog. A bad top level (not an object, a schema
// other than 1, an unknown or repeated top-level key, "services" not an array,
// trailing data) loads nothing and returns an error. A bad row (Validate
// fails, an unknown or repeated field, a repeated name, an inactive site) is
// skipped and reported, never fatal: the other rows load. A missing "services"
// is an empty catalog. A repeated JSON key anywhere, even inside one row, is a
// bad top level (OPEN POINT, lead: the stricter reading; the plan says a bad
// row is skipped, but a repeated key means a corrupt file, not a bad row).
// A nil siteActive refuses every site.
// The caller treats an unreadable or missing FILE itself: unreadable loads
// nothing, missing is an empty catalog (data, not a switch).
func DecodeCatalog(data []byte, siteActive func(string) bool) ([]CatalogEntry, []CatalogSkip, error) {
	var top struct {
		Schema   int             `json:"schema"`
		Services json.RawMessage `json:"services"`
	}
	if err := DecodeStrict(data, &top); err != nil {
		return nil, nil, err
	}
	if top.Schema != 1 {
		return nil, nil, Refuse(CodeInvalidLaunch, "catalog: schema must be 1")
	}
	// "services" absent is an empty catalog; present it must be an array
	// (null, an object or a scalar is a bad top level and loads nothing).
	var rows []json.RawMessage
	if len(top.Services) != 0 {
		if err := json.Unmarshal(top.Services, &rows); err != nil || rows == nil {
			return nil, nil, Refuse(CodeInvalidLaunch, "catalog: services must be an array")
		}
	}
	var out []CatalogEntry
	var skipped []CatalogSkip
	seen := map[string]bool{}
	seenHostPorts := map[string]map[int]string{}
	for i, raw := range rows {
		skip := func(name, code, reason string) {
			skipped = append(skipped, CatalogSkip{Index: i, Name: clip(name), Code: code, Reason: reason})
		}
		var e CatalogEntry
		if err := decodeRow(raw, &e); err != nil {
			skip(e.Name, CodeOf(err), err.Error())
			continue
		}
		if err := e.Validate(siteActive); err != nil {
			skip(e.Name, CodeOf(err), err.Error())
			continue
		}
		if seen[e.Name] {
			skip(e.Name, CodeInvalidLaunch, "the name is repeated; the first row is kept")
			continue
		}
		if e.HTTPIngress != nil {
			if seenHostPorts[e.Site] == nil {
				seenHostPorts[e.Site] = map[int]string{}
			}
			if prev, dup := seenHostPorts[e.Site][e.HTTPIngress.HostPort]; dup {
				skip(e.Name, CodeInvalidLaunch, fmt.Sprintf("http_ingress.host_port %d on site %s overlaps with %s", e.HTTPIngress.HostPort, e.Site, prev))
				continue
			}
			seenHostPorts[e.Site][e.HTTPIngress.HostPort] = e.Name
		}
		seen[e.Name] = true
		out = append(out, e)
	}
	return out, skipped, nil
}

var catalogKeys = []string{"name", "image", "site", "vcpu", "mem_mib", "disk_gib", "guest_port", "persistence", "reach", "desired"}

func decodeRow(raw json.RawMessage, e *CatalogEntry) error {
	raw = bytes.TrimSpace(raw)
	if err := DecodeStrict(raw, e); err != nil {
		return err
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &present); err != nil {
		return Refuse(CodeInvalidLaunch, "catalog row is not an object")
	}
	for _, k := range catalogKeys {
		if _, ok := present[k]; !ok {
			return Refuse(CodeInvalidLaunch, "catalog row lacks %q: every field is required", k)
		}
	}
	return nil
}
