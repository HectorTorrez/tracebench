package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

const (
	maxReceivedLocal = 20_000
	maxDecoding      = 2
	maxItems         = 500_000
)

var errTooLarge = httpError{http.StatusRequestEntityTooLarge, "the export is larger than 8 MB"}

func (s *Server) readExport(r *http.Request, protobuf bool) (data []byte, done func(), err error) {
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "identity" && encoding != "gzip" {
		return nil, nil, httpError{http.StatusUnsupportedMediaType, "the body can only be compressed with gzip"}
	}
	if err := s.spend(r, "exports", 1, exportsPerHour); err != nil {
		return nil, nil, err
	}
	if err := s.data(r).Room(r.Context()); errors.Is(err, store.ErrFull) {
		return nil, nil, httpError{http.StatusUnprocessableEntity, err.Error()}
	} else if err != nil {
		return nil, nil, err
	}
	refuse := func() error {
		if err := s.spend(r, "bytes", maxOTLP, bytesPerHour); err != nil {
			return err
		}
		return errTooLarge
	}
	data, err = io.ReadAll(io.LimitReader(r.Body, maxOTLP+1))
	var large *http.MaxBytesError
	if errors.As(err, &large) || len(data) > maxOTLP {
		return nil, nil, refuse()
	}
	if err != nil {
		return nil, nil, httpError{http.StatusBadRequest, "could not read the body"}
	}

	select {
	case s.decoding <- struct{}{}:
	case <-r.Context().Done():
		return nil, nil, r.Context().Err()
	}
	release := func() { <-s.decoding }
	defer func() {
		if err != nil {
			release()
		}
	}()
	if encoding == "gzip" {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, nil, httpError{http.StatusBadRequest, "invalid gzip body"}
		}
		if data, err = io.ReadAll(io.LimitReader(gz, maxOTLP+1)); err != nil {
			return nil, nil, httpError{http.StatusBadRequest, "could not read the body"}
		}
		if len(data) > maxOTLP {
			return nil, nil, refuse()
		}
	}
	if err := s.spend(r, "bytes", len(data), bytesPerHour); err != nil {
		return nil, nil, err
	}
	if s.github != nil && !protobuf && jsonItems(data) > maxItems {
		return nil, nil, httpError{http.StatusRequestEntityTooLarge, "the export has too many spans or attributes: send fewer at a time"}
	}
	return data, release, nil
}

func jsonItems(data []byte) (n int) {
	for i, text := 0, false; i < len(data); i++ {
		switch c := data[i]; {
		case c == '"':
			text = !text
		case text && c == '\\':
			i++
		case !text && (c == '{' || c == ','):
			n++
		}
	}
	return n
}

var webhookClient = &http.Client{Timeout: 5 * time.Second}

func (s *Server) applyMonitors(ctx context.Context, st *store.Store, traces []*trace.Trace) {
	if len(traces) == 0 {
		return
	}
	projects, err := st.Projects(ctx)
	if err != nil {
		return
	}
	var monitored []project.Project
	for _, p := range projects {
		if p.Monitor != nil && len(p.Monitor.Checks) > 0 {
			monitored = append(monitored, p)
		}
	}
	if len(monitored) == 0 {
		return
	}
	for _, t := range traces {
		for _, p := range monitored {
			if p.Monitor.Service != "" && !strings.EqualFold(p.Monitor.Service, t.Service) {
				continue
			}
			checks := agent.EvaluateReceived(project.Setup{Case: project.Case{Checks: p.Monitor.Checks}}, t)
			t.Checks = append(t.Checks, checks...)
			var failed []trace.Check
			for _, c := range checks {
				if !c.Pass {
					failed = append(failed, c)
				}
			}
			if len(failed) > 0 && p.Monitor.WebhookURL != "" {
				payload, _ := json.Marshal(map[string]any{
					"event":        "trace.failed",
					"projectId":    p.ID,
					"projectName":  p.Name,
					"traceId":      t.ID,
					"traceName":    t.Name,
					"service":      t.Service,
					"failedChecks": failed,
				})
				go func(target string, body []byte) {
					req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, target, bytes.NewReader(body))
					if err != nil {
						return
					}
					req.Header.Set("Content-Type", "application/json")
					res, err := webhookClient.Do(req)
					if err == nil {
						res.Body.Close()
					}
				}(p.Monitor.WebhookURL, payload)
			}
		}
	}
}

func (s *Server) saveExport(r *http.Request, traces []*trace.Trace) (rejected int, reason string, err error) {
	s.applyMonitors(r.Context(), s.data(r), traces)
	rejected, err = s.data(r).Ingest(r.Context(), traces, s.keep)
	if rejected > 0 {
		reason = fmt.Sprintf("a trace can have up to %d spans and %d MB, and test runs can't be changed", maxTraceSpans, maxTraceBytes>>20)
	}
	return rejected, reason, err
}
