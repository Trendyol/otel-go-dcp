package otelgodcp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sethvargo/go-envconfig"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const (
	DefaultServiceName              = "otel-go-dcp"
	DefaultServiceNamespace         = "otel-go-dcp"
	DefaultServiceVersion           = NotAvailable
	DefaultOTLPEndpoint             = "http://localhost:4317"
	DefaultOTLPCompression          = "gzip"
	DefaultOTLPTimeout              = 10 * time.Second
	DefaultTraceSampler             = "parentbased_traceidratio"
	DefaultTraceSamplingProbability = 0.1
	DefaultBatchMaxExportBatchSize  = 512
	DefaultBatchMaxQueueSize        = 2048
	DefaultBatchScheduleDelay       = 5 * time.Second
	DefaultBatchExportTimeout       = 30 * time.Second
)

// Options configures the OpenTelemetry tracer provider and OTLP gRPC exporter.
type Options struct {
	ServiceName       string `env:"OTEL_SERVICE_NAME,overwrite,default=otel-go-dcp" json:"serviceName"`
	ServiceNamespace  string `env:"OTEL_SERVICE_NAMESPACE,overwrite,default=otel-go-dcp" json:"serviceNamespace"`
	ServiceInstanceID string `env:"OTEL_SERVICE_INSTANCE_ID,overwrite" json:"serviceInstanceID"`
	ServiceVersion    string `env:"OTEL_SERVICE_VERSION,overwrite,default=N/A" json:"serviceVersion"`

	OTLPHeaders     map[string]string `env:"OTEL_EXPORTER_OTLP_HEADERS,overwrite,separator==" json:"OTLPHeaders"`
	OTLPEndpoint    string            `env:"OTEL_EXPORTER_OTLP_ENDPOINT,overwrite,default=http://localhost:4317" json:"OTLPEndpoint"`
	OTLPCompression string            `env:"OTEL_EXPORTER_OTLP_COMPRESSION,overwrite,default=gzip" json:"OTLPCompression"`
	OTLPTimeout     time.Duration     `env:"OTEL_EXPORTER_OTLP_TIMEOUT,overwrite,default=10s" json:"OTLPTimeout"`
	OTLPInsecure    *bool             `env:"OTEL_EXPORTER_OTLP_INSECURE,overwrite,noinit" json:"OTLPInsecure,omitempty"`

	GRPCMaxCallRecvMsgSize int `env:"OTEL_EXPORTER_OTLP_GRPC_MAX_RECV_MSG_SIZE,overwrite,default=0" json:"grpcMaxCallRecvMsgSize"`
	GRPCMaxCallSendMsgSize int `env:"OTEL_EXPORTER_OTLP_GRPC_MAX_SEND_MSG_SIZE,overwrite,default=0" json:"grpcMaxCallSendMsgSize"`

	TraceSampler             string  `env:"OTEL_TRACES_SAMPLER,overwrite,default=parentbased_traceidratio" json:"traceSampler"`
	TraceSamplingProbability float64 `env:"OTEL_TRACES_SAMPLER_ARG,overwrite,default=0.1" json:"TraceSamplingProbability"`

	BatchScheduleDelay      time.Duration `env:"OTEL_BSP_SCHEDULE_DELAY,overwrite,default=5s" json:"batchScheduleDelay"`
	BatchExportTimeout      time.Duration `env:"OTEL_BSP_EXPORT_TIMEOUT,overwrite,default=30s" json:"batchExportTimeout"`
	BatchMaxExportBatchSize int           `env:"OTEL_BSP_MAX_EXPORT_BATCH_SIZE,overwrite,default=512" json:"batchMaxExportBatchSize"`
	BatchMaxQueueSize       int           `env:"OTEL_BSP_MAX_QUEUE_SIZE,overwrite,default=2048" json:"batchMaxQueueSize"`
	BatchBlocking           bool          `env:"OTEL_BSP_BLOCKING,overwrite,default=false" json:"batchBlocking"`

	Disabled bool `env:"OTEL_SDK_DISABLED,overwrite,default=false" json:"disabled"`

	loadedFromEnv          bool
	explicitServiceName    bool
	explicitServiceNS      bool
	explicitServiceID      bool
	explicitServiceVersion bool
}

// DefaultOptions returns Options populated with production defaults.
func DefaultOptions() Options {
	return Options{
		ServiceName:              DefaultServiceName,
		ServiceNamespace:         DefaultServiceNamespace,
		ServiceVersion:           DefaultServiceVersion,
		OTLPEndpoint:             DefaultOTLPEndpoint,
		OTLPCompression:          DefaultOTLPCompression,
		TraceSampler:             DefaultTraceSampler,
		TraceSamplingProbability: DefaultTraceSamplingProbability,
		OTLPTimeout:              DefaultOTLPTimeout,
		BatchScheduleDelay:       DefaultBatchScheduleDelay,
		BatchExportTimeout:       DefaultBatchExportTimeout,
		BatchMaxExportBatchSize:  DefaultBatchMaxExportBatchSize,
		BatchMaxQueueSize:        DefaultBatchMaxQueueSize,
	}
}

// LoadOptions loads Options from process environment variables.
// Signal-specific OTEL_EXPORTER_OTLP_TRACES_* variables take precedence over
// generic OTEL_EXPORTER_OTLP_* variables, empty/whitespace variables are treated
// as unset per the OpenTelemetry specification, and duration settings accept both
// Go durations (e.g. "5s") and OpenTelemetry millisecond integers (e.g. "5000").
func LoadOptions(ctx context.Context) (Options, error) {
	return loadOptionsWithLookuper(ctx, envconfig.OsLookuper())
}

var traceEnvOverrides = map[string]string{
	"OTEL_EXPORTER_OTLP_ENDPOINT":    "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
	"OTEL_EXPORTER_OTLP_HEADERS":     "OTEL_EXPORTER_OTLP_TRACES_HEADERS",
	"OTEL_EXPORTER_OTLP_COMPRESSION": "OTEL_EXPORTER_OTLP_TRACES_COMPRESSION",
	"OTEL_EXPORTER_OTLP_TIMEOUT":     "OTEL_EXPORTER_OTLP_TRACES_TIMEOUT",
	"OTEL_EXPORTER_OTLP_INSECURE":    "OTEL_EXPORTER_OTLP_TRACES_INSECURE",
}

var millisecondDurationEnvs = map[string]struct{}{
	"OTEL_EXPORTER_OTLP_TIMEOUT": {},
	"OTEL_BSP_SCHEDULE_DELAY":    {},
	"OTEL_BSP_EXPORT_TIMEOUT":    {},
}

func loadOptionsWithLookuper(ctx context.Context, base envconfig.Lookuper) (Options, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	lookuper := envconfig.LookuperFunc(func(key string) (string, bool) {
		if key == "OTEL_EXPORTER_OTLP_HEADERS" {
			return "", false
		}
		val, ok := lookupWithTraceOverride(base, key)
		if !ok {
			return "", false
		}
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			return "", false
		}
		if _, isDur := millisecondDurationEnvs[key]; isDur {
			if _, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return trimmed + "ms", true
			}
		}
		return trimmed, true
	})

	var opts Options
	if err := envconfig.ProcessWith(ctx, &envconfig.Config{
		Target:   &opts,
		Lookuper: lookuper,
	}); err != nil {
		return Options{}, fmt.Errorf("failed to process OTel environment configuration: %w", err)
	}

	if rawHeaders, ok := lookupWithTraceOverride(base, "OTEL_EXPORTER_OTLP_HEADERS"); ok && strings.TrimSpace(rawHeaders) != "" {
		headers, err := parseOTLPHeaders(rawHeaders)
		if err != nil {
			return Options{}, err
		}
		opts.OTLPHeaders = headers
	}

	opts.loadedFromEnv = true
	opts.explicitServiceName = hasNonBlankEnv(base, "OTEL_SERVICE_NAME")
	opts.explicitServiceNS = hasNonBlankEnv(base, "OTEL_SERVICE_NAMESPACE")
	opts.explicitServiceID = hasNonBlankEnv(base, "OTEL_SERVICE_INSTANCE_ID")
	opts.explicitServiceVersion = hasNonBlankEnv(base, "OTEL_SERVICE_VERSION")

	return opts, nil
}

func hasNonBlankEnv(base envconfig.Lookuper, key string) bool {
	val, ok := base.Lookup(key)
	return ok && strings.TrimSpace(val) != ""
}

func lookupWithTraceOverride(base envconfig.Lookuper, key string) (string, bool) {
	if overrideKey, ok := traceEnvOverrides[key]; ok {
		if val, found := base.Lookup(overrideKey); found && strings.TrimSpace(val) != "" {
			return val, true
		}
	}
	return base.Lookup(key)
}

func parseOTLPHeaders(raw string) (map[string]string, error) {
	headers := make(map[string]string)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("failed to parse OTLP header %q: expected key=value", entry)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("failed to parse OTLP header %q: header key cannot be empty", entry)
		}
		unescaped, err := url.PathUnescape(strings.TrimSpace(val))
		if err != nil {
			return nil, fmt.Errorf("failed to unescape OTLP header %q value: %w", key, err)
		}
		headers[key] = unescaped
	}
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}

func (opts Options) withDefaults() Options {
	if strings.TrimSpace(opts.OTLPEndpoint) == "" {
		opts.OTLPEndpoint = DefaultOTLPEndpoint
	}
	if strings.TrimSpace(opts.TraceSampler) == "" {
		opts.TraceSampler = DefaultTraceSampler
	}
	if opts.OTLPTimeout == 0 {
		opts.OTLPTimeout = DefaultOTLPTimeout
	}
	if opts.BatchScheduleDelay == 0 {
		opts.BatchScheduleDelay = DefaultBatchScheduleDelay
	}
	if opts.BatchExportTimeout == 0 {
		opts.BatchExportTimeout = DefaultBatchExportTimeout
	}
	if opts.BatchMaxExportBatchSize == 0 {
		opts.BatchMaxExportBatchSize = DefaultBatchMaxExportBatchSize
	}
	if opts.BatchMaxQueueSize == 0 {
		opts.BatchMaxQueueSize = DefaultBatchMaxQueueSize
	}
	return opts
}

// Validate checks Options for invalid values before initializing the exporter and tracer provider.
func (opts Options) Validate() error {
	if strings.TrimSpace(opts.ServiceName) == "" {
		return errors.New("failed to validate OTel options: service name cannot be empty")
	}
	if math.IsNaN(opts.TraceSamplingProbability) || math.IsInf(opts.TraceSamplingProbability, 0) {
		return errors.New("failed to validate OTel options: trace sampling probability must be finite")
	}
	if err := opts.validateNumericRanges(); err != nil {
		return err
	}
	for k := range opts.OTLPHeaders {
		if strings.TrimSpace(k) == "" {
			return errors.New("failed to validate OTel options: OTLP header key cannot be empty")
		}
	}

	resolved := opts.withDefaults()
	if resolved.BatchMaxExportBatchSize > resolved.BatchMaxQueueSize {
		return fmt.Errorf(
			"failed to validate OTel options: batch max export batch size (%d) cannot exceed max queue size (%d)",
			resolved.BatchMaxExportBatchSize,
			resolved.BatchMaxQueueSize,
		)
	}
	if _, err := normalizeCompression(resolved.OTLPCompression); err != nil {
		return err
	}
	if _, _, err := parseOTLPEndpoint(resolved.OTLPEndpoint, resolved.OTLPInsecure); err != nil {
		return err
	}
	if _, err := NewSampler(resolved.TraceSampler, resolved.TraceSamplingProbability); err != nil {
		return err
	}
	return nil
}

func (opts Options) validateNumericRanges() error {
	if opts.OTLPTimeout < 0 {
		return fmt.Errorf("failed to validate OTel options: OTLP timeout must be non-negative, got %s", opts.OTLPTimeout)
	}
	if opts.BatchScheduleDelay < 0 {
		return fmt.Errorf("failed to validate OTel options: batch schedule delay must be non-negative, got %s", opts.BatchScheduleDelay)
	}
	if opts.BatchExportTimeout < 0 {
		return fmt.Errorf("failed to validate OTel options: batch export timeout must be non-negative, got %s", opts.BatchExportTimeout)
	}
	if opts.BatchMaxExportBatchSize < 0 {
		return fmt.Errorf(
			"failed to validate OTel options: batch max export batch size must be non-negative, got %d",
			opts.BatchMaxExportBatchSize,
		)
	}
	if opts.BatchMaxQueueSize < 0 {
		return fmt.Errorf(
			"failed to validate OTel options: batch max queue size must be non-negative, got %d",
			opts.BatchMaxQueueSize,
		)
	}
	if opts.GRPCMaxCallRecvMsgSize < 0 {
		return fmt.Errorf(
			"failed to validate OTel options: gRPC max call recv msg size must be non-negative, got %d",
			opts.GRPCMaxCallRecvMsgSize,
		)
	}
	if opts.GRPCMaxCallSendMsgSize < 0 {
		return fmt.Errorf(
			"failed to validate OTel options: gRPC max call send msg size must be non-negative, got %d",
			opts.GRPCMaxCallSendMsgSize,
		)
	}
	return nil
}

func (opts *Options) toResources(ctx context.Context) (*resource.Resource, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	resOpts := make([]resource.Option, 0, 7)
	if opts.loadedFromEnv {
		// Defaults first, then OTEL_RESOURCE_ATTRIBUTES / OTEL_SERVICE_NAME, then explicit OTEL_SERVICE_* overrides.
		resOpts = append(resOpts,
			resource.WithDetectors(NewServiceAttributesDetector(*opts, os.Hostname)),
			resource.WithFromEnv(),
		)
		if explicitAttrs := opts.explicitServiceAttributes(); len(explicitAttrs) > 0 {
			resOpts = append(resOpts, resource.WithAttributes(explicitAttrs...))
		}
	} else {
		// Programmatic Options take precedence over ambient environment resource attributes.
		resOpts = append(resOpts,
			resource.WithFromEnv(),
			resource.WithDetectors(NewServiceAttributesDetector(*opts, os.Hostname)),
		)
	}

	resOpts = append(resOpts,
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
		resource.WithOS(),
		resource.WithTelemetrySDK(),
	)

	res, err := resource.New(ctx, resOpts...)
	if err != nil {
		if res != nil && (errors.Is(err, resource.ErrPartialResource) || errors.Is(err, resource.ErrSchemaURLConflict)) {
			otel.Handle(err)
			return res, nil
		}
		return nil, err
	}
	return res, nil
}

func (opts *Options) explicitServiceAttributes() []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, 4)
	if opts.explicitServiceName {
		attrs = append(attrs, semconv.ServiceNameKey.String(strings.TrimSpace(opts.ServiceName)))
	}
	if opts.explicitServiceNS {
		attrs = append(attrs, semconv.ServiceNamespaceKey.String(strings.TrimSpace(opts.ServiceNamespace)))
	}
	if opts.explicitServiceID {
		attrs = append(attrs, semconv.ServiceInstanceIDKey.String(strings.TrimSpace(opts.ServiceInstanceID)))
	}
	if opts.explicitServiceVersion {
		attrs = append(attrs, semconv.ServiceVersionKey.String(strings.TrimSpace(opts.ServiceVersion)))
	}
	return attrs
}
