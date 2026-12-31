// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The API refuses to change most resources unless If-Match names their current
// version: 428 without the header, 412 for another version. Commands either
// take the version from the user or read it right before the change.

func versionRefusal(err error) (*cliAPIStatusFailure, bool) {
	var failure *cliAPIStatusFailure
	if errors.As(err, &failure) && strings.HasPrefix(failure.Status, "412") {
		return failure, true
	}
	return nil, false
}

// explainNamedVersion explains the refusal of a version that the user passed.
// Every other failure is returned as it is.
func explainNamedVersion(err error, kind string, version int64, done, listCommand string) error {
	failure, refused := versionRefusal(err)
	if !refused {
		return err
	}
	return &describedFailure{
		message: fmt.Sprintf(
			"the %s is not at version %d, so nothing was %s (%s); it may have changed in the meantime: check it with `%s`, then run the command again with its current version",
			kind, version, done, strings.TrimSpace(failure.Status), listCommand,
		),
		cause: err,
	}
}

// explainReadVersion explains the refusal of a version that the command read
// itself. Every other failure is returned as it is.
func explainReadVersion(err error, kind, done string) error {
	failure, refused := versionRefusal(err)
	if !refused {
		return err
	}
	return &describedFailure{
		message: fmt.Sprintf(
			"the %s changed after it was read, so nothing was %s (%s); review it, then run the command again",
			kind, done, strings.TrimSpace(failure.Status),
		),
		cause: err,
	}
}

// requireReportedVersion refuses to go on without a version to send.
func requireReportedVersion(kind, change string, version int64) error {
	if version < 1 {
		return fmt.Errorf("this server did not report a %s version, so the %s cannot be made safe; upgrade the server", kind, change)
	}
	return nil
}

// revokeAtCurrentVersion reads the resource at path and revokes it at the
// version it has. A resource that is already revoked is left alone: revoking
// raised its version, and the server would refuse the key of the first request
// together with the new version.
func (c *cliAPIClient) revokeAtCurrentVersion(kind, path, key string) ([]byte, error) {
	var current struct {
		ResourceVersion int64      `json:"resource_version"`
		RevokedAt       *time.Time `json:"revoked_at"`
	}
	if _, err := c.doJSON(http.MethodGet, path, nil, "", &current); err != nil {
		return nil, fmt.Errorf("read %s: %w", kind, err)
	}
	if current.RevokedAt != nil {
		return nil, nil
	}
	if err := requireReportedVersion(kind, "revocation", current.ResourceVersion); err != nil {
		return nil, err
	}
	raw, err := c.doJSONIfMatch(http.MethodDelete, path, nil, key, cliVersionETag(current.ResourceVersion), nil)
	return raw, explainReadVersion(err, kind, "revoked")
}
