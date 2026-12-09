package siterelay

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// What the ingress accepted. Until this file the ingress logged refusals only,
// so the traffic that filled a site's replay memory could not be counted
// (docs/problems/the-relay-replay-memory-refuses-a-sites-snapshot-2026-12-07.md).
//
// Each request that has passed the site, key and state checks is counted,
// accepted or refused, under (site, guest, route pattern). The guest is the
// address the relay attests (Verified.Guest); the route pattern is the
// allowlist row that matched ("PUT /path/"), never the raw path, so an id in
// a path never reaches a log line; a route the door does not relay is
// "(not relayed)". Once a minute, for each site that had any traffic in the
// window, one line gives the totals, the five busiest pairs, every pair that
// was refused (however quiet) and the replay memory's live size and cap. A
// refused route the table names on purpose (ClosedRoutePattern) carries its
// own fixed label; any other is "(not relayed)".
//
// Memory is constant: at most statsMaxPairs pairs per site per window, the
// rest folded into "other"; at most maxNonceSites sites (the same bound as the
// replay memory's, a site is counted only after its key and state passed).
// The line is written by the first request after the minute is over, so a
// final quiet window is written by the next request that arrives.
const (
	statsWindow   = time.Minute
	statsMaxPairs = 64
	statsTop      = 5
)

// canonicalGuest is the one spelling of a guest address the replay memory and
// the counters key on: parsed once, IPv4-mapped IPv6 unmapped, so two
// spellings of one address are one guest. VerifyHeaders has already refused
// anything net.ParseIP does not parse (proto.go), so the value is an address
// and nothing else; the parse here makes that true by construction for the
// key. Its length is at most 39 bytes (a full IPv6 text form; IPv4 at most 15),
// which the memory arithmetic in nonce.go counts.
func canonicalGuest(s string) (string, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return "", false
	}
	return a.Unmap().String(), true
}

type statsPair struct{ guest, route string }

type statsCount struct{ accepted, refused int }

type siteStats struct {
	total      statsCount
	other      statsCount
	pairs      map[statsPair]*statsCount
	live, capN int
}

type ingressStats struct {
	mu      sync.Mutex
	service int
	logf    func(format string, args ...any)
	start   time.Time // zero: no window open
	sites   map[string]*siteStats
}

func newIngressStats(service int, logf func(format string, args ...any)) *ingressStats {
	return &ingressStats{service: service, logf: logf, sites: map[string]*siteStats{}}
}

// record counts one request received at now. live and capN are the site's
// replay memory after the request.
func (s *ingressStats) record(site, guest, route string, accepted bool, live, capN int, now time.Time) {
	s.mu.Lock()
	lines := s.flushLocked(now)
	s.recordLocked(site, guest, route, accepted, live, capN, now)
	s.mu.Unlock()
	s.write(lines)
}

func (s *ingressStats) recordLocked(site, guest, route string, accepted bool, live, capN int, now time.Time) {
	if s.start.IsZero() {
		s.start = now
	}
	st := s.sites[site]
	if st == nil {
		if len(s.sites) >= maxNonceSites {
			return
		}
		st = &siteStats{pairs: map[statsPair]*statsCount{}}
		s.sites[site] = st
	}
	if capN > 0 { // a refusal before the replay memory is asked leaves the last reading
		st.live, st.capN = live, capN
	}
	var c *statsCount
	if p := (statsPair{guest, route}); st.pairs[p] != nil {
		c = st.pairs[p]
	} else if len(st.pairs) < statsMaxPairs {
		c = &statsCount{}
		st.pairs[p] = c
	} else {
		c = &st.other
	}
	if accepted {
		c.accepted++
		st.total.accepted++
	} else {
		c.refused++
		st.total.refused++
	}
}

// flush writes the lines of a window that is over at now.
func (s *ingressStats) flush(now time.Time) {
	s.mu.Lock()
	lines := s.flushLocked(now)
	s.mu.Unlock()
	s.write(lines)
}

// write logs lines built under the lock; the logger may block (a full pipe
// to the journal) and must not stall the requests that are being counted.
func (s *ingressStats) write(lines []string) {
	for _, l := range lines {
		s.logf("%s", l)
	}
}

// flushLocked closes the window if it is over and returns its lines.
func (s *ingressStats) flushLocked(now time.Time) (lines []string) {
	if s.start.IsZero() || now.Sub(s.start) < statsWindow {
		return nil
	}
	secs := int(now.Sub(s.start) / time.Second)
	names := make([]string, 0, len(s.sites))
	for n := range s.sites {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		st := s.sites[n]
		if st.total.accepted+st.total.refused == 0 {
			continue
		}
		type kv struct {
			p statsPair
			c statsCount
		}
		all := make([]kv, 0, len(st.pairs))
		for p, c := range st.pairs {
			all = append(all, kv{p, *c})
		}
		sort.Slice(all, func(i, j int) bool {
			a, b := all[i].c.accepted+all[i].c.refused, all[j].c.accepted+all[j].c.refused
			if a != b {
				return a > b
			}
			if all[i].p.guest != all[j].p.guest {
				return all[i].p.guest < all[j].p.guest
			}
			return all[i].p.route < all[j].p.route
		})
		// The busiest five, and every pair that was refused whatever its
		// traffic: a refused route that is not among the busiest is the one a
		// reader needs named (the pairs are bounded, so the line is too).
		var top []string
		for i := 0; i < len(all); i++ {
			if i >= statsTop && all[i].c.refused == 0 {
				continue
			}
			top = append(top, fmt.Sprintf("guest %q %s accepted %d refused %d", all[i].p.guest, all[i].p.route, all[i].c.accepted, all[i].c.refused))
		}
		if o := st.other; o.accepted+o.refused > 0 {
			top = append(top, fmt.Sprintf("other accepted %d refused %d", o.accepted, o.refused))
		}
		lines = append(lines, fmt.Sprintf("siterelay: ingress %d: site %q last %ds: accepted %d refused %d; replay memory %d of %d; top: %s",
			s.service, n, secs, st.total.accepted, st.total.refused, st.live, st.capN, strings.Join(top, "; ")))
	}
	s.start = time.Time{}
	s.sites = map[string]*siteStats{}
	return lines
}

func (s *ingressStats) pairCount(site string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.sites[site]; st != nil {
		return len(st.pairs)
	}
	return 0
}

func (s *ingressStats) siteCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sites)
}
