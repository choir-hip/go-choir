# The base of every service VM guest (station S4 of
# docs/design/service-vm-build-plan-2026-12-06.md, section (c)). A service is
# a plain NixOS guest with the microvm module and the kernel the platform pins:
# no Choir module, no credential disk, no signers, no updater, no agent. It
# has what the manager's service launch path (internal/vmmanager/
# service_launch.go) needs of a guest and nothing else:
#
#   - the disk contract of nix/autoputer-vm.nix: an erofs store disk first, a
#     data disk second, no shares, no tap declared (the launch adds the tap);
#   - an address from the ip= argument of the kernel command line, written by
#     the unit below, which is COPIED from nix/autoputer-vm.nix
#     (go-choir-configure-network), not imported: extracting it would edit a
#     guest file and move the guest content digest;
#   - a health responder that answers GET /health with 200 only while the
#     workload unit is active, on the port the launch names with guest_port=.
#
# This file is host-only for the content digest and the classifiers
# (scripts/guest-content-digest excluded_services; no guest closure reads it:
# scripts/test-guest-digest-closure-eval.sh). Imported by nix/service-images.nix
# only, with the pinned microvm module; the kernel is set there.
{ config, lib, pkgs, ... }:
let
  cfg = config.choirService;
  healthHandler = pkgs.writeShellScript "choir-service-health-handler" ''
    export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.systemd ]}:$PATH"
    ${builtins.readFile ./services/health-handler.sh}
  '';
  handlerCommand = lib.concatStringsSep " " ([ "${healthHandler}" cfg.workloadUnit ]
    ++ lib.optional (cfg.reachProgram != null) "${cfg.reachProgram}");
in
{
  options.choirService = {
    name = lib.mkOption {
      type = lib.types.strMatching "[a-z][a-z0-9-]{1,30}";
      description = "The service's name (internal/servicecontract ServiceNameRE: 2 to 31 characters): the file name under nix/services without .nix. service.json binds the image to it.";
    };
    workloadUnit = lib.mkOption {
      type = lib.types.strMatching "[A-Za-z0-9_.@-]+\\.service";
      description = "The systemd unit whose being active is the service being healthy: /health answers 200 only while it is.";
    };
    secrets = lib.mkOption {
      type = lib.types.listOf (lib.types.strMatching "[a-z][a-z0-9-]{1,30}");
      default = [ ];
      description = ''
        Names of the secret files the SITE puts on the third drive of this service
        (design 6.2; the site's ceiling names the same list). When non-empty the
        guest mounts the filesystem labelled CHOIR_SVCSEC read-only (nodev, nosuid,
        noexec) at /run/choir-secrets (mode 0700, root), each name is a file there,
        and /health answers 503 while any named file is missing: a guest booted
        without its drive is not healthy. A workload reads a file as root (systemd
        LoadCredential) and hands it to its process only. Nothing here holds a value.
      '';
    };
    secretUnits = lib.mkOption {
      type = lib.types.listOf (lib.types.strMatching "[A-Za-z0-9_.@-]+\\.service");
      default = [ ];
      description = "The units that read the secret files, when that is not the workload unit (empty: the workload unit). Each must run as root or take the file through LoadCredential.";
    };
    reachProgram = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      description = "An executable run for GET /reach?<query> on the health port; absent, /reach is 404. Only the probe service sets it.";
    };
    httpPort = lib.mkOption {
      type = lib.types.nullOr (lib.types.ints.between 1024 65535);
      default = null;
      description = "Optional TCP port the workload listens on for inbound HTTP ingress (station S7). Must differ from the launch's health guest_port.";
    };
  };

  config = {
    networking.hostName = cfg.name;
    system.stateVersion = "26.11";

    # The disk contract of nix/autoputer-vm.nix (hypervisor, interfaces,
    # shares, erofs store disk with fast LZ4, one data volume), sized to the
    # smallest the build needs; the launch gives the real memory, vCPUs and
    # data image (vmmanager).
    microvm = {
      hypervisor = "firecracker";
      vcpu = 1;
      mem = 256;
      interfaces = [ ];
      shares = [ ];
      storeOnDisk = true;
      storeDiskType = "erofs";
      storeDiskErofsFlags = [ "-zlz4" ];
      volumes = [{ image = "data.img"; mountPoint = "/mnt/persistent"; size = 1024; }];
    };

    # Interface bring-up is systemd-networkd, the address comes from the unit
    # below. No DHCP: the host runs no DHCP server on a tap.
    networking.useDHCP = false;
    systemd.network.enable = true;
    # The guest firewall is off. The health port is the launch's guest_port, a
    # number this file cannot know, and the policy that matters is the host's
    # per-tap chain (default nothing), which the guest cannot change.
    networking.firewall.enable = false;

    # COPIED from nix/autoputer-vm.nix (go-choir-configure-network), minus its
    # explanatory comments: a fix there is a deliberate second edit here. The
    # service launch passes no choir.dns, so only the ip= branch runs; the
    # branch is kept so the two stay one logic.
    systemd.services.go-choir-configure-network = {
      description = "Configure guest network from kernel cmdline";
      wantedBy = [ "sysinit.target" ];
      before = [ "systemd-networkd.service" ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
      };
      script = ''
        set -euo pipefail
        client_ip=""
        gateway_ip=""
        dns_ip=""

        for param in $(cat /proc/cmdline); do
          case "$param" in
            ip=*)
              value="''${param#ip=}"
              IFS=':' read -r client_ip _ gateway_ip _ _ _ _ <<EOF
$value
EOF
              ;;
            choir.dns=*)
              candidate="''${param#choir.dns=}"
              if printf '%s' "$candidate" | grep -Eq '^([0-9]{1,3}[.]){3}[0-9]{1,3}$'; then
                dns_ip="$candidate"
              else
                echo "go-choir-configure-network: ignoring malformed choir.dns" >&2
              fi
              ;;
          esac
        done

        if [ -z "$client_ip" ] || [ -z "$gateway_ip" ]; then
          echo "go-choir-configure-network: missing ip= kernel param" >&2
          exit 1
        fi

        mkdir -p /run/systemd/network
        cat > /run/systemd/network/10-vm-runtime.network <<EOF
[Match]
Driver=virtio_net

[Network]
Address=$client_ip/30
Gateway=$gateway_ip
DHCP=no
IPv6AcceptRA=no
LinkLocalAddressing=no
EOF
        if [ -n "$dns_ip" ]; then
          echo "DNS=$dns_ip" >> /run/systemd/network/10-vm-runtime.network
          mkdir -p /run/systemd/resolved.conf.d
          cat > /run/systemd/resolved.conf.d/10-choir-no-fallback.conf <<EOF
[Resolve]
FallbackDNS=
EOF
          systemctl restart --no-block systemd-resolved.service
        fi
      '';
    };

    # The health responder. It listens on the port the launch names
    # (guest_port= on the command line), starts before the workload is
    # necessarily up, and answers 503 until the workload unit is active: the
    # host's boot-ready probe therefore waits for the workload, not the guest.
    systemd.services.choir-service-health = {
      description = "Service health responder";
      wantedBy = [ "multi-user.target" ];
      after = [ "go-choir-configure-network.service" ];
      path = [ pkgs.coreutils pkgs.socat ];
      serviceConfig = {
        Restart = "always";
        RestartSec = "1s";
      };
      script = ''
        port=""
        for param in $(cat /proc/cmdline); do
          case "$param" in
            guest_port=*) port="''${param#guest_port=}" ;;
          esac
        done
        case "$port" in
          "" | *[!0-9]*) echo "choir-service-health: no guest_port on the kernel command line" >&2; exit 1 ;;
        esac
        ${lib.optionalString (cfg.httpPort != null) ''
        if [ "$port" = "${toString cfg.httpPort}" ]; then
          echo "choir-service-health: guest_port ($port) collides with choirService.httpPort (${toString cfg.httpPort})" >&2
          exit 1
        fi
        ''}
        exec socat TCP-LISTEN:"$port",reuseaddr,fork,max-children=8 EXEC:"${handlerCommand}"
      '';
    };

    # W2: the secrets drive. wantedBy (not requiredBy) local-fs: a guest booted
    # without the drive still boots, and its /health says 503 (the handler checks
    # for each named file).
    # The consumer must be able to read a 0400 root file under a 0700 root: its unit
    # runs as root, or takes the file through LoadCredential (systemd reads it as root).
    assertions = lib.optionals (cfg.secrets != [ ]) (map (unit: {
      assertion =
        let u = (config.systemd.services.${lib.removeSuffix ".service" unit} or { }).serviceConfig or { };
        in !(u ? User) || u.User == "root" || u ? LoadCredential;
      message = "choirService.secrets: the unit ${unit} runs as a non-root User without LoadCredential, so it cannot read /run/choir-secrets (0400 root files under a 0700 root)";
    }) (if cfg.secretUnits == [ ] then [ cfg.workloadUnit ] else cfg.secretUnits));
    systemd.mounts = lib.mkIf (cfg.secrets != [ ]) [{
      what = "/dev/disk/by-label/CHOIR_SVCSEC";
      where = "/run/choir-secrets";
      type = "ext4";
      options = "ro,nodev,nosuid,noexec";
      mountConfig.DirectoryMode = "0700";
      wantedBy = [ "local-fs.target" ];
    }];
    systemd.services.choir-service-health.environment = lib.mkIf (cfg.secrets != [ ]) {
      CHOIR_SERVICE_SECRETS = lib.concatStringsSep " " cfg.secrets;
    };

    # What this image is, for a person on a console; the manager reads
    # service.json beside the image, not this.
    environment.etc."choir-service-image".text = builtins.toJSON ({
      schema = 1;
      name = cfg.name;
      workload_unit = cfg.workloadUnit;
    } // lib.optionalAttrs (cfg.httpPort != null) {
      http_port = cfg.httpPort;
    });
  };
}
