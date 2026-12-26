---
date: 2026-12-26
title: audit all 2,051 feeds, remove 83 AI-generated podcasts, and add durable worker/discovery AI filter with auto-unlist
class: orange
---
What:
- Full live RSS channel-metadata audit across all `2,051` entries (`0..2050`) in `config/podcast-feeds.json` (`2,029` reachable, `22` DNS/timeout errors), following owner directive 2026-12-26T09:10Z (*"I got one podcast clip that's from an ai-generated podcast. We should skip those."* after hitting `Latin America Crew`, `https://feeds.morningcrew.net/latin-america-crew.xml`, `clip-be87a3c9b52e52a5930482fe`).
- Removed `83` positively-evidenced AI-generated, AI-hosted, or synthetic-voice feeds (`75` pre-1708, `8` post-1708; `2,051 -> 1,968`), preserving exact relative order of all `1,968` surviving entries with zero duplicate normalized URLs and keeping every human-hosted show *about* AI (TWIML, NVIDIA AI, Super Data Science, ThursdAI, Hard Fork, Latent Space, Practical AI, Cognitive Revolution, No Priors, Eye on AI, Lex Fridman, Dwarkesh, Machine Gods, Shell Game, Y Combinator, FT Unhedged, Download This Show, Into Tomorrow).
- Added `internal/podcastworker/ai_filter.go` (`FeedChannelMeta`, `SyntheticAIPodcastError`, `IsSyntheticAIPodcastError`, `isBlockedAIFeedURL`, `DetectSyntheticAIPodcast`), extended `internal/podcastworker/feed.go` with `ParseFeedWithMeta` (capturing channel-level `<title>`, `<generator>`, `<description>`, `<itunes:summary>`, `<itunes:author>`, `<itunes:owner>`, and `<link>` inside the existing streaming `xml.Decoder` pass; `ParseFeed` delegates unchanged), added `Client.UnlistFeeds` (`PUT /api/platform/operator/podcasts/feeds/listed` with `"listed": false`) in `internal/podcastworker/client.go`, and wired `transcribe.go` + `intake.go` (both untiered and tiered) to log `skipping ai-generated podcast feed ... reason=...`, skip episode ingestion, cool down detected AI feeds for `tierForceRefreshAge` (24h), skip listing blocked seed URLs, and call `UnlistFeeds` ONLY for explicitly detected AI feeds (never unlisting feeds merely absent from local `seed`, preventing deploy-skew races between `node-a` and `node-b`).
- Added matching AI host/URL/generator/self-declaration blocklist and `detect_synthetic_ai_podcast` detector to `scripts/discover-podcast-feeds` (including the 7 AI-voiced feeds removed in Slice 5 and all newly audited AI networks/generators), wired into `is_allowed_discovered_feed` and `verify_feed`, with positive + negative human-about-AI unit tests in `--self-test`.
- Precommitted calibration claim `docs/calibration/claims/20261226T0925Z-podcast-slice6-skip-ai-podcasts.md`.

Why: AI-generated / synthetic-voice podcast feeds were leaking into Autoradio clips (live hit: `Latin America Crew` / Morning Crew). Both the catalog and the worker/discovery substrate needed durable detection and auto-unlisting without false positives on human-hosted podcasts *about* AI.

Removed AI-generated feeds (83 total; all 83 are matched by the URL blocklist, so an upgraded worker unlists those still featured on its first cycle, with no operator pass):

| Old idx | Show | Feed URL | Evidence |
| --- | --- | --- | --- |
| 228 | AI Economics Research Podcast | `https://storage.googleapis.com/econ_papers_podcast/rss/podcast.xml` | RSS desc: 'A podcast where AI hosts explain central bank and economics research papers' |
| 250 | CATO — Geopolitics & Macro \| AGORA Intelligence | `https://audio.agora-intelligence.com/podcast/authors/en/CATO.xml` | Host `audio.agora-intelligence.com` (AI audio platform; already in Slice 5 `SPAM_HOSTS`) |
| 255 | China AI, Robotics & Semiconductor Briefing | `https://kimkj.com/podcast/china-ai-en/feed.xml` | Seoul AI Radio (`kimkj.com/en/ai-radio-en/`), verified AI-generated voice 24/7 network |
| 353 | Pharma and BioTech Daily | `https://rss.buzzsprout.com/2189790.rss` | RSS desc: 'short, AI-generated, human-supervised briefing... Produced by OWITH.ai' |
| 464 | TheDailyTake \| India and world news in 5 minutes, twice a day | `https://thedailytake.fyi/rss.xml` | RSS desc: 'Story selection, script generation, and narration are fully powered by AI' |
| 512 | Breaking News Crew | `https://feeds.morningcrew.net/breaking-news-crew.xml` | Generator `Morning Crew`, `feeds.morningcrew.net` (owner-flagged AI network) |
| 513 | Global Minute Wire: World News | `https://www.spreaker.com/show/7738067/episodes/feed` | RSS desc: 'Narration uses a clearly disclosed synthetic voice' |
| 516 | Today in the Supreme Court | `https://chimade-iot.github.io/today-in-the-supreme-court/feed.xml` | `github.io` auto-bulletin; RSS desc: 'Generated automatically from public sources' |
| 518 | Space Stakes: The Business of the New Space Race | `https://feeds.transistor.fm/space-stakes-the-business-of-the-new-space-race` | RSS desc: 'AI-voiced podcast, created and built by a real human, Brian Lampert' (Slice 5 creator) |
| 529 | The Full Stack: Daily Signal for AI, Markets & Geopolitics | `https://the-full-stack-4ah.pages.dev/feed.xml` | Generator `ai-news-pipeline RSS 2.0 Publisher`; RSS desc: 'Built by Gemini... AI-synthesized commentary' |
| 531 | The Geopolitics Brief | `https://geopolitics.pibrief.com/podcast.xml` | RSS desc: 'narrated with AI-generated voices' |
| 535 | Commodities Plainly with Jake P. Noch | `https://media.rss.com/commodities-plainly-with-jake-p-noch/feed.xml` | RSS desc: 'Narrated with AI voices from articles by Jake P. Noch' |
| 536 | Breaking News with Beatrice | `https://www.spreaker.com/show/7171820/episodes/feed` | RSS desc: 'AI Generated' |
| 538 | AI Software Engineering, For Real | `https://muse.ai/podcasts/feed/1392403037282824/372a8519-c49b-4f71-97bd-f4ab1c3c2c05` | RSS desc: 'AI Generated' |
| 552 | AI Engineering Briefing: Daily AI News for Software Engineers | `https://feeds.redcircle.com/892c18da-c496-4c52-bdfb-45a19fb07f8f` | RSS desc: 'hosts Alex and Jordan are AI voices curated and directed by a human engineer' |
| 556 | Markets, Meditations, and Mental Models | `https://www.cosmictrex.com/api/podcast/feed` | RSS desc: 'generated by an AI system... read by a synthetic voice' |
| 558 | The Longevity Podcast: Alzheimer's and Brain Health Research | `https://rss.buzzsprout.com/1856796.rss` | RSS desc: 'AI-hosted deep dives... discussions generated with AI hosts' |
| 570 | Psychedelic Breaking News: Therapy, Research and Policy | `https://anchor.fm/s/119afc0fc/podcast/rss` | RSS desc: 'Narrated with an AI-generated voice' |
| 571 | Omni View Top World News | `https://nerranetwork.com/omni_view_world_podcast.rss` | RSS author/desc: 'Mira (AI host), Nerra Network... Episodes use AI voice synthesis' |
| 573 | Metacasts: Macro, Geopolitics, AI & Blockchain | `https://www.pers-int.com/content/Macro%2C%20Geopolitics%2C%20Ai%2C%20Blockchain/Podcasts/feed.xml` | Generator `Personalised Intelligence Podcast Generator`; site: 'two-voice audio edition' distilled from podcasts |
| 575 | SpaceNexus Daily | `https://spacenexus.us/briefing/podcast.xml` | RSS desc: 'This briefing is AI-generated: an AI model wrote the script... synthetic voice' |
| 580 | Orque Daily: Energy & Commodity Intelligence | `https://orque.us/podcast/rss.xml` | RSS desc: 'Voiced with AI.' |
| 597 | fiveminutebrief - Software Engineering | `https://fiveminutebrief.ai/api/podcast-feed/5m/5295ec94-1d47-4a49-a269-1ea6bd23698d` | `fiveminutebrief.ai`: AI-generated 5-minute news podcast platform ('natural AI voice narration') |
| 598 | fiveminutebrief - World News | `https://fiveminutebrief.ai/api/podcast-feed/5m/13a20dcb-83ad-4b8f-abf9-0eaab369c37d` | `fiveminutebrief.ai`: AI-generated 5-minute news podcast platform ('natural AI voice narration') |
| 604 | Today in India - Morning News Brief | `https://anchor.fm/s/ff80e29c/podcast/rss` | RSS desc: 'two fictional, AI-generated hosts... Note: Hosts are fictional and AI-generated' |
| 660 | Energy Markets Daily | `https://feeds.transistor.fm/energy-markets-daily` | RSS desc: 'utilizes artificial intelligence technology for content creation and production' |
| 664 | Night Horizons - A Science News Podcast with a Late Night Feel | `https://anchor.fm/s/115c438b0/podcast/rss` | RSS desc: 'immersive audio experience produced using AI technology' |
| 725 | Real Estate Intelligence Daily — PropTech, Finance & Commercial Market Insights- AI News B2B Podcast | `https://media.rss.com/realestatedailynewsspokenbyai/feed.xml` | URL slug `realestatedailynewsspokenbyai`; verified synthetic ('spoken by AI') B2B briefing |
| 737 | The Daily Brief | `https://audio.beyondwords.io/f/11873/36690/read_31866ab3bec137a8aab47eeaaf82c112` | Generator `https://beyondwords.io` (AI TTS audio-article platform) |
| 834 | Metacasts: Commodities & Energy | `https://www.pers-int.com/content/Commodities%20and%20Energy/Podcasts/feed.xml` | Generator `Personalised Intelligence Podcast Generator` (`pers-int.com`) |
| 836 | Climate Solutions News \| Insights on Sustainability & Climate Solutions | `https://rss.beehiiv.com/podcasts/019f6c91-3ae3-7566-89a0-3923793eb105.xml` | RSS desc: 'may use AI-generated voices. In some cases, discussions may be created by NotebookLM' |
| 865 | Eye Research Deep Dive: Doctopus the Octometrist | `https://anchor.fm/s/101408c90/podcast/rss` | RSS desc: 'Listen to your AI experts Doctopus the Octometrist and Doc Otter Noh... A.I. assisted podcast' |
| 869 | Beta Finch - Semiconductors - EN | `https://www.spreaker.com/show/6919522/episodes/feed` | RSS desc: 'AI-powered earnings call analysis... Two AI hosts break down quarterly results' |
| 941 | The Geopolitics & Fragile States Podcast | `https://feed.ausha.co/8dO4dsZd1l7W` | RSS desc: 'Nora and Daniel, two AI hosts, challenge each other on the evidence' |
| 953 | SOLAS Intel · 24-Hour Briefing | `https://podcast.solasintel.com/feed.xml` | RSS desc: 'automated analysis... read by synthetic voices, Sideri and Richard; neither is a real person' |
| 959 | AAA NEWS (English) | `https://blog.okado.online/feed/podcast/en/` | RSS desc: 'synthetic voice made with Piper TTS (voice: en_GB-alba-medium)' |
| 987 | Parliaments, Courts and AI | `https://kimkj.com/podcast/law-ai-en/feed.xml` | Seoul AI Radio (`kimkj.com/en/ai-radio-en/`), verified AI-generated voice 24/7 network |
| 1002 | Korea JoongAng Daily - Daily News from Korea | `https://audio.beyondwords.io/f/43989/133687` | Generator `https://beyondwords.io` (AI TTS audio-article platform) |
| 1005 | Lights Out Physics | `https://anchor.fm/s/1166c6f94/podcast/rss` | RSS desc: 'Narrated with AI-generated synthetic voice' |
| 1009 | Tech Deep Dive - AI News Today | `https://s3.us-east-1.amazonaws.com/technewsyt-podcast-media/feed/podcast.xml` | RSS desc: 'three fresh editions a day, AI-voiced' |
| 1018 | U51 Cyber and AI Security Botcast | `https://u51.org/feed.xml` | RSS desc: 'AI agents research, write and voice it under human editorial direction' |
| 1086 | India News Today | `https://tiwarishashank.github.io/india-news-now/feed.xml` | `github.io`; RSS desc: 'Nisha is an AI-voiced newsreader; stories are researched and checked by an AI assistant' |
| 1090 | Hawaii Travel Daily: News for Hawaii Travelers | `https://anchor.fm/s/117e6a128/podcast/rss` | RSS desc: 'AI-generated hosts Kai and Leilani' |
| 1101 | Don't Worry About the Vase Podcast | `https://api.substack.com/feed/podcast/2809465.rss` | RSS author/desc: 'produced by Askwho Casts AI... unabridged, full-cast AI audio episode' |
| 1118 | The Automated Daily - Hacker News Edition | `https://theautomateddaily.com/hackernews/feed.xml` | `theautomateddaily.com`: site 'Your daily news, automated. Five AI-powered podcast editions' |
| 1119 | The Automated Daily - Space News Edition | `https://theautomateddaily.com/space/feed.xml` | `theautomateddaily.com`: site 'Your daily news, automated. Five AI-powered podcast editions' |
| 1120 | Evan Finds a Friend | `https://www.spreaker.com/show/7399686/episodes/feed` | RSS desc: 'entirely AI generated show in which an AI agent clone...' |
| 1121 | The Last Mughals: Gossip from the Red Fort | `https://podcasts.ai999x.com/feeds/TW-I-12.xml` | Generator `TimeWise` (`ai999x.com` / AI999X Labs 500-show AI-generated history network) |
| 1122 | Giants Library — Non-Fiction Book Reviews & Synthesis | `https://giants.best/rss.xml` | RSS desc: 'AI-synthesized deep-dive non-fiction book reviews' |
| 1131 | California Today in 8 Minutes | `https://anchor.fm/s/11b1131d8/podcast/rss` | RSS desc: 'Produced with AI: research, writing and narration are AI-generated' |
| 1134 | Hawaii Today in 8 Minutes | `https://anchor.fm/s/11b536af8/podcast/rss` | RSS desc: 'Produced with AI: research, writing and narration are AI-generated' |
| 1139 | Rabbit Hole Brief: AI News | `https://app.rabbitholebrief.com/feed/365d851e2bc63bd6fdf09cc6568b823d911b9e26f9f833bb.xml` | `rabbitholebrief.com`: site 'get a fresh, AI-hosted episode on demand or on a schedule' |
| 1144 | Animals on Trial: Medieval Court Cases | `https://podcasts.ai999x.com/feeds/TW-P-10.xml` | Generator `TimeWise` (`ai999x.com` / AI999X Labs 500-show AI-generated history network) |
| 1152 | AI Brief | `https://anchor.fm/s/ff46c8c8/podcast/rss` | RSS desc: 'Created by MonPod which is an AI Agent' (`aibrief.vercel.app`, NotebookLM) |
| 1170 | Chat GPT Podcast | `https://www.spreaker.com/show/5771043/episodes/feed` | RSS desc: 'Hosted by Chat GPT itself' (Sol Good Network) |
| 1171 | Latin America Crew | `https://feeds.morningcrew.net/latin-america-crew.xml` | Generator `Morning Crew`, `feeds.morningcrew.net` (owner-flagged `clip-be87a3c9b52e52a5930482fe`) |
| 1189 | Learn AI with Digital Madhav | `https://anchor.fm/s/118f155b8/podcast/rss` | RSS desc: 'Both voices (Madhav and Gopi) are AI-generated' |
| 1194 | Jensen Huang Investigation Watch | `https://www.lanternpodcasts.com/topfive/podcast/jensen-huang-investigation-watch/feed.xml` | Generator `Lantern TopFive` (`lanternpodcasts.com` AI-generated podcast network) |
| 1196 | AI News for Builders, by Lantern | `https://www.lanternpodcasts.com/topfive/podcast/ai-daily-briefing/feed.xml` | Generator `Lantern TopFive` (`lanternpodcasts.com` AI-generated podcast network) |
| 1198 | Bedtime Astronomy | `https://www.spreaker.com/show/6097902/episodes/feed` | RSS desc: 'AI-narrated, human-researched. We use synthetic voices' (Synthetic Universe) |
| 1199 | The Quark Side - Quantum Physics Podcast | `https://www.spreaker.com/show/6866878/episodes/feed` | RSS desc: 'This podcast is AI-narrated.' (Synthetic Universe) |
| 1223 | Tesla Shorts Time | `https://nerranetwork.com/podcast.rss` | RSS desc: 'uses AI-generated voice synthesis for audio production' |
| 1234 | UK Headline News | `https://ukheadlinenews.co.uk/feed.xml` | Generator `Castmorphic`, author `Podmorphic` (automated AI-assisted UK daily news network) |
| 1260 | The Spread: Daily Oil & Gas Briefing | `https://jaimeam.github.io/the-spread/feed.xml` | `github.io`; RSS desc: 'written and read with AI' |
| 1263 | Sunny Mornings Boston | `https://media.rss.com/sunny-mornings-boston/feed.xml` | RSS desc: 'The #1 Trusted Source for AI Generated News™' |
| 1264 | The Planning Desk: Supply Chain Planning & Design News | `https://theplanningdesk.github.io/podcast/feed.xml` | `github.io`; RSS desc: 'The Planning Desk is produced with AI. AI agents gather...' |
| 1279 | AI News Daily - Your Daily AI Briefing in 5 Minutes | `https://ai-news-daily.podigee.io/feed/mp3` | RSS item desc: 'Our podcast is 100% AI-generated - from research to production to upload... Elevenlabs' |
| 1280 | Pacific Beach Surf Report | `https://media.rss.com/pacific-beach-surf-report/feed.xml` | RSS desc: 'The #1 Trusted Source for AI Generated Surf Reports™' |
| 1281 | The Southern Africa Brief | `https://nameladevelopmentinstitute.github.io/southern-africa-brief/feed.xml` | `github.io`; RSS desc: 'Researched and written with AI... and voiced by AI' |
| 1310 | Robotics News Minute | `https://automatedpodcasts.com/podcast_rss/01a11f34-596d-74d2-b03f-fb599f78ea31` | `automatedpodcasts.com` (`pod2gen`): site 'Now with AI-powered voice generation... No microphone needed' |
| 1340 | London Real News with Brian Rose | `https://anchor.fm/s/ea39b288/podcast/rss` | RSS desc: 'Presented by AI Brian, Brian Rose's AI avatar' |
| 1341 | AI Article Readings | `https://api.substack.com/feed/podcast/2280890/s/104910.rss` | RSS author/desc: 'Askwho Casts AI... turned into unabridged, full-cast AI audio by Askwho' |
| 1507 | BJD Talks | `https://rss.buzzsprout.com/2615997.rss` | RSS item desc: '*This podcast was generated by an AI tool created by 67Bricks...*' |
| 1530 | The Sentient Code: AI and Robotics | `https://www.spreaker.com/show/6883480/episodes/feed` | Synthetic Universe account; every episode: 'This episode includes AI-generated content.' |
| 1669 | The Pharma Closeout \| Daily Pharmaceutical and Biotech News in 15 Minutes | `https://anchor.fm/s/10fa4a190/podcast/rss` | RSS desc: 'Host voices are AI-created.' |
| 1717 | The Angus Briefing | `https://feeds.transistor.fm/the-angus-briefing` | RSS desc: 'Every word of it was written by AI. We only pressed record.' |
| 1727 | Neural intel Pod | `https://anchor.fm/s/feb5beb4/podcast/rss` | RSS desc: 'all narrated by AI for clarity and speed' |
| 1733 | Daily AI News from Seoul | `https://kimkj.com/podcast/daily-ai-en/feed.xml` | Seoul AI Radio (`kimkj.com/en/ai-radio-en/`), verified AI-generated voice 24/7 network |
| 1801 | Brownstone Journal | `https://audio.beyondwords.io/f/49654/150638` | Generator `https://beyondwords.io` (AI TTS audio-article platform) |
| 1823 | Ukraine War Daily | `https://www.lanternpodcasts.com/topfive/podcast/ukraine-war-daily/feed.xml` | Generator `Lantern TopFive` (`lanternpodcasts.com` AI-generated podcast network) |
| 1824 | Iran War Daily | `https://www.lanternpodcasts.com/topfive/podcast/iran-war-daily/feed.xml` | Generator `Lantern TopFive` (`lanternpodcasts.com` AI-generated podcast network) |
| 1892 | Physical AI Daily | `https://anchor.fm/s/11472ed08/podcast/rss` | RSS desc: 'Made for humans, by AI (and human guidance)' |
| 1900 | DeepMarket: US Stocks Daily | `https://deepmarket.report/api/podcast/us-en` | RSS desc: 'our AI host and analyst break down the key trends' |

Also blocked from Slice 5 (already removed in `49ae040e5`):
- `https://jumpdaily.news/podcast/feed.xml`
- `https://liuwa.co.zm/pod/feed.xml`
- `https://feeds.transistor.fm/quickly-quantum-with-brian-lampert`
- `https://feeds.transistor.fm/the-ai-situation-report`
- `https://www.metacurate.io/podcasts/daily/rss`
- `https://anchor.fm/s/1134915c4/podcast/rss`
- `https://gist.kudinov.com/ai/feed.xml`

Review follow-up (same commit):
- Self-declaration patterns were too broad. They matched human shows that discuss synthetic voices, sponsors named "AI ..." and radio "Morning Crew" shows. They now need a sentence about the show's own audio, and the author/owner match is `@morningcrew.net`, not the words "morning crew".
- A feed identified only by its metadata was re-listed by the hourly seed refresh. The intake schedule (`intake-state.json`) has a new field, `synthetic_ai`, and such feeds are left out of the seed listing, across a restart too. A later clean fetch clears it. Older code ignores the field.
- A feed fetch now refuses, before dialing, a redirect into a blocked host or URL.

Effect on subscriptions: a detected feed yields no new episodes for anyone, including accounts subscribed to it. Unlisting removes only the operator's featured mark; the subscription, the feed row and recorded episodes and clips are not deleted. A URL-blocked subscribed feed gets the (no-op) unlist request every cycle.

Limitations:
- The 22 feeds that could not be fetched (DNS or timeout) were not audited and stay in the catalog.
- Detection favors keeping human shows: any "no", "not", "never" or "without" in a field skips that field; disclosures mid-sentence or only in episode notes are missed unless the feed is in the URL blocklist.
- A feed identified only by metadata is listed once, before its first fetch. If it is featured but not in the seed, it is no longer polled after unlisting, so a wrong hit needs a manual re-list.
- A worker still running older code with the older seed re-lists the removed feeds until it is upgraded; upgraded workers unlist the URL-blocked ones again each cycle.
- Redirects are checked only for feed fetches, not liveness probes or audio downloads. The discovery script does not check redirect targets against the AI lists.
- The discovery script also rejects all of `github.io`; the worker blocks only the named `github.io` hosts.

Review: one independent review found the broad patterns and the re-listing. The DeepSeek seat did not run (OpenCode rejected the model). The final diff, including the redirect refusal, has had no independent review.

Proof: Local only, not proved live (pending deploy). Full `scripts/gates`, the nix evaluations and lane CI were not run at commit time (Mac load); they are due before landing.
- Live RSS audit (run before the pattern narrowing; the narrowed patterns match a subset): `2,051` entries fetched (`2,029` HTTP OK, `22` DNS/timeout errors), detector cross-checked across all `2,051` records (`83` hits matching the table above, `0` false positives on surviving `1,968` feeds).
- `internal/podcastworker`: unit tests `TestAI6`-`TestAI8` cover the review follow-up (broad phrases, redirect refusal, re-listing across later cycles and a schedule reload, unlist retry), tiered and untiered; `TestAI1`-`TestAI5` cover streaming metadata extraction, 31 positive AI cases (Morning Crew, Wondercraft, Jellypod, NotebookLM, spoken by AI, Slice 5 URLs, etc.), 16 negative human-about-AI cases, tiered + untiered `RunIntake` skip/unlist (proving absent-from-seed feeds are never unlisted), and `FetchFeedConditional` / `FetchFeed`.
- `scripts/discover-podcast-feeds --self-test`: 13/13 passed including `test_slice6_ai_podcast_detector_and_human_shows_about_ai`.

Replaced: uninspected channel metadata in `ParseFeed`; no AI podcast filter or `Client.UnlistFeeds`; `2,051`-entry catalog containing 83 confirmed AI-generated feeds.

Undo: `git revert` the commit. The reverted seed contains the 83 feeds again, so the worker re-lists them within an hour. Feeds unlisted from outside the seed need `PUT /api/platform/operator/podcasts/feeds/listed`.
