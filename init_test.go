package otelgodcp

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Trendyol/go-dcp/tracing"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestMain(m *testing.M) {
	code := m.Run()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = Shutdown(ctx)
	cancel()
	os.Exit(code)
}

type mockOTLPTraceServer struct {
	coltracepb.UnimplementedTraceServiceServer

	mu              sync.Mutex
	requests        []*coltracepb.ExportTraceServiceRequest
	headers         []metadata.MD
	responseMessage string
}

func (m *mockOTLPTraceServer) Export(
	ctx context.Context,
	req *coltracepb.ExportTraceServiceRequest,
) (*coltracepb.ExportTraceServiceResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.headers = append(m.headers, md.Copy())
	msg := m.responseMessage
	m.mu.Unlock()

	if msg != "" {
		return &coltracepb.ExportTraceServiceResponse{
			PartialSuccess: &coltracepb.ExportTracePartialSuccess{
				ErrorMessage: msg,
			},
		}, nil
	}
	return &coltracepb.ExportTraceServiceResponse{}, nil
}

func (m *mockOTLPTraceServer) snapshot() ([]*coltracepb.ExportTraceServiceRequest, []metadata.MD) {
	m.mu.Lock()
	defer m.mu.Unlock()
	reqs := append([]*coltracepb.ExportTraceServiceRequest(nil), m.requests...)
	hdrs := append([]metadata.MD(nil), m.headers...)
	return reqs, hdrs
}

func startMockOTLPServer(t *testing.T, responseMessage string) (string, *mockOTLPTraceServer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	srv := grpc.NewServer()
	mock := &mockOTLPTraceServer{responseMessage: responseMessage}
	coltracepb.RegisterTraceServiceServer(srv, mock)

	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	return lis.Addr().String(), mock
}

func TestParseOTLPEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		raw          string
		override     *bool
		wantEndpoint string
		wantInsecure bool
		wantErr      bool
	}{
		{name: "http scheme", raw: "http://collector:4317", wantEndpoint: "collector:4317", wantInsecure: true},
		{name: "https scheme", raw: "https://collector:4317", wantEndpoint: "collector:4317", wantInsecure: false},
		{name: "https with insecure override true", raw: "https://collector:4317", override: boolPtr(true), wantEndpoint: "collector:4317", wantInsecure: true},
		{name: "http with insecure override false", raw: "http://collector:4317", override: boolPtr(false), wantEndpoint: "collector:4317", wantInsecure: false},
		{name: "bare host:port", raw: "localhost:4317", wantEndpoint: "localhost:4317", wantInsecure: true},
		{name: "bare ipv6 host:port", raw: "[::1]:4317", wantEndpoint: "[::1]:4317", wantInsecure: true},
		{name: "bare host:port with TLS override", raw: "collector.internal:4317", override: boolPtr(false), wantEndpoint: "collector.internal:4317", wantInsecure: false},
		{name: "empty endpoint", raw: "   ", wantErr: true},
		{name: "missing host", raw: "http://", wantErr: true},
		{name: "empty hostname with port", raw: "http://:4317", wantErr: true},
		{name: "trailing colon", raw: "http://collector:", wantErr: true},
		{name: "unsupported scheme", raw: "grpc://collector:4317", wantErr: true},
		{name: "bare host without port", raw: "collector", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ep, insecure, err := parseOTLPEndpoint(tc.raw, tc.override)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseOTLPEndpoint(%q) expected error, got nil", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseOTLPEndpoint(%q) unexpected error: %v", tc.raw, err)
			}
			if ep != tc.wantEndpoint || insecure != tc.wantInsecure {
				t.Errorf("got (%q, %v), want (%q, %v)", ep, insecure, tc.wantEndpoint, tc.wantInsecure)
			}
		})
	}
}

func TestNewTracerProvider_ExportsSpansHeadersBatchSizeAndUserAgent(t *testing.T) {
	t.Parallel()

	addr, mock := startMockOTLPServer(t, "")

	opts := DefaultOptions()
	opts.ServiceName = "dcp-test-svc"
	opts.ServiceNamespace = "payments"
	opts.ServiceInstanceID = "pod-1"
	opts.ServiceVersion = "1.4.5"
	opts.OTLPEndpoint = addr // bare host:port
	opts.OTLPCompression = "gzip"
	opts.OTLPHeaders = map[string]string{"x-api-key": "secret-token"}
	opts.OTLPTimeout = 5 * time.Second
	opts.TraceSamplingProbability = 1.0
	opts.BatchMaxExportBatchSize = 2
	opts.BatchMaxQueueSize = 16
	opts.BatchScheduleDelay = 50 * time.Millisecond
	opts.BatchExportTimeout = 5 * time.Second
	opts.BatchBlocking = true
	opts.GRPCMaxCallRecvMsgSize = 8 * 1024 * 1024
	opts.GRPCMaxCallSendMsgSize = 8 * 1024 * 1024

	ctx := context.Background()
	tp, err := NewTracerProvider(ctx, opts)
	if err != nil {
		t.Fatalf("NewTracerProvider() error = %v", err)
	}
	defer func() { _ = tp.Shutdown(ctx) }()

	reqTracer := NewOpenTelemetryRequestTracer(tp)
	for range 5 {
		sp := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "dcp.mutation")
		sp.SetAttribute("vb_id", uint16(17))
		sp.End()
	}

	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush() error = %v", err)
	}

	reqs, hdrs := mock.snapshot()
	if len(reqs) < 2 {
		t.Fatalf("expected >= 2 batched Export requests for 5 spans with batch size 2, got %d", len(reqs))
	}

	totalSpans := 0
	for _, r := range reqs {
		reqSpans := 0
		for _, rs := range r.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				reqSpans += len(ss.GetSpans())
			}
		}
		if reqSpans > 2 {
			t.Errorf("export batch contained %d spans, exceeding BatchMaxExportBatchSize=2", reqSpans)
		}
		totalSpans += reqSpans
	}
	if totalSpans != 5 {
		t.Fatalf("total exported spans = %d, want 5", totalSpans)
	}

	if vals := hdrs[0].Get("x-api-key"); len(vals) != 1 || vals[0] != "secret-token" {
		t.Errorf("x-api-key header = %v, want [secret-token]", vals)
	}
	if ua := strings.Join(hdrs[0].Get("user-agent"), " "); !strings.Contains(ua, "dcp-test-svc/grpc-go/") {
		t.Errorf("user-agent = %q, expected service prefix", ua)
	}
}

func TestNewTracerProvider_CompressionNoneAndGRPCMessageSizeLimits(t *testing.T) {
	t.Parallel()

	t.Run("send message size limit enforced", func(t *testing.T) {
		t.Parallel()
		addr, mock := startMockOTLPServer(t, "")

		opts := DefaultOptions()
		opts.ServiceName = "send-limit-test"
		opts.OTLPEndpoint = "http://" + addr
		opts.OTLPCompression = "none"
		opts.TraceSamplingProbability = 1.0
		opts.GRPCMaxCallSendMsgSize = 64 // smaller than a single span payload

		ctx := context.Background()
		tp, err := NewTracerProvider(ctx, opts)
		if err != nil {
			t.Fatalf("NewTracerProvider() error = %v", err)
		}
		defer func() { _ = tp.Shutdown(ctx) }()

		reqTracer := NewOpenTelemetryRequestTracer(tp)
		sp := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "large-span")
		sp.SetAttribute("payload", strings.Repeat("x", 512))
		sp.End()

		err = tp.ForceFlush(ctx)
		if err == nil || !strings.Contains(err.Error(), "larger than max") {
			t.Fatalf("ForceFlush() error = %v, want ResourceExhausted larger than max", err)
		}

		reqs, _ := mock.snapshot()
		if len(reqs) != 0 {
			t.Fatalf("expected export to be rejected by GRPCMaxCallSendMsgSize=64, but server received %d requests", len(reqs))
		}
	})

	t.Run("recv message size limit enforced", func(t *testing.T) {
		t.Parallel()
		addr, mock := startMockOTLPServer(t, strings.Repeat("r", 2048))

		opts := DefaultOptions()
		opts.ServiceName = "recv-limit-test"
		opts.OTLPEndpoint = "http://" + addr
		opts.OTLPCompression = "none"
		opts.TraceSamplingProbability = 1.0
		opts.GRPCMaxCallRecvMsgSize = 16 // smaller than server response

		ctx := context.Background()
		tp, err := NewTracerProvider(ctx, opts)
		if err != nil {
			t.Fatalf("NewTracerProvider() error = %v", err)
		}
		defer func() { _ = tp.Shutdown(ctx) }()

		reqTracer := NewOpenTelemetryRequestTracer(tp)
		sp := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "small-span")
		sp.End()

		// Export reaches server, client rejects oversized response (ResourceExhausted).
		err = tp.ForceFlush(ctx)
		if err == nil || !strings.Contains(err.Error(), "larger than max") {
			t.Fatalf("ForceFlush() error = %v, want ResourceExhausted larger than max", err)
		}

		reqs, _ := mock.snapshot()
		if len(reqs) == 0 {
			t.Fatalf("expected request to reach mock server")
		}
	})
}

func TestNewTracerProvider_HTTPSAndMaxRequestSize(t *testing.T) {
	t.Parallel()

	opts := DefaultOptions()
	opts.ServiceName = "tls-test"
	opts.OTLPEndpoint = "https://127.0.0.1:4317"
	opts.GRPCMaxCallSendMsgSize = defaultOTLPMaxRequestSize + 1024

	ctx := context.Background()
	tp, err := NewTracerProvider(ctx, opts)
	if err != nil {
		t.Fatalf("NewTracerProvider(https) error = %v", err)
	}
	if err := tp.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
}

func TestNewTracerProvider_DoesNotLeakAmbientEnvHeaders(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-ambient-secret=leaked")

	addr, mock := startMockOTLPServer(t, "")
	opts := DefaultOptions()
	opts.ServiceName = "no-leak-test"
	opts.OTLPEndpoint = "http://" + addr
	opts.TraceSamplingProbability = 1.0
	opts.OTLPHeaders = nil

	ctx := context.Background()
	tp, err := NewTracerProvider(ctx, opts)
	if err != nil {
		t.Fatalf("NewTracerProvider() error = %v", err)
	}
	defer func() { _ = tp.Shutdown(ctx) }()

	reqTracer := NewOpenTelemetryRequestTracer(tp)
	sp := reqTracer.RequestSpan(tracing.RequestSpanContext{}, "span")
	sp.End()

	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush() error = %v", err)
	}

	_, hdrs := mock.snapshot()
	if len(hdrs) == 0 {
		t.Fatal("expected export request")
	}
	if vals := hdrs[0].Get("x-ambient-secret"); len(vals) != 0 {
		t.Fatalf("ambient OTEL_EXPORTER_OTLP_HEADERS leaked into programmatic exporter: %v", vals)
	}
}

func TestLifecycle_InitRegisterForceFlushAndShutdown(t *testing.T) {
	if TracerProvider() != nil {
		// Second Register must fail when go-dcp tracing singleton is already registered,
		// even with an already-canceled context (must clean up via detached shutdown ctx).
		canceledCtx, cancelNow := context.WithCancel(context.Background())
		cancelNow()
		if _, err := Register(canceledCtx, DefaultOptions()); err == nil {
			t.Fatal("expected duplicate Register() to return error")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_ = ForceFlush(ctx)
	if err := Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if TracerProvider() != nil {
		t.Fatal("expected TracerProvider() == nil after Shutdown")
	}
	// Subsequent calls must be safe no-ops.
	if err := ForceFlush(context.Background()); err != nil {
		t.Fatalf("ForceFlush() after Shutdown error = %v", err)
	}
	if err := Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown() error = %v", err)
	}
}
