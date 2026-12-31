---
date: 2026-12-31
title: Restore native Account sign-in and painted controls
class: red
---
Why: TestFlight 520276 showed a connection error with working data. The native challenge used a resource and browser fetch without an Exact network grant. Any username prefix revealed Password. Native keyboard height was deducted twice.

What: Use Exact HTTP for Choir account mutations, keep passkey checks and key storage, restrict the password prompt to reviewer, and paint native sign-in fields.

Replaced: Browser-only transport assumptions and flat input backgrounds in native Account.

Proof: Native auth Bun tests and an Exact worker fixture through challenge, finish and owner resolution passed. Device confirmation pending. No server, session rules or web login changes.

Undo: Revert the client change and distribute a replacement build.

Paper on the same iPhone build also let a horizontal gesture shift the masthead and cards out of view. Explicitly confine the outer scroll to the vertical axis while retaining the horizontal section strip. Replace the justified native headline with left alignment. Device proof pending. Revert the Paper commit separately to undo.

The native roster now consumes the verified single account label from the sign-in or check result. Each painted control owns a stacking context. This fix targets existing passkeys and the review account. It does not establish native workspace HTTP, multi-step registration or deletion cancellation.
