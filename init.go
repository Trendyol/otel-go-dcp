// Package otelgodcp provides OpenTelemetry-based tracing implementations for the go-dcp package.
// This allows users to leverage OpenTelemetry for distributed tracing in their go-dcp applications.
package otelgodcp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Trendyol/go-dcp/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	defaultOTLPMaxRequestSize = 64 * 1024 * 1024
	rollbackShutdownTimeout   = 5 * time.Second
)

var (
	providerMu     sync.RWMutex
	globalProvider *trace.TracerProvider
)

// init registers the OpenTelemetry tracer with the go-dcp tracing system unless
// OTEL_SDK_DISABLED=true is set in the environment.
//
// Usage:
//
//	import (
//		_ "github.com/Trendyol/otel-go-dcp"
//	)
func init() {
	if disabled, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED"))); err == nil && disabled {
		return
	}

	ctx := context.Background()

	opts, err := LoadOptions(ctx)
	if err != nil {
		panic(err)
	}
	if opts.Disabled {
		return
	}

	if _, err := Register(ctx, opts); err != nil {
		panic(err)
	}
}

// NewTracerProvider creates a configured OpenTelemetry TracerProvider without modifying
// process-wide globals. Callers are responsible for calling Shutdown on the returned provider.
func NewTracerProvider(ctx context.Context, opts Options) (*trace.TracerProvider, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	opts = opts.withDefaults()

	sampler, err := NewSampler(opts.TraceSampler, opts.TraceSamplingProbability)
	if err != nil {
		return nil, err
	}

	res, err := opts.toResources(ctx)
	if err != nil {
		return nil, err
	}

	exp, err := newTraceExporter(ctx, opts)
	if err != nil {
		return nil, err
	}

	bsp := trace.NewBatchSpanProcessor(exp, buildBatchSpanProcessorOptions(opts)...)
	tp := trace.NewTracerProvider(
		trace.WithSampler(sampler),
		trace.WithSpanProcessor(bsp),
		trace.WithResource(res),
	)
	return tp, nil
}

// Register creates a TracerProvider from opts, sets the global OpenTelemetry provider and
// W3C TraceContext/Baggage propagator, and registers the tracer with go-dcp.
func Register(ctx context.Context, opts Options) (*trace.TracerProvider, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	tp, err := NewTracerProvider(ctx, opts)
	if err != nil {
		return nil, err
	}

	requestTracer := NewOpenTelemetryRequestTracer(tp)
	if err := tracing.RegisterRequestTracer(requestTracer); err != nil {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackShutdownTimeout)
		defer cancel()
		_ = tp.Shutdown(shutdownCtx)
		return nil, err
	}

	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	providerMu.Lock()
	globalProvider = tp
	providerMu.Unlock()

	return tp, nil
}

// TracerProvider returns the TracerProvider registered via init or Register, or nil if disabled/shut down.
func TracerProvider() *trace.TracerProvider {
	providerMu.RLock()
	defer providerMu.RUnlock()
	return globalProvider
}

// ForceFlush flushes all pending spans buffered by the registered TracerProvider.
func ForceFlush(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	tp := TracerProvider()
	if tp == nil {
		return nil
	}
	return tp.ForceFlush(ctx)
}

// Shutdown flushes and shuts down the registered TracerProvider.
// It is safe to call multiple times or when tracing is disabled.
func Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	providerMu.Lock()
	tp := globalProvider
	globalProvider = nil
	providerMu.Unlock()
	if tp == nil {
		return nil
	}
	return tp.Shutdown(ctx)
}

func buildBatchSpanProcessorOptions(opts Options) []trace.BatchSpanProcessorOption {
	bspOpts := []trace.BatchSpanProcessorOption{
		trace.WithMaxExportBatchSize(opts.BatchMaxExportBatchSize),
		trace.WithMaxQueueSize(opts.BatchMaxQueueSize),
		trace.WithBatchTimeout(opts.BatchScheduleDelay),
		trace.WithExportTimeout(opts.BatchExportTimeout),
	}
	if opts.BatchBlocking {
		bspOpts = append(bspOpts, trace.WithBlocking())
	}
	return bspOpts
}

func newTraceExporter(ctx context.Context, opts Options) (*otlptrace.Exporter, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	endpoint, insecure, err := parseOTLPEndpoint(opts.OTLPEndpoint, opts.OTLPInsecure)
	if err != nil {
		return nil, err
	}

	compression, err := normalizeCompression(opts.OTLPCompression)
	if err != nil {
		return nil, err
	}

	serviceName := strings.TrimSpace(opts.ServiceName)
	dialOpts := make([]grpc.DialOption, 0, 2)
	dialOpts = append(dialOpts, grpc.WithUserAgent(fmt.Sprintf("%s/grpc-go/%s", serviceName, grpc.Version)))
	if callOpts := buildGRPCCallOptions(opts); len(callOpts) > 0 {
		dialOpts = append(dialOpts, grpc.WithDefaultCallOptions(callOpts...))
	}

	grpcOpts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithCompressor(compression),
		otlptracegrpc.WithTimeout(opts.OTLPTimeout),
		otlptracegrpc.WithHeaders(opts.OTLPHeaders),
		otlptracegrpc.WithDialOption(dialOpts...),
	}

	if opts.GRPCMaxCallSendMsgSize > defaultOTLPMaxRequestSize {
		grpcOpts = append(grpcOpts, otlptracegrpc.WithMaxRequestSize(opts.GRPCMaxCallSendMsgSize))
	}

	if !insecure {
		certPool, certPoolErr := x509.SystemCertPool()
		if certPoolErr != nil {
			return nil, fmt.Errorf("failed to setup OTel exporter, couldn't get system cert pool: %w", certPoolErr)
		}
		tlsConfig := &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    certPool,
		}
		grpcOpts = append(grpcOpts, otlptracegrpc.WithTLSCredentials(credentials.NewTLS(tlsConfig)))
	} else {
		// Clear any ambient OTEL_EXPORTER_OTLP[_TRACES]_CERTIFICATE credentials before enabling insecure mode.
		grpcOpts = append(grpcOpts, otlptracegrpc.WithTLSCredentials(nil), otlptracegrpc.WithInsecure())
	}

	client := otlptracegrpc.NewClient(grpcOpts...)
	return otlptrace.New(ctx, client)
}

func buildGRPCCallOptions(opts Options) []grpc.CallOption {
	callOpts := make([]grpc.CallOption, 0, 2)
	if opts.GRPCMaxCallRecvMsgSize > 0 {
		callOpts = append(callOpts, grpc.MaxCallRecvMsgSize(opts.GRPCMaxCallRecvMsgSize))
	}
	if opts.GRPCMaxCallSendMsgSize > 0 {
		callOpts = append(callOpts, grpc.MaxCallSendMsgSize(opts.GRPCMaxCallSendMsgSize))
	}
	return callOpts
}

func normalizeCompression(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "gzip":
		return "gzip", nil
	case "", "none":
		return "none", nil
	default:
		return "", fmt.Errorf("failed to setup OTel exporter, unsupported compression %q (expected gzip or none)", raw)
	}
}

func parseOTLPEndpoint(raw string, insecureOverride *bool) (string, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, errors.New("failed to setup OTel exporter, endpoint cannot be empty")
	}

	var (
		endpoint string
		insecure bool
	)

	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", false, fmt.Errorf("failed to setup OTel exporter, couldn't parse otlp endpoint %q: %w", raw, err)
		}
		switch strings.ToLower(parsed.Scheme) {
		case "http":
			insecure = true
		case "https":
			insecure = false
		default:
			return "", false, fmt.Errorf("failed to setup OTel exporter, unsupported endpoint scheme %q in %q", parsed.Scheme, raw)
		}
		if parsed.Hostname() == "" || strings.HasSuffix(parsed.Host, ":") {
			return "", false, fmt.Errorf("failed to setup OTel exporter, endpoint %q has invalid host", raw)
		}
		endpoint = parsed.Host
	} else {
		host, port, err := net.SplitHostPort(trimmed)
		if err != nil || host == "" || port == "" {
			return "", false, fmt.Errorf("failed to setup OTel exporter, invalid endpoint %q", raw)
		}
		endpoint = trimmed
		insecure = true
	}

	if insecureOverride != nil {
		insecure = *insecureOverride
	}
	return endpoint, insecure, nil
}
