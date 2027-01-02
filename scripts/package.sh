#!/usr/bin/env bash
# デプロイの中で、検査やテスト、チェック、プロセス起動以外の動作確認などを追加しない
set -euo pipefail
export GOWORK=off

if [[ ( $# != 15 && $# != 17 && $# != 21 && $# != 23 && $# != 25 && $# != 27 && $# != 29 && $# != 31 && $# != 33 && $# != 35 && $# != 37 && $# != 39 ) || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "Usage: scripts/package.sh VERSION WORKER_REPO WORKER_COMMIT GATEWAY_REPO GATEWAY_COMMIT REMOTE_REPO REMOTE_COMMIT CLOSED_REPO CLOSED_COMMIT ISOLATOR_REPO ISOLATOR_COMMIT LINKDEX_REPO LINKDEX_COMMIT WORKFLOW_SDK_REPO WORKFLOW_SDK_COMMIT [HOST_REPO HOST_COMMIT [TASKDEX_REPO TASKDEX_COMMIT SESSIONDEX_REPO SESSIONDEX_COMMIT [ISSUEDEX_REPO ISSUEDEX_COMMIT [GHM_REPO GHM_COMMIT [AGENT_TRAIL_REPO AGENT_TRAIL_COMMIT [ARTIFACTDEX_REPO ARTIFACTDEX_COMMIT [RUNNER_REPO RUNNER_COMMIT [TESTDEX_REPO TESTDEX_COMMIT [DIFFDEX_REPO DIFFDEX_COMMIT [DESKTOP_REPO DESKTOP_COMMIT [OPS_REPO OPS_COMMIT]]]]]]]]]]]" >&2
    exit 2
fi
version=$1
worker_repo=$(cd -- "$2" && pwd)
worker_ref=$3
gateway_repo=$(cd -- "$4" && pwd)
gateway_ref=$5
remote_repo=$(cd -- "$6" && pwd)
remote_ref=$7
closed_repo=$(cd -- "${8}" && pwd)
closed_ref=${9}
isolator_repo=$(cd -- "${10}" && pwd)
isolator_ref=${11}
linkdex_repo=$(cd -- "${12}" && pwd)
linkdex_ref=${13}
sdk_repo=$(cd -- "${14}" && pwd)
sdk_ref=${15}
# Omitted sources come from HEAD of the checkouts beside the Workflow SDK or linkdex.
host_repo=$(cd -- "${16:-$sdk_repo/../lumiqot-host}" && pwd)
host_ref=${17:-HEAD}
taskdex_repo=$(cd -- "${18:-$linkdex_repo/../taskdex}" && pwd)
taskdex_ref=${19:-HEAD}
sessiondex_repo=$(cd -- "${20:-$linkdex_repo/../sessiondex}" && pwd)
sessiondex_ref=${21:-HEAD}
issuedex_repo=$(cd -- "${22:-$linkdex_repo/../issuedex}" && pwd)
issuedex_ref=${23:-HEAD}
ghm_repo=$(cd -- "${24:-$linkdex_repo/../lumiqo-ghm}" && pwd)
ghm_ref=${25:-HEAD}
agent_trail_repo=$(cd -- "${26:-$linkdex_repo/../agent-trail}" && pwd)
agent_trail_ref=${27:-HEAD}
artifactdex_repo=$(cd -- "${28:-$linkdex_repo/../artifactdex}" && pwd)
artifactdex_ref=${29:-HEAD}
runner_repo=$(cd -- "${30:-$linkdex_repo/../lumiqo-runner}" && pwd)
runner_ref=${31:-HEAD}
toolproxy_repo=$(cd -- "${LUMIQOT_TOOLPROXY_REPO:-$linkdex_repo/../lumiqo-toolproxy}" && pwd)
toolproxy_ref=${LUMIQOT_TOOLPROXY_REF:-HEAD}
testdex_repo=$(cd -- "${32:-$linkdex_repo/../testdex}" && pwd)
testdex_ref=${33:-HEAD}
# Worker runs apc for profiles with an agent plugin.
apc_repo=$(cd -- "${LUMIQOT_APC_REPO:-$linkdex_repo/../agent-plugin-composer}" && pwd)
apc_ref=${LUMIQOT_APC_REF:-HEAD}
# kakiko is the tag-based message board (CLI and MCP).
kakiko_repo=$(cd -- "${LUMIQOT_KAKIKO_REPO:-$linkdex_repo/../kakiko}" && pwd)
kakiko_ref=${LUMIQOT_KAKIKO_REF:-HEAD}

# Proposal approval is human-only. Keep adopt out of agent-tools.
adopt_repo=$(cd -- "${LUMIQOT_ADOPT_REPO:-$linkdex_repo/../adopt}" && pwd)
adopt_ref=${LUMIQOT_ADOPT_REF:-HEAD}
# forkwork prepares GitHub pull requests from internal forks (Web Studio).
forkwork_repo=$(cd -- "${LUMIQOT_FORKWORK_REPO:-$linkdex_repo/../lumiqo-forkwork}" && pwd)
forkwork_ref=${LUMIQOT_FORKWORK_REF:-HEAD}
# lumiqot-notify (notification Inbox and the phone entry to Web Studio) embeds its
# npm-built pages in the binary.
notify_repo=$(cd -- "${LUMIQOT_NOTIFY_REPO:-$linkdex_repo/../lumiqot-notify}" && pwd)
notify_ref=${LUMIQOT_NOTIFY_REF:-HEAD}
# diffdex lives in a private repository. Only a build environment that can read
# it supplies the checkout (or has it next to linkdex); without one the release
# is built without diffdex and lumiqot skips its hooks and index maintenance.
# An explicitly passed pair that is unusable is an error, never silently skipped.
diffdex_repo=
diffdex_ref=${35:-HEAD}
if [[ $# -ge 35 ]]; then
    diffdex_repo=$(cd -- "${34}" && pwd)
elif [[ -d "$linkdex_repo/../diffdex/.git" ]]; then
    diffdex_repo=$(cd -- "$linkdex_repo/../diffdex" && pwd)
fi
# Web Studio (lumiqot-desktop, a private repository) is built with Node.js and
# npm into one server file plus static files, and ships as libexec/lumiqot/studio.
# Only the build output is packaged, never the source.
desktop_repo=$(cd -- "${36:-$linkdex_repo/../lumiqot-desktop}" && pwd)
desktop_ref=${37:-HEAD}
# lumiqo-ops (proposals from failed Tasks) is also a private repository: a build
# without the checkout succeeds and lumiqot installs no ops hooks or timer.
ops_repo=
ops_ref=${39:-HEAD}
if [[ $# -ge 39 ]]; then
    ops_repo=$(cd -- "${38}" && pwd)
elif [[ -d "$linkdex_repo/../lumiqo-ops/.git" ]]; then
    ops_repo=$(cd -- "$linkdex_repo/../lumiqo-ops" && pwd)
fi
cd -- "$(dirname -- "$0")/.."
output=${LUMIQOT_PACKAGE_OUTPUT:-"$PWD/dist"}
mkdir -p -- "$output"
output=$(realpath -- "$output")
build_dir=$(mktemp -d)
trap 'rm -rf -- "$build_dir"' EXIT
mkdir -p "$build_dir/apc" "$build_dir/kakiko" "$build_dir/adopt" "$build_dir/forkwork" "$build_dir/notify" "$build_dir/testdex" "$build_dir/artifactdex" "$build_dir/taskdex" "$build_dir/sessiondex" "$build_dir/issuedex" "$build_dir/ghm" "$build_dir/agent-trail"
mkdir -p "$build_dir/worker" "$build_dir/gateway" \
    "$build_dir/remote" "$build_dir/closed" "$build_dir/isolator" "$build_dir/runner" "$build_dir/toolproxy" "$build_dir/desktop" "$build_dir/linkdex" "$build_dir/sdk" "$build_dir/host"
copy_source() {
    local repo=$1 ref=$2 destination=$3 commit
    if [[ $ref == WORKTREE ]]; then
        git -C "$repo" ls-files -z --cached --others --exclude-standard --deduplicate |
            (cd -- "$repo" && while IFS= read -r -d '' path; do
                if [[ -f $path || -L $path ]]; then printf '%s\0' "$path"; fi
            done) |
            tar -cf - -C "$repo" --null --no-recursion -T - | tar -xf - -C "$destination"
    else
        commit=$(git -C "$repo" rev-parse --verify "$ref^{commit}")
        git -C "$repo" archive "$commit" | tar -xf - -C "$destination"
    fi
}
copy_source "$worker_repo" "$worker_ref" "$build_dir/worker"
copy_source "$gateway_repo" "$gateway_ref" "$build_dir/gateway"
copy_source "$remote_repo" "$remote_ref" "$build_dir/remote"
copy_source "$closed_repo" "$closed_ref" "$build_dir/closed"
copy_source "$isolator_repo" "$isolator_ref" "$build_dir/isolator"
copy_source "$toolproxy_repo" "$toolproxy_ref" "$build_dir/toolproxy"
copy_source "$runner_repo" "$runner_ref" "$build_dir/runner"
copy_source "$linkdex_repo" "$linkdex_ref" "$build_dir/linkdex"
copy_source "$apc_repo" "$apc_ref" "$build_dir/apc"
copy_source "$kakiko_repo" "$kakiko_ref" "$build_dir/kakiko"
copy_source "$adopt_repo" "$adopt_ref" "$build_dir/adopt"
copy_source "$forkwork_repo" "$forkwork_ref" "$build_dir/forkwork"
copy_source "$notify_repo" "$notify_ref" "$build_dir/notify"
copy_source "$artifactdex_repo" "$artifactdex_ref" "$build_dir/artifactdex"
copy_source "$taskdex_repo" "$taskdex_ref" "$build_dir/taskdex"
copy_source "$testdex_repo" "$testdex_ref" "$build_dir/testdex"
if [[ -n $diffdex_repo ]]; then
    mkdir -p "$build_dir/diffdex"
    copy_source "$diffdex_repo" "$diffdex_ref" "$build_dir/diffdex"
else
    echo "diffdex source not provided; building without it" >&2
fi
if [[ -n $ops_repo ]]; then
    mkdir -p "$build_dir/ops"
    copy_source "$ops_repo" "$ops_ref" "$build_dir/ops"
else
    echo "lumiqo-ops source not provided; building without it" >&2
fi
copy_source "$sessiondex_repo" "$sessiondex_ref" "$build_dir/sessiondex"
copy_source "$issuedex_repo" "$issuedex_ref" "$build_dir/issuedex"
copy_source "$ghm_repo" "$ghm_ref" "$build_dir/ghm"
copy_source "$agent_trail_repo" "$agent_trail_ref" "$build_dir/agent-trail"
copy_source "$host_repo" "$host_ref" "$build_dir/host"
copy_source "$desktop_repo" "$desktop_ref" "$build_dir/desktop"
copy_source "$sdk_repo" "$sdk_ref" "$build_dir/sdk"

copy_module_licenses() (
    target=$1
    license_root=$2
    go list -buildvcs=false -deps -f '{{with .Module}}{{if not .Main}}{{printf "%s\t%s" .Path .Dir}}{{end}}{{end}}' \
        "$target" | sort -u > "$build_dir/modules"
    shopt -s nullglob
    while IFS=$'\t' read -r module directory; do
        [[ -n "$module" ]] || continue
        licenses=("$directory"/LICENSE* "$directory"/COPYING* "$directory"/NOTICE* "$directory"/PATENTS*)
        if (( ${#licenses[@]} )); then
            destination="$license_root/$module"
            mkdir -p "$destination"
            cp -- "${licenses[@]}" "$destination/"
        fi
    done < "$build_dir/modules"
)

# Build Web Studio once: the output is plain JavaScript and static files for
# both architectures. Node.js runs on the target from the Manager's environment.
studio_dir="$build_dir/studio"
(
    cd "$build_dir/desktop"
    ELECTRON_SKIP_BINARY_DOWNLOAD=1 npm ci --include=dev --no-audit --no-fund --loglevel=error
    npm run bundle:web
)
mkdir -p "$studio_dir"
cp -- "$build_dir/desktop/web-dist/server.cjs" "$studio_dir/server.cjs"
cp -R -- "$build_dir/desktop/web-dist/public" "$studio_dir/public"
# Source maps would expose the private sources; never ship them.
find "$studio_dir" -name '*.map' -delete
find "$studio_dir" -type f \( -name '*.js' -o -name '*.cjs' -o -name '*.css' \) \
    -exec sed -i -E 's@/[/*][#\@] sourceMappingURL=[^[:space:]]*( \*/)?@@' {} +
# Licenses of the npm packages esbuild bundled into server.cjs. The browser
# bundle carries its own list in public/THIRD-PARTY-LICENSES.md.
studio_licenses="$build_dir/studio-licenses"
mkdir -p "$studio_licenses"
{ grep -o '^// node_modules/.*' "$studio_dir/server.cjs" || true; } |
    sed -E 's#^// node_modules/((@[^/]+/)?[^/ ]+)/.*#\1#' | sort -u > "$build_dir/studio-modules"
while IFS= read -r module; do
    module_dir="$build_dir/desktop/node_modules/$module"
    mkdir -p "$studio_licenses/$module"
    cp -- "$module_dir"/LICEN[CS]E* "$module_dir"/COPYING* "$module_dir"/NOTICE* "$studio_licenses/$module/" 2>/dev/null || true
    cp -- "$module_dir/package.json" "$studio_licenses/$module/package.json" || true
done < "$build_dir/studio-modules"

# Build the lumiqot-notify pages once; each architecture embeds the same dist/.
notify_licenses="$build_dir/notify-licenses"
(
    cd "$build_dir/notify"
    npm ci --include=dev --no-audit --no-fund --loglevel=error
    npm run build
    # Licenses of the npm packages bundled into the pages.
    npm ls --all --omit=dev --parseable | tail -n +2 | while IFS= read -r module_dir; do
        module=${module_dir##*/node_modules/}
        mkdir -p "$notify_licenses/$module"
        cp -- "$module_dir"/LICEN[CS]E* "$module_dir"/COPYING* "$module_dir"/NOTICE* "$notify_licenses/$module/" 2>/dev/null || true
        cp -- "$module_dir/package.json" "$notify_licenses/$module/package.json"
    done
)

# LUMIQOT_PACKAGE_ARCHES limits a build to the architectures it needs.
read -ra arches <<< "${LUMIQOT_PACKAGE_ARCHES:-amd64 arm64}"
archives=()
for arch in "${arches[@]}"; do
    name="lumiqot-linux-${version}-linux-${arch}"
    package="$build_dir/$name"
    mkdir -p "$package/bin" "$package/libexec/lumiqot"
    export GOOS=linux GOARCH="$arch" CGO_ENABLED=0
    go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=$version" \
        -o "$package/bin/lumiqot" ./cmd/lumiqot
    copy_module_licenses ./cmd/lumiqot "$package/licenses/lumiqot"
    (
        cd "$build_dir/worker"
        bash scripts/build.sh "$package/libexec/lumiqot/lumiqo-worker"
        copy_module_licenses ./cmd/lumiqo-worker "$package/licenses"
        # Pi and Claude use this relay to reach the Worker MCP Unix socket.
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqo-worker-mcp" ./cmd/lumiqo-worker-mcp
        copy_module_licenses ./cmd/lumiqo-worker-mcp "$package/licenses/worker-mcp"
    )
    (
        cd "$build_dir/gateway"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqo-gateway" .
        copy_module_licenses . "$package/licenses/gateway"
    )
    (
        cd "$build_dir/remote"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqo-remote" ./cmd/lumiqo-remote
        copy_module_licenses ./cmd/lumiqo-remote "$package/licenses/remote"
    )
    (
        cd "$build_dir/closed"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqot-closed" .
        copy_module_licenses . "$package/licenses/closed"
    )
    (
        cd "$build_dir/isolator"
        isolator_pkg=.
        if [[ -f cmd/lumiqo-isolator/main.go ]]; then isolator_pkg=./cmd/lumiqo-isolator; fi
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqo-isolator" "$isolator_pkg"
        copy_module_licenses "$isolator_pkg" "$package/licenses/isolator"
    )
    (
        cd "$build_dir/toolproxy"
        for binary in lumiqo-toolproxy lumiqo-toolproxyd; do
            go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/$binary" "./cmd/$binary"
            copy_module_licenses "./cmd/$binary" "$package/licenses/$binary"
        done
    )
    (
        cd "$build_dir/runner"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/lumiqo-runner" .
        copy_module_licenses . "$package/licenses/runner"
    )
    (
        cd "$build_dir/linkdex"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/linkdex" ./cmd/linkdex
        copy_module_licenses ./cmd/linkdex "$package/licenses/linkdex"
    )
    (
        cd "$build_dir/apc"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/apc" .
        copy_module_licenses . "$package/licenses/apc"
    )
    (
        cd "$build_dir/kakiko"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/kakiko" .
        copy_module_licenses . "$package/licenses/kakiko"
    )
    (
        cd "$build_dir/adopt"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/adopt" .
        copy_module_licenses . "$package/licenses/adopt"
    )
    (
        cd "$build_dir/forkwork"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/forkwork" ./cmd/forkwork
        copy_module_licenses ./cmd/forkwork "$package/licenses/forkwork"
    )
    (
        cd "$build_dir/notify"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/lumiqot-notify" .
        # The former command name. Manager accepts only regular files, so this is no symlink.
        printf '%s\n' '#!/bin/sh' 'exec "$(dirname -- "$(readlink -f -- "$0")")/lumiqot-notify" "$@"' > "$package/libexec/lumiqot/lumiqot-pwa"
        chmod 755 "$package/libexec/lumiqot/lumiqot-pwa"
        copy_module_licenses . "$package/licenses/notify"
        cp -R -- "$notify_licenses/." "$package/licenses/notify/"
    )
    (
        cd "$build_dir/artifactdex"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/artifactdex" .
        copy_module_licenses . "$package/licenses/artifactdex"
    )
    (
        cd "$build_dir/sessiondex"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/sessiondex" .
        copy_module_licenses . "$package/licenses/sessiondex"
    )
    (
        # gh/gt/mise/just launchers and Git commit recorder: https://github.com/lumiqo/agent-trail
        cd "$build_dir/agent-trail"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/agent-trail" .
        copy_module_licenses . "$package/licenses/agent-trail"
        for cli in gh gt mise just; do
            install -m 755 launcher/agent-trail-cli "$package/libexec/lumiqot/$cli"
        done
    )
    (
        cd "$build_dir/ghm"
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/ghm-bin" .
        copy_module_licenses . "$package/licenses/ghm"
    )
    install -m 755 scripts/ghm "$package/libexec/lumiqot/ghm"
    for cli in taskdex testdex issuedex; do
        (
            cd "$build_dir/$cli"
            go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/$cli" .
            copy_module_licenses . "$package/licenses/$cli"
            if compgen -G "LICENSE*" >/dev/null; then
                cp -- LICENSE* "$package/licenses/$cli/"
            fi
        )
    done
    if [[ -n $diffdex_repo ]]; then
        (
            cd "$build_dir/diffdex"
            go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$package/libexec/lumiqot/diffdex" .
            copy_module_licenses . "$package/licenses/diffdex"
            if compgen -G "LICENSE*" >/dev/null; then
                cp -- LICENSE* "$package/licenses/diffdex/"
            fi
        )
    fi
    if [[ -n $ops_repo ]]; then
        (
            cd "$build_dir/ops"
            go build -trimpath -buildvcs=false -ldflags="-s -w" \
                -o "$package/libexec/lumiqot/lumiqo-ops" ./cmd/lumiqo-ops
            copy_module_licenses ./cmd/lumiqo-ops "$package/licenses/lumiqo-ops"
            if compgen -G "LICENSE*" >/dev/null; then
                mkdir -p "$package/licenses/lumiqo-ops"
                cp -- LICENSE* "$package/licenses/lumiqo-ops/"
            fi
        )
    fi
    (
        # Tools for agents, not for services: Worker exposes this directory
        # on the agent PATH, never the rest of libexec.
        cd "$build_dir/sdk/workflow-results-check"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/agent-tools/workflow-results-check" .
        # The agent images import this directory: linkdex for Docker dependency
        # setup, lumiqo-worker-mcp and kakiko as MCP servers for the agent.
        cp "$package/libexec/lumiqot/"{linkdex,lumiqo-worker-mcp,kakiko} "$package/libexec/lumiqot/agent-tools/"
        copy_module_licenses . "$package/licenses/workflow-results-check"
    )
    (
        cd "$build_dir/host"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/bin/lumiqot-host" .
        copy_module_licenses . "$package/licenses/host"
        if [[ -f thumbnails/package.sh ]]; then
            bash thumbnails/package.sh "$arch" "$package/libexec/lumiqot/thumbnails"
        fi
    )
    mkdir -p "$package/libexec/lumiqot/studio" "$package/licenses/studio"
    cp -- "$studio_dir/server.cjs" "$package/libexec/lumiqot/studio/server.cjs"
    cp -R -- "$studio_dir/public" "$package/libexec/lumiqot/studio/public"
    cp -R -- "$studio_licenses/." "$package/licenses/studio/"
    cp cmd/lumiqot/services.json "$package/services.json"
    mkdir -p "$package/share/lumiqot"
    cp cmd/lumiqot/CODEX-template.md cmd/lumiqot/PI-template.md cmd/lumiqot/CLAUDE-template.md \
        cmd/lumiqot/WELCOME-template.md cmd/lumiqot/REPOS-template.md cmd/lumiqot/AGENTS-Lumiqot-README.md \
        cmd/lumiqot/ENVIRONMENT-template.md "$package/share/lumiqot/"
    cp -a skills "$package/share/lumiqot/"
    mkdir -p "$package/licenses/go"
    go_root=$(go env GOROOT)
    if [[ -f "$go_root/LICENSE" ]]; then
        cp -- "$go_root/LICENSE" "$go_root/PATENTS" "$package/licenses/go/"
    else
        cp -- "/usr/share/doc/golang-${go_root##*/go-}-go/copyright" "$package/licenses/go/"
    fi
    python3 scripts/archive.py "$package" "$version" "$arch" "$output/$name.tar.gz"
    archives+=("$name.tar.gz")
done

cd "$output"
sha256sum "${archives[@]}" > "lumiqot-linux-${version}-SHA256SUMS"
