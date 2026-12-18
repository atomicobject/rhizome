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
NITROSTREAM_SHA256="__NITROSTREAM_SHA256__"
NITROSTREAM_PORT="__NITROSTREAM_PORT__"
NITROSTREAM_CA_SHA256="__NITROSTREAM_CA_SHA256__"
NITROSTREAM_CERT_SHA256="__NITROSTREAM_CERT_SHA256__"
NITROSTREAM_KEY_SHA256="__NITROSTREAM_KEY_SHA256__"
REQUIRE_OVERCOMMIT="__REQUIRE_OVERCOMMIT__"

install -d -m 0755 /etc/rhizome-direct /usr/local/lib/rhizome-direct /var/lib/rhizome-direct /run/rhizome-direct
install -d -m 0700 /etc/rhizome-direct/tls

json_field() {
  printf '%s' "$1" | tr -d '\r\n' | sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p"
}

hex_encode() {
  printf '%s' "$1" | od -An -tx1 | tr -d ' \n'
}

hmac_sha256_hex() {
  local hexkey="$1"
  local msg="$2"
  printf '%s' "$msg" | openssl dgst -sha256 -mac HMAC -macopt "hexkey:${hexkey}" -hex | awk '{print $NF}'
}

build_sigv4_auth_header() {
  local host="$1"
  local canonical_uri="$2"
  local region="$3"
  local amz_date="$4"
  local access_key="$5"
  local secret_key="$6"
  local session_token="$7"
  local payload_hash="$8"

  local date_stamp="${amz_date:0:8}"
  local signed_headers="host;x-amz-content-sha256;x-amz-date;x-amz-security-token"
  local canonical_request req_hash credential_scope string_to_sign
  local k_secret k_date k_region k_service k_signing signature

  canonical_request="$(printf 'GET\n%s\n\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\nx-amz-security-token:%s\n\n%s\n%s' \
    "$canonical_uri" "$host" "$payload_hash" "$amz_date" "$session_token" "$signed_headers" "$payload_hash")"
  req_hash="$(printf '%s' "$canonical_request" | openssl dgst -sha256 -hex | awk '{print $NF}')"
  credential_scope="${date_stamp}/${region}/s3/aws4_request"
  string_to_sign="$(printf 'AWS4-HMAC-SHA256\n%s\n%s\n%s' "$amz_date" "$credential_scope" "$req_hash")"

  k_secret="$(hex_encode "AWS4${secret_key}")"
  k_date="$(hmac_sha256_hex "$k_secret" "$date_stamp")"
  k_region="$(hmac_sha256_hex "$k_date" "$region")"
  k_service="$(hmac_sha256_hex "$k_region" "s3")"
  k_signing="$(hmac_sha256_hex "$k_service" "aws4_request")"
  signature="$(hmac_sha256_hex "$k_signing" "$string_to_sign")"
  printf 'AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s' \
    "$access_key" "$credential_scope" "$signed_headers" "$signature"
}

fetch_hostagent_sigv4() {
  local key="$1"
  local dest="$2"
  local expected="$3"
  local imds_base="http://169.254.169.254"

  local imds_token role_name creds_json access_key secret_key session_token
  imds_token="$(curl -fsS --connect-timeout 5 --max-time 10 -X PUT \
    -H "X-aws-ec2-metadata-token-ttl-seconds: 60" \
    "${imds_base}/latest/api/token")"
  role_name="$(curl -fsS --connect-timeout 5 --max-time 10 \
    -H "X-aws-ec2-metadata-token: ${imds_token}" \
    "${imds_base}/latest/meta-data/iam/security-credentials/" | head -n 1)"
  creds_json="$(curl -fsS --connect-timeout 5 --max-time 10 \
    -H "X-aws-ec2-metadata-token: ${imds_token}" \
    "${imds_base}/latest/meta-data/iam/security-credentials/${role_name}")"

  access_key="$(json_field "$creds_json" "AccessKeyId")"
  secret_key="$(json_field "$creds_json" "SecretAccessKey")"
  session_token="$(json_field "$creds_json" "Token")"
  if [[ -z "$access_key" || -z "$secret_key" || -z "$session_token" ]]; then
    echo "missing IMDSv2 role credentials" >&2
    exit 1
  fi

  local amz_date host canonical_uri payload_hash auth_header
  amz_date="$(date -u +%Y%m%dT%H%M%SZ)"
  host="${BUCKET}.s3.${REGION}.amazonaws.com"
  canonical_uri="/${BOOTSTRAP_PREFIX}/${key}"
  payload_hash="e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
  auth_header="$(build_sigv4_auth_header "$host" "$canonical_uri" "$REGION" "$amz_date" "$access_key" "$secret_key" "$session_token" "$payload_hash")"

  curl -fsS --connect-timeout 10 --max-time 120 \
    -H "Host: ${host}" \
    -H "x-amz-content-sha256: ${payload_hash}" \
    -H "x-amz-date: ${amz_date}" \
    -H "x-amz-security-token: ${session_token}" \
    -H "Authorization: ${auth_header}" \
    "https://${host}${canonical_uri}" \
    -o "${dest}.tmp"
  echo "${expected}  ${dest}.tmp" | sha256sum -c - >/dev/null
  mv "${dest}.tmp" "$dest"
  unset imds_token role_name creds_json access_key secret_key session_token auth_header
}

HOST_AGENT_BIN="/usr/local/lib/rhizome-direct/hostagent"
fetch_hostagent_sigv4 "hostagent" "$HOST_AGENT_BIN" "$HOST_AGENT_SHA256"
chmod 0755 "$HOST_AGENT_BIN"

"$HOST_AGENT_BIN" fetch \
  --region "$REGION" \
  --bucket "$BUCKET" \
  --key "${BOOTSTRAP_PREFIX}/relay" \
  --dest "/usr/local/bin/relay" \
  --sha256 "$RELAY_SHA256" \
  --mode 0755 >/dev/null
ln -sf /usr/local/bin/relay /relay

"$HOST_AGENT_BIN" fetch \
  --region "$REGION" \
  --bucket "$BUCKET" \
  --key "${BOOTSTRAP_PREFIX}/firecracker-${FIRECRACKER_VERSION}-aarch64.tgz" \
  --dest "/tmp/firecracker.tgz" \
  --sha256 "$FIRECRACKER_TGZ_SHA256" \
  --mode 0600 >/dev/null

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
ExecStart=/usr/local/lib/rhizome-direct/hostagent preflight --config /etc/rhizome-direct/host-config.json
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable rhizome-direct-ready.service

if [[ -n "$NITROSTREAM_SHA256" ]]; then
  "$HOST_AGENT_BIN" fetch \
    --region "$REGION" \
    --bucket "$BUCKET" \
    --key "${BOOTSTRAP_PREFIX}/nitrostream" \
    --dest "/usr/local/bin/nitrostream" \
    --sha256 "$NITROSTREAM_SHA256" \
    --mode 0755 >/dev/null

  if [[ -n "$NITROSTREAM_CA_SHA256" && -n "$NITROSTREAM_CERT_SHA256" && -n "$NITROSTREAM_KEY_SHA256" ]]; then
    "$HOST_AGENT_BIN" fetch \
      --region "$REGION" --bucket "$BUCKET" \
      --key "${BOOTSTRAP_PREFIX}/tls/ca.pem" \
      --dest "/etc/rhizome-direct/tls/ca.pem" \
      --sha256 "$NITROSTREAM_CA_SHA256" --mode 0600 >/dev/null
    "$HOST_AGENT_BIN" fetch \
      --region "$REGION" --bucket "$BUCKET" \
      --key "${BOOTSTRAP_PREFIX}/tls/host.pem" \
      --dest "/etc/rhizome-direct/tls/host.pem" \
      --sha256 "$NITROSTREAM_CERT_SHA256" --mode 0600 >/dev/null
    "$HOST_AGENT_BIN" fetch \
      --region "$REGION" --bucket "$BUCKET" \
      --key "${BOOTSTRAP_PREFIX}/tls/host-key.pem" \
      --dest "/etc/rhizome-direct/tls/host-key.pem" \
      --sha256 "$NITROSTREAM_KEY_SHA256" --mode 0600 >/dev/null
  fi

  cat > /usr/local/lib/rhizome-direct/start-nitrostream.sh <<EOF
#!/usr/bin/env bash
set -euo pipefail
IMDS_TOKEN="\$(curl -fsS --connect-timeout 5 --max-time 10 -X PUT -H "X-aws-ec2-metadata-token-ttl-seconds: 60" http://169.254.169.254/latest/api/token)"
PRIVATE_IP="\$(curl -fsS --connect-timeout 5 --max-time 10 -H "X-aws-ec2-metadata-token: \${IMDS_TOKEN}" http://169.254.169.254/latest/meta-data/local-ipv4)"
exec /usr/local/bin/nitrostream \\
  -run "${RUN_ID}" \\
  -listen "\${PRIVATE_IP}:${NITROSTREAM_PORT}" \\
  -ca /etc/rhizome-direct/tls/ca.pem \\
  -cert /etc/rhizome-direct/tls/host.pem \\
  -key /etc/rhizome-direct/tls/host-key.pem
EOF
  chmod 0755 /usr/local/lib/rhizome-direct/start-nitrostream.sh

  cat > /etc/systemd/system/rhizome-nitrostream.service <<'EOF'
[Unit]
Description=Rhizome Direct Nitro Stream mTLS Bridge
After=network-online.target rhizome-direct-ready.service
Wants=network-online.target
ConditionPathExists=/etc/rhizome-direct/tls/ca.pem
ConditionPathExists=/etc/rhizome-direct/tls/host.pem
ConditionPathExists=/etc/rhizome-direct/tls/host-key.pem

[Service]
Type=simple
ExecStart=/usr/local/lib/rhizome-direct/start-nitrostream.sh
Restart=on-failure
RestartSec=2s
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable rhizome-nitrostream.service
fi

if ! grep -q "nitro_enclaves.mempool=" /proc/cmdline; then
  if [[ ! -f /var/lib/rhizome-direct/mempool-rebooted ]]; then
    grubby --update-kernel=ALL --args="nitro_enclaves.mempool=${MEMPOOL_SPEC}"
    date +%s%3N > /var/lib/rhizome-direct/mempool-rebooted
    systemctl reboot
    exit 0
  fi
fi

systemctl start rhizome-direct-ready.service || true
if [[ -n "$NITROSTREAM_SHA256" && -f /etc/rhizome-direct/tls/ca.pem && -f /etc/rhizome-direct/tls/host.pem && -f /etc/rhizome-direct/tls/host-key.pem ]]; then
  systemctl start rhizome-nitrostream.service || true
fi
