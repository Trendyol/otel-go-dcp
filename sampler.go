package otelgodcp

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"go.opentelemetry.io/otel/sdk/trace"
	otel "go.opentelemetry.io/otel/trace"
)

var _ trace.Sampler = DeterministicSampler{}

// DeterministicSampler wraps a ParentBased trace.Sampler and drops unsampled spans
// to avoid recording overhead on high-throughput DCP streams.
type DeterministicSampler struct {
	innerSampler trace.Sampler
}

// NewDeterministicSampler creates a ParentBased DeterministicSampler for the given root
// sampling fraction. For root spans, fractions <= 0 (or NaN) drop, fractions >= 1 sample,
// and values in (0, 1) sample deterministically by trace ID. Child spans always inherit
// their parent's sampling decision.
func NewDeterministicSampler(fraction float64) DeterministicSampler {
	var rootSampler trace.Sampler
	switch {
	case math.IsNaN(fraction) || fraction <= 0:
		rootSampler = trace.NeverSample()
	case fraction >= 1:
		rootSampler = trace.AlwaysSample()
	default:
		rootSampler = trace.TraceIDRatioBased(fraction)
	}
	return DeterministicSampler{
		innerSampler: trace.ParentBased(rootSampler),
	}
}

// NewSampler constructs a trace.Sampler from standard OTEL_TRACES_SAMPLER names and arg.
func NewSampler(samplerName string, arg float64) (trace.Sampler, error) {
	if math.IsNaN(arg) || math.IsInf(arg, 0) {
		return nil, errors.New("invalid trace sampler arg: must be a finite number")
	}

	switch strings.ToLower(strings.TrimSpace(samplerName)) {
	case "", DefaultTraceSampler:
		return NewDeterministicSampler(arg), nil
	case "always_on":
		return trace.AlwaysSample(), nil
	case "always_off":
		return trace.NeverSample(), nil
	case "traceidratio":
		switch {
		case arg <= 0:
			return trace.NeverSample(), nil
		case arg >= 1:
			return trace.AlwaysSample(), nil
		default:
			return trace.TraceIDRatioBased(arg), nil
		}
	case "parentbased_always_on":
		return trace.ParentBased(trace.AlwaysSample()), nil
	case "parentbased_always_off":
		return trace.ParentBased(trace.NeverSample()), nil
	default:
		return nil, fmt.Errorf("unsupported trace sampler %q", samplerName)
	}
}

func (d DeterministicSampler) ShouldSample(parameters trace.SamplingParameters) trace.SamplingResult {
	if d.innerSampler == nil {
		return trace.SamplingResult{
			Decision:   trace.Drop,
			Tracestate: otel.SpanContextFromContext(parameters.ParentContext).TraceState(),
		}
	}
	return d.innerSampler.ShouldSample(parameters)
}

func (d DeterministicSampler) Description() string {
	if d.innerSampler == nil {
		return "DeterministicSampler{innerSampler:nil}"
	}
	return fmt.Sprintf("DeterministicSampler{innerSampler:%s}", d.innerSampler.Description())
}
