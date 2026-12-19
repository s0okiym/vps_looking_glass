#!/bin/bash
# Build first. This installs only the two VLG units, never restarts other services.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ $EUID == 0 ]] || { echo "Run the installer as root" >&2; exit 1; }
[[ -x bin/vlg && -x bpf/build/vlg-probe ]] || { echo "Run make build first" >&2; exit 1; }
if ! systemctl is-active --quiet vlg-web.service && ss -Hltn 'sport = :19090' | grep -q .; then
    echo "TCP 19090 is already occupied" >&2
    exit 1
fi
getent group vlg-feed >/dev/null || groupadd --system vlg-feed
for account in vlg-agent vlg-web; do
    if ! id "$account" >/dev/null 2>&1; then
        useradd --system -g vlg-feed -d /nonexistent -s /usr/sbin/nologin "$account"
    fi
    [[ "$(id -gn "$account")" == vlg-feed && "$(id -u "$account")" != 0 ]] || exit 1
done
install -d -o root -g root -m 0700 /etc/vlg
if [[ ! -e /etc/vlg/password ]]; then
    (umask 077; openssl rand -hex 18 > /etc/vlg/password)
fi
test -s /etc/vlg/password
chmod 0600 /etc/vlg/password
install -d /usr/local/bin /usr/local/libexec
replace() {
    local src=$1 dest=$2 mode=$3
    install -o root -g root -m "$mode" "$src" "$dest.new"
    mv -fT "$dest.new" "$dest"
}
replace bin/vlg /usr/local/bin/vlg 0755
replace bpf/build/vlg-probe /usr/local/libexec/vlg-probe 0755
for name in vlg-web vlg-agent; do
    replace "deploy/$name.service" "/etc/systemd/system/$name.service" 0644
done
systemd-analyze verify vlg-web.service vlg-agent.service
systemctl daemon-reload
systemctl enable vlg-web.service vlg-agent.service
systemctl restart vlg-web.service vlg-agent.service
echo "Check systemctl status vlg-{agent,web} and connect over an SSH tunnel to 127.0.0.1:19090"
