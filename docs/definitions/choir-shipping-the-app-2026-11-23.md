---
definition_version: 7
readiness: reviewed
authority: 'the owner, 2026-11-23: "i just renewed my apple developer account. so, another new mission is doing our app store/testflight application... we need to do this and also make screenshots and video previews... and improve the onboarding (voice onboarding as mentioned above) and explanatory materials for the apple reviewers"; "you should be able to make an account (which also applies to choir.news) first inside autoradio app. so, we may have a list of things to do like this before we can ship".'
review:
  reviewer: none (an intention recorded from the owner's words; reviewed before it becomes executable)
  frozen_ref: none
  verdict: none
start:
  captured_at: 2026-11-23T22:02Z
  source:
    canonical_ref: origin/main bcea7eefd
    deploy_identity: staging and the paper on a2ba96767
  what_is_true_now:
  - The app has never been submitted. The owner's developer account was renewed on 2026-11-23.
  - The app signs in to an existing account (the device flow); it creates none and has no in-app account deletion.
  - 'Signed out, the paper reads and the radio reads the public front page aloud: built, proven on a simulator, not seen by the owner on a phone.'
  - 'Research of 2026-11-23 (docs/research/app-store-automation-2026-11-23.md, read from Apple''s and the tools'' own pages that day): the first submission is mostly automatable; a person must sign agreements, do tax and banking, create the app record and the API key and enter the privacy label. Its ranked rejection risks: a reviewer who cannot sign in; no in-app account deletion; spoken requests reaching a third-party model without consent; completeness; model downloads.'
  - 'unknown: whether Exact''s archive passes Apple''s processing (never uploaded); how Exact sets the version and build number on iOS.'
  - '2026-11-23 evening: the owner signed in to Xcode with the renewed account. On the Mac: a development identity and a wildcard development profile for the paid team (S47GERGJZ3, to 2027-11-23) that covers the owner''s phone. No Apple Distribution identity yet, and no App Store profile.'
  - '2026-11-23T22:24Z: the development build "Autoradio 1" (news.choir.autoradio.lab.one, the same code as before, dcc56f2cd) is on the owner''s phone signed by the paid team; iOS refused the upgrade across teams, so that app alone was removed and installed again and starts signed out. The first app was not touched.'
  - '2026-11-23T22:50Z: the owner registered the bundle id news.choir.autoradio (Associated Domains enabled, nothing else), created the app record "Autoradio 1" in App Store Connect, an API key (the file is outside the repo) and an Apple Distribution certificate, which is on the Mac. The feedback address and the reviewer''s contact number are kept outside the repo. Still needed from the owner: the API key''s issuer id.'
  - '2026-11-23 late: the owner gave the API key''s issuer id; the key reads the app record and the bundle id through Apple''s API. The lead created the App Store provisioning profile "Autoradio 1 App Store" for news.choir.autoradio through the API (active, to 2027-11-23, tied to the distribution certificate); the profile file, the key, the ids and the contact details are in a folder outside the repo. Signing material for an upload is complete.'
finish:
  deliver: Autoradio is on TestFlight for testers and then in the App Store, with a release an agent can run end to end except where Apple requires a person.
  artifact: an app record, a build accepted by Apple's processing, internal then external TestFlight groups, a submitted version with screenshots, previews and review notes, and a release script with its metadata as files in the repo
  acceptance:
  - action: upload a build from main
    proves: Exact's archive passes Apple's processing
    evidence_class: Apple's processing result
  - action: a new person installs from TestFlight, hears the radio signed out, creates an account in the app and deletes it
    proves: the first run, in-app creation and in-app deletion work for a stranger
    evidence_class: device drive and the owner's verdict
  - action: Apple's review of the first version
    proves: the submission is accepted
    evidence_class: Apple's verdict
  - action: ship an update by the release script
    proves: an update needs no person except where Apple requires one
    evidence_class: a second accepted version
  rollback: each station is a commit that reverts
  landing:
    required: true
    environment: staging and the owner's phone where the station touches the app
    required_receipts:
    - pushed_commit
    - ci
    - deploy
    - deployed_acceptance
value:
  better_means: the time and human minutes from a commit on main to that build in a tester's hands falls, and the first review passes
  goodharting_would_be: screenshots of features that do not work; review notes that describe an app we have not built; a reviewer path that is a hidden switch; shipping the lab build
homotopy:
  realism_axis: external TestFlight first (beta review), then the App Store; the same build and scripts at each step
boundaries:
  mutation_class: yellow for release scripts and metadata; orange for app behaviour; red for account creation, deletion and sign-in
  authority_sources:
  - the owner's words in docs/design/design-session-2026-11-23.md; CLAUDE.md
  owner_rulings:
  - decision: an account is created inside the app and is the same account as on choir.news
    said: you should be able to make an account (which also applies to choir.news) first inside autoradio app
    'on': '2026-11-23'
  - decision: the paper and the radio work signed out
    said: and yes, autopaper and autoradio should work logged out
    'on': '2026-11-23'
  - decision: signed out is listening only; asking prompts sign-in or sign-up
    said: logged out should be listening only. if you ask it should prompt you to log in/ sign up
    'on': '2026-11-23'
  - decision: screenshots, preview videos, better onboarding and reviewer materials are part of this mission
    said: we need to do this and also make screenshots and video previews... and improve the onboarding (voice onboarding as mentioned above) and explanatory materials for the apple reviewers
    'on': '2026-11-23'
  - decision: several slim simulators may run at once
    said: the one-simulator rule came before we started using simslim. we can do multiple simulators now if they are slim
    'on': '2026-11-23'
  - decision: external TestFlight as soon as possible; internal TestFlight is not a goal, only the upload it shares
    said: idc about internal testflight. i want external testflight asap. internal testflight is just for the dev team, which is just me
    'on': '2026-11-23'
  - decision: 'bundle ids are in the news.choir family; the lead''s reading: the production id is news.choir.autoradio unless the owner names another before the app record is made'
    said: we should use news.choir
    'on': '2026-11-23'
  - decision: Autoradio 1's development build moves to the paid team
    said: yes, move autoradio 1 to the paid team
    'on': '2026-11-23'
  - decision: the app's name is Autoradio 1
    said: i have chosen the name Autoradio 1 btw (i like "A1" vs "AI" as it has slang connotations of trust and it implies there will be Autoradios 2..n which i expect competition)
    'on': '2026-11-23'
  - decision: 'Apple''s requirements are met before applying: an account made inside the app and deleted inside the app come first (this settles Q6)'
    said: we should prioritize making all the apple requirements like in-app account creation and account deletion before we apply. gotta put your best foot forward
    'on': '2026-11-23'
  - decision: this mission goes first in the metamission; other work continues while Apple reviews
    said: metamission wise, we can prioritize this, as we will have a couple days to wait on apples review. we will be busy working during that time
    'on': '2026-11-23'
  - decision: a new privacy policy is written; the owner reads it, the screenshots and the descriptions before anything is submitted
    said: yes, we need to make a new privacy policy. ill need to read that in addition to seeing the screenshots and descriptions you make
    'on': '2026-11-23'
  - decision: CarPlay is a priority once the iPhone app is on TestFlight
    said: i didnt select any capability requests but yes, carplay is a priority once we get ios working on testflight
    'on': '2026-11-23'
  - decision: ship tomorrow; the designs are completed tonight and the work is done overnight
    said: we can ship tomorrow. the security sensitive work can be done quickly enough. tonight, before i go to bed, we will complete all the needed designs. theres no need for this to take 5-8 days. we can do it all overnight
    'on': '2026-11-23'
  - decision: 'deletion: takes are removed, stories are kept with the author detached; access is revoked at once and the irreversible purge waits 72 hours, cancelled by signing in; a deletion receipt and 30 days of abuse logs are retained'
    said: for the 3 decisions for deletion, i agree with defaults
    'on': '2026-11-23'
  - decision: every new account gets a computer, with 2 GB of memory; unused computers hibernate; usage is watched and sign-up is turned off when the host reaches its limit, then the owner adds infrastructure
    said: All new accounts get a computer. but we can do 2gb ram. remember, unused accounts dont cost ram. they get hibernated. and we will monitor usage and turn off signup once we hit limits. then i will get more infra
    'on': '2026-11-23'
  - decision: 'one app: what ships is the app the owner uses, with every page; whatever is untested is tested and fixed, not left out (this settles the question of version 1''s contents)'
    said: we should ship the same app we are using. if something is untested we need to test it and fix it as needed. we shouldnt have a separate build for what we ship. too confusing
    'on': '2026-11-23'
  - decision: account creation and sign-in are native passkey screens in the app; no code and no sign-in sheet
    said: the sign in sheet is totally wrong though. we shuold have native passkey account creation and sign in. no "code". this is a priority
    'on': '2026-11-23'
  - decision: model downloads in onboarding come after the person consents
    said: the audio model downloads in the onboarding should be after user consent btw
    'on': '2026-11-23'
  - decision: '"native" passkeys means the platform passkey screen reached through Exact, the whole flow written in Exact, no new Swift'
    said: by native, i mean exact
    'on': '2026-11-23'
  - decision: the rest of the Exact cutover (all Swift that is not voice) is done overnight with the shipping work; the owner does QA on the phone on 2026-11-24 and then the build is submitted
    said: we should get all this converted to exact overnight as well. i do want to prioritize this. its been dragging for too long. then tomorrow i will do qa on phone and we will submit to app store connect
    'on': '2026-11-23'
  - decision: during the beta every account is free tier and the policy and consent say plainly that model providers may train on what people send; a paid tier with more protections comes later
    said: during beta, all users are free tier. yes, we should expect model providers to train on user data. we will have a paid tier with more protections later
    'on': '2026-11-23'
  - decision: minimum age 16
    said: min age 16
    'on': '2026-11-23'
  - decision: the publisher is Choir Harmonic Intelligence Platform, Inc.; the owner gave the postal address for the policy (written in docs/ship/privacy-policy.md)
    said: and my address is Choir Harmonic Intelligence Platform ...
    'on': '2026-11-23'
  - decision: 'the app''s key and other secrets are kept through Exact''s own Keychain storage; the lead read Exact at the pin: Keychain storage is covered, ciphers are not (digests and ECDSA only)'
    said: research what exact provides for the keychain and crypto... i think it covers that
    'on': '2026-11-23'
  - decision: the downloaded voice models (hearing and speaking) are needed, not optional; they come from Hugging Face and will be replaced as better ones appear; Apple's built-in recogniser and voice are not good enough
    said: yes, we do need to download the "optional" voice model downloads. from hugging face. we will keep updating the models as better ones come. apple builtin recognizer and voice isnt good enough
    'on': '2026-11-24'
  - decision: the mail seal is removed; mail is stored on the phone's disk
    said: yes, get rid of mail seal. i do want mail stored on phone's disk
    'on': '2026-11-24'
  - decision: one current privacy policy; older copies removed and links point to it
    said: the older ones should be removed so its only one current one and they link to it appropriately
    'on': '2026-11-24'
  - decision: no separate consent screen before the first request; the agreement is at account creation
    said: we dont need such a before the radio answers consent screen. thats not industry standard
    'on': '2026-11-24'
  - decision: 'the policy''s contact address is the 000 mailbox on choir.news; territories, price and the server log period are left to the lead (defaults: free, United States first; 30 days)'
    said: for these, idk
    'on': '2026-11-24'
  - decision: the policy does not name Apple's recogniser; its use today is a bug and the downloaded speech models are meant to run; the server is in the United States; the owner is the sole operator of the server
    said: we are only using that currently because of a coding bug. (we shuold be using fluid speech mini etc) ... the ovh server is in the us ... i am sole operator of server
    'on': '2026-11-24'
  - decision: a demo account is made for Apple's reviewers
    said: yes, we should make a demo account as well
    'on': '2026-11-24'
  - decision: 'territories and price: United States only, free'
    said: we dont need per-account bounds yet, just good monitoring of usage. we will invite friendly users. otherwise i agree with your recommendations 1-7
    'on': '2026-11-24'
  - decision: the upload tool is our own script against the App Store Connect API; no third-party CLI
    said: we dont need per-account bounds yet, just good monitoring of usage. we will invite friendly users. otherwise i agree with your recommendations 1-7
    'on': '2026-11-24'
  - decision: no per-account bound on paid model and search spend yet; usage per account is monitored, and the first testers are friendly invitees
    said: we dont need per-account bounds yet, just good monitoring of usage. we will invite friendly users. otherwise i agree with your recommendations 1-7
    'on': '2026-11-24'
  - decision: server log retention of 30 days is enforced on the host before the privacy policy is published
    said: we dont need per-account bounds yet, just good monitoring of usage. we will invite friendly users. otherwise i agree with your recommendations 1-7
    'on': '2026-11-24'
  - decision: 'the automated-test accounts and the six hand-test accounts are deleted; kept: the owner''s, the one gmail account, b@c.com and d@e.com. Lead''s constraint, not the owner''s words: no account that owns a computer is deleted (one example.com address owns the 58 GiB computer), and the deletion runs through a reviewed operator command, never by hand on Node B'
    said: we dont need per-account bounds yet, just good monitoring of usage. we will invite friendly users. otherwise i agree with your recommendations 1-7
    'on': '2026-11-24'
  - decision: applying to App Review within 24 hours (by about 2026-11-25T02:30Z) is a win; reviews sending lanes back is the reviews working correctly
    said: and yes, the reviews are working correctly. i think we will make great progress though. many hours from now to application. if we apply to app review in 24 hours thats a win
    'on': '2026-11-24'
  must_preserve:
  - sending a build to testers and submitting to Apple are the owner's acts until the owner delegates them in words
  - signing keys and API keys never enter the repo or an agent's output; key files are passed by path
  - no automation through Apple's private web session
  - the owner's current app is never reinstalled or refreshed without the owner's word
  - 'no switches: the reviewer''s way in is the signed-out radio everyone gets'
  excluded:
  - Android's store (M4)
  - paid tiers and in-app purchase
stations:
- id: P0
  name: The owner's account steps
  scope: 'done by the owner on 2026-11-23: the bundle id, the app record, the API key and its issuer id, the distribution certificate; the App Store profile made by the lead through the API'
  class: green
  review: none
  depends_on: []
  status: proved
- id: P1
  name: A build Apple accepts
  scope: the release build with no lab or trace pages, its version and build number set, uploaded; the first proof that Exact's archive passes Apple's processing. The upload is the same for internal and external; no internal group is a goal. Lane store-build was sent back by both review seats on 2026-11-23 (a lower-level build script let a development build take the production id); fixes in progress, then re-review
  class: yellow for scripts; orange for the build's contents
  review: one seat
  depends_on:
  - P0
  status: working
  lane: lane/store-build
- id: P2
  name: The first run, signed out
  scope: open the app and hear the public paper at once, never blank and never waiting; asking prompts sign-in or sign-up. Lane radio-first-run
  class: orange
  review: one seat
  depends_on: []
  status: working
  lane: lane/onboard-consent
- id: P3
  name: Native passkey account creation and sign-in, and account deletion in the app
  scope: creation and sign-in by the platform's passkey screen through Exact's passkeys package, the associated-domains file served by choir.news, a server route that gives the phone its key from a passkey ceremony; the device-code flow leaves the app. Deletion started in the app with a fresh passkey assertion, on the defaults the owner accepted. Lanes native-passkey and account-delete
  class: red
  review: two seats
  depends_on: []
  status: working
  lane: lane/native-passkey and lane/account-delete
- id: P4
  name: Consent, permissions and models
  scope: one consent at account creation covering what is sent to models on our servers and to outside providers; model files downloaded only after consent, sizes stated; the microphone asked only when a signed-in listener turns voice on, and closed when the screen locks; voice turn audio on the phone pruned. Lane onboard-consent
  class: orange
  review: one seat
  depends_on: []
  status: working
  lane: lane/onboard-consent
- id: P5
  name: Spoken onboarding
  scope: 'with the voice track (V7): the listener says what they are interested in'
  class: orange
  review: one seat
  depends_on:
  - 'M6: V7'
  status: working
  lane: lane/onboard-consent
- id: P6
  name: Screenshots, previews and the reviewer's notes
  scope: scripted slim-simulator runs with seeded content, captured at Apple's current sizes, previews of captured footage only, the review notes and a short walk-through; with a new privacy policy, the privacy label answers and the store texts, drafted for the owner to read
  class: yellow
  review: none
  depends_on:
  - P2
  status: working
- id: P7
  name: External testers, as soon as possible
  scope: 'beta review passed and a testers group with a public link; the beta description, feedback contact, review information and what-to-test notes. On the owner''s word nothing is submitted until Apple''s requirements are met: the signed-out radio, an account made and deleted in the app, consent and permissions, and a privacy policy, screenshots and descriptions the owner has read'
  class: yellow
  review: none
  depends_on:
  - P0
  - P1
  - P2
  - P3
  - P4
  - P6
  status: pending
- id: P8
  name: The first version submitted
  scope: metadata as files, age rating, export answer, submission; a rejection is answered and recorded
  class: yellow
  review: none
  depends_on:
  - P6
  - P7
  status: pending
- id: P9
  name: The release an agent runs
  scope: version and build numbers, change log to what's new, upload, groups, submission, phased release, reading crashes and feedback
  class: yellow
  review: one seat
  depends_on:
  - P8
  status: pending
- id: P10
  name: Computers for many testers
  scope: a new account's computer has 2 GB of memory; idle computers hibernate; a reading of host capacity (memory, disk, running and hibernated computers, sign-ups a day) the owner can see; sign-up closes at an owner-set number of accounts and says so plainly. Lane tester-capacity
  class: red (vmctl and auth)
  review: two seats
  depends_on: []
  status: working
  lane: lane/tester-capacity
- id: P11
  name: The rest of the Exact cutover, before the first build
  scope: 'the radio run sheet, queue and player flip to the shared runtime (lane exact-flip-player); every other non-voice Swift file ported or deleted (lane exact-rest). Measured before: 49 files, 5,844 lines of Swift that is not voice. This is mission M1''s remaining work, done here because the owner wants testers to get the shared app'
  class: orange
  review: one seat each
  depends_on: []
  status: working
  lane: lane/exact-rest
- id: P12
  name: A demo account for Apple's reviewers
  scope: one designated account, a user name and password exchanged for a narrow key for that account only, a user name typed in the sign-in screen's email field (a password field then appears; no separate link), a runbook. Lane demo-account, on top of native-passkey
  class: red (auth)
  review: two seats
  depends_on:
  - P3
  status: working
  lane: lane/demo-account
- id: P13
  name: Test accounts deleted and usage watched
  scope: a reviewed operator command deletes the automated-test and hand-test accounts (never one that owns a computer; the owner's, the one gmail, b@c and d@e stay); a per-account usage view replaces a spend bound for friendly testers
  class: black for the delete; orange for the view
  review: two seats and the owner for the delete
  depends_on:
  - P10
  status: pending
- id: P14
  name: Thirty days of host logs, enforced
  scope: the host keeps abuse logs for 30 days and no longer, set and verified, before the privacy policy that says so is published
  class: orange
  review: one seat
  depends_on: []
  status: pending
decisions_for_the_owner: []
now:
  status: checkpoint_incomplete
  closed_on: 2026-12-01
  closed_note: 'Autoradio 1 was approved for the App Store on 2026-11-25 with account deletion, passkey sign-in, a reviewer account and the support page (ed89268fa and the store-build commits). Testers (P7) and the agent-run release (P9) are not built; whether the log retention job and the unproved-accounts purge ever ran on the host was not determined. Audit: docs/evidence/old-missions-audit-2026-12-01.md. The rest of this card is as it stood before the audit.'
  as_of: 2026-11-24T02:21Z
  slice: 'landed: the association file (caf05a3cc) and the player lane (255007456). In review or review fixes: native-passkey (a race in register/finish), tester-capacity (4 GiB computers), account-delete (both seats sent back), store-build (approach changed: one route and a judged artifact), onboard-consent (five blocking), exact-rest (re-review), voice-default. The owner''s win line: apply to App Review by about 2026-11-25T02:30Z'
  source_ref: origin/main bcea7eefd
  deploy_identity: staging on a2ba96767
  candidate: none
  believed_state: signing material is complete; the release build is in review (sent back once); nothing is uploaded
  main_uncertainty: whether Exact's archive passes Apple's processing, and what a reviewer makes of AI-written news
  next_observation: the three agents' reports; the first upload's processing result
  blocker: none
  next_action: 'land each lane as its review accepts, one at a time with its deployed proof: capacity, passkey, voice-default, onboarding, exact-rest, demo account, account deletion, store build; then merge into the build tree, one native build, install on the owner''s phone with the QA list, first archive and upload; submission is the owner''s act'
operating_notes:
- The before-we-ship list is kept in docs/design/design-session-2026-11-23.md until this file is executable; then it lives here as stations.
receipts:
- docs/design/design-session-2026-11-23.md
- docs/research/app-store-automation-2026-11-23.md
---

# Shipping the app: TestFlight and the App Store

Standing: governing | kind: wanted | settled-by: owner 2026-11-23, quoted in this file's authority field (line 4); live in docs/archive/ACTIVE.md

Track T5. The owner renewed the developer account. This mission takes the app to testers and then to the store, and holds the list of things that must be true before it ships: the radio signed out, an account made and deleted inside the app, consent and permissions asked at the right moment, and materials a reviewer can follow.
