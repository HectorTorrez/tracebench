package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"tracebench/internal/project"
)

const (
	ollamaPrefix     = "ollama/"
	defaultOllamaURL = "http://127.0.0.1:11434"
)

type Ollama struct {
	inner *OpenAI
	model string
}

func ollamaBaseURL() string {
	raw := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	if raw == "" {
		return defaultOllamaURL
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}
	return strings.TrimRight(raw, "/")
}

func ollamaModels(ctx context.Context, base string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, errors.New("Ollama is not running on this machine: start it with ollama serve")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("Ollama is not running on this machine: start it with ollama serve")
	}
	var tags struct {
		Models []struct{ Name string } `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&tags); err != nil {
		return nil, errors.New("can't tell which models Ollama has: update it")
	}
	var names []string
	for _, m := range tags.Models {
		if m.Name != "" && len(ollamaPrefix+m.Name) <= 100 {
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("Ollama has no models: pull one with ollama pull llama3.2")
	}
	return names, nil
}

func newOllamaModel(base, model string) *Ollama {
	u, _ := url.Parse(base)
	host := ""
	if u != nil {
		host = u.Host
	}
	return &Ollama{
		model: model,
		inner: &OpenAI{
			client: &http.Client{Timeout: openAITimeout},
			base:   base + "/v1",
			model:  model,
			host:   host,
			wait:   time.Second / 2,
		},
	}
}

func NewOllama(ctx context.Context, model string) (*Ollama, error) {
	base := ollamaBaseURL()
	if _, err := ollamaModels(ctx, base); err != nil {
		return nil, err
	}
	return newOllamaModel(base, model), nil
}

func (m *Ollama) Name() string    { return ollamaPrefix + m.model }
func (m *Ollama) Simulated() bool { return false }

func (m *Ollama) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	t, err := m.inner.Next(ctx, setup, msgs)
	t.Model = m.model
	return t, err
}
