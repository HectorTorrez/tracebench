package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func export(h http.Handler, contentType, encoding string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Content-Encoding", encoding)
	r.Host = "localhost:4680"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func zipped(b []byte) []byte {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	_, _ = w.Write(b)
	_ = w.Close()
	return out.Bytes()
}

func TestProtobufExport(t *testing.T) {
	body, err := os.ReadFile("../otlp/testdata/py-openllmetry-openai-protobuf.pb")
	if err != nil {
		t.Fatal(err)
	}
	for encoding, b := range map[string][]byte{"": body, "gzip": zipped(body)} {
		h := newServer(t)
		w := export(h, "application/x-protobuf", encoding, b)
		if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "application/x-protobuf" {
			t.Fatalf("%q: got %d %q %v", encoding, w.Code, w.Body, w.Header())
		}
		var list []trace.Trace
		do(t, h, "GET", "/api/traces?source=otlp", "", 200, &list)
		if len(list) != 1 || list[0].SpanCount != 4 || list[0].TokensIn != 130 {
			t.Fatalf("got %+v", list)
		}
	}
}

func TestExportErrors(t *testing.T) {
	h := newServer(t)
	for name, c := range map[string]struct {
		contentType, encoding string
		body                  []byte
		code                  int
		answer                string // in the encoding of the request
	}{
		"form":           {"text/plain", "", []byte("{}"), 415, `{"message":"send OTLP as application/x-protobuf or application/json"}`},
		"unknown coding": {"application/json", "zstd", []byte("{}"), 415, `{"message":"the body can only be compressed with gzip"}`},
		"not gzip":       {"application/json", "gzip", []byte("{}"), 400, `{"message":"invalid gzip body"}`},
		"bad protobuf":   {"application/x-protobuf", "gzip", []byte("{}"), 400, "\x12\x11invalid gzip body"},
		"bomb":           {"application/json", "gzip", zipped(make([]byte, maxOTLP+1)), 413, `{"message":"the export is larger than 8 MB"}`},
		"too large":      {"application/json", "", bytes.Repeat([]byte(" "), maxOTLP+1), 413, `{"message":"the export is larger than 8 MB"}`},
		"nothing":        {"application/x-protobuf", "", nil, 200, ""},
		"one good, one not": {"application/json", "", []byte(strings.Replace(failedTrace, `"spanId":"02"`, `"spanId":""`, 1)), 200,
			`{"partialSuccess":{"errorMessage":"every span needs a traceId and a spanId","rejectedSpans":"1"}}`},
	} {
		if w := export(h, c.contentType, c.encoding, c.body); w.Code != c.code || w.Body.String() != c.answer {
			t.Errorf("%s: got %d %q", name, w.Code, w.Body)
		}
	}
	var got trace.Trace
	do(t, h, "GET", "/api/traces/ab02", "", 200, &got)
	if len(got.Spans) != 2 {
		t.Errorf("the good spans should stay: got %d", len(got.Spans))
	}
}

// OTLP clients drop the data on a 500, and send it again on a 503.
func TestFailedSaveIsRetryable(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), db, agent.SimModel{}, fstest.MapFS{}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	w := export(s.Handler(), "application/json", "", []byte(failedTrace))
	if body, _ := io.ReadAll(w.Body); w.Code != 503 || !strings.Contains(string(body), "try again") {
		t.Errorf("got %d %s", w.Code, body)
	}
}
