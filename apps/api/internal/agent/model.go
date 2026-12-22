package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"tracebench/internal/project"
)

type Call struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// Decision is one model turn: either a tool call or the final reply.
type Decision struct {
	Thought string `json:"thought"`
	Call    *Call  `json:"call,omitempty"`
	Reply   string `json:"reply,omitempty"`
	// Text is what the model said before calling a tool. Thought has it too, for people;
	// a fork sends it back to the model.
	Text string `json:"text,omitempty"`
	// Stopped is why the model ended without finishing, such as a refusal.
	Stopped string `json:"stopped,omitempty"`
}

type Message struct {
	Role    string `json:"role"` // system | user | assistant | tool
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
	Error   bool   `json:"error,omitempty"` // the tool failed

	native any // see Turn
}

// Turn is one answer from a model: its decision and what it took to get there.
type Turn struct {
	Decision
	Model     string // the model that answered
	LatencyMs float64
	TokensIn  int
	TokensOut int
	CostUSD   float64
	// CostUnknown means that CostUSD leaves something out, because nobody told the price.
	CostUnknown bool

	// native is the answer in the provider's own format. It is sent back unchanged
	// on later turns of the same run and never stored.
	native any
}

// Model decides the agent's next step from the tools in setup and the conversation,
// which always starts with the system prompt. It returns a CaseError when only this
// conversation failed, together with the tokens it used.
type Model interface {
	Name() string
	Simulated() bool
	Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error)
}

const (
	severalCalls = "the model asked for several tools at once, which TraceBench can't replay"
	declined     = "the model declined to answer"
)

// ModelError is a failure of the model provider, worded for the user.
type ModelError struct{ Msg string }

func (e ModelError) Error() string { return e.Msg }

// decode keeps numbers as they were written, because long ids don't fit in a float.
func decode(data string, v any) error {
	d := json.NewDecoder(strings.NewReader(data))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("there is more after the JSON")
	}
	return nil
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
