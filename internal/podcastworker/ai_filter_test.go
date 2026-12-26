package podcastworker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Failure list (Podcast Slice 6 — skip AI-generated podcasts):
//   F1. ParseFeed drops channel-level <generator>, <description>,
//       <itunes:summary>, <itunes:author>, <itunes:owner>, and <link>.
//   F2. No DetectSyntheticAIPodcast(feedURL, meta) detector exists for AI
//       podcast networks/hosts, generators, and channel self-declarations.
//   F3. Naive AI keyword matching would false-positive on human-hosted shows
//       *about* AI (TWIML, NVIDIA AI, Super Data Science, ThursdAI, Hard Fork,
//       Latent Space, Practical AI, Cognitive Revolution, No Priors, Eye on AI,
//       Lex Fridman, Dwarkesh, Y Combinator, Shell Game, Machine Gods, etc.).
//   F4. FetchFeedConditional / FetchFeed / RunIntake do not skip detected
//       AI-generated feeds or log "skipping ai-generated podcast feed".
//   F5. Client lacks UnlistFeeds (PUT .../feeds/listed with "listed": false),
//       and auto-unlisting must never unlist feeds merely absent from seed.
//   F6. Tiered intake must cool down detected AI feeds without losing the
//       reason, and ListFeeds must not re-list seed URLs on the AI blocklist.

func TestAI1_ParseFeedWithMetaCapturesChannelMetadata(t *testing.T) {
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Latin America Crew</title>
    <link>https://morningcrew.net/shows/latin-america-crew/</link>
    <generator>Morning Crew</generator>
    <description><![CDATA[<p>Daily localized news updates.</p>]]></description>
    <itunes:summary>Summary for Latin America Crew.</itunes:summary>
    <itunes:author>Colleen Brandvold &amp; Brian Tarkington</itunes:author>
    <itunes:owner>
      <itunes:name>Morning Crew</itunes:name>
      <itunes:email>podcast@morningcrew.net</itunes:email>
    </itunes:owner>
    <item>
      <title>Episode 1</title>
      <description>Item description should not overwrite channel description.</description>
      <guid>g1</guid>
      <pubDate>Fri, 25 Dec 2026 12:00:00 +0000</pubDate>
      <enclosure url="https://cdn.example.test/e1.mp3" type="audio/mpeg"/>
    </item>
  </channel>
</rss>`

	eps, meta, err := ParseFeedWithMeta("https://feeds.morningcrew.net/latin-america-crew.xml", strings.NewReader(xmlDoc), "", 5)
	if err != nil {
		t.Fatalf("ParseFeedWithMeta: %v", err)
	}
	if len(eps) != 1 || eps[0].Show != "Latin America Crew" {
		t.Fatalf("unexpected episodes: %+v", eps)
	}
	if meta.Title != "Latin America Crew" {
		t.Fatalf("Title = %q", meta.Title)
	}
	if meta.Generator != "Morning Crew" {
		t.Fatalf("Generator = %q", meta.Generator)
	}
	if meta.Description != "Daily localized news updates." {
		t.Fatalf("Description = %q", meta.Description)
	}
	if meta.ItunesSummary != "Summary for Latin America Crew." {
		t.Fatalf("ItunesSummary = %q", meta.ItunesSummary)
	}
	if meta.ItunesAuthor != "Colleen Brandvold & Brian Tarkington" {
		t.Fatalf("ItunesAuthor = %q", meta.ItunesAuthor)
	}
	if meta.ItunesOwnerName != "Morning Crew" || meta.ItunesOwnerEmail != "podcast@morningcrew.net" {
		t.Fatalf("ItunesOwner = %q <%s>", meta.ItunesOwnerName, meta.ItunesOwnerEmail)
	}
	if meta.Link != "https://morningcrew.net/shows/latin-america-crew/" {
		t.Fatalf("Link = %q", meta.Link)
	}

	// Existing ParseFeed wrapper still works identically.
	eps2, err := ParseFeed("https://feeds.morningcrew.net/latin-america-crew.xml", strings.NewReader(xmlDoc), "Override Name", 5)
	if err != nil || len(eps2) != 1 || eps2[0].Show != "Override Name" {
		t.Fatalf("ParseFeed wrapper = %+v err=%v", eps2, err)
	}
}

func TestAI2_DetectSyntheticAIPodcastPositives(t *testing.T) {
	cases := []struct {
		name string
		url  string
		meta FeedChannelMeta
	}{
		{
			name: "morning crew host and generator",
			url:  "https://feeds.morningcrew.net/latin-america-crew.xml",
			meta: FeedChannelMeta{Title: "Latin America Crew", Generator: "Morning Crew", ItunesOwnerEmail: "podcast@morningcrew.net"},
		},
		{
			name: "morning crew generator on custom mirror",
			url:  "https://example.org/feed.xml",
			meta: FeedChannelMeta{Title: "Some Daily", Generator: "Morning Crew"},
		},
		{
			name: "wondercraft generator",
			url:  "https://feeds.example.org/wc.xml",
			meta: FeedChannelMeta{Title: "Daily Brief", Generator: "Wondercraft AI"},
		},
		{
			name: "jellypod generator",
			url:  "https://feeds.example.org/jp.xml",
			meta: FeedChannelMeta{Title: "Tech Digest", Generator: "Jellypod"},
		},
		{
			name: "notebooklm in description",
			url:  "https://rss.beehiiv.com/podcasts/example.xml",
			meta: FeedChannelMeta{Title: "Climate News", Description: "In some cases, discussions may be created by NotebookLM."},
		},
		{
			name: "spoken by ai url slug",
			url:  "https://media.rss.com/realestatedailynewsspokenbyai/feed.xml",
			meta: FeedChannelMeta{Title: "Real Estate Intelligence Daily"},
		},
		{
			name: "lanternpodcasts host and generator",
			url:  "https://www.lanternpodcasts.com/topfive/podcast/ai-daily-briefing/feed.xml",
			meta: FeedChannelMeta{Title: "AI News for Builders, by Lantern", Generator: "Lantern TopFive"},
		},
		{
			name: "ai-hosted daily briefing",
			url:  "https://example.org/brief.xml",
			meta: FeedChannelMeta{Title: "Market Brief", Description: "AI-hosted daily briefing covering stocks and rates."},
		},
		{
			name: "ai-narrated description",
			url:  "https://www.spreaker.com/show/6866878/episodes/feed",
			meta: FeedChannelMeta{Title: "The Quark Side", Description: "This podcast is AI-narrated."},
		},
		{
			name: "ai-voiced description",
			url:  "https://orque.us/podcast/rss.xml",
			meta: FeedChannelMeta{Title: "Orque Daily", Description: "Energy and commodity markets. Voiced with AI."},
		},
		{
			name: "narrated with ai voices",
			url:  "https://geopolitics.pibrief.com/podcast.xml",
			meta: FeedChannelMeta{Title: "The Geopolitics Brief", Description: "Narrated with AI-generated voices."},
		},
		{
			name: "synthetic voice disclosure",
			url:  "https://podcast.solasintel.com/feed.xml",
			meta: FeedChannelMeta{Title: "SOLAS Intel", Description: "Read by synthetic voices, Sideri and Richard; neither is a real person."},
		},
		{
			name: "ai-generated podcast self-declaration",
			url:  "https://example.org/aigen.xml",
			meta: FeedChannelMeta{Title: "Daily Brief", Description: "An AI-generated podcast covering world events."},
		},
		{
			name: "two ai hosts",
			url:  "https://feed.ausha.co/8dO4dsZd1l7W",
			meta: FeedChannelMeta{Title: "The Geopolitics & Fragile States Podcast", Description: "Nora and Daniel, two AI hosts, challenge each other."},
		},
		{
			name: "ai avatar presenter",
			url:  "https://anchor.fm/s/ea39b288/podcast/rss",
			meta: FeedChannelMeta{Title: "London Real News", Description: "Presented by AI Brian, Brian Rose's AI avatar."},
		},
		{
			name: "host voices are ai-created",
			url:  "https://anchor.fm/s/10fa4a190/podcast/rss",
			meta: FeedChannelMeta{Title: "The Pharma Closeout", Description: "Host voices are AI-created."},
		},
		{
			name: "elevenlabs generator",
			url:  "https://example.org/11.xml",
			meta: FeedChannelMeta{Title: "Quick Recap", Generator: "ElevenLabs"},
		},
		{
			name: "piper tts disclosure",
			url:  "https://blog.okado.online/feed/podcast/en/",
			meta: FeedChannelMeta{Title: "AAA NEWS", Description: "The narration is a synthetic voice made with Piper TTS."},
		},
		{
			name: "askwho casts ai author",
			url:  "https://api.substack.com/feed/podcast/2809465.rss",
			meta: FeedChannelMeta{Title: "Don't Worry About the Vase", ItunesAuthor: "Zvi Mowshowitz, produced by Askwho Casts AI"},
		},
		{
			name: "every word written by ai",
			url:  "https://feeds.transistor.fm/the-angus-briefing",
			meta: FeedChannelMeta{Title: "The Angus Briefing", Description: "Every word of it was written by AI. We only pressed record."},
		},
		{
			name: "slice 5 removed host jumpdaily",
			url:  "https://jumpdaily.news/podcast/feed.xml",
			meta: FeedChannelMeta{Title: "The DAIly"},
		},
		{
			name: "slice 5 removed host metacurate",
			url:  "https://www.metacurate.io/podcasts/daily/rss",
			meta: FeedChannelMeta{Title: "metacurate.io: daily AI tech brief"},
		},
		{
			name: "slice 5 removed url gist.kudinov.com/ai",
			url:  "https://gist.kudinov.com/ai/feed.xml",
			meta: FeedChannelMeta{Title: "The AI Gist"},
		},
		{
			name: "slice 5 removed transistor slug",
			url:  "https://feeds.transistor.fm/the-ai-situation-report",
			meta: FeedChannelMeta{Title: "The AI Situation Report"},
		},
		{
			name: "slice 5 removed anchor show",
			url:  "https://anchor.fm/s/1134915c4/podcast/rss",
			meta: FeedChannelMeta{Title: "India Markets Brief by toroIQ"},
		},
		{
			name: "beyondwords generator",
			url:  "https://audio.beyondwords.io/f/11873/36690/read_x",
			meta: FeedChannelMeta{Title: "The Daily Brief", Generator: "https://beyondwords.io"},
		},
		{
			name: "rabbitholebrief host",
			url:  "https://app.rabbitholebrief.com/feed/abc.xml",
			meta: FeedChannelMeta{Title: "Rabbit Hole Brief: AI News"},
		},
		{
			name: "ai news daily podigee blocked url",
			url:  "https://ai-news-daily.podigee.io/feed/mp3",
			meta: FeedChannelMeta{Title: "AI News Daily"},
		},
		{
			name: "bjd talks generated by an ai tool",
			url:  "https://rss.buzzsprout.com/2615997.rss",
			meta: FeedChannelMeta{Title: "BJD Talks"},
		},
		{
			name: "timewise ai999x network",
			url:  "https://podcasts.ai999x.com/feeds/TW-I-12.xml",
			meta: FeedChannelMeta{Title: "The Last Mughals", Generator: "TimeWise"},
		},
		{
			name: "made for humans by ai",
			url:  "https://anchor.fm/s/11472ed08/podcast/rss",
			meta: FeedChannelMeta{Title: "Physical AI Daily", Description: "Made for humans, by AI (and human guidance)"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hit, reason := DetectSyntheticAIPodcast(tc.url, tc.meta)
			if !hit || reason == "" {
				t.Fatalf("DetectSyntheticAIPodcast(%q, %+v) = (%v, %q), want (true, non-empty)", tc.url, tc.meta, hit, reason)
			}
		})
	}
}

func TestAI3_DetectSyntheticAIPodcastNegativesHumanAboutAI(t *testing.T) {
	for _, desc := range []string{"100% human. No AI voices, ever.", "This podcast is not AI-generated. No synthetic voices.", "We cover deepfakes, synthetic voices and fraud.", "Interviews with the founders of ElevenLabs, NotebookLM and more.", "How to run AI-hosted models on your own servers.", "Why AI-generated news is a threat to journalism.", "Can a novel written with AI win a prize?", "The hosts are AI researchers at Stanford.", "A comedy audio drama. The hosts are fictional.", "Evan Ratliff makes an AI voice clone of himself.", "This show is never narrated by AI."} {
		if hit, _ := DetectSyntheticAIPodcast("https://example.org/feed", FeedChannelMeta{Description: desc}); hit {
			t.Errorf("false positive: %s", desc)
		}
	}
	humans := []struct {
		name string
		url  string
		meta FeedChannelMeta
	}{
		{
			name: "TWIML AI Podcast",
			url:  "https://feeds.megaphone.fm/MLN2155636147",
			meta: FeedChannelMeta{Title: "The TWIML AI Podcast", Description: "Sam Charrington interviews ML and AI researchers and practitioners."},
		},
		{
			name: "NVIDIA AI Podcast",
			url:  "https://feeds.megaphone.fm/nvidiaaipodcast",
			meta: FeedChannelMeta{Title: "NVIDIA AI Podcast", Description: "Noah Kravitz talks with innovators using AI to solve tough problems."},
		},
		{
			name: "Super Data Science",
			url:  "https://feeds.megaphone.fm/SUPERDATASCIENCEPTYLTD9836501887",
			meta: FeedChannelMeta{Title: "Super Data Science: ML & AI Podcast with Jon Krohn", Description: "Jon Krohn covers AI agents, LLMs, and data science."},
		},
		{
			name: "ThursdAI",
			url:  "https://api.substack.com/feed/podcast/1801228.rss",
			meta: FeedChannelMeta{Title: "ThursdAI - The top AI news from the past week", Description: "Every ThursdAI, Alex Volkov hosts a panel of experts, AI engineers, and data scientists."},
		},
		{
			name: "Hard Fork",
			url:  "https://feeds.simplecast.com/l2i9YnTd",
			meta: FeedChannelMeta{Title: "Hard Fork", Description: "Kevin Roose and Casey Newton make sense of the latest in AI and tech."},
		},
		{
			name: "Latent Space",
			url:  "https://api.substack.com/feed/podcast/1084089.rss",
			meta: FeedChannelMeta{Title: "Latent Space: The AI Engineer Podcast", Description: "Interviews with founders building AI agents and AI-powered systems."},
		},
		{
			name: "Practical AI",
			url:  "https://changelog.com/practicalai/feed",
			meta: FeedChannelMeta{Title: "Practical AI", Description: "Making artificial intelligence practical, productive, and accessible."},
		},
		{
			name: "Cognitive Revolution",
			url:  "https://feeds.megaphone.fm/RINTP3108857801",
			meta: FeedChannelMeta{Title: "The Cognitive Revolution", Description: "How AI agents and frontier models are reshaping society."},
		},
		{
			name: "No Priors",
			url:  "https://feeds.megaphone.fm/nopriors",
			meta: FeedChannelMeta{Title: "No Priors: Artificial Intelligence | Technology | Startups", Description: "Sarah Guo and Elad Gil interview leading AI founders."},
		},
		{
			name: "Eye on AI",
			url:  "https://aneyeonai.libsyn.com/rss",
			meta: FeedChannelMeta{Title: "Eye on AI", Description: "Craig Smith reports on artificial intelligence worldwide."},
		},
		{
			name: "Lex Fridman Podcast",
			url:  "https://lexfridman.com/feed/podcast/",
			meta: FeedChannelMeta{Title: "Lex Fridman Podcast", Description: "Conversations about science, technology, AI agents, and humanity."},
		},
		{
			name: "Dwarkesh Podcast",
			url:  "https://apple.dwarkesh-podcast.workers.dev/feed.rss",
			meta: FeedChannelMeta{Title: "Dwarkesh Podcast", Generator: "Substack", Description: "Deeply researched interviews www.dwarkesh.com"},
		},
		{
			name: "The AI Daily Brief (Nathaniel Whittemore)",
			url:  "https://anchor.fm/s/f7cac464/podcast/rss",
			meta: FeedChannelMeta{Title: "The AI Daily Brief", ItunesAuthor: "Nathaniel Whittemore", Description: "Daily analysis of the biggest stories in artificial intelligence."},
		},
		{
			name: "Machine Gods (NPR)",
			url:  "https://feeds.npr.org/g-s1-143588/podcast.xml",
			meta: FeedChannelMeta{Title: "Machine Gods", Generator: "NPR Feed Publish Service v2.5.5", Description: "Interviews with the people who are building the AI future."},
		},
		{
			name: "Shell Game (investigates AI slop)",
			url:  "https://www.omnycontent.com/d/playlist/e73c998e/podcast.rss",
			meta: FeedChannelMeta{Title: "Shell Game", Description: "Hosted by journalist Evan Ratliff, trying to understand the tsunami of AI-generated content. This show includes AI-generated content."},
		},
		{
			name: "Y Combinator Startup Podcast",
			url:  "https://anchor.fm/s/8c1524bc/podcast/rss",
			meta: FeedChannelMeta{Title: "Y Combinator Startup Podcast", Description: "Stories from startups created by AI founders and engineers."},
		},
	}

	for _, tc := range humans {
		t.Run(tc.name, func(t *testing.T) {
			hit, reason := DetectSyntheticAIPodcast(tc.url, tc.meta)
			if hit {
				t.Fatalf("FALSE POSITIVE on human show %q (%q): reason=%q", tc.name, tc.url, reason)
			}
		})
	}
}

func TestAI4_RunIntakeSkipsAIPodcastPostsZeroEpisodesAndUnlists(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	aiFeed := FeedSpec{Show: "Latin America Crew", URL: "https://feeds.morningcrew.net/latin-america-crew.xml"}
	humanFeed := FeedSpec{Show: "Real News Show", URL: "https://human.example.test/feed.xml"}
	detectedByMeta := FeedSpec{Show: "Sneaky Daily", URL: "https://sneaky.example.test/feed.xml"}
	absentOnPlatform := "https://other-node-only.example.test/feed.xml"
	// Removed from the seed but still featured: the roster pass must unlist it.
	removedFeed := "https://feeds.morningcrew.net/breaking-news-crew.xml"
	path := writeSeedFile(t, []FeedSpec{aiFeed, humanFeed, detectedByMeta})

	type listedCall struct {
		Listed *bool `json:"listed"`
		Feeds  []struct {
			FeedURL string `json:"feed_url"`
			Title   string `json:"title"`
		} `json:"feeds"`
	}
	var (
		mu          sync.Mutex
		listedCalls []listedCall
		postedURLs  []string
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
		var lc listedCall
		if err := json.NewDecoder(r.Body).Decode(&lc); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		listedCalls = append(listedCalls, lc)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"feeds":1}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"feeds": []OperatorFeed{
				{FeedURL: absentOnPlatform, Title: "Other Node Seed", Class: "featured"},
				{FeedURL: removedFeed, Title: "Breaking News Crew", Class: "featured"},
			},
		})
	})
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Episodes []Episode `json:"episodes"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		for _, ep := range body.Episodes {
			postedURLs = append(postedURLs, ep.FeedURL)
		}
		mu.Unlock()
		_, _ = w.Write([]byte(`{"recorded":1,"new":1,"skipped":0}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := NewClient(srv.URL, "key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()

	oldCond := feedFetcherCond
	feedFetcherCond = func(ctx context.Context, _ *http.Client, feedURL, show string, _ FeedFetchCond) (FeedFetchResult, error) {
		if feedURL == detectedByMeta.URL {
			meta := FeedChannelMeta{Title: "Sneaky Daily", Description: "An AI-hosted daily briefing."}
			if hit, reason := DetectSyntheticAIPodcast(feedURL, meta); hit {
				return FeedFetchResult{Meta: meta, SyntheticAI: true, AIReason: reason}, nil
			}
		}
		if feedURL == aiFeed.URL {
			t.Fatalf("blocked AI seed URL %q should not have been fetched", feedURL)
		}
		return FeedFetchResult{
			Episodes: []Episode{epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour))},
		}, nil
	}
	defer func() { feedFetcherCond = oldCond }()

	runner := &IntakeRunner{Tiered: true, Now: func() time.Time { return now }}
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	first := len(listedCalls)
	mu.Unlock()
	now = now.Add(2 * time.Hour)
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatal(err)
	}
	for _, lc := range listedCalls[first:] {
		if lc.Listed == nil || *lc.Listed {
			for _, f := range lc.Feeds {
				if f.FeedURL == detectedByMeta.URL {
					t.Error("metadata-only hit re-listed")
				}
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(postedURLs) < 2 {
		t.Fatalf("postedURLs = %v, want 2 episodes (human + other-node)", postedURLs)
	}
	for _, u := range postedURLs {
		if u == aiFeed.URL || u == detectedByMeta.URL || u == removedFeed {
			t.Fatalf("AI feed %q posted episodes: %v", u, postedURLs)
		}
	}

	var unlisted []string
	for _, lc := range listedCalls {
		if lc.Listed != nil && !*lc.Listed {
			for _, f := range lc.Feeds {
				unlisted = append(unlisted, f.FeedURL)
			}
		} else {
			for _, f := range lc.Feeds {
				if f.FeedURL == aiFeed.URL {
					t.Fatalf("blocked AI seed URL %q was sent with listed=true", f.FeedURL)
				}
			}
		}
	}
	wantUnlist := map[string]bool{aiFeed.URL: false, detectedByMeta.URL: false, removedFeed: false}
	for _, u := range unlisted {
		if u == absentOnPlatform || u == humanFeed.URL {
			t.Fatalf("non-AI feed %q was wrongly unlisted: %v", u, unlisted)
		}
		if _, ok := wantUnlist[u]; ok {
			wantUnlist[u] = true
		}
	}
	for u, seen := range wantUnlist {
		if !seen {
			t.Fatalf("AI feed %q was not unlisted; unlisted=%v", u, unlisted)
		}
	}
	normSneaky, _ := normalizeFeedURL(detectedByMeta.URL)
	if !runner.schedule[normSneaky].NextDue.After(now.Add(12 * time.Hour)) {
		t.Fatalf("detected AI feed should cool down >=12h, got NextDue=%v", runner.schedule[normSneaky].NextDue)
	}
}

func TestAI5_FetchFeedConditionalDetectsAIAndUntieredRunUnlists(t *testing.T) {
	aiXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Botcast Daily</title>
    <generator>Wondercraft AI</generator>
    <description>Daily AI-hosted news recap.</description>
    <item>
      <title>Ep 1</title>
      <guid>ep1</guid>
      <pubDate>Fri, 25 Dec 2026 12:00:00 +0000</pubDate>
      <enclosure url="https://cdn.example.test/ep1.mp3" type="audio/mpeg"/>
    </item>
  </channel>
</rss>`
	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(aiXML))
	}))
	defer feedSrv.Close()

	res, err := FetchFeedConditional(context.Background(), feedSrv.Client(), feedSrv.URL, "", FeedFetchCond{})
	if err != nil {
		t.Fatalf("FetchFeedConditional: %v", err)
	}
	if !res.SyntheticAI || res.AIReason == "" {
		t.Fatalf("expected SyntheticAI=true, got %+v", res)
	}
	if len(res.Episodes) != 0 {
		t.Fatalf("expected 0 episodes for AI feed, got %d", len(res.Episodes))
	}

	if _, err := FetchFeed(context.Background(), feedSrv.Client(), feedSrv.URL, ""); err == nil || !IsSyntheticAIPodcastError(err) {
		t.Fatalf("FetchFeed err = %v, want SyntheticAIPodcastError", err)
	}

	// Untiered RunIntake also skips and unlists AI feeds returned by feedFetcher.
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	aiFeed := FeedSpec{Show: "Botcast Daily", URL: "https://botcast.example.test/feed.xml"}
	humanFeed := FeedSpec{Show: "Human Daily", URL: "https://human.example.test/feed.xml"}
	path := writeSeedFile(t, []FeedSpec{aiFeed, humanFeed})

	var (
		mu       sync.Mutex
		unlisted []string
		posted   []string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Listed *bool `json:"listed"`
			Feeds  []struct {
				FeedURL string `json:"feed_url"`
			} `json:"feeds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Listed != nil && !*body.Listed {
			mu.Lock()
			for _, f := range body.Feeds {
				unlisted = append(unlisted, f.FeedURL)
			}
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"feeds":1}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"feeds":[]}`))
	})
	mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Episodes []Episode `json:"episodes"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		for _, ep := range body.Episodes {
			posted = append(posted, ep.FeedURL)
		}
		mu.Unlock()
		_, _ = w.Write([]byte(`{"recorded":1,"new":1,"skipped":0}`))
	})
	apiSrv := httptest.NewServer(mux)
	defer apiSrv.Close()
	c, _ := NewClient(apiSrv.URL, "key")
	c.HTTP = apiSrv.Client()

	oldFetch := feedFetcher
	feedFetcher = func(ctx context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
		if feedURL == aiFeed.URL {
			return nil, &SyntheticAIPodcastError{FeedURL: feedURL, Reason: "generator:wondercraft"}
		}
		return []Episode{epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour))}, nil
	}
	defer func() { feedFetcher = oldFetch }()

	runner := &IntakeRunner{Now: func() time.Time { return now }}
	if err := runner.Run(context.Background(), c, path, 3); err != nil {
		t.Fatalf("untiered Run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posted) != 1 || posted[0] != humanFeed.URL {
		t.Fatalf("posted = %v, want [%s]", posted, humanFeed.URL)
	}
	if len(unlisted) != 1 || unlisted[0] != aiFeed.URL {
		t.Fatalf("unlisted = %v, want [%s]", unlisted, aiFeed.URL)
	}
}

// Failure list (Slice 6 review follow-up):
//   F7. Self-declaration patterns match prose about AI audio, sponsors named
//       "AI ..." and radio "Morning Crew" shows.
//   F8. A feed that redirects to a blocked network is fetched and posted.
//   F9. A metadata-only hit is re-listed by a later cycle or a reloaded
//       runner, or a failed unlist is never retried.

func TestAI6_BroadPhrasesAreNotDeclarations(t *testing.T) {
	for _, meta := range []FeedChannelMeta{
		{Description: "AI-generated podcast networks are flooding feeds. We investigate."},
		{Description: "Audiobooks narrated by AI are everywhere. Should you care?"},
		{Description: "Scam calls are often voiced by AI."},
		{Description: "Narrated by AI researchers from Stanford."},
		{Description: "Presented by AI Singapore and hosted by Jane Tan."},
		{Description: "We let two AI hosts debate, then our human panel judges them."},
		{ItunesAuthor: "The KISS Morning Crew"},
		{ItunesOwnerName: "Morning Crew", ItunesOwnerEmail: "crew@radio.example"},
	} {
		if hit, reason := DetectSyntheticAIPodcast("https://example.org/feed", meta); hit {
			t.Errorf("false positive on %+v: %q", meta, reason)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAI7_RedirectToBlockedNetworkIsNotFollowed(t *testing.T) {
	var dialed []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		dialed = append(dialed, r.URL.Hostname())
		next := "https://tracker.example.test/hop"
		if r.URL.Hostname() == "tracker.example.test" {
			next = "https://feeds.morningcrew.net/latin-america-crew.xml"
		}
		return &http.Response{StatusCode: http.StatusMovedPermanently, Header: http.Header{"Location": {next}}, Body: http.NoBody, Request: r}, nil
	})}
	res, err := FetchFeedConditional(context.Background(), client, "https://old.example.test/feed.xml", "", FeedFetchCond{})
	if err != nil || !res.SyntheticAI || !strings.HasPrefix(res.AIReason, "redirect_") {
		t.Fatalf("res = %+v err = %v, want a redirect_ AI hit", res, err)
	}
	if got := strings.Join(dialed, ","); got != "old.example.test,tracker.example.test" {
		t.Fatalf("dialed = %s", got)
	}
	if client.CheckRedirect != nil {
		t.Fatal("the caller's client was modified")
	}
}

// A metadata-only hit must stay unlisted through later cycles (tiered with a
// reloaded schedule, and untiered), and a refused unlist must be sent again.
func TestAI8_MetadataHitStaysUnlistedAndUnlistIsRetried(t *testing.T) {
	for _, tiered := range []bool{false, true} {
		t.Run(map[bool]string{false: "untiered", true: "tiered_reload"}[tiered], func(t *testing.T) {
			now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
			ai := FeedSpec{Show: "Sneaky Daily", URL: "https://sneaky.example.test/feed.xml"}
			human := FeedSpec{Show: "Human Daily", URL: "https://human.example.test/feed.xml"}
			path := writeSeedFile(t, []FeedSpec{ai, human})

			var (
				mu                sync.Mutex
				listed, unlisted  []string
				refuseNextUnlists = 1
			)
			mux := http.NewServeMux()
			mux.HandleFunc("/api/platform/operator/podcasts/feeds/listed", func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Listed *bool `json:"listed"`
					Feeds  []struct {
						FeedURL string `json:"feed_url"`
					} `json:"feeds"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				defer mu.Unlock()
				dst := &listed
				if body.Listed != nil && !*body.Listed {
					dst = &unlisted
				}
				for _, f := range body.Feeds {
					*dst = append(*dst, f.FeedURL)
				}
				if dst == &unlisted && refuseNextUnlists > 0 {
					refuseNextUnlists--
					http.Error(w, "refused", http.StatusBadGateway)
					return
				}
				_, _ = w.Write([]byte(`{"feeds":1}`))
			})
			mux.HandleFunc("/api/platform/operator/podcasts/feeds", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"feeds":[]}`))
			})
			mux.HandleFunc("/api/platform/operator/podcasts/episodes", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"recorded":1,"new":1,"skipped":0}`))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			c, err := NewClient(srv.URL, "key")
			if err != nil {
				t.Fatal(err)
			}
			c.HTTP = srv.Client()

			oldFetch, oldCond := feedFetcher, feedFetcherCond
			defer func() { feedFetcher, feedFetcherCond = oldFetch, oldCond }()
			feedFetcher = func(_ context.Context, _ *http.Client, feedURL, show string) ([]Episode, error) {
				if feedURL == ai.URL {
					return nil, &SyntheticAIPodcastError{FeedURL: feedURL, Reason: "description:x"}
				}
				return []Episode{epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour))}, nil
			}
			feedFetcherCond = func(_ context.Context, _ *http.Client, feedURL, show string, _ FeedFetchCond) (FeedFetchResult, error) {
				if feedURL == ai.URL {
					return FeedFetchResult{SyntheticAI: true, AIReason: "description:x"}, nil
				}
				return FeedFetchResult{Episodes: []Episode{epPublishedAt(feedURL, show, "g1", now.Add(-time.Hour))}}, nil
			}

			state := t.TempDir() + "/intake-state.json"
			runner := &IntakeRunner{Tiered: tiered, StatePath: state, Now: func() time.Time { return now }}
			if err := runner.Run(context.Background(), c, path, 3); err != nil {
				t.Fatalf("first Run: %v", err)
			}
			listed, unlisted = nil, nil
			for range 2 {
				now = now.Add(2 * time.Hour) // past the hourly seed refresh
				if tiered {
					runner = &IntakeRunner{Tiered: true, StatePath: state, Now: func() time.Time { return now }}
				}
				if err := runner.Run(context.Background(), c, path, 3); err != nil {
					t.Fatalf("later Run: %v", err)
				}
			}
			for _, u := range listed {
				if u == ai.URL {
					t.Fatalf("metadata-only hit re-listed: %v", listed)
				}
			}
			if len(listed) == 0 {
				t.Fatal("the human feed was never re-listed, so the check proves nothing")
			}
			// The first unlist was refused; the next cycle must send it again.
			if len(unlisted) == 0 || unlisted[0] != ai.URL {
				t.Fatalf("refused unlist was not retried: %v", unlisted)
			}
		})
	}
}
