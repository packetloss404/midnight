// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// deploymentChoice is the deployment that the CLI picked for a redeploy or a
// rollback because the user named none.
//
// Once the request took effect, the same command would pick another deployment:
// a rollback would go back to the version it just replaced. The choice is
// therefore kept until the outcome of the request is known, and a repeat uses
// it again. The first request may also never have arrived. So that a repeat
// does not bring back an old release then, the server refuses a request it has
// not seen if another deployment became active since the choice was made.
type deploymentChoice struct {
	Target string `json:"target"`
	Active string `json:"active"` // when the target was picked
}

func (c deploymentChoice) query() string {
	return "?" + url.Values{"expected_active_deployment_id": {c.Active}}.Encode()
}

func (a deploymentAction) choicePath(choice deploymentChoice) string {
	return deploymentActionPath(a.serviceID, choice.Target, a.action)
}

// choiceRecordPath is the file of the choice for this command. A key that the
// user passed has a choice of its own.
func (a deploymentAction) choiceRecordPath(explicitKey string) (string, error) {
	return pendingMutationRecordPath(
		a.token, a.action+"-choice", http.MethodPost, deploymentActionPath(a.serviceID, "", a.action),
		map[string]string{"environment_id": a.environmentID, "key": explicitKey},
	)
}

// keptChoice returns the choice of an earlier run whose outcome is unknown.
func (a deploymentAction) keptChoice(explicitKey string) (deploymentChoice, bool) {
	if explicitKey != "" {
		if choice, err := a.readChoice(explicitKey); err == nil {
			return choice, true
		}
	}
	// Without a key from the user the choice only counts as long as the key of
	// that run is kept. The key may also be passed, as the CLI suggests.
	choice, err := a.readChoice("")
	if err != nil {
		return deploymentChoice{}, false
	}
	recordPath, err := pendingMutationRecordPath(a.token, a.operation(), http.MethodPost, a.choicePath(choice), nil)
	if err != nil {
		return deploymentChoice{}, false
	}
	key, err := readPendingMutationKey(recordPath)
	return choice, err == nil && (explicitKey == "" || explicitKey == key)
}

func (a deploymentAction) readChoice(explicitKey string) (deploymentChoice, error) {
	var choice deploymentChoice
	path, err := a.choiceRecordPath(explicitKey)
	if err != nil {
		return choice, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return choice, err
	}
	if err := json.Unmarshal(data, &choice); err != nil {
		return choice, err
	}
	if choice.Target == "" || choice.Active == "" {
		return choice, fmt.Errorf("journal record %s is incomplete", path)
	}
	return choice, nil
}

// keepChoice records the choice before the request is sent. With a key from the
// user the journal is optional.
func (a deploymentAction) keepChoice(explicitKey string, choice deploymentChoice) error {
	err := a.writeChoice(explicitKey, choice)
	if err != nil && explicitKey == "" {
		return fmt.Errorf("prepare retry-safe request: %w", err)
	}
	return nil
}

func (a deploymentAction) writeChoice(explicitKey string, choice deploymentChoice) error {
	path, err := a.choiceRecordPath(explicitKey)
	if err != nil {
		return err
	}
	data, err := json.Marshal(choice)
	if err != nil {
		return err
	}
	if err := makeMutationJournalDir(filepath.Dir(path)); err != nil {
		return err
	}
	// The key is recorded after this, so an incomplete file is never used.
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return journalUnavailable(err)
	}
	return nil
}

// forgetChoice removes the choice of a request whose outcome is known.
func (a deploymentAction) forgetChoice(explicitKey string) {
	if explicitKey != "" {
		a.removeChoice(explicitKey)
	}
	// The key was the kept one, or this is a run without a key.
	if _, kept := a.keptChoice(""); !kept {
		a.removeChoice("")
	}
}

func (a deploymentAction) removeChoice(explicitKey string) {
	// A choice that stays behind is ignored, because its key is gone.
	if path, err := a.choiceRecordPath(explicitKey); err == nil {
		_ = os.Remove(path)
	}
}

// describeChangedChoice explains why the server refused a picked deployment.
func describeChangedChoice(err error) string {
	if _, refused := versionRefusal(err); refused {
		return "another deployment became active in the meantime, so nothing was started; check `midnight status`, then run the command again"
	}
	return strings.TrimSpace(err.Error())
}
