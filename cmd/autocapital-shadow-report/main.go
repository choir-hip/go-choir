// Command autocapital-shadow-report is the K20 station C1 report: a read-only
// reading of one trailing epoch of Autopaper's citation graph and of the shadow
// meter, for the owner to read before any credit exists.
//
//	autocapital-shadow-report --snapshot replay.json [--epoch-days 7] [--to RFC3339]
//	    [--gateway-log gateway.log] [--journal podcast-worker.log ...] [--tolerance 0.01] [--json]
//
// It prints, for the epoch:
//
//   - the top-20 provider list, the Gini and the share of the top 1, 5 and 20
//     providers (docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
//     section 10.1, measurement 3);
//   - how many citation sets held near-duplicate or mirrored sources and how the
//     earliest-capture rule resolved them (measurement 5), with the same shares
//     computed as if mirrors were credited, and across kappa;
//   - the shadow meter against the gateway's own inference log, and the podcast
//     transcript seconds the workers reported.
//
// It writes nothing: it reads a file, optionally one SELECT-only connection to
// the control database, and prints. There is no account, balance or amount in
// it. Inputs:
//
//	--snapshot     GET /api/worldmachine/replay of the paper's computer (the K9
//	               hypergraph snapshot), saved to a file; "-" reads stdin
//	--gateway-log  the gateway journal for the same window:
//	               journalctl -u gateway --since ... --until ... -o cat
//	--journal      the podcast worker journal, whose "autocapital-shadow:" lines
//	               are the worker's meter (a worker has no database); repeatable
//	CHOIR_PG_CONTROL_DSN (environment, never argv) the control database holding
//	               the gateway's shadow table, read with one SELECT-only connection
//
// Exit status: 0 ok, 1 error, 2 usage, 3 shadow and gateway log disagree.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

type options struct {
	snapshot   string
	to         time.Time
	from       time.Time
	epochDays  int
	gatewayLog string
	journals   listFlag
	tolerance  float64
	top        int
	asJSON     bool
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("autocapital-shadow-report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	var to, from string
	fs.StringVar(&o.snapshot, "snapshot", "", "world-machine replay snapshot JSON (GET /api/worldmachine/replay); - for stdin")
	fs.StringVar(&to, "to", "", "end of the epoch, RFC 3339 (default now)")
	fs.StringVar(&from, "from", "", "start of the epoch, RFC 3339 (default --to minus --epoch-days)")
	fs.IntVar(&o.epochDays, "epoch-days", 7, "epoch length in UTC days")
	fs.StringVar(&o.gatewayLog, "gateway-log", "", "gateway journal for the window, to reconcile the shadow meter against")
	fs.Var(&o.journals, "journal", "podcast worker journal holding autocapital-shadow lines (repeatable)")
	fs.Float64Var(&o.tolerance, "tolerance", 0.01, "reconciliation tolerance as a fraction")
	fs.IntVar(&o.top, "top", 20, "providers listed")
	fs.BoolVar(&o.asJSON, "json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if o.snapshot == "" {
		fmt.Fprintln(stderr, "autocapital-shadow-report: --snapshot is required (GET /api/worldmachine/replay saved to a file)")
		return 2
	}
	if o.epochDays <= 0 {
		fmt.Fprintln(stderr, "autocapital-shadow-report: --epoch-days must be positive")
		return 2
	}
	var err error
	if o.to, err = parseTime(to, time.Now().UTC().Truncate(time.Second)); err != nil {
		fmt.Fprintln(stderr, "autocapital-shadow-report: --to:", err)
		return 2
	}
	if o.from, err = parseTime(from, o.to.AddDate(0, 0, -o.epochDays)); err != nil {
		fmt.Fprintln(stderr, "autocapital-shadow-report: --from:", err)
		return 2
	}
	if !o.from.Before(o.to) {
		fmt.Fprintln(stderr, "autocapital-shadow-report: the epoch is empty (--from is not before --to)")
		return 2
	}

	rep, err := build(context.Background(), o, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "autocapital-shadow-report:", err)
		return 1
	}
	if o.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		rep.write(stdout, o.top)
	}
	if rep.Reconciliation != nil && !rep.Reconciliation.OK {
		return 3
	}
	return 0
}

func parseTime(s string, def time.Time) (time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return def, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

type sweepRow struct {
	Kappa       float64 `json:"kappa"`
	KeepMirrors bool    `json:"keep_mirrors"`
	Gini        float64 `json:"gini"`
	Top1        float64 `json:"top1"`
	Top5        float64 `json:"top5"`
	Top20       float64 `json:"top20"`
	Providers   int     `json:"providers"`
	// TopProviderChanged is true when the top provider differs from the base run's.
	TopProviderChanged bool `json:"top_provider_changed"`
}

type report struct {
	Window         worldmachine.AttributionWindow `json:"window"`
	Snapshot       snapshotCounts                 `json:"snapshot"`
	Attribution    worldmachine.Attribution       `json:"attribution"`
	Sensitivity    []sweepRow                     `json:"sensitivity"`
	Shadow         []shadowmeter.Total            `json:"shadow_totals"`
	ShadowSource   string                         `json:"shadow_source"`
	Reconciliation *shadowmeter.Reconciliation    `json:"reconciliation,omitempty"`
	Podcast        []shadowmeter.Total            `json:"podcast_transcripts,omitempty"`
}

type snapshotCounts struct {
	Events, Sources, Backings, Citations int
}

func build(ctx context.Context, o options, getenv func(string) string) (*report, error) {
	snap, err := loadSnapshot(o.snapshot)
	if err != nil {
		return nil, err
	}
	rep := &report{
		Window:   worldmachine.AttributionWindow{Start: o.from, End: o.to},
		Snapshot: snapshotCounts{len(snap.Events), len(snap.Sources), len(snap.Backings), len(snap.Citations)},
	}
	in := worldmachine.AttributionInputs{} // no listening and no reputation observed yet: neutral by the design's section 5.7
	base := worldmachine.Attribute(snap, rep.Window, in, worldmachine.DefaultAttributionParams())
	rep.Attribution = base
	rep.Sensitivity = sensitivity(snap, rep.Window, in, base)

	events, source, err := loadShadowEvents(ctx, o, getenv)
	if err != nil {
		return nil, err
	}
	rep.ShadowSource = source
	rep.Shadow = shadowmeter.SumEvents(events)
	for _, t := range rep.Shadow {
		if t.Kind == shadowmeter.KindPodcastTranscript {
			rep.Podcast = append(rep.Podcast, t)
		}
	}
	if o.gatewayLog != "" {
		calls, err := readGatewayLog(o.gatewayLog, o.from, o.to)
		if err != nil {
			return nil, err
		}
		r := shadowmeter.Reconcile(rep.Shadow, shadowmeter.SumLogCalls(calls), o.tolerance)
		rep.Reconciliation = &r
	}
	return rep, nil
}

func loadSnapshot(path string) (*worldmachine.Snapshot, error) {
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	var snap worldmachine.Snapshot
	if err := json.NewDecoder(bufio.NewReaderSize(r, 1<<20)).Decode(&snap); err != nil {
		return nil, fmt.Errorf("read snapshot %s: %w", path, err)
	}
	return &snap, nil
}

// sensitivity recomputes the shares over kappa, and with the origin rule off,
// so a reader sees what each rule is worth. Listening is absent in slice 1, so
// lambda cancels and is not swept (the report says so).
func sensitivity(snap *worldmachine.Snapshot, w worldmachine.AttributionWindow, in worldmachine.AttributionInputs, base worldmachine.Attribution) []sweepRow {
	var rows []sweepRow
	topProvider := func(a worldmachine.Attribution) string {
		if len(a.Shares) == 0 {
			return ""
		}
		return a.Shares[0].Provider
	}
	for _, keep := range []bool{false, true} {
		for _, kappa := range []float64{0.25, 0.5, 0.75, 1.0} {
			p := worldmachine.DefaultAttributionParams()
			p.Kappa, p.KeepNearDuplicates = kappa, keep
			a := worldmachine.Attribute(snap, w, in, p)
			row := sweepRow{Kappa: kappa, KeepMirrors: keep, Gini: a.Concentration.Gini, Top1: a.Concentration.Top1,
				Top5: a.Concentration.Top5, Top20: a.Concentration.Top20, Providers: a.Concentration.Providers}
			if topProvider(a) != topProvider(base) {
				row.TopProviderChanged = true
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// loadShadowEvents reads the epoch's shadow events from the control database
// (when CHOIR_PG_CONTROL_DSN is set) and from journals, deduplicated by event id.
func loadShadowEvents(ctx context.Context, o options, getenv func(string) string) ([]shadowmeter.Event, string, error) {
	byID := map[string]shadowmeter.Event{}
	var sources []string
	if dsn := strings.TrimSpace(getenv("CHOIR_PG_CONTROL_DSN")); dsn != "" {
		evs, err := readTable(ctx, dsn, o.from, o.to)
		if err != nil {
			return nil, "", fmt.Errorf("read the shadow table: %w", err)
		}
		for _, e := range evs {
			byID[e.EventID] = e
		}
		sources = append(sources, fmt.Sprintf("control database table %s (%d events)", shadowmeter.TableName, len(evs)))
	}
	for _, path := range o.journals {
		evs, err := readJournal(path, o.from, o.to)
		if err != nil {
			return nil, "", err
		}
		for _, e := range evs {
			byID[e.EventID] = e
		}
		sources = append(sources, fmt.Sprintf("journal %s (%d events)", path, len(evs)))
	}
	out := make([]shadowmeter.Event, 0, len(byID))
	for _, e := range byID {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].EventID < out[j].EventID
	})
	if len(sources) == 0 {
		return out, "none (no CHOIR_PG_CONTROL_DSN and no --journal)", nil
	}
	return out, strings.Join(sources, "; "), nil
}

// readTable opens one SELECT-only connection to the control database.
func readTable(ctx context.Context, dsn string, from, to time.Time) ([]shadowmeter.Event, error) {
	dsn, err := dbcred.ApplyPGDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY`); err != nil {
		return nil, err
	}
	return shadowmeter.NewPGStore(db).Events(ctx, from, to)
}

func readJournal(path string, from, to time.Time) ([]shadowmeter.Event, error) {
	var out []shadowmeter.Event
	err := eachLine(path, func(line string) {
		if e, ok := shadowmeter.ParseLine(line); ok && !e.At.Before(from) && e.At.Before(to) {
			out = append(out, e)
		}
	})
	return out, err
}

func readGatewayLog(path string, from, to time.Time) ([]shadowmeter.LogCall, error) {
	var out []shadowmeter.LogCall
	err := eachLine(path, func(line string) {
		c, ok := shadowmeter.ParseInferenceLine(line)
		if !ok {
			return
		}
		if at, ok := lineTime(line); ok && (at.Before(from) || !at.Before(to)) {
			return
		}
		out = append(out, c)
	})
	return out, err
}

func eachLine(path string, f func(string)) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		f(sc.Text())
	}
	return sc.Err()
}

// lineTime reads a leading timestamp of the Go log form ("2006/01/02 15:04:05",
// taken as UTC) or journalctl's short-iso form, when there is one.
func lineTime(line string) (time.Time, bool) {
	for _, layout := range []string{"2006/01/02 15:04:05", "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05Z07:00"} {
		if len(line) >= len(layout) {
			if t, err := time.ParseInLocation(layout, line[:len(layout)], time.UTC); err == nil {
				return t.UTC(), true
			}
		}
	}
	// journalctl -o short-iso writes "2006-01-02T15:04:05+0000 host unit[pid]: ".
	if i := strings.IndexByte(line, ' '); i > 18 {
		for _, layout := range []string{"2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05Z07:00"} {
			if t, err := time.Parse(layout, line[:i]); err == nil {
				return t.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func (r *report) write(w io.Writer, top int) {
	a := r.Attribution
	d := a.Diagnostics
	fmt.Fprintf(w, "Autocapital shadow report (K20 C1): a measurement. Nothing here is spendable or owed to anyone.\n\n")
	fmt.Fprintf(w, "window %s .. %s\n", r.Window.Start.Format(time.RFC3339), r.Window.End.Format(time.RFC3339))
	fmt.Fprintf(w, "snapshot: %d events, %d sources, %d backings, %d citations\n", r.Snapshot.Events, r.Snapshot.Sources, r.Snapshot.Backings, r.Snapshot.Citations)
	fmt.Fprintf(w, "params: kappa %.2f, lambda %.2f, near-duplicate cosine %.2f; listening and reputation: none observed yet (neutral), so lambda cancels\n\n",
		a.Params.Kappa, a.Params.Lambda, a.Params.NearDuplicateCosine)

	fmt.Fprintf(w, "== attribution: who the epoch's stories stood on ==\n")
	fmt.Fprintf(w, "stories considered %d, attributed %d, without an external origin %d, resting on one provider (discounted) %d\n",
		d.StoriesConsidered, d.StoriesAttributed, d.StoriesWithoutOrigin, d.StoriesSingleGroup)
	fmt.Fprintf(w, "providers %d; gini %.4f; top 1 %.1f%%, top 5 %.1f%%, top 20 %.1f%%\n\n",
		a.Concentration.Providers, a.Concentration.Gini, a.Concentration.Top1*100, a.Concentration.Top5*100, a.Concentration.Top20*100)
	fmt.Fprintf(w, "top providers (the owner's reading: are these original reporters, not wires and aggregators?)\n")
	for i, s := range a.Shares {
		if i >= top {
			break
		}
		fmt.Fprintf(w, "  %2d  %-34s %6.2f%%  %3d stories\n", i+1, s.Provider, s.Share*100, s.Stories)
	}
	if len(a.Shares) == 0 {
		fmt.Fprintf(w, "  (no attributed stories in this window)\n")
	}

	fmt.Fprintf(w, "\n== origin and independence: what the rules did ==\n")
	fmt.Fprintf(w, "citation sets with near-duplicate sources: %d; with mirrored sources (two publishers, one report): %d\n",
		d.CitationSetsWithNearDuplicates, d.CitationSetsWithMirrors)
	fmt.Fprintf(w, "earliest capture resolved %d mirrored sets, re-crediting %d publishers to the origin; ownership groups collapsed in %d stories\n",
		d.EarliestCaptureResolutions, d.MirrorPublishersCollapsed, d.OwnershipGroupsCollapsed)
	fmt.Fprintf(w, "cited targets with no external outlet beneath them: %d; stories clearing k=%d listeners: %d; providers never heard above the floor: %d\n",
		d.RefsWithoutOrigin, a.Params.MinListeners, d.StoriesClearingK, d.ProvidersSubFloorOnly)

	fmt.Fprintf(w, "\n== sensitivity (kappa, and the origin rule on or off) ==\n")
	fmt.Fprintf(w, "  mirrors    kappa  providers   gini    top1    top5   top20  top provider\n")
	for _, s := range r.Sensitivity {
		mode := "collapsed"
		if s.KeepMirrors {
			mode = "credited "
		}
		changed := "same"
		if s.TopProviderChanged {
			changed = "CHANGED"
		}
		fmt.Fprintf(w, "  %s  %.2f  %9d  %.4f  %5.1f%%  %5.1f%%  %5.1f%%  %s\n", mode, s.Kappa, s.Providers, s.Gini, s.Top1*100, s.Top5*100, s.Top20*100, changed)
	}

	fmt.Fprintf(w, "\n== shadow meter ==\nsource: %s\n", r.ShadowSource)
	if len(r.Shadow) == 0 {
		fmt.Fprintf(w, "  (no shadow events read)\n")
	}
	for _, t := range r.Shadow {
		switch t.Kind {
		case shadowmeter.KindGatewayTokens:
			fmt.Fprintf(w, "  gateway   %-18s %-34s %7d calls %12d in %10d out %12d cached\n", t.Provider, t.Model, t.Calls, t.InputTokens, t.OutputTokens, t.CachedTokens)
		case shadowmeter.KindPodcastTranscript:
			fmt.Fprintf(w, "  podcast transcripts  engine %-10s %6d episodes %12.0f audio seconds %12.0f file seconds\n", t.Engine, t.Calls, t.AudioSeconds, t.FileSeconds)
		}
	}
	if r.Reconciliation != nil {
		fmt.Fprintf(w, "\n== reconciliation ==\n%s", r.Reconciliation.Text())
	} else {
		fmt.Fprintf(w, "\n== reconciliation ==\nnot run: give --gateway-log (journalctl -u gateway for this window)\n")
	}
	fmt.Fprintf(w, "\ndigest %s\n", a.Digest)
}
