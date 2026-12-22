package main

// Default computer selection and friendly-name resolution for the choir CLI.
//
// The server keeps its fail-closed rule: an owner-wide API key must name a
// computer on every targeted request (internal/proxy/api_key_computer_authority.go).
// This file only helps the client choose and always send that name:
//
//   - credentials may carry an optional default_computer (choir use saves it);
//   - an explicit --computer flag beats $CHOIR_COMPUTER, which beats
//     $CHOIR_REPORTS_COMPUTER, which beats the saved default_computer;
//     `choir paper` uses only the explicit flag or $CHOIR_COMPUTER, never the
//     personal default or $CHOIR_REPORTS_COMPUTER;
//   - a value that is not a literal computer-... ID resolves against the
//     owner's computers list (GET /api/compute/status), failing closed when a
//     name is unknown or ambiguous or the list is partial/degraded;
//   - `choir computers` lists them and marks the effective default.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const computeStatusPath = "/api/compute/status"

// computerEntry mirrors the fields the CLI needs from one entry of
// GET /api/compute/status (and accepts optional name/label fields if a
// server sends them).
type computerEntry struct {
	ComputerID    string `json:"computer_id"`
	DesktopID     string `json:"desktop_id"`
	Role          string `json:"role,omitempty"`
	Name          string `json:"name,omitempty"`
	Label         string `json:"label,omitempty"`
	Kind          string `json:"kind,omitempty"`
	State         string `json:"state,omitempty"`
	WarmnessClass string `json:"warmness_class,omitempty"`
	Current       bool   `json:"current,omitempty"`
	Protection    string `json:"protection,omitempty"`
	LookupStatus  string `json:"lookup_status,omitempty"`
}

type computersStatusResponse struct {
	Status          string          `json:"status,omitempty"`
	Warnings        []string        `json:"warnings,omitempty"`
	CurrentComputer computerEntry   `json:"current_computer"`
	Computers       []computerEntry `json:"computers"`
}

// computerList is the owner's computers plus the server's completeness
// signal. A degraded status or an incomplete-list warning means the list
// cannot be used to resolve a name/alias or to choose a default.
type computerList struct {
	Computers []computerEntry
	Status    string
	Warnings  []string
}

func warningIndicatesIncompleteComputerList(warning string) bool {
	s := strings.ToLower(strings.TrimSpace(warning))
	if s == "" {
		return false
	}
	for _, phrase := range []string{
		"computer list unavailable",
		"computers list unavailable",
		"list unavailable",
		"list incomplete",
		"list is incomplete",
		"incomplete list",
		"partial list",
		"list failed",
	} {
		if strings.Contains(s, phrase) {
			return true
		}
	}
	if strings.Contains(s, "computer list") || strings.Contains(s, "computers list") {
		for _, word := range []string{"unavailable", "incomplete", "partial", "failed", "missing", "truncated"} {
			if strings.Contains(s, word) {
				return true
			}
		}
	}
	if strings.Contains(s, "ownership") && (strings.Contains(s, "unavailable") || strings.Contains(s, "failed")) {
		return true
	}
	return false
}

// incompleteReason returns why the list must not be used for selection or
// name resolution, including the server's warning text, or "" when complete.
func (l computerList) incompleteReason() string {
	status := strings.TrimSpace(l.Status)
	if !strings.EqualFold(status, "ok") {
		label := status
		if label == "" {
			label = "missing"
		}
		reason := "compute status is " + label
		if len(l.Warnings) > 0 {
			reason += ": " + strings.Join(l.Warnings, "; ")
		}
		return reason
	}
	for _, w := range l.Warnings {
		if warningIndicatesIncompleteComputerList(w) {
			return "computers list is incomplete: " + strings.TrimSpace(w)
		}
	}
	return ""
}

type computersListResult struct {
	DefaultComputer string          `json:"default_computer,omitempty"`
	Status          string          `json:"status,omitempty"`
	Computers       []computerEntry `json:"computers"`
	Warnings        []string        `json:"warnings,omitempty"`
}

func normalizeComputerList(lists ...[]computerEntry) []computerEntry {
	seen := map[string]int{}
	var out []computerEntry
	add := func(e computerEntry) {
		id := strings.TrimSpace(e.ComputerID)
		if id == "" {
			return
		}
		e.ComputerID = id
		if idx, ok := seen[id]; ok {
			cur := &out[idx]
			if strings.TrimSpace(cur.DesktopID) == "" {
				cur.DesktopID = e.DesktopID
			}
			if strings.TrimSpace(cur.Role) == "" {
				cur.Role = e.Role
			}
			if strings.TrimSpace(cur.Name) == "" {
				cur.Name = e.Name
			}
			if strings.TrimSpace(cur.Label) == "" {
				cur.Label = e.Label
			}
			if strings.TrimSpace(cur.Kind) == "" {
				cur.Kind = e.Kind
			}
			if strings.TrimSpace(cur.State) == "" {
				cur.State = e.State
			}
			if strings.TrimSpace(cur.WarmnessClass) == "" {
				cur.WarmnessClass = e.WarmnessClass
			}
			if strings.TrimSpace(cur.Protection) == "" {
				cur.Protection = e.Protection
			}
			if strings.TrimSpace(cur.LookupStatus) == "" {
				cur.LookupStatus = e.LookupStatus
			}
			if e.Current {
				cur.Current = true
			}
			return
		}
		seen[id] = len(out)
		out = append(out, e)
	}
	for _, list := range lists {
		for _, e := range list {
			add(e)
		}
	}
	return out
}

// listComputers reads the owner's computers. The request names no target:
// an owner-wide key may read this status route without one, and a bound key
// joins its own computer. The answer's status and warnings are kept so a
// partial list is refused rather than mistaken for the full set.
func (c *client) listComputers() (computerList, error) {
	if c == nil {
		return computerList{}, errors.New("no client configured")
	}
	lc := *c
	lc.computerID = ""
	var resp computersStatusResponse
	if err := lc.do(http.MethodGet, computeStatusPath, nil, &resp); err != nil {
		return computerList{}, err
	}
	return computerList{
		Computers: normalizeComputerList(resp.Computers, []computerEntry{resp.CurrentComputer}),
		Status:    resp.Status,
		Warnings:  append([]string(nil), resp.Warnings...),
	}, nil
}

// isLiteralComputerID reports whether s is a stable computer ID to pass
// through untouched rather than a friendly name or alias to resolve.
func isLiteralComputerID(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "computer-") || len(s) == len("computer-") {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n/\\?#")
}

func isProtectedComputer(e computerEntry) bool {
	switch strings.ToLower(strings.TrimSpace(e.WarmnessClass)) {
	case "public_platform", "critical_protected":
		return true
	}
	if strings.EqualFold(strings.TrimSpace(e.Role), "platform") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(e.DesktopID), "platform")
}

func isPersonalComputer(e computerEntry) bool { return !isProtectedComputer(e) }

func (e computerEntry) displayLabel() string {
	name := ""
	for _, s := range []string{e.Name, e.Label} {
		if v := strings.TrimSpace(s); v != "" {
			name = v
			break
		}
	}
	desk := strings.TrimSpace(e.DesktopID)
	switch {
	case name != "" && desk != "" && !strings.EqualFold(name, desk):
		return name + " (" + desk + ")"
	case name != "":
		return name
	case desk != "":
		return desk
	default:
		return strings.TrimSpace(e.ComputerID)
	}
}

func (e computerEntry) describe() string {
	id := strings.TrimSpace(e.ComputerID)
	label := e.displayLabel()
	s := id
	if label != "" && !strings.EqualFold(label, id) {
		s = label + " (" + id + ")"
	}
	var tags []string
	if w := strings.TrimSpace(e.WarmnessClass); w != "" {
		tags = append(tags, w)
	}
	if strings.EqualFold(strings.TrimSpace(e.State), "active") {
		tags = append(tags, "active")
	}
	if len(tags) > 0 {
		s += " [" + strings.Join(tags, ", ") + "]"
	}
	return s
}

func describeComputerList(list []computerEntry) string {
	if len(list) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(list))
	for _, e := range list {
		parts = append(parts, e.describe())
	}
	return strings.Join(parts, ", ")
}

func selectorMatchesField(e computerEntry, selector string) bool {
	for _, field := range []string{e.DesktopID, e.Name, e.Label} {
		if strings.EqualFold(strings.TrimSpace(field), selector) {
			return true
		}
	}
	return false
}

func findComputerByID(computers []computerEntry, id string) (computerEntry, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return computerEntry{}, false
	}
	for _, e := range normalizeComputerList(computers) {
		if strings.EqualFold(strings.TrimSpace(e.ComputerID), id) {
			return e, true
		}
	}
	return computerEntry{}, false
}

// resolveComputerSelector maps an exact computer ID, the primary/personal
// aliases, or a case-insensitive unique friendly name (desktop_id, name or
// label) to one owned computer. Ambiguous and unknown selectors fail closed.
func resolveComputerSelector(selector string, computers []computerEntry) (computerEntry, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return computerEntry{}, usagef("a computer ID, primary, personal or friendly name is required")
	}
	if invalidComputerSelector(selector) {
		return computerEntry{}, fmt.Errorf("invalid computer selector %q: use a computer-... ID, primary, personal, or a friendly name", selector)
	}
	list := normalizeComputerList(computers)
	for _, e := range list {
		if strings.EqualFold(e.ComputerID, selector) {
			return e, nil
		}
	}
	lower := strings.ToLower(selector)
	var candidates []computerEntry
	switch lower {
	case "primary", "personal":
		// An explicit friendly name wins, but an alias never selects a
		// protected platform/Paper computer.
		for _, e := range list {
			if selectorMatchesField(e, selector) && isPersonalComputer(e) {
				candidates = append(candidates, e)
			}
		}
		if len(candidates) == 0 && lower == "personal" {
			// Only the generic personal alias falls back to the owner's
			// personal computers. `primary` names the primary desktop
			// specifically and must not silently pick another one when that
			// desktop is protected or absent.
			for _, e := range list {
				if isPersonalComputer(e) {
					candidates = append(candidates, e)
				}
			}
		}
		if len(candidates) == 0 && lower == "primary" {
			var protected []computerEntry
			for _, e := range list {
				if selectorMatchesField(e, selector) && !isPersonalComputer(e) {
					protected = append(protected, e)
				}
			}
			if len(protected) > 0 {
				return computerEntry{}, fmt.Errorf("computer %q names a protected computer (%s) and cannot be selected; use a full computer ID if you mean it", selector, describeComputerList(protected))
			}
		}
	default:
		for _, e := range list {
			if selectorMatchesField(e, selector) {
				candidates = append(candidates, e)
			}
		}
	}
	switch len(candidates) {
	case 0:
		return computerEntry{}, fmt.Errorf("unknown computer %q (available: %s); run choir computers to list them", selector, describeComputerList(list))
	case 1:
		return candidates[0], nil
	default:
		return computerEntry{}, fmt.Errorf("computer %q is ambiguous; matches: %s (use a full computer ID)", selector, describeComputerList(candidates))
	}
}

// autoSelectDefaultComputer picks a default after login only when the choice
// is unambiguous and personal: exactly one non-protected computer. It never
// selects a public_platform/critical_protected Paper computer. The returned
// hint is a one-line message for stderr when the human must choose.
func autoSelectDefaultComputer(computers []computerEntry) (*computerEntry, string) {
	list := normalizeComputerList(computers)
	if len(list) == 0 {
		return nil, ""
	}
	var personal []computerEntry
	for _, e := range list {
		if isPersonalComputer(e) {
			personal = append(personal, e)
		}
	}
	if len(personal) == 1 {
		chosen := personal[0]
		return &chosen, ""
	}
	if len(personal) == 0 {
		return nil, fmt.Sprintf("choir login: no personal computer found (only protected: %s); run choir use <name> to choose a default", describeComputerList(list))
	}
	return nil, fmt.Sprintf("choir login: multiple computers found (%s); run choir use <name> to choose a default", describeComputerList(personal))
}

// invalidComputerSelector reports whether a non-ID selector can never be a
// friendly computer name (path separators or traversal spellings).
func invalidComputerSelector(selector string) bool {
	return strings.ContainsAny(selector, "/\\") || strings.Contains(selector, "..")
}

// resolveComputerTarget resolves a non-ID selector against the client's
// computers list. A literal computer-... ID is returned unchanged.
func resolveComputerTarget(c *client, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" || isLiteralComputerID(target) {
		return target, nil
	}
	if invalidComputerSelector(target) {
		return "", fmt.Errorf("invalid computer selector %q: use a computer-... ID, primary, personal, or a friendly name", target)
	}
	list, err := c.listComputers()
	if err != nil {
		return "", fmt.Errorf("resolve computer %q: %w", target, err)
	}
	if reason := list.incompleteReason(); reason != "" {
		return "", fmt.Errorf("cannot resolve computer %q: %s", target, reason)
	}
	chosen, err := resolveComputerSelector(target, list.Computers)
	if err != nil {
		return "", err
	}
	return chosen.ComputerID, nil
}

// runUse implements `choir use <name-or-id-or-primary>`. It resolves the
// selector against the saved login's owner computers and writes the stable
// computer ID into the credentials file's default_computer field.
func runUse(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir use", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: choir use <name-or-id-or-primary>")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
		fmt.Fprintln(stderr, "choir use: name one computer (an ID, primary, personal, or a friendly name; run choir computers to list)")
		return 2
	}
	creds, err := loadCredentials()
	if err != nil {
		fmt.Fprintf(stderr, "choir use: %v\n", err)
		return 1
	}
	if creds == nil {
		fmt.Fprintln(stderr, "choir use: no saved login (no credentials file); run choir login first")
		return 1
	}
	c := &client{
		host:   normalizeHost(creds.Host),
		apiKey: creds.APIKey,
		http:   newHTTPClient(defaultTimeout),
	}
	list, err := c.listComputers()
	if err != nil {
		fmt.Fprintf(stderr, "choir use: %v\n", err)
		return 1
	}
	if reason := list.incompleteReason(); reason != "" {
		fmt.Fprintf(stderr, "choir use: cannot select a default computer: %s\n", reason)
		return 1
	}
	chosen, err := resolveComputerSelector(rest[0], list.Computers)
	if err != nil {
		fmt.Fprintf(stderr, "choir use: %v\n", err)
		return 1
	}
	creds.DefaultComputer = chosen.ComputerID
	if _, err := saveCredentials(creds); err != nil {
		fmt.Fprintf(stderr, "choir use: save default computer: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Default computer set to %s (%s) (saved in %s)\n", chosen.displayLabel(), chosen.ComputerID, credentialsDisplayPath())
	return 0
}

func credentialsDisplayPath() string {
	path, err := credentialsPath()
	if err != nil || strings.TrimSpace(path) == "" {
		return "~/.config/choir/credentials"
	}
	return path
}

// computersCommandHandler and renderComputers implement `choir computers`.
func computersCommandHandler(x *call) (any, error) {
	effective := strings.TrimSpace(x.c.computerID)
	list, err := x.c.listComputers()
	if err != nil {
		return nil, err
	}
	return computersListResult{DefaultComputer: effective, Status: list.Status, Computers: list.Computers, Warnings: list.Warnings}, nil
}

func renderComputers(w io.Writer, result any, x *call) int {
	r, ok := result.(computersListResult)
	if !ok {
		return writeJSON(w, result)
	}
	if reason := (computerList{Status: r.Status, Warnings: r.Warnings}).incompleteReason(); reason != "" {
		fmt.Fprintf(w, "Warning: %s\n", reason)
	}
	if len(r.Computers) == 0 {
		fmt.Fprintln(w, "No computers found.")
		return 0
	}
	fmt.Fprintf(w, "%-7s %-44s %-20s %-10s %-20s %s\n", "DEFAULT", "COMPUTER ID", "NAME/DESKTOP", "ROLE", "WARMNESS", "STATE")
	for _, e := range r.Computers {
		mark := ""
		if e.ComputerID != "" && strings.EqualFold(e.ComputerID, r.DefaultComputer) {
			mark = "*"
		}
		role := strings.TrimSpace(e.Role)
		if role == "" {
			role = "-"
		}
		warm := strings.TrimSpace(e.WarmnessClass)
		if warm == "" {
			warm = "-"
		}
		state := strings.TrimSpace(e.State)
		if state == "" {
			state = "unknown"
		}
		fmt.Fprintf(w, "%-7s %-44s %-20s %-10s %-20s %s\n", mark, e.ComputerID, e.displayLabel(), role, warm, state)
	}
	return 0
}
