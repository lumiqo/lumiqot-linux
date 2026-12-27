#!/usr/bin/env bash
# Run one prompt, or a check without inference, in an Agent Plugin image the
# way Lumiqot Worker starts its agents.
set -euo pipefail

usage() {
    cat >&2 <<'EOF'
usage: trial.sh --image IMAGE --work DIR [--live PLUGIN_DIR] --check
       trial.sh --image IMAGE --work DIR [--live PLUGIN_DIR] [options] < prompt.txt

  --image IMAGE     plugin image built by apc
  --work DIR        working directory of the agent; its .agents/skills is managed here
  --live DIR        read the skills in DIR/skills instead of the copies in the image
  --check           list the skills Pi finds; sends no prompt
  --harness NAME    pi (default), claude or codex
  --provider NAME   Pi provider, for example anthropic or ollama
  --model MODEL     model ID
  --effort LEVEL    reasoning level
  --network NAME    bridge (default) or closed
  --timeout TIME    default 30m
  --tools-image I   default lumiqot-ai:latest
EOF
    exit 2
}
die() { echo "trial.sh: $*" >&2; exit 2; }

image='' work='' live='' check='' harness=pi provider='' model='' effort=''
network=bridge timeout=30m tools=lumiqot-ai:latest
while (($#)); do
    case $1 in
    --check) check=1; shift; continue ;;
    --image | --work | --live | --harness | --provider | --model | --effort | --network | --timeout | --tools-image)
        (($# > 1)) || usage ;;
    *) usage ;;
    esac
    case $1 in
    --image) image=$2 ;;
    --work) work=$2 ;;
    --live) live=$2 ;;
    --harness) harness=$2 ;;
    --provider) provider=$2 ;;
    --model) model=$2 ;;
    --effort) effort=$2 ;;
    --network) network=$2 ;;
    --timeout) timeout=$2 ;;
    --tools-image) tools=$2 ;;
    esac
    shift 2
done
[[ $image && $work ]] || usage
[[ -z $check || $harness == pi ]] || die "--check supports only pi"

metadata=$(docker image inspect --format '{{index .Config.Labels "org.lumiqot.agent-plugin.metadata"}}' -- "$image")
[[ $metadata ]] || die "$image is not an Agent Plugin image"
mkdir -p -- "$work"
work=$(realpath -- "$work")
mounts=(--mount-rw "$work")

# Skill name -> path inside the container. Live skills replace the image's.
declare -A skills=()
while IFS= read -r name; do
    [[ -z $name ]] || skills[$name]=/opt/plugin/skills/$name
done < <(jq -r '.skills[]?' <<<"$metadata")
if [[ $live ]]; then
    live=$(realpath -- "$live")
    mounts+=(--mount-ro "$live")
    for file in "$live"/skills/*/SKILL.md; do
        [[ -f $file ]] || continue
        dir=${file%/SKILL.md}
        skills[${dir##*/}]=$dir
    done
fi

# Codex and Claude discover the links; Pi gets them as arguments.
links=$work/.agents/skills
mkdir -p -- "$links" "$work/.claude"
find "$links" -mindepth 1 -maxdepth 1 -type l -delete
[[ -e $work/.claude/skills || -L $work/.claude/skills ]] || ln -s ../.agents/skills "$work/.claude/skills"
pi_skills=()
for name in "${!skills[@]}"; do
    ln -s -- "${skills[$name]}" "$links/$name"
    pi_skills+=(--skill "$links/$name")
done

run=(lumiqot isolator run --network "$network" --image "$image" --tools-image "$tools"
    "${mounts[@]}" --cwd "$work" --timeout "$timeout")
bin=/opt/lumiqot-ai/bin
pi=("$bin/pi" --offline --no-approve --no-extensions --no-session)

if [[ $check ]]; then
    # Pi answers and exits when its input closes.
    { echo '{"type":"get_commands"}'; sleep 5; } |
        "${run[@]}" -- "${pi[@]}" --mode rpc "${pi_skills[@]}" 2>/dev/null |
        jq -r 'select(.command == "get_commands") | .data.commands[] | select(.source == "skill")
            | "\(.name | sub("^skill:"; ""))\t\(.description)"' | sort >"$work/.trial-skills"
    cat -- "$work/.trial-skills"
    missing=$(comm -23 <(printf '%s\n' "${!skills[@]}" | sed '/^$/d' | sort) <(cut -f1 "$work/.trial-skills" | sort))
    rm -f -- "$work/.trial-skills"
    [[ -z $missing ]] || { echo "trial.sh: not loaded: ${missing//$'\n'/ }" >&2; exit 1; }
    exit 0
fi

[[ ! -t 0 ]] || die "give the prompt on standard input"
prompt=$(cat)
[[ $prompt ]] || die "the prompt is empty"
state=$(mktemp -d)
trap 'rm -rf -- "$state"' EXIT
run+=(--state-dir "$state" --harness "$harness")

case $harness in
pi)
    [[ $provider && $model ]] || die "pi needs --provider and --model"
    host=${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}
    for file in models.json settings.json models-store.json; do
        [[ ! -f $host/$file ]] || cp -- "$host/$file" "$state/"
    done
    [[ $provider == ollama ]] || run+=(--pi-oauth-provider "$provider")
    agent=("${pi[@]}" --provider "$provider" --model "$model" ${effort:+--thinking "$effort"} "${pi_skills[@]}" -p "$prompt")
    ;;
claude)
    token=$HOME/.config/lumiqot/claude-oauth-token
    [[ ! -f $token ]] || run+=(--auth-file "$token")
    agent=("$bin/claude" -p --dangerously-skip-permissions --no-session-persistence
        ${model:+--model "$model"} ${effort:+--effort "$effort"} -- "$prompt")
    ;;
codex)
    run+=(--auth-file "${CODEX_HOME:-$HOME/.codex}/auth.json")
    agent=("$bin/codex" -a never exec --sandbox danger-full-access --skip-git-repo-check
        ${model:+-m "$model"} ${effort:+-c "model_reasoning_effort=\"$effort\""} -- "$prompt")
    ;;
*) die "unknown harness $harness" ;;
esac
"${run[@]}" -- "${agent[@]}" </dev/null
