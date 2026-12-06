# The probe service (station S4; the deployed proof S6 declares it): a
# workload that does nothing, so a service VM's whole path (image, launch,
# tap, health) is proved without a tenant, and the guest's reach probe so the
# proof can show that a service tap reaches nothing. Nothing here holds an
# address, a host name or a secret: the caller of GET /reach names every
# target (nix/services/probe-reach.sh).
{ lib, pkgs, ... }:
{
  choirService = {
    workloadUnit = "probe-workload.service";
    reachProgram = pkgs.writeShellScript "probe-reach" ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.glibc.bin pkgs.bash ]}:$PATH"
      ${builtins.readFile ./probe-reach.sh}
    '';
  };

  systemd.services.probe-workload = {
    description = "Probe service workload";
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      ExecStart = "${pkgs.coreutils}/bin/sleep infinity";
      Restart = "always";
    };
  };
}
