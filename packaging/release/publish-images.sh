#!/usr/bin/env bash
# Only the protected tag job calls this script. Check the complete set
# before the first upload, then recheck immediately before each copy.
set -euo pipefail
shopt -s inherit_errexit

components=(server worker agent buildkit registry)
declare -A expected
owner=${GITHUB_REPOSITORY_OWNER,,}
tag=${GITHUB_REF_NAME:?}
response=$(mktemp)
trap 'rm -f "$response"' EXIT

# Only an authenticated missing manifest authorizes creation. Compare
# the raw index bytes. Do not resolve a platform-specific child digest.
registry_state() {
  local component=$1 repository="$owner/midnight-$1" token status digest
  token=$(curl --fail --silent --show-error --user "$GITHUB_ACTOR:$GH_TOKEN" \
    "https://ghcr.io/token?service=ghcr.io&scope=repository:$repository:pull,push" |
    jq -er '.token | select(type == "string" and length > 0)')
  status=$(curl --silent --show-error -o "$response" -w '%{http_code}' \
    -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
    "https://ghcr.io/v2/$repository/manifests/$tag")
  case "$status" in
    200)
      digest=$(sha256sum "$response" | cut -d' ' -f1)
      if [ "sha256:$digest" != "${expected[$component]}" ]; then
        echo "::error::Refusing to replace $repository:$tag" >&2
        exit 1
      fi
      echo present ;;
    404)
      jq -e '.errors | length == 1 and (.[0].code == "MANIFEST_UNKNOWN" or .[0].code == "NAME_UNKNOWN")' "$response" >/dev/null
      echo absent ;;
    *) echo "::error::Cannot verify $repository:$tag (HTTP $status)" >&2; exit 1 ;;
  esac
}

status=$(curl --silent --show-error -o "$response" -w '%{http_code}' \
  -H "Authorization: Bearer $GH_TOKEN" \
  "$GITHUB_API_URL/repos/$GITHUB_REPOSITORY/releases/tags/$tag")
if [ "$status" != 404 ]; then
  echo "::error::Release $tag already exists or could not be checked (HTTP $status)"
  exit 1
fi

for component in "${components[@]}"; do
  digest=$(skopeo inspect --raw "oci:artifacts/oci/$component" | sha256sum | cut -d' ' -f1)
  expected[$component]="sha256:$digest"
  grep -Fxq "$component=ghcr.io/$owner/midnight-$component@sha256:$digest" "$RELEASE_ARTIFACTS_DIR/image-digests.txt"
  registry_state "$component" >/dev/null
done

for component in "${components[@]}"; do
  repository="ghcr.io/$owner/midnight-$component"
  state=$(registry_state "$component")
  if [ "$state" = absent ]; then
    skopeo copy --all --preserve-digests --authfile "$HOME/.docker/config.json" \
      --digestfile "$RUNNER_TEMP/$component.digest" "oci:artifacts/oci/$component" "docker://$repository:$tag"
    test "$(cat "$RUNNER_TEMP/$component.digest")" = "${expected[$component]}"
  fi
  echo "$component=$repository@${expected[$component]}" >> "$GITHUB_OUTPUT"
done
