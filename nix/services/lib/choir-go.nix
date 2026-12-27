# A copy of flake.nix's choirGoRelease and mkChoirGo, for a service image, which is
# evaluated from the pinned inputs with no flake (station W3, design section 8). flake.nix
# is on the guest floor and cannot be imported or edited, so the text is copied and
# scripts/check-service-worker-image-inputs fails when the version, the hash or the function
# differs from flake.nix's. Evaluates to mkChoirGo: a function of a package set.
let
  choirGoRelease = {
    version = "1.27.5";
    hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
  };
  mkChoirGo = p:
    if p.lib.versionAtLeast p.go_1_27.version choirGoRelease.version then p.go_1_27
    else p.go_1_27.overrideAttrs (_: {
      inherit (choirGoRelease) version;
      src = p.fetchurl {
        url = "https://go.dev/dl/go${choirGoRelease.version}.src.tar.gz";
        inherit (choirGoRelease) hash;
      };
    });
in
mkChoirGo
