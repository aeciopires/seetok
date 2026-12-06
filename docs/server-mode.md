# Server mode

<!-- TOC -->

- [Server mode](#server-mode)
  - [watch and serve](#watch-and-serve)
  - [Session token](#session-token)
  - [API](#api)
  - [Beyond loopback](#beyond-loopback)

<!-- TOC -->

## watch and serve

- `seetok` (same as `seetok watch`): collects at startup, every `--refresh-interval` and on **Refresh now**; one writer at a time.
- `seetok serve`: opens an existing catalog read-only and never collects (for example a catalog copied from another machine, or the Docker image).

Both bind `127.0.0.1:8742` by default and print `Dashboard: <url>#token=<token>` once the listener is ready.

## Session token

Like Jupyter Notebook, seetok creates a random session token (32 bytes, hex) at every start and prints it in the URL **fragment**, so the browser never sends it in a request line, it never reaches access logs and it never leaks through `Referer`. The page moves it to `sessionStorage` (this tab only), removes it from the address bar and sends it as `X-Seetok-Token` on every API request. Without it the page shows "Session token required".

- Every route except `/`, `/app/{asset}`, `/healthz` and `/readyz` needs the token; a missing or wrong token gets `401` with no detail.
- `/metrics` also accepts `Authorization: Bearer <token>` for scrapers, or use `--metrics-listen` for a separate address without the token (logged as a warning).
- `--token-file <path>` (or `SEETOK_TOKEN_FILE`) uses a fixed token read once from a file (at least 32 characters), for example in Docker.
- The token is stored in `instance.json` (`0600`) so a second `seetok` can print the running address.

## API

JSON, `GET` unless stated. Filters: `from`, `to` (`YYYY-MM-DD` in the timezone, or RFC 3339), `tz`, `tool`, `provider`, `model`, `project` (comma lists), `project_names`.

| Route | Purpose |
|-------|---------|
| `/healthz`, `/readyz` | liveness, catalog ready |
| `/metrics` | Prometheus text |
| `/api/v1/version` | build info |
| `/api/v1/tools` | brick descriptors (names, icons, capabilities, empty states, colors) |
| `/api/v1/status` | mode, refresh interval, last/next collection, running snapshot, sources |
| `/api/v1/summary` | totals, cost, unpriced/partial counts, burn rate |
| `/api/v1/timeseries` | `granularity=hour\|day\|week\|month`, `group_by=tool\|provider\|model\|project` |
| `/api/v1/breakdown` | `dimension=tool\|provider\|model\|project` |
| `/api/v1/sessions` | `sort=start\|tokens\|cost\|duration`, `page`, `page_size` (≤ 500) |
| `/api/v1/sessions/{id}` | per-model totals and hourly series of one session |
| `/api/v1/models`, `/api/v1/sources`, `/api/v1/prices` | models with price status, sources with counters, effective price table |
| `/api/v1/dataset` | the dashboard dataset (same shape as the export payload) |
| `/api/v1/export` | `format=json\|html`, `project_names`, `anonymize=1` ([anonymized export](privacy.md#anonymized-exports)), download |
| `POST /api/v1/refresh` | watch only: `202` with the snapshot id, `409` while running, `429` within 10 s, `405` in serve mode |

Every request needs `X-Seetok-Token`. `POST` requests also need `Origin` equal to the served origin and the header `X-Seetok-Request: 1`.

## Beyond loopback

Every data route still requires the session token, but beyond loopback the token is the **only** access control, and plain HTTP carries it unencrypted over the network, where anyone who can capture the traffic can reuse it. The dashboard reveals project names and usage. When you listen on another address (`--listen 0.0.0.0:8742`), seetok logs a warning. Prefer an SSH tunnel to `127.0.0.1`; otherwise put it behind a TLS reverse proxy that authenticates users, and add the proxy's host name with `--allowed-hosts`.
