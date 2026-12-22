package otlp

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type attributes []struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

type anyValue struct {
	String *string     `json:"stringValue"`
	Bool   *bool       `json:"boolValue"`
	Int    json.Number `json:"intValue"` // string or number, both are valid
	Double any         `json:"doubleValue"`
	Bytes  *string     `json:"bytesValue"`
	Array  *struct {
		Values []anyValue `json:"values"`
	} `json:"arrayValue"`
	Map *struct {
		Values attributes `json:"values"`
	} `json:"kvlistValue"`
}

func (v anyValue) plain() any {
	switch {
	case v.String != nil:
		return *v.String
	case v.Bool != nil:
		return *v.Bool
	case v.Int != "":
		return v.Int
	case v.Double != nil:
		return v.Double
	case v.Bytes != nil:
		return *v.Bytes
	case v.Array != nil:
		list := make([]any, len(v.Array.Values))
		for i, item := range v.Array.Values {
			list[i] = item.plain()
		}
		return list
	case v.Map != nil:
		return v.Map.Values.plain()
	}
	return nil
}

func (list attributes) plain() map[string]any {
	out := make(map[string]any, len(list))
	for _, kv := range list {
		out[kv.Key] = kv.Value.plain()
	}
	return out
}

func readJSON(body []byte, add func(string, func() (span, error))) error {
	var req struct {
		ResourceSpans []struct {
			Resource   json.RawMessage `json:"resource"`
			ScopeSpans []struct {
				Spans []json.RawMessage `json:"spans"` // read one by one, so a bad one stays alone
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("invalid OTLP JSON: %w", err)
	}
	for _, rs := range req.ResourceSpans {
		var resource struct {
			Attributes attributes `json:"attributes"`
		}
		_ = json.Unmarshal(rs.Resource, &resource)
		service := text(resource.Attributes.plain()["service.name"])
		for _, ss := range rs.ScopeSpans {
			for _, raw := range ss.Spans {
				add(service, func() (span, error) { return parseJSON(raw) })
			}
		}
	}
	return nil
}

func parseJSON(raw json.RawMessage) (span, error) {
	var in struct {
		TraceID      string      `json:"traceId"`
		SpanID       string      `json:"spanId"`
		ParentSpanID string      `json:"parentSpanId"`
		Name         string      `json:"name"`
		Start        json.Number `json:"startTimeUnixNano"`
		End          json.Number `json:"endTimeUnixNano"`
		Attributes   attributes  `json:"attributes"`
		Events       []struct {
			Name       string     `json:"name"`
			Attributes attributes `json:"attributes"`
		} `json:"events"`
		Status struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return span{}, fmt.Errorf("invalid span: %w", err)
	}
	out := span{traceID: in.TraceID, id: in.SpanID, parentID: in.ParentSpanID, name: in.Name,
		attrs: in.Attributes.plain(), message: in.Status.Message}
	for _, t := range []struct {
		in  json.Number
		out *uint64
	}{{in.Start, &out.start}, {in.End, &out.end}} {
		if t.in == "" {
			continue
		}
		var err error
		if *t.out, err = strconv.ParseUint(t.in.String(), 10, 64); err != nil {
			return span{}, fmt.Errorf("span %s: invalid timestamp %q", in.SpanID, t.in)
		}
	}
	for _, e := range in.Events {
		out.events = append(out.events, event{e.Name, e.Attributes.plain()})
	}
	// The JSON encoding uses the enum number; some exporters send its name.
	code := fmt.Sprint(in.Status.Code)
	out.failed = code == "2" || code == "STATUS_CODE_ERROR"
	return out, nil
}

// text returns a string as it is and anything else as JSON.
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSpace(b.String())
}
