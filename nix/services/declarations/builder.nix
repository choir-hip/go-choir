# The builder service's declaration on Node A (station BV3 of docs/design/builder-service-vm-2026-12-08.md,
# section 5): 4 vCPU, 8 GiB, a 96 GiB data disk, the reach {dns, 443} and the one secret, `builder-api-key`
# (the service:builder key, put on the secrets disk by the site; a name here, never a value). The image is
# nix/services/builder.nix.
#
# Imported by Node A's own NixOS configuration, which is not in this repository. Importing it declares the
# service and raises the site's service budget to what the builder and the podcast worker's declaration
# (2 vCPU, 2048 MiB, up to 4096, 8 GiB) and the probe (320 MiB charged) need together:
#
#   memory: builder 8192 + 64 (the VMM's overhead, internal/servicecontract ServiceVMMOverheadMiB) = 8256;
#           podcast worker at its ceiling 4096 + 64 = 4160; probe 256 + 64 = 320; sum 12736, budget 14336.
#   disk:   builder 96 + worker 8 + probe 1 = 105, budget 128.
#
# The start floors are unchanged (minFreeMemMiB 4096, minFreeDiskGiB 20): a start that would cross them is
# refused. A site that sets either budget value itself gets an evaluation error (two definitions), which is
# the signal to drop its own. The CPU weight of a service is not here: vmmanager gives every service 25
# against a computer's 100 (internal/vmmanager ServiceJailerCPUWeight).
#
# Rollback: remove the import from Node A's configuration and deploy; the service is then no longer in the
# ceiling and the supervisor stops it. The key is revoked on the platform.
{ ... }:
{
  choirSite.services.builder = {
    site = "node-a";
    vcpu = 4;
    memMiB = 8192;
    diskGiB = 96;
    reach = { dns = true; publicTcp = [ 443 ]; };
    secrets = [ "builder-api-key" ];
  };
  choirSite.serviceBudget = { memMiB = 14336; diskGiB = 128; };
}
