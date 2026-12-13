// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/midnight/midnight/internal/idempotency"
	"github.com/midnight/midnight/pkg/midnightctl"
)

// changesetFlags are the flags every `midnight changeset` subcommand accepts.
type changesetFlags struct {
	environmentID *string
	key           *string
	revision      *int64
}

func defineChangesetFlags(fs *flag.FlagSet) changesetFlags {
	return changesetFlags{
		environmentID: cliEnvironmentIDFlag(fs, "environment whose changeset is being reviewed"),
		key:           cliIdempotencyKeyFlag(fs, "idempotency key; required for changeset apply, apply-and-deploy, and discard"),
		revision:      fs.Int64("revision", 0, "positive changeset revision the transition expects"),
	}
}

func runChangeset(args []string, stdout io.Writer) error {
	usageError := func(format string, args ...any) error {
		return &CLIExitError{Code: cliUsageExitCode, Cause: fmt.Errorf(format, args...)}
	}
	if len(args) < 1 {
		return usageError("usage: midnight changeset get|validate|apply|apply-and-deploy|discard --environment-id <id> [--revision <n>] [--idempotency-key <key>]")
	}
	command := args[0]
	switch command {
	case "get", "validate", "apply", "apply-and-deploy", "discard":
	default:
		return usageError("unknown changeset command %q", command)
	}
	fs, cfg := newAPIFlagSet("midnight changeset "+command, io.Discard)
	f := defineChangesetFlags(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return usageError("%w", err)
	}
	if fs.NArg() != 0 {
		return usageError("midnight changeset %s takes no positional arguments", command)
	}
	environmentID := strings.TrimSpace(*f.environmentID)
	key := *f.key
	revision := *f.revision
	revisionSet := flagSupplied(fs, "revision")
	if revisionSet && revision < 1 {
		return usageError("--revision must be a positive integer")
	}
	if environmentID == "" {
		return usageError("--environment-id is required")
	}
	if command != "get" && !revisionSet {
		return usageError("--revision is required for changeset %s", command)
	}
	if command == "apply" || command == "apply-and-deploy" || command == "discard" {
		if key == "" {
			return usageError("--idempotency-key is required for changeset %s", command)
		}
		if strings.Contains(key, ",") || idempotency.ValidateKey(idempotency.Key(key)) != nil {
			return usageError("--idempotency-key must be 1 to 255 visible ASCII characters without commas")
		}
	}
	client, err := newHumanChangesetClient(cfg)
	if err != nil {
		return usageError("%w", err)
	}
	path := "/api/v1alpha/environments/" + url.PathEscape(environmentID) + "/changeset"
	method := http.MethodGet
	ctx, cancel := cliOutputContext(stdout)
	defer cancel()
	request := midnightctl.TransitionEnvironmentChangesetRequest{ExpectedRevision: revision}
	validator := midnightctl.ChangesetIfMatch(fmt.Sprintf(`"%d"`, revision))
	var call func() (*http.Response, error)
	switch command {
	case "get":
		call = func() (*http.Response, error) { return client.client.GetEnvironmentChangeset(ctx, environmentID) }
	case "validate":
		call = func() (*http.Response, error) {
			return client.client.ValidateEnvironmentChangeset(ctx, environmentID, request)
		}
	case "apply":
		params := midnightctl.ApplyEnvironmentChangesetParams{IdempotencyKey: key, IfMatch: validator}
		call = func() (*http.Response, error) {
			return client.client.ApplyEnvironmentChangeset(ctx, environmentID, &params, request)
		}
	case "apply-and-deploy":
		params := midnightctl.ApplyAndDeployEnvironmentChangesetParams{IdempotencyKey: key, IfMatch: validator}
		call = func() (*http.Response, error) {
			return client.client.ApplyAndDeployEnvironmentChangeset(ctx, environmentID, &params, request)
		}
	case "discard":
		params := midnightctl.DiscardEnvironmentChangesetParams{IdempotencyKey: key, IfMatch: validator}
		call = func() (*http.Response, error) {
			return client.client.DiscardEnvironmentChangeset(ctx, environmentID, &params, request)
		}
	}
	if command != "get" {
		method = http.MethodPost
		path += "/" + command
	}
	var applied midnightctl.EnvironmentApplyAndDeployResponse
	var out any
	if command == "apply-and-deploy" {
		out = &applied
	}
	responseBody, err := executeGeneratedCLIRead(call, method, path, out)
	if err != nil {
		return err
	}
	if command == "apply-and-deploy" {
		if applied.OperationGroupId == "" || applied.OperationGroupId != applied.OperationGroup.Id || applied.OperationGroup.EnvironmentId != environmentID {
			return fmt.Errorf("invalid apply-and-deploy response: operation group identity does not match the requested environment")
		}
		if applied.AppliedRevision != applied.OperationGroup.ConfigurationRevision {
			return fmt.Errorf("invalid apply-and-deploy response: inconsistent configuration revision")
		}
		return writeOperationGroupOutput(stdout, responseBody, applied.OperationGroup, cfg.JSON)
	}
	// Existing changeset commands retain their raw JSON default for scripts.
	// Explicit machine formats use the same output conventions as other reads.
	if selection := cliOutputSelectionFor(stdout, cfg.JSON); selection.format != "table" {
		var view struct {
			Changeset struct {
				ID string `json:"id"`
			} `json:"changeset"`
		}
		if selection.format == "name" {
			if err := json.Unmarshal(responseBody, &view); err != nil {
				return &cliResponseDecodeFailure{Err: err}
			}
		}
		return writeChangesetMachineOutput(stdout, responseBody, view.Changeset.ID, cfg.JSON)
	}
	if _, err := stdout.Write(responseBody); err != nil {
		return err
	}
	if len(responseBody) == 0 || responseBody[len(responseBody)-1] != '\n' {
		_, err = fmt.Fprintln(stdout)
	}
	return err
}
