package podcastworker

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"
)

// feedList is the operator's feed file (config/podcast-feeds.json).
type feedList struct {
	Feeds []struct {
		Show string `json:"show"`
		URL  string `json:"url"`
	} `json:"feeds"`
}

func RunIntake(ctx context.Context, c *Client, path string, perFeed int) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var list feedList
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("feed list %s: %w", path, err)
	}
	var seed []FeedSpec
	for _, f := range list.Feeds {
		seed = append(seed, FeedSpec{Show: f.Show, URL: f.URL})
	}
	// The operator's list is the public list: say so first, so its clips may be shown.
	if err := c.ListFeeds(ctx, seed); err != nil {
		log.Printf("the operator's feed list could not be published (it is still polled): %v", err)
	}
	// The feeds polled are the operator's list, and only it.
	httpc := SafeClient(60 * time.Second)
	var all []Episode
	dropped := 0
	for _, f := range seed {
		eps, err := FetchFeed(ctx, httpc, f.URL, f.Show)
		if err != nil {
			log.Printf("feed %q skipped: %v", f.URL, err)
			continue
		}
		if len(eps) > perFeed {
			eps = eps[:perFeed]
		}
		// Items the server would refuse are not posted, so they cannot cost the
		// others their request.
		good, bad := ValidEpisodes(eps, time.Now())
		dropped += bad
		all = append(all, good...)
	}
	if len(all) == 0 {
		return fmt.Errorf("no feed gave a usable item (%d dropped)", dropped)
	}
	recorded, fresh, skipped, err := c.PostEpisodes(ctx, all)
	log.Printf("intake: %d feeds, episodes recorded: %d (new %d), %d dropped here, %d skipped by the server", len(seed), recorded, fresh, dropped, skipped)
	return err
}

// KeepTrack stores an episode's fingerprint track for the matcher, and drops
// tracks older than the clips' story window by a margin.
func KeepTrack(tracks *TrackStore, episodeID string, res Result) {
	if err := tracks.Save(episodeID, res); err != nil {
		log.Printf("episode %s: fingerprint track not kept (its clips will be written without a fingerprint): %v", episodeID, err)
	}
	tracks.Prune(10 * 24 * time.Hour)
}
