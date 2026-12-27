package storagelifecycle

import (
	"fmt"
	"sort"

	"github.com/yusefmosiah/go-choir/internal/appdesk"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// physicalStoreForObjectKind maps the existing registration owner to the
// physical store it runs on today. The registration's Store field is a legacy
// label ("dolt"), not a physical claim.
func physicalStoreForObjectKind(owner string) string {
	switch owner {
	case objectgraph.OwnerVMStore:
		return PhysicalGuestSQLite
	case objectgraph.OwnerCorpusd:
		return PhysicalHostPostgresGraph
	default:
		// Reserved or unknown owner: do not guess a physical home.
		return PhysicalUnknown
	}
}

// Derive builds the current baseline from the existing registrations and
// manifests. It is pure and loads no runtime state beyond those registries.
func Derive() (Baseline, error) {
	entries := map[string]BaselineEntry{}
	add := func(e BaselineEntry) error {
		e.QueryKeys = copySorted(e.QueryKeys)
		e.Lifecycle = unclassifiedLifecycle(e)
		k := key(e.Family, e.Kind)
		if have, ok := entries[k]; ok {
			if sameFacts(e, have) {
				return nil
			}
			return fmt.Errorf("storagelifecycle: kind %s/%s derives twice with different facts", e.Family, e.Kind)
		}
		entries[k] = e
		return nil
	}
	derivedKeys := map[string][]string{}
	for _, fam := range objectgraph.DerivedKeyFamilies() {
		derivedKeys[string(fam.Kind)] = append(derivedKeys[string(fam.Kind)], fam.Name)
	}
	for kind := range derivedKeys {
		derivedKeys[kind] = copySorted(derivedKeys[kind])
	}
	for _, reg := range objectgraph.DefaultRegistry().AllKinds() {
		if err := add(BaselineEntry{
			Kind:             string(reg.Kind),
			Family:           FamilyObject,
			Source:           "objectgraph.DefaultRegistry",
			Custodian:        string(reg.Writer),
			Owner:            reg.Owner,
			LegacyStoreLabel: string(reg.Store),
			PhysicalStore:    physicalStoreForObjectKind(reg.Owner),
			IdentityMode:     string(reg.IdentityMode),
			Versioned:        reg.Versioned,
			OwnerEdits:       reg.OwnerEdits,
			Reserved:         reg.Reserved,
			Schema:           reg.Schema,
			QueryKeys:        derivedKeys[string(reg.Kind)],
		}); err != nil {
			return Baseline{}, err
		}
	}
	addPackage := func(src string, required []appdesk.Required) error {
		for _, r := range required {
			for _, kind := range r.Manifest.OwnedKinds {
				if err := add(BaselineEntry{
					Kind:             kind,
					Family:           FamilyObject,
					Source:           src,
					Custodian:        string(objectgraph.PackageDeskWriter(r.Package)),
					Owner:            "package:" + r.Package,
					LegacyStoreLabel: string(objectgraph.StoreTypeDolt),
					PhysicalStore:    PhysicalGuestSQLite,
					QueryKeys:        derivedKeys[kind],
				}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	required, err := appdesk.ImageRequired()
	if err != nil {
		return Baseline{}, fmt.Errorf("storagelifecycle: read image required packages: %w", err)
	}
	if err := addPackage("appdesk manifest", required); err != nil {
		return Baseline{}, err
	}
	if err := addPackage("appdesk manifest", appdesk.FirstPartyDesks()); err != nil {
		return Baseline{}, err
	}
	for _, k := range types.EventKinds() {
		decision := types.RetentionOf(k)
		if decision.Reason == "" || decision.Reason == "no decision recorded" {
			return Baseline{}, fmt.Errorf("storagelifecycle: event kind %s has no decision in types/event_retention.go", k)
		}
		if !validEventRetention[string(decision.Class)] {
			return Baseline{}, fmt.Errorf("storagelifecycle: event kind %s has unknown retention class %q", k, decision.Class)
		}
		if err := add(BaselineEntry{
			Kind:           string(k),
			Family:         FamilyEvent,
			Source:         "types/event_retention.go",
			PhysicalStore:  PhysicalGuestSQLite,
			EventRetention: string(decision.Class),
		}); err != nil {
			return Baseline{}, err
		}
	}
	out := Baseline{Version: BaselineVersion, Entries: make([]BaselineEntry, 0, len(entries))}
	for _, e := range entries {
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		if out.Entries[i].Family != out.Entries[j].Family {
			return out.Entries[i].Family < out.Entries[j].Family
		}
		return out.Entries[i].Kind < out.Entries[j].Kind
	})
	return out, nil
}
