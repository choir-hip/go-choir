// Package messagekinds holds no code. Its tests are station G10's enumeration
// of every message kind against the four checks of docs/learning-engine.md
// section 17 (a forecast; another party settles it; the result returns to the
// sender; it moves trust). The table is in table_test.go, the tests in
// kinds_test.go. The package is test-only so that it can name symbols of
// internal/agentcore, internal/lease and the rest without any of them
// importing it and without widening an API for a test.
package messagekinds
