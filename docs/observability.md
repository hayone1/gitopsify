# Observability

gitopsify sends OpenTelemetry traces, metrics and logs when the standard
`OTEL_*` environment variables are set. This works for `gitopsify server` (and
the Helm chart), `gitopsify ui` and every CLI command. It is disabled by
default.

The server also has Prometheus metrics on `/metrics`. See the
[web UI docs](web-ui.md#monitoring).

## Enabling OpenTelemetry

Set the OTLP/HTTP endpoint of your collector:

```sh
export OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector.observability:4318
gitopsify scan
```

With the Helm chart:

```yaml
opentelemetry:
  endpoint: http://opentelemetry-collector.observability:4318
```

The chart also adds the pod's name and namespace and the name of the Deployment
as resource attributes (`k8s.pod.name`, `k8s.namespace.name`,
`k8s.deployment.name`, `service.instance.id`).

You can set other variables in `opentelemetry.env`. Set variables that contain
credentials, such as an `Authorization` header in `OTEL_EXPORTER_OTLP_HEADERS`,
in `extraEnv` and read them from a Secret.

| Variable | Description |
|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | The collector's address for all signals (`http://host:4318`) |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `..._METRICS_ENDPOINT`, `..._LOGS_ENDPOINT` | The endpoint for one signal, as a full URL with `/v1/traces` and so on. If you only set one of these, only that signal is sent |
| `OTEL_TRACES_EXPORTER`, `OTEL_METRICS_EXPORTER`, `OTEL_LOGS_EXPORTER` | `otlp` or `none` |
| `OTEL_EXPORTER_OTLP_HEADERS` | Headers for the collector, such as `Authorization=Bearer ...` |
| `OTEL_EXPORTER_OTLP_CERTIFICATE`, `OTEL_EXPORTER_OTLP_COMPRESSION`, `OTEL_EXPORTER_OTLP_TIMEOUT` | The TLS CA, the compression (`gzip`) and the timeout |
| `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` | The `service.name` and other attributes. The default name is `gitopsify-server` for the server and `gitopsify` otherwise |
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | Sampling, for example `parentbased_traceidratio` and `0.1` |
| `OTEL_METRIC_EXPORT_INTERVAL` | Milliseconds between metric exports (default 60000) |
| `OTEL_SDK_DISABLED` | Set to `true` to turn everything off |

gitopsify sends OTLP over HTTP (`http/protobuf`), which is the default in the
OpenTelemetry specification. Collectors receive it on port 4318. If
`OTEL_EXPORTER_OTLP_PROTOCOL` is set to `grpc` or any other protocol, gitopsify
prints a warning at startup and does not send anything.

If you set an exporter or protocol that gitopsify does not support for one
signal, that signal is turned off with a warning. The other signals are still
sent.

## Collected data

### Traces

The server creates one span for each API request. It is named after the route,
such as `GET /api/v1/runs/{id}`. The `gitopsify.request.id` attribute is the same
ID as in the `X-Request-Id` header and in the log line of the request. Requests
for the UI's files, the probes and `/metrics` are not traced.

If a request has a `traceparent` header, its trace is only continued if the
request comes from a trusted proxy (`spec.trustedProxies`). For all other
requests, the server starts a new trace and links it to the client's trace.

Each run has a span named `run scan`, `run migrate` or `run export`. It is a child
of the request that started the run.

* The attributes are `gitopsify.run.id`, `gitopsify.run.type`,
  `gitopsify.cluster` or `gitopsify.tool`, and `gitopsify.run.status`.
* A `started` event shows when the run left the queue.
* Failed and canceled runs have an error status with the reason.

Each Kubernetes API call has a client span, in both the CLI and the server.

Each CLI command has one span, for example `gitopsify scan`. The command's
Kubernetes API calls are its children.

### Metrics

| Metric | Description |
|---|---|
| `http.server.request.duration` and the other `http.server.*` metrics | Requests by route |
| `gitopsify.runs` | Finished runs, by `gitopsify.run.type` and `gitopsify.run.status` |
| `gitopsify.runs.active` | Runs that are queued or in progress |
| `gitopsify.logins` | Sign-ins, by `gitopsify.login.outcome` |
| `go.memory.used`, `go.goroutine.count` and others | Go runtime metrics |

Request metrics are recorded by route, method and status. `server.address` and
`server.port` are removed because they come from the client's `Host` header, and
clients could use them to create any number of metrics.

The live log of a run (`GET /api/v1/runs/{id}/events`) is one long request, so
the duration percentiles of that route are high.

### Logs

The server's log lines (requests, warnings and errors) are sent as OTLP log
records. Request lines and errors from a run include their trace and span. The
same lines on stderr have `trace_id` and `span_id` fields, so you can find the
trace for a log line.

`gitopsify ui` only prints warnings in the terminal, but its request lines are
also sent to the collector.

The log of a run is not sent. It is stored with the run, and you can read it in
the UI and the API. The audit log is also stored separately. See the
[web UI docs](web-ui.md#audit-log).

## Personal data

The collector receives personal data, so protect it in the same way as your logs:

* Request spans contain the client's address and user agent. The address is the
  same one that the audit log records, and it is only read from headers set by
  trusted proxies.
* Request log records contain the user name and address, like the log on stderr.

Spans also contain routes, run IDs, and the names of clusters and tools. The URLs
of Kubernetes API calls contain namespaces and object names. Spans do not contain
query strings (which can have sign-in codes), request bodies or Secret values.

## CLI commands

Before a CLI command exits, it waits up to five seconds for the remaining data to
be sent. It exits earlier if the collector responds. Press Ctrl-C a second time to
stop waiting. Shell completion and help never start telemetry.

## Why OpenTelemetry is built in

There are two ways to instrument Go programs without changing their code: an eBPF
agent (OBI) and compile-time instrumentation (otelc).

* OBI needs root or extra Linux capabilities next to the pod, which the chart does
  not grant.
* Spans from otelc do not contain routes, and it does not send logs.

The built-in instrumentation uses the same `OTEL_*` variables and does not need any
privileges. It does nothing until you enable it.
