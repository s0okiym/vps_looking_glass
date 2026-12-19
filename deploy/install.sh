#!/bin/bash
# Build first. The default role is a standalone or primary dashboard.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ $EUID == 0 ]] || { echo "Run the installer as root" >&2; exit 1; }
[[ -x bin/vlg && -x bpf/build/vlg-probe ]] || { echo "Run make build first" >&2; exit 1; }
case "${1:-}" in
    --node) receiver=vlg-node; other=vlg-web; port=29100 ;;
    "")     receiver=vlg-web; other=vlg-node; port=19090 ;;
    *)      echo "Usage: deploy/install.sh [--node]" >&2; exit 1 ;;
esac
if systemctl cat "$other.service" >/dev/null 2>&1; then
    echo "Conflicting role $other.service already installed" >&2
    exit 1
fi
if ! systemctl is-active --quiet "$receiver.service" && ss -Hltn "sport = :$port" | grep -q .; then
    echo "TCP $port is already occupied" >&2
    exit 1
fi
if [[ $receiver == vlg-node ]]; then
    [[ -s /etc/vlg/peer-token && $(cat /etc/vlg/peer-token) =~ ^[0-9a-f]{64}$ ]] ||
        { echo "Provide a 64-digit lowercase hex peer token first" >&2; exit 1; }
    chown root:root /etc/vlg/peer-token
    chmod 0600 /etc/vlg/peer-token
fi
getent group vlg-feed >/dev/null || groupadd --system vlg-feed
for account in vlg-agent vlg-web; do
    if ! id "$account" >/dev/null 2>&1; then
        useradd --system -g vlg-feed -d /nonexistent -s /usr/sbin/nologin "$account"
    fi
    [[ "$(id -gn "$account")" == vlg-feed && "$(id -u "$account")" != 0 ]] || exit 1
done
install -d -o root -g root -m 0700 /etc/vlg
if [[ $receiver == vlg-web ]]; then
    if [[ ! -e /etc/vlg/password ]]; then
        (umask 077; openssl rand -hex 18 > /etc/vlg/password)
    fi
    test -s /etc/vlg/password
    chmod 0600 /etc/vlg/password
fi
install -d /usr/local/bin /usr/local/libexec
replace() {
    local src=$1 dest=$2 mode=$3
    install -o root -g root -m "$mode" "$src" "$dest.new"
    mv -fT "$dest.new" "$dest"
}
replace bin/vlg /usr/local/bin/vlg 0755
replace bpf/build/vlg-probe /usr/local/libexec/vlg-probe 0755
replace "deploy/$receiver.service" "/etc/systemd/system/$receiver.service" 0644
# Render the same privilege and resource limits for either local receiver.
agent=/etc/systemd/system/vlg-agent.service
if [[ $receiver == vlg-node ]]; then
    sed -e 's/vlg-web\.service/vlg-node.service/g' \
        -e '/^EnvironmentFile=/a Environment=VLG_PROFILE=sg' deploy/vlg-agent.service > "$agent.new"
    chmod 0644 "$agent.new"
    mv -fT "$agent.new" "$agent"
else
    replace deploy/vlg-agent.service "$agent" 0644
fi
systemd-analyze verify "$receiver.service" vlg-agent.service
systemctl daemon-reload
systemctl enable "$receiver.service" vlg-agent.service
systemctl restart "$receiver.service" vlg-agent.service
echo "Check systemctl status vlg-agent $receiver and the loopback listener on TCP $port"
