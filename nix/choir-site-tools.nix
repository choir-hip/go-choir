# The operator toolset every server carries: what a person on a root shell
# needs to read a host's state and to keep it. Imported by nix/choir-site.nix,
# so it reaches Node B (through node-b.nix) and Node A (whose private flake
# imports choir-site.nix, choir-site-pins.nix and choir-site-seam.nix and no
# other file of this repository).
#
# Owner, 2026-12-08: "node a should have all appropriate tools in its nixos
# config", "both nodes should be", and earlier "Node A should have the same
# configuration as Node B".
#
# The name matches nix/choir-site*.nix on purpose: the deploy classifier and
# scripts/guest-content-digest treat that glob as host-only, so a change here
# is a host OS change and never refreshes a computer.
#
# What stays in node-b.nix is what only home uses: maildctl and demo-account
# (they open home's mail and auth databases), and the build toolchain (go,
# gcc, gnumake, pkg-config, nodejs), which home needs for work done on the
# host; a site builds its system with nix and compiles nothing. psql is on
# both because a site holds the PostgreSQL standby (choirSeam.databasePeer.role
# = "standby"), and an operator reads its replication state with it.
#
# Packages are a list, merged with what the host and other modules add; a
# package named twice is harmless. Tested by scripts/test-site-tools-eval.py.
{ config, lib, pkgs, ... }:
{
  environment.systemPackages = with pkgs; [
    bash
    btrfs-progs
    coreutils
    curl
    firecracker
    git
    gnugrep
    gnused
    htop
    jq
    lsof
    procps
    python3
    # Off-host backup by hand (keygen, init, a supervised run, the restore
    # drill): docs/problems/no-off-host-backup-2026-10-20.md section 13 item 5.
    # htpasswd stays out: it ships with the Apache web server.
    restic
    ripgrep
    rsync
    sqlite
    strace
    vim
  ]
  # psql and pg_dump. Where PostgreSQL runs (home, or a site's standby) the
  # server's own package, with its extensions, is already in the system path
  # (the NixOS module adds services.postgresql.finalPackage; nix/postgresql.nix
  # sets postgresql_17), and a second postgresql beside it would put two
  # builds' binaries on one path. Where it does not run, the same major version
  # the server would run.
  ++ lib.optional (!config.services.postgresql.enable) pkgs.postgresql_17;
}
