package agentcore

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/publicsite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

var storyBareRouteVersionRE = regexp.MustCompile(`/v[0-9]+/?$`)

// bareStoryRouteFromPermalink strips the /v<n> suffix from a published
// version's permalink, returning the bare story route (/pub/texture/<slug>).
func bareStoryRouteFromPermalink(permalink string) string {
	path := strings.TrimSpace(permalink)
	if u, err := url.Parse(path); err == nil && u.Path != "" {
		path = u.Path
	}
	path = "/" + strings.TrimLeft(path, "/")
	path = strings.TrimRight(path, "/")
	path = storyBareRouteVersionRE.ReplaceAllString(path, "")
	if !strings.HasPrefix(path, "/pub/texture/") || path == "/pub/texture" {
		return ""
	}
	return path
}

// storyExportReadURL is the plain-text export URL research reads and cites
// for a bare story route.
func storyExportReadURL(route string) string {
	route = strings.TrimSpace(route)
	if route == "" {
		return ""
	}
	q := url.Values{"route": {route}, "format": {"txt"}, "raw": {"1"}}
	return strings.TrimRight(publicsite.DefaultBaseURL, "/") + "/api/platform/publications/export?" + q.Encode()
}

// relatedStoryRoute resolves the published route of a related story for a
// Texture frame: the route observed at publish in this process when present,
// else the deterministic route from the story's title and publication id when
// the local lifecycle record is a publish-auto story. Without one it returns
// empty, so unresolved or non-story relations carry no misleading link.
func (rt *Runtime) relatedStoryRoute(ctx context.Context, ownerID, computerID, docID string) (route, readURL string) {
	if rt == nil || strings.TrimSpace(docID) == "" {
		return "", ""
	}
	if pub := rt.storyPublisher(); pub != nil {
		if routes, ok := pub.(StoryRoutePublisher); ok {
			if got, found := routes.PublishedRoute(ownerID, computerID, docID); found {
				route = strings.TrimSpace(got)
			}
		}
	}
	if route == "" && rt.store != nil {
		doc, err := rt.store.GetLifecycleDocument(ctx, ownerID, computerID, docID)
		if err == nil && strings.TrimSpace(doc.Title) != "" {
			if trajectory, terr := rt.store.GetLifecycleTrajectory(ctx, ownerID, computerID, doc.TrajectoryID); terr == nil && types.StoryPublishesAuto(trajectory) {
				route = "/pub/texture/" + frameRouteSlug(doc.Title) + "-" + shortPubIDSuffix(types.StoryPublicationID(ownerID, docID))
			}
		}
	}
	route = bareStoryRouteFromPermalink(route)
	if route == "" {
		return "", ""
	}
	return route, storyExportReadURL(route)
}

func frameRouteSlug(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return deskmanifest.DocumentCustodianName()
	}
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(r)
			lastDash = false
		case unicode.IsSpace(r) || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 96 {
		slug = strings.Trim(slug[:96], "-")
	}
	if slug == "" {
		return deskmanifest.DocumentCustodianName()
	}
	return slug
}
