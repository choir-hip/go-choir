package auth

import "testing"

// BV2: both builder scopes are issuable by name, and the runner's scope is
// never part of a default (all or delegable) set.
func TestBuilderScopesAreIssuableButTheRunnersIsNeverDefault(t *testing.T) {
	for _, s := range []string{JobsScope, BuilderScope} {
		if !validScopes[s] {
			t.Fatalf("%s is not in validScopes", s)
		}
	}
	has := func(list []string, s string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	for name, list := range map[string][]string{"AllScopes": AllScopes(), "DelegableScopes": DelegableScopes()} {
		if !has(list, JobsScope) {
			t.Errorf("%s lacks %s", name, JobsScope)
		}
		if has(list, BuilderScope) {
			t.Errorf("%s holds %s: a key made by omission could claim jobs", name, BuilderScope)
		}
	}
	got := defaultKeyScopes(&APIKey{Scopes: []string{"admin"}})
	if has(got, BuilderScope) {
		t.Errorf("an admin key's default delegation holds %s", BuilderScope)
	}
	got = defaultKeyScopes(&APIKey{Scopes: []string{BuilderScope, "read:runtime"}})
	if has(got, BuilderScope) {
		t.Errorf("a builder key delegates its own scope by omission")
	}
}
