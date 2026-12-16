# otel-go-dcp

[![Build](https://github.com/Trendyol/otel-go-dcp/actions/workflows/build.yml/badge.svg)](https://github.com/Trendyol/otel-go-dcp/actions/workflows/build.yml)
[![Integration](https://github.com/Trendyol/otel-go-dcp/actions/workflows/integration.yml/badge.svg)](https://github.com/Trendyol/otel-go-dcp/actions/workflows/integration.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Trendyol/otel-go-dcp/badge)](https://scorecard.dev/viewer/?uri=github.com/Trendyol/otel-go-dcp)
[![Coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/Trendyol/otel-go-dcp/badges/coverage.json)](https://github.com/Trendyol/otel-go-dcp/actions/workflows/build.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/Trendyol/otel-go-dcp.svg)](https://pkg.go.dev/github.com/Trendyol/otel-go-dcp)

`otel-go-dcp` provides an OpenTelemetry (`OTLP/gRPC`) distributed tracing integration for [`Trendyol/go-dcp`](https://github.com/Trendyol/go-dcp) and all `go-dcp-*` connectors.

## Features

- Drop-in blank import (`_ "github.com/Trendyol/otel-go-dcp"`) that registers an OpenTelemetry tracer with `go-dcp` and sets W3C `TraceContext` + `Baggage` propagation.
- Programmatic lifecycle control (`Register`, `NewTracerProvider`, `TracerProvider`, `ForceFlush`, `Shutdown`) and `OTEL_SDK_DISABLED=true` kill switch.
- Low-overhead hot path: unsampled spans return `Drop` (avoiding recording/serialization cost), non-recording spans short-circuit `SetAttribute`/`AddEvent`, and primitive DCP attributes (such as `uint16` `vb_id`) are encoded natively without JSON reflection.
- Full configuration for `BatchSpanProcessor` sizing (`OTEL_BSP_*`), gRPC send/receive message size limits, signal-specific `OTEL_EXPORTER_OTLP_TRACES_*` overrides, and TLS (`TLS 1.2+`).

## Installation

```sh
go get github.com/Trendyol/otel-go-dcp
```

## Usage

### Blank Import (Auto-Registration)

Import `otel-go-dcp` anonymously to initialize from environment variables and register with `go-dcp`, and flush buffered spans during graceful shutdown:

```go
package main

import (
	"context"
	"time"

	otelgodcp "github.com/Trendyol/otel-go-dcp"
)

func main() {
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = otelgodcp.Shutdown(ctx)
	}()

	// Start go-dcp or any go-dcp-* connector...
}
```

If you do not need explicit shutdown hooks, a blank import alone still works:

```go
import _ "github.com/Trendyol/otel-go-dcp"
```

### Programmatic Initialization

Set `OTEL_SDK_DISABLED=true` (so `init()` is skipped) and configure explicitly:

```go
opts := otelgodcp.DefaultOptions()
opts.ServiceName = "my-dcp-connector"
opts.OTLPEndpoint = "otel-collector:4317"
opts.BatchMaxExportBatchSize = 1024
opts.BatchMaxQueueSize = 4096
opts.GRPCMaxCallSendMsgSize = 16 * 1024 * 1024
opts.GRPCMaxCallRecvMsgSize = 16 * 1024 * 1024

if _, err := otelgodcp.Register(ctx, opts); err != nil {
	return err
}
defer otelgodcp.Shutdown(context.Background())
```

## Environment Variables

Signal-specific `OTEL_EXPORTER_OTLP_TRACES_*` variables (`_ENDPOINT`, `_HEADERS`, `_COMPRESSION`, `_TIMEOUT`, `_INSECURE`) override their generic `OTEL_EXPORTER_OTLP_*` counterparts when set. Duration variables accept both Go durations (e.g. `5s`, `250ms`) and OpenTelemetry millisecond integers (e.g. `5000`).

| Variable Name | Description | Type | Default | Example |
| --- | --- | --- | --- | --- |
| `OTEL_SDK_DISABLED` | Disable automatic initialization in `init()` | `bool` | `false` | `true` |
| `OTEL_SERVICE_NAME` | Service name (`service.name`) | `string` | `otel-go-dcp` | `my-connector` |
| `OTEL_SERVICE_NAMESPACE` | Service namespace (`service.namespace`) | `string` | `otel-go-dcp` | `search` |
| `OTEL_SERVICE_INSTANCE_ID` | Service instance ID (`service.instance.id`); falls back to `os.Hostname()` then `N/A` | `string` | `os.Hostname()` | `pod-0` |
| `OTEL_SERVICE_VERSION` | Service version (`service.version`) | `string` | `N/A` | `1.4.5` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP gRPC endpoint (`http://`, `https://`, or bare `host:port`, which defaults to plaintext) | `string` | `http://localhost:4317` | `https://collector:4317` |
| `OTEL_EXPORTER_OTLP_INSECURE` | Override TLS (`true` disables TLS, `false` enforces TLS 1.2+); when unset, `https://` uses TLS and `http://` or bare `host:port` uses plaintext | `bool` | auto | `false` |
| `OTEL_EXPORTER_OTLP_HEADERS` | Comma-separated `key=value` metadata headers (percent-decoded per OTel spec) | `string` | | `Authorization=Bearer%20tok,x-env=prod` |
| `OTEL_EXPORTER_OTLP_COMPRESSION` | gRPC compression (`gzip` or `none`) | `string` | `gzip` | `none` |
| `OTEL_EXPORTER_OTLP_TIMEOUT` | Export RPC timeout | `duration` / `ms` | `10s` | `5s` or `5000` |
| `OTEL_EXPORTER_OTLP_GRPC_MAX_RECV_MSG_SIZE` | Max gRPC receive message size in bytes (`0` uses gRPC default 4 MiB) | `int` | `0` | `16777216` |
| `OTEL_EXPORTER_OTLP_GRPC_MAX_SEND_MSG_SIZE` | Max gRPC send message size in bytes (`0` uses gRPC default) | `int` | `0` | `16777216` |
| `OTEL_TRACES_SAMPLER` | Sampler (`parentbased_traceidratio`, `traceidratio`, `always_on`, `always_off`, `parentbased_always_on`, `parentbased_always_off`) | `string` | `parentbased_traceidratio` | `traceidratio` |
| `OTEL_TRACES_SAMPLER_ARG` | Sampling ratio in `[0, 1]` | `float` | `0.1` | `0.25` |
| `OTEL_BSP_MAX_EXPORT_BATCH_SIZE` | Max spans exported per batch (must be `<= OTEL_BSP_MAX_QUEUE_SIZE`) | `int` | `512` | `1024` |
| `OTEL_BSP_MAX_QUEUE_SIZE` | Max buffered spans in batch queue | `int` | `2048` | `4096` |
| `OTEL_BSP_SCHEDULE_DELAY` | Delay between consecutive batch exports | `duration` / `ms` | `5s` | `1s` or `1000` |
| `OTEL_BSP_EXPORT_TIMEOUT` | Max time allowed for a batch export | `duration` / `ms` | `30s` | `15s` or `15000` |
| `OTEL_BSP_BLOCKING` | Block span `End()` instead of dropping when the batch queue is full | `bool` | `false` | `true` |

## Examples

- [`example/simple`](example/simple): auto-registered `go-dcp` listener with parent/child traces and graceful `otelgodcp.Shutdown`.
- [`example/programmatic`](example/programmatic): explicit `otelgodcp.Register` (with `OTEL_SDK_DISABLED=true`, batch sizing, and gRPC message size limits) paired with `dcp.NewBatchDcp`.

## Development & Testing

```sh
# Unit tests (with race detector)
make test

# Lint, formatting, and example builds
make lint
make fmt
make build-examples

# Live integration tests (Couchbase 8.0.4 + Jaeger v2)
make compose
make test-integration
make compose-down
```

## Contributing

Contributions are welcome! Please open an issue or submit a pull request for any improvements or bug fixes.

## License

This project is licensed under the MIT License. See the [LICENSE](LICENSE) file for details.
