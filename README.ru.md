<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img alt="Дозор — мониторинг, который смотрит на сайты оттуда, где ваши пользователи" src="docs/assets/banner-light.svg" width="100%">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/alim-tg/dozor/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/alim-tg/dozor/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/alim-tg/dozor/releases"><img alt="Release" src="https://img.shields.io/github/v/release/alim-tg/dozor?color=0f7b5f"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-0f7b5f"></a>
</p>

<p align="center"><a href="README.md">English</a></p>

# Дозор

Самохостный мониторинг в одном Go-бинарнике.

- **Доступность** с ваших серверов: решение принимается по кворуму, одиночные сбои не будят.
- **Проверки из домашних провайдеров** России, Турции, Узбекистана, Казахстана и других стран.
- **Серверы и Docker.**
- **DNS, домены и сертификаты.**
- **SEO-дозор.**
- **Реальные посетители из Umami** с аномалиями трафика по странам.
- **Telegram-бот** с кнопками и **встроенный дашборд**.

## Зачем

Статус-страница показывает 100%, а часть пользователей из одной страны видит пустую страницу. Из дата-центров этого не видно. Дозор появился, когда ровно так треть визитов из России тихо пропала, хотя сайт со всех проб «работал».

Поэтому Дозор смотрит с трёх сторон:

- с нескольких своих серверов: «упал» только если согласны минимум двое;
- из домашних сетей нужных стран через [Globalping](https://globalping.io) и из дата-центров [check-host](https://check-host.net);
- глазами реальных посетителей: падение трафика из конкретной страны, замолчавший счётчик, всплеск JS-ошибок, Web Vitals.

<p align="center"><img alt="Обзор" src="docs/screenshots/overview.png" width="100%"></p>

## Попробовать за 10 секунд

```sh
docker run --rm -p 8090:8090 ghcr.io/alim-tg/dozor demo
```

Откройте http://localhost:8090. Демо генерирует 5 серверов на трёх континентах и 90 дней истории, с инцидентами, SEO и посещаемостью. Наружу оно ничего не отправляет.

## Возможности

- **HTTP и TCP с каждого агента:** фазы DNS, соединение, TLS, первый байт, загрузка; опционально загрузка скриптов и стилей страницы.
- **Россия и мир:** домашние сети по расписанию; `/probe любой-сайт.ru` проверяет из 10 стран по запросу.
- **Серверы:** CPU, память, swap, диски, сеть, OOM, перезагрузки; контейнеры, которые остановились, перезапускаются по кругу или нездоровы.
- **Сертификаты:** невалидный сертификат означает, что сайт лежит, плюс сроки окончания. DNS у авторитетных NS, Google, Cloudflare и Яндекса. Сроки доменов через RDAP и WHOIS (включая .ru).
- **SEO:**
  - robots.txt и sitemap;
  - коды ответа, noindex, canonical, title и description, дубли;
  - битые ссылки;
  - что видят Googlebot и YandexBot;
  - журнал изменений.
- **Umami:** посещаемость, источники, страницы, устройства, онлайн; аномалии по странам; Web Vitals.
- **Telegram:** около 30 команд на экранах с навигацией, кнопки под алертами, группировка с вероятной причиной, режим работ, ежедневная сводка.
- **Сторож:** выбранный агент сам напишет, если замолчит центр.

## Установка

Сервер, агенты, роль для Umami, бэкапы: [`specs/deploy.md`](specs/deploy.md). Коротко:

```sh
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/install-node.sh | \
  sudo DOZOR_SERVER=https://dozor.example.com DOZOR_NODE=fra DOZOR_TOKEN=<токен> sh
```

Пример конфига: [`deploy/dozor.example.yaml`](deploy/dozor.example.yaml).

## Документация

Вся проектная документация на русском лежит в [`specs/`](specs/):

- [подходы](specs/approaches.md), [архитектура](specs/architecture.md);
- [проверки](specs/checks.md), [алерты](specs/alerts.md);
- [SEO](specs/seo.md), [реальные пользователи](specs/rum.md);
- [бот](specs/bot.md), [дашборд](specs/dashboard.md);
- [установка](specs/deploy.md), [планы](specs/roadmap.md).

## Лицензия

[MIT](LICENSE). Если Дозор поймал у вас тихий простой, поставьте ⭐: так проект найдут другие.
