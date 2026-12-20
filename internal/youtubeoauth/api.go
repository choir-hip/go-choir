package youtubeoauth

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	idPattern        = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	playlistPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	pageTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)
)

// MaxVideoIDs is the Data API's own limit on ids per videos.list call.
const (
	MaxVideoIDs           = 50
	MaxSearchQueryRunes   = 200
	DefaultLatestChannels = 20
	MaxLatestChannels     = 30
	latestPerChannel      = 5
	maxLatestItems        = 60
	latestConcurrency     = 5
)

// ValidVideoID is a strict 11-character YouTube video id.
func ValidVideoID(id string) bool { return idPattern.MatchString(id) }

// ValidChannelID is a channel id as the API returns it.
func ValidChannelID(id string) bool { return playlistPattern.MatchString(id) }

// ValidPlaylistID is a playlist id.
func ValidPlaylistID(id string) bool { return playlistPattern.MatchString(id) }

// ValidPageToken is a provider page token.
func ValidPageToken(t string) bool { return pageTokenPattern.MatchString(t) }

// ValidSearchQuery reports whether a user-supplied search query is non-empty,
// bounded, valid UTF-8, and free of control characters.
func ValidSearchQuery(q string) bool {
	q = strings.TrimSpace(q)
	if q == "" || !utf8.ValidString(q) || utf8.RuneCountInString(q) > MaxSearchQueryRunes {
		return false
	}
	for _, r := range q {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

type thumbnails map[string]struct {
	URL string `json:"url"`
}

func (t thumbnails) best() string {
	for _, k := range []string{"medium", "high", "default", "standard", "maxres"} {
		if v, ok := t[k]; ok && strings.HasPrefix(v.URL, "https://") {
			return v.URL
		}
	}
	return ""
}

// count parses the API's string-typed counts; absent or malformed is nil and
// is omitted from the answer, never invented.
func count(s string) *int64 {
	if s == "" {
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

// ChannelIdentity is the account the grant is for.
type ChannelIdentity struct {
	ChannelID       string `json:"channel_id"`
	Title           string `json:"channel_title"`
	LikesPlaylistID string `json:"likes_playlist_id,omitempty"`
}

// Channel reads the authenticated user's own channel.
func (c *Config) Channel(ctx context.Context, token string) (*ChannelIdentity, error) {
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title string `json:"title"`
			} `json:"snippet"`
			ContentDetails struct {
				RelatedPlaylists struct {
					Likes string `json:"likes"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "channels", url.Values{
		"part":   {"snippet,contentDetails"},
		"mine":   {"true"},
		"fields": {"items(id,snippet/title,contentDetails/relatedPlaylists/likes)"},
	}, &out); err != nil {
		return nil, err
	}
	if len(out.Items) == 0 || out.Items[0].ID == "" {
		return nil, &UpstreamError{Kind: ErrNotFound, Reason: "no_channel"}
	}
	likes := out.Items[0].ContentDetails.RelatedPlaylists.Likes
	if !ValidPlaylistID(likes) {
		likes = ""
	}
	return &ChannelIdentity{
		ChannelID:       out.Items[0].ID,
		Title:           out.Items[0].Snippet.Title,
		LikesPlaylistID: likes,
	}, nil
}

// Subscription is one subscribed channel with its public statistics.
type Subscription struct {
	SubscriptionID    string `json:"subscription_id"`
	ChannelID         string `json:"channel_id"`
	Title             string `json:"title"`
	Description       string `json:"description,omitempty"`
	Thumbnail         string `json:"thumbnail,omitempty"`
	UploadsPlaylistID string `json:"uploads_playlist_id,omitempty"`
	Subscribers       *int64 `json:"subscriber_count,omitempty"`
	Views             *int64 `json:"view_count,omitempty"`
	Videos            *int64 `json:"video_count,omitempty"`
}

// SubscriptionsPage is one page of subscriptions.
type SubscriptionsPage struct {
	Items         []Subscription `json:"items"`
	NextPageToken string         `json:"next_page_token,omitempty"`
	Total         *int64         `json:"total,omitempty"`
}

// Subscriptions lists subscriptions(mine) and enriches the page's channels in
// one batched channels.list call.
func (c *Config) Subscriptions(ctx context.Context, token, pageToken string) (*SubscriptionsPage, error) {
	q := url.Values{"part": {"snippet,contentDetails"}, "mine": {"true"}, "maxResults": {"50"}, "order": {"alphabetical"}}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var subs struct {
		NextPageToken string `json:"nextPageToken"`
		PageInfo      struct {
			TotalResults int64 `json:"totalResults"`
		} `json:"pageInfo"`
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				ResourceID  struct {
					ChannelID string `json:"channelId"`
				} `json:"resourceId"`
				Thumbnails thumbnails `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "subscriptions", q, &subs); err != nil {
		return nil, err
	}
	page := &SubscriptionsPage{Items: []Subscription{}, NextPageToken: subs.NextPageToken}
	if subs.PageInfo.TotalResults > 0 {
		t := subs.PageInfo.TotalResults
		page.Total = &t
	}
	var ids []string
	for _, it := range subs.Items {
		ch := it.Snippet.ResourceID.ChannelID
		if ch == "" || !ValidChannelID(ch) {
			continue
		}
		page.Items = append(page.Items, Subscription{SubscriptionID: it.ID, ChannelID: ch, Title: it.Snippet.Title, Description: it.Snippet.Description, Thumbnail: it.Snippet.Thumbnails.best()})
		ids = append(ids, ch)
	}
	if len(ids) == 0 {
		return page, nil
	}
	var chans struct {
		Items []struct {
			ID             string `json:"id"`
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
			Statistics struct {
				Views            string `json:"viewCount"`
				Subscribers      string `json:"subscriberCount"`
				Videos           string `json:"videoCount"`
				HiddenSubscriber bool   `json:"hiddenSubscriberCount"`
			} `json:"statistics"`
		} `json:"items"`
	}
	cq := url.Values{"part": {"snippet,statistics,contentDetails"}, "id": {strings.Join(ids, ",")}, "maxResults": {"50"}}
	if err := c.get(ctx, token, "channels", cq, &chans); err != nil {
		return nil, err
	}
	byID := map[string]int{}
	for i, it := range page.Items {
		byID[it.ChannelID] = i
	}
	for _, ch := range chans.Items {
		i, ok := byID[ch.ID]
		if !ok {
			continue
		}
		s := &page.Items[i]
		s.UploadsPlaylistID = ch.ContentDetails.RelatedPlaylists.Uploads
		s.Views = count(ch.Statistics.Views)
		s.Videos = count(ch.Statistics.Videos)
		if !ch.Statistics.HiddenSubscriber {
			s.Subscribers = count(ch.Statistics.Subscribers)
		}
	}
	return page, nil
}

// Playlist is one of the user's playlists.
type Playlist struct {
	PlaylistID  string `json:"playlist_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
	ItemCount   *int64 `json:"item_count,omitempty"`
	Privacy     string `json:"privacy_status,omitempty"`
}

// PlaylistsPage is one page of playlists.
type PlaylistsPage struct {
	Items         []Playlist `json:"items"`
	NextPageToken string     `json:"next_page_token,omitempty"`
}

// Playlists lists playlists(mine).
func (c *Config) Playlists(ctx context.Context, token, pageToken string) (*PlaylistsPage, error) {
	q := url.Values{"part": {"snippet,contentDetails,status"}, "mine": {"true"}, "maxResults": {"50"}}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var in struct {
		NextPageToken string `json:"nextPageToken"`
		Items         []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title       string     `json:"title"`
				Description string     `json:"description"`
				Thumbnails  thumbnails `json:"thumbnails"`
			} `json:"snippet"`
			ContentDetails struct {
				ItemCount *int64 `json:"itemCount"`
			} `json:"contentDetails"`
			Status struct {
				Privacy string `json:"privacyStatus"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "playlists", q, &in); err != nil {
		return nil, err
	}
	out := &PlaylistsPage{Items: []Playlist{}, NextPageToken: in.NextPageToken}
	seenLikes := map[string]bool{}
	for _, it := range in.Items {
		seenLikes[it.ID] = true
		out.Items = append(out.Items, Playlist{PlaylistID: it.ID, Title: it.Snippet.Title, Description: it.Snippet.Description, Thumbnail: it.Snippet.Thumbnails.best(), ItemCount: it.ContentDetails.ItemCount, Privacy: it.Status.Privacy})
	}
	// On page 1, prepend the channel's Liked videos playlist (typically "LL")
	// since playlists.list(mine=true) only returns custom user playlists.
	if pageToken == "" {
		ch, err := c.Channel(ctx, token)
		if err != nil {
			if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrInvalidGrant) || errors.Is(err, ErrQuota) {
				return nil, err
			}
		} else if ch.LikesPlaylistID != "" && !seenLikes[ch.LikesPlaylistID] {
			liked := Playlist{PlaylistID: ch.LikesPlaylistID, Title: "Liked videos", Privacy: "private"}
			out.Items = append([]Playlist{liked}, out.Items...)
		}
	}
	return out, nil
}

// PlaylistItem is one entry, in provider order. PlaylistItemID is unique per
// entry, so the same video listed twice survives as two entries.
type PlaylistItem struct {
	PlaylistItemID string `json:"playlist_item_id"`
	VideoID        string `json:"video_id,omitempty"`
	Title          string `json:"title"`
	ChannelTitle   string `json:"channel_title,omitempty"`
	Position       int64  `json:"position"`
	PublishedAt    string `json:"published_at,omitempty"`
	Thumbnail      string `json:"thumbnail,omitempty"`
	Privacy        string `json:"privacy_status,omitempty"`
	Available      bool   `json:"available"`
}

// PlaylistItemsPage is one page of a playlist.
type PlaylistItemsPage struct {
	PlaylistID    string         `json:"playlist_id"`
	Items         []PlaylistItem `json:"items"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

// PlaylistItems lists one playlist's entries.
func (c *Config) PlaylistItems(ctx context.Context, token, playlistID, pageToken string) (*PlaylistItemsPage, error) {
	return c.playlistItemsMax(ctx, token, playlistID, pageToken, 50)
}

// Video is one video's details.
type Video struct {
	VideoID       string `json:"video_id"`
	Title         string `json:"title"`
	ChannelID     string `json:"channel_id,omitempty"`
	ChannelTitle  string `json:"channel_title,omitempty"`
	PublishedAt   string `json:"published_at,omitempty"`
	Thumbnail     string `json:"thumbnail,omitempty"`
	Duration      string `json:"duration,omitempty"`
	ViewCount     *int64 `json:"view_count,omitempty"`
	LikeCount     *int64 `json:"like_count,omitempty"`
	CommentCount  *int64 `json:"comment_count,omitempty"`
	Embeddable    *bool  `json:"embeddable,omitempty"`
	PrivacyStatus string `json:"privacy_status,omitempty"`
	UploadStatus  string `json:"upload_status,omitempty"`
	LiveBroadcast string `json:"live_broadcast_content,omitempty"`
}

// VideosResult is a batched videos.list answer; ids the provider did not
// return (deleted, private) are named in Missing.
type VideosResult struct {
	Items   []Video  `json:"items"`
	Missing []string `json:"missing_ids,omitempty"`
}

// Videos reads up to MaxVideoIDs videos in one call. The ids must already be
// validated and de-duplicated.
func (c *Config) Videos(ctx context.Context, token string, ids []string) (*VideosResult, error) {
	q := url.Values{"part": {"snippet,contentDetails,statistics,status"}, "id": {strings.Join(ids, ",")}, "maxResults": {strconv.Itoa(MaxVideoIDs)}}
	var in struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title                string     `json:"title"`
				ChannelID            string     `json:"channelId"`
				ChannelTitle         string     `json:"channelTitle"`
				PublishedAt          string     `json:"publishedAt"`
				Thumbnails           thumbnails `json:"thumbnails"`
				LiveBroadcastContent string     `json:"liveBroadcastContent"`
			} `json:"snippet"`
			ContentDetails struct {
				Duration string `json:"duration"`
			} `json:"contentDetails"`
			Statistics struct {
				Views    string `json:"viewCount"`
				Likes    string `json:"likeCount"`
				Comments string `json:"commentCount"`
			} `json:"statistics"`
			Status struct {
				Embeddable   *bool  `json:"embeddable"`
				Privacy      string `json:"privacyStatus"`
				UploadStatus string `json:"uploadStatus"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "videos", q, &in); err != nil {
		return nil, err
	}
	out := &VideosResult{Items: []Video{}}
	got := map[string]bool{}
	for _, v := range in.Items {
		if !ValidVideoID(v.ID) {
			continue
		}
		got[v.ID] = true
		out.Items = append(out.Items, Video{VideoID: v.ID, Title: v.Snippet.Title, ChannelID: v.Snippet.ChannelID, ChannelTitle: v.Snippet.ChannelTitle, PublishedAt: v.Snippet.PublishedAt, Thumbnail: v.Snippet.Thumbnails.best(), Duration: v.ContentDetails.Duration, ViewCount: count(v.Statistics.Views), LikeCount: count(v.Statistics.Likes), CommentCount: count(v.Statistics.Comments), Embeddable: v.Status.Embeddable, PrivacyStatus: v.Status.Privacy, UploadStatus: v.Status.UploadStatus, LiveBroadcast: v.Snippet.LiveBroadcastContent})
	}
	for _, id := range ids {
		if !got[id] {
			out.Missing = append(out.Missing, id)
		}
	}
	return out, nil
}

// SearchItem is one embeddable video returned by YouTube search.list.
type SearchItem struct {
	VideoID       string `json:"video_id"`
	Title         string `json:"title"`
	ChannelID     string `json:"channel_id,omitempty"`
	ChannelTitle  string `json:"channel_title,omitempty"`
	PublishedAt   string `json:"published_at,omitempty"`
	Thumbnail     string `json:"thumbnail,omitempty"`
	LiveBroadcast string `json:"live_broadcast_content,omitempty"`
}

// SearchPage is one page of YouTube video search results.
type SearchPage struct {
	Query         string       `json:"query"`
	Items         []SearchItem `json:"items"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

// Search queries YouTube Data API search.list for embeddable videos (100 quota
// units per call; callers should only invoke this on explicit user submit and
// cache results within DataTTL).
func (c *Config) Search(ctx context.Context, token, query, pageToken string) (*SearchPage, error) {
	query = strings.TrimSpace(query)
	if !ValidSearchQuery(query) {
		return nil, &UpstreamError{Kind: ErrBadRequest, Reason: "bad_query"}
	}
	q := url.Values{
		"part":            {"snippet"},
		"type":            {"video"},
		"videoEmbeddable": {"true"},
		"maxResults":      {"25"},
		"q":               {query},
	}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var in struct {
		NextPageToken string `json:"nextPageToken"`
		Items         []struct {
			ID struct {
				Kind    string `json:"kind"`
				VideoID string `json:"videoId"`
			} `json:"id"`
			Snippet struct {
				Title                string     `json:"title"`
				ChannelID            string     `json:"channelId"`
				ChannelTitle         string     `json:"channelTitle"`
				PublishedAt          string     `json:"publishedAt"`
				Thumbnails           thumbnails `json:"thumbnails"`
				LiveBroadcastContent string     `json:"liveBroadcastContent"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "search", q, &in); err != nil {
		return nil, err
	}
	out := &SearchPage{Query: query, Items: []SearchItem{}, NextPageToken: in.NextPageToken}
	for _, it := range in.Items {
		if !ValidVideoID(it.ID.VideoID) {
			continue
		}
		out.Items = append(out.Items, SearchItem{
			VideoID:       it.ID.VideoID,
			Title:         it.Snippet.Title,
			ChannelID:     it.Snippet.ChannelID,
			ChannelTitle:  it.Snippet.ChannelTitle,
			PublishedAt:   it.Snippet.PublishedAt,
			Thumbnail:     it.Snippet.Thumbnails.best(),
			LiveBroadcast: it.Snippet.LiveBroadcastContent,
		})
	}
	return out, nil
}

// LatestItem is one recent upload from a subscribed YouTube channel.
type LatestItem struct {
	VideoID      string `json:"video_id"`
	Title        string `json:"title"`
	ChannelID    string `json:"channel_id,omitempty"`
	ChannelTitle string `json:"channel_title,omitempty"`
	PublishedAt  string `json:"published_at,omitempty"`
	Thumbnail    string `json:"thumbnail,omitempty"`
}

// LatestPage is a merged, newest-first stream of recent uploads across the
// user's subscribed channels.
type LatestPage struct {
	Items           []LatestItem `json:"items"`
	ChannelsChecked int          `json:"channels_checked"`
}

// LatestFromSubscriptions reads page 1 of the user's subscriptions and fetches
// up to latestPerChannel recent uploads from each channel's official uploads
// playlist (1 quota unit per channel, bounded concurrency). Individual 404/403
// channels are skipped; auth or quota errors abort and propagate.
func (c *Config) LatestFromSubscriptions(ctx context.Context, token string, maxChannels int) (*LatestPage, error) {
	if maxChannels <= 0 {
		maxChannels = DefaultLatestChannels
	}
	if maxChannels > MaxLatestChannels {
		maxChannels = MaxLatestChannels
	}
	subs, err := c.Subscriptions(ctx, token, "")
	if err != nil {
		return nil, err
	}
	var targets []Subscription
	for _, s := range subs.Items {
		if ValidPlaylistID(s.UploadsPlaylistID) {
			targets = append(targets, s)
			if len(targets) >= maxChannels {
				break
			}
		}
	}
	out := &LatestPage{Items: []LatestItem{}, ChannelsChecked: len(targets)}
	if len(targets) == 0 {
		return out, nil
	}

	fctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sem := make(chan struct{}, latestConcurrency)
	var (
		wg             sync.WaitGroup
		mu             sync.Mutex
		fatalErr       error
		firstTransient error
		succeeded      int
		rawItems       []LatestItem
	)
	for _, ch := range targets {
		wg.Add(1)
		go func(sub Subscription) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-fctx.Done():
				return
			}
			items, err := c.playlistItemsMax(fctx, token, sub.UploadsPlaylistID, "", latestPerChannel)
			if err != nil {
				if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
					return
				}
				mu.Lock()
				if fatalErr == nil && (errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrInvalidGrant) || errors.Is(err, ErrQuota)) {
					fatalErr = err
					cancel()
				} else if firstTransient == nil {
					firstTransient = err
				}
				mu.Unlock()
				return
			}
			var got []LatestItem
			for _, it := range items.Items {
				if !it.Available || !ValidVideoID(it.VideoID) {
					continue
				}
				title := it.ChannelTitle
				if title == "" {
					title = sub.Title
				}
				got = append(got, LatestItem{
					VideoID:      it.VideoID,
					Title:        it.Title,
					ChannelID:    sub.ChannelID,
					ChannelTitle: title,
					PublishedAt:  it.PublishedAt,
					Thumbnail:    it.Thumbnail,
				})
			}
			mu.Lock()
			succeeded++
			if len(got) > 0 {
				rawItems = append(rawItems, got...)
			}
			mu.Unlock()
		}(ch)
	}
	wg.Wait()
	if fatalErr != nil {
		return nil, fatalErr
	}
	if succeeded == 0 && firstTransient != nil {
		return nil, firstTransient
	}

	sort.Slice(rawItems, func(i, j int) bool {
		ti, oki := parsePublishedAt(rawItems[i].PublishedAt)
		tj, okj := parsePublishedAt(rawItems[j].PublishedAt)
		if oki && okj && !ti.Equal(tj) {
			return ti.After(tj)
		}
		if oki != okj {
			return oki
		}
		if rawItems[i].PublishedAt != rawItems[j].PublishedAt {
			return rawItems[i].PublishedAt > rawItems[j].PublishedAt
		}
		return rawItems[i].VideoID < rawItems[j].VideoID
	})
	seen := map[string]bool{}
	for _, it := range rawItems {
		if seen[it.VideoID] {
			continue
		}
		seen[it.VideoID] = true
		out.Items = append(out.Items, it)
		if len(out.Items) >= maxLatestItems {
			break
		}
	}
	return out, nil
}

func parsePublishedAt(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (c *Config) playlistItemsMax(ctx context.Context, token, playlistID, pageToken string, maxResults int) (*PlaylistItemsPage, error) {
	q := url.Values{"part": {"snippet,contentDetails,status"}, "playlistId": {playlistID}, "maxResults": {strconv.Itoa(maxResults)}}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var in struct {
		NextPageToken string `json:"nextPageToken"`
		Items         []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title                  string     `json:"title"`
				VideoOwnerChannelTitle string     `json:"videoOwnerChannelTitle"`
				Position               int64      `json:"position"`
				PublishedAt            string     `json:"publishedAt"`
				Thumbnails             thumbnails `json:"thumbnails"`
				ResourceID             struct {
					VideoID string `json:"videoId"`
				} `json:"resourceId"`
			} `json:"snippet"`
			ContentDetails struct {
				VideoID string `json:"videoId"`
			} `json:"contentDetails"`
			Status struct {
				Privacy string `json:"privacyStatus"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "playlistItems", q, &in); err != nil {
		return nil, err
	}
	out := &PlaylistItemsPage{PlaylistID: playlistID, Items: []PlaylistItem{}, NextPageToken: in.NextPageToken}
	for _, it := range in.Items {
		vid := it.ContentDetails.VideoID
		if vid == "" {
			vid = it.Snippet.ResourceID.VideoID
		}
		item := PlaylistItem{PlaylistItemID: it.ID, Title: it.Snippet.Title, ChannelTitle: it.Snippet.VideoOwnerChannelTitle, Position: it.Snippet.Position, PublishedAt: it.Snippet.PublishedAt, Thumbnail: it.Snippet.Thumbnails.best(), Privacy: it.Status.Privacy}
		item.Available = ValidVideoID(vid) && it.Status.Privacy != "private" && it.Snippet.Title != "Private video" && it.Snippet.Title != "Deleted video"
		if ValidVideoID(vid) {
			item.VideoID = vid
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
