// Package ossreporter holds the canonical identifiers for K15 Track 3c-1's
// first-party oss-reporter desk, its Choir Beat lineage and the metadata keys
// carried by its primary-artifact captures.
package ossreporter

const (
	// DeskID is the world-machine desk entity ID of the oss-reporter desk and
	// the SourceDeskID stamped on its self-report captures (Law L9).
	DeskID = "desk:oss-reporter"

	// ChoirBeatSlug is the newsroom beat under which the desk's lineage lives.
	ChoirBeatSlug = "ai/multi-agent-systems/choir"

	// ProviderGitHubRepo is the only source-api provider the desk may call.
	ProviderGitHubRepo = "github_repo"

	// Capture metadata keys an oss-reporter capture carries.
	MetadataEvidenceClass = "evidence_class"
	MetadataRepo          = "repo"
	MetadataSHA           = "sha"

	// EvidenceClassPrimaryArtifact marks a capture as a primary artifact from
	// the repository itself (release, pull request or commit metadata).
	EvidenceClassPrimaryArtifact = "primary_artifact"

	// SourceIDPrefix is the source schedule id prefix for a repo source.
	SourceIDPrefix = "github_repo:"
)
