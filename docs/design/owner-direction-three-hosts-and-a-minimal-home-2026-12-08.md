# The owner's direction: three hosts, people's own machines, and home made as small as it can be (2026-12-08)

Standing: governing | kind: wanted | settled-by: a design for hosts as peers that the owner accepts, replacing the home and site design of docs/design/multi-host-2026-12-02.md where the two disagree

## What the owner said (2026-12-08)

After a week in which the two-host work cost a twenty-hour silence of the
paper, refusals after every deploy, a computer down two and a half hours,
and days on a program to gather home's state for shipping:

"I think we agreed that a lot of maybe all of the data which is in files
for home should be in the Postgres database. What happened to that idea?"
Then, on hearing it was deferred: "it sounds better to keep the SQLite
files as SQLite rather than moving them to Postgres. And I'm thinking, does
the gigabytes of tape and content really need to travel? Like
architecturally, do we need to do that in order to get the paper to run on
Node A and publish?" And: "In other words, is the home concept itself the
problem?"

Then the direction:

"We're going to, I think, by the end of the week or so, get a third server.
And I think the point is that between those three servers, we should be
able to be resilient to downtime and, durable with respect to user data.
And then we're going to add on with the Mac, Windows, and Linux hosts, so
users can replicate their VMs on their own PC. And we'll even give users
credits, basically, for using their PC as their VM, keeping that on 24/7
and such.

But yeah, I wonder if the concept of home can just be gotten rid of
entirely or really minimized. Because the point is definitely not to be
like moving the tape back and forth between machines, per se. Like, we
should be keeping the VMs as slim as possible, and you know, we can have
like a backup of the tape as needed and also on the user's own machine if
they enable that. And we need to recognize the specialness of the paper.
And also, this is going to come back as we're going to expand to
organizational deployments where organizations will make their own auto
papers, combining the platform auto paper with their own private data
sources."

## The lead's reading (an interpretation, not the owner's words)

- The goal is not "Node A becomes home". It is: three servers that
  together survive the loss of any one, with no person's data lost; and
  later a person's own machine as one more place their computer can run.
- Home is to be removed or cut to the least that must be in one place.
- A computer's tape does not move between machines as a matter of course.
  It stays with the computer, is backed up, and may also be backed up to
  the person's own machine.
- Computers stay slim.
- The paper is a special case and is designed as one, not as an ordinary
  computer that happens to be large. Organisations will run their own
  papers, joining the platform's paper with private sources, so what is
  special about the paper must be a pattern, not a one-off.
- Sign-in and mail stay as SQLite files; the station "sessions and mail
  into PostgreSQL" is not built.

## What stops and what continues

- Stops: the one-time move of home's state into a subvolume on Node B
  (not run; the program and its test stay in their lane), the window on
  Node B, and the planned switch of home to Node A.
- Continues: the fixes for the computer left down by a deploy, the page a
  signed-in person gets when their computer is down, the publish-from-a-
  site proof on the drill computer, and the publish alarm.
- Starts: a design for hosts as peers under this direction.

## Measured the same day (home, read-only)

Tape segments 141.6 GiB, of which the paper 114.7 (81%), the owner's
computer 9.9, the drill computer 8.4, the other 26 computers 8.6 together.
Capture bodies 53.2 GiB and content objects 52.7 GiB are pools keyed by
content hash, with no split by computer in their layout.

## Rulings of the same day, on the first design review's questions

The owner, 2026-12-08: "Yes, sign and key may live on every host. Yes,
receipts may be compacted or re-derived. Yes, a personal machine may be a
writer. I don't know what the fork rule means exactly, so let's look into
what you mean by that. The nightly off-host backup is the cold tier, but
you know what we should do is, I think we can just back up the computer to
S3. We can use AWS CLI for that."

And earlier the same day: "This is not weeks of work. You have to remember
we're in agent time, not human time. once we design what needs to be done,
it's really hours to actually implement it. The hard part is figuring out
the right design. In terms of rebuilding the paper from tape, don't we have
checkpoints? Like the full tape is just meant as like a cold storage.
Really, the right architecture is not to have that on node A and node B,
whatever."

The lead's reading:

- The key that signs tape heads may be on every host that runs computers.
- Head receipts may be stored in a compact form or derived again; a
  computer's own unit does not have to carry them at today's size.
- A person's own machine may be the writer of their computer. This does
  not break the ontology's rule about forks: a forked computer is a new
  computer with its own id whose results return only by publication
  (docs/computer-ontology.md, "Naming Rules"). A person's machine running
  their computer is another realization of the same computer, which the
  ontology already allows ("the user should not have to care which
  realization serves the computer"), provided one realization writes at a
  time.
- The full tape is cold storage. The working copy of a computer is a
  current snapshot and the tail after it. The servers do not keep every
  computer's whole tape hot.
- Cold storage and a computer's backup go to object storage (S3). Which
  account, bucket and credentials, and the spending, are the owner's.
- Estimates are in agent time: the design is the hard part.

## Later the same day

The owner, 2026-12-08: "Node A should have the same configuration as Node B"
(the transcript continues "lest they concluded"; the lead reads this as
"restic included", after being told that Node A has no restic). And: "I
saved the key in my password manager."

The lead's reading: the servers are configured alike. A tool or service one
server has, the other has; a difference between them needs a stated reason.
The first case is restic on Node A. The password that encrypts the S3
backups is now held by the owner as well as on the servers. The owner also
approved the lead's use of the Mac's administrator AWS profile for three
steps only (a private bucket, a bucket-only identity for the servers, the
backup password), which were done on 2026-12-08.

## The third place is a small witness, not a third server (2026-12-08)

The owner, on finding no server stock in the region: "another idea is that
maybe we dont need a full third server, but a micro aws box for routing
plus s3 for cold storage???" and then: "This seems like a workable
architecture. And yeah, to the extent that memory and CPU become the
bottleneck, that would mean that we have many active concurrent users. And
then that's a good problem... very happy to scale up infrastructure as we
get more users." On SQLite: "this is kind of a solved problem. There's
multiple established open source methods for replicating SQLite."

The lead's reading: two servers run computers; a small rented machine
outside them watches both, witnesses a promotion, and holds a third copy of
the small sign-in and mail data; S3 holds the cold copy of everything.
Capacity is added when people use it, not before. SQLite files are copied
with an established tool where one fits, and nothing is hand-built that an
established tool does. The witness does not carry traffic.

On its size, the owner: "maybe not the absolute smallest, but a little bit
of room to grow so that we're not in a pinch immediately."
