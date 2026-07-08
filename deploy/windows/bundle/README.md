# ledcast player на Windows (pull-режим, без Docker)

Нативный запуск плеера на Windows: `ledcast.exe` + PowerShell-установщик, который
регистрирует задачу планировщика — плеер **стартует при загрузке системы** и
**сам перезапускается при сбое**. Репозиторий/Docker/Go/Node на машине не нужны.

## Что в bundle

```
ledcast-player-win\
├── ledcast.exe          # плеер (self-contained: renderer + admin внутри)
├── install.ps1          # установка (от Администратора): задачи + ffmpeg
├── run-backend.ps1      # лаунчер (задача запускает его; читает config.ps1)
├── config.example.ps1   # конфиг → скопировать в config.ps1 и заполнить
├── kiosk-start.ps1      # (опц.) браузер на весь экран для LED-дисплея
└── README.md
```

## Установка

1. Перенеси папку bundle на Windows-ПК (распакуй zip куда угодно).
2. В hub → **Экраны** создай pull-экран, → **Конфиг**, скопируй **pull-токен**.
3. Заполни конфиг:
   ```powershell
   Copy-Item config.example.ps1 config.ps1
   notepad config.ps1     # $PlayerId, $HubUrl, $HubToken (+ $AllowPrivate для hub в LAN)
   ```
4. Установи (**PowerShell от имени Администратора**):
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\install.ps1
   ```
   Установщик скопирует файлы в `C:\ledcast`, скачает ffmpeg, создаст задачу
   `ledcast-player` (старт при загрузке) и запустит плеер.

Проверка: `http://localhost:8080/api/health`; в hub → «Раздача» экран станет
`online` с играемым днём и медиа `100%`.

## Автозапуск и перезапуск

- **После перезагрузки** — задача `ledcast-player` с триггером «При запуске
  системы» (учётка SYSTEM, вход пользователя не нужен).
- **При падении процесса** — `run-backend.ps1` перезапускает `ledcast.exe` через
  5с; плюс сама задача перезапускается планировщиком при сбое скрипта.
- Смотреть состояние: `Get-ScheduledTask ledcast-player | Get-ScheduledTaskInfo`.

## Параметры (`config.ps1`)

| переменная | смысл |
|---|---|
| `$PlayerId` | id экрана (как в реестре hub) |
| `$HubUrl` | адрес hub, как его видит ЭТОТ ПК (LAN-IP / туннель / https) |
| `$HubToken` | pull-токен (секрет) |
| `$AllowPrivate` | `$true`, если hub на приватном IP (LAN/VPN) — снимает SSRF-защиту |
| `$HubNatsUrl` | `tls://…` для nudge или пусто (только поллинг) |
| `$Port` | порт плеера (по умолч. 8080) |
| `$WithKiosk` | `$true` = открывать браузер на весь экран (LED-дисплей) |

## Экран (kiosk)

Если `$WithKiosk = $true`, задача `ledcast-kiosk` открывает Chrome/Edge на весь
экран (`http://localhost:8080/`) при входе пользователя. Для необслуживаемого
24/7 включи **автологин** (`Win+R` → `netplwiz` → снять «Требовать ввод имени и
пароля»). Если экран подключается отдельным устройством — оставь `$WithKiosk = $false`.

## Обновление / обслуживание

```powershell
# сменить токен/hub: правишь config.ps1 в папке установки и перезапускаешь
notepad C:\ledcast\config.ps1
Stop-ScheduledTask ledcast-player ; Start-ScheduledTask ledcast-player

# новый ledcast.exe: замени файл и перезапусти задачу
Copy-Item .\ledcast.exe C:\ledcast\ledcast.exe -Force
Stop-ScheduledTask ledcast-player ; Start-ScheduledTask ledcast-player

# удалить
powershell -ExecutionPolicy Bypass -File .\install.ps1 -Uninstall
```

## Диагностика

| симптом | причина |
|---|---|
| `401/403` в логах hub | неверный/протухший `$HubToken` |
| `404` на `/plan` | `$PlayerId` не совпадает с id в hub |
| медиа не качается, `private`/`SSRF` | hub на приватном IP → `$AllowPrivate = $true` |
| нет ffmpeg | положи `ffmpeg.exe`/`ffprobe.exe` в `C:\ledcast\ffmpeg` вручную |

ffmpeg для Windows (если авто-загрузка не прошла): https://www.gyan.dev/ffmpeg/builds/
(`ffmpeg-release-essentials.zip` → `bin\ffmpeg.exe`, `ffprobe.exe`).
