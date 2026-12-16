package basic_otel_tracing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Trendyol/go-dcp"
	"github.com/Trendyol/go-dcp/config"
	"github.com/Trendyol/go-dcp/couchbase"
	"github.com/Trendyol/go-dcp/models"
	"github.com/Trendyol/go-dcp/tracing"
	otelgodcp "github.com/Trendyol/otel-go-dcp"
	"github.com/couchbase/gocbcore/v10"
)

type jaegerV3TracesChunk struct {
	Result struct {
		ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
	} `json:"result"`
}

type otlpResourceSpans struct {
	Resource struct {
		Attributes []otlpKeyValue `json:"attributes"`
	} `json:"resource"`
	ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
}

type otlpScopeSpans struct {
	Scope struct {
		Name string `json:"name"`
	} `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type otlpSpan struct {
	TraceID      string         `json:"traceId"`
	SpanID       string         `json:"spanId"`
	ParentSpanID string         `json:"parentSpanId"`
	Name         string         `json:"name"`
	Attributes   []otlpKeyValue `json:"attributes"`
}

type otlpKeyValue struct {
	Key   string `json:"key"`
	Value struct {
		StringValue *string `json:"stringValue"`
		IntValue    *string `json:"intValue"`
	} `json:"value"`
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func newDCPConfig(groupName string) *config.Dcp {
	c := &config.Dcp{
		Hosts:      []string{envOrDefault("CB_HOST", "localhost:8091")},
		Username:   envOrDefault("CB_USERNAME", "user"),
		Password:   envOrDefault("CB_PASSWORD", "password"),
		BucketName: envOrDefault("CB_BUCKET", "dcp-test"),
		Metadata: config.Metadata{
			Type: config.MetadataTypeNoop,
		},
		Dcp: config.ExternalDcp{
			Group: config.DCPGroup{
				Name: groupName,
				Membership: config.DCPGroupMembership{
					RebalanceDelay: time.Second,
				},
			},
		},
	}
	c.ApplyDefaults()
	return c
}

func waitForJaeger(t *testing.T, jaegerURL string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	endpoint := strings.TrimRight(jaegerURL, "/") + "/api/v3/services"
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(endpoint)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("Jaeger v3 query API at %s did not become ready", endpoint)
}

func insertTestDocs(t *testing.T, c *config.Dcp, prefix string, count int) {
	t.Helper()

	client := couchbase.NewClient(c)
	if err := client.Connect(); err != nil {
		t.Fatalf("couchbase Connect() error = %v", err)
	}
	defer client.Close()

	var (
		wg      sync.WaitGroup
		errOnce sync.Once
		first   error
	)
	sem := make(chan struct{}, 32)

	for i := range count {
		wg.Add(1)
		sem <- struct{}{}
		go func(id int) {
			defer wg.Done()
			defer func() { <-sem }()

			ch := make(chan error, 1)
			opm := couchbase.NewAsyncOp(context.Background())
			key := fmt.Sprintf("%s_%04d", prefix, id)
			val := fmt.Sprintf(`{"id":%d,"prefix":%q}`, id, prefix)

			op, err := client.GetAgent().Set(gocbcore.SetOptions{
				Key:           []byte(key),
				Value:         []byte(val),
				Deadline:      time.Now().Add(5 * time.Second),
				RetryStrategy: gocbcore.NewBestEffortRetryStrategy(nil),
			}, func(_ *gocbcore.StoreResult, storeErr error) {
				opm.Resolve()
				ch <- storeErr
			})
			if waitErr := opm.Wait(op, err); waitErr != nil {
				errOnce.Do(func() { first = waitErr })
				return
			}
			if storeErr := <-ch; storeErr != nil {
				errOnce.Do(func() { first = storeErr })
			}
		}(i)
	}

	wg.Wait()
	if first != nil {
		t.Fatalf("insertTestDocs() failed: %v", first)
	}
}

func emitListenerTraces(ctx *models.ListenerContext) {
	lt1 := ctx.ListenerTracerComponent.InitializeListenerTrace("test1", map[string]any{})
	lt11 := ctx.ListenerTracerComponent.CreateListenerTrace(lt1, "test1-1", map[string]any{})
	lt11.Finish()
	lt12 := ctx.ListenerTracerComponent.CreateListenerTrace(lt1, "test1-2", map[string]any{
		"test1-2": "This is a test metadata",
	})
	lt121 := ctx.ListenerTracerComponent.CreateListenerTrace(lt12, "test1-2-1", map[string]any{})
	lt121.Finish()
	lt12.Finish()
	lt1.Finish()
}

func fetchJaegerResourceSpans(
	jaegerURL, serviceName, operation string,
	startMin time.Time,
) ([]otlpResourceSpans, error) {
	params := url.Values{}
	params.Set("query.service_name", serviceName)
	params.Set("query.start_time_min", startMin.UTC().Format(time.RFC3339))
	params.Set("query.start_time_max", time.Now().UTC().Add(2*time.Minute).Format(time.RFC3339))
	params.Set("query.num_traces", "200")
	if operation != "" {
		params.Set("query.operation_name", operation)
	}

	endpoint := fmt.Sprintf("%s/api/v3/traces?%s", strings.TrimRight(jaegerURL, "/"), params.Encode())
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(endpoint)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("GET %s status=%d body=%s", endpoint, resp.StatusCode, string(body))
	}

	var all []otlpResourceSpans
	dec := json.NewDecoder(resp.Body)
	for {
		var chunk jaegerV3TracesChunk
		if err := dec.Decode(&chunk); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode Jaeger v3 response: %w", err)
		}
		all = append(all, chunk.Result.ResourceSpans...)
	}
	return all, nil
}

func findAttr(attrs []otlpKeyValue, key string) (otlpKeyValue, bool) {
	for _, attr := range attrs {
		if attr.Key == key {
			return attr, true
		}
	}
	return otlpKeyValue{}, false
}

func TestDcpWithTraces(t *testing.T) {
	jaegerURL := envOrDefault("JAEGER_QUERY_URL", "http://localhost:16686")
	serviceName := envOrDefault("OTEL_SERVICE_NAME", otelgodcp.DefaultServiceName)
	queryStart := time.Now().Add(-1 * time.Minute)

	waitForJaeger(t, jaegerURL)

	if otelgodcp.TracerProvider() == nil {
		t.Fatal("expected otel-go-dcp init() to register a TracerProvider")
	}

	const docCount = 100
	prefix := fmt.Sprintf("otel_e2e_%d", time.Now().UnixNano())
	cfg := newDCPConfig("otel-integration-group")

	var (
		received atomic.Int32
		done     = make(chan struct{}, 1)
	)

	dcpClient, err := dcp.NewDcp(cfg, func(ctx *models.ListenerContext) {
		mut, ok := ctx.Event.(models.DcpMutation)
		if !ok {
			ctx.Ack()
			return
		}
		if strings.HasPrefix(string(mut.Key), prefix) {
			emitListenerTraces(ctx)
			if int(received.Add(1)) == docCount {
				select {
				case done <- struct{}{}:
				default:
				}
			}
		}
		ctx.Ack()
	})
	if err != nil {
		t.Fatalf("dcp.NewDcp() error = %v", err)
	}

	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		dcpClient.Start()
	}()

	select {
	case <-dcpClient.WaitUntilReady():
	case <-time.After(30 * time.Second):
		dcpClient.Close()
		t.Fatal("timed out waiting for go-dcp to become ready")
	}

	insertTestDocs(t, cfg, prefix, docCount)

	select {
	case <-done:
	case <-time.After(45 * time.Second):
		dcpClient.Close()
		t.Fatalf("timed out waiting for %d mutations (got %d)", docCount, received.Load())
	}

	dcpClient.Close()
	<-startDone

	// Also exercise the modernized batch-connector pattern (zero RequestSpanContext with nil RefCtx).
	tc := tracing.NewTracerComponent()
	if tc.IsNoop() {
		t.Fatal("expected non-noop TracerComponent after otel-go-dcp init()")
	}
	for range 20 {
		batchSpan := tc.NewListenerTracerComponent(tracing.RequestSpanContext{}).
			InitializeListenerTrace("batch.flush", map[string]any{"batch.size": docCount})
		batchSpan.Finish()
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := otelgodcp.ForceFlush(flushCtx); err != nil {
		t.Fatalf("otelgodcp.ForceFlush() error = %v", err)
	}

	var (
		foundHierarchy bool
		foundIntVBID   bool
		foundBatchSpan bool
		foundInstance  bool
		foundScope     bool
		lastQueryErr   error
	)

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resourceSpans, queryErr := fetchJaegerResourceSpans(jaegerURL, serviceName, "", queryStart)
		if queryErr != nil {
			lastQueryErr = queryErr
			time.Sleep(500 * time.Millisecond)
			continue
		}
		lastQueryErr = nil
		tracesByID := make(map[string]map[string]otlpSpan)

		for _, rs := range resourceSpans {
			if attr, ok := findAttr(rs.Resource.Attributes, "service.instance.id"); ok &&
				attr.Value.StringValue != nil && *attr.Value.StringValue != "" {
				foundInstance = true
			}
			for _, ss := range rs.ScopeSpans {
				if ss.Scope.Name == otelgodcp.InstrumentationName {
					foundScope = true
				}
				for _, sp := range ss.Spans {
					if attr, ok := findAttr(sp.Attributes, "vb_id"); ok && attr.Value.IntValue != nil {
						foundIntVBID = true
					}
					byOp := tracesByID[sp.TraceID]
					if byOp == nil {
						byOp = make(map[string]otlpSpan)
						tracesByID[sp.TraceID] = byOp
					}
					byOp[sp.Name] = sp
				}
			}
		}

		for _, byOp := range tracesByID {
			sp1, ok1 := byOp["test1"]
			sp11, ok11 := byOp["test1-1"]
			sp12, ok12 := byOp["test1-2"]
			sp121, ok121 := byOp["test1-2-1"]
			if ok1 && ok11 && ok12 && ok121 {
				meta, hasMeta := findAttr(sp12.Attributes, "test1-2")
				if hasMeta && meta.Value.StringValue != nil && *meta.Value.StringValue == "This is a test metadata" &&
					sp11.ParentSpanID == sp1.SpanID &&
					sp12.ParentSpanID == sp1.SpanID &&
					sp121.ParentSpanID == sp12.SpanID {
					foundHierarchy = true
				}
			}
		}

		if !foundBatchSpan {
			batchRS, batchErr := fetchJaegerResourceSpans(jaegerURL, serviceName, "batch.flush", queryStart)
			if batchErr != nil {
				lastQueryErr = batchErr
			} else {
				for _, rs := range batchRS {
					for _, ss := range rs.ScopeSpans {
						for _, sp := range ss.Spans {
							if sp.Name == "batch.flush" {
								if attr, ok := findAttr(sp.Attributes, "batch.size"); ok && attr.Value.IntValue != nil {
									foundBatchSpan = true
								}
							}
						}
					}
				}
			}
		}

		if foundHierarchy && foundIntVBID && foundBatchSpan && foundInstance && foundScope {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	if lastQueryErr != nil {
		t.Logf("last Jaeger query error before deadline: %v", lastQueryErr)
	}

	if !foundHierarchy {
		t.Error("expected parent-child listener trace hierarchy (test1 -> test1-1, test1-2 -> test1-2-1) in Jaeger")
	}
	if !foundIntVBID {
		t.Error("expected DCP observer span with integer (intValue) vb_id attribute in Jaeger")
	}
	if !foundBatchSpan {
		t.Error("expected batch.flush span with nil RefCtx root and intValue batch.size attribute in Jaeger")
	}
	if !foundInstance {
		t.Error("expected non-empty service.instance.id resource attribute in Jaeger")
	}
	if !foundScope {
		t.Errorf("expected instrumentation scope %q in Jaeger", otelgodcp.InstrumentationName)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := otelgodcp.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("otelgodcp.Shutdown() error = %v", err)
	}
}
