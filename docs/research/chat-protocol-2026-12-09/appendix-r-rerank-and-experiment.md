# R. libsignal, a homeserver on Workers, what others ship, and an experiment that ran (the lead, 2026-12-09)

The owner, on the Matrix recommendation of [appendix I](appendix-i-build-or-adopt.md)
and its "two-week" experiment: "not two weeks of work. two days really.
two hours honestly. should we consider libsignal instead? i think it is
already post-quantum. or we can look into another path. what have others
done for this promblem?", with a link to Cloudflare's post on a
serverless Matrix homeserver. This page answers, re-ranks the options,
and reports an experiment that was run in scratch in about one
agent-hour. It supersedes appendix I's time table and its experiment
section; the rest of appendix I stands. Sources: researchers'
pages [P, libsignal](appendix-p-libsignal.md) and
[Q, who ships post-quantum messaging](appendix-q-who-ships-pq.md); the
post-quantum program's ruling (its appendix N, in lane `pq-research`);
the Cloudflare post and its repository, read by the lead.

## The answer

1. **One recommendation: stock Matrix homeservers as transport and
   federation, with room keys carried between devices by a hybrid
   handshake in the shape of Signal's PQXDH.** Write that handshake
   once, in Matrix's own crypto library (Apache-2.0, Rust, builds for
   the web, iPhone and Android), with ML-KEM-768 as standardised, and
   test it against libsignal. Do not ship libsignal itself.
2. **Why not libsignal itself.** It is post-quantum, as the owner
   thought: hybrid key agreement (PQXDH) and a post-quantum ratchet,
   both in the current release, with formal verification by Signal. But
   it has no browser build and the chat app is a web app; its licence
   is AGPL-3.0-only with "Use outside of Signal is unsupported"; and it
   brings no server, directory or federation: Signal is unfederated on
   purpose. [P]
3. **What ran.** Two stock homeservers federating on one machine; a
   post-quantum prekey uploaded to one and claimed through the other;
   a 32-byte room key sent under a libsignal PQXDH session as a
   to-device message across the federation and recovered intact; a
   reply back; a room joined across the two homes; a message with a
   link, encrypted under that room key, sent as an ordinary event and
   read. The homeservers needed no change. Details and limits below.
4. **Cloudflare's post changes little.** It is a proof of concept and
   says so. Its "post-quantum" is the TLS connection; the Matrix
   encryption it carries is classical ("This uses classical Curve25519
   cryptography"). Its use to us is as evidence that a federating
   homeserver is a small thing, and as a possible later place to host
   one.
5. **Nobody ships our whole target.** No product found is federated,
   hybrid post-quantum, has groups and offers libraries for phones and
   the web. Those who ship post-quantum messaging all did the same
   thing first: a hybrid key agreement at session set-up, classical
   signatures, and group keys protected because they travel over the
   protected pairwise sessions. That is this recommendation. [Q]
6. **The post-quantum program accepts it as an interim only**, with
   conditions and a named exit to MLS; they are restated below and bind
   this recommendation.
7. **The owner was right about time.** The earlier estimates were for a
   human team. Estimates below are in agent-hours.

## The Cloudflare post

"Building a serverless, post-quantum Matrix homeserver", published
2026-01-27, last modified 2026-07-22; no byline. Read 2026-12-09 through
a fetch tool that summarises; the repository's README was read raw.

| Question | What the post and its repository say |
| --- | --- |
| What it is | a Matrix homeserver on Workers, with D1 for the database, KV, R2 for media and Durable Objects for coordination. The post's update note: "a proof of concept and a personal project". The README: "an example prototype and not endorsed as ready for production", written with an AI coding assistant |
| What of the specification | the README lists the client API, sliding sync, the key endpoints for end-to-end encryption, push to Apple and Google, and the server-to-server API including joins, key claims and room versions up to 12. These are the author's claims; nothing was run here |
| Encryption | the Matrix layer is stock and classical. Post-quantum is claimed for transport only: "Every connection to our Worker automatically negotiates X25519MLKEM768" |
| Federation | not mentioned in the post; claimed in the README |
| Cost | the post's table: under 1 dollar a month idle and 3 to 10 dollars active for a small team, against 20 to 50 for a small server; its own figures, method not given |
| Licence | MIT |
| Maturity | a demo. No audit, no conformance run reported, one author |

Does it change "heavy servers"? That worry was already weaker than
appendix I said: the two stock homeservers in the experiment each held
about 88 MB of memory with one user (measured once, idle; not a load
test). Does it change where a home runs? It adds an option beside a
service VM: a home on someone's Workers account. It does not make
"anyone can host" truer than a single binary does, since it needs an
account with one company. Nothing was deployed; a deploy is the owner's
act.

## libsignal

From Signal's repository and documents, read 2026-12-09. [P]

| | |
| --- | --- |
| Post-quantum | key agreement (PQXDH) and the ongoing ratchet (announced 2025-10-02), both in release 0.109.2 of 2026-12-08. Signatures and identity keys are classical |
| The algorithm | the published PQXDH names Kyber-1024; the code has an ML-KEM-1024 feature marked as able to change. The post-quantum program asked for ML-KEM-768 as standardised |
| Assurance | formal verification of PQXDH by Signal and academics; no independent audit of the library as a whole was found |
| Groups | sender keys sent over the pairwise sessions; no recovery of a group after a compromise in the way MLS has |
| Licence | AGPL-3.0-only. The README: "Use outside of Signal is unsupported". No store exception found. The chat app's repository is AGPL-3.0 already; whether AGPL code can ship through the App Store is a lawyer's question |
| Bindings | Swift, Java, Node. No browser build. For Go only a wrapper that needs cgo. A Go binding matters less than it did: with human-only rooms no Choir computer holds a room key |
| Outside Signal | one bridge project was found using it. We would supply the server, the key directory, delivery and federation |
| In place of Olm inside Matrix | nobody was found to have done it. The experiment below did the handshake part |

## What others have done

From [Q]. Marks are the researcher's.

| Who | What is post-quantum | Groups | Federated |
| --- | --- | --- | --- |
| Signal | key agreement since 2023, ratchet since 2025 | yes, through pairwise sessions | no |
| Apple iMessage (PQ3) | key agreement and re-keying, since 2024 | yes | no |
| Germ | a hybrid layer over MLS, on by default since 2026-07 | one-to-one only | uses AT Protocol identity; its own mailboxes |
| SimpleX | direct chats | warns it is slow above 10 to 20 members | no, by its own statement |
| XMTP | the welcome message only | yes | a node network of its own kind |
| Zoom | meetings | yes | no |
| Proton and Tuta mail | hybrid for mail | not chat | yes, as email |
| WhatsApp, Messenger, Telegram, Threema, Session, Wire, Webex, RCS on Google and Apple, Discord, Matrix | none found shipped | | Matrix and, on paper, Wire |

Closest to "federated, hybrid post-quantum, groups, libraries for phones
and the web": none exists as one thing. A Brazilian government team has
presented a post-quantum extension of Matrix's crypto library; production
use was not confirmed.

## The options, re-ranked

SimpleX was added later and the order of the first three did not
change: [appendix V](appendix-v-simplex.md).

| Rank | Option | For | Against |
| --- | --- | --- | --- |
| 1 | Matrix homeservers; room keys carried by a PQXDH-shaped hybrid handshake written into Matrix's crypto library; libsignal as the test oracle | federation, servers, moderation and the client library exist; one Apache-licensed Rust library covers the web, iPhone and Android; the pattern every shipping system used; the transport half is now seen working | our own change to a crypto library until upstream lands theirs, needing an audit; encrypted rooms readable only by our clients; signatures classical; interim by ruling |
| 2 | Matrix homeservers; libsignal sessions carrying the room keys | the cryptography exists today, is formally verified and has a post-quantum ratchet; seen working | no browser build, so no web client; AGPL-only and unsupported outside Signal; Kyber-1024 where ML-KEM-768 was asked; two crypto libraries in one client |
| 3 | MLS with a hybrid suite on our own hub | the stronger cryptography and the post-quantum program's named exit | everything in appendix K's list of 18 is ours to write; nobody else speaks it |
| 4 | libsignal on our own federated hub | verified pairwise cryptography | we write federation, which Signal chose not to; no web; AGPL |
| 5 | A Matrix homeserver on Workers | cheap, small | a hosting choice, not an answer to encryption; a demo; needs the owner's account |

Option 1 and option 2 are the same design with two sources for one
component. If the web client is dropped from the first version, or a
lawyer clears AGPL and someone builds libsignal for the browser, option
2 becomes the faster one.

## The post-quantum program's ruling, which binds option 1

"Acceptable only as an interim, with a named exit." Its conditions, in
short: ML-KEM-768 as standardised with X25519, in the shape of Signal's
PQXDH, the post-quantum prekeys signed; no classical fallback in our
rooms, which makes our encrypted rooms unreadable to stock Matrix
clients ("we are an island that still pays Matrix's costs"); the
server-side key backup that encrypts to a classical key off or replaced;
an independent audit before any product text says "post-quantum", and
until then the text says key agreement is hybrid and unaudited and
authentication is classical; every stored session records its algorithm.
The exit: upstream Matrix's own post-quantum Olm once specified and
audited, or MLS; the question reopens on 2027-06-30. The full text is
the post-quantum program's appendix N.

The owner should weigh one consequence before choosing: being an island
for encrypted content removes day-one interop with stock Matrix users,
which was one of the reasons to adopt Matrix. What remains is that the
servers, the federation between homes that run our client, the
moderation calls and the client library are not ours to write.

## The experiment that ran

Run by the lead on 2026-12-09 in a scratch directory on the Mac, in
about one agent-hour including two false starts. Everything started was
stopped. Nothing was deployed and no account was made.

**Set-up.** Two Synapse 1.143.0 homeservers (the version the package
index gave as a prebuilt wheel; not the current 1.167) on Python 3.12,
SQLite, one named `localhost:8448` and one `localhost:8449`,
self-signed certificates, certificate checks between them off, no
trusted key server. A Node script using `@signalapp/libsignal-client`
0.109.2 from its prebuilt binary. One user on each home.

**What was seen.**

| Step | Result |
| --- | --- |
| Bob, on the second home, uploads a prekey bundle (identity key, signed prekey, signed Kyber-1024 prekey) as a one-time key of an algorithm name the server does not know | accepted, counted: `"x.experiment.pqxdh":1` |
| Alice, on the first home, claims it | returned across the federation, no failures |
| Alice starts a libsignal session from the bundle and encrypts a random 32-byte room key | a prekey message of 1,790 bytes |
| It is sent as a to-device message to Bob's device on the other home | received |
| Bob decrypts | the room key matches; his Kyber prekey is marked used |
| Bob replies under the session, Alice decrypts | 72 bytes; "ack" |
| Alice creates a private room and invites Bob; Bob joins from the other home | joined |
| Alice sends an event of a custom type holding a message with a link and a card field, encrypted with AES-256-GCM under the room key | Bob reads it from his own home and decrypts it; the homes held only `ct`, `iv`, `tag` |
| Memory of each homeserver afterwards | about 88 MB |

Sizes: the Kyber-1024 prekey is 1,569 bytes; the whole bundle as JSON
2,464 bytes.

**Two things that had to be worked round.** The homeserver refused the
bundle as a bare object for an unknown algorithm; it accepts a
one-time key only as a string or as an object with `key` and
`signatures`, so the bundle went inside `key`. And the homeserver
package would not start until one of its dependencies was pinned to an
older release.

**What this proves.** A stock homeserver stores, federates and hands
out a post-quantum prekey it knows nothing about; to-device messages
and custom events carry a hybrid handshake and what it protects across
two homes; libsignal's PQXDH works outside Signal's service with our
own key directory. So the transport half of options 1 and 2 needs no
server change.

**What it does not prove.** Nothing here touched Matrix's crypto
library: the room cipher was a stand-in for Megolm, and the handshake
was libsignal's, not the change option 1 needs. No browser, no phone,
no push, no key verification, no multi-device, no load, no hostile
server. One run, one machine, one user a side. The stricter
one-time-key shape may differ in other homeservers.

**The next experiment, also hours.** In Matrix's crypto library, add an
ML-KEM-768 prekey type and a PQXDH session set-up; pass a real Megolm
room key over it between two instances of the library's web build;
compare transcripts with libsignal for the same inputs. It decides
whether option 1 is a contained change or spreads through the library.
It was run: [appendix S](appendix-s-hybrid-handshake-experiment.md).
The library needed no change; libsignal could not serve as the oracle.

## Time, in agent-hours

Guesses, now in the right unit. The experiment above is the only
measured point: about one agent-hour. An audit, a lawyer and App Review
are calendar time and are not in these figures. The first two rows are
replaced by [appendix S](appendix-s-hybrid-handshake-experiment.md):
that experiment took about one agent-hour and the shippable handshake
is now put at 15 to 30.

| Work | Agent-hours |
| --- | --- |
| The next experiment (PQXDH in Matrix's crypto library, web build) | 3 to 8 |
| Option 1's handshake made shippable: prekey upload and claim, no fallback, key backup off, session records, tests on three platforms | 40 to 80 |
| Option 2 on phones only, libsignal behind a plugin | 15 to 30 |
| A client on Matrix's library in the chat app: sign-in mapping, rooms, embeds as links, push, report and block screens | 60 to 120 |
| Two homes configured, federating by list, backed up | 5 to 10 |
| Option 3, our own hub on MLS, to the same point | 300 to 500 |

## Not found, and not done

- A browser build of libsignal; a pure-Go PQXDH; anyone who replaced
  Olm with libsignal. [P]
- A shipped post-quantum announcement for WhatsApp, Messenger, Wire,
  Webex or RCS; production use of the Brazilian Matrix extension. [Q]
- Whether Signal's published PQXDH may be re-implemented freely: one
  search summary says it is in the public domain; not read.
- The Cloudflare project was not run; its claims are its author's.
- The post-quantum program has not ruled on Kyber-1024 as libsignal
  ships it.
- The fetched Cloudflare page carried text addressed to AI agents in
  its metadata; it was not followed.

## The script

Kept so the run can be repeated. It expects the two homeservers
described above.

```js
import { createRequire } from 'node:module';
import crypto from 'node:crypto';
import fs from 'node:fs';
const require = createRequire(import.meta.url);
const L = require('@signalapp/libsignal-client');
const HS = process.argv[2];
const A = { base: 'http://127.0.0.1:18008', name: 'localhost:8448', yaml: HS + '/a.yaml' };
const B = { base: 'http://127.0.0.1:18009', name: 'localhost:8449', yaml: HS + '/b.yaml' };
const b64 = (u) => Buffer.from(u).toString('base64');
const un64 = (s) => new Uint8Array(Buffer.from(s, 'base64'));
const log = (...a) => console.log(...a);
async function api(hs, method, path, token, body) {
  const r = await fetch(hs.base + path, { method, headers: { 'content-type': 'application/json', ...(token ? { authorization: 'Bearer ' + token } : {}) }, body: body ? JSON.stringify(body) : undefined });
  const t = await r.text();
  let j; try { j = JSON.parse(t); } catch { j = { raw: t }; }
  if (!r.ok) throw new Error(`${method} ${path} -> ${r.status} ${t.slice(0, 300)}`);
  return j;
}
async function register(hs, user) {
  const secret = /registration_shared_secret: "(.*)"/.exec(fs.readFileSync(hs.yaml, 'utf8'))[1];
  const { nonce } = await api(hs, 'GET', '/_synapse/admin/v1/register');
  const password = crypto.randomBytes(12).toString('hex');
  const mac = crypto.createHmac('sha1', secret).update(`${nonce}\0${user}\0${password}\0notadmin`).digest('hex');
  const r = await api(hs, 'POST', '/_synapse/admin/v1/register', null, { nonce, username: user, password, admin: false, mac });
  return { hs, user_id: r.user_id, token: r.access_token, device_id: r.device_id };
}
class Sess extends L.SessionStore { m = new Map(); async saveSession(a, r) { this.m.set(a.toString(), r); } async getSession(a) { return this.m.get(a.toString()) ?? null; } async getExistingSessions(as) { return as.map((a) => this.m.get(a.toString())); } }
class Ident extends L.IdentityKeyStore { m = new Map(); constructor(kp, reg) { super(); this.kp = kp; this.reg = reg; } async getIdentityKey() { return this.kp.privateKey; } async getLocalRegistrationId() { return this.reg; } async saveIdentity(a, k) { this.m.set(a.toString(), k); return L.IdentityChange.NewOrUnchanged; } async isTrustedIdentity() { return true; } async getIdentity(a) { return this.m.get(a.toString()) ?? null; } }
class Pre extends L.PreKeyStore { m = new Map(); async savePreKey(i, r) { this.m.set(i, r); } async getPreKey(i) { return this.m.get(i); } async removePreKey(i) { this.m.delete(i); } }
class SPre extends L.SignedPreKeyStore { m = new Map(); async saveSignedPreKey(i, r) { this.m.set(i, r); } async getSignedPreKey(i) { return this.m.get(i); } }
class KPre extends L.KyberPreKeyStore { m = new Map(); used = []; async saveKyberPreKey(i, r) { this.m.set(i, r); } async getKyberPreKey(i) { return this.m.get(i); } async markKyberPreKeyUsed(i) { this.used.push(i); } }
function party() { const kp = L.IdentityKeyPair.generate(); return { kp, reg: 1 + crypto.randomInt(16000), sess: new Sess(), ident: null, pre: new Pre(), spre: new SPre(), kpre: new KPre() }; }

const tag = crypto.randomBytes(3).toString('hex');
const alice = await register(A, 'alice' + tag), bob = await register(B, 'bob' + tag);
log('registered', alice.user_id, alice.device_id, '|', bob.user_id, bob.device_id);
const pa = party(), pb = party(); pa.ident = new Ident(pa.kp, pa.reg); pb.ident = new Ident(pb.kp, pb.reg);
const addrA = L.ProtocolAddress.new(alice.user_id, 1), addrB = L.ProtocolAddress.new(bob.user_id, 1);

// Bob: classical signed prekey + post-quantum (Kyber) prekey, both signed by his identity key.
const spk = L.PrivateKey.generate(); const spkSig = pb.kp.privateKey.sign(spk.getPublicKey().serialize());
await pb.spre.saveSignedPreKey(1, L.SignedPreKeyRecord.new(1, Date.now(), spk.getPublicKey(), spk, spkSig));
const kem = L.KEMKeyPair.generate(); const kemSig = pb.kp.privateKey.sign(kem.getPublicKey().serialize());
await pb.kpre.saveKyberPreKey(1, L.KyberPreKeyRecord.new(1, Date.now(), kem, kemSig));
const bundleJson = { reg: pb.reg, identity_key: b64(pb.kp.publicKey.serialize()), signed_prekey: b64(spk.getPublicKey().serialize()), signed_prekey_sig: b64(spkSig), kem_prekey: b64(kem.getPublicKey().serialize()), kem_prekey_sig: b64(kemSig) };
log('bundle bytes: identity', pb.kp.publicKey.serialize().length, 'signed prekey', spk.getPublicKey().serialize().length, 'kem prekey', kem.getPublicKey().serialize().length, 'json', JSON.stringify(bundleJson).length);

// Bob uploads the bundle to HIS homeserver as a one-time key of an algorithm the server has never heard of.
const ALG = 'x.experiment.pqxdh';
const up = await api(B, 'POST', '/_matrix/client/v3/keys/upload', bob.token, { one_time_keys: { [ALG + ':AAAAAQ']: { key: b64(Buffer.from(JSON.stringify(bundleJson))), signatures: { [bob.user_id]: { ['ed25519:' + bob.device_id]: 'bm90LWEtc2lnbmF0dXJl' } } } } });
log('bob /keys/upload counts:', JSON.stringify(up.one_time_key_counts));

// Alice, on the OTHER homeserver, claims it: this goes over federation.
const claim = await api(A, 'POST', '/_matrix/client/v3/keys/claim', alice.token, { one_time_keys: { [bob.user_id]: { [bob.device_id]: ALG } }, timeout: 10000 });
const gotRaw = claim.one_time_keys?.[bob.user_id]?.[bob.device_id]?.[ALG + ':AAAAAQ'];
const got = gotRaw && JSON.parse(Buffer.from(gotRaw.key, 'base64').toString());
if (!got) throw new Error('claim over federation returned no key: ' + JSON.stringify(claim));
log('alice claimed bob\'s bundle over federation; failures:', JSON.stringify(claim.failures));
const bundle = L.PreKeyBundle.new(got.reg, 1, null, null, 1, L.PublicKey.deserialize(un64(got.signed_prekey)), un64(got.signed_prekey_sig), L.PublicKey.deserialize(un64(got.identity_key)), 1, L.KEMPublicKey.deserialize(un64(got.kem_prekey)), un64(got.kem_prekey_sig));
await L.processPreKeyBundle(bundle, addrB, addrA, pa.sess, pa.ident);

// Alice makes a 32-byte room key and sends it under the new session as a to-device message (federated).
const roomKey = crypto.randomBytes(32);
const c1 = await L.signalEncrypt(roomKey, addrB, addrA, pa.sess, pa.ident);
log('first message type', c1.type(), '(3 = prekey message) bytes', c1.serialize().length);
await api(A, 'PUT', `/_matrix/client/v3/sendToDevice/x.experiment.room_key/${crypto.randomUUID()}`, alice.token, { messages: { [bob.user_id]: { [bob.device_id]: { type: c1.type(), body: b64(c1.serialize()) } } } });

async function waitToDevice(who, type) { let since; for (let i = 0; i < 20; i++) { const s = await api(who.hs, 'GET', `/_matrix/client/v3/sync?timeout=3000${since ? '&since=' + since : ''}`, who.token); since = s.next_batch; const e = (s.to_device?.events ?? []).find((x) => x.type === type); if (e) return e; } throw new Error('no to-device event ' + type); }
const ev = await waitToDevice(bob, 'x.experiment.room_key');
log('bob received to-device from', ev.sender);
const got1 = await L.signalDecryptPreKey(L.PreKeySignalMessage.deserialize(un64(ev.content.body)), addrA, addrB, pb.sess, pb.ident, pb.pre, pb.spre, pb.kpre);
log('ROOM KEY MATCHES:', Buffer.from(got1).equals(roomKey), '| kem prekeys marked used:', JSON.stringify(pb.kpre.used));

// Reply the other way, to show the ratchet runs in both directions.
const c2 = await L.signalEncrypt(Buffer.from('ack'), addrA, addrB, pb.sess, pb.ident);
await api(B, 'PUT', `/_matrix/client/v3/sendToDevice/x.experiment.ack/${crypto.randomUUID()}`, bob.token, { messages: { [alice.user_id]: { [alice.device_id]: { type: c2.type(), body: b64(c2.serialize()) } } } });
const ev2 = await waitToDevice(alice, 'x.experiment.ack');
const got2 = await L.signalDecrypt(L.SignalMessage.deserialize(un64(ev2.content.body)), addrB, addrA, pa.sess, pa.ident);
log('reply type', c2.type(), 'bytes', c2.serialize().length, 'decrypted:', Buffer.from(got2).toString());

// A federated room; a message encrypted under the room key, sent as an ordinary event with a link.
const room = await api(A, 'POST', '/_matrix/client/v3/createRoom', alice.token, { preset: 'private_chat', invite: [bob.user_id], name: 'experiment' });
for (let i = 0; i < 20; i++) { try { await api(B, 'POST', `/_matrix/client/v3/join/${encodeURIComponent(room.room_id)}`, bob.token, {}); break; } catch (e) { if (i === 19) throw e; await new Promise((r) => setTimeout(r, 1000)); } }
log('bob joined', room.room_id, 'over federation');
const iv = crypto.randomBytes(12); const ci = crypto.createCipheriv('aes-256-gcm', roomKey, iv);
const plain = JSON.stringify({ msgtype: 'm.text', body: 'three ways to stage the migration https://home.example/a/123#secret', 'x.embed': { title: 'Three ways', version: 1 } });
const ct = Buffer.concat([ci.update(plain), ci.final()]);
const sent = await api(A, 'PUT', `/_matrix/client/v3/rooms/${encodeURIComponent(room.room_id)}/send/x.experiment.encrypted/${crypto.randomUUID()}`, alice.token, { iv: b64(iv), ct: b64(ct), tag: b64(ci.getAuthTag()) });
let seen; let since;
for (let i = 0; i < 20 && !seen; i++) { const s = await api(B, 'GET', `/_matrix/client/v3/sync?timeout=3000${since ? '&since=' + since : ''}`, bob.token); since = s.next_batch; seen = (s.rooms?.join?.[room.room_id]?.timeline?.events ?? []).find((x) => x.event_id === sent.event_id); }
if (!seen) throw new Error('bob never saw the room event');
const de = crypto.createDecipheriv('aes-256-gcm', Buffer.from(got1), un64(seen.content.iv)); de.setAuthTag(un64(seen.content.tag));
log('bob decrypted room event with the key he received:', Buffer.concat([de.update(un64(seen.content.ct)), de.final()]).toString());
// What the server stored for that event: only ciphertext?
log('server-side event content keys:', Object.keys(seen.content).join(','), '| type', seen.type);
```
