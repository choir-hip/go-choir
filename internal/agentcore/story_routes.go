package agentcore

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/publicsite"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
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

func (rt *Runtime) publishedStoryReader() researchtools.PublishedStoryReader {
	if rt == nil {
		return nil
	}
	if rt.researchDeps != nil {
		if r, ok := rt.researchDeps.Captures.(researchtools.PublishedStoryReader); ok && r != nil {
			return r
		}
	}
	if tc, ok := rt.TextureCaptures().(*researchtools.TextureCaptures); ok && tc != nil {
		return tc.PublishedStoryReader()
	}
	return nil
}

func (rt *Runtime) cachedStoryRoute(ownerID, docID string) string {
	key := ownerID + "\x00" + docID
	rt.relatedStoryRouteMu.Lock()
	defer rt.relatedStoryRouteMu.Unlock()
	return rt.relatedStoryRouteCache[key]
}

const maxRelatedStoryRouteCache = 4096

func (rt *Runtime) storeCachedStoryRoute(ownerID, docID, route string) {
	if route == "" {
		return
	}
	key := ownerID + "\x00" + docID
	rt.relatedStoryRouteMu.Lock()
	if rt.relatedStoryRouteCache == nil || len(rt.relatedStoryRouteCache) >= maxRelatedStoryRouteCache {
		rt.relatedStoryRouteCache = map[string]string{}
	}
	rt.relatedStoryRouteCache[key] = route
	rt.relatedStoryRouteMu.Unlock()
}

// relatedStoryInfo resolves the active published route and headline of a
// related story for a Texture frame directly from the corpus (never guessing a
// stale-title slug when corpusd is configured).
func (rt *Runtime) relatedStoryInfo(ctx context.Context, ownerID, computerID, docID string) (route, title string) {
	if rt == nil || strings.TrimSpace(docID) == "" {
		return "", ""
	}
	lifecycleAuto := false
	if rt.store != nil {
		if doc, err := rt.store.GetLifecycleDocument(ctx, ownerID, computerID, docID); err == nil {
			title = strings.TrimSpace(doc.Title)
			if title != "" {
				if trajectory, terr := rt.store.GetLifecycleTrajectory(ctx, ownerID, computerID, doc.TrajectoryID); terr == nil && types.StoryPublishesAuto(trajectory) {
					lifecycleAuto = true
				}
			}
		}
	}
	if pub := rt.storyPublisher(); pub != nil {
		if routes, ok := pub.(StoryRoutePublisher); ok {
			if got, found := routes.PublishedRoute(ownerID, computerID, docID); found {
				route = bareStoryRouteFromPermalink(got)
			}
		}
	}
	if route == "" {
		route = rt.cachedStoryRoute(ownerID, docID)
	}
	if route == "" {
		if reader := rt.publishedStoryReader(); reader != nil {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			res, _, err := reader.ReadPublishedStory(rctx, texturewrite.PublishedStoryRef{
				PublicationID: types.StoryPublicationID(ownerID, docID),
			}, 0, 1)
			cancel()
			if err == nil && res != nil {
				if got := bareStoryRouteFromPermalink(res.RoutePath); got != "" {
					route = got
					rt.storeCachedStoryRoute(ownerID, docID, got)
				}
				if title == "" {
					title = strings.TrimSpace(res.Title)
				}
			}
		} else if lifecycleAuto && title != "" {
			// Offline fallback only when no PublishedStoryReader is configured.
			route = bareStoryRouteFromPermalink("/pub/texture/" + frameRouteSlug(title) + "-" + shortPubIDSuffix(types.StoryPublicationID(ownerID, docID)))
		}
	}
	return route, title
}

// relatedStoryRoute resolves the published route of a related story for a
// Texture frame, returning an empty legacy readURL (Texture reads routes
// directly from corpusd via choir.ReadCapture).
func (rt *Runtime) relatedStoryRoute(ctx context.Context, ownerID, computerID, docID string) (route, readURL string) {
	route, _ = rt.relatedStoryInfo(ctx, ownerID, computerID, docID)
	return route, ""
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
