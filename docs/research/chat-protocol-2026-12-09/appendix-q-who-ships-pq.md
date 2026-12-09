# N. Who ships post-quantum end-to-end messaging in production (read 2026-12-09)

One researcher's page for [the chat-protocol report](README.md), read-only, 2026-12-09, written in about ten minutes at the owner's pace. Kept as written apart from local paths; the lead's synthesis is in [appendix R](appendix-r-rerank-and-experiment.md). Proposals here are the researcher's.

Method note: pages were read with a fetch tool that summarises with a small model, so quotes are the tool's quotes of the page; re-read before building on a number. Rows marked "app. M" reuse the sibling program's verified rows (origin/lane/pq-research, appendix-m-messaging.md); I did not re-fetch them except where a date is shown as re-read. Not read (told to skip): appendix I, A1, K of this program.

## 1. Answer in ten lines

1. Production post-quantum messengers today: Signal (PQXDH 2023, SPQR ratchet rolling out since 2025-10), Apple iMessage (PQ3, 2024-02), Germ (PQ by default, 2026-07, MLS-based), XMTP (PQ on Welcome messages only), Zoom (meetings, 2024), SimpleX (direct chats), Tuta and Proton (mail, hybrid).
2. Not found shipped: WhatsApp, Messenger, Telegram, Threema, Session, Wire, Webex (MLS), Google Messages / Apple RCS (MLS), Discord DAVE, Element/Matrix.
3. Nobody I found ships signatures that are post-quantum in a messenger. Germ and XMTP say so plainly; Proton and Tuta mail differ (Proton lists Dilithium+Ed25519 signatures, Tuta none).
4. The pattern is: hybrid KEM at session set-up (X25519 + ML-KEM-768 or Kyber), classical signatures, groups protected only because group secrets travel over PQ-protected pairwise or Welcome channels.
5. Closest match to "federated + hybrid PQ + groups + mobile and web SDKs": none exists as one package. Nearest parts: MLS (open IETF standard) with the X-Wing/ML-KEM ciphersuite (OpenMLS, ts-mls) as library; Germ and XMTP as proof it is deployed; Matrix as the federation.
6. Federated plus PQ in production: Germ over atproto identity (PQ is Germ's, identity PQ not yet); Tuta/Proton mail (OpenPGP, federated by nature of email). Matrix PQ is only a conference talk on a Brazilian government wrapper; production not confirmed.
7. Most IETF PQ MLS work is still drafts (mls-pq-ciphersuites -06, July 2026; X-Wing draft -11, Sept 2026).
8. Independent audits of PQ messaging layers are thin: Signal has formal methods (ProVerif, hax), Apple has Tamarin proofs, Tuta has a university proof; most MLS libraries say unaudited.
9. Licences matter: libsignal AGPL-3.0, Wire core-crypto GPL-3.0; OpenMLS and ts-mls MIT (app. M).
10. Many "PQ messenger" claims come from small vendors with no audit; excluded.

## 2. The table

Status words: V = VERIFIED today on a primary page; R = RELAYED; NF = NOT FOUND. "App. M" = sibling appendix M row, cited.

| System | What is PQ and algorithms | Since | Groups | Federated | Open library we could use | Audit / formal proof | Source | Status |
|---|---|---|---|---|---|---|---|---|
| Signal | Set-up: PQXDH (X25519 + Kyber/ML-KEM, 2023); ongoing: SPQR "Sparse Post-Quantum Ratchet" with ML-KEM-768 chunked via "ML-KEM Braid", combined with Double Ratchet as "Triple Ratchet" | PQXDH 2023-09; SPQR blog 2025-10-02, "rolling it out slowly and carefully" | Post describes 1:1 only; groups per app. M s1.3 (not re-read) | No | libsignal, AGPL-3.0; Rust, Java, Swift, Node (app. M) | ProVerif models, hax to F* on every CI run (Cryspen), Eurocrypt 25 / USENIX 25 papers; no third-party audit named in the post | https://signal.org/blog/spqr/ | V |
| Apple iMessage PQ3 | Set-up Kyber-1024 + P-256 ECDH; periodic PQ ratchet; signatures ECDSA P-256 (classical) | iOS 17.4, 2024-02 | Pairwise per device; groups not discussed | No | None (closed) | Tamarin (ETH Zurich), game-based proofs (Waterloo) | https://security.apple.com/blog/imessage-pq3/ | V (app. M) |
| WhatsApp | No messaging PQ announcement found; Meta's 2026-04 PQC migration post covers internal infrastructure, names ML-KEM | n/a | n/a | No | n/a | n/a | https://engineering.fb.com/2026/04/16/security/post-quantum-cryptography-migration-at-meta-framework-lessons-and-takeaways/ | NF (searched engineering.fb.com, WhatsApp tag) |
| Meta Messenger | Labyrinth backup whitepaper 2026-05 lists "Partial Post-Quantum Security" in its topics; Messenger chat key exchange PQ not found | n/a | n/a | No | n/a | n/a | https://engineering.fb.com/wp-content/uploads/2026/05/Minos-Updates-2026-Encrypted-Backups-White-Paper.pdf | R (search summary; PDF not read) / chat PQ NF |
| Wire (MLS) | Uses MLS; core-crypto README mentions no PQ, ML-KEM, X-Wing | n/a | Yes (MLS) | Federation in development (not checked) | core-crypto, GPL-3.0; Rust, Swift, Kotlin, TS/WASM | none stated on repo page | https://github.com/wireapp/core-crypto | V that PQ not mentioned; PQ shipped NF |
| Cisco Webex (MLS) | Webex uses MLS for E2EE; a 2025 conference deck says PQ-resistant ciphers for media and signaling and lists PQ MLS key generation as planned | n/a | Meetings | No | MLSpp (not read) | n/a | https://blog.webex.com/hybrid-work/scalable-end-to-end-security-in-webex/ ; https://help.webex.com/en-us/article/nhxkyce | R; PQ MLS shipped NF |
| Google Messages RCS | MLS (RFC 9420) inside RCS Universal Profile 3.0; no PQ cipher found | Beta 2026-05-11 | Yes, "groups of thousands" per Google | Yes, between carriers/clients via RCS UP 3.0 | n/a | n/a | https://blog.google/products-and-platforms/platforms/android/android-ios-end-to-end-encrypted-rcs-messaging | R (search summaries); PQ NF |
| Apple RCS E2EE (iOS 26.5) | MLS-based; PQ not mentioned in coverage | Beta 2026-05-11 | Yes, carrier dependent | Yes, cross-vendor | n/a | n/a | https://www.apple.com/newsroom/2026/05/end-to-end-encrypted-rcs-messaging-begins-rolling-out-today-in-beta/ | R; PQ NF |
| Element / Matrix | No PQ in spec; Olm/Megolm classical; 2026 talk: PQ wrapper (ML-KEM) for vodozemac for MSG GOV, "a Matrix-powered E2EE messenger for the Brazilian federal government", described as development, not deployment | n/a | Yes (Megolm) | Yes (Matrix) | vodozemac 0.12.0 Apache-2.0 (app. M); wrapper not published (not found) | n/a | https://cfp.2026.matrix.org/matrix-conference-2026/talk/TZ8ZYX/ ; https://github.com/matrix-org/matrix-spec/issues/975 | V that the talk exists; production NF |
| Germ (atproto) | "Germ DM now defaults to post-quantum cryptography": key exchange and re-keying; MLS with "a MLS group for each member of a conversation as a sending group", plus an Amortized PQ (APQ) MLS combiner (PQ group alongside classical group); algorithms not named on the page; authenticity not yet PQ | Post dated 29 July 2026; page note "As of December 2026, Germ is fully quantum-secure across iOS and Android"; atproto DM live 2026-02-12 | Yes (MLS sending groups) | Identity via atproto handle/DID; messages go through Germ's service, not a federation of servers (inference, not stated) | Germ's MLS work (open source claims not read) | none found | https://germnetwork.com/blog (post "Germ is Now Quantum Secure"); fetched at https://germnetwork.com/blog/germ-is-now-quantum-secure | V |
| Zoom | Kyber 768 (ML-KEM) key exchange for E2EE meetings | 2024-05-21 | Meetings (all participants hold keys); chat not mentioned | No | None | none found | https://news.zoom.com/post-quantum-e2ee/ | V |
| Threema | IBM Research collaboration to integrate ML-KEM; "research level", no timetable; blog list 2026-07 to 2026-11 showed no PQ post | n/a | n/a | No | n/a | n/a | https://threema.com/en/ibm-cooperation ; https://heise.de/-11190932 | R; shipped NF |
| Session | Protocol V2: "re-implements forward secrecy, utilizes new Post-Quantum Cryptography" announced 2025-12-01; update 2026-10-13; alpha planning 2026-08-02; algorithms not named in what I read | not shipped (invite-only alpha planned) | Not clear | Decentralised network (not federated in Matrix sense) | Session libs (not read) | n/a | https://getsession.org/blog | V that announced; shipped NF |
| SimpleX | Double ratchet with sntrup761 KEM added (v5.6, beta 2024-03); PQDR design doc dated 2024-06-22 says sntrup761 "in groups larger than 10-20 members would result in slow performance" | 2024 | Direct chats; groups unclear | Servers are relays; no federation of identities | simplexmq (AGPL-3.0 per memory; NOT verified) | none found | https://github.com/simplex-chat/simplexmq/blob/stable/protocol/pqdr.md ; v5.6 blog via search | V (design doc); R (launch date) |
| Tuta (mail) | TutaCrypt: X25519 + Kyber-1024 KEM; AES-256; signatures classical | Launched 2024-03; "as of March 2026 all Tuta accounts are protected with post-quantum encryption" | Mail, calendar and contact sharing | Mail to other Tuta users only; not OpenPGP | Open source, spec published (licence not read) | University of Wuppertal formal review of TutaCrypt; no third-party code audit named | https://tuta.com/blog/post-quantum-cryptography | V |
| Proton (mail) | Hybrid Kyber + X25519 encryption, Dilithium + Ed25519 signatures; OpenPGP PQ extension co-authored | 2026-05 (all plans) | Mail | Yes, OpenPGP is intended cross-provider; actual PQ interop with others not verified | gopenpgp, openpgpjs (not verified) | none PQ-specific named | https://proton.me/blog/post-quantum-encryption | V (Proton page); no Proton chat |
| Discord DAVE | MLS for call group keys; PQ not mentioned; E2EE calls only (from 2026-03-01), text not E2EE | 2025-09 post | Calls | No | libdave (licence not stated on post) | Trail of Bits 2024 and a second audit | https://discord.com/blog/bringing-dave-to-all-discord-platforms | V; PQ NF |
| Telegram | Secret chats: classic DH; no PQ roadmap found | n/a | n/a | No | n/a | n/a | https://core.telegram.org/api/end-to-end | NF |
| XMTP | Welcome messages only: outer wrapper HPKE with X-Wing draft 06 (ML-KEM-768 + X25519) against harvest-now-decrypt-later; page: "It does not make every part of the protocol quantum-resistant"; signatures Ed25519 | not dated on page | Yes (MLS) | Decentralised node network (not read in detail) | libxmtp (licence not read); uses OpenMLS | OpenMLS audit published 2026 per a profile (R) | https://xmtp.org/protocol/security | V |
| Air (Phoenix R&D) | Open-source MLS messenger, "future-proof" goal; Air repo says it allows federation between servers; whether PQ is on in Air not found; OpenMLS has X-Wing suite 0x004D (unregistered) per Cryspen 2024-04 | Air release not found | Yes (MLS) | Yes (stated) | OpenMLS MIT (app. M) | OpenMLS audit published 2026 (R, via a Phoenix profile; auditor not read) | https://github.com/openmls/openmls ; https://cryspen.com/post/pq-openmls/ | R / NF |
| Rosenpass etc | Not messaging; skipped | | | | | | | n/a |
| Newer 2026 claims | Midnight Messenger plans ML-KEM-768 inside MLS (plan only); NoChat and a Play-store app claim ML-KEM, self-reported, no audit | 2026 | | | | | search results only | R (low quality, not used) |

## 3. Plain answers

(1) Closest match to federated + hybrid PQ + groups + mobile and web SDKs we could use: none exists as one thing. Pieces: MLS (RFC 9420) gives groups and is the federation-friendly standard; PQ suites exist only as drafts (draft-ietf-mls-pq-ciphersuites -06, July 2026) and in libraries (OpenMLS X-Wing suite, ts-mls; app. M). Deployed proofs that this works: Germ (MLS with an APQ combiner, iOS and Android, 2026) and XMTP (X-Wing on Welcome only). Neither is a federated, SDK-shaped offering. Matrix gives federation but has no PQ in the spec.

(2) Shared pattern: a hybrid KEM at set-up first (Kyber-1024 + P-256 at Apple; X25519 + Kyber at Signal and Germ; X-Wing at XMTP; Kyber 768 at Zoom); an ongoing PQ ratchet only where the team built one (Signal SPQR, Apple periodic, Germ re-keying, SimpleX); signatures left classical (Apple ECDSA, XMTP Ed25519, Germ explicitly "not yet", Tuta); groups covered because group secrets travel over PQ-protected set-up (XMTP Welcome, Germ per-member MLS groups), with SimpleX warning large groups with a PQ KEM are slow. Formal methods are the common assurance (ProVerif, Tamarin) rather than commercial audits.

(3) PQ on a FEDERATED system in production: Germ over atproto identity is the only messaging case found: identity is atproto, and Germ says PQ authentication will follow "in concert with atproto" (so identity is not PQ yet). Mail: Proton (2026-05) and Tuta (all accounts 2026-03) are PQ in production; Proton's is OpenPGP-based and cross-provider by intent. Matrix: no production PQ found, only the MSG GOV wrapper talk and a 2026 academic evaluation (relayed via search). XMPP: not searched in depth, NOT FOUND.

## 4. NOT FOUND / UNVERIFIED

- WhatsApp and Messenger chat PQ: no announcement found (engineering.fb.com searches).
- Wire PQ suite in production; Wire federation status.
- Webex PQ MLS shipped; Google/Apple RCS PQ.
- Telegram PQ roadmap; Threema shipped PQ; Session V2 released algorithms and release date.
- Germ algorithm names, Germ open-source licence; Air PQ default and release.
- Matrix MSG GOV production; XMPP PQ; any 2026 PQ at Rosenpass-like messaging scale.
- SimpleX licence, group PQ status, audits. Proton/Tuta library licences. XMTP date of the Welcome-message change.
- Signal group handling (app. M s1.3 not re-read).

## 5. Sources read today (2026-12-09)

signal.org/blog/spqr; security.apple.com/blog/imessage-pq3 (via app. M); xmtp.org/protocol/security; proton.me/blog/post-quantum-encryption; news.zoom.com/post-quantum-e2ee; tuta.com/blog/post-quantum-cryptography; getsession.org/blog; threema.com/en/blog; discord.com/blog/bringing-dave-to-all-discord-platforms; github.com/wireapp/core-crypto; germnetwork.com/blog and its quantum-secure post; cfp.2026.matrix.org talk TZ8ZYX; github.com/simplex-chat/simplexmq protocol/pqdr.md; web searches on WhatsApp, Messenger, Webex, RCS, Telegram, Threema, Air, Matrix (summaries only, marked R). Sibling: origin/lane/pq-research appendix-m-messaging.md.
