// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// deploymentAction is one redeploy, rollback, restart, stop or remove of a
// deployment.
type deploymentAction struct {
	apiBase, token           string
	serviceID, environmentID string
	target, action           string
}

type deploymentActionResult struct {
	Operation  cliOperationDetail `json:"operation"`
	Deployment struct {
		ID string `json:"id"`
	} `json:"deployment"`
}

func deploymentActionPath(serviceID, deploymentID, action string) string {
	return "/api/v1alpha/services/" + url.PathEscape(strings.TrimSpace(serviceID)) +
		"/deployments/" + url.PathEscape(strings.TrimSpace(deploymentID)) +
		"/actions/" + url.PathEscape(strings.TrimSpace(action))
}

// send posts the action, prints the accepted operation and returns the
// command's exit code. It reports failures itself.
func (a deploymentAction) send(explicitKey string, stdout, stderr io.Writer) int {
	operation := a.action
	switch a.action {
	case "restart", "stop", "remove":
		operation = "runtime-" + a.action
	}
	_, raw, code := sendRepeatableMutation(a.client(), repeatableMutation[deploymentActionResult]{
		Command: a.action, ExplicitKey: explicitKey, Operation: operation,
		Method: http.MethodPost, Path: deploymentActionPath(a.serviceID, a.target, a.action),
		StillHolds: a.stillHolds,
	}, stderr)
	if code != 0 {
		return code
	}
	renderCLIOperationResponse(stdout, raw)
	return 0
}

func (a deploymentAction) client() *cliAPIClient {
	return &cliAPIClient{baseURL: strings.TrimRight(a.apiBase, "/"), token: strings.TrimSpace(a.token), client: authHTTPClient}
}

// stillHolds reports whether an earlier, unconfirmed action is still under way
// or describes the current state.
func (a deploymentAction) stillHolds(result deploymentActionResult) (bool, error) {
	if result.Operation.ID == "" {
		return false, errors.New("the server's answer names no operation")
	}
	var operation cliOperationDetail
	if _, err := a.client().doJSON(
		http.MethodGet, "/api/v1alpha/operations/"+url.PathEscape(result.Operation.ID), nil, "", &operation,
	); err != nil {
		return false, err
	}
	switch strings.ToUpper(operation.State) {
	case "SUCCEEDED":
	case "FAILED", "CANCELED":
		return false, nil
	default:
		return true, nil
	}
	deployments, err := listServiceDeployments(a.apiBase, a.token, a.serviceID, a.environmentID)
	if err != nil {
		return false, err
	}
	switch a.action {
	case "redeploy", "rollback":
		return isCurrentDeployment(deployments, result.Deployment.ID), nil
	}
	want := map[string]string{"stop": "stopped", "restart": "running", "remove": "removed"}[a.action]
	for _, deployment := range deployments {
		if deployment.canonicalID() == a.target {
			return deployment.RuntimeState == want, nil
		}
	}
	return false, nil
}

// isCurrentDeployment reports whether the deployment is the newest one and was
// neither stopped nor removed. The server lists the newest first.
func isCurrentDeployment(deployments []cliDeployment, deploymentID string) bool {
	return len(deployments) > 0 && deployments[0].canonicalID() == deploymentID &&
		deployments[0].RuntimeState != "stopped" && deployments[0].RuntimeState != "removed"
}
