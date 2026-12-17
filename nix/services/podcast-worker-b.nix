# Secondary podcast worker service VM placed on Node B (choirSite.services.podcast-worker-b).
# Reuses nix/services/podcast-worker.nix unchanged except for its Node B sizing (5 tstt jobs on
# 6 vCPUs / 4608 MiB), its home-hosted loopback proxy path, and multi-worker coordination flags:
#   - server = http://127.0.0.1:18082 + homeProxyPort = 18082 + ownAddressTcpPorts = [ 18082 ]:
#     on home (Node B), CHOIR-GUEST-EGRESS drops hairpins to choir.news:443 by design (SEC-03,
#     docs/design/service-vm-build-plan-2026-12-06.md section 1d). The zero-credential unit
#     go-choir-podcast-api-proxy forwards 127.0.0.1:18082 to the tap gateway's port 8082, which
#     the host's service tap policy (reach.host_tcp = [ 8082 ]) DNATs to 127.0.0.1:8082 (proxy).
#     The feeds process keeps its loopback-only cleartext key guard and its nftables fence
#     admits only TCP 18082 on lo.
#   - --worker-id podcast-worker-b: coordinates transcription with Node A's podcast-worker via
#     short-TTL server-side episode leases + periodic renewal
#   - --no-intake and --no-repair: Node A's primary podcast-worker owns polling the 500-feed RSS
#     catalog and running fingerprint repair so both hosts do not double-poll every feed
#   - --local-tracks-only: matches clips for episodes this worker transcribed (whose fingerprint
#     tracks live on this VM's own persistent disk)
# One-time host secret on Node B (owner/lead provisioned, mode 0600, root:root):
#   /var/lib/go-choir/service-secrets/podcast-worker-b/podcast-api-key
{ lib, ... }:
{
  imports = [ ./podcast-worker.nix ];

  choirPodcastWorker = {
    server = lib.mkForce "http://127.0.0.1:18082";
    homeProxyPort = lib.mkForce 18082;
    ownAddressTcpPorts = lib.mkForce [ 18082 ];
    # five tstt jobs at once, one thread each, on Node B's six vCPUs (docs/reference/tstt.md):
    # decode MemoryHigh = 300 + 450*5 = 2550 MiB (max 2900 MiB), feeds MemoryMax 1 GiB (1024 MiB);
    # together 3924 MiB inside 4608 MiB (684 MiB headroom).
    jobs = lib.mkForce 5;
    workerId = lib.mkForce "podcast-worker-b";
    maxEpisodes = lib.mkForce 150;
    enableIntake = lib.mkForce false;
    localTracksOnly = lib.mkForce true;
    enableRepair = lib.mkForce false;
  };
}
