#!/usr/bin/env bash
# Provenance proof for the Lazurio fork of CLIProxyAPI.
#
# Everything in the tree must be the released upstream tag recorded in
# .lazurio/upstream, byte for byte, except:
#   - paths listed in .lazurio/fork-owned-paths (the fork's own part, read
#     by the reviewer in full), and
#   - paths listed in .lazurio/upstream-picks, each of which must equal the
#     same path (mode, type and object) in the named upstream commit, and that
#     commit must be an ancestor of the upstream tag `picks_tag` recorded in
#     .lazurio/upstream with its commit `picks_commit` (a cherry-picked fix).
#     A commit served by SHA alone proves nothing: GitHub also serves commits
#     of forks in the same repository network.
# Both directions count: added, modified and deleted paths. A listed path that
# no longer differs from upstream fails too, so the lists stay exact.
#
# Usage: lazurio-provenance.sh [head-ref]   (default HEAD)
# Needs git and network access to github.com; no secrets.
set -euo pipefail

head_ref="${1:-HEAD}"
# The lists are read from the checked commit itself, never from the worktree.
meta() { git show "$head_ref:.lazurio/$1" 2>/dev/null; }
upstream_file=".lazurio/upstream"
owned_file=".lazurio/fork-owned-paths"
picks_file=".lazurio/upstream-picks"
meta upstream >/dev/null || { echo "FAIL: $head_ref has no $upstream_file"; exit 1; }
meta fork-owned-paths >/dev/null || { echo "FAIL: $head_ref has no $owned_file"; exit 1; }
summary="${GITHUB_STEP_SUMMARY:-/dev/null}"

fail=0
note() { printf '%s\n' "$*"; printf '%s\n' "$*" >> "$summary"; }
bad() { note "FAIL: $*"; fail=1; }

value() { meta upstream | sed -n "s/^$1=//p" | head -n1; }
repository="$(value repository)"
tag="$(value tag)"
commit="$(value commit)"
[[ "$repository" =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ ]] || { echo "FAIL: repository missing or malformed in $upstream_file"; exit 1; }
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "FAIL: tag missing or malformed in $upstream_file"; exit 1; }
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || { echo "FAIL: commit must be a full 40-character SHA in $upstream_file"; exit 1; }

picks_tag="$(value picks_tag)"
picks_commit="$(value picks_commit)"
url="https://github.com/$repository.git"
git fetch --quiet --no-tags --depth=1 "$url" "+refs/tags/$tag:refs/lazurio-provenance/tag"
fetched="$(git rev-parse 'refs/lazurio-provenance/tag^{commit}')"
note "## Provenance: $repository $tag"
if [ "$fetched" != "$commit" ]; then
  bad "upstream tag $tag is $fetched, the repository records $commit"
  exit 1
fi
note "Upstream tag $tag resolves to the recorded commit \`$commit\`."

declare -A owned=() picks=() seen=()
while IFS= read -r line; do
  line="${line%%#*}"; line="$(printf '%s' "$line" | sed 's/[[:space:]]*$//')"
  [ -n "$line" ] && owned["$line"]=1
done < <(meta fork-owned-paths)
if meta upstream-picks >/dev/null; then
  while IFS=$' \t' read -r path sha rest; do
    case "$path" in ''|'#'*) continue ;; esac
    [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || { bad "upstream-picks: $path needs a full upstream commit SHA"; continue; }
    picks["$path"]="$sha"
  done < <(meta upstream-picks)
fi

picks_ready=0
prepare_picks() {
  [ "$picks_ready" = 1 ] && return 0
  [[ "$picks_tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { bad "upstream-picks need picks_tag=<upstream tag> in $upstream_file"; return 1; }
  [[ "$picks_commit" =~ ^[0-9a-f]{40}$ ]] || { bad "upstream-picks need picks_commit=<full SHA of picks_tag> in $upstream_file"; return 1; }
  # Full history of the named upstream tag, without blobs: commits and trees only.
  git fetch --quiet --no-tags --filter=blob:none "$url" "+refs/tags/$picks_tag:refs/lazurio-provenance/picks" \
    || { bad "cannot fetch upstream tag $picks_tag"; return 1; }
  local resolved
  resolved="$(git rev-parse 'refs/lazurio-provenance/picks^{commit}')"
  [ "$resolved" = "$picks_commit" ] || { bad "upstream tag $picks_tag is $resolved, the repository records $picks_commit"; return 1; }
  picks_ready=1
}
entry() { git ls-tree "$1" -- "$2" | awk '{print $1, $2, $3}'; }
pick_ok() {
  local path="$1" sha="$2"
  prepare_picks || return 1
  git cat-file -e "$sha^{commit}" 2>/dev/null && git merge-base --is-ancestor "$sha" "$picks_commit" \
    || { bad "upstream pick $sha for $path is not in the history of upstream $picks_tag"; return 1; }
  [ "$(entry "$sha" "$path")" = "$(entry "$head_ref" "$path")" ]
}

owned_n=0; picks_n=0
while IFS=$'\t' read -r status path; do
  seen["$path"]=1
  if [ -n "${owned[$path]:-}" ]; then
    owned_n=$((owned_n + 1))
  elif [ -n "${picks[$path]:-}" ]; then
    if pick_ok "$path" "${picks[$path]}"; then
      picks_n=$((picks_n + 1))
    else
      bad "$path ($status) is listed as upstream pick ${picks[$path]} but differs from it"
    fi
  else
    bad "$path ($status) differs from upstream $tag and is not a fork-owned path or an upstream pick"
  fi
done < <(git diff --no-renames --name-status "$commit" "$head_ref")

for path in "${!owned[@]}"; do
  [ -n "${seen[$path]:-}" ] || bad "fork-owned path $path no longer differs from upstream; remove it from $owned_file"
done
for path in "${!picks[@]}"; do
  [ -n "${seen[$path]:-}" ] || bad "upstream pick $path no longer differs from upstream $tag; remove it from $picks_file"
done

note "Differs from upstream: $owned_n fork-owned path(s), $picks_n upstream pick(s). Everything else is byte for byte upstream $tag."
exit "$fail"
