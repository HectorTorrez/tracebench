package api

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"tracebench/internal/store"
	"tracebench/internal/trace"
)

const (
	// Without accounts there is one person and their own disk, so this only keeps an agent
	// that never stops sending from filling it. Traces that tests came from always stay.
	maxReceivedLocal = 20_000
	// Decoding an export takes many times its size in memory.
	maxDecoding = 2
	// With accounts, the objects and list items of an export. Without a limit, 8 MB of
	// empty spans take over 1 GB.
	maxItems = 500_000
)

var errTooLarge = httpError{http.StatusRequestEntityTooLarge, "the export is larger than 8 MB"}

// readExport reads and unpacks the body of an export, charging it to whoever sends it.
// Few exports are handled at a time, and the caller must call done to let the next one in.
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
	// Bodies that are too large count too, or sending them would be free.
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

// jsonItems counts the objects and list items of a JSON text without decoding it.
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

// saveExport stores the traces, and says how many spans it left out and why.
func (s *Server) saveExport(r *http.Request, traces []*trace.Trace) (rejected int, reason string, err error) {
	rejected, err = s.data(r).Ingest(r.Context(), traces, s.keep)
	if rejected > 0 {
		reason = fmt.Sprintf("a trace can have up to %d spans and %d MB, and test runs can't be changed", maxTraceSpans, maxTraceBytes>>20)
	}
	return rejected, reason, err
}
