# The home seam (multi-host design, station N2, docs/design/multi-host-2026-12-02.md
# section 1.1): the private tunnel between the two hosts, the home relay a site
# runs so its guests reach the home's services at the five ports their kernel
# arguments name, and the ingress home runs to receive what a relay sends.
#
# Imported by node-b.nix (home: tunnel and ingress) and by Node A's own
# configuration (a site that is not home: tunnel and relay). It is not a
# switch: importing it is the whole of enabling it; what a host needs to be
# told (the peer) is data on the host, not an option here.
#
# What a host gets:
#   both     a WireGuard interface (wg-choir) at a private address, its key
#            generated on the host (never in the repository or the store), and
#            the fence (iptables host: a unit that starts before the interface;
#            nftables host: a table loaded with the host's rules) and the peer
#            unit: only the peer, only its UDP port from the peer's internet
#            address, nothing forwarded, nothing else reachable from the tunnel,
#            and at no instant more open than that (nix/site-tunnel-rules.sh
#            says how each instant is kept).
#   home     choir-home-ingress: listens on the home's tunnel address at the
#            five ports + 10000, verifies each relayed call (signature, the
#            site's enrolled key, the site's state in the sites table) and
#            forwards it to the service from the tunnel address, never from
#            loopback.
#   a site   choir-home-relay: listens on 127.0.0.1 at the five ports (the
#            host's per-tap NAT sends <tap host address>:<port> there; the
#            guest's kernel arguments do not change) and forwards over the
#            tunnel, signed with the site key (go-choir-site-key.service).
#
# The peer is enrolled by two files on each host, written by the operator:
#   /etc/choir/tunnel/peer-public-key   the other host's WireGuard public key
#   /etc/choir/tunnel/peer-endpoint     the other host's IPv4:port on the internet
# and by the site's row in `sites` at home (host_key_id from `siterelay
# key-id`, state active). Without them nothing is admitted.
#
# The five ports are the ones internal/vmmanager/manager.go names in the
# kernel arguments; internal/siterelay/nix_test.go fails if this file, the
# Go constants and manager.go disagree.
#
# The relay is built here from the repository's source, not from flake.nix's
# service list: flake.nix is on the guest floor (nix/guest-floor-paths.txt),
# and an edit moves every computer's floor digest. When flake.nix next changes
# for another reason, cmd/siterelay should join goServiceSubPackages.
{ config, lib, pkgs, ... }:
let
  cfg = config.choirSeam;
  site = config.choirSite;
  isHome = site.isHome;

  # The guests' address pools (vmmanager's allocator; node-b.nix's resolver
  # names the same two blocks). The relay's sockets see a guest's own address
  # as the source, so the unit's address filter must admit them.
  guestPools = [ "10.200.0.0/13" "10.208.0.0/13" ];
  ports = [ 8082 8083 8084 8086 8087 ];
  ingressOffset = 10000;
  ingressPorts = map (p: p + ingressOffset) ports;
  csv = xs: lib.concatStringsSep "," (map toString xs);

  # A tunnel address is a bare dotted IPv4 and never a guest's: inside guestPools
  # (and the legacy 172.16.0.0/12 the gateway still admits) it could be held by a
  # guest, and the services trust the home address as the ingress's source
  # (internal/guestident). Octets only: no CIDR block, no host name, no zone.
  octets = a: builtins.match "([0-9]{1,3})\\.([0-9]{1,3})\\.([0-9]{1,3})\\.([0-9]{1,3})" a;
  bareV4 = a: let m = octets a; in m != null && lib.all (o: (o == "0" || !(lib.hasPrefix "0" o)) && lib.toInt o <= 255) m;
  inGuestPool = a: let o = map lib.toInt (octets a); a0 = builtins.elemAt o 0; a1 = builtins.elemAt o 1; in
    (a0 == 10 && a1 >= 200 && a1 <= 215) || (a0 == 172 && a1 >= 16 && a1 <= 31);

  siteAddress = cfg.siteAddress;
  # A site whose vmctl home reaches over the tunnel (cfg.vmctlOverTunnel): its one
  # port is cfg.vmctlPort, an option, never read back out of environment strings.
  vmctlOn = !isHome && cfg.vmctlOverTunnel;

  localAddr = if isHome then cfg.homeAddress else cfg.siteAddress;
  peerAddr = if isHome then cfg.siteAddress else cfg.homeAddress;
  ifName = cfg.interface;
  keyDir = "/var/lib/go-choir/secrets/tunnel";
  peerKeyFile = "${cfg.peerDir}/peer-public-key";
  peerEndpointFile = "${cfg.peerDir}/peer-endpoint";

  siterelay = (pkgs.buildGoModule.override { go = cfg.go; }) {
    pname = "choir-siterelay";
    version = "0.1.0";
    src = lib.cleanSourceWith {
      src = ../.;
      filter = path: type:
        let
          rel = lib.removePrefix (toString ../. + "/") (toString path);
        in
        (type == "directory" && (rel == "cmd" || rel == "internal" || lib.hasPrefix "cmd/siterelay" rel || lib.hasPrefix "internal/" rel))
        || rel == "go.mod" || rel == "go.sum"
        || (type != "directory" && !(lib.hasSuffix "_test.go" rel)
          && (lib.hasPrefix "cmd/siterelay/" rel || lib.hasPrefix "internal/" rel));
    };
    subPackages = [ "cmd/siterelay" ];
    vendorHash = cfg.vendorHash;
    env.CGO_ENABLED = "0";
    doCheck = false; # tests run in CI (internal/siterelay)
  };

  nft = config.networking.nftables.enable;
  # The other host's address, as the nft rules need it: a valid dotted quad or
  # nothing. A bad or absent value leaves the tunnel closed (no admission rule
  # is written) and the host's switch succeeding, with a warning.
  octet = "(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])";
  peerOk = cfg.peerPublicAddress != null
    && builtins.match "${octet}\\.${octet}\\.${octet}\\.${octet}" cfg.peerPublicAddress != null;

  rules = pkgs.writeShellScript "go-choir-site-tunnel-rules" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils ]}:$PATH
    # iptables and wg need root with CAP_NET_ADMIN: refuse to run as anyone else.
    if [ "$(id -u)" != 0 ]; then
      echo "go-choir-site-tunnel-rules: must run as root (uid $(id -u))" >&2
      exit 1
    fi
    export SEAM_IPTABLES=${pkgs.iptables}/bin/iptables
    export SEAM_IPTABLES_RESTORE=${pkgs.iptables}/bin/iptables-restore
    export SEAM_WG=${pkgs.wireguard-tools}/bin/wg
    export SEAM_FIREWALL=${if nft then "none" else "iptables"}
    export SEAM_IF=${ifName}
    export SEAM_PORT=${toString cfg.listenPort}
    export SEAM_PEER_ADDR=${peerAddr}
    export SEAM_TUNNEL_NET=${cfg.homeAddress}/30
    export SEAM_LOCAL_ADDR=${localAddr}${lib.optionalString vmctlOn "\n    export SEAM_VMCTL_PORT=${toString cfg.vmctlPort}"}
    export SEAM_PEER_KEY_FILE=${peerKeyFile}
    export SEAM_PEER_ENDPOINT_FILE=${peerEndpointFile}
    export SEAM_INGRESS_PORTS=${if isHome then csv ingressPorts else ""}
    ${builtins.readFile ./site-tunnel-rules.sh}
  '';

  hardening = site.serviceHardening;
  # iptables and wg need root with the netlink capability and family. The base
  # hardening names no user and restricts no family; these say so outright.
  netAdmin = {
    Type = "oneshot";
    RemainAfterExit = true;
    User = "root";
    RestrictAddressFamilies = [ "AF_UNIX" "AF_INET" "AF_INET6" "AF_NETLINK" ];
    CapabilityBoundingSet = [ "CAP_NET_ADMIN" "CAP_NET_RAW" ];
    # ProtectSystem=strict would make /run read-only; iptables writes /run/xtables.lock.
    ProtectSystem = "full";
  };
  # A relay and an ingress are unprivileged and talk to two addresses.
  daemonHardening = hardening // {
    DynamicUser = true;
    Restart = "always";
    RestartSec = 2;
    RestrictAddressFamilies = [ "AF_INET" "AF_UNIX" ];
    # The key and the database password reach the unit as credentials; the
    # unit itself can read nothing of the host's.
    InaccessiblePaths = [ "-/var/lib/go-choir" "-/etc/choir" ];
  };
in
{
  options.choirSeam = {
    interface = lib.mkOption {
      type = lib.types.str;
      default = "wg-choir";
      description = "The tunnel interface. Never begins with vm- (vmctl treats that prefix as a guest tap).";
    };
    listenPort = lib.mkOption {
      type = lib.types.port;
      default = 51871;
      description = "The tunnel's UDP port, on both hosts. Admitted only from the peer's internet address.";
    };
    homeAddress = lib.mkOption {
      type = lib.types.str;
      default = "10.66.0.1";
      description = "Home's address inside the tunnel. Outside every guest pool and every host network (vmmanager's allocator ranges).";
    };
    siteAddress = lib.mkOption {
      type = lib.types.str;
      default = "10.66.0.2";
      description = "The site's address inside the tunnel.";
    };
    peerDir = lib.mkOption {
      type = lib.types.str;
      default = "/etc/choir/tunnel";
      description = "Where the operator puts peer-public-key and peer-endpoint (data on the host, never in a repository).";
    };
    peerPublicAddress = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        The other host's IPv4 address on the internet. Required on a host whose
        firewall is native nftables (Node A): its tunnel UDP admission is a
        static rule, so the address comes from that host's private repository.
        On an iptables host (Node B) it is not used: the address is read from
        the peer-endpoint file when the rules unit starts.
      '';
    };
    vmctlOverTunnel = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        A site only: bind this host's vmctl (at its VMCTL_PORT) to the site's tunnel
        address, so home's vmctl can send it signed instructions over the tunnel,
        and admit TCP to that one port from home's tunnel address and from nothing
        else (the iptables fence, and on an nftables host both the host firewall's
        input rules and this module's own table). The unit then requires the tunnel
        interface, which owns the address. Off: vmctl stays on loopback and the
        fence admits no TCP from the tunnel. Home cannot set it.
      '';
    };
    vmctlPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = null;
      description = ''
        A site only, required with vmctlOverTunnel: the TCP port the site's vmctl
        listens on at the tunnel address. Never one of the relay's or the ingress's
        ports (8083 is the relay's on this host). The module sets VMCTL_PORT from it:
        the site's own environment lists must not.
      '';
    };
    go = lib.mkOption {
      type = lib.types.package;
      default = pkgs.go;
      defaultText = lib.literalExpression "pkgs.go";
      description = "The Go toolchain that builds the relay (node-b.nix passes its own lane).";
    };
    vendorHash = lib.mkOption {
      type = lib.types.str;
      default = "sha256-T3uFl2Vz3lMzzZ+f6vI5Q5An9n1Dv+0del+qIMMsumU=";
      description = "buildGoModule's vendor hash for cmd/siterelay's dependencies.";
    };
    ingress = {
      environment = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Home only: the ingress's environment (CHOIR_PG_CONTROL_DSN).";
      };
      loadCredential = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Home only: the ingress's credentials (the database password).";
      };
      after = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Home only: units the ingress starts after (the database).";
      };
      requires = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Home only: units the ingress requires.";
      };
    };
  };

  config = lib.mkMerge [
    {
      # The relay's package, for `nix build` of it alone (the reviewer's
      # check that the vendor hash is right for this host's Go).
      system.build.siterelay = siterelay;

      warnings = lib.optional (nft && !peerOk)
        "choirSeam: choirSeam.peerPublicAddress is unset or is not an IPv4 address: the tunnel's UDP stays closed on this host until it is set (the switch is not refused).";

      assertions = [
        {
          assertion = bareV4 cfg.homeAddress && bareV4 cfg.siteAddress;
          message = "choirSeam.homeAddress and siteAddress must each be a bare dotted IPv4 address (no prefix length, name or zone).";
        }
        {
          assertion = !(bareV4 cfg.homeAddress && inGuestPool cfg.homeAddress) && !(bareV4 cfg.siteAddress && inGuestPool cfg.siteAddress);
          message = "choirSeam: a tunnel address is inside a guest pool (the two guestPools blocks or the legacy 172.16-31 block): a guest could hold the address the home services trust as the relay ingress's.";
        }
        {
          assertion = !(nft && isHome);
          message = "choirSeam: a home host on a native nftables firewall is not supported (home is Node B, on iptables).";
        }
        {
          assertion = !(isHome && cfg.vmctlOverTunnel);
          message = "choirSeam.vmctlOverTunnel is for a site; home's vmctl stays on loopback.";
        }
        {
          assertion = !cfg.vmctlOverTunnel || (cfg.vmctlPort != null && !(lib.elem cfg.vmctlPort (ports ++ ingressPorts)));
          message = "choirSeam.vmctlOverTunnel needs choirSeam.vmctlPort, a port that is none of the relay's (${csv ports}) or the ingress's (${csv ingressPorts}).";
        }
        {
          assertion = !cfg.vmctlOverTunnel || !(lib.any (e: lib.hasPrefix "VMCTL_PORT=" e || lib.hasPrefix "SERVER_HOST=" e) (site.vmctl.environmentHead ++ site.vmctl.environmentTail));
          message = "choirSeam.vmctlOverTunnel sets VMCTL_PORT and SERVER_HOST itself: choirSite.vmctl.environmentHead and environmentTail must not.";
        }
        {
          assertion = !(lib.hasPrefix "vm-" ifName);
          message = "choirSeam.interface must not begin with vm-: vmctl's firewall treats that prefix as a guest tap.";
        }
        {
          # Another host's relay (a site) takes 127.0.0.1:8083 for the guests'
          # vmctl calls; its own vmctl must listen elsewhere. vmctl defaults
          # to 8083, so a site must name another port outright.
          assertion = isHome || cfg.vmctlOverTunnel || (
            let
              all = site.vmctl.environmentHead ++ site.vmctl.environmentTail;
              ports' = map (e: lib.removePrefix "VMCTL_PORT=" e) (lib.filter (e: lib.hasPrefix "VMCTL_PORT=" e) all);
            in ports' != [ ] && lib.all (p: p != "8083") ports');
          message = "choirSeam: on a site the home relay listens on 127.0.0.1:8083, so this host's vmctl must set VMCTL_PORT to another port.";
        }
      ];

      environment.systemPackages = [ pkgs.wireguard-tools ];

      systemd.tmpfiles.rules = [ "d ${keyDir} 0700 root root -" ];

      # The tunnel's key pair, made on this host at first boot. The public
      # half is for the operator to carry to the other host.
      systemd.services.go-choir-tunnel-key = {
        description = "go-choir tunnel key (generated on the host at first boot)";
        wantedBy = [ "multi-user.target" ];
        before = [ "wireguard-${ifName}.service" ];
        unitConfig.RequiresMountsFor = "/var/lib/go-choir";
        serviceConfig = hardening // {
          Type = "oneshot";
          RemainAfterExit = true;
          # The base hardening names no user and no address-family list;
          # these say so outright, so a later change to it cannot make the
          # key unreadable or the tool unable to run.
          User = "root";
          ReadWritePaths = [ keyDir ];
        };
        script = ''
          set -eu
          umask 077
          d=${keyDir}
          mkdir -p "$d"
          if [ ! -s "$d/private-key" ]; then
            ${pkgs.wireguard-tools}/bin/wg genkey > "$d/private-key.next"
            mv -f "$d/private-key.next" "$d/private-key"
          fi
          ${pkgs.wireguard-tools}/bin/wg pubkey < "$d/private-key" > "$d/public-key.next"
          mv -f "$d/public-key.next" "$d/public-key"
          chmod 0600 "$d/private-key" "$d/public-key"
        '';
      };

      # The interface. No peer here: the peer is the other host's key and
      # address, which are data on this host (peerDir), set by the rules unit.
      networking.wireguard.interfaces.${ifName} = {
        ips = [ "${localAddr}/30" ];
        listenPort = cfg.listenPort;
        privateKeyFile = "${keyDir}/private-key";
        peers = [ ];
      };
      # Ordering is the rule "the interface is never up without its fence":
      # on an iptables host the interface requires, and starts after, the
      # fence unit, and stops before it; on an nftables host the fence is the
      # host's own ruleset (nftables.service loads it in one transaction) and
      # the interface requires and follows that service, and is restarted with
      # it.
      systemd.services."wireguard-${ifName}" = {
        after = [ "go-choir-tunnel-key.service" ] ++ (if nft then [ "nftables.service" ] else [ "go-choir-tunnel-fence.service" ]);
        requires = [ "go-choir-tunnel-key.service" ] ++ (if nft then [ "nftables.service" ] else [ "go-choir-tunnel-fence.service" ]);
        partOf = lib.optional nft "nftables.service";
      };

      # The peer: set when the interface is up (after the fence is final),
      # removed when it goes. Reloaded, not restarted, when the operator changes
      # either peer file.
      systemd.services.go-choir-tunnel-peer = {
        description = "go-choir tunnel peer";
        wantedBy = [ "multi-user.target" ];
        after = [ "wireguard-${ifName}.service" "network-pre.target" ];
        requires = [ "wireguard-${ifName}.service" ];
        partOf = [ "wireguard-${ifName}.service" ];
        serviceConfig = hardening // netAdmin // {
          ExecStart = "${rules} peer-up";
          ExecReload = "${rules} peer-up";
          ExecStop = "${rules} peer-down";
        };
      };
      systemd.paths.go-choir-tunnel-peer = {
        description = "go-choir tunnel peer files";
        wantedBy = [ "multi-user.target" ];
        pathConfig = {
          PathChanged = [ peerKeyFile peerEndpointFile ];
          Unit = "go-choir-tunnel-peer-reload.service";
        };
      };
      systemd.services.go-choir-tunnel-peer-reload = {
        description = "go-choir tunnel peer files changed";
        serviceConfig = {
          Type = "oneshot";
          ExecStart = "${pkgs.systemd}/bin/systemctl reload go-choir-tunnel-peer.service";
        };
      };
    }

    # The fence of an iptables host (Node B). Started before the interface,
    # stopped after it; its stop leaves the tunnel CLOSED (a DROP for the
    # interface that stays), never open. nix/site-tunnel-rules.sh says how
    # each instant stays at least as closed as the final ruleset.
    (lib.mkIf (!nft) {
      systemd.services.go-choir-tunnel-fence = {
        description = "go-choir tunnel fence";
        wantedBy = [ "multi-user.target" ];
        before = [ "wireguard-${ifName}.service" ];
        after = [ "network-pre.target" ];
        unitConfig.RequiresMountsFor = "/var/lib/go-choir";
        serviceConfig = hardening // netAdmin // {
          ExecStart = "${rules} fence-up";
          ExecReload = "${rules} fence-up";
          ExecStop = "${rules} fence-closed";
        };
      };
    })

    # A site whose firewall is native nftables (Node A). The NixOS nft firewall
    # drops by policy in its own table, and an accept in another table does not
    # override it, so what the tunnel and the relay need open is declared in
    # that firewall's own input rules, and the fence (what the tunnel may not
    # do) in a table of its own, where a drop is final.
    (lib.mkIf nft {
      # The NixOS firewall, when it is enabled, drops by policy in its own
      # table, and an accept in another table does not override it, so what the
      # peer's UDP and the guests' relay ports need is declared in that
      # firewall's own input rules (inert when it is disabled: then nothing
      # else drops them either).
      networking.firewall.extraInputRules = ''
        ${lib.optionalString peerOk ''ip saddr ${cfg.peerPublicAddress} udp dport ${toString cfg.listenPort} accept comment "go-choir tunnel peer"''}
        iifname "vm-*" ip daddr 127.0.0.1 tcp dport { ${csv ports} } accept comment "guests reach the home relay"
        ${lib.optionalString vmctlOn ''iifname "${ifName}" ip saddr ${cfg.homeAddress} ip daddr ${cfg.siteAddress} tcp dport ${toString cfg.vmctlPort} accept comment "home's vmctl reaches this site's vmctl"''}
      '';
      # The module's own table governs what the module governs, whether or not
      # the NixOS firewall is on: from the tunnel only replies come in and
      # nothing is forwarded either way (a drop here is final), and the
      # tunnel's UDP port is the peer's alone (every other source is dropped;
      # with no valid peer address, everyone is). One table is one nft
      # transaction when the host loads its rules (nft -f of the whole file,
      # nftables.service start and reload): there is no instant with the table
      # half there.
      networking.nftables.tables.choir-tunnel = {
        family = "inet";
        content = ''
          chain input {
            type filter hook input priority filter - 1; policy accept;
            ${lib.optionalString vmctlOn ''iifname != { "${ifName}", "lo" } ip daddr ${cfg.siteAddress} tcp dport ${toString cfg.vmctlPort} drop''}
            iifname "${ifName}" ct state established,related accept
            ${lib.optionalString vmctlOn ''iifname "${ifName}" ip saddr ${cfg.homeAddress} ip daddr ${cfg.siteAddress} tcp dport ${toString cfg.vmctlPort} accept''}
            iifname "${ifName}" drop
            ${lib.optionalString peerOk ''ip saddr ${cfg.peerPublicAddress} udp dport ${toString cfg.listenPort} accept''}
            udp dport ${toString cfg.listenPort} drop
          }
          chain forward {
            type filter hook forward priority filter - 1; policy accept;
            iifname "${ifName}" drop
            oifname "${ifName}" drop
          }
        '';
      };
    })

    # Home: every service learns the ingress's address from the one option.
    (lib.mkIf isHome {
      # Every home service believes a relayed guest's headers only from the
      # connection the ingress makes, whose source is this address: the same
      # option the ingress binds to (-bind below), so the services and the
      # ingress cannot disagree (internal/guestident; unset, they believe no
      # relayed call at all). The one place the address is written.
      systemd.services = lib.genAttrs [ "go-choir-corpusd" "go-choir-gateway" "go-choir-proxy" "go-choir-maild" "go-choir-vmctl" ]
        (_: { environment.CHOIR_RELAY_INGRESS_IP = cfg.homeAddress; });
    })

    # Home's vmctl learns its tunnel network: the only network a site's endpoint may
    # be in (internal/placement/enroll.go). The same option the interface and the
    # ingress take their address from; with no seam this is unset and no site
    # endpoint is valid. Home's proxy learns the same network and applies the same
    # rule to the endpoint of the site's row before it sends a browser's request
    # there (internal/proxy placement_route.go); with no seam no site is reachable.
    (lib.mkIf isHome {
      systemd.services.go-choir-vmctl.environment.VMCTL_TUNNEL_NET = "${cfg.homeAddress}/30";
      systemd.services.go-choir-proxy.environment.VMCTL_TUNNEL_NET = "${cfg.homeAddress}/30";
    })

    # Home: the ingress.
    (lib.mkIf isHome {
      systemd.services.go-choir-home-ingress = {
        description = "go-choir home ingress (relayed calls from sites, over the tunnel)";
        wantedBy = [ "multi-user.target" ];
        after = [ "wireguard-${ifName}.service" "go-choir-tunnel-peer.service" ] ++ cfg.ingress.after;
        # Without the interface and the rules there is nothing for it to
        # serve or fence: it waits for them, and keeps retrying (no start limit).
        requires = [ "wireguard-${ifName}.service" "go-choir-tunnel-peer.service" ] ++ cfg.ingress.requires;
        startLimitIntervalSec = 0;
        serviceConfig = daemonHardening // {
          ExecStart = "${siterelay}/bin/siterelay ingress -bind ${localAddr} -subnet ${cfg.homeAddress}/30";
          LoadCredential = cfg.ingress.loadCredential;
          Environment = cfg.ingress.environment;
          # Loopback (the services) and the tunnel's two addresses, nothing else.
          IPAddressDeny = "any";
          IPAddressAllow = [ "127.0.0.0/8" "${cfg.homeAddress}/30" ];
        };
      };
    })

    # A site whose vmctl home reaches over the tunnel: bound to the site's tunnel
    # address (vmctl's server reads SERVER_HOST), after the interface that owns it.
    # The fence above is the only thing that lets a packet reach it.
    (lib.mkIf vmctlOn {
      systemd.services.go-choir-vmctl = {
        environment.SERVER_HOST = siteAddress;
        environment.VMCTL_PORT = toString cfg.vmctlPort;
        after = [ "wireguard-${ifName}.service" ];
        requires = [ "wireguard-${ifName}.service" ];
      };
    })

    # A site that is not home: the relay.
    (lib.mkIf (!isHome) {
      assertions = [{
        assertion = site.siteId != null;
        message = "choirSeam: a site's relay signs as its site; set choirSite.siteId.";
      }];
      systemd.services.go-choir-home-relay = {
        description = "go-choir home relay (the guests' five ports, forwarded to home over the tunnel)";
        wantedBy = [ "multi-user.target" ];
        after = [ "go-choir-site-key.service" "go-choir-tunnel-peer.service" "network.target" ];
        requires = [ "go-choir-site-key.service" ];
        # Wanted, not required: a tunnel that cannot come up must leave the
        # relay answering its guests with the typed 502, not absent.
        wants = [ "go-choir-tunnel-peer.service" ];
        startLimitIntervalSec = 0;
        serviceConfig = daemonHardening // {
          ExecStart = "${siterelay}/bin/siterelay relay -site-id ${toString site.siteId} -key-file %d/site-signing-key -home-ip ${cfg.homeAddress} -listen 127.0.0.1";
          LoadCredential = [ "site-signing-key:/var/lib/go-choir/site/site-signing-key" ];
          # The guests (by the host's NAT, from their own addresses), loopback
          # and home's tunnel address.
          IPAddressDeny = "any";
          IPAddressAllow = [ "127.0.0.0/8" "${cfg.homeAddress}/32" ] ++ guestPools;
        };
      };
    })
  ];
}
