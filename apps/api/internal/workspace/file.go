package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"tracebench/internal/project"
)

const FileVersion = 1

type File struct {
	Version    int            `json:"version"`
	Name       string         `json:"name"`
	Example    string         `json:"example,omitempty"`
	Prompt     string         `json:"prompt,omitempty"`
	PromptFile string         `json:"promptFile,omitempty"`
	AgentURL   string         `json:"agentUrl,omitempty"`
	Tools      []project.Tool `json:"tools"`
	Cases      []project.Case `json:"cases"`
}

type ReadOptions struct {
	AgentURL     string
	RequireCases bool
}

type Loaded struct {
	Project       project.Project
	FilePath      string
	PromptFile    string
	ModTime       time.Time
	PromptModTime time.Time
}

func Read(path string, opts ReadOptions) (Loaded, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Loaded{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Loaded{}, err
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Loaded{}, DescribeJSONError(err, data)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Loaded{}, errors.New("there is something after the end of the project")
	}
	switch {
	case f.Version == 0:
		return Loaded{}, fmt.Errorf(`add "version": %d`, FileVersion)
	case f.Version != FileVersion:
		return Loaded{}, fmt.Errorf("this TraceBench reads version %d of the file, not %d", FileVersion, f.Version)
	case f.Prompt != "" && f.PromptFile != "":
		return Loaded{}, errors.New("use prompt or promptFile, not both")
	case f.PromptFile != "" && !filepath.IsLocal(filepath.FromSlash(f.PromptFile)):
		return Loaded{}, errors.New("promptFile must stay inside the project directory")
	}
	if f.Example != "" {
		if _, ok := project.FindExample(f.Example, project.English); !ok {
			return Loaded{}, fmt.Errorf("there is no example %q: use %s or %s, or leave it out", f.Example, project.Refunds, project.Appointments)
		}
	}
	var promptMod time.Time
	if f.PromptFile != "" {
		promptPath := filepath.Join(filepath.Dir(path), filepath.FromSlash(f.PromptFile))
		pinfo, err := os.Stat(promptPath)
		if err != nil {
			return Loaded{}, err
		}
		promptMod = pinfo.ModTime()
		text, err := os.ReadFile(promptPath)
		if err != nil {
			return Loaded{}, err
		}
		f.Prompt = strings.TrimSpace(string(text))
		if f.Prompt == "" && opts.RequireCases {
			return Loaded{}, fmt.Errorf("%s is empty", f.PromptFile)
		}
	}
	if opts.AgentURL != "" {
		f.AgentURL = opts.AgentURL
	}
	for i := range f.Cases {
		f.Cases[i].TraceID = ""
	}
	p := project.Project{
		Name:     f.Name,
		Example:  f.Example,
		Prompt:   f.Prompt,
		AgentURL: f.AgentURL,
		Tools:    f.Tools,
		Cases:    f.Cases,
	}
	if err := p.Clean(); err != nil {
		return Loaded{}, err
	}
	if opts.RequireCases {
		if p.Prompt == "" && p.AgentURL == "" {
			return Loaded{}, errors.New("add a prompt or a promptFile")
		}
		if len(p.Cases) == 0 {
			return Loaded{}, errors.New("the project has no cases")
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return Loaded{
		Project:       p,
		FilePath:      abs,
		PromptFile:    f.PromptFile,
		ModTime:       info.ModTime(),
		PromptModTime: promptMod,
	}, nil
}

func Write(path, promptFile string, p project.Project) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cases := make([]project.Case, len(p.Cases))
	for i, c := range p.Cases {
		c.TraceID = ""
		cases[i] = c
	}
	tools := p.Tools
	if tools == nil {
		tools = []project.Tool{}
	}
	f := File{
		Version:  FileVersion,
		Name:     p.Name,
		Example:  p.Example,
		AgentURL: p.AgentURL,
		Tools:    tools,
		Cases:    cases,
	}
	if promptFile != "" {
		if !filepath.IsLocal(filepath.FromSlash(promptFile)) {
			return errors.New("promptFile must stay inside the project directory")
		}
		promptPath := filepath.Join(dir, filepath.FromSlash(promptFile))
		if err := os.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
			return err
		}
		content := strings.TrimSpace(p.Prompt)
		if content != "" {
			content += "\n"
		}
		if err := writeAtomic(promptPath, []byte(content)); err != nil {
			return err
		}
		f.PromptFile = promptFile
	} else {
		f.Prompt = p.Prompt
	}
	var buf bytes.Buffer
	if err := Encode(&buf, f); err != nil {
		return err
	}
	return writeAtomic(path, buf.Bytes())
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tracebench-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func DescribeJSONError(err error, data []byte) error {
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

func Encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

var reSlug = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(name string) string {
	s := reSlug.ReplaceAllString(project.Fold(strings.TrimSpace(name)), "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "agent"
	}
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	return s
}
