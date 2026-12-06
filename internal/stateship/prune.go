package stateship

import "sort"

// PruneDelete returns the identifiers to delete from entries: everything but the
// last received snapshot of each of the fourHourly most recent four-hour windows
// that hold one, and of each of the daily most recent days that hold one
// (UTC). The newest snapshot is always kept. Identifiers that are not
// identifiers are never returned.
func PruneDelete(entries []completeEntry, fourHourly, daily int) []string {
	type item struct {
		id  string
		t   int64
		seq int64
	}
	var items []item
	for _, e := range entries {
		// a pinned snapshot is not a candidate and is not counted
		if !ValidID(e.ID) || e.Pinned {
			continue
		}
		items = append(items, item{e.ID, e.At.Unix(), e.Seq})
	}
	// newest first by the order of receipt, never by a clock: after a clock
	// step the newest is still the one received last
	sort.Slice(items, func(i, j int) bool { return items[i].seq > items[j].seq })
	keep := map[string]bool{}
	if len(items) > 0 {
		keep[items[0].id] = true
	}
	take := func(window int64, n int) {
		seen := map[int64]bool{}
		for _, it := range items {
			k := it.t / window
			if seen[k] {
				continue
			}
			if len(seen) >= n {
				break
			}
			seen[k] = true
			keep[it.id] = true
		}
	}
	take(4*3600, fourHourly)
	take(24*3600, daily)
	var del []string
	for _, it := range items {
		if !keep[it.id] {
			del = append(del, it.id)
		}
	}
	sort.Strings(del)
	return del
}
