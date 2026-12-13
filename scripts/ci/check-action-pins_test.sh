#!/usr/bin/env bash

set -euo pipefail

repo_root=$(git rev-parse --show-toplevel)
check="$repo_root/scripts/ci/check-action-pins.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

sha=11d5960a326750d5838078e36cf38b85af677262

expect() {
  local want=$1 name=$2 body=$3
  rm -rf "$work/wf"
  mkdir -p "$work/wf"
  printf '%s\n' "$body" >"$work/wf/ci.yml"
  if "$check" "$work/wf" >/dev/null 2>&1; then got=pass; else got=fail; fi
  if [[ "$got" != "$want" ]]; then
    echo "check-action-pins test: $name: got $got, want $want" >&2
    exit 1
  fi
}

expect pass "pinned with version comment" "steps:
  - uses: actions/checkout@$sha # v4.4.0
  - name: x
    uses: actions/setup-go@$sha # v5.6.0"
expect pass "local action and container image are skipped" "steps:
  - uses: ./.github/actions/setup
  - uses: docker://alpine:3.20"
expect pass "subdirectory action" "steps:
  - uses: github/codeql-action/init@$sha # v3.27.0"
expect fail "major tag" "steps:
  - uses: actions/checkout@v4"
expect fail "exact tag" "steps:
  - uses: actions/checkout@v4.4.0"
expect fail "branch" "steps:
  - uses: actions/checkout@main"
expect fail "SHA without version comment" "steps:
  - uses: actions/checkout@$sha"
expect fail "abbreviated SHA" "steps:
  - uses: actions/checkout@11d5960 # v4.4.0"
expect fail "quoted tag" "steps:
  - uses: 'actions/checkout@v4'"
expect fail "reusable workflow by tag" "jobs:
  call:
    uses: org/repo/.github/workflows/build.yml@v1"

rm -rf "$work/wf"
mkdir -p "$work/wf"
if "$check" "$work/wf" >/dev/null 2>&1; then
  echo "check-action-pins test: accepted a directory with no workflows" >&2
  exit 1
fi

"$check" "$repo_root/.github/workflows" >/dev/null
echo "check-action-pins test: PASS"
