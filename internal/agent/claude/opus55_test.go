package claude

import (
	"context"
	"strings"
	"testing"

	"github.com/midnight/midnight/internal/agent"
	"github.com/midnight/midnight/internal/agent/conversation"
	"github.com/midnight/midnight/internal/agent/diagnosis"
)

// Four constants name the default model; a conversation started by one
// surface and continued by another must not quietly change model.
func TestDefaultModelIsOpus55Everywhere(t *testing.T) {
	for name, got := range map[string]string{
		"claude.DefaultChatModel":      string(DefaultChatModel),
		"claude.DefaultDiagnosisModel": string(DefaultDiagnosisModel),
		"conversation.DefaultModel":    conversation.DefaultModel,
		"diagnosis.DefaultModel":       diagnosis.DefaultModel,
	} {
		if got != "claude-opus-5-5" {
			t.Errorf("%s = %q, want claude-opus-5-5", name, got)
		}
	}
}

func requestEffort(t *testing.T, req map[string]any) any {
	t.Helper()
	oc, ok := req["output_config"].(map[string]any)
	if !ok {
		t.Fatalf("request carried no output_config: %v", req["output_config"])
	}
	return oc["effort"]
}

// With nothing configured, the default model runs adaptive thinking at
// effort medium: Opus 5.5's medium matches Opus 5's high, and carrying
// high over would make every turn slower and dearer.
func TestDefaultModelRunsAdaptiveAtMediumEffort(t *testing.T) {
	t.Setenv(EnvChatModel, "")
	t.Setenv(EnvEffort, "")
	t.Setenv(EnvThinking, "")
	tp := &fakeTransport{Responses: [][]byte{streamTextResponse("m1", "ok")}}
	c := newTestCaller(t, tp)

	out := make(chan agent.StreamEvent, 16)
	if err := c.Stream(context.Background(), agent.CallRequest{
		Conversation: []agent.Message{agent.TextMessage(agent.RoleUser, "hi")},
		Env:          defaultEnv(),
	}, out); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	drain(out)

	req := tp.Requests[0]
	if req["model"] != "claude-opus-5-5" {
		t.Errorf("model = %v, want claude-opus-5-5", req["model"])
	}
	if th, _ := req["thinking"].(map[string]any); th == nil || th["type"] != "adaptive" {
		t.Errorf("thinking = %v, want adaptive", req["thinking"])
	}
	if got := requestEffort(t, req); got != "medium" {
		t.Errorf("effort = %v, want medium", got)
	}
}

// An operator's MIDNIGHT_AGENT_EFFORT still wins over the per-model default.
func TestConfiguredEffortOverridesOpus55Default(t *testing.T) {
	t.Setenv(EnvEffort, "high")
	tp := &fakeTransport{Responses: [][]byte{textResponse("m1", "ok")}}
	c := newTestCaller(t, tp)

	if _, err := c.Send(context.Background(), agent.CallRequest{
		Conversation: []agent.Message{agent.TextMessage(agent.RoleUser, "hi")},
		Model:        "claude-opus-5-5",
		Env:          defaultEnv(),
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got := requestEffort(t, tp.Requests[0]); got != "high" {
		t.Errorf("effort = %v, want the configured high", got)
	}
}

func refusalResponse(id string) []byte {
	return mustJSONBytes(map[string]any{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"model":         "claude-opus-5-5",
		"content":       []any{},
		"stop_reason":   "refusal",
		"stop_sequence": nil,
		"container":     nil,
		"stop_details":  map[string]any{"type": "refusal", "category": "cyber", "explanation": nil},
		"usage": map[string]any{
			"input_tokens":                100,
			"output_tokens":               0,
			"cache_creation_input_tokens": 0,
			"cache_read_input_tokens":     0,
		},
	})
}

// A classifier refusal is an HTTP 200 with no content. The caller must say
// so rather than return an empty reply.
func TestSendReportsRefusal(t *testing.T) {
	tp := &fakeTransport{Responses: [][]byte{refusalResponse("m1")}}
	c := newTestCaller(t, tp)

	res, err := c.Send(context.Background(), agent.CallRequest{
		Conversation: []agent.Message{agent.TextMessage(agent.RoleUser, "hi")},
		Model:        "claude-opus-5-5",
		Env:          defaultEnv(),
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.StopReason != "refusal" {
		t.Errorf("StopReason = %q, want refusal", res.StopReason)
	}
	if !strings.Contains(res.FinalText, "declined") || !strings.Contains(res.FinalText, "cyber") {
		t.Errorf("FinalText = %q, want a refusal notice naming the category", res.FinalText)
	}
	if n := len(res.Messages); n != 1 || len(res.Messages[0].Content) != 1 || res.Messages[0].Content[0].Text != res.FinalText {
		t.Errorf("Messages = %+v, want one assistant turn holding the notice", res.Messages)
	}
}

func streamRefusal(id string, partial ...string) []byte {
	var b strings.Builder
	b.WriteString(streamStartFrames(id))
	if len(partial) > 0 {
		b.WriteString(sseFrame("content_block_start", map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "text", "text": ""},
		}))
		for _, chunk := range partial {
			b.WriteString(sseFrame("content_block_delta", map[string]any{
				"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": chunk},
			}))
		}
		b.WriteString(sseFrame("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}))
	}
	b.WriteString(sseFrame("message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   "refusal",
			"stop_sequence": nil,
			"stop_details":  map[string]any{"type": "refusal", "category": "bio", "explanation": nil},
		},
		"usage": map[string]any{"output_tokens": 3},
	}))
	b.WriteString(sseFrame("message_stop", map[string]any{"type": "message_stop"}))
	return []byte(b.String())
}

func streamedText(t *testing.T, c agent.Caller, model string) (string, string) {
	t.Helper()
	out := make(chan agent.StreamEvent, 32)
	errc := make(chan error, 1)
	go func() {
		errc <- c.Stream(context.Background(), agent.CallRequest{
			Conversation: []agent.Message{agent.TextMessage(agent.RoleUser, "hi")},
			Model:        model,
			Env:          defaultEnv(),
		}, out)
	}()
	var text strings.Builder
	var stop string
	for ev := range out {
		switch ev.Kind {
		case agent.EventTextDelta:
			text.WriteString(ev.Delta)
		case agent.EventDone:
			stop = ev.StopReason
		}
	}
	if err := <-errc; err != nil {
		t.Fatalf("Stream: %v", err)
	}
	return text.String(), stop
}

// The streamed transcript is what the chat stores, so the notice has to
// arrive as text, with the category the SDK's accumulator would drop.
func TestStreamReportsRefusal(t *testing.T) {
	tp := &fakeTransport{Responses: [][]byte{streamRefusal("m1")}}
	text, stop := streamedText(t, newTestCaller(t, tp), "claude-opus-5-5")
	if stop != "refusal" {
		t.Errorf("stop reason = %q, want refusal", stop)
	}
	if !strings.HasPrefix(text, "Claude declined") || !strings.Contains(text, "bio") {
		t.Errorf("streamed text = %q, want the refusal notice naming the category", text)
	}
}

func TestStreamRefusalAfterPartialTextKeepsThemApart(t *testing.T) {
	tp := &fakeTransport{Responses: [][]byte{streamRefusal("m1", "Here is ")}}
	text, _ := streamedText(t, newTestCaller(t, tp), "claude-opus-5-5")
	if !strings.HasPrefix(text, "Here is \n\nClaude declined") {
		t.Errorf("streamed text = %q, want the partial text, a blank line, then the notice", text)
	}
}
