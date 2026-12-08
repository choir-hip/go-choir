# Which site is home: the one line that says which host is home (a planned
# switch of home was designed on this line and retired on 2026-12-08).
#
# Read by nix/choir-host.nix, which sets choirSite.isHome on a host whose
# choirHost.name equals this value, and by nothing else. The names are the
# site ids the sites table holds (node-b is the id vmctl defaults to). Moving
# home is this line and the two `ci.yml` steps that name the hosts; it is
# reviewed on a branch, built on both hosts ahead of time, and pushed after
# both hosts have activated their builds.
#
# A plain attribute set, not a module, so a script can read it with
# `nix eval --json --file nix/home.nix`.
{
  site = "node-b";
}
