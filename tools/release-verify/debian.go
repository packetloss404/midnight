package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var debName = regexp.MustCompile(`^midnight(-dbgsym)?_([0-9]+\.[0-9]+\.[0-9]+(?:~[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?)-([1-9][0-9]*)_amd64\.(d?deb)$`)

// Mirror collect-debian-artifacts.sh: one main package and one debug
// package, with the same upstream version, Debian revision and architecture.
func packageVersion(debs []string, tag string, smoke bool) (string, error) {
	var version string
	seen := map[string]bool{}
	for _, deb := range debs {
		name := filepath.Base(deb)
		m := debName.FindStringSubmatch(name)
		if m == nil || (m[1] == "" && m[4] != "deb") || seen[m[1]] {
			return "", fmt.Errorf("unexpected or duplicate Debian package %q", name)
		}
		v := m[2] + "-" + m[3]
		if "v"+strings.Replace(m[2], "~", "-", 1) != tag || (version != "" && version != v) {
			return "", fmt.Errorf("Debian package %q conflicts with tag %q or package revision", name, tag)
		}
		version = v
		seen[m[1]] = true
	}
	if !seen[""] || (!smoke && !seen["-dbgsym"]) {
		return "", errors.New("missing Midnight Debian package or required debug package")
	}
	return version, nil
}

// A detached signature authenticates bytes but cannot bind a filename.
// Only standalone signature tests use an empty version. Release checks
// always require a signed .changes for the requested version.
func verifyDeb(deb, fingerprints, version string) error {
	pins, err := os.ReadFile(fingerprints)
	if err != nil {
		return fmt.Errorf("read trusted fingerprints: %w", err)
	}
	args := []string{"--no-options", "--batch", "--no-auto-key-retrieve", "--status-fd=1"}
	var plaintext string
	if version == "" && fileExists(deb+".asc") {
		args = append(args, "--verify", "--", deb+".asc", deb)
	} else {
		base := strings.TrimSuffix(filepath.Base(deb), filepath.Ext(deb))
		base = strings.Replace(base, "midnight-dbgsym_", "midnight_", 1)
		changes := filepath.Join(filepath.Dir(deb), base+".changes")
		if !fileExists(changes) {
			return errors.New("missing signed .changes")
		}
		dir, err := os.MkdirTemp("", "midnight-gpg-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		plaintext = filepath.Join(dir, "manifest")
		args = append(args, "--output", plaintext, "--decrypt", "--", changes)
	}
	status, err := exec.Command("gpg", args...).Output()
	if err != nil {
		return fmt.Errorf("GPG verification failed: %w", err)
	}
	if err := checkSigner(string(status), string(pins), filepath.Dir(fingerprints)); err != nil {
		return err
	}
	if plaintext == "" {
		return nil
	}
	data, err := os.ReadFile(plaintext)
	if err != nil {
		return err
	}
	return checkChangesDigest(deb, string(data), version)
}

func checkSigner(status, pins, keyDir string) error {
	var primary string
	for _, line := range strings.Split(status, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "[GNUPG:]" {
			continue
		}
		switch fields[1] {
		case "EXPKEYSIG", "EXPSIG", "REVKEYSIG", "BADSIG", "ERRSIG":
			return errors.New("invalid, expired or revoked release signature")
		case "VALIDSIG":
			// OpenPGP VALIDSIG includes the primary fingerprint after
			// the signature class, including for signing subkeys.
			if len(fields) != 12 || primary != "" {
				return errors.New("ambiguous release signature")
			}
			primary = fields[11]
		}
	}
	if _, err := hex.DecodeString(primary); err != nil || (len(primary) != 40 && len(primary) != 64) {
		return errors.New("missing valid OpenPGP signer fingerprint")
	}
	for _, line := range strings.Split(pins, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || strings.HasPrefix(fields[0], "#") || !strings.EqualFold(fields[1], primary) {
			continue
		}
		files, err := os.ReadDir(keyDir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if strings.EqualFold(file.Name(), "REVOKED-"+primary+".txt") {
				return errors.New("release signing key is revoked")
			}
		}
		return nil
	}
	return errors.New("signing fingerprint absent from trusted release keys")
}

func checkChangesDigest(deb, manifest, version string) error {
	f, err := os.Open(deb)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	if err != nil {
		return err
	}
	found, checksums, versionFound := false, false, false
	for _, line := range strings.Split(manifest, "\n") {
		if value, ok := strings.CutPrefix(line, "Version:"); ok {
			if versionFound || strings.TrimSpace(value) != version {
				return errors.New("ambiguous or mismatched signed .changes version")
			}
			versionFound = true
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			checksums = strings.TrimSpace(line) == "Checksums-Sha256:"
			continue
		}
		fields := strings.Fields(line)
		if checksums && len(fields) == 3 && fields[2] == filepath.Base(deb) {
			if found || fields[0] != hex.EncodeToString(hash.Sum(nil)) || fields[1] != fmt.Sprint(size) {
				return errors.New("ambiguous or mismatched signed package checksum")
			}
			found = true
		}
	}
	if !versionFound {
		return errors.New("signed .changes lacks Version")
	}
	if !found {
		return errors.New("signed .changes lacks package SHA-256")
	}
	return nil
}
