package podcastworker

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// FeedChannelMeta holds channel-level RSS metadata inspected by
// DetectSyntheticAIPodcast. It is collected during the single streaming
// xml.Decoder pass in ParseFeedWithMeta so no extra read or decode is needed.
type FeedChannelMeta struct {
	Title            string
	Generator        string
	Description      string
	ItunesSummary    string
	ItunesAuthor     string
	ItunesOwnerName  string
	ItunesOwnerEmail string
	Link             string
}

// SyntheticAIPodcastError is returned by FetchFeed when a feed is positively
// identified as AI-generated, AI-hosted, or synthetically voiced.
type SyntheticAIPodcastError struct {
	FeedURL string
	Reason  string
}

func (e *SyntheticAIPodcastError) Error() string {
	return fmt.Sprintf("ai-generated podcast feed %s skipped: %s", redactURLForLog(e.FeedURL), e.Reason)
}

// IsSyntheticAIPodcastError reports whether err indicates a feed skipped by
// DetectSyntheticAIPodcast.
func IsSyntheticAIPodcastError(err error) bool {
	var target *SyntheticAIPodcastError
	return errors.As(err, &target)
}

// blockedAIFeedHosts are domains/suffixes known from live audit (Slices 5-6)
// to serve AI-generated, synthetic-voice, or automated TTS podcast networks.
// Keep this list strictly to verified synthetic networks so human shows hosted
// on shared platforms (megaphone, simplecast, substack, anchor, buzzsprout,
// transistor, rss.com, etc.) are never blocked by host.
var blockedAIFeedHosts = []string{
	// Confirmed AI-generated / synthetic-voice networks (Slice 6 owner directive & 2,051-feed audit).
	"feeds.morningcrew.net",
	"morningcrew.net",
	"lanternpodcasts.com",
	"ai999x.com",
	"timewisehistory.com",
	"fiveminutebrief.ai",
	"theautomateddaily.com",
	"automatedpodcasts.com",
	"rabbitholebrief.com",
	"beyondwords.io",
	"pers-int.com",
	"kimkj.com",
	"nerranetwork.com",
	"ukheadlinenews.co.uk",
	"podmorphic.com",
	"castmorphic.com",
	"pibrief.com",
	"cosmictrex.com",
	"spacenexus.us",
	"orque.us",
	"solasintel.com",
	"thedailytake.fyi",
	"deepmarket.report",
	"giants.best",
	"u51.org",
	"blog.okado.online",
	"the-full-stack-4ah.pages.dev",
	"tiwarishashank.github.io",
	"jaimeam.github.io",
	"theplanningdesk.github.io",
	"nameladevelopmentinstitute.github.io",
	"chimade-iot.github.io",
	// Slice 5 removed AI-voiced feed hosts.
	"jumpdaily.news",
	"liuwa.co.zm",
	"metacurate.io",
	// Earlier Slice 4b/5 synthetic spam hosts mirrored from the operator-run podcast discovery script.
	"feeds.fastcast.ai",
	"static.dailyaibyai.news",
	"audio.agora-intelligence.com",
	"limitless-ai-podcasts.s3.us-east-2.amazonaws.com",
	"ai-briefing-feed.timjohnsonod.workers.dev",
	"locl.co.za",
	"lukasiewiczzachary-svg.github.io",
	"feeds.fexingo.com",
}

// blockedAIFeedURLSubstrings match specific verified AI-generated feed paths
// on shared podcast hosts (anchor, transistor, buzzsprout, rss.com, spreaker,
// podigee, s3, substack, fireside, ausha, redcircle, beehiiv, muse.ai).
var blockedAIFeedURLSubstrings = []string{
	// Slice 5 removed AI-voiced feeds on shared hosts.
	"feeds.transistor.fm/quickly-quantum-with-brian-lampert",
	"feeds.transistor.fm/the-ai-situation-report",
	"anchor.fm/s/1134915c4/podcast/rss",
	"gist.kudinov.com/ai/feed.xml",
	// Slice 6 verified AI-generated feeds on shared hosts (including feeds whose
	// AI disclosure sits in episode notes rather than channel metadata).
	"realestatedailynewsspokenbyai",
	"ai-news-daily.podigee.io/feed/mp3",
	"rss.buzzsprout.com/2615997.rss", // BJD Talks (67Bricks AI tool)
	"rss.buzzsprout.com/2189790.rss", // Pharma and BioTech Daily (OWITH.ai)
	"rss.buzzsprout.com/1856796.rss", // The Longevity Podcast (AI-hosted)
	"feeds.transistor.fm/space-stakes-the-business-of-the-new-space-race",
	"feeds.transistor.fm/energy-markets-daily",
	"feeds.transistor.fm/the-angus-briefing",
	"media.rss.com/commodities-plainly-with-jake-p-noch/feed.xml",
	"media.rss.com/sunny-mornings-boston/feed.xml",
	"media.rss.com/pacific-beach-surf-report/feed.xml",
	"feeds.redcircle.com/892c18da-c496-4c52-bdfb-45a19fb07f8f",
	"muse.ai/podcasts/feed/1392403037282824/372a8519-c49b-4f71-97bd-f4ab1c3c2c05",
	"feed.ausha.co/8do4dszd1l7w",
	"rss.beehiiv.com/podcasts/019f6c91-3ae3-7566-89a0-3923793eb105.xml",
	"s3.us-east-1.amazonaws.com/technewsyt-podcast-media/feed/podcast.xml",
	"storage.googleapis.com/econ_papers_podcast/rss/podcast.xml",
	"api.substack.com/feed/podcast/2809465.rss",
	"api.substack.com/feed/podcast/2280890/s/104910.rss",
	"anchor.fm/s/119afc0fc/podcast/rss",
	"anchor.fm/s/ff80e29c/podcast/rss",
	"anchor.fm/s/115c438b0/podcast/rss",
	"anchor.fm/s/101408c90/podcast/rss",
	"anchor.fm/s/1166c6f94/podcast/rss",
	"anchor.fm/s/117e6a128/podcast/rss",
	"anchor.fm/s/11b1131d8/podcast/rss",
	"anchor.fm/s/11b536af8/podcast/rss",
	"anchor.fm/s/ff46c8c8/podcast/rss",
	"anchor.fm/s/118f155b8/podcast/rss",
	"anchor.fm/s/ea39b288/podcast/rss",
	"anchor.fm/s/10fa4a190/podcast/rss",
	"anchor.fm/s/feb5beb4/podcast/rss",
	"anchor.fm/s/11472ed08/podcast/rss",
	"www.spreaker.com/show/7738067/episodes/feed",
	"www.spreaker.com/show/7171820/episodes/feed",
	"www.spreaker.com/show/6919522/episodes/feed",
	"www.spreaker.com/show/7399686/episodes/feed",
	"www.spreaker.com/show/5771043/episodes/feed",
	"www.spreaker.com/show/6097902/episodes/feed",
	"www.spreaker.com/show/6866878/episodes/feed",
	"www.spreaker.com/show/6883480/episodes/feed",
}

// aiGeneratorSubstrings identify RSS <generator> tags belonging to AI podcast
// or TTS-to-podcast platforms. Checked case-insensitively on <generator>.
var aiGeneratorSubstrings = []string{
	"morning crew",
	"wondercraft",
	"jellypod",
	"notebooklm",
	"elevenlabs",
	"lantern topfive",
	"personalised intelligence podcast generator",
	"beyondwords.io",
	"castmorphic",
	"podmorphic",
	"pod2gen",
	"ai-news-pipeline",
}

// aiSelfDeclarationRe matches explicit self-declarations that a podcast's
// audio, hosts, or scripts are AI-generated or synthetically voiced. It is
// intentionally narrow so human-hosted shows *about* AI (TWIML, NVIDIA AI,
// Super Data Science, ThursdAI, Hard Fork, Latent Space, Practical AI,
// Cognitive Revolution, No Priors, Eye on AI, Lex Fridman, Dwarkesh, Machine
// Gods, Shell Game, Y Combinator) never match.
var aiNegation = regexp.MustCompile(`(?i)\b(?:no|not|never|without|isn.t|aren.t)\b`)
var aiSelfDeclarationRe = regexp.MustCompile(`(?i)` +
	// The field opens by naming itself, not "AI-generated podcast networks ...".
	`^(?:an?\s+)?ai[- ](?:hosted|generated|voiced|narrated)\s+(?:daily\s+)?(?:briefing|podcast|show)(?:\s+(?:covering|about|on|for|that|from|delivering|bringing)\b|[.,!:]|$)` +
	`|\bthis (?:podcast|show|briefing) is (?:fully )?ai[- ](?:generated|hosted|narrated|voiced)\b` +
	// A sentence about this audio, not "audiobooks narrated by AI are ...".
	`|(?:^|[.!?]\s+)(?:(?:this (?:podcast|show|briefing) is|every episode is|episodes are|it is)\s+)?(?:narrated|voiced|spoken|read) (?:by|with|using) (?:an? )?(?:synthetic voices?|ai(?:[- ]generated)? voices?\b|ai(?:[.,!;]|$))` +
	`|\bdiscussions (?:may be )?created by (?:notebook\s*lm|jellypod|wondercraft)\b` +
	`|\bhosted by two ai hosts\b|\b[a-z]+ and [a-z]+, two ai hosts,` +
	`|\bpresented by ai [a-z]+, [^.]{0,40}\bai avatar\b` +
	`|\b(?:host voices are ai[- ]created|the narration is a synthetic voice|every word of it was written by ai|made for humans,? by ai)\b` +
	`|\bour hosts are ai(?:[.!]|$)`)

// aiAuthorOwnerRe catches explicit AI-host attributions inside <itunes:author>
// or <itunes:owner>.
var aiAuthorOwnerRe = regexp.MustCompile(`(?i)(?:@morningcrew\.net|askwho\s+casts\s+ai|\(ai\s+host\)|podmorphic|lantern\s+podcasts|personalised\s+intelligence|fiveminutebrief|rabbitholebrief|sunny\s+mornings\s+media)`)

func hostMatchesBlocklist(rawURL string) (bool, string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false, ""
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return false, ""
	}
	for _, b := range blockedAIFeedHosts {
		if host == b || strings.HasSuffix(host, "."+b) {
			return true, "blocked_host:" + b
		}
	}
	return false, ""
}

// isBlockedAIFeedURL checks only the feed URL (host blocklist + verified
// shared-host URL substrings) before dialing a feed.
func isBlockedAIFeedURL(feedURL string) (bool, string) {
	if hit, reason := hostMatchesBlocklist(feedURL); hit {
		return true, reason
	}
	low := strings.ToLower(strings.TrimSpace(feedURL))
	for _, sub := range blockedAIFeedURLSubstrings {
		if strings.Contains(low, sub) {
			return true, "blocked_url:" + sub
		}
	}
	return false, ""
}

// DetectSyntheticAIPodcast reports whether a feed is positively evidenced as
// AI-generated, AI-hosted, or synthetically voiced, returning a short machine-
// readable reason for logging and auto-unlisting.
func DetectSyntheticAIPodcast(feedURL string, meta FeedChannelMeta) (bool, string) {
	if hit, reason := isBlockedAIFeedURL(feedURL); hit {
		return true, reason
	}
	if meta.Link != "" {
		if hit, reason := hostMatchesBlocklist(meta.Link); hit {
			return true, "blocked_link_" + reason
		}
	}
	genLow := strings.ToLower(strings.TrimSpace(meta.Generator))
	if genLow != "" {
		for _, g := range aiGeneratorSubstrings {
			if strings.Contains(genLow, g) {
				return true, "generator:" + g
			}
		}
	}
	authorBlob := strings.TrimSpace(meta.ItunesAuthor + " " + meta.ItunesOwnerName + " " + meta.ItunesOwnerEmail)
	if authorBlob != "" {
		if m := aiAuthorOwnerRe.FindString(authorBlob); m != "" {
			return true, "author:" + strings.ToLower(m)
		}
	}
	for _, field := range []struct {
		name string
		val  string
	}{
		{"title", meta.Title},
		{"description", meta.Description},
		{"itunes_summary", meta.ItunesSummary},
		{"itunes_author", meta.ItunesAuthor},
	} {
		v := strings.TrimSpace(field.val)
		if v == "" || aiNegation.MatchString(v) {
			continue
		}
		if m := aiSelfDeclarationRe.FindString(v); m != "" {
			return true, field.name + ":" + strings.ToLower(strings.Join(strings.Fields(m), " "))
		}
	}
	return false, ""
}
