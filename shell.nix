{ pkgs ? import <nixpkgs> { } }:

pkgs.mkShell {
  packages = [
    pkgs.go
    pkgs.air
    pkgs.ko
    # Headless browser that `spectrum --save` drives to crawl and record sites.
    pkgs.chromium
  ];

  shellHook = ''
    # A user-level LD_LIBRARY_PATH (e.g. a newer alsa-lib) makes nixpkgs chromium crash on start.
    unset LD_LIBRARY_PATH
    export CHROME_PATH=${pkgs.chromium}/bin/chromium
  '';
}
