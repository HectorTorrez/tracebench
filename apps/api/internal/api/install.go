package api

import (
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
)

// The people of a server get the tracebench command from it, to connect their computers. So
// it is always the version that the server understands, and it needs no other site.

//go:embed install.sh
var installScript []byte

// downloads are the files that scripts/downloads.sh makes.
var downloads = []string{"tracebench_darwin_amd64.gz", "tracebench_darwin_arm64.gz", "tracebench_linux_amd64.gz", "tracebench_linux_arm64.gz"}

// SetDownloads offers the commands in a folder. Without it the server has no installer.
func (s *Server) SetDownloads(dir string) error {
	for _, name := range downloads {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("DOWNLOADS=%s doesn't have %s: make them with scripts/downloads.sh", dir, name)
		}
	}
	s.downloads = dir
	return nil
}

func (s *Server) install(w http.ResponseWriter, r *http.Request) {
	if s.downloads == "" {
		http.NotFound(w, r) // never the web page, which would end up in a shell
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(installScript)
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if s.downloads == "" || !slices.Contains(downloads, name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(s.downloads, name))
}
