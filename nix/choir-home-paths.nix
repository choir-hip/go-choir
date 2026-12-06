# The paths that both nix/choir-home.nix (which makes the files and hands
# them to the home's units) and the host's own file (whose disk sweep, release
# retention and off-host backup read some of them) must name the same way. A
# plain attribute set so neither file depends on the other.
{
  internalTokenFile = "/var/lib/go-choir/secrets/internal-service-token";
  # The same secret as a curl header line, for root shells (CI deploy,
  # disk-gc): `curl -H @<file>` keeps it off the command line.
  internalTokenHeaderFile = "/var/lib/go-choir/secrets/internal-service-token.header";
  pgPasswordFile = "/var/lib/go-choir/secrets/pg-app-password";

  # Where the home's durable state trees are (docs/reference/HOME-STATE-LAYOUT.md).
  # The ONE place their values are written: the layout change that puts them in one
  # subvolume changes these values and nothing else. Today every value is where the
  # Go code and the scripts always put it (each default below equals the
  # compiled-in default, which a test holds equal).
  state = {
    authDir = "/var/lib/go-choir/auth";
    mailDir = "/var/lib/go-choir/mail";
    platformArtifactsDir = "/var/lib/go-choir/platform-artifacts";
    # the platform signing key and the key escrow's key and its sealed copy: in the
    # file store today, beside the keys when the layout moves (CORPUSD_KEY_DIR)
    keyDir = "/var/lib/go-choir/platform-artifacts";
    frontImportanceDir = "/var/lib/go-choir/front-importance";
    # the gateway's receipts and search-health database (GATEWAY_JEV_RECEIPT_PATH,
    # CHOIR_SEARCH_HEALTH_PATH)
    gatewayDir = "/var/lib/go-choir/gateway";
    # the gateway's identity and spend files (rewritten by rename while it runs)
    gatewayFilesDir = "/var/lib/go-choir";
    # the controller's own records (VMCTL_RECORDS_DIR); the computers' images stay in vm-state
    vmRecordsDir = "/var/lib/go-choir/vm-state";
  };
}
