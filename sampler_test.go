package otelgodcp

import (
	"context"
	"math"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func TestDeterministicSampler(t *testing.T) {
	t.Parallel()

	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	sampledParentCtx := trace.ContextWithRemoteSpanContext(
		context.Background(),
		trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    traceID,
			SpanID:     spanID,
			TraceFlags: trace.FlagsSampled,
			Remote:     true,
		}),
	)

	unsampledParentCtx := trace.ContextWithRemoteSpanContext(
		context.Background(),
		trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    traceID,
			SpanID:     spanID,
			TraceFlags: 0,
			Remote:     true,
		}),
	)

	t.Run("zero and negative drop root spans while respecting sampled parent", func(t *testing.T) {
		t.Parallel()
		for _, fraction := range []float64{-1, 0, math.NaN()} {
			s := NewDeterministicSampler(fraction)
			res := s.ShouldSample(sdktrace.SamplingParameters{
				ParentContext: context.Background(),
				TraceID:       traceID,
				Name:          "op",
			})
			if res.Decision != sdktrace.Drop {
				t.Errorf("fraction=%v root: decision = %v, want Drop", fraction, res.Decision)
			}
			childRes := s.ShouldSample(sdktrace.SamplingParameters{
				ParentContext: sampledParentCtx,
				TraceID:       traceID,
				Name:          "child",
			})
			if childRes.Decision != sdktrace.RecordAndSample {
				t.Errorf("fraction=%v sampled parent: decision = %v, want RecordAndSample", fraction, childRes.Decision)
			}
		}
	})

	t.Run("one and above sample root spans while respecting unsampled parent", func(t *testing.T) {
		t.Parallel()
		for _, fraction := range []float64{1, 1.5} {
			s := NewDeterministicSampler(fraction)
			res := s.ShouldSample(sdktrace.SamplingParameters{
				ParentContext: context.Background(),
				TraceID:       traceID,
				Name:          "op",
			})
			if res.Decision != sdktrace.RecordAndSample {
				t.Errorf("fraction=%v root: decision = %v, want RecordAndSample", fraction, res.Decision)
			}
			childRes := s.ShouldSample(sdktrace.SamplingParameters{
				ParentContext: unsampledParentCtx,
				TraceID:       traceID,
				Name:          "child",
			})
			if childRes.Decision != sdktrace.Drop {
				t.Errorf("fraction=%v unsampled parent: decision = %v, want Drop", fraction, childRes.Decision)
			}
		}
	})

	t.Run("fractional sampler drops unsampled spans and respects sampled parent", func(t *testing.T) {
		t.Parallel()
		s := NewDeterministicSampler(0.00001)
		if !strings.Contains(s.Description(), "DeterministicSampler{innerSampler:") {
			t.Errorf("unexpected description: %q", s.Description())
		}

		// With sampled remote parent, ParentBased must sample.
		parentRes := s.ShouldSample(sdktrace.SamplingParameters{
			ParentContext: sampledParentCtx,
			TraceID:       traceID,
			Name:          "child",
		})
		if parentRes.Decision != sdktrace.RecordAndSample {
			t.Errorf("sampled parent decision = %v, want RecordAndSample", parentRes.Decision)
		}

		// Without parent, unsampled trace IDs must be Drop (never RecordOnly).
		dropped := 0
		for i := range 50 {
			tid := trace.TraceID{byte(i + 1), 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
			res := s.ShouldSample(sdktrace.SamplingParameters{
				ParentContext: context.Background(),
				TraceID:       tid,
				Name:          "root",
			})
			if res.Decision == sdktrace.RecordOnly {
				t.Fatalf("unexpected RecordOnly decision for unsampled span")
			}
			if res.Decision == sdktrace.Drop {
				dropped++
			}
		}
		if dropped == 0 {
			t.Fatalf("expected unsampled root spans to be dropped")
		}
	})

	t.Run("zero-value sampler does not panic", func(t *testing.T) {
		t.Parallel()
		var s DeterministicSampler
		res := s.ShouldSample(sdktrace.SamplingParameters{ParentContext: context.Background()})
		if res.Decision != sdktrace.Drop {
			t.Errorf("decision = %v, want Drop", res.Decision)
		}
		if s.Description() == "" {
			t.Errorf("expected non-empty description")
		}
	})
}

func TestNewSampler(t *testing.T) {
	t.Parallel()

	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	params := sdktrace.SamplingParameters{
		ParentContext: context.Background(),
		TraceID:       traceID,
		Name:          "op",
	}

	validCases := []struct {
		name         string
		samplerName  string
		arg          float64
		wantDecision sdktrace.SamplingDecision
	}{
		{name: "empty default", samplerName: "", arg: 1, wantDecision: sdktrace.RecordAndSample},
		{name: "always_on", samplerName: "always_on", arg: 0, wantDecision: sdktrace.RecordAndSample},
		{name: "always_off", samplerName: "ALWAYS_OFF", arg: 1, wantDecision: sdktrace.Drop},
		{name: "traceidratio zero", samplerName: "traceidratio", arg: 0, wantDecision: sdktrace.Drop},
		{name: "traceidratio one", samplerName: "traceidratio", arg: 1, wantDecision: sdktrace.RecordAndSample},
		{name: "traceidratio half", samplerName: "traceidratio", arg: 0.5},
		{name: "parentbased_always_on", samplerName: "parentbased_always_on", arg: 0, wantDecision: sdktrace.RecordAndSample},
		{name: "parentbased_always_off", samplerName: "parentbased_always_off", arg: 1, wantDecision: sdktrace.Drop},
		{name: "parentbased_traceidratio", samplerName: "parentbased_traceidratio", arg: 0, wantDecision: sdktrace.Drop},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, err := NewSampler(tc.samplerName, tc.arg)
			if err != nil {
				t.Fatalf("NewSampler(%q, %v) unexpected error: %v", tc.samplerName, tc.arg, err)
			}
			res := s.ShouldSample(params)
			if tc.samplerName == "traceidratio" && tc.arg == 0.5 {
				return
			}
			if res.Decision != tc.wantDecision {
				t.Errorf("decision = %v, want %v", res.Decision, tc.wantDecision)
			}
		})
	}

	if _, err := NewSampler("unknown_sampler", 0.5); err == nil {
		t.Fatal("expected error for unknown sampler")
	}
	if _, err := NewSampler("traceidratio", math.NaN()); err == nil {
		t.Fatal("expected error for NaN arg")
	}
}
