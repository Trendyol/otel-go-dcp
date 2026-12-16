package otelgodcp

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Trendyol/go-dcp/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type panicStringer struct{}

func (panicStringer) String() string {
	panic("String() must not be called on non-recording span")
}

type sampleStringer struct{ val string }

func (s *sampleStringer) String() string { return s.val }

type sampleError struct{ msg string }

func (e *sampleError) Error() string { return e.msg }

func newTestProvider(t *testing.T, sampler sdktrace.Sampler) (*sdktrace.TracerProvider, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sampler),
	)
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return tp, exporter
}

func TestOpenTelemetryRequestTracer_ParentChildAndNilContext(t *testing.T) {
	t.Parallel()

	tp, exporter := newTestProvider(t, sdktrace.AlwaysSample())
	reqTracer := NewOpenTelemetryRequestTracer(tp)

	// Batch connectors pass zero-value RequestSpanContext{RefCtx: nil}.
	root := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "Listen")
	child := reqTracer.RequestSpan(root.Context(), "Flush")
	child.End()
	root.End()

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}

	var rootStub, childStub tracetest.SpanStub
	for _, sp := range spans {
		switch sp.Name {
		case "Listen":
			rootStub = sp
		case "Flush":
			childStub = sp
		}
	}

	if rootStub.Name != "Listen" || childStub.Name != "Flush" {
		t.Fatalf("unexpected span names: %+v", spans)
	}
	if rootStub.SpanContext.TraceID() != childStub.SpanContext.TraceID() {
		t.Errorf("child TraceID %s != root TraceID %s", childStub.SpanContext.TraceID(), rootStub.SpanContext.TraceID())
	}
	if childStub.Parent.SpanID() != rootStub.SpanContext.SpanID() {
		t.Errorf("child ParentSpanID %s != root SpanID %s", childStub.Parent.SpanID(), rootStub.SpanContext.SpanID())
	}
	if rootStub.InstrumentationScope.Name != InstrumentationName {
		t.Errorf("scope name = %q, want %q", rootStub.InstrumentationScope.Name, InstrumentationName)
	}
}

func TestOpenTelemetryRequestSpan_SetAttributeTypesAndNilSafety(t *testing.T) {
	t.Parallel()

	tp, exporter := newTestProvider(t, sdktrace.AlwaysSample())
	reqTracer := NewOpenTelemetryRequestTracer(tp)

	strVal := "hello"
	boolVal := true
	intVal := -42
	int8Val := int8(-8)
	int16Val := int16(-16)
	int32Val := int32(-32)
	int64Val := int64(-64)
	uintVal := uint(7)
	uint8Val := uint8(8)
	uint16Val := uint16(512)
	uint32Val := uint32(3200000000)
	uint64Val := uint64(math.MaxInt64) + 5
	float32Val := float32(1.5)
	float64Val := 2.75
	fixedTime := time.Date(2026, 12, 16, 7, 30, 0, 0, time.UTC)

	var (
		nilStr      *string
		nilBool     *bool
		nilInt      *int
		nilUint16   *uint16
		nilFloat64  *float64
		nilStringer *sampleStringer
		nilErr      *sampleError
		nilMap      map[uint32]string
	)

	span := reqTracer.RequestSpan(tracing.RequestSpanContext{RefCtx: context.Background()}, "attrs")
	span.SetAttribute("nil", nil)
	span.SetAttribute("nil_str", nilStr)
	span.SetAttribute("nil_bool", nilBool)
	span.SetAttribute("nil_int", nilInt)
	span.SetAttribute("nil_uint16", nilUint16)
	span.SetAttribute("nil_float64", nilFloat64)
	span.SetAttribute("nil_stringer", nilStringer)
	span.SetAttribute("nil_err", nilErr)
	span.SetAttribute("nil_map", nilMap)

	span.SetAttribute("str", strVal)
	span.SetAttribute("str_ptr", &strVal)
	span.SetAttribute("bool", boolVal)
	span.SetAttribute("bool_ptr", &boolVal)
	span.SetAttribute("int", intVal)
	span.SetAttribute("int_ptr", &intVal)
	span.SetAttribute("int8", int8Val)
	span.SetAttribute("int8_ptr", &int8Val)
	span.SetAttribute("int16", int16Val)
	span.SetAttribute("int16_ptr", &int16Val)
	span.SetAttribute("int32", int32Val)
	span.SetAttribute("int32_ptr", &int32Val)
	span.SetAttribute("int64", int64Val)
	span.SetAttribute("int64_ptr", &int64Val)
	span.SetAttribute("uint", uintVal)
	span.SetAttribute("uint_ptr", &uintVal)
	span.SetAttribute("uint8", uint8Val)
	span.SetAttribute("uint8_ptr", &uint8Val)
	span.SetAttribute("vb_id", uint16Val)
	span.SetAttribute("vb_id_ptr", &uint16Val)
	span.SetAttribute("uint32", uint32Val)
	span.SetAttribute("uint32_ptr", &uint32Val)
	span.SetAttribute("uint64_overflow", uint64Val)
	span.SetAttribute("uint64_ptr", &uint64Val)
	span.SetAttribute("float32", float32Val)
	span.SetAttribute("float32_ptr", &float32Val)
	span.SetAttribute("float64", float64Val)
	span.SetAttribute("float64_ptr", &float64Val)
	span.SetAttribute("bytes", []byte("raw"))
	span.SetAttribute("strings", []string{"a", "b"})
	span.SetAttribute("bools", []bool{true, false})
	span.SetAttribute("ints", []int{1, 2})
	span.SetAttribute("int64s", []int64{3, 4})
	span.SetAttribute("float64s", []float64{1.25, 2.5})
	span.SetAttribute("duration", 150*time.Millisecond)
	durPtr := 250 * time.Millisecond
	var nilDurPtr *time.Duration
	span.SetAttribute("duration_ptr", &durPtr)
	span.SetAttribute("nil_duration_ptr", nilDurPtr)
	span.SetAttribute("time", fixedTime)
	var nilTimePtr *time.Time
	span.SetAttribute("time_ptr", &fixedTime)
	span.SetAttribute("nil_time_ptr", nilTimePtr)
	span.SetAttribute("err", errors.New("boom"))
	span.SetAttribute("stringer", &sampleStringer{val: "custom"})
	span.SetAttribute("collection_ids", map[uint32]string{0: "_default"})
	span.SetAttribute("struct", struct{ Name string }{Name: "doc"})
	span.AddEvent("flushed", fixedTime)
	span.End()

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}

	got := make(map[attribute.Key]attribute.Value, len(spans[0].Attributes))
	for _, kv := range spans[0].Attributes {
		got[kv.Key] = kv.Value
	}

	for _, absent := range []attribute.Key{
		"nil", "nil_str", "nil_bool", "nil_int", "nil_uint16",
		"nil_float64", "nil_stringer", "nil_err", "nil_map",
	} {
		if _, ok := got[absent]; ok {
			t.Errorf("attribute %q should not be recorded for nil value", absent)
		}
	}

	if got["vb_id"].Type() != attribute.INT64 || got["vb_id"].AsInt64() != 512 {
		t.Errorf("vb_id = (%v, %v), want INT64(512)", got["vb_id"].Type(), got["vb_id"].AsInterface())
	}
	if got["uint32"].AsInt64() != 3200000000 {
		t.Errorf("uint32 = %v, want 3200000000", got["uint32"].AsInterface())
	}
	if got["uint64_overflow"].Type() != attribute.STRING || got["uint64_overflow"].AsString() != "9223372036854775812" {
		t.Errorf("uint64_overflow = (%v, %v)", got["uint64_overflow"].Type(), got["uint64_overflow"].AsInterface())
	}
	if got["bytes"].AsString() != "raw" {
		t.Errorf("bytes = %q, want raw", got["bytes"].AsString())
	}
	if got["duration"].AsString() != "150ms" || got["duration_ptr"].AsString() != "250ms" {
		t.Errorf("duration = %q, duration_ptr = %q", got["duration"].AsString(), got["duration_ptr"].AsString())
	}
	if got["time"].AsString() != "2026-12-16T07:30:00Z" || got["time_ptr"].AsString() != "2026-12-16T07:30:00Z" {
		t.Errorf("time = %q, time_ptr = %q", got["time"].AsString(), got["time_ptr"].AsString())
	}
	if got["err"].AsString() != "boom" {
		t.Errorf("err = %q, want boom", got["err"].AsString())
	}
	if got["stringer"].AsString() != "custom" {
		t.Errorf("stringer = %q, want custom", got["stringer"].AsString())
	}
	if got["collection_ids"].AsString() != `{"0":"_default"}` {
		t.Errorf("collection_ids = %q", got["collection_ids"].AsString())
	}
	if got["struct"].AsString() != `{"Name":"doc"}` {
		t.Errorf("struct = %q", got["struct"].AsString())
	}

	if len(spans[0].Events) != 1 || spans[0].Events[0].Name != "flushed" || !spans[0].Events[0].Time.Equal(fixedTime) {
		t.Errorf("unexpected span events: %+v", spans[0].Events)
	}
}

func TestOpenTelemetryRequestSpan_NonRecordingSkipsWork(t *testing.T) {
	t.Parallel()

	tp, exporter := newTestProvider(t, sdktrace.NeverSample())
	reqTracer := NewOpenTelemetryRequestTracer(tp)

	span := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "dropped")
	// Must short-circuit before calling panicStringer.String() or json.Marshal.
	span.SetAttribute("expensive", panicStringer{})
	span.AddEvent("ignored", time.Now())
	span.End()

	if got := len(exporter.GetSpans()); got != 0 {
		t.Fatalf("expected 0 exported spans, got %d", got)
	}
}

func TestOpenTelemetryRequestSpan_UnmarshalableCallsOtelErrorHandler(t *testing.T) {
	tp, exporter := newTestProvider(t, sdktrace.AlwaysSample())
	reqTracer := NewOpenTelemetryRequestTracer(tp)

	var handled atomic.Int32
	prevHandler := otel.GetErrorHandler()
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {
		handled.Add(1)
	}))
	t.Cleanup(func() { otel.SetErrorHandler(prevHandler) })

	span := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "bad-attr")
	span.SetAttribute("bad", make(chan int))
	span.End()

	if handled.Load() != 1 {
		t.Fatalf("expected otel error handler to be called once, got %d", handled.Load())
	}
	if len(exporter.GetSpans()) != 1 || len(exporter.GetSpans()[0].Attributes) != 0 {
		t.Fatalf("unexpected attributes recorded: %+v", exporter.GetSpans())
	}
}

func TestOpenTelemetryRequestTracer_NilReceiversSafe(t *testing.T) {
	t.Parallel()

	// Nil tracer must not mutate or prematurely end a caller's live parent span.
	tp, exporter := newTestProvider(t, sdktrace.AlwaysSample())
	liveTracer := NewOpenTelemetryRequestTracer(tp)
	liveParent := liveTracer.RequestSpan(tracing.RequestSpanContext{}, "parent")

	var nilTracer *OpenTelemetryRequestTracer
	s := nilTracer.RequestSpan(liveParent.Context(), "noop")
	s.SetAttribute("should_not_leak", "bad")
	s.AddEvent("should_not_leak", time.Now())
	s.End()
	if s.Context().RefCtx == nil {
		t.Errorf("expected normalized non-nil RefCtx")
	}
	if got := len(exporter.GetSpans()); got != 0 {
		t.Fatalf("nil tracer prematurely ended live parent span (exported=%d)", got)
	}

	liveParent.End()
	spans := exporter.GetSpans()
	if len(spans) != 1 || len(spans[0].Attributes) != 0 || len(spans[0].Events) != 0 {
		t.Fatalf("nil tracer mutated live parent span: %+v", spans)
	}

	var nilSpan *OpenTelemetryRequestSpan
	nilSpan.SetAttribute("k", "v")
	nilSpan.AddEvent("e", time.Now())
	nilSpan.End()
	if nilSpan.Context().RefCtx != nil {
		t.Errorf("expected zero RequestSpanContext from nil span")
	}

	if got := NewOpenTelemetryRequestTracer(nil); got == nil || got.wrapped == nil {
		t.Fatalf("NewOpenTelemetryRequestTracer(nil) should fall back to global provider")
	}
}
