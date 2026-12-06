# The three paths that both nix/choir-home.nix (which makes the files and hands
# them to the home's units) and the host's own file (whose disk sweep, release
# retention and off-host backup read two of them) must name the same way. A
# plain attribute set so neither file depends on the other.
{
  internalTokenFile = "/var/lib/go-choir/secrets/internal-service-token";
  # The same secret as a curl header line, for root shells (CI deploy,
  # disk-gc): `curl -H @<file>` keeps it off the command line.
  internalTokenHeaderFile = "/var/lib/go-choir/secrets/internal-service-token.header";
  pgPasswordFile = "/var/lib/go-choir/secrets/pg-app-password";
}
