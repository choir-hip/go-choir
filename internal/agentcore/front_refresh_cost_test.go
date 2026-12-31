package agentcore

import (
	"errors"
	"testing"
	"time"
)

func TestFrontRefreshEmptySearch(t *testing.T) {
	rt := new(Runtime)
	scope := [2]string{"owner", "computer"}
	now := time.Unix(10000, 0)
	key := frontSearchKey{head: 2, cursor: 1, tail: "cast", prior: "reply", newest: now.Add(-2 * time.Hour)}
	calls := 0
	scan := func() (string, time.Time, error) { calls++; return "", now.Add(time.Hour), nil }
	check := func(s [2]string, k frontSearchKey, at time.Time, want int) {
		t.Helper()
		if ref, err := rt.searchFront(s, k, at, scan); ref != "" || err != nil || calls != want {
			t.Fatalf("ref=%q err=%v calls=%d want %d", ref, err, calls, want)
		}
	}
	check(scope, key, now, 1)
	check(scope, key, now.Add(time.Minute), 1)
	check([2]string{"another", "computer"}, key, now, 2)
	check([2]string{"owner", "another"}, key, now, 3)
	check(scope, key, now.Add(time.Hour), 4)
	check(scope, key, now.Add(-time.Minute), 5)
	key.head++
	check(scope, key, now, 6)
	key.cursor++
	check(scope, key, now, 7)
	key.prior = "new"
	check(scope, key, now, 8)
	key.tail = "different"
	check(scope, key, now, 9)
	key.newest = time.Time{}
	check(scope, key, now, 10)
	rt = new(Runtime)
	check(scope, key, now, 11)
	key.head++
	failed := errors.New("lookup failed")
	if _, err := rt.searchFront(scope, key, now, func() (string, time.Time, error) { return "", time.Time{}, failed }); err != failed {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		ref, err := rt.searchFront(scope, key, now, func() (string, time.Time, error) { return id, time.Time{}, nil })
		if err != nil || ref != id {
			t.Fatal(ref, err)
		}
	}
	check(scope, key, now, 12)
}
