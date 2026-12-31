// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"errors"
	"fmt"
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
	// pick chooses the target of a redeploy or rollback when the user named
	// none. Nil uses target.
	pick func(apiBase, token, serviceID, environmentID string) (deploymentChoice, error)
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
	mutation := repeatableMutation[deploymentActionResult]{
		Command: a.action, ExplicitKey: explicitKey, Operation: a.operation(),
		Method: http.MethodPost, Path: deploymentActionPath(a.serviceID, a.target, a.action),
		StillHolds: a.stillHolds,
	}
	if a.pick != nil {
		repick := func() (path, query string, err error) {
			choice, err := a.pick(a.apiBase, a.token, a.serviceID, a.environmentID)
			if err != nil {
				return "", "", err
			}
			if err := a.keepChoice(explicitKey, choice); err != nil {
				return "", "", err
			}
			return a.choicePath(choice), choice.query(), nil
		}
		var err error
		if choice, kept := a.keptChoice(explicitKey); kept {
			mutation.Path, mutation.Query = a.choicePath(choice), choice.query()
		} else if mutation.Path, mutation.Query, err = repick(); err != nil {
			fmt.Fprintf(stderr, "midnight %s: %s\n", a.action, err)
			return 1
		}
		mutation.Repick = repick
		mutation.Settled = func() { a.forgetChoice(explicitKey) }
		mutation.Describe = describeChangedChoice
	}
	_, raw, code := sendRepeatableMutation(a.client(), mutation, stderr)
	if code != 0 {
		return code
	}
	renderCLIOperationResponse(stdout, raw)
	return 0
}

// operation names the action in the key and the journal record.
func (a deploymentAction) operation() string {
	switch a.action {
	case "restart", "stop", "remove":
		return "runtime-" + a.action
	}
	return a.action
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
