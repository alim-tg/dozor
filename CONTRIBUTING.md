# Contributing

Thanks for wanting to help. Dozor is small on purpose: one Go binary, SQLite, no frontend build step. Please keep it that way.

## Getting started

```sh
git clone https://github.com/alim-tg/dozor
cd dozor
go test ./...
go run ./cmd/dozor demo
```

`dozor demo` starts the dashboard on http://localhost:8090 with synthetic data: no config, no network calls, no Telegram.

## Layout

| Path | What |
|---|---|
| `cmd/dozor` | entry point: `server`, `node`, `demo`, `login` |
| `internal/probe` | node ↔ server protocol, HTTP and TCP checks |
| `internal/node` | the agent: host metrics, Docker, scheduling, watchdog |
| `internal/server` | everything on the server: alert engine, external probes, DNS, SEO job, Umami, Telegram bot, API |
| `internal/seo` | robots.txt, sitemap, page analysis, crawl |
| `internal/conf` | config file |
| `web/dist` | dashboard (plain ES modules, embedded into the binary) |
| `specs/` | design docs (Russian) |

## Rules of thumb

- New alert = new `Cond` key with a clear prefix (see `specs/alerts.md`). Keys are the identity of a problem.
- Anything a user sees in Telegram goes through the bot views and must pass `TestBotViewsRender` (Telegram rejects unbalanced HTML).
- Charts follow the rules in `web/dist/charts.js`: thin lines, one axis, legends for 2+ series, status colors only for status.
- No new runtime dependencies without a good reason.
- `go vet ./...`, `go test ./...` and `gofmt` must be clean.
