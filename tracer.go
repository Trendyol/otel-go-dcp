package otelgodcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/Trendyol/go-dcp/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// InstrumentationName is the OpenTelemetry instrumentation scope name used by otel-go-dcp.
const InstrumentationName = "com.trendyol/otel-go-dcp"

// OpenTelemetryRequestTracer adapts an OpenTelemetry TracerProvider to go-dcp's tracing.RequestTracer.
type OpenTelemetryRequestTracer struct {
	wrapped trace.Tracer
}

// NewOpenTelemetryRequestTracer creates a go-dcp RequestTracer backed by provider.
func NewOpenTelemetryRequestTracer(provider trace.TracerProvider) *OpenTelemetryRequestTracer {
	if provider == nil {
		provider = otel.GetTracerProvider()
	}
	return &OpenTelemetryRequestTracer{
		wrapped: provider.Tracer(InstrumentationName),
	}
}

func (tracer *OpenTelemetryRequestTracer) RequestSpan(
	parentContext tracing.RequestSpanContext,
	operationName string,
) tracing.RequestSpan {
	parentCtx := parentContext.RefCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if tracer == nil || tracer.wrapped == nil {
		parentContext.RefCtx = parentCtx
		return NewOpenTelemetryRequestSpan(parentContext, trace.SpanFromContext(context.Background()))
	}

	ctx, span := tracer.wrapped.Start(parentCtx, operationName)
	parentContext.RefCtx = ctx
	return NewOpenTelemetryRequestSpan(parentContext, span)
}

// OpenTelemetryRequestSpan adapts an OpenTelemetry trace.Span to go-dcp's tracing.RequestSpan.
type OpenTelemetryRequestSpan struct {
	ctx     tracing.RequestSpanContext
	wrapped trace.Span
}

// NewOpenTelemetryRequestSpan wraps an OpenTelemetry span and RequestSpanContext.
func NewOpenTelemetryRequestSpan(ctx tracing.RequestSpanContext, span trace.Span) *OpenTelemetryRequestSpan {
	return &OpenTelemetryRequestSpan{
		ctx:     ctx,
		wrapped: span,
	}
}

func (span *OpenTelemetryRequestSpan) End() {
	if span == nil || span.wrapped == nil {
		return
	}
	span.wrapped.End()
}

func (span *OpenTelemetryRequestSpan) Context() tracing.RequestSpanContext {
	if span == nil {
		return tracing.RequestSpanContext{}
	}
	return span.ctx
}

func (span *OpenTelemetryRequestSpan) SetAttribute(key string, value any) {
	if span == nil || span.wrapped == nil || !span.wrapped.IsRecording() || value == nil {
		return
	}
	if attr, ok := attributeFromValue(key, value); ok {
		span.wrapped.SetAttributes(attr)
	}
}

func (span *OpenTelemetryRequestSpan) AddEvent(key string, timestamp time.Time) {
	if span == nil || span.wrapped == nil || !span.wrapped.IsRecording() {
		return
	}
	span.wrapped.AddEvent(key, trace.WithTimestamp(timestamp))
}

func attributeFromValue(key string, value any) (attribute.KeyValue, bool) {
	if attr, ok := scalarAttribute(key, value); ok {
		return attr, true
	}
	if attr, matched, ok := pointerAttribute(key, value); matched {
		return attr, ok
	}
	if attr, ok := sliceAttribute(key, value); ok {
		return attr, true
	}

	switch v := value.(type) {
	case time.Duration:
		return attribute.String(key, v.String()), true
	case *time.Duration:
		if v == nil {
			return attribute.KeyValue{}, false
		}
		return attribute.String(key, v.String()), true
	case time.Time:
		return attribute.String(key, v.Format(time.RFC3339Nano)), true
	case *time.Time:
		if v == nil {
			return attribute.KeyValue{}, false
		}
		return attribute.String(key, v.Format(time.RFC3339Nano)), true
	case error:
		if isTypedNil(v) {
			return attribute.KeyValue{}, false
		}
		return attribute.String(key, v.Error()), true
	case fmt.Stringer:
		if isTypedNil(v) {
			return attribute.KeyValue{}, false
		}
		return attribute.String(key, v.String()), true
	default:
		if isTypedNil(v) {
			return attribute.KeyValue{}, false
		}
		jsonBytes, err := json.Marshal(v)
		if err != nil {
			otel.Handle(fmt.Errorf("otel-go-dcp: failed to marshal attribute %q: %w", key, err))
			return attribute.KeyValue{}, false
		}
		return attribute.String(key, string(jsonBytes)), true
	}
}

func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

func scalarAttribute(key string, value any) (attribute.KeyValue, bool) {
	switch v := value.(type) {
	case string:
		return attribute.String(key, v), true
	case bool:
		return attribute.Bool(key, v), true
	case int:
		return attribute.Int(key, v), true
	case int8:
		return attribute.Int(key, int(v)), true
	case int16:
		return attribute.Int(key, int(v)), true
	case int32:
		return attribute.Int64(key, int64(v)), true
	case int64:
		return attribute.Int64(key, v), true
	case uint:
		return uint64Attribute(key, uint64(v)), true
	case uint8:
		return attribute.Int(key, int(v)), true
	case uint16:
		return attribute.Int(key, int(v)), true
	case uint32:
		return attribute.Int64(key, int64(v)), true
	case uint64:
		return uint64Attribute(key, v), true
	case float32:
		return attribute.Float64(key, float64(v)), true
	case float64:
		return attribute.Float64(key, v), true
	default:
		return attribute.KeyValue{}, false
	}
}

func pointerAttribute(key string, value any) (attribute.KeyValue, bool, bool) {
	switch v := value.(type) {
	case *string:
		return derefAttr(v, func(val string) attribute.KeyValue { return attribute.String(key, val) })
	case *bool:
		return derefAttr(v, func(val bool) attribute.KeyValue { return attribute.Bool(key, val) })
	case *int:
		return derefAttr(v, func(val int) attribute.KeyValue { return attribute.Int(key, val) })
	case *int8:
		return derefAttr(v, func(val int8) attribute.KeyValue { return attribute.Int(key, int(val)) })
	case *int16:
		return derefAttr(v, func(val int16) attribute.KeyValue { return attribute.Int(key, int(val)) })
	case *int32:
		return derefAttr(v, func(val int32) attribute.KeyValue { return attribute.Int64(key, int64(val)) })
	case *int64:
		return derefAttr(v, func(val int64) attribute.KeyValue { return attribute.Int64(key, val) })
	case *uint:
		return derefAttr(v, func(val uint) attribute.KeyValue { return uint64Attribute(key, uint64(val)) })
	case *uint8:
		return derefAttr(v, func(val uint8) attribute.KeyValue { return attribute.Int(key, int(val)) })
	case *uint16:
		return derefAttr(v, func(val uint16) attribute.KeyValue { return attribute.Int(key, int(val)) })
	case *uint32:
		return derefAttr(v, func(val uint32) attribute.KeyValue { return attribute.Int64(key, int64(val)) })
	case *uint64:
		return derefAttr(v, func(val uint64) attribute.KeyValue { return uint64Attribute(key, val) })
	case *float32:
		return derefAttr(v, func(val float32) attribute.KeyValue { return attribute.Float64(key, float64(val)) })
	case *float64:
		return derefAttr(v, func(val float64) attribute.KeyValue { return attribute.Float64(key, val) })
	default:
		return attribute.KeyValue{}, false, false
	}
}

func derefAttr[T any](ptr *T, fn func(T) attribute.KeyValue) (attribute.KeyValue, bool, bool) {
	if ptr == nil {
		return attribute.KeyValue{}, true, false
	}
	return fn(*ptr), true, true
}

func sliceAttribute(key string, value any) (attribute.KeyValue, bool) {
	switch v := value.(type) {
	case []byte:
		return attribute.String(key, string(v)), true
	case []string:
		return attribute.StringSlice(key, v), true
	case []bool:
		return attribute.BoolSlice(key, v), true
	case []int:
		return attribute.IntSlice(key, v), true
	case []int64:
		return attribute.Int64Slice(key, v), true
	case []float64:
		return attribute.Float64Slice(key, v), true
	default:
		return attribute.KeyValue{}, false
	}
}

func uint64Attribute(key string, v uint64) attribute.KeyValue {
	if v <= math.MaxInt64 {
		return attribute.Int64(key, int64(v))
	}
	return attribute.String(key, strconv.FormatUint(v, 10))
}
