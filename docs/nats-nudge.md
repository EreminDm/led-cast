# ledcast hub — NATS nudge-слой (брокер как «будильник»)

Убирает задержку «до следующего поллинга» между изменением плана и его
применением на экране, **не** заводя доставку байт через брокер. Реализует
[`specs/spec_7_3_nats_nudge.md`](../specs/spec_7_3_nats_nudge.md).

> **Авторитетный канал — HTTP** (бандл `GET /players/{id}/plan`, spec_7.2/7.4).
> NATS — оптимизация задержки: потеря nudge (экран оффлайн) не теряет план,
> плеер догонит поллингом. Поэтому **Core NATS без JetStream**, а пустой
> `--nats-url` → nudges выключены (hub работает как раньше).

## Схема subject'ов

| subject | направление | payload |
|---|---|---|
| `ledcast.pl.<id>` | hub → плеер | `{ "revision": "...", "reason": "...", "at": "RFC3339" }` |

- Один тип сообщения на брокере — **nudge**. Репорты плеера идут по HTTP (7.7).
- `reason`: `campaign_change` \| `rollover` \| `settings` \| `manual`.
- `revision` совпадает с `revision` бандла из `/plan` (7.2 §4.2) — плеер решает,
  идти ли за планом, сравнивая с применённой ревизией.
- **Subject-safe id.** `.` — разделитель уровней NATS, поэтому id pull-плеера
  обязан подходить под `^[A-Za-z0-9_-]+$`. Валидация при сохранении pull-плеера
  (`422 BAD_PLAYER_ID`); форма реестра предлагает кнопку «Автогенерация»
  (`GET /api/players/gen-id?from=<name>` → уникальный slug из имени).

## Триггеры (только pull-плееры)

| событие | действие |
|---|---|
| create/edit/delete кампании | `NudgePlayers(затронутые pull, campaign_change)` |
| суточный ролловер (TZ hub, 7.1) | `NudgeFleet(rollover)` — окно `[сегодня..+7]` сдвинулось |
| `PUT /api/settings` (7.1/7.2) | `NudgeFleet(settings)` — сместились границы суток/URL/горизонт |
| `POST /api/players/{id}/sync` | pull → `NudgePlayers([id], manual)` (push раздаётся как прежде) |
| `POST /api/sync` | push-парк раздаётся `distribute`; pull-парку `NudgeFleet(manual)` |

Push-плееры nudge **не** получают — их обслуживает прежний `distribute` (spec_6
§8). Публикация best-effort: ошибка `Publish`/дисконнект логируется и **не**
прерывает операцию hub.

## Конфигурация hub

| флаг | env | смысл |
|---|---|---|
| `--nats-url` | `LEDCAST_NATS_URL` | напр. `tls://nats.example.com:4222`; пусто = nudges выкл |
| `--nats-creds` | `LEDCAST_NATS_CREDS` | creds-файл (nkey/JWT) публикатора hub |
| `--nats-token` | `LEDCAST_NATS_TOKEN` | токен (альтернатива creds, простой деплой) |

Недоступный на старте брокер **не роняет** hub: соединение устанавливается и
переустанавливается в фоне (`RetryOnFailedConnect` + бесконечный reconnect),
поллинг работает независимо. Кривой URL/creds — конфиг-ошибка (hub не стартует).

## Деплой и безопасность

- **Граница NAT.** Плеер за NAT, но ходит наружу → `nats-server` **и** `/media/`
  должны быть достижимы плеером снаружи (публичный хост или туннель/VPN).
- **TLS** обязателен на публичном `nats-server`.
- **Per-player права.** Креды плеера `<id>` разрешают **только**
  `subscribe ledcast.pl.<id>` и никакой `publish` (репорты — по HTTP).
  Скомпрометированный экран не читает и не шлёт чужие планы. Права — на стороне
  `nats-server` (account/permissions).
- Креды публикатора hub — отдельная личность с правом `publish ledcast.pl.>`;
  секрет. Провижининг/ротация per-player кредов — **spec_7.9**.
