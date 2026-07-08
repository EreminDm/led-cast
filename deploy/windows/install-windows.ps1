# ─────────────────────────────────────────────────────────────────────────────
# ledcast — установка на Windows ОДНОЙ командой (запустить от Администратора):
#   powershell -ExecutionPolicy Bypass -File deploy\windows\install-windows.ps1
#
# Создаёт задачи планировщика:
#   ledcast-backend — старт при загрузке системы (SYSTEM), рестарт при сбое
#   ledcast-kiosk   — старт при входе пользователя, Chrome/Edge на весь экран
# Удаление:  ... install-windows.ps1 -Uninstall
# ─────────────────────────────────────────────────────────────────────────────
param(
  [string]$InstallDir = "C:\ledcast",
  [int]$Port = 8080,
  [int]$Monitor = 0,
  [switch]$Uninstall
)
$ErrorActionPreference = "Stop"

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
         ).IsInRole([Security.Principal.WindowsBuiltinRole]::Administrator)
if (-not $admin) { Write-Error "Запусти PowerShell от имени Администратора."; exit 1 }

$BackendTask = "ledcast-backend"
$KioskTask   = "ledcast-kiosk"

if ($Uninstall) {
  Unregister-ScheduledTask -TaskName $BackendTask -Confirm:$false -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $KioskTask   -Confirm:$false -ErrorAction SilentlyContinue
  Write-Host "Задачи ledcast удалены (файлы в $InstallDir и данные сохранены)."
  exit 0
}

# Корень репозитория (этот скрипт лежит в <root>\deploy\windows\).
$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$src = (Resolve-Path (Join-Path $scriptDir "..\..")).Path
$exe = Join-Path $src "bin\ledcast.exe"
if (-not (Test-Path $exe)) {
  Write-Error "Не найден $exe. Собери под Windows на dev-машине (соберёт фронтенды + bin\ledcast.exe):`n  GOOS=windows GOARCH=amd64 ./scripts/build.sh`nи перенеси папку проекта на этот ПК."
  exit 1
}

Write-Host "==> Копирование в $InstallDir"
New-Item -ItemType Directory -Force -Path $InstallDir, "$InstallDir\data\media", "$InstallDir\deploy" | Out-Null
Copy-Item $exe "$InstallDir\ledcast.exe" -Force
Copy-Item "$src\deploy\*" "$InstallDir\deploy\" -Recurse -Force

# ── backend: при загрузке системы, SYSTEM, рестарт при сбое, без лимита времени ──
Write-Host "==> Задача $BackendTask (старт при загрузке)"
$backendArgs = "--addr :$Port --db `"$InstallDir\data\ledcast.db`" --media `"$InstallDir\data\media`" --night-reload 04:00"
$aBackend = New-ScheduledTaskAction -Execute "$InstallDir\ledcast.exe" -Argument $backendArgs -WorkingDirectory $InstallDir
$tBackend = New-ScheduledTaskTrigger -AtStartup
$pBackend = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
$sBackend = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
            -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) `
            -ExecutionTimeLimit ([TimeSpan]::Zero) -StartWhenAvailable
Register-ScheduledTask -TaskName $BackendTask -Action $aBackend -Trigger $tBackend `
  -Principal $pBackend -Settings $sBackend -Force | Out-Null

# ── kiosk: при входе пользователя (нужна интерактивная сессия для окна) ──
Write-Host "==> Задача $KioskTask (старт при входе пользователя)"
$kioskPs = "$InstallDir\deploy\windows\kiosk-start.ps1"
$kioskArgs = "-ExecutionPolicy Bypass -WindowStyle Hidden -File `"$kioskPs`" -Url http://localhost:$Port/ -HealthUrl http://localhost:$Port/api/health -Monitor $Monitor"
$aKiosk = New-ScheduledTaskAction -Execute "powershell.exe" -Argument $kioskArgs
$tKiosk = New-ScheduledTaskTrigger -AtLogOn
$pKiosk = New-ScheduledTaskPrincipal -GroupId "BUILTIN\Users" -RunLevel Highest
$sKiosk = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
          -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) `
          -ExecutionTimeLimit ([TimeSpan]::Zero)
Register-ScheduledTask -TaskName $KioskTask -Action $aKiosk -Trigger $tKiosk `
  -Principal $pKiosk -Settings $sKiosk -Force | Out-Null

Write-Host @"

✅ Установлено в $InstallDir.
   $BackendTask → старт при загрузке системы (SYSTEM), автоперезапуск при сбое
   $KioskTask   → старт при входе, Chrome/Edge на весь экран (монитор #$Monitor), высокий приоритет

Чтобы плеер поднимался БЕЗ ручного логина (необслуживаемый 24/7), включи автологин:
   Win+R → netplwiz → снять «Требовать ввод имени и пароля» → ввести пароль учётки.
   (или Sysinternals Autologon).

ffmpeg: положи ffmpeg.exe и ffprobe.exe в PATH (нужны для загрузки видео в админке).
Перезагрузи ПК — дальше всё само.

Управление: http://<ip-этого-ПК>:$Port/admin/
Снести:     powershell -File $InstallDir\deploy\windows\install-windows.ps1 -Uninstall
"@
