# Observability

<!-- TOC -->

- [Observability](#observability)
  - [Logs](#logs)
  - [Metrics](#metrics)
  - [Traces](#traces)

<!-- TOC -->

seetok exposes endpoints you can plug into your own stack; it ships no compose file or dashboards (decision D9).

## Logs

`log/slog`, JSON by default (`--log-format text`), level `error` by default (`--log-level info` for more). Where they go:

| How seetok runs | Logs |
|-----------------|------|
| On a host (every command, background or not) | `/tmp/seetok.log` |
| In a container (Docker image, Colima) | stdout: `docker logs seetok` |
| `--log-file`, `SEETOK_LOG_FILE` or `log_file:` in `seetok.yaml` (in this order of precedence) | that file, also in a container |

The log file is created `0600` and rotated to `.1` above 10 MiB when seetok starts. Because `/tmp` is shared, seetok only writes to a regular file that belongs to you: a symbolic link or FIFO is refused. If the default `/tmp/seetok.log` cannot be used (for example, another user on the same computer created it first), seetok logs to stderr and says so; set your own path with `--log-file`, `SEETOK_LOG_FILE` or `log_file`. A log file you set must be usable, or the command fails.

 Fields: `time`, `level`, `msg`, `component`, `snapshot_id`, `source_id`. Logs never contain content or the session token; paths appear only at `debug`, with your home as `~`.

## Metrics

`GET /metrics` (Prometheus text 0.0.4). On the main listener it needs the session token, as `X-Seetok-Token` or `Authorization: Bearer <token>` for scrapers (use `--token-file` for a fixed token). `--metrics-listen` serves it on a separate address without the token; seetok logs a warning when you use it. No `project` or `session` labels (cardinality and privacy).

| Metric | Type | Labels |
|--------|------|--------|
| `seetok_build_info` | gauge | `version`, `commit`, `goversion` |
| `seetok_collect_runs_total` | counter | `trigger`, `status` |
| `seetok_collect_duration_seconds` | histogram | |
| `seetok_collect_records_total` | counter | `tool`, `result` (`new`, `updated`, `duplicate`, `skipped`) |
| `seetok_collect_skipped_total` | counter | `tool`, `reason` |
| `seetok_source_status` | gauge 0/1 | `tool`, `status` |
| `seetok_source_bytes_read_total` | counter | `tool` |
| `seetok_usage_tokens_total` | gauge (from the catalog, cached 30 s) | `tool`, `provider`, `model`, `type` |
| `seetok_usage_cost_usd_total` | gauge | `tool`, `provider`, `model` |
| `seetok_price_unknown_models` | gauge | |
| `seetok_http_requests_total` | counter | `route`, `method`, `code` |
| `seetok_http_request_duration_seconds` | histogram | `route` |

## Traces

Not part of 1.0.0: there is no tracing code and `OTEL_*` variables are ignored. Collection and request durations are in the histograms above and in the logs.
