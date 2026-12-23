package platform

// The clip matcher's listing: every transcribed episode of the featured feeds
// published since a time, newest first. The transcription queue's listing
// (ListPodcastEpisodesForWorker) is the wrong read for the matcher: it shares a
// batch of at most 500 fairly across feeds, untranscribed episodes included, so
// on 2026-12-23 the matcher could see at most 500 of the 963 transcribed
// episodes in its window (one feed alone had 215) and most fresh stories had no
// clip.

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"time"
)

const (
	// podcastMaxTranscribedListing bounds one answer's size (about 700 bytes an
	// episode, about 2 MB). The oldest are left out, and the log says so.
	podcastMaxTranscribedListing = 3000
	// podcastTranscribedPerRound is how many indexed episodes of each feed one
	// batched read takes; a feed is read on only while it still has episodes
	// inside the window.
	podcastTranscribedPerRound = 8
)

// ListTranscribedPodcastEpisodes lists the featured feeds' transcribed episodes
// published at or after since. Feeds an account subscribes to are never listed:
// clips are public.
func (s *Service) ListTranscribedPodcastEpisodes(ctx context.Context, since time.Time, limit int) ([]PodcastEpisode, error) {
	og, err := s.podcastStore()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > podcastMaxTranscribedListing {
		limit = podcastMaxTranscribedListing
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(featured))
	for norm := range featured {
		keys = append(keys, podcastFeedEpisodeIndexKey(norm))
	}
	docs, err := s.getPodcastIndexDocs(ctx, og, keys)
	if err != nil {
		return nil, err
	}
	// Each index lists a feed's newest episodes first.
	pending := map[string][]string{}
	var unindexed []string
	for norm := range featured {
		doc, ok := docs[podcastFeedEpisodeIndexKey(norm)]
		switch {
		case !ok:
			unindexed = append(unindexed, norm)
		case len(doc.EpisodeIDs) > 0:
			pending[norm] = doc.EpisodeIDs[:min(len(doc.EpisodeIDs), podcastMaxEpisodesPerFeed)]
		}
	}
	var out []PodcastEpisode
	seen := map[string]bool{}
	if len(unindexed) > 0 {
		// Episodes written before the per-feed index existed. This read writes
		// nothing: the transcription queue's listing makes the missing index.
		sort.Strings(unindexed)
		found, err := s.fallbackPodcastEpisodes(ctx, og, unindexed)
		if err != nil {
			return nil, err
		}
		for _, eps := range found {
			for _, ep := range eps {
				if ep.HasTranscript && !seen[ep.EpisodeID] && (since.IsZero() || !ep.Published.Before(since)) {
					seen[ep.EpisodeID] = true
					out = append(out, ep)
				}
			}
		}
	}
	for len(pending) > 0 {
		round := map[string][]string{} // feed -> canonical ids read this round
		var all []string
		for norm, ids := range pending {
			n := min(len(ids), podcastTranscribedPerRound)
			for _, id := range ids[:n] {
				canonical, err := podcastCanonical(ogKindPodcastEpisode, id)
				if err != nil {
					return nil, err
				}
				round[norm] = append(round[norm], canonical)
				all = append(all, canonical)
			}
			pending[norm] = ids[n:]
		}
		objs, err := og.GetObjects(ctx, all)
		if err != nil {
			return nil, err
		}
		for norm, canonicals := range round {
			inWindow := false
			for _, canonical := range canonicals {
				o, ok := objs[canonical]
				if !ok || o.Tombstone {
					continue
				}
				var ep PodcastEpisode
				if json.Unmarshal(o.Body, &ep) != nil || ep.EpisodeID == "" || (!since.IsZero() && ep.Published.Before(since)) {
					continue
				}
				inWindow = true
				if n, nerr := NormalizeFeedURL(ep.FeedURL); nerr != nil || n != norm || !ep.HasTranscript || seen[ep.EpisodeID] {
					continue
				}
				seen[ep.EpisodeID] = true
				out = append(out, ep)
			}
			if !inWindow || len(pending[norm]) == 0 {
				delete(pending, norm)
			}
		}
	}
	podcastNewestFirst(out)
	if len(out) > limit {
		log.Printf("corpusd: podcast transcribed listing: %d episodes since %s, the newest %d answered", len(out), since.UTC().Format(time.RFC3339), limit)
		out = out[:limit]
	}
	return out, nil
}
