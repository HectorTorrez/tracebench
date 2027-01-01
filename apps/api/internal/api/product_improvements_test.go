package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := New(context.Background(), st, agent.SimModel{}, nil, project.English)
	if err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://localhost"+path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestVersionMetaPinAndLabel(t *testing.T) {
	srv, st := newTestServer(t)
	h := srv.Handler()
	projects, err := st.Projects(context.Background())
	if err != nil || len(projects) == 0 {
		t.Fatalf("expected seeded projects: %v", err)
	}
	pid := projects[0].ID
	prompts, err := st.Prompts(context.Background(), pid)
	if err != nil || len(prompts) < 2 {
		t.Fatalf("expected at least 2 seeded versions, got %d (%v)", len(prompts), err)
	}
	v1, v2 := prompts[0].ID, prompts[1].ID

	label := "prod"
	pinned := true
	rec := doJSON(t, h, http.MethodPut, "/api/projects/"+pid+"/versions/"+itoa(v1), map[string]any{"label": label, "pinned": pinned})
	if rec.Code != http.StatusOK {
		t.Fatalf("pin v1: status %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPut, "/api/projects/"+pid+"/versions/"+itoa(v2), map[string]any{"pinned": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("pin v2: status %d: %s", rec.Code, rec.Body.String())
	}

	updated, err := st.Prompts(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if updated[0].Meta == nil || updated[0].Meta.Label != "prod" || updated[0].Meta.Pinned {
		t.Fatalf("expected v1 label=prod pinned=false, got %+v", updated[0].Meta)
	}
	if updated[1].Meta == nil || !updated[1].Meta.Pinned {
		t.Fatalf("expected v2 pinned=true, got %+v", updated[1].Meta)
	}
}

func TestPreviewChecksAndMonitorWebhook(t *testing.T) {
	srv, st := newTestServer(t)
	h := srv.Handler()

	var webhookHits atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	_, err := st.AddProject(context.Background(), project.Project{
		ID:     "mon1",
		Name:   "Checkout Monitor",
		Prompt: "Be helpful",
		Tools:  []project.Tool{},
		Cases:  []project.Case{{ID: "c1", Title: "Smoke", Message: "Hi", Tags: []string{"Smoke", "BILLING", "smoke"}, Checks: []project.Check{{Kind: project.Replies}}}},
		Monitor: &project.Monitor{
			Service:    "checkout-svc",
			WebhookURL: hook.URL,
			Checks:     []project.Check{{Kind: project.NotCalled, Tool: "issue_refund"}},
		},
		CreatedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}

	otlpPayload := `{
		"resourceSpans": [{
			"resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "checkout-svc"}}]},
			"scopeSpans": [{
				"spans": [{
					"traceId": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					"spanId": "1111111111111111",
					"name": "execute_tool issue_refund",
					"startTimeUnixNano": "1000000000",
					"endTimeUnixNano": "2000000000",
					"attributes": [{"key": "gen_ai.tool.name", "value": {"stringValue": "issue_refund"}}]
				}]
			}]
		}]
	}`
	req := httptest.NewRequest(http.MethodPost, "http://localhost/v1/traces", bytes.NewBufferString(otlpPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ingest failed: %d %s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && webhookHits.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if webhookHits.Load() == 0 {
		t.Fatalf("expected monitor webhook to fire on failed online check")
	}

	rec = doJSON(t, h, http.MethodGet, "/api/traces?source=otlp&service=checkout-svc", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list traces: %d %s", rec.Code, rec.Body.String())
	}
	var list []trace.Trace
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("expected 1 trace for checkout-svc, got %d (%v)", len(list), err)
	}
	if list[0].Service != "checkout-svc" || len(list[0].Checks) == 0 || list[0].Checks[0].Pass {
		t.Fatalf("expected failed monitor check on trace, got service=%q checks=%+v", list[0].Service, list[0].Checks)
	}

	rec = doJSON(t, h, http.MethodPost, "/api/traces/"+list[0].ID+"/preview-checks", map[string]any{
		"checks": []project.Check{{Kind: project.NotCalled, Tool: "issue_refund"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview checks: %d %s", rec.Code, rec.Body.String())
	}
	var preview struct {
		Pass bool `json:"pass"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil || preview.Pass {
		t.Fatalf("expected preview checks to fail on original trace, got pass=%v (%v)", preview.Pass, err)
	}
}

func TestMultiProviderModelFromKey(t *testing.T) {
	for _, tc := range []struct {
		model   string
		baseURL string
		wantOK  bool
	}{
		{agent.ClaudeModels()[0], "", true},
		{"openai/gpt-4.1", "", true},
		{"openrouter/anthropic/claude-sonnet-4", "", true},
		{"google/gemini-2.5-flash", "", true},
		{"openai/my-local-model", "https://gateway.example.com/v1", true},
		{"unknown-model", "", false},
	} {
		if got := agent.IsAPIModel(tc.model); got != tc.wantOK {
			t.Errorf("IsAPIModel(%q) = %v, want %v", tc.model, got, tc.wantOK)
		}
		m, err := agent.ModelFromKey(tc.model, "sk-test", tc.baseURL)
		if tc.wantOK && (err != nil || m == nil) {
			t.Errorf("ModelFromKey(%q) failed: %v", tc.model, err)
		}
		if !tc.wantOK && err == nil {
			t.Errorf("ModelFromKey(%q) expected error", tc.model)
		}
	}

	if got := agent.ProviderModels("openai/gpt-4.1", ""); len(got) < 2 {
		t.Errorf("ProviderModels(openai) = %v, want multiple presets", got)
	}
	if got := agent.ProviderModels("openrouter/anthropic/claude-sonnet-4", ""); len(got) < 2 {
		t.Errorf("ProviderModels(openrouter) = %v, want multiple presets", got)
	}
	if got := agent.ProviderModels("google/gemini-2.5-flash", ""); len(got) < 2 {
		t.Errorf("ProviderModels(google) = %v, want multiple presets", got)
	}
	if got := agent.ProviderModels("openai/my-local-model", "https://gateway.example.com/v1"); len(got) != 1 {
		t.Errorf("ProviderModels(custom baseURL) = %v, want only the saved model", got)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
