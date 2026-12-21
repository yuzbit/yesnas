#!/bin/sh
# Install the storage management component (mounting, formatting and deleting storage pools needs root). Usage: sudo sh deploy/helper.sh
set -eu
cd "$(dirname "$0")/.."
[ "$(id -u)" = 0 ] && [ -n "${SUDO_UID:-}" ] || { echo "Please run with sudo"; exit 1; }
command -v smbd >/dev/null && command -v exportfs >/dev/null || { apt-get -q update && DEBIAN_FRONTEND=noninteractive apt-get -q -y install samba nfs-kernel-server; }
need=""
command -v rsync >/dev/null || need="$need rsync"
command -v mount.cifs >/dev/null || need="$need cifs-utils"
command -v ssh-keygen >/dev/null || need="$need openssh-client"
command -v iw >/dev/null || need="$need iw"
command -v smbclient >/dev/null || need="$need smbclient"
[ -e /usr/lib/systemd/system/wsdd-server.service ] || need="$need wsdd-server"
command -v rclone >/dev/null && command -v fusermount3 >/dev/null || need="$need rclone fuse3"
# VM, only on supported CPUs
[ ! -e /dev/kvm ] || { command -v qemu-system-x86_64 && command -v qemu-img && command -v swtpm && [ -e /usr/share/OVMF/OVMF_CODE_4M.fd ]; } >/dev/null || need="$need qemu-system-x86 qemu-utils ovmf swtpm"
[ -z "$need" ] || { apt-get -q update && DEBIAN_FRONTEND=noninteractive apt-get -q -y install --no-install-recommends $need; }
# Let the admin page use ports from 80 up, like 443, without running as root (the USB image sets the same)
printf 'net.ipv4.ip_unprivileged_port_start = 80\n' > /etc/sysctl.d/60-yesnas-web.conf
sysctl -q -p /etc/sysctl.d/60-yesnas-web.conf
install -D -o root -g root -m 755 bin/yesnas-helper /usr/local/lib/yesnas/yesnas-helper
[ ! -x bin/rclone ] || install -o root -g root -m 755 bin/rclone /usr/local/lib/yesnas/rclone
sed "s/@UID@/$SUDO_UID/; s/@GID@/$SUDO_GID/" deploy/yesnas-helper.service > /etc/systemd/system/yesnas-helper.service
systemctl daemon-reload
systemctl enable yesnas-helper.service
systemctl restart yesnas-helper.service
echo "Storage management component installed"
