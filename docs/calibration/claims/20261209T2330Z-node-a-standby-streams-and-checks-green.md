---
id: 20261209T2330Z-node-a-standby-streams-and-checks-green
recorded: 2026-12-09T23:30Z
who: K6 durable-hosts orchestrator
kind: host
p: 0.60
settle_by: 2026-12-11T12:00Z
evidence_source: on Node A and Node B, `systemctl show -p Result,ExecMainStatus go-choir-pg-replication-check` and its journal after two consecutive timer runs; on home, `pg_replication_slots` (slot choir_standby active) and `pg_stat_replication` (application_name choir_standby, state streaming)
status: open
---
Node A's private configuration imports go-choir's nix/postgresql.nix with choirSeam.databasePeer.role = "standby", the switch restarts no Choir computer or vmctl, and one `choir-pg-standby-seed --confirm --home-free-gib N` run (no second seed) leaves Node A a hot standby: the replication check is green on both servers for two consecutive runs, with the slot active on home and the standby streaming. False if the seed must be rerun, the switch fails or touches a running computer, or either check stays red at settle_by. Prior: the P1 module has never run as a standby; home's half took two repairs (the classifiers, the archive command's name) before it was green; the seed's copy rate over the tunnel is unmeasured.
