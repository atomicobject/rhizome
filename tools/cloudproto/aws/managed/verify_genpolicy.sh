#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
pubkey="${script_dir}/nitro-sandboxes-runtime-v1.pub"
bundle_dir=""
out_dir=""
download=0
arch="aarch64"
version="latest"

usage() {
	cat <<'EOF' >&2
Usage:
  verify_genpolicy.sh --bundle-dir DIR [--out-dir DIR] [--pubkey FILE]
  verify_genpolicy.sh --download --bundle-dir DIR [--out-dir DIR] [--arch aarch64|x86_64] [--version latest|VER] [--pubkey FILE]
EOF
	exit 2
}

while [[ $# -gt 0 ]]; do
	case "$1" in
		--bundle-dir) bundle_dir="${2:-}"; shift 2 ;;
		--out-dir) out_dir="${2:-}"; shift 2 ;;
		--pubkey) pubkey="${2:-}"; shift 2 ;;
		--download) download=1; shift ;;
		--arch) arch="${2:-}"; shift 2 ;;
		--version) version="${2:-}"; shift 2 ;;
		-h|--help) usage ;;
		*) echo "unknown argument: $1" >&2; usage ;;
	esac
done

[[ -n "$bundle_dir" ]] || usage
[[ -f "$pubkey" ]] || { echo "missing public key: $pubkey" >&2; exit 1; }

case "$arch" in
	aarch64|x86_64) ;;
	*) echo "unsupported arch: $arch" >&2; exit 2 ;;
esac

mkdir -p "$bundle_dir"
if [[ -z "$out_dir" ]]; then
	out_dir="${bundle_dir}/verified"
fi

if [[ "$download" -eq 1 ]]; then
	base_url="https://amazon-ecs.s3.amazonaws.com/nitro-sandboxes/${version}/${arch}"
	for name in nitro-sandboxes-runtime.tar.gz SHA256SUM SHA256SUM.sig; do
		curl --fail --silent --show-error --location \
			--proto '=https' --tlsv1.2 \
			-o "${bundle_dir}/${name}" "${base_url}/${name}"
	done
fi

for name in nitro-sandboxes-runtime.tar.gz SHA256SUM SHA256SUM.sig; do
	[[ -f "${bundle_dir}/${name}" ]] || { echo "missing bundle file: ${bundle_dir}/${name}" >&2; exit 1; }
done

verify_out="$(openssl dgst -sha384 -verify "$pubkey" \
	-signature "${bundle_dir}/SHA256SUM.sig" \
	"${bundle_dir}/SHA256SUM")"
if [[ "$verify_out" != "Verified OK" ]]; then
	echo "signature verification failed: $verify_out" >&2
	exit 1
fi

sha_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	else
		shasum -a 256 "$1" | awk '{print $1}'
	fi
}

lookup_manifest_hash() {
	local target="$1"
	awk -v f="$target" '
		{
			name = $2
			sub(/^\*/, "", name)
			sub(/^\.\//, "", name)
			if (name == f) { print tolower($1); exit 0 }
		}
	' "${bundle_dir}/SHA256SUM"
}

expected_tar="$(lookup_manifest_hash "nitro-sandboxes-runtime.tar.gz")"
[[ -n "$expected_tar" ]] || { echo "SHA256SUM missing nitro-sandboxes-runtime.tar.gz" >&2; exit 1; }
actual_tar="$(sha_of "${bundle_dir}/nitro-sandboxes-runtime.tar.gz")"
if [[ "$actual_tar" != "$expected_tar" ]]; then
	echo "archive SHA-256 mismatch: expected $expected_tar got $actual_tar" >&2
	exit 1
fi

tmp_extract="$(mktemp -d "${bundle_dir}/.extract.XXXXXX")"
trap 'rm -rf "$tmp_extract"' EXIT

tar -xzf "${bundle_dir}/nitro-sandboxes-runtime.tar.gz" -C "$tmp_extract" -- ecs-nitro-sandbox-genpolicy 2>/dev/null \
	|| tar -xzf "${bundle_dir}/nitro-sandboxes-runtime.tar.gz" -C "$tmp_extract" -- ./ecs-nitro-sandbox-genpolicy

bin_src="$(find "$tmp_extract" -maxdepth 2 -type f -name ecs-nitro-sandbox-genpolicy | head -n 1)"
[[ -n "$bin_src" && -f "$bin_src" ]] || { echo "ecs-nitro-sandbox-genpolicy missing from archive" >&2; exit 1; }

expected_bin="$(lookup_manifest_hash "ecs-nitro-sandbox-genpolicy")"
if [[ -n "$expected_bin" ]]; then
	actual_bin="$(sha_of "$bin_src")"
	if [[ "$actual_bin" != "$expected_bin" ]]; then
		echo "binary SHA-256 mismatch: expected $expected_bin got $actual_bin" >&2
		exit 1
	fi
fi

mkdir -p "$out_dir"
chmod 0555 "$bin_src"
mv -f "$bin_src" "${out_dir}/ecs-nitro-sandbox-genpolicy"
printf '%s\n' "${out_dir}/ecs-nitro-sandbox-genpolicy"
