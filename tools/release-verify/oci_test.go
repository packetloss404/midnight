package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

func writeEvidence(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
}

// Build from the leaves up so malformed statements can still have correct hashes.
func fixtureLayout(t *testing.T, name, version, spdxDoc, provenance string, wrongSubject bool) (string, digest.Digest) {
	t.Helper()
	dir := t.TempDir()
	blob := func(media string, v any) oci.Descriptor {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		d := digest.FromBytes(data)
		writeEvidence(t, filepath.Join(dir, "blobs", "sha256", d.Encoded()), data)
		return oci.Descriptor{MediaType: media, Digest: d, Size: int64(len(data))}
	}
	image := oci.Descriptor{MediaType: oci.MediaTypeImageManifest, Digest: digest.FromString(name), Size: 123, Platform: &oci.Platform{OS: "linux", Architecture: "amd64"}}
	subject := image.Digest
	if wrongSubject {
		subject = digest.FromString("unrelated")
	}
	layer := func(kind, pred string) oci.Descriptor {
		desc := blob("application/vnd.in-toto+json", map[string]any{
			"_type": "https://in-toto.io/Statement/v1", "predicateType": kind,
			"subject":   []any{map[string]any{"name": name, "digest": map[string]string{"sha256": subject.Encoded()}}},
			"predicate": json.RawMessage(pred),
		})
		desc.Annotations = map[string]string{"in-toto.io/predicate-type": kind}
		return desc
	}
	v := specs.Versioned{SchemaVersion: 2}
	att := blob(oci.MediaTypeImageManifest, oci.Manifest{Versioned: v, MediaType: oci.MediaTypeImageManifest, Subject: &image, Layers: []oci.Descriptor{layer(version, provenance), layer(spdx, spdxDoc)}})
	att.Annotations = map[string]string{"vnd.docker.reference.type": "attestation-manifest", "vnd.docker.reference.digest": image.Digest.String()}
	idx := blob(oci.MediaTypeImageIndex, oci.Index{Versioned: v, MediaType: oci.MediaTypeImageIndex, Manifests: []oci.Descriptor{att, image}})
	root, err := json.Marshal(oci.Index{Versioned: v, MediaType: oci.MediaTypeImageIndex, Manifests: []oci.Descriptor{idx}})
	if err != nil {
		t.Fatal(err)
	}
	writeEvidence(t, filepath.Join(dir, "index.json"), root)
	return dir, idx.Digest
}

const (
	sampleSPDX = `{"spdxVersion":"SPDX-2.3","packages":[{"name":"base"}]}`
	sampleSLSA = `{"buildDefinition":{"buildType":"https://example.invalid/build"}}`
)

func writeSupplychainArtifacts(t *testing.T, dir string) {
	t.Helper()
	var lines strings.Builder
	for _, name := range requiredOCIComponents {
		layout, d := fixtureLayout(t, name, slsa1, sampleSPDX, sampleSLSA, false)
		var stdout bytes.Buffer
		if err := run([]string{"--component", name, "--extract-oci", layout, "--artifacts-dir", dir}, &stdout, io.Discard); err != nil {
			t.Fatal(err)
		}
		if stdout.String() != d.String()+"\n" {
			t.Fatalf("unexpected extraction output %q", stdout.String())
		}
		fmt.Fprintf(&lines, "%s=ghcr.io/example/midnight-%s@%s\n", name, name, d)
		report := fmt.Sprintf(`[{"critical":{"type":"cosign container image signature","image":{"docker-manifest-digest":"%s"}}}]`, d)
		writeEvidence(t, filepath.Join(dir, "cosign", name+".verify.json"), []byte(report))
	}
	writeEvidence(t, filepath.Join(dir, "image-digests.txt"), []byte(lines.String()))
}

func TestExtractStatements(t *testing.T) {
	for _, tc := range []struct {
		name, version, doc, prov string
		wrongSubject, wantErr    bool
	}{
		{"legacy SLSA", slsa02, sampleSPDX, `{"buildType":"buildkit"}`, false, false},
		{"empty packages", slsa1, `{"spdxVersion":"SPDX-2.3","packages":[]}`, sampleSLSA, false, true},
		{"empty provenance", slsa1, sampleSPDX, "{}", false, true},
		{"subject mismatch", slsa1, sampleSPDX, sampleSLSA, true, true},
		{"unknown predicate", "unknown", sampleSPDX, sampleSLSA, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout, _ := fixtureLayout(t, "agent", tc.version, tc.doc, tc.prov, tc.wrongSubject)
			if err := extractOCI(layout, "agent", t.TempDir(), io.Discard); (err != nil) != tc.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRejectMismatchedEvidenceEvenInSmokeMode(t *testing.T) {
	dir := t.TempDir()
	writeSupplychainArtifacts(t, dir)
	for _, name := range []string{"index.json", "attestation.json", "provenance.json", "sbom.json", "cosign", "empty report", "missing layer", "duplicate image"} {
		t.Run(name, func(t *testing.T) {
			target := filepath.Join(dir, "agent."+name)
			switch name {
			case "cosign", "empty report":
				target = filepath.Join(dir, "cosign", "agent.verify.json")
			case "missing layer":
				target = filepath.Join(dir, "agent.sbom.json")
			case "duplicate image":
				target = filepath.Join(dir, "image-digests.txt")
			}
			original, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			defer writeEvidence(t, target, original)
			switch name {
			case "cosign":
				other, err := os.ReadFile(filepath.Join(dir, "cosign", "worker.verify.json"))
				if err != nil {
					t.Fatal(err)
				}
				writeEvidence(t, target, other)
			case "empty report":
				writeEvidence(t, target, []byte("[]"))
			case "missing layer":
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
			case "duplicate image":
				writeEvidence(t, target, bytes.Repeat(original, 2))
			default:
				writeEvidence(t, target, append(original, '\n'))
			}
			var rep Report
			rep.checkImages(dir, true)
			if aggregate(rep.Findings) != "fail" {
				t.Fatal("accepted inconsistent evidence")
			}
		})
	}
}
