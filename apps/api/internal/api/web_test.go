package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func get(h http.Handler, url string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", url, nil)
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestOtherNamesAreRefusedWithoutAccounts(t *testing.T) {
	h := newServer(t)
	for host, want := range map[string]int{"evil.example:4680": 403, "localhost.evil.example": 403, "": 403,
		"localhost:4681": 200, "LOCALHOST": 200, "127.0.0.1:4680": 200, "[::1]:4680": 200, "[::1]": 200, "192.168.1.5:4680": 200, "Example.com:80": 200} {
		for _, path := range []string{"/", "/api/projects"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Host = host
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != want {
				t.Errorf("%q %s: got %d", host, path, w.Code)
			}
		}
	}
	r := httptest.NewRequest("POST", "/v1/traces", strings.NewReader(failedTrace))
	r.Host = "evil.example"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if h.ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("got %d", w.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newServer(t)
	w := get(h, "/")
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'self'") || w.Header().Get("Referrer-Policy") == "" || w.Header().Get("Strict-Transport-Security") != "" {
		t.Errorf("got %v", w.Header())
	}
	if w := get(h, "/", "X-Forwarded-Proto", "https"); w.Header().Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS over HTTPS")
	}
}

func TestHealth(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), st, agent.SimModel{}, fstest.MapFS{"index.html": {Data: []byte("app")}}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	if w := get(h, "http://probe.internal/healthz"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	st.Close()
	if w := get(h, "/healthz"); w.Code != 503 {
		t.Errorf("got %d with the database closed", w.Code)
	}
}

func unzip(t *testing.T, data []byte) string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestAnswersAreCompressed(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	script := strings.Repeat("let a = 1;\n", 500)
	s, err := New(t.Context(), st, agent.SimModel{}, fstest.MapFS{"index.html": {Data: []byte("app")}, "assets/a.js": {Data: []byte(script)}}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	s.AllowedHosts = []string{"example.com"}
	h := s.Handler()
	for _, path := range []string{refunds, "/assets/a.js"} {
		plain := get(h, path)
		for range 2 {
			w := get(h, path, "Accept-Encoding", "gzip, br")
			if w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() >= plain.Body.Len()/2 || unzip(t, w.Body.Bytes()) != plain.Body.String() {
				t.Errorf("%s: %d bytes, %d without gzip", path, w.Body.Len(), plain.Body.Len())
			}
			if w.Header().Get("Content-Type") != plain.Header().Get("Content-Type") {
				t.Errorf("%s: got %q", path, w.Header().Get("Content-Type"))
			}
		}
		if w := get(h, path, "Accept-Encoding", "gzip;q=0"); w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: compressed for someone who can't read it", path)
		}
	}
}

func TestOlderTraces(t *testing.T) {
	h := newServer(t)
	for i := range 5 {
		at := strconv.Itoa(1700000000+i) + "000000000"
		do(t, h, "POST", "/v1/traces", `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0`+strconv.Itoa(i+1)+`","spanId":"01","name":"x","startTimeUnixNano":"`+at+`","endTimeUnixNano":"`+at+`"}]}]}]}`, 200, nil)
	}
	var page []trace.Trace
	do(t, h, "GET", "/api/traces?source=otlp&limit=2", "", 200, &page)
	if len(page) != 2 || page[1].ID != "04" {
		t.Fatalf("got %d", len(page))
	}
	do(t, h, "GET", "/api/traces?source=otlp&limit=2&before="+strconv.FormatInt(page[1].CreatedAt, 10), "", 200, &page)
	if len(page) != 2 || page[0].ID != "03" {
		t.Fatalf("got %+v", page)
	}
	do(t, h, "GET", "/api/traces?limit=x", "", 400, nil)
	do(t, h, "GET", "/api/traces?before=-1", "", 400, nil)
}

func TestTheAgentKeyStaysWithItsServer(t *testing.T) {
	h := newServer(t)
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Mine","agentUrl":"https://one.example/agent"}`, 200, &p)
	at := "/api/projects/" + p.ID
	for _, c := range []struct {
		url  string
		kept bool
	}{{"https://one.example/other", true}, {"https://ONE.example:443/other", true}, {"https://one.example:444/", false}, {"http://one.example/", false}, {"https://two.example/", false}, {"", false}} {
		p.AgentURL, p.Revision = "https://one.example/agent", 0
		do(t, h, "PUT", at, body(t, p), 200, nil)
		do(t, h, "PUT", at+"/agent-key", `{"key":"s3cret"}`, 200, nil)
		p.AgentURL = c.url
		do(t, h, "PUT", at, body(t, p), 200, nil)
		var b fullBench
		do(t, h, "GET", at, "", 200, &b)
		if b.HasAgentKey != c.kept {
			t.Errorf("%s: has key %v", c.url, b.HasAgentKey)
		}
	}
}

func TestRejectedLogoutKeepsTheSession(t *testing.T) {
	_, signIn, _ := publicServerWith(t)
	p := signIn("1")
	res, err := p.http.Post(p.base+"/api/logout", "text/plain", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 415 || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("got %d %q", res.StatusCode, res.Header.Get("Set-Cookie"))
	}
	p.do("GET", "/api/projects", "", 200, nil)
}

func gzipped(text string) string {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	_, _ = io.WriteString(gz, text)
	_ = gz.Close()
	return b.String()
}

func TestExportLimits(t *testing.T) {
	_, signIn, _ := publicServerWith(t)
	p := signIn("1")
	var key struct{ Key string }
	p.do("POST", "/api/account/trace-key", `{}`, 200, &key)
	export := func(content, encoding string, want int) (out struct {
		PartialSuccess struct{ RejectedSpans string }
	}) {
		t.Helper()
		req, _ := http.NewRequest("POST", p.base+"/v1/traces", strings.NewReader(content))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Encoding", encoding)
		res, err := p.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("got %d %s", res.StatusCode, data)
		}
		if want == 200 {
			unmarshal(t, data, &out)
		}
		return out
	}
	spans := func(n int) string {
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`{"traceId":"0a","spanId":"` + strconv.FormatInt(int64(i+1), 16) + `","startTimeUnixNano":"1","endTimeUnixNano":"2"}`)
		}
		return `{"resourceSpans":[{"scopeSpans":[{"spans":[` + b.String() + `]}]}]}`
	}
	if got := export(gzipped(spans(maxTraceSpans)), "gzip", 200); got.PartialSuccess.RejectedSpans != "" {
		t.Errorf("got %+v", got)
	}
	if got := export(gzipped(spans(maxTraceSpans+1)), "gzip", 200); got.PartialSuccess.RejectedSpans != "1" {
		t.Errorf("got %+v", got)
	}
	bomb := func(item string) string {
		return gzipped(`{"resourceSpans":[{"scopeSpans":[{"spans":[` + strings.Repeat(item+",", maxOTLP/len(item)/2) + item + `]}]}]}`)
	}
	export(bomb(`{}`), "gzip", 413)
	// Exports that are too large use up the hour like any other.
	large := gzipped(strings.Repeat(" ", maxOTLP+1))
	for range bytesPerHour/maxOTLP - 1 {
		export(large, "gzip", 413)
	}
	export(strings.Repeat(" ", maxOTLP+1), "", 429)
}
