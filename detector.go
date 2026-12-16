package otelgodcp

import (
	"context"
	"errors"
	"strings"

	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const NotAvailable = "N/A"

type serviceAttributesDetector struct {
	hostnameDetector func() string
	opts             Options
}

// Detect returns a schemaless *resource.Resource describing the service identity attributes
// so it merges cleanly with any OpenTelemetry SDK semantic convention schema version.
func (s *serviceAttributesDetector) Detect(_ context.Context) (*resource.Resource, error) {
	serviceName := strings.TrimSpace(s.opts.ServiceName)
	if serviceName == "" {
		return nil, errors.New("failed to detect service information, couldn't find service name")
	}

	serviceNamespace := defaultIfBlank(s.opts.ServiceNamespace, NotAvailable)
	serviceVersion := defaultIfBlank(s.opts.ServiceVersion, NotAvailable)

	serviceInstanceID := strings.TrimSpace(s.opts.ServiceInstanceID)
	if serviceInstanceID == "" && s.hostnameDetector != nil {
		serviceInstanceID = strings.TrimSpace(s.hostnameDetector())
	}
	serviceInstanceID = defaultIfBlank(serviceInstanceID, NotAvailable)

	return resource.NewSchemaless(
		semconv.ServiceNameKey.String(serviceName),
		semconv.ServiceNamespaceKey.String(serviceNamespace),
		semconv.ServiceInstanceIDKey.String(serviceInstanceID),
		semconv.ServiceVersionKey.String(serviceVersion),
	), nil
}

func defaultIfBlank(value, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

// NewServiceAttributesDetector builds a resource.Detector for service identity attributes.
func NewServiceAttributesDetector(opts Options, hostnameDetector func() (string, error)) resource.Detector {
	return &serviceAttributesDetector{
		opts: opts,
		hostnameDetector: func() string {
			if hostnameDetector == nil {
				return ""
			}
			hostname, err := hostnameDetector()
			if err != nil {
				return ""
			}
			return hostname
		},
	}
}
