#!/usr/bin/env bash
# Check a built package before publishing it. Deployment never runs this script.
set -euo pipefail
if [[ $# != 1 ]]; then
    echo "Usage: scripts/check-package.sh ARCHIVE.tar.gz (for this machine's architecture)" >&2
    exit 2
fi
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
mkdir "$root/package"
tar -xzf "$1" -C "$root/package"

for binary in lumiqo-toolproxy lumiqo-toolproxyd; do
    [[ -x $root/package/libexec/lumiqot/$binary ]] || { echo "Missing $binary" >&2; exit 1; }
done

studio="$root/package/libexec/lumiqot/studio"
for page in studio-web.html THIRD-PARTY-LICENSES.md; do
    [[ -f $studio/public/$page ]] || { echo "Web Studio has no $page" >&2; exit 1; }
done
if [[ -n $(find "$studio" -name '*.map' -print -quit) ]] || grep -rIl 'sourceMappingURL=' "$studio"; then
    echo "Web Studio contains source maps" >&2
    exit 1
fi

"$root/package/bin/lumiqot" service manifest | cmp - "$root/package/services.json"
for binary in lumiqot-notify lumiqot-pwa; do
    [[ -x $root/package/libexec/lumiqot/$binary ]] || { echo "Missing $binary" >&2; exit 1; }
done

gateway="$root/package/libexec/lumiqot/lumiqo-gateway"
export XDG_RUNTIME_DIR=/run/user/1000
cat > "$root/gateway.yaml" <<EOF
version: 1
routes:
  - path: /remote-mcp
    upstream: unix//run/user/1000/lumiqot-remote/mcp.sock
    rewrite: /mcp
    auth: bearer
EOF
"$gateway" drain -config "$root/gateway.yaml"
"$gateway" validate -config "$root/gateway.yaml"
"$gateway" init --bundled-routes -config "$root/bundled-routes.yaml"
"$gateway" validate -config "$root/bundled-routes.yaml"
grep -qx '  - path_prefix: /lumiqot/host' "$root/bundled-routes.yaml"
echo "Package checks passed"
