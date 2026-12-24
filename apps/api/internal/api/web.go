package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Components set inline styles, and Vite puts small images and fonts in data URLs.
const contentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// guard adds the security headers and, without accounts, checks who the request is for.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentPolicy)
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if secure(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		// Health checks use names of their own, and the answer has nothing to protect.
		if s.github == nil && r.URL.Path != "/healthz" && !s.knownHost(r.Host) {
			writeJSON(w, r, http.StatusForbidden, map[string]string{"error": "TraceBench doesn't answer to this address: use localhost, or add the name to ALLOWED_HOSTS"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// knownHost stops DNS rebinding: a website that points its own name at this machine to use
// the server from a visitor's browser. Such a page always carries a name, never an address.
func (s *Server) knownHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" {
		return true
	}
	return slices.ContainsFunc(s.AllowedHosts, func(name string) bool { return strings.EqualFold(name, host) })
}

// secure reports whether the browser used HTTPS, usually with a proxy in front.
func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

const minGzip = 1 << 10 // smaller answers fit in one packet anyway

func acceptsGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			q, isQ := strings.CutPrefix(strings.TrimSpace(params), "q=")
			weight, err := strconv.ParseFloat(q, 64)
			return !isQ || err == nil && weight > 0
		}
	}
	return false
}

func pack(data []byte, level int) []byte {
	var b bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&b, level) // the levels are constants
	_, _ = gz.Write(data)
	_ = gz.Close()
	return b.Bytes()
}

func writeJSON(w http.ResponseWriter, r *http.Request, code int, v any) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	data := b.Bytes()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("Cache-Control", "no-store")
	if code == http.StatusOK && r.Method == http.MethodGet {
		// Pages ask again for what rarely changed. The browser keeps the answer, but checks it
		// every time, so it never shows an old one.
		sum := sha256.Sum256(data)
		tag := `W/"` + hex.EncodeToString(sum[:12]) + `"`
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if len(data) >= minGzip && acceptsGzip(r) {
		data = pack(data, gzip.BestSpeed)
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.WriteHeader(code)
	_, _ = w.Write(data)
}

// static serves the built web app, falling back to index.html for client routes.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	// Only the landing page is for search engines. Links to shared reports are private to
	// whoever has them.
	if s.github == nil || name != "" {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	if info, err := fs.Stat(s.web, name); name == "" || err != nil || info.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Vary", "Accept-Encoding")
	if slices.Contains([]string{".html", ".js", ".css", ".svg"}, path.Ext(name)) && acceptsGzip(r) && r.Header.Get("Range") == "" {
		if data, err := s.packedFile(name); err == nil {
			w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
	}
	http.ServeFileFS(w, r, s.web, name)
}

// packedFile compresses a file the first time it is asked for. They never change.
func (s *Server) packedFile(name string) ([]byte, error) {
	if data, ok := s.packed.Load(name); ok {
		return data.([]byte), nil
	}
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		return nil, err
	}
	data = pack(data, gzip.BestCompression)
	s.packed.Store(name, data)
	return data, nil
}
