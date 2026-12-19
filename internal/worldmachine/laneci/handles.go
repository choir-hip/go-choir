// Package laneci provides pure operational-handle normalization, mechanical
// pre-review missing-trailer detection, and *worldmachine.Store encoding
// helpers for the Choir software (lane-CI) beat (K9 Station WM3).
package laneci

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// DeskChoirSoftwareID is the canonical entity ID of the Choir software
	// (lane-CI) beat desk.
	DeskChoirSoftwareID = "desk:choir-software"

	// DeskLaneCIID is the world-machine entity ID emitted when the first-party
	// app:lane-ci desk authors events or wake-end lessons via REPL bundling.
	DeskLaneCIID = "desk:lane-ci"

	// OriginGitHubActions is the OriginPublisher stamped on GitHub Actions
	// run sources. github.com is a platform host under Law L9's publisher-key
	// sanitizer; the source also carries SourceDeskID so it is explicitly a
	// Choir self-report.
	OriginGitHubActions = "github.com/choir-hip/go-choir"

	// SourceDeskID is the internal Choir desk stamped on lane-CI self-report
	// sources so Law L9 never counts them as independent external outlets.
	SourceDeskID = DeskChoirSoftwareID

	// GateCheckGuestSecurityEpoch is the canonical gate handle for the guest
	// security-epoch trailer gate.
	GateCheckGuestSecurityEpoch = "gate:check-guest-security-epoch"

	modulePrefix = "github.com/yusefmosiah/go-choir/"
)

// OutcomeKind classifies a completed GitHub Actions workflow run conclusion.
type OutcomeKind string

const (
	OutcomePass OutcomeKind = "pass"
	OutcomeFail OutcomeKind = "fail"
	OutcomeVoid OutcomeKind = "void"
)

// Step matches the projected GitHub Actions job step JSON from the host gateway.
type Step struct {
	Name       string `json:"name"`
	Status     string `json:"status,omitempty"`
	Conclusion string `json:"conclusion,omitempty"`
	Number     int    `json:"number,omitempty"`
}

// Job matches the projected GitHub Actions job JSON from the host gateway, plus
// an optional bounded LogTail fetched via github_actions.job_log_tail.
type Job struct {
	ID          int64    `json:"id"`
	RunID       int64    `json:"run_id,omitempty"`
	RunAttempt  int      `json:"run_attempt,omitempty"`
	Name        string   `json:"name"`
	Status      string   `json:"status,omitempty"`
	Conclusion  string   `json:"conclusion,omitempty"`
	StartedAt   string   `json:"started_at,omitempty"`
	CompletedAt string   `json:"completed_at,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	RunnerName  string   `json:"runner_name,omitempty"`
	Steps       []Step   `json:"steps,omitempty"`
	LogTail     string   `json:"log_tail,omitempty"`
}

// WorkflowRun matches the projected GitHub Actions workflow run JSON from the
// host gateway's github_actions.lane_runs endpoint.
type WorkflowRun struct {
	ID           int64  `json:"id"`
	Name         string `json:"name,omitempty"`
	HeadBranch   string `json:"head_branch"`
	HeadSHA      string `json:"head_sha"`
	Event        string `json:"event,omitempty"`
	Status       string `json:"status,omitempty"`
	Conclusion   string `json:"conclusion,omitempty"`
	RunAttempt   int    `json:"run_attempt,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	RunStartedAt string `json:"run_started_at,omitempty"`
	HTMLURL      string `json:"html_url,omitempty"`
	DisplayTitle string `json:"display_title,omitempty"`
}

// LogHandles holds canonical handles extracted from one failed job's log text.
type LogHandles struct {
	Gates    []string
	Tests    []string
	Packages []string
}

var (
	reANSI                = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	reLogTimestamp        = regexp.MustCompile(`^\S+Z\s+`)
	reShardSuffix         = regexp.MustCompile(`(?i)[,\s]*shard\s+(?:\d+|\*)`)
	reNonSlug             = regexp.MustCompile(`[^a-z0-9]+`)
	reNonHostSlug         = regexp.MustCompile(`[^a-z0-9.]+`)
	reGateFailLine        = regexp.MustCompile(`^FAIL:\s+(.+)$`)
	reEpochFailLine       = regexp.MustCompile(`(?i)^guest-security-epoch:\s*FAIL(?::|\s|$)`)
	reEpochAnyFail        = regexp.MustCompile(`(?i)^guest-security-epoch:\s*FAIL\b`)
	reEpochMissingTrailer = regexp.MustCompile(`^guest-security-epoch: FAIL [0-9a-f]{12} ".*" touches `)
	reEpochProblemCount   = regexp.MustCompile(`^guest-security-epoch:\s+\d+\s+problem\(s\)\s+in\s+`)
	reMissingTrailerLine  = regexp.MustCompile(`^missing trailer: Security-Effect(?::|-Reviewed-By:)`)
	reUnaccountedFailLine = regexp.MustCompile(`^(?:FAIL(?:\t|\s|$)|---\s+FAIL:|#\s+github\.com/)`)
	reSelftestFail        = regexp.MustCompile(`(?i)\bselftest\b.*\b(?:fail|failed)\b`)
	reGoTestFail          = regexp.MustCompile(`^\s*---\s+FAIL:\s+(\S+)`)
	reGoPkgFail           = regexp.MustCompile(`^FAIL\s+(github\.com/yusefmosiah/go-choir\S*)\s`)
	reGoBuildPkg          = regexp.MustCompile(`^#\s+(github\.com/yusefmosiah/go-choir\S*)$`)
	reInfraStep           = regexp.MustCompile(`(?i)(set up|setup|check ?out|install|put postgresql|cache|prune|download|upload|restore|initiali[sz]e|complete job|^post |^pre )`)
)

// IsScoreableLaneBranch reports whether branch is a scoreable lane/* branch
// (matching the Step 2 lane CI audit script: lane/* excluding lane/land-*).
func IsScoreableLaneBranch(branch string) bool {
	return strings.HasPrefix(branch, "lane/") && !strings.HasPrefix(branch, "lane/land-")
}

// ClassifyConclusion maps a GitHub Actions workflow run conclusion to pass,
// fail, or void. Cancelled, skipped, neutral, stale, and other non-binary
// conclusions map to OutcomeVoid so they never falsely lapse as "pass".
func ClassifyConclusion(conclusion string) OutcomeKind {
	switch strings.ToLower(strings.TrimSpace(conclusion)) {
	case "success":
		return OutcomePass
	case "failure":
		return OutcomeFail
	default:
		return OutcomeVoid
	}
}

// GateID normalizes a landing-gates script path, command line, or step label
// into a canonical gate:<script> entity ID.
func GateID(script string) string {
	s := strings.TrimSpace(script)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "gate:") {
		s = strings.TrimSpace(s[len("gate:"):])
	}
	if strings.HasPrefix(strings.ToUpper(s), "FAIL:") {
		s = strings.TrimSpace(s[len("FAIL:"):])
	}
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "selftest") && (strings.Contains(lower, "guest security epoch") || strings.Contains(lower, "guest-security-epoch")) {
		return GateCheckGuestSecurityEpoch
	}

	// Strip common wrapper commands from landing-gates `run` lines.
	fields := strings.Fields(s)
	for len(fields) > 0 {
		tok := strings.ToLower(fields[0])
		switch tok {
		case "env", "bash", "sh", "python", "python3":
			fields = fields[1:]
		default:
			if strings.HasPrefix(fields[0], "-") || strings.Contains(fields[0], "=") {
				fields = fields[1:]
				continue
			}
			goto donePrefix
		}
	}
donePrefix:
	if len(fields) == 0 {
		return ""
	}
	// If the first token looks like a path (scripts/... or ./... or *.sh), take
	// its basename (stripping flags that follow); otherwise slug the whole label.
	head := fields[0]
	if strings.Contains(head, "/") || strings.HasPrefix(strings.ToLower(head), "check-") {
		if idx := strings.LastIndex(head, "/"); idx >= 0 {
			head = head[idx+1:]
		}
		head = strings.TrimSuffix(head, ".sh")
		head = strings.TrimSuffix(head, ".py")
		slug := slugify(head)
		if slug == "" {
			return ""
		}
		return "gate:" + slug
	}
	slug := slugify(strings.Join(fields, " "))
	if slug == "" {
		return ""
	}
	return "gate:" + slug
}

// JobID normalizes a GitHub Actions job name into a shard-stripped canonical
// job:<family> entity ID.
func JobID(jobName string) string {
	s := strings.TrimSpace(jobName)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "job:") {
		s = strings.TrimSpace(s[len("job:"):])
	}
	s = reShardSuffix.ReplaceAllString(s, "")
	slug := slugify(s)
	if slug == "" {
		return ""
	}
	return "job:" + slug
}

// TestID normalizes a Go package path and test name into test:<pkg>/<TestName>.
// Go test casing is preserved because Go test names are case-sensitive.
func TestID(pkg, testName string) string {
	pkg = strings.TrimSpace(pkg)
	testName = strings.TrimSpace(testName)
	if strings.HasPrefix(strings.ToLower(testName), "test:") {
		testName = strings.TrimSpace(testName[len("test:"):])
	}
	pkg = strings.TrimPrefix(pkg, modulePrefix)
	pkg = strings.TrimPrefix(pkg, "./")
	pkg = strings.Trim(pkg, "/")
	testName = strings.Trim(testName, "/")

	switch {
	case pkg != "" && testName != "":
		return "test:" + pkg + "/" + testName
	case testName != "":
		return "test:" + testName
	default:
		return ""
	}
}

// HostID normalizes a host or CI runner label into host:<name>.
func HostID(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "host:") {
		s = strings.TrimSpace(s[len("host:"):])
	}
	s = strings.ToLower(s)
	s = reNonHostSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if s == "" {
		return ""
	}
	return "host:" + s
}

// LaneID normalizes a lane branch name into lane:<branch>.
func LaneID(branch string) string {
	s := strings.TrimSpace(branch)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "lane:") {
		s = strings.TrimSpace(s[len("lane:"):])
		lower = strings.ToLower(s)
	}
	if strings.HasPrefix(lower, "refs/heads/") {
		s = s[len("refs/heads/"):]
		lower = strings.ToLower(s)
	}
	if strings.HasPrefix(lower, "lane/") {
		s = s[len("lane/"):]
	}
	s = strings.ToLower(strings.Trim(s, "/"))
	if s == "" {
		return ""
	}
	return "lane:" + s
}

// CIFailID returns the canonical failure outcome marker entity ID for runID.
func CIFailID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "ci_fail:" + strconv.FormatInt(runID, 10)
}

// CIPassID returns the canonical pass outcome marker entity ID for runID.
func CIPassID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "ci_pass:" + strconv.FormatInt(runID, 10)
}

// CIVoidID returns the canonical voided (cancelled/skipped) outcome marker
// entity ID for runID so non-binary runs never falsely lapse as "pass".
func CIVoidID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "ci_void:" + strconv.FormatInt(runID, 10)
}

// OutcomeMarkerID returns the canonical outcome marker entity ID for (runID, outcome).
func OutcomeMarkerID(runID int64, outcome OutcomeKind) string {
	switch outcome {
	case OutcomeFail:
		return CIFailID(runID)
	case OutcomePass:
		return CIPassID(runID)
	default:
		return CIVoidID(runID)
	}
}

// QueuedSourceID returns the canonical pre-result source ID for a lane run.
func QueuedSourceID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "gh_run_queued:" + strconv.FormatInt(runID, 10)
}

// OutcomeSourceID returns the canonical completed-run outcome source ID.
func OutcomeSourceID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "gh_run_outcome:" + strconv.FormatInt(runID, 10)
}

// OutcomeEventID returns the canonical outcome event ID for a completed run.
func OutcomeEventID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "ci_run_outcome:" + strconv.FormatInt(runID, 10)
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = reNonSlug.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func isAggregateJob(jobName string) bool {
	return JobID(jobName) == "job:go-vet-test-build"
}

func isReportOnlyJob(jobName string) bool {
	lower := strings.ToLower(strings.TrimSpace(jobName))
	return strings.HasSuffix(lower, "(report only)")
}

func isInfraStep(stepName string) bool {
	s := strings.TrimSpace(stepName)
	return s == "" || reInfraStep.MatchString(s)
}

func failedStepsOf(j Job) []Step {
	var out []Step
	for _, s := range j.Steps {
		if strings.EqualFold(strings.TrimSpace(s.Conclusion), "failure") {
			out = append(out, s)
		}
	}
	return out
}

func isMechanicalMissingTrailerLog(logText string) bool {
	if strings.TrimSpace(logText) == "" {
		return false
	}
	lh := ExtractLogHandles(logText)
	if len(lh.Tests) > 0 || len(lh.Packages) > 0 {
		return false
	}
	if len(lh.Gates) != 1 || lh.Gates[0] != GateCheckGuestSecurityEpoch {
		return false
	}

	epochFailHeaders := 0
	missingTrailerLines := 0

	for _, rawLine := range strings.Split(logText, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		line = reLogTimestamp.ReplaceAllString(line, "")
		line = reANSI.ReplaceAllString(line, "")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if reSelftestFail.MatchString(trimmed) {
			return false
		}
		if m := reGateFailLine.FindStringSubmatch(trimmed); m != nil {
			if GateID(m[1]) != GateCheckGuestSecurityEpoch {
				return false
			}
			continue
		}
		if reUnaccountedFailLine.MatchString(trimmed) {
			return false
		}
		if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"Action"`) {
			var ev struct {
				Action string `json:"Action"`
			}
			if err := json.Unmarshal([]byte(trimmed), &ev); err == nil && ev.Action == "fail" {
				return false
			}
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "guest-security-epoch:") {
			switch {
			case reEpochAnyFail.MatchString(trimmed):
				if !reEpochMissingTrailer.MatchString(trimmed) {
					return false
				}
				epochFailHeaders++
			case strings.HasPrefix(trimmed, "guest-security-epoch: PASS"),
				strings.HasPrefix(trimmed, "guest-security-epoch: covered "),
				reEpochProblemCount.MatchString(trimmed):
				// Expected supporting lines from check-guest-security-epoch.
			default:
				return false
			}
			continue
		}
		if reMissingTrailerLine.MatchString(trimmed) {
			missingTrailerLines++
		}
	}
	return epochFailHeaders > 0 && missingTrailerLines > 0
}

// ExtractLogHandles parses canonical gate:, test:, and Go package handles from
// a failed job's log text (mirroring the Step 2 lane CI audit script).
func ExtractLogHandles(logText string) LogHandles {
	gateSet := map[string]struct{}{}
	testSet := map[string]struct{}{}
	pkgSet := map[string]struct{}{}

	var pendingTests []string
	flushPending := func(pkg string) {
		for _, tn := range pendingTests {
			if id := TestID(pkg, tn); id != "" {
				testSet[id] = struct{}{}
			}
		}
		pendingTests = pendingTests[:0]
	}

	for _, rawLine := range strings.Split(logText, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		line = reLogTimestamp.ReplaceAllString(line, "")
		line = reANSI.ReplaceAllString(line, "")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if m := reGateFailLine.FindStringSubmatch(trimmed); m != nil {
			if id := GateID(m[1]); id != "" {
				gateSet[id] = struct{}{}
			}
		}
		if reEpochFailLine.MatchString(trimmed) {
			gateSet[GateCheckGuestSecurityEpoch] = struct{}{}
		}
		if m := reGoTestFail.FindStringSubmatch(line); m != nil {
			pendingTests = append(pendingTests, m[1])
		}
		if m := reGoPkgFail.FindStringSubmatch(trimmed); m != nil {
			pkg := strings.TrimPrefix(m[1], modulePrefix)
			pkgSet[pkg] = struct{}{}
			flushPending(pkg)
		}
		if m := reGoBuildPkg.FindStringSubmatch(trimmed); m != nil {
			pkgSet[strings.TrimPrefix(m[1], modulePrefix)] = struct{}{}
		}
		if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"Action"`) {
			var ev struct {
				Action  string `json:"Action"`
				Package string `json:"Package"`
				Test    string `json:"Test"`
			}
			if err := json.Unmarshal([]byte(trimmed), &ev); err == nil && ev.Action == "fail" && ev.Package != "" {
				pkg := strings.TrimPrefix(ev.Package, modulePrefix)
				pkgSet[pkg] = struct{}{}
				if ev.Test != "" {
					if id := TestID(pkg, ev.Test); id != "" {
						testSet[id] = struct{}{}
					}
				}
			}
		}
	}
	flushPending("")

	return LogHandles{
		Gates:    sortedKeys(gateSet),
		Tests:    sortedKeys(testSet),
		Packages: sortedKeys(pkgSet),
	}
}

// ExtractRunHandles collects canonical operational handles (lane:, job:, gate:,
// test:, host:) for a completed workflow run and its jobs.
func ExtractRunHandles(run WorkflowRun, jobs []Job) []string {
	set := map[string]struct{}{}
	if lid := LaneID(run.HeadBranch); lid != "" {
		set[lid] = struct{}{}
	}
	for _, j := range jobs {
		if !strings.EqualFold(strings.TrimSpace(j.Conclusion), "failure") {
			continue
		}
		if isAggregateJob(j.Name) || isReportOnlyJob(j.Name) {
			continue
		}
		jid := JobID(j.Name)
		if jid != "" {
			set[jid] = struct{}{}
		}
		fsteps := failedStepsOf(j)
		infra := len(fsteps) == 0
		for _, s := range fsteps {
			if isInfraStep(s.Name) {
				infra = true
				continue
			}
			if jid == "job:vocabulary-gates" || jid == "job:heresy-detector" || jid == "job:desk-protocol-lock" {
				if gid := GateID(s.Name); gid != "" {
					set[gid] = struct{}{}
				}
			}
		}
		if infra {
			for _, lbl := range j.Labels {
				if hid := HostID(lbl); hid != "" {
					set[hid] = struct{}{}
				}
			}
		}
		if j.LogTail != "" {
			lh := ExtractLogHandles(j.LogTail)
			for _, g := range lh.Gates {
				set[g] = struct{}{}
			}
			for _, t := range lh.Tests {
				set[t] = struct{}{}
			}
		}
	}
	return sortedKeys(set)
}

// IsMechanicalMissingTrailerOnly reports whether every failed root job of a
// lane CI run has non-empty log evidence proving exclusively a pre-review
// missing-trailer refusal from check-guest-security-epoch (strict allowlist:
// requires ^guest-security-epoch: FAIL <sha12> ".*" touches  and at least one
// missing trailer: Security-Effect line, with zero unaccounted failures).
func IsMechanicalMissingTrailerOnly(jobs []Job) bool {
	matchedRoot := 0
	for _, j := range jobs {
		if !strings.EqualFold(strings.TrimSpace(j.Conclusion), "failure") {
			continue
		}
		if isAggregateJob(j.Name) || isReportOnlyJob(j.Name) {
			continue
		}
		fsteps := failedStepsOf(j)
		if len(fsteps) == 0 {
			return false
		}
		for _, s := range fsteps {
			if isInfraStep(s.Name) {
				return false
			}
		}

		jid := JobID(j.Name)
		switch jid {
		case "job:vocabulary-gates":
			for _, s := range fsteps {
				if GateID(s.Name) != GateCheckGuestSecurityEpoch {
					return false
				}
			}
			if !isMechanicalMissingTrailerLog(j.LogTail) {
				return false
			}
			matchedRoot++

		case "job:landing-gates":
			if !isMechanicalMissingTrailerLog(j.LogTail) {
				return false
			}
			matchedRoot++

		default:
			return false
		}
	}
	return matchedRoot > 0
}

func sortedKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
