package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FileSuffix is the convention for TraceBench project files kept in git.
const FileSuffix = ".tracebench.json"

// skipDirs are common build/dependency/VCS folders that never contain eval definitions.
var skipDirs = map[string]bool{
	".git":         true,
	".tracebench":  true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"vendor":       true,
	"target":       true,
	"__pycache__":  true,
}

// IsProjectFile reports whether name follows the *.tracebench.json naming convention.
func IsProjectFile(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), FileSuffix)
}

// Discover resolves file and directory arguments into a sorted, deduplicated list of
// project files. When targets is empty, it scans the current directory.
func Discover(targets ...string) ([]string, error) {
	if len(targets) == 0 {
		targets = []string{"."}
	}
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		clean := filepath.Clean(path)
		abs, err := filepath.Abs(clean)
		key := clean
		if err == nil {
			key = abs
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, clean)
	}

	for _, target := range targets {
		info, err := os.Stat(target)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			add(target)
			continue
		}
		var found []string
		err = filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p == target {
					return nil
				}
				name := d.Name()
				if skipDirs[name] || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if IsProjectFile(d.Name()) {
				found = append(found, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		slices.Sort(found)
		for _, p := range found {
			add(p)
		}
	}
	return out, nil
}

// ProjectID returns a stable project id for filePath relative to root, so version
// history in .tracebench/runs.db survives restarts of `tracebench dev`.
func ProjectID(root, filePath string) string {
	key := filepath.Clean(filePath)
	if absRoot, err := filepath.Abs(root); err == nil {
		if absFile, err := filepath.Abs(filePath); err == nil {
			if rel, err := filepath.Rel(absRoot, absFile); err == nil && !strings.HasPrefix(rel, "..") {
				key = rel
			} else {
				key = absFile
			}
		}
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(key)))
	return "w_" + hex.EncodeToString(sum[:5])
}

// RelPath returns filePath relative to root using forward slashes for display.
func RelPath(root, filePath string) string {
	absRoot, err1 := filepath.Abs(root)
	absFile, err2 := filepath.Abs(filePath)
	if err1 == nil && err2 == nil {
		if rel, err := filepath.Rel(absRoot, absFile); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(filepath.Clean(filePath))
}
