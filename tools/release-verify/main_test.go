package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/midnight/midnight/internal/build"
)

func TestRunPassesWithUnsignedAllowed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	writeSupplychainArtifacts(t, dir)

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run: %v; stderr=%q", err, stderr.String())
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.OverallStatus != "warn" {
		t.Fatalf("OverallStatus = %q, want warn (deb unsigned)", rep.OverallStatus)
	}
	if len(rep.DebFiles) != 1 {
		t.Fatalf("DebFiles = %v", rep.DebFiles)
	}
}

func TestRunFailsWithoutAllowUnsigned(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1"}, stdout, stderr)
	if err == nil {
		t.Fatal("expected run to fail when an unsigned .deb is present and --allow-unsigned-deb is unset")
	}
}

func TestPackageVersion(t *testing.T) {
	const main = "midnight_0.1.0~alpha.1-1_amd64.deb"
	const debug = "midnight-dbgsym_0.1.0~alpha.1-1_amd64."
	for _, ext := range []string{"deb", "ddeb"} {
		v, err := packageVersion([]string{main, debug + ext}, "v0.1.0-alpha.1", false)
		if err != nil || v != "0.1.0~alpha.1-1" {
			t.Fatalf("unexpected version %q, %v", v, err)
		}
	}
	for _, files := range [][]string{
		{main}, {debug + "deb"}, {main, debug + "deb", debug + "ddeb"},
		{main, debug + "deb", "extra.deb"},
		{main, "midnight-dbgsym_0.1.0~alpha.1-2_amd64.deb"},
		{main, "midnight-dbgsym_0.1.0~alpha.1-1_arm64.ddeb"},
		{main, "midnight-dbgsym_0.1.0~alpha.2-1_amd64.ddeb"},
	} {
		if _, err := packageVersion(files, "v0.1.0-alpha.1", false); err == nil {
			t.Errorf("accepted invalid package set %v", files)
		}
	}
}

func TestRunPassesFullySignedRelease(t *testing.T) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("GnuPG required for real signing fixture")
	}
	home, err := os.MkdirTemp("", "midnight-sign-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GNUPGHOME", home)
	gpg := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("gpg", append([]string{"--batch", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...).Output()
		if err != nil {
			t.Fatalf("gpg %v: %v", args, err)
		}
		return string(out)
	}
	gpg("--quick-generate-key", "Release fixture <test@example.invalid>", "ed25519", "sign", "1d")
	_, fpLine, ok := strings.Cut(gpg("--with-colons", "--list-keys"), "fpr:::::::::")
	if !ok {
		t.Fatal("missing fixture fingerprint")
	}
	fp, _, _ := strings.Cut(fpLine, ":")
	pins := filepath.Join(home, "keys.txt")
	if err := os.WriteFile(pins, []byte("ed25519 "+fp+" 2026-01-01 Fixture"), 0600); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	writeSupplychainArtifacts(t, dir)
	deb := filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb")
	gpg("--armor", "--detach-sign", deb)
	if err := verifyDeb(deb, pins, ""); err != nil {
		t.Fatal(err)
	}
	debug := filepath.Join(dir, "midnight-dbgsym_0.1.0~alpha.1-1_amd64.ddeb")
	if err := os.WriteFile(debug, []byte{4, 5}, 0600); err != nil {
		t.Fatal(err)
	}
	gpg("--armor", "--detach-sign", debug)
	check := func(tag string) error {
		return run([]string{"--artifacts-dir", dir, "--tag", tag, "--fingerprints", pins}, &bytes.Buffer{}, &bytes.Buffer{})
	}
	if check("v0.1.0-alpha.1") == nil {
		t.Fatal("accepted detached signatures without signed package metadata")
	}
	manifest := filepath.Join(home, "manifest")
	changes := strings.TrimSuffix(deb, ".deb") + ".changes"
	sign := func(version string, includeDebug bool) {
		t.Helper()
		data := fmt.Sprintf("Version: %s\nChecksums-Sha256:\n %x 3 %s\n", version, sha256.Sum256([]byte{1, 2, 3}), filepath.Base(deb))
		if includeDebug {
			data += fmt.Sprintf(" %x 2 %s\n", sha256.Sum256([]byte{4, 5}), filepath.Base(debug))
		}
		if err := os.WriteFile(manifest, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		gpg("--yes", "--output", changes, "--clearsign", manifest)
	}
	sign("0.1.0~alpha.1-2", true)
	if check("v0.1.0-alpha.1") == nil {
		t.Fatal("accepted a conflicting signed Version")
	}
	sign("0.1.0~alpha.1-1", false)
	if check("v0.1.0-alpha.1") == nil {
		t.Fatal("accepted unlisted debug package")
	}
	sign("0.1.0~alpha.1-1", true)
	if check("v0.1.0-alpha.2") == nil {
		t.Fatal("accepted a valid package set from another tag")
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err = run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--fingerprints", pins}, stdout, stderr)
	if err != nil {
		t.Fatalf("run: %v; stderr=%q", err, stderr.String())
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.OverallStatus != "pass" {
		t.Fatalf("OverallStatus = %q, want pass", rep.OverallStatus)
	}
	if rep.PinnedCosignVersion != build.RequiredCosignVersion {
		t.Fatalf("PinnedCosignVersion = %q, want %q", rep.PinnedCosignVersion, build.RequiredCosignVersion)
	}
	if err := os.WriteFile(deb, []byte{3, 2, 1}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyDeb(deb, pins, "0.1.0~alpha.1-1"); err == nil {
		t.Fatal("accepted changed package")
	}
	if err := os.WriteFile(deb, []byte{1, 2, 3}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "REVOKED-"+fp+".txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyDeb(deb, pins, "0.1.0~alpha.1-1"); err == nil {
		t.Fatal("accepted revoked signer")
	}
}

func TestRejectUnsignedManifestAndBogusSignature(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GNUPGHOME", home)
	dir := t.TempDir()
	deb := filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb")
	for _, name := range []string{deb, strings.TrimSuffix(deb, ".deb") + ".changes", deb + ".asc"} {
		if err := os.WriteFile(name, []byte("unsigned"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := verifyDeb(deb, deb, ""); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
}

func TestRunReadsCosignPinFromVersionsFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	writeSupplychainArtifacts(t, dir)
	versionsPath := filepath.Join(dir, "versions.yaml")
	versionsBody := "buildkit: " + build.RequiredBuildKitVersion + "\ndistribution: v3.0.0\ntraefik: v3.1.5\nlego: v4.17.4\ncosign: " + build.RequiredCosignVersion + "\ncosign_linux_amd64_digest: \"" + build.RequiredCosignLinuxAMD64Digest + "\"\ncosign_linux_arm64_digest: \"" + build.RequiredCosignLinuxARM64Digest + "\"\n"
	if err := os.WriteFile(versionsPath, []byte(versionsBody), 0o644); err != nil {
		t.Fatalf("WriteFile versions: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb", "--versions-file", versionsPath}, stdout, stderr)
	if err != nil {
		t.Fatalf("run: %v; stderr=%q", err, stderr.String())
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.PinnedCosignVersion != build.RequiredCosignVersion {
		t.Fatalf("PinnedCosignVersion = %q, want %q", rep.PinnedCosignVersion, build.RequiredCosignVersion)
	}
	if rep.PinnedCosignLinuxAMD64Digest != build.RequiredCosignLinuxAMD64Digest {
		t.Fatalf("PinnedCosignLinuxAMD64Digest = %q, want %q", rep.PinnedCosignLinuxAMD64Digest, build.RequiredCosignLinuxAMD64Digest)
	}
	hasPinFinding := false
	for _, f := range rep.Findings {
		if f.Category == "versions-pin" && f.Status == "pass" {
			hasPinFinding = true
		}
	}
	if !hasPinFinding {
		t.Fatalf("expected a passing versions-pin finding; findings=%+v", rep.Findings)
	}
}

func TestRunRejectsCosignPinDrift(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	writeSupplychainArtifacts(t, dir)
	versionsPath := filepath.Join(dir, "versions.yaml")
	versionsBody := "buildkit: " + build.RequiredBuildKitVersion + "\ndistribution: v3.0.0\ntraefik: v3.1.5\nlego: v4.17.4\ncosign: v0.0.0-drift\n"
	if err := os.WriteFile(versionsPath, []byte(versionsBody), 0o644); err != nil {
		t.Fatalf("WriteFile versions: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb", "--versions-file", versionsPath}, stdout, stderr)
	if err == nil {
		t.Fatal("expected run to fail when cosign pin drift detected")
	}
}

func TestRunFailsWhenSupplychainEvidenceMissing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb"}, stdout, stderr)
	if err == nil {
		t.Fatal("expected run to fail when cosign, SBOM, and provenance evidence are missing")
	}
}

func TestRunFailsWhenDebPackageMissing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSupplychainArtifacts(t, dir)

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb"}, stdout, stderr)
	if err == nil {
		t.Fatal("expected run to fail when the .deb package is missing")
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.OverallStatus != "fail" {
		t.Fatalf("OverallStatus = %q, want fail", rep.OverallStatus)
	}
}

func TestRunFailsWhenRequiredOCIImageEvidenceMissing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cosign"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cosign", "server.verify.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile verify: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "image-digests.txt"), []byte("server=ghcr.io/example/midnight-server:v0.1.0-alpha.1@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0o644); err != nil {
		t.Fatalf("WriteFile image digests: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "midnight-server.sbom.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile sbom: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "midnight-server.provenance.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile prov: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb"}, stdout, stderr)
	if err == nil {
		t.Fatal("expected run to fail when required OCI image evidence is incomplete")
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.OverallStatus != "fail" {
		t.Fatalf("OverallStatus = %q, want fail", rep.OverallStatus)
	}
}

func TestRunWarnsWhenRequiredOCIImageEvidenceMissingButAllowed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "midnight_0.1.0~alpha.1-1_amd64.deb"), []byte{0x1, 0x2, 0x3}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	err := run([]string{"--artifacts-dir", dir, "--tag", "v0.1.0-alpha.1", "--allow-unsigned-deb", "--allow-missing-supplychain"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run: %v; stderr=%q", err, stderr.String())
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if rep.OverallStatus != "warn" {
		t.Fatalf("OverallStatus = %q, want warn", rep.OverallStatus)
	}
}
