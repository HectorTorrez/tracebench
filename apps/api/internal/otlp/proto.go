package otlp

import (
	"encoding/hex"
	"fmt"
	"math"
	"strconv"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// readProto walks down to the spans by hand and decodes them one by one, so that a bad
// one stays alone and only the spans within the limit take memory.
func readProto(body []byte, add func(string, func() (span, error))) error {
	err := each(body, 1, func(rs []byte) error { // TracesData.resource_spans
		service := ""
		if err := each(rs, 1, func(b []byte) error { // ResourceSpans.resource
			var resource resourcepb.Resource
			if proto.Unmarshal(b, &resource) == nil {
				service = text(plainAttrs(resource.Attributes)["service.name"])
			}
			return nil
		}); err != nil {
			return err
		}
		return each(rs, 2, func(ss []byte) error { // ResourceSpans.scope_spans
			return each(ss, 2, func(b []byte) error { // ScopeSpans.spans
				add(service, func() (span, error) { return parseProto(b) })
				return nil
			})
		})
	})
	if err != nil {
		return fmt.Errorf("invalid OTLP protobuf: %w", err)
	}
	return nil
}

// each calls fn with each message in a field of a protobuf message.
func each(b []byte, field protowire.Number, fn func([]byte) error) error {
	for len(b) > 0 {
		num, kind, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		size := protowire.ConsumeFieldValue(num, kind, b)
		if size < 0 {
			return protowire.ParseError(size)
		}
		if num == field && kind == protowire.BytesType {
			value, _ := protowire.ConsumeBytes(b)
			if err := fn(value); err != nil {
				return err
			}
		}
		b = b[size:]
	}
	return nil
}

func parseProto(b []byte) (span, error) {
	var in tracepb.Span
	if err := proto.Unmarshal(b, &in); err != nil {
		return span{}, fmt.Errorf("invalid span: %w", err)
	}
	out := span{
		traceID: hex.EncodeToString(in.TraceId), id: hex.EncodeToString(in.SpanId), parentID: hex.EncodeToString(in.ParentSpanId),
		name: in.Name, start: in.StartTimeUnixNano, end: in.EndTimeUnixNano, attrs: plainAttrs(in.Attributes),
		failed: in.Status.GetCode() == tracepb.Status_STATUS_CODE_ERROR, message: in.Status.GetMessage(),
	}
	for _, e := range in.Events {
		out.events = append(out.events, event{e.GetName(), plainAttrs(e.GetAttributes())})
	}
	return out, nil
}

func plainAttrs(list []*commonpb.KeyValue) map[string]any {
	out := make(map[string]any, len(list))
	for _, kv := range list {
		out[kv.GetKey()] = plainValue(kv.GetValue())
	}
	return out
}

func plainValue(v *commonpb.AnyValue) any {
	switch v := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return v.StringValue
	case *commonpb.AnyValue_BoolValue:
		return v.BoolValue
	case *commonpb.AnyValue_IntValue:
		return v.IntValue
	case *commonpb.AnyValue_DoubleValue:
		if math.IsNaN(v.DoubleValue) || math.IsInf(v.DoubleValue, 0) {
			return fmt.Sprint(v.DoubleValue) // JSON has no such numbers
		}
		return v.DoubleValue
	case *commonpb.AnyValue_BytesValue:
		return v.BytesValue
	case *commonpb.AnyValue_ArrayValue:
		list := make([]any, len(v.ArrayValue.GetValues()))
		for i, item := range v.ArrayValue.GetValues() {
			list[i] = plainValue(item)
		}
		return list
	case *commonpb.AnyValue_KvlistValue:
		return plainAttrs(v.KvlistValue.GetValues())
	}
	return nil
}

// Response encodes the answer to an export that was accepted, at least in part.
func (e Export) Response(protobuf bool) []byte {
	if e.Rejected == 0 {
		if protobuf {
			return nil
		}
		return []byte("{}")
	}
	if !protobuf {
		return []byte(text(map[string]any{"partialSuccess": map[string]any{
			"rejectedSpans": strconv.Itoa(e.Rejected), "errorMessage": e.Reason}}))
	}
	partial := protowire.AppendTag(nil, 1, protowire.VarintType)
	partial = protowire.AppendVarint(partial, uint64(e.Rejected))
	partial = protowire.AppendTag(partial, 2, protowire.BytesType)
	partial = protowire.AppendString(partial, e.Reason)
	return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), partial)
}

// Failure encodes an error as the google.rpc.Status that OTLP clients expect.
func Failure(message string, protobuf bool) []byte {
	if !protobuf {
		return []byte(text(map[string]any{"message": message}))
	}
	return protowire.AppendString(protowire.AppendTag(nil, 2, protowire.BytesType), message)
}
