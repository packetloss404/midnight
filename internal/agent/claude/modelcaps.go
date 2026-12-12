// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package claude

import (
	"strings"

	"github.com/midnight/midnight/internal/agent"
)

// This file encodes the per-model request-surface differences that would
// otherwise show up as opaque 400s in production. The Anthropic API has
// moved twice on these knobs:
//
//   - `thinking: {type: "enabled", budget_tokens: N}` was replaced by
//     `{type: "adaptive"}` on the 4.6+ family, and budget_tokens is now
//     rejected outright on Opus 4.7 and later.
//   - `output_config.effort` arrived on the 4.6 family, and `xhigh` was
//     added one generation later (Opus 4.7).
//
// Midnight lets an operator point the agent at any model via
// MIDNIGHT_AGENT_CHAT_MODEL, so the client has to degrade a request to
// what the target model actually accepts rather than failing the call.

// supportsAdaptiveThinking reports whether model accepts
// `thinking: {type: "adaptive"}`. Models that do not (Haiku 4.5, the 4.5
// generation and older) still support the deprecated budget_tokens form,
// which Midnight deliberately does not emit — on those models the agent
// simply runs without extended thinking.
func supportsAdaptiveThinking(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "claude-fable-5"),
		strings.HasPrefix(m, "claude-mythos-5"),
		strings.HasPrefix(m, "claude-opus-5"),
		strings.HasPrefix(m, "claude-opus-4-8"),
		strings.HasPrefix(m, "claude-opus-4-7"),
		strings.HasPrefix(m, "claude-opus-4-6"),
		strings.HasPrefix(m, "claude-sonnet-5"),
		strings.HasPrefix(m, "claude-sonnet-4-6"),
		strings.HasPrefix(m, "claude-haiku-5"):
		return true
	default:
		return false
	}
}

// supportsEffort reports whether model accepts `output_config.effort`.
func supportsEffort(model string) bool {
	// The effort knob shipped alongside adaptive thinking, on the same
	// model set.
	return supportsAdaptiveThinking(model)
}

// supportsXHighEffort reports whether model accepts the `xhigh` level,
// which was introduced one generation after `effort` itself. On models
// that predate it the caller clamps to `high`.
func supportsXHighEffort(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if strings.HasPrefix(m, "claude-opus-4-6") || strings.HasPrefix(m, "claude-sonnet-4-6") {
		return false
	}
	return supportsEffort(model)
}

// thinkingOffStyle is how a model lets a caller turn extended thinking
// off. The answer has changed with nearly every generation since Opus 5,
// and getting it wrong is a 400 on every call.
type thinkingOffStyle int

const (
	// offDisabled: `{type: "disabled"}` is accepted at any effort.
	offDisabled thinkingOffStyle = iota
	// offDisabledUpToHigh: `{type: "disabled"}` is accepted only at
	// effort `high` or below (Opus 5, Haiku 5.5).
	offDisabledUpToHigh
	// offBetweenTools: `disabled` is a 400; `{type: "between_tools"}` is
	// the off switch, also only at effort `high` or below (Sonnet 5.5).
	offBetweenTools
	// offUnsupported: thinking cannot be turned off at all (Fable,
	// Mythos, Opus 5.5). Omit `thinking` and lower effort instead.
	offUnsupported
)

func thinkingOffStyleFor(model string) thinkingOffStyle {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "claude-fable-5"), strings.HasPrefix(m, "claude-mythos-5"):
		return offUnsupported
	case isSnapshotOf(m, "claude-opus-5"):
		return offDisabledUpToHigh
	case isSnapshotOf(m, "claude-sonnet-5"):
		return offDisabled
	case strings.HasPrefix(m, "claude-sonnet-5-5"):
		return offBetweenTools
	case strings.HasPrefix(m, "claude-haiku-5-5"):
		return offDisabledUpToHigh
	case strings.HasPrefix(m, "claude-opus-5-"),
		strings.HasPrefix(m, "claude-sonnet-5-"),
		strings.HasPrefix(m, "claude-haiku-5-"):
		// Opus 5.5 and any later 5.x point release: assume the newest
		// known surface, where an explicit off switch is rejected.
		return offUnsupported
	default:
		return offDisabled
	}
}

// defaultEffortFor is the effort sent when neither the request, the caller
// options nor MIDNIGHT_AGENT_EFFORT picked one.
//
// Opus 5.5 recalibrated the levels: its `medium` matches or beats Opus 5 at
// `high` on coding and analysis work, and at any given level it thinks more
// than Opus 5 did. Carrying `high` over would make every turn slower and
// dearer for no measured gain, so it gets `medium` (also the API's own
// default for it, sent explicitly so the request says what it runs at).
// Every other model keeps [DefaultEffort].
func defaultEffortFor(model string) agent.Effort {
	m := strings.ToLower(strings.TrimSpace(model))
	if isSnapshotOf(m, "claude-opus-5-5") {
		return agent.EffortMedium
	}
	return DefaultEffort
}

// isSnapshotOf reports whether m is base itself or base with a dated or
// versioned snapshot suffix ("claude-opus-5-20260101"), as opposed to a
// later point release that merely shares the prefix ("claude-opus-5-5").
func isSnapshotOf(m, base string) bool {
	if m == base {
		return true
	}
	rest, ok := strings.CutPrefix(m, base+"-")
	return ok && (strings.HasPrefix(rest, "20") || strings.HasPrefix(rest, "v"))
}

// maxOutputTokens is the per-model output ceiling. Requests above it are
// clamped rather than rejected.
func maxOutputTokens(model string) int {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "claude-haiku-4-5"):
		return 64_000
	case supportsAdaptiveThinking(m):
		return 128_000
	default:
		// Conservative floor for models this table does not know about.
		return 64_000
	}
}
