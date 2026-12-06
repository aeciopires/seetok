# How costs are estimated

<!-- TOC -->

- [How costs are estimated](#how-costs-are-estimated)
  - [The tariff sheet](#the-tariff-sheet)
  - [Where prices come from](#where-prices-come-from)
  - [The formula](#the-formula)
  - [Price status](#price-status)
  - [Your own prices: prices.yaml](#your-own-prices-pricesyaml)
  - [Currency](#currency)
  - [Commands](#commands)

<!-- TOC -->

## The tariff sheet

The price table is seetok's **tariff sheet**: cost per million tokens for each model, by token type. Costs are **estimates** at the providers' list prices; your real bill may differ (subscriptions, discounts, batch, credits).

## Where prices come from

Only the **project** reads the official pricing pages (decision D3). Dev-only fetcher bricks in `tools/pricefetch/` parse them in a weekly GitHub workflow (and `make prices-fetch`); when anything changed, the workflow opens a pull request that updates `internal/pricing/prices.yaml`, and the maintainer reviews it. Every entry carries its `source_url` and `retrieved_at`.

| Provider | Official page (read by the project, never by your machine) |
|----------|-------------------------------------------------------------|
| Anthropic | <https://platform.claude.com/docs/en/about-claude/pricing.md> |
| OpenAI | <https://developers.openai.com/api/docs/pricing.md> |
| Google | <https://ai.google.dev/gemini-api/docs/pricing.md.txt> |

The same file is embedded in the binary and published at <https://raw.githubusercontent.com/aeciopires/seetok/main/internal/pricing/prices.yaml>. Three layers, the highest wins:

```mermaid
flowchart BT
  E[embedded table, built into the binary] --> F[downloaded published table, checked every 30 days]
  F --> U[your prices.yaml]
```

- seetok checks the published table in the background at startup and on each refresh tick when the last check is older than 30 days (`pricing.refresh_interval`), with `If-None-Match` so an unchanged file is not downloaded again. A failure keeps the current table, is retried after 24 hours, and is shown in `doctor`, `prices show` and the UI.
- A downloaded table is used only if it is newer than the embedded one; it must parse with the strict schema, have positive prices and never be older than the table in use (no downgrade). It is capped at 2 MiB.
- When a price changes, the old price stays valid for events before the change date.
- When the table changes, stored events are repriced automatically.

## The formula

Per model call, in integer pico-USD (no floating point):

```text
input × in + billed_output × out + cache_read × cr + cache_write_5m × cw5 + cache_write_1h × cw1h
  (× modifiers) + ceil(web_searches × price_per_1000 / 1000)
```

- `billed_output = output + reasoning` when the tool reports reasoning separately; when the output already includes it (Claude Code), reasoning is not added again.
- **Long-context tiers**: the tier is chosen by the prompt size (input + cache read + cache write), for example Claude Haiku 5.5 above 100,000 tokens or OpenAI above 272,000.
- **Modifiers**: fast mode (`speed: fast`, about 2x on the models that offer it) and US-only inference (`inference_geo: us`, 1.1x on Claude 4.6 and later).
- A cache write with an unknown TTL is priced as a 5-minute write.

## Price status

| Status | Shown as | Meaning |
|--------|----------|---------|
| priced | `$1.23` | every part had a price |
| partial | `≥ $1.23` | a part had no price (a cache type, an unknown modifier value): lower bound |
| unknown model | "price unknown" | no price for the model: no cost at all, never a guess |
| not billable | "activity only" | the source has no billed tokens (Cursor) |

## Your own prices: prices.yaml

Put `prices.yaml` next to `seetok.yaml` (`~/.config/seetok/` on Linux, `~/Library/Application Support/seetok/` on macOS). Prices are USD per million tokens:

```yaml
entries:
  - provider: unknown          # as shown by `seetok prices show --unknown`
    model: qwen3.5:4b
    input: "0"
    output: "0"
  - provider: openrouter
    model: anthropic/claude-sonnet-4.5
    input: "3"
    output: "15"
    cache_read: "0.3"
    cache_write_5m: "3.75"
    effective_from: "2026-01-01"
```

Unknown keys are rejected.

## Currency

- **USD**: default.
- **BRL**: the Banco Central do Brasil PTAX sell rate (`CotacaoDolarPeriodo`, latest bulletin of the last 7 days), cached for 6 hours (`currency.fx_refresh_interval`). PTAX was chosen because it is official, public and needs no key.
- **Any other ISO 4217 code**: set your own rate. A user rate also overrides PTAX.

```yaml
currency:
  display: EUR
  rates:
    EUR: {per_usd: "0.92", as_of: "2026-12-01"}
```

Without a rate, amounts are shown in USD with a notice. Exports always carry USD values plus the rate used.

## Commands

```bash
seetok prices show             # effective table with layers, sources and dates
seetok prices show --unknown   # models seen without a price
seetok prices update [--fx]    # download the published table now (refused with --offline)
seetok catalog reprice         # recompute stored costs
```
