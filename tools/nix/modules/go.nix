# This function returns a list of `devenv` modules
# which are passed to `mkShell`.
#
# Search for package at:
# https://search.nixos.org/packages
{ pkgs, ... }:
[
  {
    name = "go";
    packages = [
      pkgs.gopls
      pkgs.sqlc
      pkgs.goose
     ];
    languages.go.enable = true;
  }
]
