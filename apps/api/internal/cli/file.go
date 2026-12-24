package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"tracebench/internal/project"
	"tracebench/internal/workspace"
)

const fileVersion = workspace.FileVersion

type file = workspace.File

// load reads a project file. Anything unexpected is an error: a check with a typo in
// its name must not go unnoticed.
func load(path, agentURL string) (project.Project, error) {
	loaded, err := workspace.Read(path, workspace.ReadOptions{AgentURL: agentURL, RequireCases: true})
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
			if pe.Path != path {
				err = fmt.Errorf("can't read promptFile %s: %w", pe.Path, pe.Err)
			}
		}
		return project.Project{}, misused("%s: %w", path, err)
	}
	return loaded.Project, nil
}

func describe(err error, data []byte) error { return workspace.DescribeJSONError(err, data) }

func encode(w io.Writer, v any) error { return workspace.Encode(w, v) }
