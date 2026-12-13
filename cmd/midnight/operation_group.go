// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/midnight/midnight/pkg/midnightctl"
)

type operationGroupFlags struct {
	environmentID *string
	groupID       *string
}

func defineOperationGroupFlags(fs *flag.FlagSet) operationGroupFlags {
	return operationGroupFlags{
		environmentID: cliEnvironmentIDFlag(fs, "environment that owns the operation group"),
		groupID:       fs.String("group-id", "", "operation group returned by changeset apply-and-deploy"),
	}
}

func runOperationGroup(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "get" && args[0] != "status") {
		fmt.Fprintln(stderr, "usage: midnight operation-group get --environment-id <id> --group-id <id>")
		return cliUsageExitCode
	}
	fs, cfg := newAPIFlagSet("midnight operation-group get", stderr)
	f := defineOperationGroupFlags(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return cliUsageExitCode
	}
	environmentID, groupID := strings.TrimSpace(*f.environmentID), strings.TrimSpace(*f.groupID)
	if fs.NArg() != 0 || environmentID == "" || groupID == "" {
		fmt.Fprintln(stderr, "midnight operation-group get requires --environment-id and --group-id, with no positional arguments")
		return cliUsageExitCode
	}
	client, err := newHumanChangesetClient(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "midnight operation-group get: %s\n", err)
		return cliUsageExitCode
	}
	ctx, cancel := cliOutputContext(stdout)
	defer cancel()
	path := "/api/v1alpha/environments/" + url.PathEscape(environmentID) + "/operation-groups/" + url.PathEscape(groupID)
	var group midnightctl.EnvironmentOperationGroup
	raw, err := executeGeneratedCLIRead(func() (*http.Response, error) {
		return client.client.GetEnvironmentOperationGroup(ctx, environmentID, groupID)
	}, http.MethodGet, path, &group)
	if err == nil && (group.Id != groupID || group.EnvironmentId != environmentID) {
		err = fmt.Errorf("operation group identity does not match the requested group and environment")
	}
	if err == nil {
		err = writeOperationGroupOutput(stdout, raw, group, cfg.JSON)
	}
	if err != nil {
		fmt.Fprintf(stderr, "midnight operation-group get: %s\n", err)
		return 1
	}
	return 0
}

// Machine output retains the complete server document, including fields newer
// than this CLI. Human output presents the durable group and each service's
// current state; accepting intake is never reported as completed deployment.
func writeOperationGroupOutput(stdout io.Writer, raw []byte, group midnightctl.EnvironmentOperationGroup, legacyJSON bool) error {
	if group.State == "" || group.ConfigurationRevision < 1 || group.Items == nil {
		return fmt.Errorf("incomplete operation group response")
	}
	if cliOutputSelectionFor(stdout, legacyJSON).format != "table" {
		return writeChangesetMachineOutput(stdout, raw, group.Id, legacyJSON)
	}
	var output bytes.Buffer
	w := tabwriter.NewWriter(&output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "GROUP\tENVIRONMENT\tCONFIG REVISION\tSTATE")
	fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", operationGroupText(group.Id), operationGroupText(group.EnvironmentId), group.ConfigurationRevision, operationGroupText(string(group.State)))
	fmt.Fprintln(w, "\nSERVICE\tACTION\tINTAKE\tOPERATION\tDEPLOYMENT\tFAILURE")
	items := append([]midnightctl.EnvironmentOperationGroupItem(nil), group.Items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].ServiceId < items[j].ServiceId })
	for _, item := range items {
		operation, deployment := generatedString(item.OperationId), generatedString(item.DeploymentId)
		if item.OperationState != nil {
			operation += " " + string(*item.OperationState)
		}
		if item.DeploymentState != nil {
			deployment += " " + string(*item.DeploymentState)
		}
		failure := strings.TrimSpace(generatedString(item.FailureCode) + " " + generatedString(item.FailureReason))
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", operationGroupText(item.ServiceId), operationGroupText(string(item.DeploymentAction)), operationGroupText(string(item.IntakeState)), operationGroupText(operation), operationGroupText(deployment), operationGroupText(failure))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, err := stdout.Write(output.Bytes())
	return err
}

// An operation group's items are part of one document, not a paginated list.
func writeChangesetMachineOutput(stdout io.Writer, raw []byte, primary string, legacyJSON bool) error {
	var output bytes.Buffer
	switch cliOutputSelectionFor(stdout, legacyJSON).format {
	case "name":
		if primary != "" {
			if strings.IndexFunc(primary, unicode.IsControl) >= 0 {
				return fmt.Errorf("invalid control character in response identifier")
			}
			fmt.Fprintln(&output, primary)
		}
	case "jsonl":
		if err := json.Compact(&output, raw); err != nil {
			return fmt.Errorf("format JSON response: %w", err)
		}
		output.WriteByte('\n')
	default:
		if err := json.Indent(&output, bytes.TrimSpace(raw), "", "  "); err != nil {
			return fmt.Errorf("format JSON response: %w", err)
		}
		output.WriteByte('\n')
	}
	_, err := stdout.Write(output.Bytes())
	return err
}

func operationGroupText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, stripCLIANSI(value))
	return strings.Join(strings.Fields(value), " ")
}
