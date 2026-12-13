package main

import (
	_ "crypto/sha256" // Register SHA-256 for go-digest.
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

const (
	spdx   = "https://spdx.dev/Document"
	slsa02 = "https://slsa.dev/provenance/v0.2"
	slsa1  = "https://slsa.dev/provenance/v1"
)

func validDigest(d digest.Digest) bool {
	return d.Validate() == nil && d.Algorithm() == digest.SHA256
}

func extractOCI(layout, component, dir string, out io.Writer) error {
	if layout == "" || !slices.Contains(requiredOCIComponents, component) {
		return errors.New("--extract-oci requires a layout directory and a known --component")
	}
	data, err := os.ReadFile(filepath.Join(layout, "index.json"))
	if err != nil {
		return err
	}
	var root oci.Index
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	if root.SchemaVersion != 2 || len(root.Manifests) != 1 || root.Manifests[0].MediaType != oci.MediaTypeImageIndex || root.Manifests[0].Size <= 0 {
		return errors.New("expected exactly one OCI image index in layout")
	}
	idx := root.Manifests[0]
	files := make(map[string][]byte)
	err = checkBuildKit(idx, func(kind string, d digest.Digest) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(layout, "blobs", "sha256", d.Encoded()))
		files[kind] = b
		return b, err
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for kind, b := range files {
		if err := os.WriteFile(filepath.Join(dir, component+"."+kind+".json"), b, 0644); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, idx.Digest)
	return err
}

// checkBuildKit walks the same descriptors for both extraction and offline
// verification. Hash the original bytes before decoding or exporting them.
func checkBuildKit(idx oci.Descriptor, read func(string, digest.Digest) ([]byte, error)) error {
	load := func(kind string, desc oci.Descriptor, value any) error {
		if !validDigest(desc.Digest) || (desc.Size <= 0 && kind != "index") {
			return fmt.Errorf("invalid %s descriptor", kind)
		}
		data, err := read(kind, desc.Digest)
		if err != nil {
			return err
		}
		if (desc.Size > 0 && int64(len(data)) != desc.Size) || digest.FromBytes(data) != desc.Digest {
			return fmt.Errorf("%s size or SHA-256 mismatch", kind)
		}
		if err := json.Unmarshal(data, value); err != nil {
			return fmt.Errorf("%s: %w", kind, err)
		}
		return nil
	}
	var index oci.Index
	if err := load("index", idx, &index); err != nil {
		return err
	}
	if index.SchemaVersion != 2 || index.MediaType != oci.MediaTypeImageIndex || len(index.Manifests) != 2 {
		return errors.New("expected an OCI index with one image and one attestation manifest")
	}
	var image, att oci.Descriptor
	for _, m := range index.Manifests {
		if m.MediaType != oci.MediaTypeImageManifest || !validDigest(m.Digest) || m.Size <= 0 {
			return errors.New("invalid OCI manifest descriptor")
		}
		if m.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
			att = m
		} else if m.Platform != nil && m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
			image = m
		}
	}
	if image.Digest == "" || att.Annotations["vnd.docker.reference.digest"] != image.Digest.String() {
		return errors.New("missing linux/amd64 image or mismatched attestation reference")
	}
	var manifest oci.Manifest
	if err := load("attestation", att, &manifest); err != nil {
		return err
	}
	if manifest.SchemaVersion != 2 || manifest.MediaType != oci.MediaTypeImageManifest || len(manifest.Layers) != 2 {
		return errors.New("expected OCI attestation manifest with SPDX and SLSA layers")
	}
	// Older BuildKit exports only use the index's reference annotations.
	if s := manifest.Subject; s != nil && (s.Digest != image.Digest || s.Size != image.Size || s.MediaType != image.MediaType) {
		return errors.New("attestation subject differs from linux/amd64 image")
	}
	seen := map[string]bool{}
	for _, layer := range manifest.Layers {
		predicate := layer.Annotations["in-toto.io/predicate-type"]
		kind := map[string]string{spdx: "sbom", slsa02: "provenance", slsa1: "provenance"}[predicate]
		if kind == "" || seen[kind] || layer.MediaType != "application/vnd.in-toto+json" {
			return errors.New("unexpected or duplicate in-toto layer")
		}
		seen[kind] = true
		var st statement
		if err := load(kind, layer, &st); err != nil {
			return err
		}
		if err := st.check(predicate, image.Digest); err != nil {
			return fmt.Errorf("%s: %w", kind, err)
		}
	}
	return nil
}

type statement struct {
	Type          string `json:"_type"`
	PredicateType string
	Subject       []struct {
		Name   string
		Digest map[string]string
	}
	Predicate struct {
		SPDXVersion     string
		Packages        []struct{ Name string }
		BuildType       string
		BuildDefinition struct{ BuildType string }
	}
}

func (s statement) check(predicate string, image digest.Digest) error {
	if (s.Type != "https://in-toto.io/Statement/v1" && s.Type != "https://in-toto.io/Statement/v0.1") || s.PredicateType != predicate || len(s.Subject) == 0 {
		return errors.New("invalid in-toto statement or predicate type")
	}
	for _, sub := range s.Subject {
		if strings.TrimSpace(sub.Name) == "" || sub.Digest["sha256"] != image.Encoded() {
			return errors.New("invalid linux/amd64 statement subject")
		}
	}
	p := s.Predicate
	switch predicate {
	case spdx:
		if !strings.HasPrefix(p.SPDXVersion, "SPDX-") || len(p.Packages) == 0 {
			return errors.New("missing SPDX packages")
		}
		for _, pkg := range p.Packages {
			if strings.TrimSpace(pkg.Name) == "" {
				return errors.New("unnamed SPDX package")
			}
		}
	case slsa02:
		if strings.TrimSpace(p.BuildType) == "" {
			return errors.New("missing SLSA v0.2 buildType")
		}
	case slsa1:
		if strings.TrimSpace(p.BuildDefinition.BuildType) == "" {
			return errors.New("missing SLSA v1 buildDefinition.buildType")
		}
	}
	return nil
}
