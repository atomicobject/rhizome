#!/usr/bin/env bash
set -euo pipefail

RUN_ID="__RUN_ID__"
BUCKET="__BUCKET__"
REGION="__REGION__"
BOOTSTRAP_PREFIX="__BOOTSTRAP_PREFIX__"
MEMPOOL_SPEC="__MEMPOOL_SPEC__"
MIN_MEMPOOL_MIB="__MIN_MEMPOOL_MIB__"
FIRECRACKER_VERSION="__FIRECRACKER_VERSION__"
FIRECRACKER_TGZ_SHA256="__FIRECRACKER_TGZ_SHA256__"
RELAY_SHA256="__RELAY_SHA256__"
HOST_AGENT_SHA256="__HOST_AGENT_SHA256__"
REQUIRE_OVERCOMMIT="__REQUIRE_OVERCOMMIT__"

install -d -m 0755 /etc/rhizome-direct /usr/local/lib/rhizome-direct /var/lib/rhizome-direct /run/rhizome-direct

fetch_verified() {
  local key="$1"
  local dest="$2"
  local expected="$3"
  aws s3api get-object --region "$REGION" --bucket "$BUCKET" --key "${BOOTSTRAP_PREFIX}/${key}" "${dest}.tmp" >/dev/null
  echo "${expected}  ${dest}.tmp" | sha256sum -c - >/dev/null
  mv "${dest}.tmp" "$dest"
}

fetch_verified "host_agent.py" "/usr/local/lib/rhizome-direct/host_agent.py" "$HOST_AGENT_SHA256"
chmod 0755 /usr/local/lib/rhizome-direct/host_agent.py

fetch_verified "relay" "/usr/local/bin/relay" "$RELAY_SHA256"
chmod 0755 /usr/local/bin/relay
ln -sf /usr/local/bin/relay /relay

fetch_verified "firecracker-${FIRECRACKER_VERSION}-aarch64.tgz" "/tmp/firecracker.tgz" "$FIRECRACKER_TGZ_SHA256"
rm -rf /tmp/fc-unpack
mkdir -p /tmp/fc-unpack
tar -xzf /tmp/firecracker.tgz -C /tmp/fc-unpack
FC_BIN="$(find /tmp/fc-unpack -type f -name "firecracker-${FIRECRACKER_VERSION}-aarch64" | head -n 1)"
if [[ -z "$FC_BIN" ]]; then
  echo "missing firecracker binary inside tarball" >&2
  exit 1
fi
install -m 0755 "$FC_BIN" /usr/local/bin/firecracker
FIRECRACKER_BIN_SHA256="$(sha256sum /usr/local/bin/firecracker | awk '{print $1}')"
rm -rf /tmp/fc-unpack /tmp/firecracker.tgz

cat > /etc/rhizome-direct/host-config.json <<EOF
{
  "run_id": "${RUN_ID}",
  "min_mempool_mib": ${MIN_MEMPOOL_MIB},
  "require_cpu_overcommit": ${REQUIRE_OVERCOMMIT},
  "firecracker_version": "${FIRECRACKER_VERSION}",
  "firecracker_sha256": "${FIRECRACKER_BIN_SHA256}",
  "relay_sha256": "${RELAY_SHA256}"
}
EOF
chmod 0644 /etc/rhizome-direct/host-config.json

cat > /etc/systemd/system/rhizome-direct-ready.service <<'EOF'
[Unit]
Description=Rhizome Direct Nitro Sandbox Preflight
After=network-online.target amazon-ssm-agent.service
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/python3 /usr/local/lib/rhizome-direct/host_agent.py preflight --config /etc/rhizome-direct/host-config.json
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable rhizome-direct-ready.service

if ! grep -q "nitro_enclaves.mempool=" /proc/cmdline; then
  if [[ ! -f /var/lib/rhizome-direct/mempool-rebooted ]]; then
    grubby --update-kernel=ALL --args="nitro_enclaves.mempool=${MEMPOOL_SPEC}"
    date +%s%3N > /var/lib/rhizome-direct/mempool-rebooted
    systemctl reboot
    exit 0
  fi
fi

systemctl start rhizome-direct-ready.service || true
