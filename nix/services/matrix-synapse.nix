# Synapse Matrix homeserver + local PostgreSQL 17 service VM (node-b, matrix-b.choir-ip.com).
#
# Imports the vendored Scripta Synapse module unchanged in behavior and supplies
# the service VM runtime contract:
#   - /var/lib bind-mounted from /mnt/persistent/var-lib so Synapse media,
#     signing keys, and PostgreSQL 17 (/var/lib/postgresql) survive immutable
#     microVM image rebuilds and restarts;
#   - fixed UIDs/GIDs (matrix-synapse 224, postgres 71) because /var/lib/nixos
#     is shadowed by the bind mount;
#   - tmpfiles rules creating /var/lib/matrix-synapse and media_store after
#     var-lib.mount so ReadWritePaths succeeds on a brand-new persistent disk;
#   - static public resolvers (1.1.1.1, 9.9.9.9) without systemd-resolved;
#   - secrets read from the read-only CHOIR_SVCSEC drive (/run/choir-secrets)
#     via systemd LoadCredential; zero secrets in /nix/store;
#   - choirService.httpPort = 8008 kept distinct from the launch's health port
#     (guestPort = 8091 in nix/choir-site.nix).
{ config, lib, pkgs, ... }:
{
  imports = [ ./lib/matrix-synapse-module.nix ];

  scripta.matrixSynapse = {
    enable = true;
    serverName = "matrix-b.choir-ip.com";
    jwtIssuer = "chat-identity/node-b";
    jwtPublicKeyFile = "/run/credentials/matrix-synapse.service/login-jwt-pub";
    registrationSharedSecretFile = "/run/credentials/matrix-synapse.service/registration-shared-secret";
    port = 8008;
    uid = 224;
    gid = 224;
  };

  choirService = {
    workloadUnit = "matrix-synapse.service";
    secrets = [ "login-jwt-pub" "registration-shared-secret" ];
    httpPort = 8008;
  };

  # /var/lib on the persistent data disk (covers /var/lib/matrix-synapse and
  # /var/lib/postgresql/17).
  systemd.services.choir-var-lib-source = {
    description = "Make the data disk's /var/lib";
    unitConfig = {
      DefaultDependencies = false;
      RequiresMountsFor = "/mnt/persistent";
    };
    before = [ "var-lib.mount" ];
    conflicts = [ "shutdown.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${pkgs.coreutils}/bin/mkdir -p -m 0755 /mnt/persistent/var-lib";
    };
  };
  systemd.mounts = [{
    what = "/mnt/persistent/var-lib";
    where = "/var/lib";
    type = "none";
    options = "bind";
    requires = [ "choir-var-lib-source.service" ];
    after = [ "choir-var-lib-source.service" ];
    unitConfig.RequiresMountsFor = "/mnt/persistent";
    wantedBy = [ "local-fs.target" ];
  }];

  # Create Synapse's persistent state directories on the bind-mounted /var/lib
  # before matrix-synapse.service sets up ReadWritePaths.
  systemd.tmpfiles.rules = [
    "d /var/lib/matrix-synapse 0750 matrix-synapse matrix-synapse -"
    "d /var/lib/matrix-synapse/media_store 0750 matrix-synapse matrix-synapse -"
  ];

  systemd.services.postgresql = {
    after = [ "var-lib.mount" ];
    requires = [ "var-lib.mount" ];
  };

  systemd.services.matrix-synapse = {
    after = [ "run-choir\\x2dsecrets.mount" "var-lib.mount" "systemd-tmpfiles-setup.service" ];
    requires = [ "var-lib.mount" ];
    serviceConfig.LoadCredential = [
      "login-jwt-pub:/run/choir-secrets/login-jwt-pub"
      "registration-shared-secret:/run/choir-secrets/registration-shared-secret"
    ];
  };

  networking.nameservers = [ "1.1.1.1" "9.9.9.9" ];
  services.resolved.enable = false;
}
