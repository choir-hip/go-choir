# Tuwunel Matrix homeserver service VM (node-a, matrix-a.choir-ip.com).
#
# Imports the vendored Scripta Tuwunel module unchanged in behavior and supplies
# the service VM runtime contract:
#   - /var/lib bind-mounted from /mnt/persistent/var-lib so RocksDB survives
#     immutable microVM image rebuilds and restarts;
#   - fixed UID/GID (3901) because /var/lib/nixos is shadowed by the bind mount;
#   - static public resolvers (1.1.1.1, 9.9.9.9) without systemd-resolved;
#   - secrets read from the read-only CHOIR_SVCSEC drive (/run/choir-secrets)
#     via systemd LoadCredential; zero secrets in /nix/store;
#   - choirService.httpPort = 8008 kept distinct from the launch's health port
#     (guestPort = 8090 in nix/choir-site.nix).
{ config, lib, pkgs, ... }:
{
  imports = [ ./lib/matrix-tuwunel-module.nix ];

  scripta.matrixTuwunel = {
    enable = true;
    serverName = "matrix-a.choir-ip.com";
    jwtIssuer = "chat-identity/node-a";
    jwtPublicKeyFile = "/run/credentials/matrix-tuwunel.service/login-jwt-pub";
    registrationSharedSecretFile = "/run/credentials/matrix-tuwunel.service/registration-shared-secret";
    port = 8008;
    uid = 3901;
    gid = 3901;
  };

  choirService = {
    workloadUnit = "matrix-tuwunel.service";
    secrets = [ "login-jwt-pub" "registration-shared-secret" ];
    httpPort = 8008;
  };

  # /var/lib on the persistent data disk. The source directory is created before
  # the bind mount with no default dependencies so it precedes var-lib.mount.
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

  # Load secrets from the read-only 0700 root secrets mount into the unit's
  # credential directory so both ExecStartPre and the non-root tuwunel process
  # (reading registration.shared_secret_file) can read them without widening
  # /run/choir-secrets permissions.
  systemd.services.matrix-tuwunel = {
    after = [ "run-choir\\x2dsecrets.mount" "var-lib.mount" ];
    requires = [ "var-lib.mount" ];
    serviceConfig.LoadCredential = [
      "login-jwt-pub:/run/choir-secrets/login-jwt-pub"
      "registration-shared-secret:/run/choir-secrets/registration-shared-secret"
    ];
  };

  networking.nameservers = [ "1.1.1.1" "9.9.9.9" ];
  services.resolved.enable = false;
}
