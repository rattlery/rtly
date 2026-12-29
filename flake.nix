{
  description = "rtly, the package manager for Rattle";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      release = builtins.fromJSON (builtins.readFile ./nix/release.json);
    in
    {
      packages = nixpkgs.lib.genAttrs (builtins.attrNames release.systems) (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          inherit (release.systems.${system}) file sha256;
          rtly = pkgs.stdenvNoCC.mkDerivation {
            pname = "rtly";
            inherit (release) version;
            src = pkgs.fetchurl {
              url = "https://github.com/rattlery/rtly/releases/download/v${release.version}/${file}";
              inherit sha256;
            };
            sourceRoot = ".";
            dontFixup = true;
            installPhase = "install -Dm755 rtly $out/bin/rtly";
            meta = {
              homepage = "https://rattlery.dev";
              license = pkgs.lib.licenses.asl20;
              mainProgram = "rtly";
            };
          };
        in
        {
          inherit rtly;
          default = rtly;
        }
      );
    };
}
