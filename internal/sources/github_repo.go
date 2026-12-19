package sources

import (
	"regexp"
	"strings"
)

// GitHubRepoSourcePrefix names the registry/source id form of a github_repo
// source: github_repo:<owner>/<repo>.
const GitHubRepoSourcePrefix = "github_repo:"

var reGitHubRepoSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,38}/[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// ValidGitHubRepo reports whether repo is a strict owner/repo slug with no
// path traversal, URL, query or extra path segment.
func ValidGitHubRepo(repo string) bool {
	repo = strings.TrimSpace(repo)
	if !reGitHubRepoSlug.MatchString(repo) || strings.Contains(repo, "..") {
		return false
	}
	return true
}

// GitHubRepoFromSourceID extracts owner/repo from github_repo:<owner>/<repo>.
func GitHubRepoFromSourceID(sourceID string) (string, bool) {
	sourceID = strings.TrimSpace(sourceID)
	if !strings.HasPrefix(sourceID, GitHubRepoSourcePrefix) {
		return "", false
	}
	repo := strings.TrimPrefix(sourceID, GitHubRepoSourcePrefix)
	if !ValidGitHubRepo(repo) {
		return "", false
	}
	return repo, true
}

// GitHubRepoURL returns the canonical public GitHub URL for repo.
func GitHubRepoURL(repo string) string {
	repo = strings.TrimSpace(repo)
	if !ValidGitHubRepo(repo) {
		return ""
	}
	return "https://github.com/" + repo
}

// ParseGitHubRepoURL accepts only a canonical https://github.com/<owner>/<repo>
// URL (with an optional trailing slash) and returns owner/repo.
func ParseGitHubRepoURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, "/")
	const prefix = "https://github.com/"
	if !strings.HasPrefix(raw, prefix) || strings.ContainsAny(raw, "?#@") {
		return "", false
	}
	repo := strings.TrimPrefix(raw, prefix)
	if strings.Contains(repo, "://") || strings.Count(repo, "/") != 1 || !ValidGitHubRepo(repo) {
		return "", false
	}
	return repo, true
}

// NewGitHubRepoSource builds the registry-shaped source for one repository.
func NewGitHubRepoSource(repo string) Source {
	repo = strings.TrimSpace(repo)
	if !ValidGitHubRepo(repo) {
		return Source{}
	}
	return Source{
		ID:                  GitHubRepoSourcePrefix + repo,
		Type:                SourceTypeGitHubRepo,
		Name:                "GitHub " + repo,
		URL:                 GitHubRepoURL(repo),
		RelayKind:           RelayKindMixed,
		Verticals:           []string{"ai", "software"},
		Languages:           []string{"en"},
		Regions:             []string{"global"},
		PollIntervalSeconds: 3600,
		MaxItemsPerPoll:     30,
		RateLimit:           "GitHub REST authenticated rate limit; gateway provider backoff on 429/403",
		ConditionalMode:     "none",
		TOSClass:            "public_repository",
		RobotsPolicy:        "github_api",
		AuthPolicy:          "gateway_bearer",
		StoreBodyPolicy:     "bounded_metadata",
		RetentionDays:       90,
	}
}
