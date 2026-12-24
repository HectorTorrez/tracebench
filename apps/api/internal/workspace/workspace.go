package workspace

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/store"
)

// Entry tracks one project file bound to a project in the local SQLite store.
type Entry struct {
	ID            string
	FilePath      string // absolute path to *.tracebench.json
	RelPath       string // slash path relative to workspace root
	PromptFile    string // relative slash path inside FilePath's directory, if used
	ModTime       time.Time
	PromptModTime time.Time
}

// FileError describes a project file that could not be parsed or validated.
type FileError struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

// Info is the workspace summary sent to the web UI.
type Info struct {
	Root   string      `json:"root"`
	Name   string      `json:"name"`
	Errors []FileError `json:"errors,omitempty"`
}

// Workspace keeps project files on disk and the local SQLite store in sync.
type Workspace struct {
	root    string
	targets []string

	mu      sync.Mutex
	entries map[string]*Entry // by project id
	byFile  map[string]string // abs file path -> project id
	errs    map[string]string // relPath -> error message
}

// New creates a workspace rooted at root, scanning targets (or root if empty).
func New(root string, targets ...string) (*Workspace, error) {
	absRoot, err := filepath.Abs(cmp.Or(root, "."))
	if err != nil {
		return nil, err
	}
	cleanTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		abs, err := filepath.Abs(t)
		if err != nil {
			return nil, err
		}
		cleanTargets = append(cleanTargets, abs)
	}
	if len(cleanTargets) == 0 {
		cleanTargets = []string{absRoot}
	}
	return &Workspace{
		root:    absRoot,
		targets: cleanTargets,
		entries: map[string]*Entry{},
		byFile:  map[string]string{},
		errs:    map[string]string{},
	}, nil
}

// Root returns the absolute workspace root directory.
func (w *Workspace) Root() string { return w.root }

// Info returns the workspace metadata and any current file parse/validation errors.
func (w *Workspace) Info() Info {
	w.mu.Lock()
	defer w.mu.Unlock()
	errs := make([]FileError, 0, len(w.errs))
	for file, msg := range w.errs {
		errs = append(errs, FileError{File: file, Error: msg})
	}
	slices.SortFunc(errs, func(a, b FileError) int { return cmp.Compare(a.File, b.File) })
	return Info{
		Root:   w.root,
		Name:   filepath.Base(w.root),
		Errors: errs,
	}
}

// Files returns the relative paths of all tracked project files, sorted.
func (w *Workspace) Files() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.entries))
	for _, e := range w.entries {
		out = append(out, e.RelPath)
	}
	slices.Sort(out)
	return out
}

// FileOf reports the relative project file and optional promptFile for a project id.
func (w *Workspace) FileOf(id string) (relPath, promptFile string, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	e, ok := w.entries[id]
	if !ok {
		return "", "", false
	}
	return e.RelPath, e.PromptFile, true
}

// Sync discovers project files under the workspace targets, reads any new or changed
// files from disk, and upserts them into st. Parse/validation errors are captured in
// Info().Errors instead of failing the whole workspace.
func (w *Workspace) Sync(ctx context.Context, st *store.Store) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	files, err := Discover(w.targets...)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	nextErrs := map[string]string{}

	for _, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			abs = f
		}
		present[abs] = true
		rel := RelPath(w.root, abs)
		id := ProjectID(w.root, abs)

		if e := w.entries[id]; e != nil && !w.changedOnDisk(e) && w.errs[rel] == "" {
			// Ensure project still exists in store (e.g. fresh DB).
			if _, err := st.Project(ctx, id); err == nil {
				continue
			}
		}

		loaded, err := Read(abs, ReadOptions{RequireCases: false})
		if err != nil {
			nextErrs[rel] = friendlyReadError(abs, err)
			continue
		}

		p := loaded.Project
		p.ID = id
		if err := upsertProject(ctx, st, p); err != nil {
			nextErrs[rel] = err.Error()
			continue
		}
		w.entries[id] = &Entry{
			ID:            id,
			FilePath:      abs,
			RelPath:       rel,
			PromptFile:    loaded.PromptFile,
			ModTime:       loaded.ModTime,
			PromptModTime: loaded.PromptModTime,
		}
		w.byFile[abs] = id
	}

	// Remove entries whose files disappeared from disk.
	for abs, id := range w.byFile {
		if present[abs] {
			continue
		}
		delete(w.byFile, abs)
		delete(w.entries, id)
		_ = st.DeleteProject(ctx, id)
	}
	w.errs = nextErrs
	return nil
}

func (w *Workspace) changedOnDisk(e *Entry) bool {
	info, err := os.Stat(e.FilePath)
	if err != nil || !info.ModTime().Equal(e.ModTime) {
		return true
	}
	if e.PromptFile != "" {
		pinfo, err := os.Stat(filepath.Join(filepath.Dir(e.FilePath), filepath.FromSlash(e.PromptFile)))
		if err != nil || !pinfo.ModTime().Equal(e.PromptModTime) {
			return true
		}
	}
	return false
}

// Save writes an updated project back to its bound file on disk (and promptFile if used).
func (w *Workspace) Save(p project.Project) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	e, ok := w.entries[p.ID]
	if !ok {
		return nil
	}
	if err := Write(e.FilePath, e.PromptFile, p); err != nil {
		return err
	}
	w.refreshTimes(e)
	delete(w.errs, e.RelPath)
	return nil
}

// Create writes a newly created project from the UI to disk inside the workspace and
// registers it so it stays synced. It assigns the deterministic project ID.
func (w *Workspace) Create(p *project.Project) (Entry, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	dir := w.defaultDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Entry{}, err
	}
	base := Slug(p.Name)
	var filePath, promptFile string
	for n := 0; ; n++ {
		stem := base
		if n > 0 {
			stem = fmt.Sprintf("%s-%d", base, n+1)
		}
		candidate := filepath.Join(dir, stem+FileSuffix)
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			filePath = candidate
			promptFile = stem + ".prompt.md"
			break
		}
	}
	abs, err := filepath.Abs(filePath)
	if err != nil {
		abs = filePath
	}
	p.ID = ProjectID(w.root, abs)
	if err := Write(abs, promptFile, *p); err != nil {
		return Entry{}, err
	}
	e := &Entry{
		ID:         p.ID,
		FilePath:   abs,
		RelPath:    RelPath(w.root, abs),
		PromptFile: promptFile,
	}
	w.refreshTimes(e)
	w.entries[e.ID] = e
	w.byFile[abs] = e.ID
	if !w.coveredByDirTarget(abs) {
		w.targets = append(w.targets, abs)
	}
	return *e, nil
}

// Delete removes the bound project file from disk (and its promptFile if no other tracked
// project shares it).
func (w *Workspace) Delete(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	e, ok := w.entries[id]
	if !ok {
		return nil
	}
	if err := os.Remove(e.FilePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if e.PromptFile != "" {
		promptAbs := filepath.Join(filepath.Dir(e.FilePath), filepath.FromSlash(e.PromptFile))
		shared := false
		for otherID, other := range w.entries {
			if otherID == id || other.PromptFile == "" {
				continue
			}
			otherAbs := filepath.Join(filepath.Dir(other.FilePath), filepath.FromSlash(other.PromptFile))
			if filepath.Clean(otherAbs) == filepath.Clean(promptAbs) {
				shared = true
				break
			}
		}
		if !shared {
			_ = os.Remove(promptAbs)
		}
	}
	delete(w.entries, id)
	delete(w.byFile, e.FilePath)
	delete(w.errs, e.RelPath)
	w.targets = slices.DeleteFunc(w.targets, func(t string) bool {
		return filepath.Clean(t) == filepath.Clean(e.FilePath)
	})
	return nil
}

func (w *Workspace) coveredByDirTarget(fileAbs string) bool {
	for _, t := range w.targets {
		info, err := os.Stat(t)
		if err != nil || !info.IsDir() {
			continue
		}
		if rel, err := filepath.Rel(t, fileAbs); err == nil && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

// defaultDir chooses where new UI-created projects are written: if existing tracked files
// live in a shared folder (like evals/), reuse it; if evals/ exists, use it; otherwise
// use the first directory target or workspace root.
func (w *Workspace) defaultDir() string {
	for _, e := range w.entries {
		return filepath.Dir(e.FilePath)
	}
	for _, t := range w.targets {
		if info, err := os.Stat(t); err == nil && info.IsDir() {
			evals := filepath.Join(t, "evals")
			if einfo, err := os.Stat(evals); err == nil && einfo.IsDir() {
				return evals
			}
			return t
		}
	}
	return w.root
}

func (w *Workspace) refreshTimes(e *Entry) {
	if info, err := os.Stat(e.FilePath); err == nil {
		e.ModTime = info.ModTime()
	}
	if e.PromptFile != "" {
		if pinfo, err := os.Stat(filepath.Join(filepath.Dir(e.FilePath), filepath.FromSlash(e.PromptFile))); err == nil {
			e.PromptModTime = pinfo.ModTime()
		}
	}
}

func upsertProject(ctx context.Context, st *store.Store, p project.Project) error {
	existing, err := st.Project(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		p.CreatedAt = time.Now().UnixMilli()
		_, err = st.AddProject(ctx, p)
		return err
	}
	if err != nil {
		return err
	}
	// Preserve TraceID links on cases whose IDs still exist in the file.
	traceByCase := map[string]string{}
	for _, c := range existing.Cases {
		if c.TraceID != "" {
			traceByCase[c.ID] = c.TraceID
		}
	}
	for i := range p.Cases {
		if tid := traceByCase[p.Cases[i].ID]; tid != "" {
			p.Cases[i].TraceID = tid
		}
	}
	if sameDefinition(existing, p) {
		return nil
	}
	_, err = st.UpdateProject(ctx, p.ID, func(cur *project.Project) error {
		p.ID, p.CreatedAt = cur.ID, cur.CreatedAt
		*cur = p
		return nil
	})
	return err
}

func sameDefinition(a, b project.Project) bool {
	norm := func(p project.Project) []byte {
		p.ID, p.CreatedAt, p.Revision = "", 0, 0
		cases := make([]project.Case, len(p.Cases))
		for i, c := range p.Cases {
			c.TraceID = ""
			cases[i] = c
		}
		p.Cases = cases
		data, _ := json.Marshal(p)
		return data
	}
	return string(norm(a)) == string(norm(b))
}

func friendlyReadError(path string, err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		if filepath.Clean(pe.Path) != filepath.Clean(path) {
			return fmt.Sprintf("can't read promptFile %s: %v", pe.Path, pe.Err)
		}
		return pe.Err.Error()
	}
	return err.Error()
}
