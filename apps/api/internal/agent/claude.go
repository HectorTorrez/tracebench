package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"tracebench/internal/project"
)

// Claude is a real LLM behind the Model interface.
type Claude struct {
	client anthropic.Client
	model  string
}

// prices are USD per million input and output tokens at Anthropic's first-party rates.
var prices = map[string][2]float64{
	"claude-fable-5-2":  {8, 40},
	"claude-opus-5-6":   {4, 20},
	"claude-opus-5-5":   {4, 20},
	"claude-opus-5":     {5, 25},
	"claude-opus-4-8":   {5, 25},
	"claude-sonnet-5-6": {2, 10},
	"claude-sonnet-5-5": {2, 10},
	"claude-sonnet-5":   {2, 10},
	"claude-haiku-5-5":  {0.1, 0.5}, // up to 100,000 tokens in the prompt
}

// claudeCost returns what one attempt costs, and whether the model's price is known.
func claudeCost(model string, in, out int64) (float64, bool) {
	p, ok := prices[model]
	if model == "claude-haiku-5-5" && in > 100_000 {
		p = [2]float64{0.5, 2.5}
	}
	return (float64(in)*p[0] + float64(out)*p[1]) / 1e6, ok
}

// NewClaude reads credentials from the environment, as the Anthropic SDK does. It
// looks the model up first, which is free, so a bad key or model ID fails at startup.
func NewClaude(ctx context.Context, model string, opts ...option.RequestOption) (*Claude, error) {
	if _, ok := prices[model]; !ok {
		return nil, fmt.Errorf("there is no such model: %q", model)
	}
	c := newClaude(model, opts...)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := c.client.Models.Get(ctx, model, anthropic.ModelGetParams{}); err != nil {
		return nil, fmt.Errorf("can't use %s: %w", model, modelError(err))
	}
	return c, nil
}

func newClaude(model string, opts ...option.RequestOption) *Claude {
	// Eight cases start at once, so allow a few more retries than the default of two.
	return &Claude{anthropic.NewClient(append([]option.RequestOption{option.WithMaxRetries(4)}, opts...)...), model}
}

// withKey uses only the given key, never credentials from the server's environment.
func withKey(key string) []option.RequestOption {
	return []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(key)}
}

// CheckKey reports whether a person's API key can use a model. It is free.
func CheckKey(ctx context.Context, model, key string) error {
	_, err := NewClaude(ctx, model, withKey(key)...)
	return err
}

// ClaudeWithKey uses a key that CheckKey accepted before.
func ClaudeWithKey(model, key string) *Claude { return newClaude(model, withKey(key)...) }

// ClaudeModels lists the models that can be chosen.
func ClaudeModels() []string { return slices.Sorted(maps.Keys(prices)) }

func (c *Claude) Name() string    { return c.model }
func (c *Claude) Simulated() bool { return false }

func (c *Claude) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	params := anthropic.BetaMessageNewParams{
		Model:        c.model,
		MaxTokens:    16000,
		System:       []anthropic.BetaTextBlockParam{{Text: msgs[0].Content}},
		Messages:     claudeMessages(msgs[1:]),
		Tools:        claudeTools(setup.Tools),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
		// The summary is what the replay shows as the thought behind each decision.
		Thinking: anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{
			Display: anthropic.BetaThinkingConfigAdaptiveDisplaySummarized,
		}},
		// If a safety classifier declines, another model may answer. Turn.Model says which did.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	}
	if len(setup.Tools) > 0 {
		// A Decision holds one call, so every step of a run can be replayed and forked.
		params.ToolChoice = anthropic.BetaToolChoiceUnionParam{OfAuto: &anthropic.BetaToolChoiceAutoParam{
			DisableParallelToolUse: anthropic.Bool(true),
		}}
	}
	start := time.Now()
	resp, err := c.client.Beta.Messages.New(ctx, params)
	if err != nil {
		return Turn{}, modelError(err)
	}

	t := Turn{Model: string(resp.Model), LatencyMs: float64(time.Since(start).Microseconds()) / 1000}
	t.addUsage(resp)

	var thought, text []string
	for _, block := range resp.Content {
		switch b := block.AsAny().(type) {
		case anthropic.BetaThinkingBlock:
			if b.Thinking != "" {
				thought = append(thought, b.Thinking)
			}
		case anthropic.BetaTextBlock:
			text = append(text, b.Text)
		case anthropic.BetaToolUseBlock:
			if resp.StopReason != anthropic.BetaStopReasonToolUse {
				continue // the call may be cut off
			}
			if t.Call != nil {
				return t, CaseError{severalCalls}
			}
			t.Call = &Call{Name: b.Name}
			if err := decode(b.JSON.Input.Raw(), &t.Call.Args); err != nil {
				return t, CaseError{"the model sent invalid arguments for " + b.Name}
			}
		}
	}

	switch resp.StopReason {
	case anthropic.BetaStopReasonToolUse:
		if t.Call == nil {
			return t, CaseError{"the model stopped for a tool without calling one"}
		}
		t.Text = strings.TrimSpace(strings.Join(text, ""))
		if t.Text != "" {
			thought = append(thought, t.Text)
		}
	case anthropic.BetaStopReasonEndTurn:
		t.Reply = strings.TrimSpace(strings.Join(text, ""))
	case anthropic.BetaStopReasonRefusal:
		t.Stopped = declined
		thought = append(thought, "The model declined to answer.")
	default:
		// Out of tokens or context, or a call that never matched its schema.
		t.Thought = strings.Join(append(thought, text...), "\n\n")
		return t, CaseError{fmt.Sprintf("the model stopped early (%s)", resp.StopReason)}
	}
	t.Thought = strings.Join(thought, "\n\n")
	t.native = resp.ToParam()
	return t, nil
}

// addUsage adds up every attempt. When a model declines and another answers, the
// response's own usage only covers the one that answered.
// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback/server-side-fallback/pricing
func (t *Turn) addUsage(resp *anthropic.BetaMessage) {
	add := func(model string, in, out int64) {
		cost, known := claudeCost(model, in, out)
		t.TokensIn += int(in)
		t.TokensOut += int(out)
		t.CostUSD += cost
		t.CostUnknown = t.CostUnknown || !known
	}
	attempts := resp.Usage.Iterations
	if len(attempts) == 0 {
		add(string(resp.Model), resp.Usage.InputTokens, resp.Usage.OutputTokens)
		return
	}
	// Why each attempt declined, in order. The last one either answered or declined too.
	var refusals []string
	for _, block := range resp.Content {
		if b, ok := block.AsAny().(anthropic.BetaFallbackBlock); ok {
			refusals = append(refusals, string(b.Trigger.Category))
		}
	}
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		refusals = append(refusals, string(resp.StopDetails.Category))
	}
	for i, a := range attempts {
		if a.OutputTokens == 0 && i < len(refusals) {
			switch refusals[i] {
			case "", "cyber", "cryptanalysis", "general_harms":
				continue // not billed when it declines before writing anything
			}
		}
		add(string(a.Model), a.InputTokens, a.OutputTokens)
	}
}

// claudeMessages rebuilds the conversation. Turns made in this run are sent back
// exactly as they came, thinking included. Turns inherited by a fork are rebuilt from
// their decision, with what the model said but without its thinking: the API only accepts a thinking block under the
// system prompt that produced it, and a fork changes the prompt.
func claudeMessages(msgs []Message) []anthropic.BetaMessageParam {
	var out []anthropic.BetaMessageParam
	callID := ""
	for i, m := range msgs {
		switch m.Role {
		case "user":
			out = append(out, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.Content)))
		case "tool":
			result := anthropic.BetaToolResultBlockParam{ToolUseID: callID, IsError: anthropic.Bool(m.Error)}
			// The API rejects blank text, and an error without any.
			text := m.Content
			if m.Error && strings.TrimSpace(text) == "" {
				text = "error"
			}
			if strings.TrimSpace(text) != "" {
				result.Content = []anthropic.BetaToolResultBlockParamContentUnion{{OfText: &anthropic.BetaTextBlockParam{Text: text}}}
			}
			out = append(out, anthropic.NewBetaUserMessage(anthropic.BetaContentBlockParamUnion{OfToolResult: &result}))
		case "assistant":
			if native, ok := m.native.(anthropic.BetaMessageParam); ok {
				for _, b := range native.OfAssistant.Content {
					if b.OfToolUse != nil {
						callID = b.OfToolUse.ID
					}
				}
				out = append(out, native)
				continue
			}
			// Either an inherited fork tool call, or a plain assistant turn from multi-turn history.
			var d Decision
			if decode(m.Content, &d) == nil && d.Call != nil {
				callID = fmt.Sprintf("toolu_replay_%d", i)
				var content []anthropic.BetaContentBlockParamUnion
				if d.Text != "" {
					content = append(content, anthropic.NewBetaTextBlock(d.Text))
				}
				args := d.Call.Args
				if args == nil {
					args = map[string]any{}
				}
				content = append(content, anthropic.NewBetaToolUseBlock(callID, json.RawMessage(toJSON(args)), d.Call.Name))
				out = append(out, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: content}})
			} else if strings.TrimSpace(m.Content) != "" {
				out = append(out, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
					Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(m.Content)},
				}})
			}
		}
	}
	return out
}

// schema describes a tool's parameters as JSON Schema.
func schema(t project.Tool) (props map[string]any, required []string) {
	props, required = map[string]any{}, []string{}
	for _, p := range t.Params {
		s := map[string]any{"type": p.Type}
		if p.Type == "array" {
			s["items"] = map[string]any{}
		}
		if p.Description != "" {
			s["description"] = p.Description
		}
		props[p.Name] = s
		if p.Required {
			required = append(required, p.Name)
		}
	}
	return props, required
}

// What Claude 5.5 and earlier accept in one request. Later models allow more, but one of
// these may answer for them after a refusal.
// https://platform.claude.com/docs/en/build-with-claude/structured-outputs/schema-rules#explicit-limits
const (
	maxStrict         = 20
	maxStrictOptional = 24
)

// strictTools chooses the tools whose arguments the API guarantees, starting with the
// ones that change something. The rest work too, but their arguments may not fit.
func strictTools(tools []project.Tool) map[string]bool {
	strict := map[string]bool{}
	optional := 0
	for _, effect := range []bool{true, false} {
		for _, t := range tools {
			n, complex := 0, false
			for _, p := range t.Params {
				if !p.Required {
					n++
				}
				if p.Type == "object" || p.Type == "array" {
					complex = true
				}
			}
			if !complex && t.Effect == effect && len(strict) < maxStrict && optional+n <= maxStrictOptional {
				strict[t.Name] = true
				optional += n
			}
		}
	}
	return strict
}

func claudeTools(tools []project.Tool) []anthropic.BetaToolUnionParam {
	var out []anthropic.BetaToolUnionParam
	strict := strictTools(tools)
	for _, t := range tools {
		props, required := schema(t)
		out = append(out, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			Strict:      anthropic.Bool(strict[t.Name]),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  props,
				Required:    required,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
		}})
	}
	return out
}

// modelError turns an SDK error into one that is safe and useful to show.
func modelError(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return unavailable{ModelError{"couldn't reach the Anthropic API: " + err.Error()}}
	}
	// The page gets a short version; support needs the request id.
	log.Printf("Anthropic answered %d (request %s): %s", api.StatusCode, api.RequestID, api.Message)
	switch {
	case api.StatusCode == 401:
		return ModelError{"Anthropic rejected the credentials: check the API key"}
	case api.StatusCode == 404:
		return ModelError{"Anthropic doesn't know this model, or your account can't use it"}
	case api.StatusCode == 429:
		return unavailable{ModelError{"Anthropic's rate limit was reached: wait a minute and try again"}}
	case api.StatusCode >= 500:
		return unavailable{ModelError{"Anthropic is unavailable or overloaded: try again shortly"}}
	case api.StatusCode == 413:
		return CaseError{"the conversation is too large for the model"}
	}
	return ModelError{"Anthropic rejected the request: " + api.Message}
}
