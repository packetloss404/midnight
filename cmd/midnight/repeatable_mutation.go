// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// repeatableMutation is a mutation that users may send again on purpose after
// the state changed, for example to create a service they deleted. A key
// derived from the request alone would make the server answer with its first
// result for 24 hours.
type repeatableMutation[T any] struct {
	Command     string // as the user typed it, for messages
	ExplicitKey string
	Operation   string
	Method      string
	Path        string
	Body        any
	// Query qualifies a request that the server has not seen yet. It is not
	// part of the intent, so a retry with another query keeps its key.
	Query string
	// StillHolds reports whether the server's state still matches the result.
	// It is consulted only for a retained key, where the result may be the
	// stored answer to a request from before the state changed again.
	StillHolds func(result T) (bool, error)
	// Repick chooses the path and the query again before a new request replaces
	// a retained one: because the earlier result no longer holds, or because
	// the server never got that request and refuses it now with 412. Nil sends
	// the same request with a new key and reports a 412.
	Repick func() (path, query string, err error)
	// Settled is called once the outcome of the request is known.
	Settled func()
	// Describe replaces the message of a failure that must not be printed as
	// it is. Nil prints the failure itself.
	Describe func(err error) string
}

// describedFailure prints a message of its own and keeps the cause, which
// decides whether the outcome of the request is known.
type describedFailure struct {
	message string
	cause   error
}

func (e *describedFailure) Error() string { return e.message }
func (e *describedFailure) Unwrap() error { return e.cause }

// sendRepeatableMutation sends the mutation as a pending attempt and reports
// failures. A nonzero code is the command's exit code.
func sendRepeatableMutation[T any](
	client *cliAPIClient,
	mutation repeatableMutation[T],
	stderr io.Writer,
) (T, []byte, int) {
	for resent := false; ; resent = true {
		var result T
		attempt, err := beginPendingMutationAttempt(
			mutation.ExplicitKey, client.token, mutation.Operation, mutation.Method, mutation.Path, mutation.Body,
		)
		if err != nil {
			fmt.Fprintf(stderr, "midnight %s: prepare retry-safe request: %s\n", mutation.Command, err)
			return result, nil, cliUsageExitCode
		}
		var out any
		if mutation.Method != http.MethodDelete { // Deletes answer without a document.
			out = &result
		}
		raw, requestErr := client.doJSON(mutation.Method, mutation.Path+mutation.Query, mutation.Body, attempt.Key, out)
		finishErr := attempt.Finish(requestErr)
		if mutation.Settled != nil && !mutationOutcomeUncertain(requestErr) {
			mutation.Settled()
		}
		outdated := false
		if attempt.resumed && !resent {
			if requestErr != nil {
				_, refused := versionRefusal(requestErr)
				outdated = refused && mutation.Repick != nil
			} else if mutation.StillHolds != nil {
				holds, err := mutation.StillHolds(result)
				if err != nil {
					fmt.Fprintf(stderr, "midnight %s: could not check whether the earlier result still applies: %s\n", mutation.Command, err)
				}
				outdated = err == nil && !holds
			}
		}
		if outdated && finishErr == nil { // The key is cleared, so this sends a new request.
			if mutation.Repick != nil {
				if mutation.Path, mutation.Query, err = mutation.Repick(); err != nil {
					fmt.Fprintf(stderr, "midnight %s: %s\n", mutation.Command, err)
					return result, raw, 1
				}
			}
			continue
		}
		if requestErr != nil {
			if mutation.Describe != nil {
				requestErr = &describedFailure{message: mutation.Describe(requestErr), cause: requestErr}
			}
			writeMutationFailure(stderr, mutation.Command, requestErr, attempt.Key)
		}
		warnUnclearedAttempt(stderr, mutation.Command, finishErr)
		if outdated && requestErr == nil {
			fmt.Fprintf(stderr, "midnight %s: this is the answer to an earlier request and no longer applies; nothing was changed\n", mutation.Command)
		}
		if requestErr != nil || outdated {
			return result, raw, 1
		}
		return result, raw, 0
	}
}

// listContainsID reports whether the collection at path has a resource with
// the id. Collections leave out deleted resources.
func (c *cliAPIClient) listContainsID(path, id string) (bool, error) {
	var rows []struct {
		ID string `json:"id"`
	}
	if _, err := c.doJSON(http.MethodGet, path, nil, "", &rows); err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func cliNotFound(err error) bool {
	var failure *cliAPIStatusFailure
	return errors.As(err, &failure) && strings.HasPrefix(failure.Status, "404")
}
