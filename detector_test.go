package otelgodcp

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

func TestServiceAttributesDetector_Detect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		opts           Options
		hostnameFn     func() (string, error)
		wantErr        bool
		wantName       string
		wantNamespace  string
		wantInstanceID string
		wantVersion    string
	}{
		{
			name: "all explicit values trimmed",
			opts: Options{
				ServiceName:       " my-svc ",
				ServiceNamespace:  " my-ns ",
				ServiceInstanceID: " pod-42 ",
				ServiceVersion:    " 2.1.0 ",
			},
			hostnameFn:     func() (string, error) { return "ignored-host", nil },
			wantName:       "my-svc",
			wantNamespace:  "my-ns",
			wantInstanceID: "pod-42",
			wantVersion:    "2.1.0",
		},
		{
			name: "blank instance ID falls back to hostname",
			opts: Options{
				ServiceName: "my-svc",
			},
			hostnameFn:     func() (string, error) { return "worker-node-7", nil },
			wantName:       "my-svc",
			wantNamespace:  NotAvailable,
			wantInstanceID: "worker-node-7",
			wantVersion:    NotAvailable,
		},
		{
			name: "hostname error falls back to N/A",
			opts: Options{
				ServiceName: "my-svc",
			},
			hostnameFn:     func() (string, error) { return "", errors.New("hostname unavailable") },
			wantName:       "my-svc",
			wantNamespace:  NotAvailable,
			wantInstanceID: NotAvailable,
			wantVersion:    NotAvailable,
		},
		{
			name: "nil hostname detector falls back to N/A",
			opts: Options{
				ServiceName: "my-svc",
			},
			hostnameFn:     nil,
			wantName:       "my-svc",
			wantNamespace:  NotAvailable,
			wantInstanceID: NotAvailable,
			wantVersion:    NotAvailable,
		},
		{
			name: "empty service name returns error",
			opts: Options{
				ServiceName: "   ",
			},
			hostnameFn: func() (string, error) { return "host", nil },
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			det := NewServiceAttributesDetector(tc.opts, tc.hostnameFn)
			res, err := det.Detect(context.Background())
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Detect() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("Detect() unexpected error: %v", err)
			}

			attrs := make(map[attribute.Key]string, len(res.Attributes()))
			for _, kv := range res.Attributes() {
				attrs[kv.Key] = kv.Value.AsString()
			}
			if attrs[semconv.ServiceNameKey] != tc.wantName {
				t.Errorf("service.name = %q, want %q", attrs[semconv.ServiceNameKey], tc.wantName)
			}
			if attrs[semconv.ServiceNamespaceKey] != tc.wantNamespace {
				t.Errorf("service.namespace = %q, want %q", attrs[semconv.ServiceNamespaceKey], tc.wantNamespace)
			}
			if attrs[semconv.ServiceInstanceIDKey] != tc.wantInstanceID {
				t.Errorf("service.instance.id = %q, want %q", attrs[semconv.ServiceInstanceIDKey], tc.wantInstanceID)
			}
			if attrs[semconv.ServiceVersionKey] != tc.wantVersion {
				t.Errorf("service.version = %q, want %q", attrs[semconv.ServiceVersionKey], tc.wantVersion)
			}
		})
	}
}
