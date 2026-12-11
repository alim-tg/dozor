# SEO-мониторинг

Сайты перечислены в `seo[]` конфига (`id`, `name`, `url`, `max_urls`, `every_hours`, необязательно `sitemaps`). Обход по умолчанию раз в 6 часов. Его можно запустить вручную: `/seo run [site]` в боте или кнопкой на дашборде.

## Порядок обхода

1. **robots.txt.** Код ответа, содержимое, хэш. Разбор групп `User-agent` с правилами `Allow` и `Disallow`, `*`, `$`. Побеждает самое длинное правило, при равенстве Allow. Проверка: не закрыт ли весь сайт для Googlebot или Yandex.
2. **Sitemap.** Из `Sitemap:` в robots.txt, иначе `/sitemap.xml`. Индексы sitemap раскрываются (глубина 2, до 30 файлов), gzip поддерживается.
3. **Главная.** Редиректы внутри домена прослеживаются.
4. **Страницы.** Главная плюс адреса из sitemap, всего до `max_urls`. Три потока, пауза 150 мс. Редиректы не прослеживаются: адрес с редиректом в sitemap сам по себе проблема.
5. **Битые ссылки.** Внутренние ссылки со страниц, которых нет в обходе, до 150 штук, ищутся ответы ≥ 400.
6. **Роботы.** Главная запрашивается обычным UA, Googlebot (smartphone) и YandexBot. Код и title сравниваются: блокировки ботов в WAF или клоакинг видны сразу.
7. **Дубли.** Одинаковые title (warning) и description (notice) у страниц с кодом 200 без noindex.
8. **Оценка.** Страница начинает со 100: error −25, warning −8, notice −2. Сайт = среднее по страницам минус проблемы уровня сайта (critical −40, error −15, warning −5).

## Правила для страницы

| Код | Уровень | Условие |
|---|---|---|
| fetch | error | страница не загрузилась |
| status | error в sitemap, иначе warning | код не 200 |
| sitemap-redirect | warning | в sitemap адрес с 3xx |
| robots-blocked | error | в sitemap, но закрыта robots.txt |
| noindex | error в sitemap, иначе notice | meta robots / googlebot / yandex или X-Robots-Tag |
| title-missing / title-long / title-short | error / notice / notice | нет, > 70, < 10 символов |
| desc-missing / desc-long / desc-short | warning / notice / notice | нет, > 170, < 50 |
| canonical-missing | notice | нет canonical |
| canonical-host | error | canonical на другой домен |
| canonical-other | warning в sitemap, иначе notice | canonical на другую страницу |
| h1-missing / h1-many | warning / notice | |
| lang-missing | notice | нет `lang` у `html` |
| og-image | notice | нет og:image |
| jsonld-bad | warning | JSON-LD не парсится |
| slow | warning | ответ сервера дольше 1,5 с |
| heavy | notice | HTML больше 1,5 МБ |
| thin | notice | меньше 80 слов текста в HTML (SPA без SSR) |
| img-alt | notice | картинки без alt |
| title-dup / desc-dup | warning / notice | дубли по сайту |

## Журнал изменений

Для каждой страницы при каждом обходе сравниваются код ответа, title, description, canonical, h1 и noindex. Изменения пишутся в `seo_events`. Изменение robots.txt сразу приходит в Telegram с диффом строк.

## Алерты

| Ключ | Уровень | Когда |
|---|---|---|
| `seo:<site>:robots` | critical | robots.txt закрывает весь сайт |
| `seo:<site>:robots-status` | warning | robots.txt отвечает не 200 и не 404 |
| `seo:<site>:sitemap` | warning | sitemap не грузится, не парсится или пуст |
| `seo:<site>:sitemap-drop` | warning | адресов в sitemap стало меньше на 30% и больше по сравнению с прошлым обходом |
| `seo:<site>:bots` | warning | Googlebot или YandexBot получают другой код или title |
| `seo:<site>:pages` | warning | страницы с ошибками: не 200 в sitemap, noindex в sitemap, закрыты в robots, canonical на другой домен, нет title, не загрузились |

Битые ссылки, мелочи и изменения title приходят только в `/seo`, сводку и на дашборд, без будильника.

## Поисковые системы

- **Яндекс.Вебмастер** (`search.yandex_token`, OAuth с правами `webmaster:hostinfo` и `webmaster:verify`). Раз в 6 часов для подтверждённых сайтов собираются ИКС, страницы в поиске, исключённые страницы и счётчики проблем. Проблемы FATAL и CRITICAL в состоянии PRESENT становятся алертом `webmaster:<site>`.
- **Яндекс.Метрика** (тот же токен, `metrika:read`, счётчики в `search.metrika`). Визиты, отказы и время по дням и странам.
- **PageSpeed Insights** (`search.psi_key`). Раз в сутки мобильная оценка по 4 категориям, лабораторные LCP, CLS, TBT, FCP, SI и полевые данные CrUX. Без ключа общая квота Google исчерпана, поэтому по умолчанию выключено.
- **Google Search Console.** Не подключена, нужен сервисный аккаунт GCP, добавленный в ресурс. См. [roadmap.md](roadmap.md).
