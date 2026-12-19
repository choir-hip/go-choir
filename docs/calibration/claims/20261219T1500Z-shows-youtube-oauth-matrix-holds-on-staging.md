---
id: 20261219T1500Z-shows-youtube-oauth-matrix-holds-on-staging
recorded: 2026-12-19T15:00Z
who: Shows slice 1b implementer
kind: landing
p: 0.65
settle_by: 2027-01-16T00:00Z
evidence_source: the lead's staging proof run against https://choir.news with a registered Google web client (a script or transcript of the matrix: denial, replay, wrong verifier, cross-user, cross-session, revoke, disconnect) and a read-only count on staging's corpus database of youtube_cache rows with expires_at <= now(), taken at least 24 hours after the deploy
status: open
---
Claim: after the slice 1b server lands and a Google web client is configured on staging, every one of these holds on the first proof run without a follow-up code fix, and the day-30 purge holds on the sweep's own schedule. (1) access_denied at Google returns to /shows with youtube_connect_error=access_denied and leaves no youtube_oauth_states or youtube_completions row; (2) replaying a used state returns 400 and stages nothing; (3) a code exchange with a wrong code_verifier is refused by Google's token endpoint for the registered client (S256 enforcement); (4) redeeming a handle as another account, or as the same account with another session binding, returns 403 and the handle is gone; (5) revoking the app at myaccount.google.com/permissions makes the next read return 401 youtube_revoked and leaves zero youtube_cache rows for the owner; (6) disconnect returns 200, bumps grant_epoch and leaves zero cached rows and no refresh ciphertext; (7) `SELECT count(*) FROM youtube_cache WHERE expires_at <= now()` is 0 whenever taken at least 24 hours after deploy, through the first 14 days. False if any item fails on the first run, or the count is ever non-zero. If no Google client is registered by the settle-by date the claim is settled lapsed with no Brier.
