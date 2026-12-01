#!/usr/bin/env bash
# Works out the next semantic version from Conventional Commit messages.
#
#   next-version.sh <rev> <notes-file>
#
# Looks at commits since the latest vX.Y.Z tag reachable from <rev>:
#   - "type!: ..." or a "BREAKING CHANGE:" footer  -> major
#   - "feat: ..." / "feat(scope): ..."            -> minor
#   - anything else (fix, perf, chore, docs, ...)  -> patch
# Prints key=value lines (prev, next, bump) for $GITHUB_OUTPUT and writes
# grouped release notes to <notes-file>. Prints next= (empty) if <rev> is
# already tagged, so re-runs don't create a second release.
set -euo pipefail

rev=${1:?usage: next-version.sh <rev> <notes-file>}
notes=${2:?usage: next-version.sh <rev> <notes-file>}
semver='^v[0-9]+\.[0-9]+\.[0-9]+$'

if git tag --points-at "$rev" | grep -Eq "$semver"; then
  echo "prev=$(git tag --points-at "$rev" | grep -E "$semver" | sort -V | tail -1)"
  echo "next="
  echo "bump=none"
  exit 0
fi

prev=$(git tag --merged "$rev" | grep -E "$semver" | sort -V | tail -1 || true)
if [ -n "$prev" ]; then
  range="$prev..$rev"
  IFS=. read -r major minor patch <<<"${prev#v}"
else
  range="$rev"
  major=0 minor=0 patch=0
fi

level=0 # 0 = patch, 1 = minor, 2 = major
breaking=() features=() fixes=() other=()
type_re='^([a-z]+)(\([^)]*\))?(!)?: (.+)$'

while IFS=$'\x1f' read -r -d $'\x1e' sha subject body; do
  sha=${sha//$'\n'/}
  [ -z "$sha" ] && continue
  line="$subject (${sha:0:7})"
  if [[ $subject =~ $type_re ]]; then
    type=${BASH_REMATCH[1]} bang=${BASH_REMATCH[3]}
  else
    type="" bang=""
  fi
  if [ -n "$bang" ] || grep -Eq '^BREAKING[ -]CHANGE:' <<<"$body"; then
    level=2; breaking+=("$line")
  elif [ "$type" = feat ]; then
    [ $level -lt 1 ] && level=1
    features+=("$line")
  elif [ "$type" = fix ] || [ "$type" = perf ]; then
    fixes+=("$line")
  else
    other+=("$line")
  fi
done < <(git log --no-merges --format='%H%x1f%s%x1f%b%x1e' "$range")

if [ $((${#breaking[@]} + ${#features[@]} + ${#fixes[@]} + ${#other[@]})) -eq 0 ]; then
  echo "prev=$prev"; echo "next="; echo "bump=none"
  exit 0
fi

case $level in
  2) bump=major; major=$((major + 1)); minor=0; patch=0 ;;
  1) bump=minor; minor=$((minor + 1)); patch=0 ;;
  *) bump=patch; patch=$((patch + 1)) ;;
esac
next="v$major.$minor.$patch"

{
  section() { # title, items...
    local title=$1; shift
    [ $# -eq 0 ] && return
    printf '## %s\n\n' "$title"
    printf -- '- %s\n' "$@"
    printf '\n'
  }
  section "Breaking changes" ${breaking[@]+"${breaking[@]}"}
  section "Features" ${features[@]+"${features[@]}"}
  section "Fixes" ${fixes[@]+"${fixes[@]}"}
  section "Other changes" ${other[@]+"${other[@]}"}
} >"$notes"

echo "prev=$prev"
echo "next=$next"
echo "bump=$bump"
