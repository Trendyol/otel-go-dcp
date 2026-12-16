package main

import (
	"context"
	"log"
	"time"

	"github.com/Trendyol/go-dcp"
	"github.com/Trendyol/go-dcp/models"
	"github.com/Trendyol/go-dcp/tracing"
	otelgodcp "github.com/Trendyol/otel-go-dcp"
)

// Run with OTEL_SDK_DISABLED=true so init() is skipped and Register configures the provider explicitly:
//
//	OTEL_SDK_DISABLED=true go run .
func main() {
	ctx := context.Background()

	opts := otelgodcp.DefaultOptions()
	opts.ServiceName = "otel-programmatic-example"
	opts.ServiceNamespace = "examples"
	opts.ServiceVersion = "1.0.0"
	opts.OTLPEndpoint = "http://localhost:4317"
	opts.TraceSamplingProbability = 1.0
	opts.BatchMaxExportBatchSize = 1024
	opts.BatchMaxQueueSize = 4096
	opts.BatchScheduleDelay = time.Second
	opts.GRPCMaxCallRecvMsgSize = 16 * 1024 * 1024
	opts.GRPCMaxCallSendMsgSize = 16 * 1024 * 1024

	if otelgodcp.TracerProvider() == nil {
		if _, err := otelgodcp.Register(ctx, opts); err != nil {
			panic(err)
		}
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := otelgodcp.Shutdown(shutdownCtx); err != nil {
			log.Printf("otel shutdown error: %v", err)
		}
	}()

	tc := tracing.NewTracerComponent()
	batchCfg := models.BatchConfig{
		MaxEvents:     500,
		FlushInterval: time.Second,
		AutoAck:       true,
	}

	dcpClient, err := dcp.NewBatchDcp("config.yml", batchCfg, func(batch *models.Batch) error {
		span := tc.NewListenerTracerComponent(tracing.RequestSpanContext{}).
			InitializeListenerTrace("batch.flush", map[string]any{
				"batch.size": len(batch.Items),
			})
		defer span.Finish()

		log.Printf("processed batch of %d events", len(batch.Items))
		return nil
	})
	if err != nil {
		panic(err)
	}

	defer dcpClient.Close()
	dcpClient.Start()
}
