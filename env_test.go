package otelgodcp

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/sethvargo/go-envconfig"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

func boolPtr(v bool) *bool { return &v }

func TestDefaultOptionsValid(t *testing.T) {
	t.Parallel()

	opts := DefaultOptions()
	if err := opts.Validate(); err != nil {
		t.Fatalf("DefaultOptions().Validate() unexpected error: %v", err)
	}
	if opts.ServiceInstanceID != "" {
		t.Fatalf("expected empty default ServiceInstanceID for hostname fallback, got %q", opts.ServiceInstanceID)
	}
	if opts.BatchMaxExportBatchSize != DefaultBatchMaxExportBatchSize {
		t.Fatalf("unexpected default batch size: %d", opts.BatchMaxExportBatchSize)
	}
	if opts.BatchMaxQueueSize != DefaultBatchMaxQueueSize {
		t.Fatalf("unexpected default queue size: %d", opts.BatchMaxQueueSize)
	}
}

func TestLoadOptionsWithLookuper_Defaults(t *testing.T) {
	t.Parallel()

	opts, err := loadOptionsWithLookuper(context.Background(), envconfig.MapLookuper(map[string]string{}))
	if err != nil {
		t.Fatalf("loadOptionsWithLookuper() error = %v", err)
	}

	if opts.ServiceName != DefaultServiceName {
		t.Errorf("ServiceName = %q, want %q", opts.ServiceName, DefaultServiceName)
	}
	if opts.ServiceNamespace != DefaultServiceNamespace {
		t.Errorf("ServiceNamespace = %q, want %q", opts.ServiceNamespace, DefaultServiceNamespace)
	}
	if opts.ServiceInstanceID != "" {
		t.Errorf("ServiceInstanceID = %q, want empty", opts.ServiceInstanceID)
	}
	if opts.ServiceVersion != DefaultServiceVersion {
		t.Errorf("ServiceVersion = %q, want %q", opts.ServiceVersion, DefaultServiceVersion)
	}
	if opts.OTLPEndpoint != DefaultOTLPEndpoint {
		t.Errorf("OTLPEndpoint = %q, want %q", opts.OTLPEndpoint, DefaultOTLPEndpoint)
	}
	if opts.OTLPCompression != DefaultOTLPCompression {
		t.Errorf("OTLPCompression = %q, want %q", opts.OTLPCompression, DefaultOTLPCompression)
	}
	if opts.OTLPTimeout != DefaultOTLPTimeout {
		t.Errorf("OTLPTimeout = %v, want %v", opts.OTLPTimeout, DefaultOTLPTimeout)
	}
	if opts.TraceSampler != DefaultTraceSampler {
		t.Errorf("TraceSampler = %q, want %q", opts.TraceSampler, DefaultTraceSampler)
	}
	if opts.TraceSamplingProbability != DefaultTraceSamplingProbability {
		t.Errorf("TraceSamplingProbability = %v, want %v", opts.TraceSamplingProbability, DefaultTraceSamplingProbability)
	}
	if opts.OTLPInsecure != nil {
		t.Errorf("OTLPInsecure = %v, want nil", *opts.OTLPInsecure)
	}
	if opts.BatchMaxExportBatchSize != DefaultBatchMaxExportBatchSize {
		t.Errorf("BatchMaxExportBatchSize = %d, want %d", opts.BatchMaxExportBatchSize, DefaultBatchMaxExportBatchSize)
	}
	if opts.BatchMaxQueueSize != DefaultBatchMaxQueueSize {
		t.Errorf("BatchMaxQueueSize = %d, want %d", opts.BatchMaxQueueSize, DefaultBatchMaxQueueSize)
	}
	if opts.BatchScheduleDelay != DefaultBatchScheduleDelay {
		t.Errorf("BatchScheduleDelay = %v, want %v", opts.BatchScheduleDelay, DefaultBatchScheduleDelay)
	}
	if opts.BatchExportTimeout != DefaultBatchExportTimeout {
		t.Errorf("BatchExportTimeout = %v, want %v", opts.BatchExportTimeout, DefaultBatchExportTimeout)
	}
	if opts.BatchBlocking {
		t.Errorf("BatchBlocking = true, want false")
	}
	if opts.Disabled {
		t.Errorf("Disabled = true, want false")
	}
}

func TestLoadOptionsWithLookuper_OverridesAndMilliseconds(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"OTEL_SERVICE_NAME":                         "dcp-connector",
		"OTEL_SERVICE_NAMESPACE":                    "search",
		"OTEL_SERVICE_INSTANCE_ID":                  "pod-0",
		"OTEL_SERVICE_VERSION":                      "1.2.3",
		"OTEL_EXPORTER_OTLP_ENDPOINT":               "http://generic:4317",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":        "https://traces.internal:4317",
		"OTEL_EXPORTER_OTLP_HEADERS":                "x-generic=1",
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS":         "Authorization=Basic dXNlcjpwYXNz==,x-tenant=prod",
		"OTEL_EXPORTER_OTLP_COMPRESSION":            "gzip",
		"OTEL_EXPORTER_OTLP_TRACES_COMPRESSION":     "none",
		"OTEL_EXPORTER_OTLP_TIMEOUT":                "15s",
		"OTEL_EXPORTER_OTLP_TRACES_TIMEOUT":         "2500",
		"OTEL_EXPORTER_OTLP_INSECURE":               "true",
		"OTEL_EXPORTER_OTLP_TRACES_INSECURE":        "false",
		"OTEL_TRACES_SAMPLER":                       "traceidratio",
		"OTEL_TRACES_SAMPLER_ARG":                   "0.25",
		"OTEL_BSP_MAX_EXPORT_BATCH_SIZE":            "256",
		"OTEL_BSP_MAX_QUEUE_SIZE":                   "4096",
		"OTEL_BSP_SCHEDULE_DELAY":                   "750",
		"OTEL_BSP_EXPORT_TIMEOUT":                   "12s",
		"OTEL_BSP_BLOCKING":                         "true",
		"OTEL_EXPORTER_OTLP_GRPC_MAX_RECV_MSG_SIZE": "16777216",
		"OTEL_EXPORTER_OTLP_GRPC_MAX_SEND_MSG_SIZE": "33554432",
		"OTEL_SDK_DISABLED":                         "true",
	}

	opts, err := loadOptionsWithLookuper(context.Background(), envconfig.MapLookuper(env))
	if err != nil {
		t.Fatalf("loadOptionsWithLookuper() error = %v", err)
	}

	if opts.ServiceName != "dcp-connector" || opts.ServiceNamespace != "search" ||
		opts.ServiceInstanceID != "pod-0" || opts.ServiceVersion != "1.2.3" {
		t.Fatalf("unexpected service fields: %+v", opts)
	}
	if opts.OTLPEndpoint != "https://traces.internal:4317" {
		t.Errorf("OTLPEndpoint = %q, want traces override", opts.OTLPEndpoint)
	}
	if opts.OTLPHeaders["Authorization"] != "Basic dXNlcjpwYXNz==" || opts.OTLPHeaders["x-tenant"] != "prod" {
		t.Errorf("OTLPHeaders = %v", opts.OTLPHeaders)
	}
	if opts.OTLPCompression != "none" {
		t.Errorf("OTLPCompression = %q, want none", opts.OTLPCompression)
	}
	if opts.OTLPTimeout != 2500*time.Millisecond {
		t.Errorf("OTLPTimeout = %v, want 2.5s", opts.OTLPTimeout)
	}
	if opts.OTLPInsecure == nil || *opts.OTLPInsecure {
		t.Errorf("OTLPInsecure = %v, want false", opts.OTLPInsecure)
	}
	if opts.TraceSampler != "traceidratio" || opts.TraceSamplingProbability != 0.25 {
		t.Errorf("unexpected sampler config: %s / %v", opts.TraceSampler, opts.TraceSamplingProbability)
	}
	if opts.BatchMaxExportBatchSize != 256 || opts.BatchMaxQueueSize != 4096 {
		t.Errorf("unexpected batch sizing: %d / %d", opts.BatchMaxExportBatchSize, opts.BatchMaxQueueSize)
	}
	if opts.BatchScheduleDelay != 750*time.Millisecond || opts.BatchExportTimeout != 12*time.Second {
		t.Errorf("unexpected batch timings: %v / %v", opts.BatchScheduleDelay, opts.BatchExportTimeout)
	}
	if !opts.BatchBlocking || !opts.Disabled {
		t.Errorf("expected BatchBlocking=true and Disabled=true")
	}
	if opts.GRPCMaxCallRecvMsgSize != 16777216 || opts.GRPCMaxCallSendMsgSize != 33554432 {
		t.Errorf("unexpected gRPC msg sizes: recv=%d send=%d", opts.GRPCMaxCallRecvMsgSize, opts.GRPCMaxCallSendMsgSize)
	}
	if err := opts.Validate(); err != nil {
		t.Fatalf("opts.Validate() unexpected error: %v", err)
	}
}

func TestLoadOptionsWithLookuper_BlankVarsUseDefaultsAndHeadersUnescape(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"OTEL_SERVICE_NAME":              "   ",
		"OTEL_EXPORTER_OTLP_COMPRESSION": "",
		"OTEL_EXPORTER_OTLP_TIMEOUT":     "  ",
		"OTEL_TRACES_SAMPLER_ARG":        "",
		"OTEL_EXPORTER_OTLP_HEADERS":     "Authorization=Bearer%20secret%20tok, x-list=a%2Cb , ",
		"OTEL_EXPORTER_OTLP_INSECURE":    "",
	}
	opts, err := loadOptionsWithLookuper(context.Background(), envconfig.MapLookuper(env))
	if err != nil {
		t.Fatalf("loadOptionsWithLookuper() unexpected error: %v", err)
	}
	if opts.ServiceName != DefaultServiceName {
		t.Errorf("ServiceName = %q, want default %q", opts.ServiceName, DefaultServiceName)
	}
	if opts.OTLPCompression != DefaultOTLPCompression {
		t.Errorf("OTLPCompression = %q, want default %q", opts.OTLPCompression, DefaultOTLPCompression)
	}
	if opts.OTLPTimeout != DefaultOTLPTimeout {
		t.Errorf("OTLPTimeout = %v, want default %v", opts.OTLPTimeout, DefaultOTLPTimeout)
	}
	if opts.TraceSamplingProbability != DefaultTraceSamplingProbability {
		t.Errorf("TraceSamplingProbability = %v, want default %v", opts.TraceSamplingProbability, DefaultTraceSamplingProbability)
	}
	if opts.OTLPHeaders["Authorization"] != "Bearer secret tok" || opts.OTLPHeaders["x-list"] != "a,b" {
		t.Errorf("OTLPHeaders = %#v, want percent-decoded values", opts.OTLPHeaders)
	}
	if opts.OTLPInsecure != nil {
		t.Errorf("expected nil OTLPInsecure, got %v", *opts.OTLPInsecure)
	}

	// Invalid header formats must return errors.
	for _, bad := range []string{"missing-equals", "=empty-key", "k=%ZZ"} {
		if _, err := parseOTLPHeaders(bad); err == nil {
			t.Errorf("parseOTLPHeaders(%q) expected error, got nil", bad)
		}
	}
}

func TestToResources_OTELResourceAttributesPrecedence(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.name=from-res,service.namespace=res-ns,service.version=9.9.9,service.instance.id=res-pod")

	// When loaded from env without explicit OTEL_SERVICE_*, OTEL_RESOURCE_ATTRIBUTES wins over defaults.
	envOpts, err := LoadOptions(context.Background())
	if err != nil {
		t.Fatalf("LoadOptions() error = %v", err)
	}
	res, err := envOpts.toResources(context.Background())
	if err != nil {
		t.Fatalf("toResources() error = %v", err)
	}
	attrs := make(map[attribute.Key]string, len(res.Attributes()))
	for _, kv := range res.Attributes() {
		attrs[kv.Key] = kv.Value.AsString()
	}
	if attrs[semconv.ServiceNameKey] != "from-res" ||
		attrs[semconv.ServiceNamespaceKey] != "res-ns" ||
		attrs[semconv.ServiceVersionKey] != "9.9.9" ||
		attrs[semconv.ServiceInstanceIDKey] != "res-pod" {
		t.Errorf("OTEL_RESOURCE_ATTRIBUTES was overwritten by defaults: %v", attrs)
	}

	// Explicit OTEL_SERVICE_* overrides OTEL_RESOURCE_ATTRIBUTES.
	t.Setenv("OTEL_SERVICE_VERSION", "2.0.0")
	t.Setenv("OTEL_SERVICE_NAMESPACE", "explicit-ns")
	envOpts2, err := LoadOptions(context.Background())
	if err != nil {
		t.Fatalf("LoadOptions() error = %v", err)
	}
	res2, err := envOpts2.toResources(context.Background())
	if err != nil {
		t.Fatalf("toResources() error = %v", err)
	}
	attrs2 := make(map[attribute.Key]string, len(res2.Attributes()))
	for _, kv := range res2.Attributes() {
		attrs2[kv.Key] = kv.Value.AsString()
	}
	if attrs2[semconv.ServiceVersionKey] != "2.0.0" || attrs2[semconv.ServiceNamespaceKey] != "explicit-ns" {
		t.Errorf("explicit OTEL_SERVICE_* did not win: %v", attrs2)
	}

	// Programmatic Options take precedence over OTEL_RESOURCE_ATTRIBUTES.
	progOpts := DefaultOptions()
	progOpts.ServiceName = "prog-svc"
	progOpts.ServiceVersion = "3.0.0"
	res3, err := progOpts.toResources(context.Background())
	if err != nil {
		t.Fatalf("programmatic toResources() error = %v", err)
	}
	attrs3 := make(map[attribute.Key]string, len(res3.Attributes()))
	for _, kv := range res3.Attributes() {
		attrs3[kv.Key] = kv.Value.AsString()
	}
	if attrs3[semconv.ServiceNameKey] != "prog-svc" || attrs3[semconv.ServiceVersionKey] != "3.0.0" {
		t.Errorf("programmatic Options did not win: %v", attrs3)
	}
}

func TestLoadOptionsFromProcessEnv(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "env-service")
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "3s")

	opts, err := LoadOptions(context.Background())
	if err != nil {
		t.Fatalf("LoadOptions() error = %v", err)
	}
	if opts.ServiceName != "env-service" || opts.OTLPTimeout != 3*time.Second {
		t.Fatalf("unexpected options from env: %+v", opts)
	}
}

func TestOptionsValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*Options)
		wantErr string
	}{
		{
			name:    "empty service name",
			mutate:  func(o *Options) { o.ServiceName = "   " },
			wantErr: "service name cannot be empty",
		},
		{
			name:    "NaN sampling probability",
			mutate:  func(o *Options) { o.TraceSamplingProbability = math.NaN() },
			wantErr: "must be finite",
		},
		{
			name:    "Inf sampling probability",
			mutate:  func(o *Options) { o.TraceSamplingProbability = math.Inf(1) },
			wantErr: "must be finite",
		},
		{
			name:    "negative OTLP timeout",
			mutate:  func(o *Options) { o.OTLPTimeout = -time.Second },
			wantErr: "OTLP timeout",
		},
		{
			name:    "negative batch schedule delay",
			mutate:  func(o *Options) { o.BatchScheduleDelay = -time.Millisecond },
			wantErr: "batch schedule delay",
		},
		{
			name:    "negative batch export timeout",
			mutate:  func(o *Options) { o.BatchExportTimeout = -time.Second },
			wantErr: "batch export timeout",
		},
		{
			name:    "negative max export batch size",
			mutate:  func(o *Options) { o.BatchMaxExportBatchSize = -1 },
			wantErr: "batch max export batch size",
		},
		{
			name:    "negative max queue size",
			mutate:  func(o *Options) { o.BatchMaxQueueSize = -1 },
			wantErr: "batch max queue size",
		},
		{
			name: "batch size exceeds queue size",
			mutate: func(o *Options) {
				o.BatchMaxExportBatchSize = 4096
				o.BatchMaxQueueSize = 2048
			},
			wantErr: "cannot exceed max queue size",
		},
		{
			name:    "negative gRPC recv msg size",
			mutate:  func(o *Options) { o.GRPCMaxCallRecvMsgSize = -1 },
			wantErr: "gRPC max call recv msg size",
		},
		{
			name:    "negative gRPC send msg size",
			mutate:  func(o *Options) { o.GRPCMaxCallSendMsgSize = -1 },
			wantErr: "gRPC max call send msg size",
		},
		{
			name:    "unsupported compression",
			mutate:  func(o *Options) { o.OTLPCompression = "zstd" },
			wantErr: "unsupported compression",
		},
		{
			name:    "unsupported endpoint scheme",
			mutate:  func(o *Options) { o.OTLPEndpoint = "ftp://collector:4317" },
			wantErr: "unsupported endpoint scheme",
		},
		{
			name:    "unsupported sampler",
			mutate:  func(o *Options) { o.TraceSampler = "custom_unknown" },
			wantErr: "unsupported trace sampler",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := DefaultOptions()
			tc.mutate(&opts)
			err := opts.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestOptionsToResourcesNoSchemaConflict(t *testing.T) {
	t.Parallel()

	opts := DefaultOptions()
	opts.ServiceName = "resource-test"
	res, err := opts.toResources(context.Background())
	if err != nil {
		t.Fatalf("toResources() error = %v", err)
	}
	if res == nil || len(res.Attributes()) == 0 {
		t.Fatalf("expected non-empty resource attributes")
	}
}
