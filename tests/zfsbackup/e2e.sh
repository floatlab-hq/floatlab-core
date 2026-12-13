#!/usr/bin/env bash
# Adapted from moddengine/modd-zfs-backup tests/e2e.sh (017f918).
set -euo pipefail
umask 077

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
state="${FLZFS_TEST_STATE:-${XDG_CACHE_HOME:-$HOME/.cache}/floatlab/flzfs-e2e}"
current="$state/current"
runs="$state/runs"
vm=flzfs-e2e
network=flzfs-e2e-net
pool="${LIBVIRT_POOL:-default}"
uri="${LIBVIRT_URI:-qemu:///system}"
ip=192.168.248.10
mac=52:54:00:26:04:82
image=ubuntu-26.04-server-cloudimg-amd64.img
image_url=https://cloud-images.ubuntu.com/releases/server/server/releases/26.04/release
base_volume=flzfs-ubuntu-26.04-base.qcow2
os_volume="$vm-os.qcow2"
source_volume="$vm-source.qcow2"
dest_volume="$vm-dest.qcow2"
seed_volume="$vm-seed.iso"
ssh_options=(-i "$state/id_ed25519" -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new -o "UserKnownHostsFile=$current/known_hosts")

for command in go cloud-localds curl flock jq qemu-img scp sha256sum ssh ssh-keygen tar virsh virt-install; do
  command -v "$command" >/dev/null || { echo "Missing prerequisite: $command" >&2; exit 1; }
done

mkdir -p "$state/cache" "$runs"
exec 9>"$state/e2e.lock"
flock -n 9 || { echo "Another flzfs VM test is running." >&2; exit 1; }

virsh_cmd() { virsh -c "$uri" "$@"; }

[[ $vm == flzfs-e2e && $network == flzfs-e2e-net ]] || exit 2

cleanup() {
  status=$?
  trap - EXIT INT TERM
  set +e
  stamp="$(date -u +%Y%m%dT%H%M%SZ)"
  artifacts="$runs/$stamp"
  mkdir -p "$artifacts"
  if ssh "${ssh_options[@]}" "ubuntu@$ip" true >/dev/null 2>&1; then
    ssh "${ssh_options[@]}" "ubuntu@$ip" 'sudo journalctl -b --no-pager; sudo zpool status; sudo zfs list -r -t all; sudo cat /run/flzfs-test/commands.log; sudo cat /run/flzfs-test/processes.log' >"$artifacts/guest.log" 2>&1
  fi
  [[ -f $current/test.log ]] && cp "$current/test.log" "$artifacts/test.log"
  [[ -s $current/coverage.out ]] && cp "$current/coverage.out" "$artifacts/coverage.out"
  if [[ ${KEEP_VM:-0} != 1 ]]; then
    virsh_cmd destroy "$vm" >/dev/null 2>&1 || true
    virsh_cmd undefine "$vm" --nvram >/dev/null 2>&1 || virsh_cmd undefine "$vm" >/dev/null 2>&1 || true
    for volume in "$os_volume" "$source_volume" "$dest_volume" "$seed_volume"; do
      virsh_cmd vol-delete --pool "$pool" "$volume" >/dev/null 2>&1 || true
    done
    virsh_cmd net-destroy "$network" >/dev/null 2>&1 || true
    virsh_cmd net-undefine "$network" >/dev/null 2>&1 || true
  else
    echo "KEEP_VM=1: retained $vm at $ip" >&2
  fi
  echo "Artifacts: $artifacts"
  exit "$status"
}

destroy() {
  KEEP_VM=0 cleanup
}

if [[ ${1:-} == destroy ]]; then
  trap - EXIT
  destroy
fi

provision() {
  if virsh_cmd dominfo "$vm" &>/dev/null || virsh_cmd net-info "$network" &>/dev/null; then
    echo "Existing test VM/network, use rerun or destroy" >&2
    exit 1
  fi
  for volume in "$os_volume" "$source_volume" "$dest_volume" "$seed_volume"; do
    if virsh_cmd vol-info --pool "$pool" "$volume" &>/dev/null; then
      echo "Existing test volume $volume" >&2
      exit 1
    fi
  done
  mkdir -p "$current"
  : >"$current/known_hosts"
  : >"$current/test.log"
  : >"$current/coverage.out"
  trap cleanup EXIT
  trap 'exit 130' INT TERM
  if [[ ! -f $state/id_ed25519 ]]; then
    ssh-keygen -q -t ed25519 -N '' -C "$vm" -f "$state/id_ed25519"
  fi
  public_key="$(<"$state/id_ed25519.pub")"

  expected="${FLZFS_IMAGE_SHA256:-$(curl -fsSL "$image_url/SHA256SUMS" | awk -v image="*$image" '$2 == image || $2 == substr(image, 2) { print $1 }')}"
  [[ $expected =~ ^[[:xdigit:]]{64}$ ]] || { echo "Could not find $image in SHA256SUMS." >&2; exit 1; }
  if [[ -n ${FLZFS_IMAGE:-} ]]; then cp "$FLZFS_IMAGE" "$state/cache/$image"; fi
  if [[ ! -f $state/cache/$image ]] || [[ $(sha256sum "$state/cache/$image" | awk '{print $1}') != "$expected" ]]; then
    curl -fL --progress-bar "$image_url/$image" -o "$state/cache/$image"
  fi
  [[ $(sha256sum "$state/cache/$image" | awk '{print $1}') == "$expected" ]]

  cached_digest="$(cat "$state/cache/base.digest" 2>/dev/null || true)"
  if [[ $cached_digest != "$expected" ]]; then
    virsh_cmd vol-delete --pool "$pool" "$base_volume" >/dev/null 2>&1 || true
  fi
  if ! virsh_cmd vol-info --pool "$pool" "$base_volume" >/dev/null 2>&1; then
    virtual_size="$(qemu-img info --output=json "$state/cache/$image" | jq -r '."virtual-size"')"
    cat >"$current/base.xml" <<EOF
<volume>
  <name>$base_volume</name>
  <capacity unit="bytes">$virtual_size</capacity>
  <target><format type="qcow2"/></target>
</volume>
EOF
    virsh_cmd vol-create --pool "$pool" "$current/base.xml"
    virsh_cmd vol-upload --pool "$pool" "$base_volume" "$state/cache/$image" --sparse
    printf '%s\n' "$expected" >"$state/cache/base.digest"
  fi

  virsh_cmd vol-create-as --pool "$pool" "$os_volume" 16G --format qcow2 --backing-vol "$base_volume" --backing-vol-format qcow2
  virsh_cmd vol-create-as --pool "$pool" "$source_volume" 8G --format qcow2
  virsh_cmd vol-create-as --pool "$pool" "$dest_volume" 8G --format qcow2

  cat >"$current/user-data" <<EOF
#cloud-config
package_update: true
packages: [zfsutils-linux, openssh-server, ca-certificates]
ssh_authorized_keys:
  - $public_key
users:
  - default
  - name: flsource
    shell: /bin/bash
    lock_passwd: true
runcmd:
  - [modprobe, zfs]
  - [mkdir, -p, /root/.ssh, /run/flzfs-test]
  - [ssh-keygen, -q, -t, ed25519, -N, '', -f, /root/.ssh/id_ed25519]
  - [bash, -c, 'cp /root/.ssh/id_ed25519.pub /root/.ssh/authorized_keys']
  - [bash, -c, 'install -D -m 0600 -o flsource -g flsource /root/.ssh/id_ed25519.pub /home/flsource/.ssh/authorized_keys']
  - [bash, -c, 'touch /run/flzfs-test/{commands,processes}.log && chmod 0666 /run/flzfs-test/*.log']
  - [bash, -c, 'ssh-keyscan -H 127.0.0.1 > /root/.ssh/known_hosts']
  - [zpool, create, -f, -o, cachefile=none, -O, mountpoint=none, flsource, /dev/disk/by-id/virtio-flzfs-src-e2e]
  - [zpool, create, -f, -o, cachefile=none, -O, mountpoint=none, flbackup, /dev/disk/by-id/virtio-flzfs-dst-e2e]
  - [zfs, allow, -u, flsource, 'create,destroy,snapshot,hold,release,send,mount,userprop', flsource]
EOF
  printf 'instance-id: %s\nlocal-hostname: %s\n' "$vm" "$vm" >"$current/meta-data"
  cloud-localds "$current/seed.iso" "$current/user-data" "$current/meta-data"
  virsh_cmd vol-create-as --pool "$pool" "$seed_volume" "$(stat -c %s "$current/seed.iso")" --format raw
  virsh_cmd vol-upload --pool "$pool" "$seed_volume" "$current/seed.iso"

  cat >"$current/network.xml" <<EOF
<network>
  <name>$network</name>
  <forward mode="nat"/>
  <ip address="192.168.248.1" netmask="255.255.255.0">
    <dhcp><host mac="$mac" name="$vm" ip="$ip"/></dhcp>
  </ip>
</network>
EOF
  virsh_cmd net-define "$current/network.xml"
  virsh_cmd net-start "$network"

  virt-install --connect "$uri" --name "$vm" --memory 4096 --vcpus 4 --cpu host-passthrough \
    --import --osinfo ubuntu24.04 --boot uefi \
    --disk "vol=$pool/$os_volume,bus=virtio" \
    --disk "vol=$pool/$source_volume,bus=virtio,serial=flzfs-src-e2e" \
    --disk "vol=$pool/$dest_volume,bus=virtio,serial=flzfs-dst-e2e" \
    --disk "vol=$pool/$seed_volume,device=cdrom" \
    --network "network=$network,model=virtio,mac=$mac" --graphics none --noautoconsole

  echo "Waiting for Ubuntu cloud-init at $ip..."
  cloud_ready=0
  for _ in {1..180}; do
    cloud_status="$(ssh "${ssh_options[@]}" "ubuntu@$ip" cloud-init status 2>/dev/null || true)"
    if [[ $cloud_status == *'status: done'* ]]; then
      cloud_ready=1
      break
    fi
    if [[ $cloud_status == *'status: error'* ]]; then
      echo "cloud-init failed: $cloud_status" >&2
      exit 1
    fi
    sleep 2
  done
  (( cloud_ready == 1 )) || { echo "Timed out waiting for cloud-init." >&2; exit 1; }

}

if [[ ${1:-} == rerun ]]; then
  virsh_cmd dominfo "$vm" >/dev/null
  trap cleanup EXIT
else
  provision
fi
cd "$root"
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
go build -cover -coverpkg=./cmd/flzfs,./pkg/zfsbackup -o "$current/flzfs" ./cmd/flzfs
go test -c -tags=integration -o "$current/suite" ./tests/zfsbackup
scp "${ssh_options[@]}" "$current/flzfs" "$current/suite" tests/zfsbackup/fixtures/{zfs,ssh} "ubuntu@$ip:/tmp/"
# The caller supplies a literal remote command.
# shellcheck disable=SC2029
guest() { ssh "${ssh_options[@]}" "ubuntu@$ip" "$@"; }
guest 'sudo install -m 0755 /tmp/zfs /tmp/ssh /tmp/flzfs /usr/local/bin/ && sudo mkdir -p /run/flzfs-test/coverage'
guest 'sudo env FLZFS_INTEGRATION=1 GOCOVERDIR=/run/flzfs-test/coverage /tmp/suite -test.v -test.timeout=10m' 2>&1 | tee "$current/test.log"
guest 'sudo tar -C /run/flzfs-test/coverage -cf - .' >"$current/coverage.tar"
cov=$(mktemp -d "$runs/coverage.XXXXXX")
tar -C "$cov" -xf "$current/coverage.tar"
go tool covdata textfmt -i="$cov" -o "$current/coverage.out"
go tool cover -func="$current/coverage.out" | tail -1
