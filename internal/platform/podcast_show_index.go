package platform

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// One lazy reconstruction per corpus service, including pre-feed_norm rows.
// Writers overlay changes during reconstruction without holding a lock over
// database work. Unrelated clip cache resets never discard this index.
type podcastShowIndex struct {
	init  sync.Mutex
	mu    sync.Mutex
	ready bool
	feeds map[string]map[string]PodcastEpisode
	clips map[string]map[string]string
}

func (idx *podcastShowIndex) recordEpisode(ep PodcastEpisode) {
	norm, err := NormalizeFeedURL(ep.FeedURL)
	if err != nil {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.feeds == nil {
		return
	}
	if idx.feeds[norm] == nil {
		idx.feeds[norm] = map[string]PodcastEpisode{}
	}
	idx.feeds[norm][ep.EpisodeID] = PodcastEpisode{EpisodeID: ep.EpisodeID, Title: ep.Title, Published: ep.Published, HasTranscript: ep.HasTranscript, DurationSeconds: ep.DurationSeconds}
}

func (idx *podcastShowIndex) recordClip(row podcastClipRow, removed bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.clips == nil {
		return
	}
	if idx.clips[row.EpisodeID] == nil {
		idx.clips[row.EpisodeID] = map[string]string{}
	}
	routes := idx.clips[row.EpisodeID]
	if removed {
		routes[row.ClipID] = ""
	} else {
		routes[row.ClipID] = row.StoryRoute
	}
}

func (idx *podcastShowIndex) load(ctx context.Context, og *ObjectGraphStore) error {
	idx.init.Lock()
	defer idx.init.Unlock()
	if idx.ready {
		return nil
	}
	idx.mu.Lock()
	idx.feeds = map[string]map[string]PodcastEpisode{}
	idx.clips = map[string]map[string]string{}
	idx.mu.Unlock()
	base := podcastShowIndex{feeds: map[string]map[string]PodcastEpisode{}, clips: map[string]map[string]string{}}
	for _, kind := range []objectgraph.ObjectKind{ogKindPodcastEpisode, ogKindPodcastClip} {
		for cursor := ""; ; {
			rows, err := og.ListObjectsByKindPage(ctx, kind, podcastOwner, cursor, 256)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for _, obj := range rows {
				if obj.Tombstone {
					continue
				}
				if kind == ogKindPodcastEpisode {
					var ep PodcastEpisode
					if json.Unmarshal(obj.Body, &ep) != nil {
						log.Print("corpusd: skipping malformed show episode")
						continue
					}
					base.recordEpisode(ep)
				} else {
					var clip podcastClipRow
					if json.Unmarshal(obj.Body, &clip) != nil {
						log.Print("corpusd: skipping malformed show clip")
						continue
					}
					base.recordClip(clip, false)
				}
			}
			cursor = rows[len(rows)-1].CanonicalID
		}
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	for norm, updates := range idx.feeds {
		if base.feeds[norm] == nil {
			base.feeds[norm] = updates
			continue
		}
		for id, ep := range updates {
			base.feeds[norm][id] = ep
		}
	}
	for ep, updates := range idx.clips {
		if base.clips[ep] == nil {
			base.clips[ep] = updates
			continue
		}
		for id, route := range updates {
			base.clips[ep][id] = route
		}
	}
	idx.feeds, idx.clips = base.feeds, base.clips
	idx.ready = true
	return nil
}

func (idx *podcastShowIndex) read(ctx context.Context, og *ObjectGraphStore, norm string) ([]PodcastEpisode, []PodcastClip, error) {
	if err := idx.load(ctx, og); err != nil {
		return nil, nil, err
	}
	idx.mu.Lock()
	var eps []PodcastEpisode
	var clips []PodcastClip
	for _, ep := range idx.feeds[norm] {
		eps = append(eps, ep)
		for id, route := range idx.clips[ep.EpisodeID] {
			if route != "" {
				clips = append(clips, PodcastClip{ClipID: id, Published: ep.Published, Story: PodcastClipStory{Route: route}})
			}
		}
	}
	idx.mu.Unlock()
	podcastNewestFirst(eps)
	sort.Slice(clips, func(i, j int) bool {
		if clips[i].Published.Equal(clips[j].Published) {
			return clips[i].ClipID < clips[j].ClipID
		}
		return clips[i].Published.After(clips[j].Published)
	})
	return eps, clips, nil
}
