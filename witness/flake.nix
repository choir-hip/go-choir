{
  # The witness machine (station C1; docs/reference/WITNESS.md). DEFINED, NOT DEPLOYED.
  #
  # A flake of its own, in this directory, so that nothing here is an input of the
  # guest content digest or the guest floor digest (scripts/guest-content-digest
  # hashes the root flake.nix, flake.lock and nix/, not this directory): defining or
  # changing the witness refreshes no computer. It is used as a subdirectory flake of
  # the repository, so the module can read ../scripts/choir-witness-probe:
  #   git+file:///path/to/checkout?dir=witness#choir-witness
  # Its nixpkgs is the same revision the root flake.lock pins; bump it by hand with
  # the root's (a stale pin here changes only the witness).
  description = "the choir witness: a small machine outside both servers";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  outputs = { self, nixpkgs }: {
    nixosConfigurations.choir-witness = nixpkgs.lib.nixosSystem {
      system = "aarch64-linux";
      modules = [
        "${nixpkgs}/nixos/modules/virtualisation/amazon-image.nix"
        ./choir-witness.nix
      ];
    };
  };
}
