{ lib, pkgs, floatlab-binaries, integrationCoverage ? false, ... }:
{
  networking.useNetworkd = true;
  networking.useDHCP = lib.mkForce false;
  networking.networkmanager.enable = lib.mkForce false;
  networking.firewall.allowedTCPPorts = [ 8080 8443 ];
  # The hostmesh nft input chain marks only the active peer IP/port pairs.
  # A port with no matching membership rule stays closed.
  networking.firewall.extraCommands = ''
    ip46tables -A nixos-fw -p udp --dport 51820:52075 -m mark --mark 0x464c5747 -j nixos-fw-accept
    ip6tables -C FORWARD -m mark --mark 0x464c -j ACCEPT 2>/dev/null ||
      ip6tables -I FORWARD -m mark --mark 0x464c -j ACCEPT
  '';
  networking.firewall.extraStopCommands = ''
    ip6tables -D FORWARD -m mark --mark 0x464c -j ACCEPT 2>/dev/null || true
  '';
  boot.kernel.sysctl."net.ipv6.conf.all.forwarding" = 1;
  boot.kernelModules = [ "wireguard" ];
  systemd.network.enable = true;
  systemd.network.wait-online.extraArgs = [ "--interface=floatlab-lan:routable" "--ipv4" ];
  services.resolved.enable = true;

  # Hostd owns topology and static/service addresses. Networkd handles only the
  # dynamically generated DHCP configuration matching floatlab-lan.
  systemd.network.config.networkConfig = {
    ManageForeignRoutes = false;
    ManageForeignRoutingPolicyRules = false;
  };

  systemd.services.floatlab-network-config = {
    description = "Reconcile FloatLab host networking from network.toml";
    wantedBy = [ "multi-user.target" ];
    requires = [ "floatlab-datasets.service" "systemd-networkd.service" "systemd-resolved.service" ] ++ lib.optional integrationCoverage "floatlab-integration-coverage.service";
    after = [ "floatlab-datasets.service" "systemd-networkd.service" "systemd-resolved.service" ] ++ lib.optional integrationCoverage "floatlab-integration-coverage.service";
    environment = lib.optionalAttrs integrationCoverage { GOCOVERDIR = "/floatlab/system/integration-coverage"; };
    before = [ "network-online.target" "floatlab-hostd.service" "floatlab-core-stack.service" ];
    path = with pkgs; [ coreutils systemd ethtool ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${floatlab-binaries}/bin/floatlab-hostd network init";
      TimeoutStartSec = "60s";
    };
  };
  systemd.services.floatlab-integration-coverage = lib.mkIf integrationCoverage {
    description = "Prepare persistent integration coverage outside rollback datasets";
    requires = [ "floatlab-datasets.service" ];
    after = [ "floatlab-datasets.service" ];
    before = [ "floatlab-network-config.service" "floatlab-hostd.service" ];
    path = [ pkgs.zfs pkgs.coreutils ];
    serviceConfig = { Type = "oneshot"; RemainAfterExit = true; };
    script = ''
      if ! zfs list -H floatlab/system/integration-coverage >/dev/null 2>&1; then
        zfs create -o mountpoint=/floatlab/system/integration-coverage floatlab/system/integration-coverage
      fi
      if [ "$(zfs get -H -o value mounted floatlab/system/integration-coverage)" != yes ]; then
        zfs mount floatlab/system/integration-coverage
      fi
      mkdir -p /floatlab/system/integration-coverage
      chmod 1777 /floatlab/system/integration-coverage
    '';
  };
}
