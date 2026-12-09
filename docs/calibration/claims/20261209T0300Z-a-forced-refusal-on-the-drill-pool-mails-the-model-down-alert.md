---
id: 20261209T0300Z-a-forced-refusal-on-the-drill-pool-mails-the-model-down-alert
recorded: 2026-12-09T03:00Z
who: builder
kind: deployed-proof
p: 0.6
settle_by: 2026-12-11T12:00Z
evidence_source: on staging, within 24 h of the deploy of the model supply alerts, a catalogued model of a drill-account pool forced to refuse (never the paper's or the owner's computers) produces a `gateway: SUPPLY-MODEL-DOWN` journal line within 20 minutes of the first refusal, and the next host alert sweep's journal and maild show one accepted alert mail naming the model; after the forced refusal ends, the next success writes one `gateway: SUPPLY-MODEL-UP` line and the sweep mails exactly one recovery, and no recovery mail comes while the refusal lasts however long the silence between probes
status: open
---
Within 24 hours of the model supply alerts deploying to staging, forcing the
catalogued model of the drill account's pool to refuse every call for 20 minutes
writes a SUPPLY-MODEL-DOWN line in the gateway journal by minute 20 and the
host alert sweep mails exactly one alert for it (maild accepts it, 202); when the
refusal is lifted and the model next succeeds, one SUPPLY-MODEL-UP line is written
and exactly one "recovered" mail follows, and none before; a
single refusal followed by a success in another drill run writes no line. False
if no line appears, if the sweep mails none or more than one, or if the drill
needs a routing, cap or schedule change to produce it. The 0.6 allows for the
model-name spelling a guest sends differing from the catalog's, and for the
sweep's `journalctl -g` read behaving differently on the host from the fake.
