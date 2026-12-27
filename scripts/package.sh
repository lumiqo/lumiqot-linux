#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off

if [[ ( $# != 15 && $# != 17 && $# != 21 && $# != 23 && $# != 25 && $# != 27 && $# != 29 && $# != 31 && $# != 33 && $# != 35 && $# != 37 ) || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "Usage: scripts/package.sh VERSION WORKER_REPO WORKER_COMMIT GATEWAY_REPO GATEWAY_COMMIT REMOTE_REPO REMOTE_COMMIT CLOSED_REPO CLOSED_COMMIT ISOLATOR_REPO ISOLATOR_COMMIT LINKDEX_REPO LINKDEX_COMMIT WORKFLOW_SDK_REPO WORKFLOW_SDK_COMMIT [HOST_REPO HOST_COMMIT [TASKDEX_REPO TASKDEX_COMMIT SESSIONDEX_REPO SESSIONDEX_COMMIT [ISSUEDEX_REPO ISSUEDEX_COMMIT [GHM_REPO GHM_COMMIT [AGENT_TRAIL_REPO AGENT_TRAIL_COMMIT [ARTIFACTDEX_REPO ARTIFACTDEX_COMMIT [RUNNER_REPO RUNNER_COMMIT [TESTDEX_REPO TESTDEX_COMMIT [DIFFDEX_REPO DIFFDEX_COMMIT [DESKTOP_REPO DESKTOP_COMMIT]]]]]]]]]]" >&2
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
# Older deploy-linux callers supply only the seven required dependency pairs.
if [[ $# -ge 17 ]]; then
    host_repo=$(cd -- "${16}" && pwd)
    host_ref=${17}
else
    host_repo=$(cd -- "$sdk_repo/../lumiqot-host" && pwd)
    host_ref=79171cff76b20d86da36a3ee8c987b9780e63a6e
fi
if [[ $# -ge 21 ]]; then
    taskdex_repo=$(cd -- "${18}" && pwd)
    taskdex_ref=${19}
    sessiondex_repo=$(cd -- "${20}" && pwd)
    sessiondex_ref=${21}
else
    taskdex_repo="$linkdex_repo/../taskdex"
    taskdex_ref=4f13488e6a2c9c9f49ce48e4e4db8dc9e471a63d
    sessiondex_repo="$linkdex_repo/../sessiondex"
    sessiondex_ref=891a0fadb350f31536333dee9239d845640a4144
fi
if [[ $# -ge 23 ]]; then
    issuedex_repo=$(cd -- "${22}" && pwd)
    issuedex_ref=${23}
else
    issuedex_repo="$linkdex_repo/../issuedex"
    issuedex_ref=34faa53b0a6028ff532759d1f22d8039116b963b
fi
ghm_repo=$(cd -- "${24:-$linkdex_repo/../lumiqo-ghm}" && pwd)
ghm_ref=${25:-80c2e7ec4fbf53301bb5d27afe157cb8707a708f}
agent_trail_repo=$(cd -- "${26:-$linkdex_repo/../agent-trail}" && pwd)
agent_trail_ref=${27:-a11bc46765bd121f115516abb630524cab4cc376}
artifactdex_repo=$(cd -- "${28:-$linkdex_repo/../artifactdex}" && pwd)
artifactdex_ref=${29:-HEAD}
runner_repo=$(cd -- "${30:-$linkdex_repo/../lumiqo-runner}" && pwd)
runner_ref=${31:-HEAD}
testdex_repo=$(cd -- "${32:-$linkdex_repo/../testdex}" && pwd)
testdex_ref=${33:-HEAD}
# Worker runs apc for profiles with an agent plugin.
apc_repo=$(cd -- "${LUMIQOT_APC_REPO:-$linkdex_repo/../agent-plugin-composer}" && pwd)
apc_ref=${LUMIQOT_APC_REF:-HEAD}
# kakiko is the tag-based message board (CLI and MCP). Needs a commit with
# `kakiko mcp --author NAME --tag TAG` and the post/search MCP tools
# (lumiqo/kakiko#2, #3).
kakiko_repo=$(cd -- "${LUMIQOT_KAKIKO_REPO:-$linkdex_repo/../kakiko}" && pwd)
kakiko_ref=${LUMIQOT_KAKIKO_REF:-HEAD}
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
cd -- "$(dirname -- "$0")/.."
output=${LUMIQOT_PACKAGE_OUTPUT:-"$PWD/dist"}
mkdir -p -- "$output"
output=$(realpath -- "$output")
build_dir=$(mktemp -d)
trap 'rm -rf -- "$build_dir"' EXIT
mkdir -p "$build_dir/apc" "$build_dir/kakiko" "$build_dir/testdex" "$build_dir/artifactdex" "$build_dir/taskdex" "$build_dir/sessiondex" "$build_dir/issuedex" "$build_dir/ghm" "$build_dir/agent-trail"
mkdir -p "$build_dir/worker" "$build_dir/gateway" \
    "$build_dir/remote" "$build_dir/closed" "$build_dir/isolator" "$build_dir/runner" "$build_dir/desktop" "$build_dir/linkdex" "$build_dir/sdk" "$build_dir/host"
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
copy_source "$runner_repo" "$runner_ref" "$build_dir/runner"
copy_source "$linkdex_repo" "$linkdex_ref" "$build_dir/linkdex"
copy_source "$apc_repo" "$apc_ref" "$build_dir/apc"
copy_source "$kakiko_repo" "$kakiko_ref" "$build_dir/kakiko"
copy_source "$artifactdex_repo" "$artifactdex_ref" "$build_dir/artifactdex"
copy_source "$taskdex_repo" "$taskdex_ref" "$build_dir/taskdex"
copy_source "$testdex_repo" "$testdex_ref" "$build_dir/testdex"
if [[ -n $diffdex_repo ]]; then
    mkdir -p "$build_dir/diffdex"
    copy_source "$diffdex_repo" "$diffdex_ref" "$build_dir/diffdex"
    # Build the static binary once, and check the CLI contract the index
    # hooks rely on before it can reach a release.
    diffdex_check="$build_dir/diffdex-check"
    if ! (
        cd "$build_dir/diffdex"
        CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$diffdex_check" .
    ); then
        echo "Diffdex source $diffdex_ref does not build" >&2
        exit 1
    fi
    diffdex_help=$("$diffdex_check" index --help 2>&1; "$diffdex_check" index update --help 2>&1) || true
    for diffdex_option in update reconcile rebuild --event; do
        if [[ $diffdex_help != *"$diffdex_option"* ]]; then
            echo "Diffdex source $diffdex_ref does not support index $diffdex_option, which lumiqot requires" >&2
            exit 1
        fi
    done
else
    echo "diffdex source not provided; building without it" >&2
fi
copy_source "$sessiondex_repo" "$sessiondex_ref" "$build_dir/sessiondex"
copy_source "$issuedex_repo" "$issuedex_ref" "$build_dir/issuedex"
copy_source "$ghm_repo" "$ghm_ref" "$build_dir/ghm"
copy_source "$agent_trail_repo" "$agent_trail_ref" "$build_dir/agent-trail"
copy_source "$host_repo" "$host_ref" "$build_dir/host"
copy_source "$desktop_repo" "$desktop_ref" "$build_dir/desktop"
copy_source "$sdk_repo" "$sdk_ref" "$build_dir/sdk"

if [[ ! -f "$build_dir/worker/cmd/lumiqo-result-mcp/main.go" ]]; then
    echo "Worker source $worker_ref does not provide the lumiqo-result-mcp command" >&2
    exit 1
fi

# A disabled installation does not execute Worker during activation. Verify
# that the selected source supports managed operation before creating releases.
if ! worker_help=$(
    cd "$build_dir/worker"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go run -buildvcs=false ./cmd/lumiqo-worker -help 2>&1
); then
    printf '%s\n' "$worker_help" >&2
    exit 1
fi
for contract in "-mode archived-repositories" "-include-archived"; do
    option=${contract##* }
    if [[ ! $worker_help =~ (^|[[:space:],])$option([[:space:],]|$) ]]; then
        echo "Worker source $worker_ref does not support $contract" >&2
        exit 1
    fi
done
if [[ $worker_help != *"-control-socket "* || $worker_help != *"-drain-marker "* || $worker_help != *"-webhook-socket "* || $worker_help != *"-github-webhook-config "* ]]; then
    echo "Worker source $worker_ref does not support the managed control socket, GitHub webhook verification or drain marker" >&2
    exit 1
fi
dry_run_flag='(^|[[:space:]])-dry-run([[:space:]]|$)'
if [[ $worker_help != *fetch-all* || $worker_help != *push-all* || ! $worker_help =~ $dry_run_flag ]]; then
    echo "Worker source $worker_ref does not support fetch-all and push-all with dry-run" >&2
    exit 1
fi

# Probe the query that exposes archived rows. Some top-level help screens
# list only commands. Use host binaries even when packaging for arm64.
check_archive_query() {
    local cli=$1 ref=$2 help
    shift 2
    if ! help=$("$build_dir/$cli-check" "$@" --help 2>&1) ||
        [[ ! $help =~ (^|[^[:alnum:]_-])--include-archived([^[:alnum:]_-]|$) ]]; then
        echo "$cli source $ref must support --include-archived" >&2
        exit 1
    fi
}

for cli in artifactdex taskdex testdex issuedex; do
    (
        cd "$build_dir/$cli"
        CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$build_dir/$cli-check" .
    )
done
check_archive_query artifactdex "$artifactdex_ref"
check_archive_query taskdex "$taskdex_ref" search
check_archive_query testdex "$testdex_ref"
check_archive_query issuedex "$issuedex_ref"
if [[ -n $diffdex_repo ]]; then
    check_archive_query diffdex "$diffdex_ref" repos
fi

if ! remote_help=$(
    cd "$build_dir/remote"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go run -buildvcs=false ./cmd/lumiqo-remote -help 2>&1
); then
    printf '%s\n' "$remote_help" >&2
    exit 1
fi
if [[ $remote_help != *"-unix-socket "* ]]; then
    echo "Remote source $remote_ref does not support the managed socket" >&2
    exit 1
fi

# Worker runs `linkdex sync` before the agent starts. Refuse a linkdex that
# cannot take the workspace member selection and the options Worker passes, so
# an incompatible pair never reaches a release. The source is built for this
# check exactly like the shipped binary.
linkdex_check="$build_dir/linkdex-check"
if ! (
    cd "$build_dir/linkdex"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$linkdex_check" ./cmd/linkdex
); then
    echo "Linkdex source $linkdex_ref does not build" >&2
    exit 1
fi
linkdex_help=$("$linkdex_check" help 2>&1) || true
for linkdex_option in "sync" "install" "--member" "--target" "--require-tracked" "--porcelain" "--timeout" "--skip-lang"; do
    if [[ $linkdex_help != *"$linkdex_option"* ]]; then
        echo "Linkdex source $linkdex_ref does not support $linkdex_option, which Worker requires" >&2
        exit 1
    fi
done

# lumiqot plugin needs apc list --json --host, inspect and remove. Check a host
# build: the packaged arm64 binary cannot run on an amd64 build host.
apc_check="$build_dir/apc-check"
if ! (
    cd "$build_dir/apc"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$apc_check" .
); then
    echo "apc source $apc_ref does not build" >&2
    exit 1
fi
apc_help=$("$apc_check" 2>&1) || true
for apc_command in "apc list [--json] [--host" "apc remove" "apc inspect"; do
    if [[ $apc_help != *"$apc_command"* ]]; then
        echo "apc source $apc_ref does not support '$apc_command', which lumiqot plugin requires" >&2
        exit 1
    fi
done

# kakiko must accept `mcp --author NAME --tag TAG` (repeatable preset tags,
# lumiqo/kakiko#3), which Worker uses. Check a host build: start the MCP server
# with two tags, require the post and search tools, then post once and verify
# that the author and both tags are stored in the temporary database.
kakiko_check="$build_dir/kakiko-check"
if ! (
    cd "$build_dir/kakiko"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$kakiko_check" .
); then
    echo "kakiko source $kakiko_ref does not build" >&2
    exit 1
fi
kakiko_db="$build_dir/kakiko-check.db"
rm -f "$kakiko_db" "$kakiko_db"-*
kakiko_reply=$(printf '%s\n%s\n' \
    '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"post","arguments":{"body":"package check"}}}' \
    | KAKIKO_DB="$kakiko_db" timeout 20 "$kakiko_check" mcp --author PackageCheck --tag check-one --tag check-two 2>&1) || true
if [[ $kakiko_reply != *'"post"'* || $kakiko_reply != *'"search"'* ]]; then
    echo "kakiko source $kakiko_ref does not support 'mcp --author NAME --tag TAG' with post and search tools" >&2
    exit 1
fi
kakiko_list=$(KAKIKO_DB="$kakiko_db" timeout 20 "$kakiko_check" list --json 2>&1) || true
if [[ $kakiko_list != *'"PackageCheck"'* || $kakiko_list != *'"check-one"'* || $kakiko_list != *'"check-two"'* ]]; then
    echo "kakiko source $kakiko_ref does not store the author and both --tag preset tags on MCP post (needs lumiqo/kakiko#3)" >&2
    exit 1
fi

# Agents run workflow-results-check from the Workflow SDK to check a child
# Issue's output before publication. Refuse an SDK source without the command
# or without the options and environment the SDK's Issue instructions rely on.
if [[ ! -f "$build_dir/sdk/workflow-results-check/go.mod" ]]; then
    echo "Workflow SDK source $sdk_ref does not provide workflow-results-check" >&2
    exit 1
fi
checker_check="$build_dir/workflow-results-check-check"
if ! (
    cd "$build_dir/sdk/workflow-results-check"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$checker_check" .
); then
    echo "Workflow SDK source $sdk_ref: workflow-results-check does not build" >&2
    exit 1
fi
checker_help=$("$checker_check" --help 2>&1) || true
for checker_option in "--json" "--definition" "--no-definition" "LUMIQO_ARTIFACT_DIR" "LUMIQO_ARTIFACT_DEFINITION"; do
    if [[ $checker_help != *"$checker_option"* ]]; then
        echo "Workflow SDK source $sdk_ref: workflow-results-check does not support $checker_option" >&2
        exit 1
    fi
done

# Check that the pinned Gateway can validate explicit upstream routes.
check_dir="$build_dir/check"
mkdir -p "$check_dir/libexec/lumiqot"
cat > "$check_dir/gateway.yaml" <<EOF
version: 1
routes:
  - path: /remote-mcp
    upstream: unix//run/user/1000/lumiqot-remote/mcp.sock
    rewrite: /mcp
    auth: bearer
EOF
if ! (
    cd "$build_dir/gateway"
    CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)" go build -buildvcs=false -o "$check_dir/libexec/lumiqot/lumiqo-gateway" . &&
        "$check_dir/libexec/lumiqot/lumiqo-gateway" drain -config "$check_dir/gateway.yaml" &&
        XDG_RUNTIME_DIR=/run/user/1000 "$check_dir/libexec/lumiqot/lumiqo-gateway" validate -config "$check_dir/gateway.yaml" &&
        XDG_RUNTIME_DIR=/run/user/1000 "$check_dir/libexec/lumiqot/lumiqo-gateway" init --bundled-routes -config "$check_dir/bundled-routes.yaml" &&
        XDG_RUNTIME_DIR=/run/user/1000 "$check_dir/libexec/lumiqot/lumiqo-gateway" validate -config "$check_dir/bundled-routes.yaml" &&
        grep -qx '  - path_prefix: /lumiqot/host' "$check_dir/bundled-routes.yaml"
); then
    echo "Gateway source $gateway_ref does not support the managed drain command or bundled Bearer Remote and Host route setup" >&2
    exit 1
fi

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
if ! (
    cd "$build_dir/desktop"
    ELECTRON_SKIP_BINARY_DOWNLOAD=1 npm ci --include=dev --no-audit --no-fund --loglevel=error
    npm run build:web
    node --check web-dist/server.cjs
); then
    echo "Desktop source $desktop_ref does not build Web Studio (npm run build:web)" >&2
    exit 1
fi
mkdir -p "$studio_dir"
cp -- "$build_dir/desktop/web-dist/server.cjs" "$studio_dir/server.cjs"
cp -R -- "$build_dir/desktop/web-dist/public" "$studio_dir/public"
if [[ ! -f $studio_dir/public/studio-web.html ]]; then
    echo "Desktop source $desktop_ref: the Web Studio build has no page" >&2
    exit 1
fi
# Source maps would expose the private sources; never ship them.
if [[ -n $(find "$studio_dir" -name '*.map' -print -quit) ]] ||
    grep -rIl 'sourceMappingURL=' "$studio_dir" >/dev/null 2>&1; then
    echo "Desktop source $desktop_ref: the Web Studio build contains source maps" >&2
    exit 1
fi
# Licenses of the npm packages esbuild bundled into server.cjs. The browser
# bundle carries its own list in public/THIRD-PARTY-LICENSES.md.
studio_licenses="$build_dir/studio-licenses"
mkdir -p "$studio_licenses"
if [[ ! -f $studio_dir/public/THIRD-PARTY-LICENSES.md ]]; then
    echo "Desktop source $desktop_ref: the Web Studio build has no THIRD-PARTY-LICENSES.md" >&2
    exit 1
fi
grep -o '^// node_modules/.*' "$studio_dir/server.cjs" |
    sed -E 's#^// node_modules/((@[^/]+/)?[^/ ]+)/.*#\1#' | sort -u > "$build_dir/studio-modules"
if [[ ! -s $build_dir/studio-modules ]]; then
    echo "Desktop source $desktop_ref: found no bundled npm packages in server.cjs" >&2
    exit 1
fi
while IFS= read -r module; do
    module_dir="$build_dir/desktop/node_modules/$module"
    mkdir -p "$studio_licenses/$module"
    if ! compgen -G "$module_dir/LICEN[CS]E*" >/dev/null && ! compgen -G "$module_dir/COPYING*" >/dev/null; then
        echo "Desktop source $desktop_ref: npm package $module has no license file" >&2
        exit 1
    fi
    cp -- "$module_dir"/LICEN[CS]E* "$module_dir"/COPYING* "$module_dir"/NOTICE* "$studio_licenses/$module/" 2>/dev/null || true
    cp -- "$module_dir/package.json" "$studio_licenses/$module/package.json"
done < "$build_dir/studio-modules"

for arch in amd64 arm64; do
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
        # Worker launches this stdio MCP from its own directory for Pi results.
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/lumiqo-result-mcp" ./cmd/lumiqo-result-mcp
        copy_module_licenses ./cmd/lumiqo-result-mcp "$package/licenses/result-mcp"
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
    (
        # Tools for agents, not for services: Worker exposes this directory
        # on the agent PATH, never the rest of libexec.
        cd "$build_dir/sdk/workflow-results-check"
        go build -trimpath -buildvcs=false -ldflags="-s -w" \
            -o "$package/libexec/lumiqot/agent-tools/workflow-results-check" .
        # The agent images import this directory: linkdex for Docker dependency
        # setup, lumiqo-result-mcp and kakiko as MCP servers for the agent.
        cp "$package/libexec/lumiqot/"{linkdex,lumiqo-result-mcp,kakiko} "$package/libexec/lumiqot/agent-tools/"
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
done

cd "$output"
sha256sum "lumiqot-linux-${version}-linux-amd64.tar.gz" \
    "lumiqot-linux-${version}-linux-arm64.tar.gz" > "lumiqot-linux-${version}-SHA256SUMS"
