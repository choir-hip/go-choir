---
date: 2026-12-17
title: Scripta client slices for corpus handoff, CHoir auth handoff, and desk MCP
class: red
---
What: Adds the consent-gated Scripta-document corpus handoff receiver in platform/corpusd (validating the choir.corpus_publication_handoff.v1 schema, owner consent, content hash and provenance onto PublishTexture/index), its authenticated proxy route `/api/platform/corpus/publications`, canonical publication retrieval span ids matching retrieval search, the registered-client PKCE auth handoff, and the desk MCP host plus capsule completion gate.
Why: Mission 22 makes Scripta a client and human surface of the Choir platform; documents explicitly consented for publication must enter the one Choir publication/index/citation stack, and coding-agent desks must attach over MCP while the host reducer owns authority.
Proof: Local tests: `go test ./internal/platform ./internal/proxy -count=1` passes (platform 510.905s, proxy 11.241s), including TestScriptaCorpusHandoffPublishesAndIndexesForRetrieval (publish == replay == SearchPublished canonical span) and TestScriptaCorpusPublicationRequiresAuthAndBindsOwnerFromCredential; desk/agentcore/auth/capsule tests and Linux cross-build passed locally per Mission 22 evidence. Staging/deployed proof is not yet recorded here.
Replaced: None; these are new client and receiver slices alongside existing Choir APIs.
Undo: Revert the commit; the added routes, tables/tests and guest packaging are additive.
