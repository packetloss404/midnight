#!/usr/bin/env bash
# Fail when a workflow uses an external action by a movable reference.
#
# Every `uses:` that names another repository must pin a full 40-character
# commit SHA and carry the release it came from as a trailing comment, for
# example:
#
#   uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4.4.0
#
# A tag or branch can be moved to different code after review; a commit SHA
# cannot. The comment keeps the pin readable and lets Dependabot update the
# SHA and the comment together. Local actions (`./path`) and container images
# (`docker://`) are not repository references and are skipped.
#
# Usage: check-action-pins.sh [workflow-dir]   (default: .github/workflows)

set -euo pipefail

dir=${1:-.github/workflows}
if [[ ! -d "$dir" ]]; then
  echo "check-action-pins: no workflow directory at $dir" >&2
  exit 2
fi

shopt -s nullglob
files=("$dir"/*.yml "$dir"/*.yaml)
if (( ${#files[@]} == 0 )); then
  echo "check-action-pins: no workflow files in $dir" >&2
  exit 2
fi

pinned='^[[:space:]-]*uses:[[:space:]]*[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}[[:space:]]+#[[:space:]]*v[0-9]+(\.[0-9]+){0,2}[[:space:]]*$'
failures=0
checked=0
for file in "${files[@]}"; do
  line_number=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    line_number=$((line_number + 1))
    [[ "$line" =~ ^[[:space:]-]*uses:[[:space:]]*([^[:space:]#]+) ]] || continue
    ref=${BASH_REMATCH[1]}
    ref=${ref%\"}; ref=${ref#\"}; ref=${ref%\'}; ref=${ref#\'}
    case "$ref" in
      ./* | docker://*) continue ;;
    esac
    checked=$((checked + 1))
    if [[ ! "$line" =~ $pinned ]]; then
      echo "$file:$line_number: pin $ref to a full commit SHA with a '# vX.Y.Z' comment" >&2
      failures=$((failures + 1))
    fi
  done <"$file"
done

if (( failures > 0 )); then
  echo "check-action-pins: $failures unpinned action reference(s)" >&2
  exit 1
fi
echo "check-action-pins: $checked action references pinned to commit SHAs"
