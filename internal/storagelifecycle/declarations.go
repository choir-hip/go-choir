package storagelifecycle

import "slices"

// declarations holds explicit lifecycle declarations for new or changed kinds.
// Existing baseline kinds need none: unclassified means retain. A new or
// changed kind without an entry here fails Evaluate/TestCurrentBaselinePassesGate.
// Declarations never replace the registry, manifest, schema or event-retention
// authority: conflicting custodian, schema, derived query keys or event
// retention are refused by validateDeclaration.
var declarations = []Declaration{}

// Declarations returns a copy of the package's lifecycle declarations.
func Declarations() []Declaration {
	out := make([]Declaration, len(declarations))
	for i, d := range declarations {
		d.QueryKeys = slices.Clone(d.QueryKeys)
		out[i] = d
	}
	return out
}
