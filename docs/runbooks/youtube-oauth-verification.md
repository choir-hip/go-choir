# Runbook: Google OAuth verification for Autoradio Shows (`youtube.readonly`)

Date: 2026-12-20. Change entry: [2026-12-19-shows-youtube-oauth-server.md](../changes/2026-12-19-shows-youtube-oauth-server.md).

Why this exists: `Choir` is already **In production** (`External`) on Google Auth Platform, and the `Autoradio Shows` Web OAuth client (`https://choir.news/api/platform/youtube/connect/callback`) is live on Node B (`/var/lib/go-choir/unit-env/corpusd-youtube.env`, isolated to `go-choir-corpusd`). Until Google verifies the `https://www.googleapis.com/auth/youtube.readonly` sensitive scope, users see the red *"Google hasn't verified this app"* screen and the project is capped at 100 users.

`youtube.readonly` is a **Sensitive** scope (not Restricted): **no paid CASA security audit ($0)** is required; review typically takes **3–5 business days**.

## 1. Pre-submission checklist (before clicking Submit)

1. **Add the YouTube API Services disclosure to `https://choir.news/privacy` and `https://choir.news/terms`** (required by YouTube API Services Developer Policies III.A.1 & III.A.2). Written 2026-12-20 in `frontend/public/legal/privacy-policy.md`, `frontend/public/legal/terms-of-service.md`, and `frontend/src/lib/LegalDocument.svelte` ([change](../changes/2026-12-20-privacy-policy-youtube-api-disclosure.md)); confirm both pages are live with clickable links after the deploy before submitting. They must say:
   - State explicitly that Choir / Autoradio uses **YouTube API Services** to read a signed-in user's YouTube playlists, liked videos, subscriptions, recent uploads, and video search results on request, and bind YouTube-connected users to the YouTube Terms of Service (`https://www.youtube.com/t/terms`) in both `/terms` and `/privacy`.
   - Render clickable links to YouTube's Terms of Service (`https://www.youtube.com/t/terms`), Google's Privacy Policy (`https://policies.google.com/privacy`), and Google's security permissions page (`https://myaccount.google.com/permissions`).
   - State our actual retention/deletion guarantees: OAuth tokens are stored encrypted server-side only; connected channel identity and token persist while the connection stays active (and end after 30 days without a fresh read); cached YouTube metadata is automatically deleted after at most 30 days; disconnecting YouTube revokes the token (best effort) and deletes the token, channel identity, and cached YouTube data immediately; deleting a Choir account revokes and deletes all YouTube rows when account removal runs after the 72-hour deletion grace period.
2. **Verify Branding** (`https://console.cloud.google.com/auth/branding`):
   - App name: `Choir` / `Autoradio`
   - Application home page: `https://choir.news`
   - Privacy policy link: `https://choir.news/privacy`
   - Authorized domain: `choir.news`
3. **Verify domain ownership** (`https://console.cloud.google.com/auth/verification`):
   - Confirm `choir.news` is verified in Google Search Console for the `Choir` GCP project.
4. **Ship Shows Slice 2 (Build 20) first** so the demo video shows the redesigned flat Shows UI (Liked videos, Latest from Subscriptions, Search, drill-in playlist/channel pages) and Autoradio embedded video segments cleanly.

## 2. Demo video shot list (~45–60 seconds, upload Unlisted on YouTube)

Record on desktop browser or iPhone screen capture. Desktop browser makes the full OAuth URL bar (`client_id=` and `scope=...youtube.readonly`) easiest for Google's reviewer to read without squinting. Audio narration is optional (clean silent recording or brief voiceover both pass).

1. **Start at Shows** (`0:00–0:08`): Show Autoradio / `choir.news` Shows with YouTube disconnected; tap **Connect YouTube**.
2. **OAuth consent screen + URL bar** (`0:08–0:22`): Pause 2–3 seconds with the browser address bar clearly visible showing `accounts.google.com`, our `Autoradio Shows` `client_id`, and `scope=https://www.googleapis.com/auth/youtube.readonly`. Click through *"Google hasn't verified this app"* → **Advanced → Go to choir.news (unsafe)** → check **View your YouTube account** → **Continue**.
3. **Scope usage in Shows** (`0:22–0:42`): Return automatically to Autoradio Shows. Show:
   - **Liked videos** and **Playlists** loading, tapping into a playlist;
   - **Subscriptions** and **Latest from Subscriptions** loading;
   - Optional quick **Search** query.
4. **Official YouTube player** (`0:42–0:52`): Tap a video to show playback strictly inside the unobstructed official YouTube embedded player (no downloading, no hidden player, no ad stripping).
5. **Disconnect & cleanup** (`0:52–1:00`): Tap **Disconnect** to demonstrate immediate revocation and local/server data purge.

## 3. Scope justification text (paste into Data Access)

Open `https://console.cloud.google.com/auth/data-access` → **Add or remove scopes** → select `https://www.googleapis.com/auth/youtube.readonly`, paste the justification below, paste the Unlisted YouTube demo video URL, click **Save**, then submit in `https://console.cloud.google.com/auth/verification`:

```text
Choir / Autoradio requests read-only access (youtube.readonly) so signed-in users can view their own YouTube channel subscriptions, recent subscription uploads, playlists, liked videos, and video search results inside the app's Shows view alongside their podcasts. Videos are played exclusively through the official YouTube embedded player or YouTube app (or, while locked, through a matched public podcast episode when one exists); the app never downloads video or audio streams, never modifies or posts to a user's YouTube account, stores OAuth tokens encrypted server-side only, expires cached YouTube metadata after at most 30 days (and disconnects inactive grants after 30 days without a fresh read), and revokes tokens and deletes all YouTube data immediately upon disconnect or when account removal runs after the 72-hour account deletion grace period.
```
