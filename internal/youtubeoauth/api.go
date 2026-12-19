package youtubeoauth

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	idPattern        = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	playlistPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	pageTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)
)

// MaxVideoIDs is the Data API's own limit on ids per videos.list call.
const MaxVideoIDs = 50

// ValidVideoID is a strict 11-character YouTube video id.
func ValidVideoID(id string) bool { return idPattern.MatchString(id) }

// ValidChannelID is a channel id as the API returns it.
func ValidChannelID(id string) bool { return playlistPattern.MatchString(id) }

// ValidPlaylistID is a playlist id.
func ValidPlaylistID(id string) bool { return playlistPattern.MatchString(id) }

// ValidPageToken is a provider page token.
func ValidPageToken(t string) bool { return pageTokenPattern.MatchString(t) }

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
	ChannelID string `json:"channel_id"`
	Title     string `json:"channel_title"`
}

// Channel reads the authenticated user's own channel.
func (c *Config) Channel(ctx context.Context, token string) (*ChannelIdentity, error) {
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title string `json:"title"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.get(ctx, token, "channels", url.Values{"part": {"snippet"}, "mine": {"true"}, "fields": {"items(id,snippet/title)"}}, &out); err != nil {
		return nil, err
	}
	if len(out.Items) == 0 || out.Items[0].ID == "" {
		return nil, &UpstreamError{Kind: ErrNotFound, Reason: "no_channel"}
	}
	return &ChannelIdentity{ChannelID: out.Items[0].ID, Title: out.Items[0].Snippet.Title}, nil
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
	for _, it := range in.Items {
		out.Items = append(out.Items, Playlist{PlaylistID: it.ID, Title: it.Snippet.Title, Description: it.Snippet.Description, Thumbnail: it.Snippet.Thumbnails.best(), ItemCount: it.ContentDetails.ItemCount, Privacy: it.Status.Privacy})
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
	q := url.Values{"part": {"snippet,contentDetails,status"}, "playlistId": {playlistID}, "maxResults": {"50"}}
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
		// An entry is available when it names a valid video that is not
		// private or deleted; the provider says so with a title and a status.
		item.Available = ValidVideoID(vid) && it.Status.Privacy != "private" && it.Snippet.Title != "Private video" && it.Snippet.Title != "Deleted video"
		if ValidVideoID(vid) {
			item.VideoID = vid
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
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
