{ pkgs, ... }:
let
  memoryScript = pkgs.writeShellApplication {
    name = "floatlab-zfs-memory";
    runtimeInputs = [ pkgs.gawk ];
    text = builtins.readFile ./zfs-memory.sh;
  };
  importScript = pkgs.writeShellApplication {
    name = "floatlab-import-pool";
    runtimeInputs = [ pkgs.zfs pkgs.util-linux pkgs.coreutils pkgs.gnugrep ];
    text = ''
      set -euo pipefail

      mkdir -p /run/floatlab
      if zpool list -H -o name floatlab >/dev/null 2>&1; then
        echo "floatlab pool is already imported"
      else
        pools=$(zpool import)
        if ! grep -Eq '^[[:space:]]*pool: floatlab$' <<< "$pools"; then
          echo "No FloatLab pool found"
          printf '%s\n' pool-missing > /run/floatlab/boot-mode
          exit 69 # EX_UNAVAILABLE is expected only on installer media.
        fi

        # A pool that appears active on another host must enter maintenance.
        zpool import -N -o cachefile=none floatlab
        zfs mount -a
      fi

      printf '%s\n' pool-imported > /run/floatlab/boot-mode
    '';
  };
in {
  boot.supportedFilesystems = [ "zfs" ];
  boot.kernelModules = [ "zfs" ];
  boot.zfs.forceImportRoot = false;
  environment.systemPackages = [ pkgs.zfs ];

  # Live-media default required by NixOS/OpenZFS. ZFSBootMenu supplies the
  # installed SPL host ID before the root pool is imported.
  networking.hostId = "f10a7ab0";

  systemd.services.floatlab-zfs-memory = {
    description = "Budget ZFS ARC for appliance services and update tests";
    wantedBy = [ "sysinit.target" ];
    before = [ "sysinit.target" ];
    after = [ "systemd-modules-load.service" ];
    requires = [ "systemd-modules-load.service" ];
    unitConfig.DefaultDependencies = false;
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${memoryScript}/bin/floatlab-zfs-memory";
    };
  };

  systemd.services.floatlab-zfs-import = {
    description = "Discover and import the FloatLab ZFS pool";
    wantedBy = [ "multi-user.target" ];
    before = [ "floatlab-datasets.service" "docker.service" ];
    after = [ "systemd-udev-settle.service" ];
    wants = [ "systemd-udev-settle.service" ];
    unitConfig.DefaultDependencies = false;
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${importScript}/bin/floatlab-import-pool";
      TimeoutStartSec = "90s";
    };
  };
}
