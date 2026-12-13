package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestReleaseWorkflowGates(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Permissions map[string]string
		Jobs        map[string]struct {
			If          string
			Environment string
			Permissions map[string]string
			Steps       []struct{ ID, Run string }
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(workflow.Permissions) != 1 || workflow.Permissions["contents"] != "read" || len(workflow.Jobs["build"].Permissions) != 0 {
		t.Fatal("dispatch must only receive contents:read")
	}
	for _, job := range []string{"build-and-sign", "publish-distribution"} {
		if !strings.HasPrefix(workflow.Jobs[job].If, "github.event_name == 'push' && github.ref_type == 'tag'") {
			t.Fatalf("%s must require a tag push", job)
		}
	}
	if workflow.Jobs["build-and-sign"].Environment != "midnight-release" ||
		strings.Contains(string(data), "DEB_SIGNING_PRIVATE_KEY") || // not-a-failure-code
		strings.Contains(string(data), "DEB_SIGNING_PASSPHRASE") || // not-a-failure-code
		!strings.Contains(string(data), "secrets.MIDNIGHT_SIGNED_CHANGES") {
		t.Fatal("publication requires an offline signature and the protected release environment")
	}
	if runtime.GOOS == "windows" {
		return // Actions shell semantics are exercised on Linux.
	}
	var resolve string
	for _, step := range workflow.Jobs["build"].Steps {
		if step.ID == "version" {
			resolve = step.Run
		}
	}
	if resolve == "" {
		t.Fatal("missing release version step")
	}
	for _, tc := range []struct {
		name, event, input, merged, want string
	}{
		{"dispatch on tag", "workflow_dispatch", "v0.1.0-alpha.1", "no", "0.1.0-alpha.1"},
		{"reject development", "workflow_dispatch", "v0.0.0-dev", "no", ""},
		{"reject malformed", "workflow_dispatch", "v0.1.0\ntag=v0.2.0", "no", ""},
		{"reject unmerged", "push", "", "no", ""},
		{"use pushed tag", "push", "", "yes", "1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "output")
			script := `git() {
  case "$1" in
    merge-base) test "$MERGED" = yes ;;
    checkout) test "$2" = --detach ;;
    rev-parse) test "$2" = HEAD && echo 0123456789012345678901234567890123456789 ;;
    show) echo 2026-12-12T00:00:00Z ;;
    *) return 1 ;;
  esac
}
` + resolve
			cmd := exec.Command("bash", "-ec", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output, "GITHUB_EVENT_NAME="+tc.event,
				"GITHUB_REF_TYPE=tag", "GITHUB_REF_NAME=v1.0.0", "DISPATCH_TAG="+tc.input, "MERGED="+tc.merged)
			out, err := cmd.CombinedOutput()
			if tc.want == "" {
				if err == nil {
					t.Fatal("accepted invalid release")
				}
				return
			}
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got, err := os.ReadFile(output)
			if err != nil || !strings.HasPrefix(string(got), "tag=v"+tc.want+"\nversion="+tc.want+"\ncommit=0123456789012345678901234567890123456789\n") {
				t.Fatalf("unexpected version output %q (%v)", got, err)
			}
		})
	}
}

func TestImagePublicationPreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		return
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("requires jq")
	}
	script, err := filepath.Abs("../../packaging/release/publish-images.sh")
	if err != nil {
		t.Fatal(err)
	}
	const harness = `set -eu
export GH_TOKEN=fixture GITHUB_ACTOR=fixture GITHUB_API_URL=https://api.example.invalid
export GITHUB_REPOSITORY_OWNER=Example GITHUB_REPOSITORY=Example/midnight GITHUB_REF_NAME=v0.1.0-alpha.1
export RUNNER_TEMP=$PWD RELEASE_ARTIFACTS_DIR=$PWD GITHUB_OUTPUT=$PWD/result
digest=sha256:$(printf 'index' | sha256sum | cut -d' ' -f1)
for c in server worker agent buildkit registry; do
  echo "$c=ghcr.io/example/midnight-$c@$digest" >>image-digests.txt
done
curl() {
  case "${!#}" in
    */releases/tags/*) if [[ $MODE = released ]]; then echo 200; else echo 404; fi ;;
    */token\?*) echo '{"token":"fake"}' ;;
    */manifests/*)
      printf '{"errors":[{"code":"MANIFEST_UNKNOWN"}]}' >"$response"
      case "$MODE:${!#}" in
        conflict:*registry/*) printf other >"$response"; echo 200 ;;
        match:*) printf index >"$response"; echo 200 ;;
        denied:*registry/*) echo 403 ;;
        outage:*registry/*) return 7 ;;
        invalid:*registry/*) printf unexpected >"$response"; echo 404 ;;
        *) echo 404 ;;
      esac ;;
    *) exit 5 ;;
  esac
}
skopeo() {
  if [[ $1 = inspect ]]; then printf index; return; fi
  echo copy >>writes
  while [[ $1 != --digestfile ]]; do shift; done
  printf 'sha256:%s' "$digest" >"$2"
}
source "$1"
`
	for _, mode := range []string{"released", "conflict", "match", "denied", "outage", "invalid", "new"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.Command("bash", "-ec", harness, "test", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "MODE="+mode)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (mode == "new" || mode == "match") {
				t.Fatalf("%v: %s", err, out)
			}
			writes, _ := os.ReadFile(filepath.Join(dir, "writes"))
			want := 0
			if mode == "new" {
				want = 5
			}
			if strings.Count(string(writes), "copy") != want {
				t.Fatalf("unexpected image writes: %s", writes)
			}
		})
	}
}
