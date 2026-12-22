package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"tracebench/internal/project"
)

const fileVersion = 1

// file is a project as it is kept in git. It has no ids or dates of a database.
type file struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Example string `json:"example,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	// PromptFile holds the prompt instead, relative to this file, so that its changes
	// are easy to read in a diff.
	PromptFile string         `json:"promptFile,omitempty"`
	AgentURL   string         `json:"agentUrl,omitempty"`
	Tools      []project.Tool `json:"tools"`
	Cases      []project.Case `json:"cases"`
}

// load reads a project file. Anything unexpected is an error: a check with a typo in
// its name must not go unnoticed.
func load(path, agentURL string) (project.Project, error) {
	p, err := read(path, agentURL)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
			if pe.Path != path {
				err = fmt.Errorf("can't read promptFile %s: %w", pe.Path, pe.Err)
			}
		}
		return p, misused("%s: %w", path, err)
	}
	return p, nil
}

func read(path, agentURL string) (p project.Project, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return p, describe(err, data)
	}
	if _, err := dec.Token(); err != io.EOF {
		return p, errors.New("there is something after the end of the project")
	}
	switch {
	case f.Version == 0:
		return p, fmt.Errorf(`add "version": %d`, fileVersion)
	case f.Version != fileVersion:
		return p, fmt.Errorf("this TraceBench reads version %d of the file, not %d", fileVersion, f.Version)
	case f.Prompt != "" && f.PromptFile != "":
		return p, errors.New("use prompt or promptFile, not both")
	case f.PromptFile != "" && !filepath.IsLocal(filepath.FromSlash(f.PromptFile)):
		return p, errors.New("promptFile must stay inside the project directory")
	}
	if f.Example != "" {
		if _, ok := project.FindExample(f.Example, project.English); !ok {
			return p, fmt.Errorf("there is no example %q: use %s or %s, or leave it out", f.Example, project.Refunds, project.Appointments)
		}
	}
	if f.PromptFile != "" {
		text, err := os.ReadFile(filepath.Join(filepath.Dir(path), filepath.FromSlash(f.PromptFile)))
		if err != nil {
			return p, err
		}
		if f.Prompt = strings.TrimSpace(string(text)); f.Prompt == "" {
			return p, fmt.Errorf("%s is empty", f.PromptFile)
		}
	}
	if agentURL != "" {
		f.AgentURL = agentURL
	}
	for i := range f.Cases {
		f.Cases[i].TraceID = "" // it only means something in the database it came from
	}
	p = project.Project{Name: f.Name, Example: f.Example, Prompt: f.Prompt, AgentURL: f.AgentURL, Tools: f.Tools, Cases: f.Cases}
	if err := p.Clean(); err != nil {
		return p, err
	}
	if p.Prompt == "" && p.AgentURL == "" { // an agent may have its own
		return p, errors.New("add a prompt or a promptFile")
	}
	if len(p.Cases) == 0 {
		return p, errors.New("the project has no cases")
	}
	return p, nil
}

// describe words a JSON error for whoever wrote the file.
func describe(err error, data []byte) error {
	line := func(offset int64) int { return 1 + bytes.Count(data[:min(int(offset), len(data))], []byte("\n")) }
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	switch {
	case err == io.EOF:
		return errors.New("the file is empty")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("the JSON ends too soon")
	case errors.As(err, &syntax):
		return fmt.Errorf("line %d: %w", line(syntax.Offset), err)
	case errors.As(err, &kind):
		return fmt.Errorf("line %d: %s can't be a %s", line(kind.Offset), kind.Field, kind.Value)
	}
	return errors.New(strings.TrimPrefix(err.Error(), "json: "))
}

func encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
