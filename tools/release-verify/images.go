package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/distribution/reference"
	"github.com/opencontainers/go-digest"
	oci "github.com/opencontainers/image-spec/specs-go/v1"
)

func readImageDigests(path string) ([]string, map[string]digest.Digest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]digest.Digest{}
	var lines []string
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		component, ref, _ := strings.Cut(line, "=")
		parsed, err := reference.Parse(ref)
		image, ok := parsed.(reference.Canonical)
		if err != nil || !ok || !validDigest(image.Digest()) || !slices.Contains(requiredOCIComponents, component) || seen[component] != "" {
			return nil, nil, fmt.Errorf("invalid or duplicate component=repository@sha256:digest on line %d", i+1)
		}
		seen[component] = image.Digest()
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return nil, nil, errors.New("empty image digest manifest")
	}
	return lines, seen, nil
}

func (rep *Report) checkImages(dir string, allowMissing bool) {
	record := func(category, path, detail string, err error) {
		status := "pass"
		if err != nil {
			status = "fail"
			detail = err.Error()
			if allowMissing && errors.Is(err, os.ErrNotExist) {
				status = "warn"
				detail += " (permitted by --allow-missing-supplychain)"
			}
		}
		rep.Findings = append(rep.Findings, Finding{Category: category, Path: path, Detail: detail, Status: status})
	}
	path := filepath.Join(dir, "image-digests.txt")
	lines, refs, err := readImageDigests(path)
	rep.ImageDigests = lines
	if err != nil {
		record("image-digest", path, "", err)
	}
	for _, name := range requiredOCIComponents {
		d := refs[name]
		if d == "" {
			record("image-digest", path, "", fmt.Errorf("%s image digest: %w", name, os.ErrNotExist))
		} else {
			record("image-digest", path, name+" image digest recorded: "+d.String(), nil)
		}
		cosign := filepath.Join(dir, "cosign", name+".verify.json")
		data, err := os.ReadFile(cosign)
		if err == nil {
			rep.CosignSignatures = append(rep.CosignSignatures, cosign)
			err = checkCosignReport(data, d)
		}
		record("cosign", cosign, "report digest matches image index; live signature verification is separate", err)

		prefix := filepath.Join(dir, name+".")
		present := false
		for _, kind := range []string{"index", "attestation", "sbom", "provenance"} {
			if _, err := os.Lstat(prefix + kind + ".json"); !errors.Is(err, os.ErrNotExist) {
				present = true
				break
			}
		}
		if !present {
			record("buildkit", prefix+"index.json", "", fmt.Errorf("%s BuildKit evidence: %w", name, os.ErrNotExist))
			continue
		}
		err = checkBuildKit(oci.Descriptor{Digest: d}, func(kind string, _ digest.Digest) ([]byte, error) {
			data, err := os.ReadFile(prefix + kind + ".json")
			if err != nil {
				return nil, fmt.Errorf("incomplete BuildKit evidence: %v", err)
			}
			return data, nil
		})
		record("buildkit", prefix+"index.json", "verified index, attestation, SPDX and SLSA digests and subjects", err)
		if err == nil {
			rep.SBOMFiles = append(rep.SBOMFiles, prefix+"sbom.json")
			rep.ProvenanceFiles = append(rep.ProvenanceFiles, prefix+"provenance.json")
		}
	}
}

func checkCosignReport(data []byte, d digest.Digest) error {
	var signatures []struct {
		Critical struct {
			Type  string
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			}
		}
	}
	if err := json.Unmarshal(data, &signatures); err != nil {
		return err
	}
	if len(signatures) == 0 {
		return errors.New("empty cosign verification report")
	}
	for _, sig := range signatures {
		if d == "" || sig.Critical.Type != "cosign container image signature" || sig.Critical.Image.Digest != d.String() {
			return errors.New("invalid cosign signature report or image digest mismatch")
		}
	}
	return nil
}
