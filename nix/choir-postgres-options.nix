# The places nix/postgresql.nix leaves for the home seam's database peer
# (nix/choir-site-seam.nix, choirSeam.databasePeer). Options only, imported by
# both modules: a host that imports the seam without nix/postgresql.nix (a site
# with no database) must still be able to name them, and a module system
# refuses a definition of an option that is not declared even when its
# condition is false. Every default adds nothing.
{ lib, ... }:
{
  options.choirPostgres = {
    onSite = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Whether this host runs the PostgreSQL cluster of nix/postgresql.nix
        although it is not home: a standby of home's database on a site.
        A home always runs it; a host that is not home and merely imports the
        home module does not. The seam (nix/choir-site-seam.nix) sets this from
        the role: true exactly when choirSeam.databasePeer.role is "standby" on
        a host that is not home. Do not set it by hand: an assertion refuses a
        non-home host that has it true without that role.
      '';
    };
    extraListenAddresses = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Addresses PostgreSQL listens on besides 127.0.0.1 (the seam sets the tunnel address on a replication primary).";
    };
    extraAuthentication = lib.mkOption {
      type = lib.types.lines;
      default = "";
      description = "pg_hba lines appended after the application role's (the seam's replication line).";
    };
    replicationPasswordFile = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        Set on a replication primary only: the file holding the password of the
        one role named "replicator" (alphanumeric, root-readable, never in the
        store). The roles unit creates the role from it. Null: no such role is
        made.
      '';
    };
    guardRecovery = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Whether this host has a peer database (a fact the seam sets from
        choirSeam.databasePeer.role): the roles unit then asks the server
        whether it is in recovery, at run time, and does nothing when it is,
        because a standby cannot take the unit's writes. A standby that is
        promoted stops being in recovery and the unit then behaves as on a
        primary, with no rebuild.
      '';
    };
  };
}
