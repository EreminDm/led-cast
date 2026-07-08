# Деплой ledcast (Ubuntu Server LTS, kiosk 24/7)

Цель: один бинарь `ledcast` (backend + встроенные renderer и admin) под systemd, Chromium-kiosk
под `cage` отдаёт картинку по HDMI в бокс Huidu. Offline-first: сеть нужна только для управления.

---

## ⚡ Установка одной командой (запустить ОДИН раз → дальше автостарт на весь экран)

На dev-машине собери single-binary под целевую ОС, перенеси папку проекта на ПК и запусти установщик.

**Linux (Ubuntu/Debian):**
```bash
GOOS=linux GOARCH=amd64 ./scripts/build.sh      # на dev-машине → bin/ledcast
# перенести проект на киоск-ПК, затем на нём:
sudo ./deploy/install-linux.sh
sudo reboot                                      # после ребута плеер сам на весь экран
```
Ставит зависимости (cage/chromium/ffmpeg), создаёт пользователя `ledcast`, включает systemd-юниты
(backend+watchdog) и автологин на tty1 → `cage`+Chromium kiosk на весь экран. Снести: `sudo ./deploy/install-linux.sh --uninstall`.

**Windows 10/11:**
```bash
GOOS=windows GOARCH=amd64 ./scripts/build.sh    # на dev-машине → bin/ledcast.exe
# перенести проект на киоск-ПК, затем в PowerShell ОТ АДМИНИСТРАТОРА:
powershell -ExecutionPolicy Bypass -File deploy\windows\install-windows.ps1
```
Создаёт задачи планировщика: **ledcast-backend** (старт при загрузке, SYSTEM, автоперезапуск) и
**ledcast-kiosk** (старт при входе → Chrome/Edge `--kiosk` на весь экран выбранного монитора `-Monitor N`,
высокий приоритет процесса). Для необслуживаемого 24/7 включи **автологин** (`netplwiz`). `ffmpeg.exe`/`ffprobe.exe` — в PATH.
Снести: `... install-windows.ps1 -Uninstall`.

> «Браузера» (адресной строки/вкладок) на экране нет ни там, ни там — Chromium стартует единственным
> полноэкранным kiosk-приложением; бокс Huidu захватывает W×H из левого-верхнего угла кадра (§5.5).

Ниже — то же вручную и подробности.

---

## 1. Сборка single-binary

`modernc.org/sqlite` — чистый Go, поэтому кросс-компиляция без cgo. С dev-машины (напр. macOS):

```bash
# собрать renderer+admin и встроить, бинарь под Linux x86_64:
GOOS=linux GOARCH=amd64 ./scripts/build.sh      # → bin/ledcast (linux/amd64)
# или под arm64 (мини-ПК на ARM):
GOOS=linux GOARCH=arm64 ./scripts/build.sh
```

`scripts/build.sh` собирает `renderer/` и `admin/`, копирует их в `backend/internal/static/{dist,admin}`
и линкует бинарь. Один файл `bin/ledcast` содержит всё.

## 2. Зависимости на киоск-ПК

```bash
sudo apt update
sudo apt install -y chromium-browser cage ffmpeg curl python3
# (на некоторых сборках пакет называется 'chromium', а не 'chromium-browser')
```

`ffmpeg`/`ffprobe` нужны backend'у для ingest (§7) — должны быть в PATH сервиса.

## 3. Размещение и пользователь

```bash
sudo useradd --system --create-home --home-dir /var/lib/ledcast ledcast
sudo usermod -aG video,render,input ledcast        # доступ к GPU/seat для cage
sudo mkdir -p /opt/ledcast /var/lib/ledcast/media
sudo cp bin/ledcast /opt/ledcast/
sudo cp -r deploy /opt/ledcast/
sudo chmod +x /opt/ledcast/deploy/kiosk-start.sh /opt/ledcast/deploy/watchdog.sh
sudo chown -R ledcast:ledcast /opt/ledcast /var/lib/ledcast
```

## 4. systemd

```bash
sudo cp deploy/systemd/*.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now ledcast-backend.service
sudo systemctl enable --now ledcast-kiosk.service
sudo systemctl enable --now ledcast-watchdog.service
```

- **ledcast-backend** — `Restart=always`, ночная перезагрузка зон `--night-reload 04:00` (§12).
- **ledcast-kiosk** — `cage` + Chromium на `tty1`, ждёт backend, `Restart=always`.
- **ledcast-watchdog** — перезапускает kiosk, если heartbeat рендерера пропал > 30с (§11).

Watchdog'у нужно право `systemctl restart ledcast-kiosk`. Либо запускать его от root, либо polkit-правило:

```
# /etc/polkit-1/rules.d/49-ledcast.rules
polkit.addRule(function(action, subject) {
  if (action.id == "org.freedesktop.systemd1.manage-units" &&
      action.lookup("unit") == "ledcast-kiosk.service" &&
      subject.user == "ledcast") { return polkit.Result.YES; }
});
```

## 5. Параметры под железо (§13) — заполнить ДО эксплуатации

| Что | Где менять |
|---|---|
| **Разрешение панели** (canvas W×H) | composition в БД (`compositions.canvas_w/h`) и `renderer/src/config.ts` |
| **Геометрия зон** (rect info/social/ad) | `zones` в БД (admin или seed) |
| **HDMI-режим бокса** (напр. 1280×720@60) | вывод ПК (`wlr-randr`/`kanshi` под cage) — режим, который принимает бокс |
| **GPU-флаги** (Intel VA-API / NVIDIA) | `deploy/chromium-flags.conf` |
| **Источники info-зоны** (погода/пробки, Алматы) | `renderer/zones/info.html` + виджеты |

Рендер 1:1, `.screen` пиннится в левый-верхний угол кадра (§5.5) — бокс захватывает W×H оттуда.

## 6. Управление и здоровье

- Admin UI: `http://<ip-ПК>:8080/admin/` (с ноутбука/телефона в той же сети).
- Renderer: `http://localhost:8080/` (его открывает kiosk).
- Health: `GET /api/health`; статус рендерера: `GET /api/status`.
- Логи: `journalctl -u ledcast-backend -u ledcast-kiosk -f`.

## 7. Аутентификация и удалённое управление (spec_2, spec_3)

Мутирующие `/api`-методы защищаются bearer-токеном — задай `--api-token <token>`
(или env `LEDCAST_API_TOKEN`). Без токена API открыт (только для изолированного LAN);
наружу `:8080` не публиковать без TLS-прокси. Интерактивная дока — `/api/docs/` (Swagger).

**⚠️ Удалённая загрузка медиа по pull (`POST /api/transfers` с `source.url`).**
Pull с источника в **локальной сети** (приватный IP: `10.x`, `192.168.x`,
`172.16–31.x`, `127.x`, `169.254.x`) по умолчанию **заблокирован** SSRF-защитой →
`400 BAD_SOURCE`. Так как машина-источник обычно стоит в той же доверенной LAN, для
рабочего pull добавь флаг **`--transfer-allow-private`**. Push-режим этим не затронут.

Прочие флаги передач: `--max-transfer-bytes` (лимит размера, дефолт 2 GiB),
`--max-transfers` (одновременных, 3), `--transfer-concurrency` (чанков при pull, 4).
См. [docs/api-media-sync.md](../docs/api-media-sync.md).

## 8. Async-фолбэк

При пропадании HDMI бокс Huidu играет свой флеш-контент (экран не чёрный) — бесплатная подстраховка.

## 9. Windows-вариант (§11)

Chromium kiosk + автозапуск через Task Scheduler; `ffmpeg` в PATH; та же SQLite-схема и бинарь
(`GOOS=windows`). Менее предпочтителен для необслуживаемого 24/7, но рабочий.
