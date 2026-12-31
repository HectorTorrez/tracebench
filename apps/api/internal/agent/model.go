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

type Decision struct {
	Thought string `json:"thought"`
	Call    *Call  `json:"call,omitempty"`
	Reply   string `json:"reply,omitempty"`
	Text    string `json:"text,omitempty"`
	Stopped string `json:"stopped,omitempty"`
}

type Message struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
	Error   bool   `json:"error,omitempty"`

	native any
}

type Turn struct {
	Decision
	Model       string
	LatencyMs   float64
	TokensIn    int
	TokensOut   int
	CostUSD     float64
	CostUnknown bool

	native any
}

type Model interface {
	Name() string
	Simulated() bool
	Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error)
}

const (
	severalCalls = "the model asked for several tools at once, which TraceBench can't replay"
	declined     = "the model declined to answer"
)

type ModelError struct{ Msg string }

func (e ModelError) Error() string { return e.Msg }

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
