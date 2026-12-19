package agentcore

import (
	"context"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/ossreporter"
)

// K15 Track 3c-1: the oss-reporter desk's GitHub metadata captures are Choir
// self-report captures under the Choir Beat. They carry the GitHub URL as
// body_ref and primary_artifact metadata (repo, sha), set SourceDeskID so Law
// L9 never counts them as independent external outlets, and register the desk
// as a child of the Choir Beat.

func isGitHubRepoSourceID(sourceID string) bool {
	return strings.HasPrefix(strings.TrimSpace(sourceID), ossreporter.SourceIDPrefix)
}

func isOSSReporterSource(sourceID string, captured []sourcegraph.CapturedItem) bool {
	if isGitHubRepoSourceID(sourceID) {
		return true
	}
	for _, item := range captured {
		if strings.EqualFold(strings.TrimSpace(item.Metadata[ossreporter.MetadataEvidenceClass]), ossreporter.EvidenceClassPrimaryArtifact) {
			return true
		}
	}
	return false
}

func ossReporterCaptureFields(sourceID string, item sourcegraph.CapturedItem) (bodyRef, sourceDeskID string, metadata map[string]string) {
	meta := map[string]string{}
	for k, v := range item.Metadata {
		if k = strings.TrimSpace(k); k != "" {
			meta[k] = v
		}
	}
	primary := strings.EqualFold(strings.TrimSpace(meta[ossreporter.MetadataEvidenceClass]), ossreporter.EvidenceClassPrimaryArtifact)
	githubSource := isGitHubRepoSourceID(sourceID)
	if !primary && !githubSource {
		return "", "", nil
	}
	url := strings.TrimSpace(item.URL)
	repo := strings.TrimSpace(meta[ossreporter.MetadataRepo])
	if repo == "" {
		if strings.HasPrefix(strings.TrimSpace(sourceID), ossreporter.SourceIDPrefix) {
			repo = strings.TrimPrefix(strings.TrimSpace(sourceID), ossreporter.SourceIDPrefix)
		} else if r, ok := parseGitHubRepoFromURL(url); ok {
			repo = r
		}
	}
	if repo != "" {
		meta[ossreporter.MetadataRepo] = repo
	}
	if strings.TrimSpace(meta[ossreporter.MetadataSHA]) == "" {
		if sha := parseGitHubCommitSHAFromURL(url); sha != "" {
			meta[ossreporter.MetadataSHA] = sha
		}
	}
	if _, has := meta[ossreporter.MetadataSHA]; !has {
		meta[ossreporter.MetadataSHA] = ""
	}
	meta[ossreporter.MetadataEvidenceClass] = ossreporter.EvidenceClassPrimaryArtifact
	if url != "" {
		bodyRef = url
	}
	return bodyRef, ossreporter.DeskID, meta
}

func parseGitHubRepoFromURL(raw string) (string, bool) {
	const prefix = "https://github.com/"
	if !strings.HasPrefix(raw, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(raw, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return "", false
	}
	repo := parts[0] + "/" + parts[1]
	if strings.Contains(repo, "..") || strings.ContainsAny(repo, "?#@") {
		return "", false
	}
	return repo, true
}

func parseGitHubCommitSHAFromURL(raw string) string {
	const marker = "/commit/"
	if i := strings.Index(raw, marker); i >= 0 {
		sha := raw[i+len(marker):]
		if j := strings.IndexAny(sha, "/?#"); j >= 0 {
			sha = sha[:j]
		}
		if len(sha) >= 7 && len(sha) <= 64 {
			return sha
		}
	}
	return ""
}

func (rt *Runtime) registerOSSReporterLineage(ctx context.Context, ownerID, computerID string, at time.Time) error {
	if rt == nil || rt.store == nil {
		return nil
	}
	// registerWorldMachineChildLineage expects a canonical newsroom beat ID.
	parent := worldmachine.NewsroomBeatEntityID(ossreporter.ChoirBeatSlug)
	return rt.registerWorldMachineChildLineage(ctx, ownerID, computerID, parent, ossreporter.DeskID, at)
}
