package shadowmeter

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

func sortTotals(t []Total) {
	sort.Slice(t, func(i, j int) bool {
		a, b := t[i], t[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.Engine < b.Engine
	})
}

// SumLogCalls groups gateway log calls by provider and model, in the same
// shape as the shadow totals.
func SumLogCalls(calls []LogCall) []Total {
	events := make([]Event, 0, len(calls))
	for _, c := range calls {
		events = append(events, Event{
			Kind: KindGatewayTokens, Provider: cleanID(c.Provider), Model: cleanID(c.Model),
			InputTokens: c.InputTokens, OutputTokens: c.OutputTokens, CachedTokens: c.CachedTokens,
		})
	}
	return SumEvents(events)
}

// ReconcileRow compares one provider's shadow totals to the gateway log's.
type ReconcileRow struct {
	Provider string
	Shadow   Total
	Log      Total
	// Worst is the largest relative gap across calls, input, output and cached
	// tokens: |shadow-log| / max(log, 1).
	Worst float64
	OK    bool
}

// Reconciliation is the shadow meter checked against the gateway's own
// inference log over one window.
type Reconciliation struct {
	Tolerance float64
	Rows      []ReconcileRow
	Shadow    Total
	Log       Total
	OK        bool
}

func gap(shadow, log int64) float64 {
	d := math.Abs(float64(shadow - log))
	den := math.Max(float64(log), 1)
	return d / den
}

// Reconcile compares gateway-token shadow totals with the log's, by provider,
// within tolerance (a fraction: 0.01 is one percent). Only KindGatewayTokens
// totals are compared; the log has no podcast lines. Two empty sides are not a
// pass: a window nobody observed proves nothing.
func Reconcile(shadow, log []Total, tolerance float64) Reconciliation {
	if tolerance < 0 {
		tolerance = 0
	}
	byProvider := func(ts []Total) map[string]Total {
		m := map[string]Total{}
		for _, t := range ts {
			if t.Kind != KindGatewayTokens && t.Kind != "" {
				continue
			}
			g := m[t.Provider]
			g.Kind, g.Provider = KindGatewayTokens, t.Provider
			g.Calls += t.Calls
			g.InputTokens += t.InputTokens
			g.OutputTokens += t.OutputTokens
			g.CachedTokens += t.CachedTokens
			m[t.Provider] = g
		}
		return m
	}
	s, l := byProvider(shadow), byProvider(log)
	names := map[string]bool{}
	for p := range s {
		names[p] = true
	}
	for p := range l {
		names[p] = true
	}
	var sorted []string
	for p := range names {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)

	rec := Reconciliation{Tolerance: tolerance, OK: true}
	rec.Shadow.Kind, rec.Log.Kind = KindGatewayTokens, KindGatewayTokens
	for _, p := range sorted {
		row := ReconcileRow{Provider: p, Shadow: s[p], Log: l[p]}
		row.Worst = math.Max(math.Max(gap(row.Shadow.Calls, row.Log.Calls), gap(row.Shadow.InputTokens, row.Log.InputTokens)),
			math.Max(gap(row.Shadow.OutputTokens, row.Log.OutputTokens), gap(row.Shadow.CachedTokens, row.Log.CachedTokens)))
		row.OK = row.Worst <= tolerance
		if !row.OK {
			rec.OK = false
		}
		rec.Rows = append(rec.Rows, row)
		for _, add := range []struct {
			into *Total
			from Total
		}{{&rec.Shadow, row.Shadow}, {&rec.Log, row.Log}} {
			add.into.Calls += add.from.Calls
			add.into.InputTokens += add.from.InputTokens
			add.into.OutputTokens += add.from.OutputTokens
			add.into.CachedTokens += add.from.CachedTokens
		}
	}
	if rec.Shadow.Calls == 0 && rec.Log.Calls == 0 {
		rec.OK = false
	}
	return rec
}

// Text renders the reconciliation for a person.
func (r Reconciliation) Text() string {
	var b strings.Builder
	if r.Shadow.Calls == 0 && r.Log.Calls == 0 {
		b.WriteString("reconciliation: no gateway calls in the shadow table or the log for this window; nothing was observed, so nothing is proved\n")
		return b.String()
	}
	fmt.Fprintf(&b, "reconciliation (tolerance %.2f%%): shadow %d calls, %d in, %d out, %d cached; gateway log %d calls, %d in, %d out, %d cached\n",
		r.Tolerance*100, r.Shadow.Calls, r.Shadow.InputTokens, r.Shadow.OutputTokens, r.Shadow.CachedTokens,
		r.Log.Calls, r.Log.InputTokens, r.Log.OutputTokens, r.Log.CachedTokens)
	for _, row := range r.Rows {
		verdict := "ok"
		if !row.OK {
			verdict = "MISMATCH"
		}
		fmt.Fprintf(&b, "  %-24s shadow %7d calls %12d in | log %7d calls %12d in | worst gap %.3f%% %s\n",
			row.Provider, row.Shadow.Calls, row.Shadow.InputTokens, row.Log.Calls, row.Log.InputTokens, row.Worst*100, verdict)
	}
	if r.OK {
		b.WriteString("result: shadow reconciles with the gateway log\n")
	} else {
		b.WriteString("result: MISMATCH (a gap is a dropped event, a window edge or a defect; read it, do not average it away)\n")
	}
	return b.String()
}
