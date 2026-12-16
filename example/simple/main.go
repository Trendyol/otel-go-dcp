package main

import (
	"context"
	"log"
	"time"

	"github.com/Trendyol/go-dcp"
	"github.com/Trendyol/go-dcp/models"
	otelgodcp "github.com/Trendyol/otel-go-dcp"
)

func main() {
	// Importing otel-go-dcp automatically initializes and registers the OpenTelemetry
	// tracer from OTEL_* environment variables (unless OTEL_SDK_DISABLED=true).
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := otelgodcp.Shutdown(ctx); err != nil {
			log.Printf("otel shutdown error: %v", err)
		}
	}()

	dcpClient, err := dcp.NewDcp("config.yml", func(ctx *models.ListenerContext) {
		switch e := ctx.Event.(type) {
		case models.DcpMutation:
			root := ctx.ListenerTracerComponent.InitializeListenerTrace("process.mutation", map[string]any{
				"doc.key":  string(e.Key),
				"doc.size": len(e.Value),
			})
			child := root.CreateChildTrace("downstream.write", map[string]any{
				"collection": e.CollectionName,
			})
			child.Finish()
			root.Finish()
		case models.DcpDeletion:
			span := ctx.ListenerTracerComponent.InitializeListenerTrace("process.deletion", map[string]any{
				"doc.key": string(e.Key),
			})
			span.Finish()
		}
		ctx.Ack()
	})
	if err != nil {
		panic(err)
	}

	defer dcpClient.Close()
	dcpClient.Start()
}
