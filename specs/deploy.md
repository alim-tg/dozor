# Установка

## Что нужно

- **Центр:** сервер с Docker и обратным прокси с TLS. В примере Traefik с Let's Encrypt, подойдёт и Caddy или nginx. Памяти нужно около 20 МБ.
- **Агенты:** любые Linux-серверы (amd64 или arm64) с systemd. Docker не обязателен, но если он есть, агент видит контейнеры. Памяти нужно около 10 МБ.
- **Бот:** Telegram-бот от @BotFather.

## Центр

```sh
mkdir -p /opt/dozor && cd /opt/dozor
curl -fsSLO https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/dozor.example.yaml
mv dozor.example.yaml dozor.yaml
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/env.example -o .env
chmod 600 .env
```

1. Отредактировать `dozor.yaml`: узлы, проверки, DNS, домены, SEO-сайты.
2. Заполнить `.env`:
   - `TELEGRAM_TOKEN`;
   - `DOZOR_DOMAIN`;
   - `DOZOR_NODE_TOKENS`: по одной паре `имя=токен` на агент, токен генерируется командой `openssl rand -hex 24`.
3. Запустить:

```sh
docker run -d --name dozor --restart unless-stopped --env-file .env \
  -v /opt/dozor/dozor.yaml:/etc/dozor/dozor.yaml:ro -v /opt/dozor/data:/data \
  -p 127.0.0.1:8080:8080 ghcr.io/alim-tg/dozor:latest
```

Можно и через `deploy/docker-compose.yml` с метками Traefik.

После старта напишите боту `/start`: он запомнит владельца по `telegram.owner`. Команда `/login` даёт ссылку на дашборд. Без бота ссылку можно получить так: `docker exec dozor dozor login`.

## Агент

На каждом сервере:

```sh
curl -fsSL https://raw.githubusercontent.com/alim-tg/dozor/main/deploy/install-node.sh | \
  sudo DOZOR_SERVER=https://dozor.example.com DOZOR_NODE=fra DOZOR_TOKEN=<токен> sh
```

Скрипт скачивает бинарник из последнего релиза, кладёт настройки в `/etc/dozor/node.env` и запускает службу `dozor-node`. Служба работает с `ProtectSystem=strict`, лимит памяти 96 МБ, CPU не больше 25%.

Узел-сторож получает ещё и `DOZOR_WATCHDOG_TG_TOKEN`: если центр замолчит, сторож напишет в Telegram сам. Его стоит ставить на сервер, не связанный с центром.

## Umami (по желанию)

Роль только на чтение:

```sql
create role dozor_ro login password '...';
grant connect on database umami to dozor_ro;
grant usage on schema public to dozor_ro;
grant select on website, session, website_event, error_event to dozor_ro;
alter role dozor_ro set default_transaction_read_only = on;
alter role dozor_ro connection limit 3;
```

DSN роли кладётся в `UMAMI_RO_DSN`, и центр должен видеть базу по сети (например, общая docker-сеть).

## Бэкапы и heartbeat

- В `backups.path` смонтировать папку с дампами (`<db>/*.dump`).
- В конце скрипта бэкапа отметиться: `wget -qO- https://dozor.example.com/api/ping/<id>`, где `<id>` — случайная строка из `heartbeats[]`.

## Как добавить

- **Проверку:** блок в `checks:`, затем перезапустить центр. Агенты подхватят изменения в течение 30 секунд.
- **Сервер:** токен в `DOZOR_NODE_TOKENS`, узел в `nodes:`, установка агента.

## Подводные камни

- **Traefik не повторяет выпуск сертификата** после ошибки NXDOMAIN, пока не изменится конфиг роутера. Сначала создайте DNS-запись и дождитесь, пока её отдадут все авторитетные NS, потом запускайте контейнер. Если уже не вышло, переименуйте роутер в метках.
- **Docker healthcheck:** Traefik не направляет трафик на контейнер, пока healthcheck в статусе `starting`. После старта это около 30 секунд.
- **Один бот, один поллер:** если раньше бот читал другой сервис, остановите его, иначе Telegram вернёт 409.
- **Globalping:** анонимный лимит 250 проб в час. Бесплатный токен (`external.globalping_token`) поднимает его до 500.
