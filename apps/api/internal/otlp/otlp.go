package otlp

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"tracebench/internal/trace"
)

const maxSpans = 10_000

type Export struct {
	Traces   []*trace.Trace
	Rejected int
	Reason   string
}

type span struct {
	traceID, id, parentID, name string
	start, end                  uint64
	attrs                       map[string]any
	events                      []event
	failed                      bool
	message                     string
	service                     string
}

type event struct {
	name  string
	attrs map[string]any
}

func Decode(body []byte, protobuf bool) (Export, error) {
	var out Export
	traces := map[string]*trace.Trace{}
	at := map[[2]string]int{}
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
			t = &trace.Trace{ID: in.traceID, Source: trace.SourceOTLP, Service: service, Checks: []trace.Check{}}
			traces[in.traceID] = t
			out.Traces = append(out.Traces, t)
		} else if t.Service == "" && service != "" {
			t.Service = service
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

func cleanID(id string) string {
	if strings.Trim(id, "0") == "" {
		return ""
	}
	return strings.ToLower(id)
}

func millis(ns uint64) float64 { return float64(ns/1000) / 1000 }
