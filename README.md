<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img alt="Dozor — self-hosted monitoring that watches your sites from where your users are" src="docs/assets/banner-light.svg" width="100%">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/alim-tg/dozor/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/alim-tg/dozor/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/alim-tg/dozor/releases"><img alt="Release" src="https://img.shields.io/github/v/release/alim-tg/dozor?color=0f7b5f"></a>
  <a href="go.mod"><img alt="Go" src="https://img.shields.io/github/go-mod/go-version/alim-tg/dozor?color=0f7b5f"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-0f7b5f"></a>
  <img alt="Single binary" src="https://img.shields.io/badge/binary-~17%20MB-0f7b5f">
  <img alt="RAM" src="https://img.shields.io/badge/RAM-agent%2010%20MB%20%C2%B7%20server%2020%20MB-0f7b5f">
</p>

<p align="center">
  <b>Uptime · multi-region checks · servers & containers · SEO · real-user analytics · Telegram</b><br>
  One Go binary. SQLite. No Prometheus, no Grafana, no YAML sprawl.
</p>

<p align="center">
  <a href="#try-it-in-10-seconds">Try the demo</a> ·
  <a href="#install">Install</a> ·
  <a href="#how-it-decides-something-is-down">How alerting works</a> ·
  <a href="README.ru.md">По-русски</a>
</p>

---

## Why

Your status page says **100% up**. Your users in another country see a blank page.

Datacenter probes do not see what home ISPs see: regional throttling, broken routes to a cloud provider, a CDN edge that serves a stale certificate, a deploy that ships HTML pointing to JavaScript chunks that do not exist. Dozor was built after exactly that happened: a site looked green from every datacenter while a third of its visitors from one country quietly disappeared.

Dozor watches from **where your users are**:

- your own servers vote on every check, and a site is only "down" when a **quorum** agrees;
- **real home ISP networks** in Russia, Turkey, Uzbekistan, Kazakhstan, Germany, the US and anywhere else [Globalping](https://globalping.io) has probes, plus [check-host](https://check-host.net) datacenters;
- **real visitors** through your self-hosted [Umami](https://umami.is): traffic drop per country, dead counters, JS error spikes, Web Vitals;
- and it tells you in **Telegram** with buttons, not walls of text.

<p align="center">
  <img alt="Dozor dashboard overview" src="docs/screenshots/overview.png" width="100%">
</p>

## Features

| | |
|---|---|
| 🌍 **Multi-vantage uptime** | HTTP(S) and TCP checks from every agent. Quorum (2 of N, two rounds in a row) instead of single-probe panic. Phase timing: DNS, connect, TLS, TTFB, transfer |
| 🧩 **Full page load** | Optionally fetches the page's scripts and styles too, so a deploy with missing chunks or a stream that stalls after 16 KB is a failure, not a "200 OK" |
| 🇷🇺 **Region checks from home ISPs** | Scheduled checks from eyeball networks per country, an alert only when the site works abroad but not there. `/probe any-url.com` checks any address from 10 countries on demand |
| 🖥 **Servers and Docker** | CPU, RAM, swap, disks, network, OOM kills, reboots. Containers that stopped, restart loops, unhealthy healthchecks |
| 🔐 **Certificates, DNS, domains** | Invalid or self-signed certificate means down. Expiry warnings. DNS answers compared across authoritative NS, Google, Cloudflare and Yandex. Domain expiry via RDAP and WHOIS |
| 🔎 **SEO watch** | robots.txt (with a real matcher), sitemaps, status codes, noindex, canonical, titles and descriptions, duplicates, broken links, what Googlebot and YandexBot actually get, a change log with diffs |
| 📈 **Real users** | Umami visitors, sources, pages, devices; traffic per country compared with the median of the same window over the last 7 days; Web Vitals (LCP, INP, CLS, TTFB) per country |
| 💬 **Telegram bot** | ~30 commands on inline screens that edit in place. Mute, ack and "details" buttons under every alert. Grouped alerts with a probable root cause. Daily digest |
| 🧯 **Alert hygiene** | Dependent alerts are suppressed while a site is down, flapping detection, reminders for unacknowledged criticals, maintenance mode |
| 🐕 **Watchdog for the watchdog** | A chosen agent messages you directly if the server itself goes silent |
| 📊 **Dashboard** | Built in, no frontend build. Region matrix, latency by vantage point, phase breakdown, 90-day uptime bars, SLO budget, server charts, SEO, visits, Web Vitals |
| 🪶 **Small** | One static binary for both roles. Agent ≈ 10 MB RAM, server ≈ 20 MB RAM, SQLite with hourly rollups kept for 400 days |

## Try it in 10 seconds

```sh
docker run --rm -p 8090:8090 ghcr.io/alim-tg/dozor demo
```

or with Go:

```sh
go run github.com/alim-tg/dozor/cmd/dozor@latest demo
```

Open http://localhost:8090. The demo invents five servers on three continents, 90 days of history, a couple of past outages, SEO crawls and a visitor drop from one country, and keeps producing live data. Nothing is sent anywhere.

## Screenshots

<table>
  <tr>
    <td><img alt="Check details" src="docs/screenshots/check.png"></td>
    <td><img alt="Visits from Umami" src="docs/screenshots/visits.png"></td>
  </tr>
  <tr>
    <td align="center">A check: latency per vantage point, phases, 90 days</td>
    <td align="center">Visits from Umami with period comparison</td>
  </tr>
  <tr>
    <td><img alt="Server" src="docs/screenshots/server.png"></td>
    <td><img alt="SEO" src="docs/screenshots/seo.png"></td>
  </tr>
  <tr>
    <td align="center">A server: resources and containers</td>
    <td align="center">SEO: issues by page, bots, change log</td>
  </tr>
</table>

What an alert looks like in Telegram:

```
🔴 Shop недоступен

https://shop.example.com/
❌ Frankfurt: таймаут
❌ New York: таймаут
✅ Singapore: 412 мс
IP: 203.0.113.10 (Frankfurt)

22:41 · критично · #down #shop
[🔕 1 ч] [🔕 сутки] [✔️ Принял]
[🔍 Подробнее] [🚨 Все проблемы]
```

> **Language.** The bot and the dashboard currently speak Russian. An English UI is the top item on the [roadmap](specs/roadmap.md), and contributions are very welcome.

## Install

**1. Server** (any host with Docker and a reverse proxy with TLS):

```sh
mkdir -p /opt/dozor && cd /opt/dozor
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/dozor.example.yaml -o dozor.yaml
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/env.example -o .env && chmod 600 .env
# edit dozor.yaml and .env: TELEGRAM_TOKEN, DOZOR_NODE_TOKENS (one `name=token` per agent)
docker run -d --name dozor --restart unless-stopped --env-file .env \
  -v $PWD/dozor.yaml:/etc/dozor/dozor.yaml:ro -v $PWD/data:/data \
  -p 127.0.0.1:8080:8080 ghcr.io/alim-tg/dozor:latest
```

A Traefik-ready compose file is in [`deploy/docker-compose.yml`](deploy/docker-compose.yml).

**2. Agents** (every Linux box you want to watch from or watch):

```sh
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/install-node.sh | \
  sudo DOZOR_SERVER=https://dozor.example.com DOZOR_NODE=fra DOZOR_TOKEN=<token> sh
```

**3. Telegram.** Message your bot `/start`, then `/login` for a one-time dashboard link.

Full guide, Umami read-only role, backups and heartbeats: [`specs/deploy.md`](specs/deploy.md).

## Configuration

Everything lives in one file. A short taste:

```yaml
nodes:
  - { name: fra, title: Frankfurt, ip: 203.0.113.10, probe: true, watchdog: true }
  - { name: nyc, title: New York,  ip: 203.0.113.20, probe: true }
  - { name: db,  title: Database,  ip: 203.0.113.40 }

checks:
  - { id: shop, name: Shop, url: https://shop.example.com/, assets: true, ru: true, world: true }
  - { id: api,  name: API,  url: https://api.example.com/health, contains: '"ok"' }
  - { id: www,  name: www → apex, url: https://www.example.com/, location: https://example.com/ }

dns:
  - { name: shop.example.com, type: A, expect: [203.0.113.10] }
  - { name: shop.example.com, type: AAAA, expect: [] }

seo:
  - { id: shop, name: Shop, url: https://shop.example.com }
```

The full annotated example is [`deploy/dozor.example.yaml`](deploy/dozor.example.yaml).

## How it decides something is down

```mermaid
flowchart LR
  A[Agents every 60 s] -->|results| Q{failing on ≥ 2 nodes,<br/>2 rounds in a row?}
  Q -->|yes| D[🔴 down]
  Q -->|one node only, 5 min| R[🟠 region]
  Q -->|node fails most sites| P[🟠 probe problem,<br/>node vote ignored]
  G[Globalping home ISPs RU] --> RU{≥ 50% fail<br/>in 2 rounds or both sources?}
  C[check-host RU] --> RU
  RU -->|yes, and not down| X[🔴 unreachable from Russia]
  U[Umami visits] --> T{24 h < 40% of<br/>7-day median?}
  T -->|yes| Y[🟠 traffic drop by country]
```

While a site is down, its regional, latency and country alerts are frozen instead of spamming you. Three or more problems in one tick arrive as one message with a probable common cause, such as a shared IP. Details are in [`specs/alerts.md`](specs/alerts.md).

## Architecture

```mermaid
flowchart LR
  subgraph Servers
    N1[dozor node<br/>systemd]:::n
    N2[dozor node]:::n
    N3[dozor node<br/>watchdog]:::n
  end
  N1 & N2 & N3 -- "HTTPS, every 30 s<br/>metrics + results" --> S[(dozor server<br/>SQLite)]
  S -- "check list" --> N1 & N2 & N3
  S <--> GP[Globalping / check-host]
  S <--> UM[(Umami Postgres<br/>read-only)]
  S --> TG[Telegram bot]
  S --> WEB[Dashboard]
  N3 -. "server silent > 3 min" .-> TG
  classDef n fill:#0f7b5f,color:#fff,stroke:none
```

## How Dozor compares

|  | Dozor | Uptime Kuma | Gatus | Prometheus stack |
|---|:-:|:-:|:-:|:-:|
| Self-hosted, single binary | ✅ | ✅ | ✅ | — |
| Checks from several of your own servers with quorum | ✅ | — | — | with work |
| Checks from home ISPs per country | ✅ | — | — | — |
| Server and container metrics | ✅ | — | — | ✅ |
| SEO monitoring and change log | ✅ | — | — | — |
| Real-user traffic anomalies (Umami) | ✅ | — | — | — |
| Telegram bot with interactive screens | ✅ | notifications | notifications | via Alertmanager |
| Dozens of notification channels | — | ✅ | ✅ | ✅ |
| English UI | roadmap | ✅ | ✅ | ✅ |

Pick Dozor if your audience is spread across countries and you care about what they actually see. Pick something else if you need 90 notification integrations today.

## Documentation

Design docs (in Russian) are in [`specs/`](specs/): [approaches](specs/approaches.md), [architecture](specs/architecture.md), [checks](specs/checks.md), [alerts](specs/alerts.md), [SEO](specs/seo.md), [real users](specs/rum.md), [bot](specs/bot.md), [dashboard](specs/dashboard.md), [deploy](specs/deploy.md), [roadmap](specs/roadmap.md).

## Contributing

Issues and pull requests are welcome. Start with `go run ./cmd/dozor demo` and read [CONTRIBUTING.md](CONTRIBUTING.md). If Dozor saved you from a silent outage, a ⭐ helps others find it.

## License

[MIT](LICENSE)
