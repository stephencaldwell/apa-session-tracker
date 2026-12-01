#!/usr/bin/env bash
# Fails if any commit subject in a range isn't a Conventional Commit.
#
#   check-commits.sh <base>..<head>     check every non-merge commit in the range
#   check-commits.sh --message "<msg>"  check a single message (e.g. a PR title)
#
# Accepted:  type(optional-scope)!: description
# Types:     feat fix perf refactor docs style test build ci chore revert
# Merge commits are skipped; they're created by GitHub, not written by hand.
set -euo pipefail

pattern='^(feat|fix|perf|refactor|docs|style|test|build|ci|chore|revert)(\([A-Za-z0-9._/-]+\))?!?: [^ ].*'

fail=0
check() { # sha-or-label, subject
  if [[ $2 =~ $pattern ]]; then
    printf '  ok    %s  %s\n' "$1" "$2"
  else
    printf '  FAIL  %s  %s\n' "$1" "$2"
    [ -n "${GITHUB_ACTIONS:-}" ] && printf '::error title=Not a conventional commit::%s: %s\n' "$1" "$2"
    fail=1
  fi
}

if [ "${1:-}" = --message ]; then
  check "message" "${2:?usage: check-commits.sh --message <msg>}"
else
  range=${1:?usage: check-commits.sh <base>..<head> | --message <msg>}
  count=0
  while IFS=$'\x1f' read -r sha subject; do
    check "${sha:0:7}" "$subject"
    count=$((count + 1))
  done < <(git log --no-merges --reverse --format='%H%x1f%s' "$range")
  [ $count -eq 0 ] && echo "  (no commits to check)"
fi

if [ $fail -ne 0 ]; then
  cat >&2 <<'EOF'

Commit messages on main must follow Conventional Commits:
  type(optional-scope)!: description
  types: feat fix perf refactor docs style test build ci chore revert
  e.g.   feat: track extra payments as credit
         fix(ui): keep cleared extra-charge panel hidden
         feat(api)!: rename credits endpoint
Reword commits with `git rebase -i` (then force-push the branch), or squash-merge
with a conventional PR title.
EOF
  exit 1
fi
