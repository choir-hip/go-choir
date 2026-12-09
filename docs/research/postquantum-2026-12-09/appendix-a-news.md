# Appendix A: The post-quantum news, 2026-11-22 to 2026-12-09

Read 2026-12-09.

Marks: **verified** = I opened the primary source today and read it;
**relayed** = a secondary source says so (named); **not found**.
WebFetch returns a model-made summary of a page, so "verified" means the
page was opened and the stated facts came from it, not that I saw every
word. Quotation is kept short for that reason.

## Bottom line

The news the owner means is almost certainly one connected story, not a
quantum-hardware result:

1. On 2026-11-30 Anthropic published four lattice-cryptography papers
   (a quantum algorithm against structured lattices, found with an
   unreleased Claude model). Theoretical; no practical effect on ML-KEM
   or ML-DSA.
2. On 2026-12-02 the NSA issued an advisory ordering an "immediate"
   move to post-quantum cryptography, citing undisclosed discoveries by
   frontier AI labs. Its inventory list flags every elliptic curve other
   than P-384 and P-521, plus EdDSA, which many read as "256-bit curves
   are broken or weakened".
3. On 2026-12-05 Anthropic and OpenAI confirmed they each independently
   found "weaknesses in some of the cryptography that protects the
   internet". They name no algorithm. On 2026-12-07/08 the New York
   Times reported (anonymous sources) that it is elliptic-curve
   cryptography.

Nothing in the window is a quantum factoring or ECDLP demonstration, and
no resource estimate for RSA or ECC was published in the window. The one
resource-estimate cluster (Alice & Bob, 2026-10-29) is a month earlier.

## Timeline

| Date | Item | Kind | Mark |
| --- | --- | --- | --- |
| 2026-03-25 | Google sets 2029 PQC migration target | vendor blog | verified |
| 2026-03-30 | Google/Boneh ECDLP-256 estimate; Oratomic/Caltech Shor estimate | preprints | verified (abstracts) |
| 2026-04-07 | Cloudflare roadmap: fully PQ by 2029 | vendor blog | verified |
| 2026-06-22 | US EO 14412 (PQC): 2030 key agreement, 2031 signatures | executive order | relayed (CISA text, press) |
| 2026-10-06 | OpenSSH 10.6, hybrid ML-DSA-44+Ed25519 default-on | release | relayed (Help Net Security) |
| 2026-10-27 | NIST IR 8547 published | NIST news | verified (NIST news page) |
| 2026-10-29 | Alice & Bob: RSA-2048 in 22,593 cat qubits, 3.14 days | preprint plus press | verified (press page); paper not opened |
| 2026-11-16 | Anthropic briefs CIRG members | CIRG statement | verified |
| 2026-11 (month) | Google reportedly stops its AI crypto research; Anthropic pausing since Oct | Reuters via The Block | relayed |
| 2026-11-30 | Anthropic: four lattice papers; CIRG statement 1; Aaronson post | repo, statement, blog | verified |
| 2026-12-01 | Trail of Bits FAQ; MIT Technology Review | blog, press | verified |
| 2026-12-02 | NSA advisory "Immediate Actions to Push Toward PQC"; NSA/CISA/ONCD joint statement; vendor joint statement | gov, vendors | CISA verified; NSA relayed (403) |
| 2026-12-02 | Valsorda: "256-bit curves likely broken or weaker" | blog | verified |
| 2026-12-03 | Chrome: distrust P-256 CA keys 2027-03-15; Mozilla post; Cloudflare "Project Quantum Leap"; Bitcoin devs statement | vendor blogs | verified (Chrome, Mozilla, Cloudflare) |
| 2026-12-05 | Anthropic + OpenAI joint statement: undisclosed weaknesses | vendor statement | verified |
| 2026-12-05 | OpenAI "P=BQP" rumour denied | blog | verified (Aaronson) |
| 2026-12-06 | Ethereum Foundation: BN254 insecure classically | advisory | relayed (crypto.news) |
| 2026-12-06 | Reuters: NSA weighs limits on AI crypto research | press | relayed |
| 2026-12-07 | Bitcoin devs: SHRINCS plus optional P-521 output type | forum post | relayed (The Block) |
| 2026-12-07/08 | NYT: weakness is in ECC; found Oct (Anthropic), replicated Nov (OpenAI) | press | relayed (Inquirer repost of NYT) |

## Ranked candidates for "the news from the last week"

1. The NSA advisory plus the AI-lab disclosure and ECC rumours
   (2026-12-02 to 12-08). Confidence about 85 percent. It dominated the
   week, it moved Bitcoin and it triggered Chrome, Mozilla and Cloudflare
   changes. "Upgrade everything to post-quantum" is the advisory's own
   instruction.
2. Anthropic's lattice papers (2026-11-30). About 8 percent. It is the
   start of the story, and a founder might conflate it. It is about
   post-quantum schemes, not a reason to leave them.
3. The vendor deadlines: Chrome P-256 CA distrust, Cloudflare 2027
   (2026-12-03). About 4 percent as a standalone.
4. Quantum hardware or resource estimates (Alice & Bob, October).
   About 2 percent; nothing new in the window.
5. A Bitcoin-specific item. About 1 percent.

I can identify the story; I cannot identify what was actually found,
because nobody has said.

## Item 1: Anthropic lattice papers (2026-11-30)

- Claim: a quasi-polynomial quantum algorithm for structured lattice
  problems (Ring-LWE, Module-LWE at low rank); four papers plus Lean 4
  formalisation. Found with an unreleased Claude model. Venue: GitHub
  repository, no journal or conference. Primary:
  https://github.com/anthropics/formal-math (folder `lattices/`, paper
  `lattices/papers/01-quasi-polynomial-quantum-algorithms.pdf`).
  **verified** (repo README); I did not read the paper.
- Anthropic says it still regards ML-KEM and ML-DSA as among the
  strongest public-key algorithms but that the work "lowers its long-term
  confidence in structured lattices" (MIT Technology Review, quoting
  Anthropic's X post). **relayed**.
- Reception, **verified** unless noted:
  - CIRG statement 1 (21-member panel, 2026-11-30,
    https://cirg.org/statements/1/): cost is far above known attacks;
    asymptotic significance; may be improved; continue migrating; use
    the highest security level; use hybrids; keep agility; standardise
    more diverse schemes. The page's cost threshold reads "21000", likely
    2^1000 with formatting lost; unverified.
  - Trail of Bits, Keegan Ryan, 2026-12-01
    (https://blog.trailofbits.com/2026/12/01/answering-your-questions-about-anthropics-lattice-cryptography-results/):
    ML-KEM and ML-DSA use degree-256 rings, far below the degrees the
    attack needs; no immediate action; watch for NIST guidance. Does not
    affect RSA, ECC, AES, SHA-2 or code, multivariate or isogeny schemes.
  - Scott Aaronson, 2026-11-30 (https://scottaaronson.blog/?p=10405):
    "a major development in cryptanalysis, but not an imminent danger to
    current encryption"; huge constants; cost exponential in a polynomial
    of the rank. Noah Stephens-Davidowitz corrected him in comments.
  - Ali El Kaafarani (PQShield), via MIT Technology Review, 2026-12-01:
    does not justify pausing migration; RSA and ECC are the more urgent
    risk. **relayed**.
- The 2026-12-05 Anthropic and OpenAI statement says the new weaknesses
  are unrelated to these papers.
- Effect. (i) HNDL against key exchange: none for X25519MLKEM768 today;
  the classical half is the weak link, not ML-KEM. (ii) Signature
  forgery: none for ML-DSA at present parameters. Longer term it lowers
  confidence in structured lattices, which argues for hybrids and for
  hash-based signatures as a diversity option.

## Item 2: NSA advisory (2026-12-02)

- Title "Immediate Actions to Push Toward Post-Quantum", PDF at
  https://media.defense.gov/2026/Dec/01/2004039413/-1/-1/0/CSA_Immediate_Actions_Push_Toward_PQC.PDF
  (the path says Dec 01; press says Wednesday 2026-12-02; the NSA press
  release and the PDF both returned HTTP 403 to me, so **relayed** via
  Breaking Defense (2026-12-02), VentureBeat (2026-12-02), The Next Web
  (2026-12-03), Implicator (2026-12-04)). Valsorda's post dates the
  advisory 1 Dec; the discrepancy is unresolved.
- Content (relayed, consistent across sources): seven pages; actions in
  order of priority (inventory cryptography; move TLS servers to 1.3 and
  drop weak curves; stand up post-quantum CAs; reissue certificates and
  re-sign software; apply vendor updates; isolate what cannot be
  upgraded). The inventory list flags elliptic curves other than P-384
  and P-521, EdDSA, DSA, old Diffie-Hellman groups and pairing-based
  cryptography; it does not name RSA. Targets ML-KEM-1024, ML-DSA-87,
  AES-256, SHA-384/512; permits hybrid key exchange per RFC 10024. No new
  deadline: 2030 for legacy systems, new acquisitions CNSA 2.0 compliant
  from 2027. Cites undisclosed AI-lab discoveries; names no company or
  algorithm. Quote: "Adversaries are already collecting encrypted
  information to decrypt once the capabilities become available."
- Companion: NSA/CISA/ONCD joint statement, 2026-12-02,
  https://www.cisa.gov/news-events/news/joint-statement-recent-advances-cryptographic-and-cybersecurity-capabilities
  **verified**: frontier models solved hard open problems; disclosed
  findings affect some cryptography in use; "do not present an immediate
  and widespread threat"; cites EO 14412 (June).
- Vendor statement 2026-12-02 (Amazon, Anthropic, Apple, Cloudflare,
  Google, Meta, Microsoft, OpenAI, Oracle; Anthropic page lists nine,
  press says eight): supports the guidance, no deadline.
  https://www.anthropic.com/news/joint-statement-post-quantum-cryptography
  **verified**.
- Reception:
  - Filippo Valsorda, 2026-12-02 (https://words.filippo.io/nsa-advisory/)
    **verified**: P-256, X25519 and Ed25519 "likely broken or
    significantly weaker than we thought"; classical not quantum;
    recommends X25519MLKEM768 now, private PKI to ML-DSA, OpenSSH 10.6
    keys, dropping 256-bit ECC key exchange. 2026-12-04 update: stands by
    it, citing Chrome's P-256 CA decision. His reading is inference, the
    NSA has not confirmed it.
  - Rob Joyce: "There is no break of RSA"; ECC "still solid"; a
    "strategic call to arms. It is not a tactical emergency." **relayed**
    (Breaking Defense, Implicator).
  - Matthew Prince: assume anything using RSA or ECC. **relayed**.
  - Nadim Kobeissi: P-256 was already off the NSA list years ago, so its
    absence proves little. **relayed**.
  - Jonas Nick: evidence for a broken 256-bit curve "very thin" because
    P-384 is still recommended. **relayed** (Gizmodo 2026-12-06).
  - Bruce Schneier: a reliable source told him P-256 was broken, no
    details. **relayed**.
  - UK NCSC: timeline unchanged, top-priority actions by 2031-01-01;
    CTO Ollie Whitehouse called the discovery "valid". **relayed**.
- Effect. (i) HNDL: the advisory says collection is happening now; any
  recorded traffic keyed by classical-only ECDH, including X25519, is the
  exposed class if the 256-bit-curve reading is right. (ii) Signatures:
  a classical break of 256-bit curves would also break ECDSA and Ed25519
  forgery resistance without a quantum computer, which is why Chrome acted
  on CA keys.

## Item 3: The AI-lab disclosure and the ECC reports (2026-12-05 to 12-08)

- Anthropic and OpenAI joint statement, 2026-12-05,
  https://www.anthropic.com/news/joint-statement-cryptography and
  https://openai.com/index/joint-statement-recent-advances-cryptography/
  **verified**: each lab, testing unreleased models, separately found
  weaknesses in the underlying mathematics of some cryptography that
  protects the internet; they "do not affect NIST's post-quantum
  standards" and are not an immediate public threat; reported to the US
  government; methods and discovery timelines withheld; both moving own
  systems to PQC by H1 2027; new safeguards against model help with
  attacks on widely used cryptography. No algorithm named.
- New York Times (Dustin Volz, Charlie Savage), 2026-12-07/08, read via
  an Inquirer repost: https://www.inquirer.com/news/nation-world/ai-national-security-break-encryption-elliptic-curve-cryptography-anthropic-openai-china-20261208.html
  **relayed**. Anonymous sources: weakness is in elliptic-curve
  cryptography; found by Anthropic in October, reproduced by OpenAI in
  November; one source says it needs no quantum computer, another that it
  affects a weaker version of ECC; severity undetermined. China worry:
  decrypting 15 years of stolen ECC-protected data. The companies did
  not confirm specifics.
- Aaronson, 2026-12-05 (https://scottaaronson.blog/?p=10454) **verified**:
  confirms the labs' disclosure is real and separate from the lattice
  result; "online sleuths" think ECC is affected, RSA and Diffie-Hellman
  "less clear"; he does not confirm. Also the false rumour (from Martin
  Shkreli) that OpenAI proved P=BQP, denied by OpenAI's Dan Roberts.
- Other signals, all **relayed** unless noted: Mozilla believes there was a
  "substantial advance" in classical cryptanalysis against at least one
  widely deployed public-key system (**verified** below); Matt Huang
  (Paradigm) says the attacks are classical and not limited to one curve;
  an unconfirmed rumour of a roughly 2^85-operation attack, with cost
  estimates from about 12 million to 860 billion US dollars (Ledger CTO
  per Gizmodo; Kaspersky coverage); the Ethereum Foundation's Justin Drake
  and Antonio Sanso warned 2026-12-06 that BN254 should be treated as
  insecure classically (https://blog.ethereum.org/en/2026/12/06/bn254-security-warning,
  seen through crypto.news only). Pairing-based curves are on the NSA
  list, which fits a discrete-log-family attack, but that is inference.
- Reuters, 2026-12-06 (via The Block): NSA weighing clearances and a
  first-look rule for AI cryptography research; Google, OpenAI and
  Anthropic reportedly paused such work. **relayed**. NYT: Anthropic's
  usage policy now bans using Claude to develop new methods of breaking
  widely used cryptography. **relayed**.
- Effect. As above; this is the item that makes classical 256-bit ECC the
  suspect. Treat the public record as "an undisclosed classical
  cryptanalytic advance, probably on elliptic curves, of unknown cost".

## Item 4: Vendor and ecosystem responses (2026-12-03 to 12-08)

| Who | What | Mark |
| --- | --- | --- |
| Chrome Security Team, 2026-12-03 | Stops trusting CA keys using ECDSA P-256 as of 2027-03-15; full-page interstitial; prefers CNSA 1.0 CAs; hybrid ML-KEM; MTCs "very early next year" | **verified** https://blog.google/security/keeping-https-connections-safe-in-chrome/ |
| Mozilla (Jackson, Schanck), 2026-12-03 | Assumes a classical break within reach of well-resourced states ("immediate but narrow threat"); X25519MLKEM768 preferred, P-384 fallback; Firefox 52 percent PQ handshakes; PQ certs only on private PKI; MTCs the path | **verified** https://blog.mozilla.org/en/mozilla/post-quantum-transition/ |
| Cloudflare "Project Quantum Leap", 2026-12-03 | Fully PQ by end of 2027 (was 2029); MTC issuance Q1 2027; PQ JWT/TLS/SSH interfaces Q2 2027; about 73 percent of human connections PQ key exchange | **verified** https://blog.cloudflare.com/project-quantum-leap/ |
| Let's Encrypt | MTC staging late 2026, production 2027 (a post of 2026-06-03); one outlet claims February 2027 GA, not confirmed | **relayed** https://letsencrypt.org/2026/06/03/pq-certs.html |
| Apple, Microsoft, AWS, Signal | Backed the statement; Apple iOS 26 PQ TLS default; Microsoft 2029 target; Signal PQXDH and SPQR | **relayed** (MacRumors, aggregators); not opened at vendor |
| OpenSSH 10.6 (2026-10-06) | `ssh-mldsa44-ed25519` on by default; WarnWeakCrypto logs non-PQ key exchange | **relayed** Help Net Security |
| Go 1.27 (2026-08-19) | `crypto/mldsa` in the standard library | **relayed** pkg.go.dev search result, not opened |
| Bitcoin developers, 2026-12-03 and 12-07 | No known concrete attack; nine devs to draft PQ proposals by end of January 2027; output type with SHRINCS and optional P-521 | **relayed** The Block, https://delvingbitcoin.org/t/design-for-a-bitcoin-cryptography-upgrade/3338 |
| Ethereum | BN254 warning; execution clients favour PQ work in Hegota | **relayed** crypto.news |

## Item 5: Quantum resource estimates, hardware and standards (context)

All of these predate the window. None changed during it.

- Gidney, RSA-2048 under 1 million noisy qubits, under a week
  (arXiv:2505.15917, 2025). **relayed** from the postquantumsecurity.org
  tracker (https://www.postquantumsecurity.org/trackers/qubit-estimates.html).
- Babbush et al. with Gidney, Drake and Boneh (Google Quantum AI),
  arXiv:2603.28846, submitted 2026-03-30: ECDLP-256 in under 1,200
  logical qubits and 90 million Toffoli gates, or under 1,450 and 70
  million; under half a million physical qubits, minutes. Preprint.
  **verified** (arXiv abstract).
- Cain, Xu, King, ... Preskill, Huang, Bluvstein (Caltech and Oratomic),
  arXiv:2603.28627, 2026-03-30: Shor with as few as 10,000
  reconfigurable atomic qubits; P-256 discrete log in days with 26,000.
  Preprint. **verified** (abstract).
- Alice & Bob (Pappalardo et al.), 2026-10-29: RSA-2048 with 22,593 cat
  qubits in 3.14 days; ECDLP-256 with 29,588 qubits in 61.8 minutes.
  IACR ePrint; company press release; I did not open the paper (the
  tracker lists it as arXiv:2610.37839, the press page names ePrint).
  Assumes fault-tolerant cat-qubit hardware that does not exist.
  **verified** (press page), paper not opened.
- Others from the tracker (preprints, **relayed**): Iceberg Quantum
  arXiv:2602.11457 (RSA-2048, under 100,000 qubits); Xue and Covey
  arXiv:2605.03951; IonQ company report (secp256k1, 19,397 physical
  qubits); Luo et al. arXiv:2607.13816.
- Hardware: Quantinuum S-1 reports 48 logical qubits from 98 physical on
  Helios (**relayed**, search snippet of an SEC filing). No factoring or
  ECDLP demonstration beyond toy sizes found.
- Google's own 2026-03-25 post sets 2029 for migration and prioritises
  authentication; **verified** (https://blog.google/innovation-and-ai/technology/safety-security/cryptography-migration-timeline/).
  Cloudflare's 2026-04-07 post says Google withheld an improved ECC
  algorithm and published a zero-knowledge proof of it; Google's blog does
  not say this, so that claim is **relayed from Cloudflare only,
  unverified**.
- NIST: IR 8547 (published 2026-10-27, per NIST's news page, **verified**
  as a listing only); the PQC page, updated 2026-12-04, says FIPS 206
  (Falcon) is still in development, and HQC (selected 2025-03-11) final
  expected 2027. No NIST statement on the lattice or AI findings found.
  https://csrc.nist.gov/Projects/post-quantum-cryptography/news
- EO 14412, signed 2026-06-22: 2030-12-31 for key establishment,
  2031-12-31 for signatures on the most sensitive systems; contractor
  rule due within 180 days (about 2026-12-19). **relayed** (summaries;
  Federal Register entry exists, not opened).

## What this changes about urgency

Confidentiality recorded today. Harvest-now-decrypt-later is now the
sharper concern, and the reason changed. Before the window, the clock was
a future quantum computer (credible resource estimates are 10,000 to
about 500,000 qubits for ECC-256, none yet built). Now there is also an
undisclosed classical result that very likely touches elliptic curves,
which the NSA, Mozilla and Valsorda read as meaning 256-bit curves may be
within reach of a well-resourced state sooner than any quantum machine.
Sessions that were protected only by X25519 or P-256 ECDH and were
recorded must be treated as at risk; the practical guidance every vendor
converged on is to deploy hybrid X25519MLKEM768 now, with P-384 as the
classical fallback. Hybrids still help, because the ML-KEM half does not
depend on the classical result and the lattice papers do not touch it
at deployed parameters. Data already recorded under classical-only keys
cannot be fixed.

Authenticity later. Signature forgery needs a live attacker at the time
of use, so the exposure is to long-lived keys and trust anchors: CA and
root keys, code-signing and update keys, long-lived JWT or API-signing
keys. If a classical ECC attack exists, ECDSA and Ed25519 forgery would
be available without a quantum computer, at a cost the rumours place
anywhere from a few million dollars to hundreds of billions per key, and
that is why Chrome acted on P-256 CA keys with a 15 March 2027 date.
Interim advice from NSA, Mozilla and Valsorda: P-384 or RSA-3072 or
RSA-4096 as a stopgap, ML-DSA for private PKI, MTCs for the public web
once available (2027). The lattice result argues against going to
ML-DSA alone for the longest-lived roots: pair it with a hash-based
scheme or a second family where the key is long-lived. None of this is
confirmed; the public facts are only that the labs found something,
governments consider it serious but not immediate, and they have not said
what.

## Not found / unverified

- The NSA press release and advisory PDF: both HTTP 403. All their
  content is relayed. The six-versus-four action count differs between
  sources.
- The NYT article directly (read only via an Inquirer repost). Anthropic's
  X post (not opened). The Anthropic lattice papers themselves (repository
  README only). The Alice & Bob paper. The Ethereum Foundation advisory
  directly. Federal Register text of EO 14412. OpenSSH 10.6 release notes.
  Go 1.27 release notes.
- The identity, cost and parameters of the AI-found weakness: not found in
  any primary source. All named curve and cost guesses are rumour.
- Any December 2026 NIST statement; any FIPS 206 draft; any HQC draft;
  any IETF or CA/Browser Forum action in the window (not searched in
  depth beyond Chrome, Mozilla, Cloudflare, Let's Encrypt).
- Any quantum factoring or ECDLP demonstration in the window, any new
  quantum resource estimate in the window, any attack on ML-KEM or ML-DSA
  other than the lattice papers: not found.
- Apple, Signal, AWS, Microsoft primary posts; BSI, ANSSI and EU roadmap
  changes: not searched or not found.
- Two web pages (crypto.news pages) contained an embedded script trying to
  install a plugin; I did not execute it.

## Sources

All read 2026-12-09 unless marked.

- https://github.com/anthropics/formal-math
- https://cirg.org/statements/1/
- https://blog.trailofbits.com/2026/12/01/answering-your-questions-about-anthropics-lattice-cryptography-results/
- https://scottaaronson.blog/?p=10405 ; ?p=10425 ; ?p=10430 ; ?p=10454
- https://www.technologyreview.com/2026/12/01/1150237/anthropics-bombshell-cryptography-breakthrough-is-kind-of-fine-actually/
- https://www.cisa.gov/news-events/news/joint-statement-recent-advances-cryptographic-and-cybersecurity-capabilities
- https://www.nsa.gov/Press-Room/Press-Releases-Statements/Press-Release-View/Article/4662430/nsa-advises-immediate-transition-to-post-quantum-cryptography-to-protect-nation/ (403)
- https://media.defense.gov/2026/Dec/01/2004039413/-1/-1/0/CSA_Immediate_Actions_Push_Toward_PQC.PDF (403)
- https://breakingdefense.com/2026/12/nsa-urges-immediate-shift-to-post-quantum-encryption-for-national-security-systems/
- https://venturebeat.com/security/nsa-cites-ai-discoveries-in-encryption-warning-as-a-cryptographer-says-the-threat-may-not-require-quantum-computers
- https://thenextweb.com/news/nsa-encryption-guidance-elliptic-curves-rsa-bitcoin
- https://www.implicator.ai/nsa-encryption-alarm-bitcoin-experts-divided/
- https://words.filippo.io/nsa-advisory/
- https://www.anthropic.com/news/joint-statement-post-quantum-cryptography
- https://www.anthropic.com/news/joint-statement-cryptography
- https://openai.com/index/joint-statement-recent-advances-cryptography/
- https://www.inquirer.com/news/nation-world/ai-national-security-break-encryption-elliptic-curve-cryptography-anthropic-openai-china-20261208.html
- https://gizmodo.com/here-are-the-best-guesses-about-the-undisclosed-encryption-flaws-found-by-anthropic-and-openai-2000849470
- https://crypto.news/openai-anthropic-elliptic-curve-cryptography-weakness/
- https://theblock.co/news/regulation/2026-12-06-nsa-weighs-restrictions-on-ai-powered-cryptography-research-as-google-openai-and-anthropic-pause-work-reuters-450823
- https://theblock.co/news/ecosystems/2026-12-08-bitcoin-developers-post-quantum-upgrade-proposal-451186
- https://blog.google/security/keeping-https-connections-safe-in-chrome/
- https://blog.mozilla.org/en/mozilla/post-quantum-transition/
- https://www.theregister.com/a/5314707
- https://blog.cloudflare.com/project-quantum-leap/
- https://blog.cloudflare.com/post-quantum-roadmap
- https://blog.google/innovation-and-ai/technology/safety-security/cryptography-migration-timeline/
- https://arxiv.org/abs/2603.28846
- https://arxiv.org/abs/2603.28627
- https://thequantuminsider.com/2026/10/29/alice-bob-22593-qubits-break-rsa-2048/
- https://www.postquantumsecurity.org/trackers/qubit-estimates.html
- https://csrc.nist.gov/Projects/post-quantum-cryptography/news
- https://letsencrypt.org/2026/06/03/pq-certs.html (search result only)
- https://helpnetsecurity.com/2026/10/07/openssh-10-6-released (search result only)
