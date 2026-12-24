package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/store"
)

func sampleProject(name, prompt string) project.Project {
	return project.Project{
		Name:   name,
		Prompt: prompt,
		Tools: []project.Tool{
			{
				Name:        "ping",
				Description: "Ping tool",
				Params:      []project.Param{{Name: "host", Type: "string", Required: true}},
				Responses:   []project.Response{{When: map[string]string{}, Result: `{"ok":true}`}},
			},
		},
		Cases: []project.Case{
			{
				ID:      "c1",
				Title:   "Basic ping",
				Message: "ping example.com",
				Checks:  []project.Check{{Kind: project.Replies}},
			},
		},
	}
}

func TestWriteReadRoundTripAndDiscover(t *testing.T) {
	dir := t.TempDir()
	// Ignored folders must be skipped by Discover.
	for _, skip := range []string{".git", "node_modules", ".tracebench", "dist"} {
		p := filepath.Join(dir, skip, "ignored.tracebench.json")
		if err := Write(p, "", sampleProject("Ignored", "hi")); err != nil {
			t.Fatal(err)
		}
	}
	fileA := filepath.Join(dir, "evals", "alpha.tracebench.json")
	if err := Write(fileA, "prompt.md", sampleProject("Alpha", "Be helpful.")); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(dir, "beta.tracebench.json")
	if err := Write(fileB, "", sampleProject("Beta", "Inline prompt.")); err != nil {
		t.Fatal(err)
	}

	found, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("want 2 files, got %v", found)
	}
	loaded, err := Read(fileA, ReadOptions{RequireCases: true})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Project.Name != "Alpha" || loaded.Project.Prompt != "Be helpful." || loaded.PromptFile != "prompt.md" {
		t.Fatalf("unexpected loaded project: %+v", loaded)
	}
}

func TestWorkspaceBidirectionalSync(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	filePath := filepath.Join(dir, "evals", "agent.tracebench.json")
	if err := Write(filePath, "prompt.md", sampleProject("Agent", "v1 prompt")); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, ".tracebench"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, ".tracebench", "runs.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ws, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(ctx, st); err != nil {
		t.Fatal(err)
	}
	projects, err := st.Projects(ctx)
	if err != nil || len(projects) != 1 {
		t.Fatalf("want 1 project, got %v (err=%v)", projects, err)
	}
	p := projects[0]
	if p.Prompt != "v1 prompt" {
		t.Fatalf("want v1 prompt, got %q", p.Prompt)
	}

	// Edit prompt.md on disk (simulating IDE edit) with a newer mtime.
	promptPath := filepath.Join(dir, "evals", "prompt.md")
	if err := os.WriteFile(promptPath, []byte("v2 prompt from IDE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(promptPath, future, future)

	if err := ws.Sync(ctx, st); err != nil {
		t.Fatal(err)
	}
	p, err = st.Project(ctx, p.ID)
	if err != nil || p.Prompt != "v2 prompt from IDE" {
		t.Fatalf("expected IDE edit to sync, got %q (err=%v)", p.Prompt, err)
	}

	// Save change from UI back to disk.
	p.Prompt = "v3 prompt from UI"
	if err := ws.Save(p); err != nil {
		t.Fatal(err)
	}
	diskPrompt, err := os.ReadFile(promptPath)
	if err != nil || strings.TrimSpace(string(diskPrompt)) != "v3 prompt from UI" {
		t.Fatalf("expected disk prompt updated, got %q (err=%v)", string(diskPrompt), err)
	}

	// Broken JSON records error without crashing, and recovers once fixed.
	origJSON, _ := os.ReadFile(filePath)
	_ = os.WriteFile(filePath, []byte(`{"version": 1,`), 0o644)
	_ = os.Chtimes(filePath, future.Add(2*time.Second), future.Add(2*time.Second))
	if err := ws.Sync(ctx, st); err != nil {
		t.Fatal(err)
	}
	if len(ws.Info().Errors) != 1 {
		t.Fatalf("expected 1 workspace error, got %+v", ws.Info().Errors)
	}
	_ = os.WriteFile(filePath, origJSON, 0o644)
	_ = os.Chtimes(filePath, future.Add(4*time.Second), future.Add(4*time.Second))
	if err := ws.Sync(ctx, st); err != nil {
		t.Fatal(err)
	}
	if len(ws.Info().Errors) != 0 {
		t.Fatalf("expected errors cleared after fix, got %+v", ws.Info().Errors)
	}

	// Create a new project from UI and delete it cleanly.
	created := sampleProject("Second Agent", "hi")
	entry, err := ws.Create(&created)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry.FilePath); err != nil {
		t.Fatalf("created file missing: %v", err)
	}
	if err := ws.Delete(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry.FilePath); !os.IsNotExist(err) {
		t.Fatalf("expected deleted file gone, err=%v", err)
	}
}
