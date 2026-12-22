// Package otlp decodes OTLP/HTTP trace exports, in protobuf or JSON, and maps the
// attributes of the common AI instrumentations to the fields of a trace.
package otlp

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"tracebench/internal/trace"
)

// maxSpans is per export. SDKs send 512 at a time.
const maxSpans = 10_000

// Export is what could be read from one request.
type Export struct {
	Traces   []*trace.Trace
	Rejected int    // spans left out
	Reason   string // why the first of them was
}

// span is a received span, the same for both encodings.
type span struct {
	traceID, id, parentID, name string // ids in hex
	start, end                  uint64 // unix ns, 0 when missing
	attrs                       map[string]any
	events                      []event
	failed                      bool
	message                     string // of the status
	service                     string
}

type event struct {
	name  string
	attrs map[string]any
}

// A small compressed body can need hundreds of MB to decode, so one at a time.
var decoding sync.Mutex

// Decode groups the spans of an export request by trace. A span that can't be read is
// left out and counted; it is an error only when nothing else came with it.
func Decode(body []byte, protobuf bool) (Export, error) {
	decoding.Lock()
	defer decoding.Unlock()
	var out Export
	traces := map[string]*trace.Trace{}
	at := map[[2]string]int{} // position of each span in its trace
	n := 0
	add := func(service string, parse func() (span, error)) {
		n++
		in, err := span{}, error(nil)
		if n > maxSpans {
			err = fmt.Errorf("more than %d spans in one export", maxSpans)
		} else if in, err = parse(); err == nil {
			err = in.check()
		}
		if err != nil {
			if out.Rejected++; out.Rejected == 1 {
				out.Reason = err.Error()
			}
			return
		}
		in.service = service
		sp, t := convert(in), traces[in.traceID]
		if t == nil {
			t = &trace.Trace{ID: in.traceID, Source: trace.SourceOTLP, Checks: []trace.Check{}}
			traces[in.traceID] = t
			out.Traces = append(out.Traces, t)
		}
		key := [2]string{in.traceID, in.id}
		if i, repeated := at[key]; repeated {
			t.Spans[i] = sp
			return
		}
		at[key] = len(t.Spans)
		t.Spans = append(t.Spans, sp)
	}

	read := readJSON
	if protobuf {
		read = readProto
	}
	if err := read(body, add); err != nil {
		return Export{}, err
	}
	if len(out.Traces) == 0 && out.Rejected > 0 {
		return Export{}, errors.New(out.Reason)
	}
	return out, nil
}

// check fills in what can be guessed and reports what can't.
func (s *span) check() error {
	s.traceID, s.id, s.parentID = cleanID(s.traceID), cleanID(s.id), cleanID(s.parentID)
	switch {
	case s.traceID == "" || s.id == "":
		return errors.New("every span needs a traceId and a spanId")
	case s.start == 0 && s.end == 0:
		return fmt.Errorf("span %s has no start time", s.id)
	case s.start > math.MaxInt64 || s.end > math.MaxInt64:
		return fmt.Errorf("span %s has an invalid time", s.id)
	}
	if s.start == 0 {
		s.start = s.end
	}
	s.end = max(s.start, s.end)
	return nil
}

// cleanID returns nothing for an id of only zeros, which OpenTelemetry uses for "none".
func cleanID(id string) string {
	if strings.Trim(id, "0") == "" {
		return ""
	}
	return strings.ToLower(id)
}

func millis(ns uint64) float64 { return float64(ns/1000) / 1000 }
