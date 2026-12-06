// Package servicecontract is the frozen contract of the service VM build plan
// (docs/design/service-vm-build-plan-2026-12-06.md, section I0): the types,
// bounds, ids, refusals, route table, launch digest, ceiling and catalog
// formats and the SQL text that the service VM stations (S1 to S6) are written
// against in parallel.
//
// It is a LEAF package: it imports only the standard library, so vmctl,
// vmmanager and placement can all import it without a cycle. It holds no
// behavior of any running program: nothing here is called by existing code,
// and the SQL it carries is text that no code path executes (S1 applies it).
// A later station adds a field only by an additive change that home and a
// site take in one commit (the site's decoder refuses unknown fields).
//
// The fakes (the in-memory site and the in-memory store) are in
// internal/vmctl, files service_endpoint_fake.go and service_store_fake.go,
// and are marked as fakes; they are not for production wiring.
package servicecontract
