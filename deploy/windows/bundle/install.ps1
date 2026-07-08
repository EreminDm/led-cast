#===============================================================================
# ledcast player (pull-режим) — установка на Windows БЕЗ Docker.
# Запускать от Администратора из папки bundle:
#   powershell -ExecutionPolicy Bypass -File .\install.ps1
#
# Что делает:
#   - ставит exe/ffmpeg/данные в $InstallDir (из config.ps1)
#   - задача планировщика "ledcast-player" — старт ПРИ ЗАГРУЗКЕ (SYSTEM),
#     авто-рестарт при сбое (реализован в run-backend.ps1)
#   - (опц.) "ledcast-kiosk" — браузер на весь экран при входе пользователя
#   - качает ffmpeg для Windows, если его нет
# Удаление:  powershell -ExecutionPolicy Bypass -File .\install.ps1 -Uninstall
#===============================================================================
param(
  [switch]$Uninstall,
  [string]$FfmpegUrl = "https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip"
)
$ErrorActionPreference = "Stop"

$BackendTask = "ledcast-player"
$KioskTask   = "ledcast-kiosk"

# --- права администратора ---
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
         ).IsInRole([Security.Principal.WindowsBuiltinRole]::Administrator)
if (-not $admin) { Write-Error "Запусти PowerShell от имени Администратора."; exit 1 }

if ($Uninstall) {
  Stop-ScheduledTask   -TaskName $BackendTask -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $BackendTask -Confirm:$false -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $KioskTask   -Confirm:$false -ErrorAction SilentlyContinue
  Get-Process ledcast -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
  Write-Host "Задачи ledcast удалены (данные/файлы сохранены)."
  exit 0
}

# --- конфиг ---
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$cfgPath = Join-Path $here "config.ps1"
if (-not (Test-Path $cfgPath)) {
  Write-Error "Нет config.ps1. Скопируй config.example.ps1 -> config.ps1 и заполни (id/hub/token)."
  exit 1
}
. $cfgPath
foreach ($req in @("PlayerId","HubUrl","HubToken","InstallDir","Port")) {
  if (-not (Get-Variable -Name $req -ValueOnly -ErrorAction SilentlyContinue)) {
    Write-Error "config.ps1: не задан `$$req"; exit 1
  }
}
if ($HubToken -like "*<*>*") { Write-Error "config.ps1: подставь настоящий `$HubToken из hub."; exit 1 }

$exeSrc = Join-Path $here "ledcast.exe"
if (-not (Test-Path $exeSrc)) { Write-Error "Рядом нет ledcast.exe (bundle повреждён)."; exit 1 }

# --- раскладка ---
Write-Host "==> Установка в $InstallDir"
New-Item -ItemType Directory -Force -Path $InstallDir, "$InstallDir\data\media", "$InstallDir\ffmpeg" | Out-Null
Copy-Item $exeSrc                       "$InstallDir\ledcast.exe"    -Force
Copy-Item (Join-Path $here "run-backend.ps1") "$InstallDir\run-backend.ps1" -Force
Copy-Item $cfgPath                      "$InstallDir\config.ps1"     -Force
if (Test-Path (Join-Path $here "kiosk-start.ps1")) {
  Copy-Item (Join-Path $here "kiosk-start.ps1") "$InstallDir\kiosk-start.ps1" -Force
}

# --- ffmpeg (нужен для ingest скачанного медиа) ---
if (-not (Test-Path "$InstallDir\ffmpeg\ffmpeg.exe")) {
  Write-Host "==> Скачиваю ffmpeg для Windows…"
  try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $zip = Join-Path $env:TEMP "ledcast-ffmpeg.zip"
    Invoke-WebRequest -Uri $FfmpegUrl -OutFile $zip -UseBasicParsing
    $ex = Join-Path $env:TEMP "ledcast-ffmpeg"
    if (Test-Path $ex) { Remove-Item $ex -Recurse -Force }
    Expand-Archive -Path $zip -DestinationPath $ex -Force
    $ff = Get-ChildItem $ex -Recurse -Filter ffmpeg.exe | Select-Object -First 1
    if (-not $ff) { throw "ffmpeg.exe не найден в архиве" }
    Copy-Item $ff.FullName "$InstallDir\ffmpeg\ffmpeg.exe" -Force
    Copy-Item (Join-Path $ff.Directory.FullName "ffprobe.exe") "$InstallDir\ffmpeg\ffprobe.exe" -Force
    Write-Host "   ffmpeg готов."
  } catch {
    Write-Warning "Не удалось скачать ffmpeg ($_). Положи ffmpeg.exe и ffprobe.exe в $InstallDir\ffmpeg вручную."
  }
}

# --- задача backend: старт при загрузке, SYSTEM, без лимита времени ---
Write-Host "==> Задача $BackendTask (старт при загрузке системы)"
$runPs = "$InstallDir\run-backend.ps1"
$argBackend = "-ExecutionPolicy Bypass -WindowStyle Hidden -NonInteractive -File `"$runPs`""
$aB = New-ScheduledTaskAction -Execute "powershell.exe" -Argument $argBackend -WorkingDirectory $InstallDir
$tB = New-ScheduledTaskTrigger -AtStartup
$pB = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
$sB = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
      -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) `
      -ExecutionTimeLimit ([TimeSpan]::Zero) -StartWhenAvailable
Register-ScheduledTask -TaskName $BackendTask -Action $aB -Trigger $tB `
  -Principal $pB -Settings $sB -Force | Out-Null

# Запускаем backend сразу (главное). Kiosk ниже — некритичен.
Start-ScheduledTask -TaskName $BackendTask
Start-Sleep -Seconds 3

# --- задача kiosk (опц.): браузер на весь экран при входе пользователя ---
if ($WithKiosk -and (Test-Path "$InstallDir\kiosk-start.ps1")) {
  Write-Host "==> Задача $KioskTask (браузер на весь экран при входе)"
  try {
    # Консольный пользователь (в чьей сессии крутится kiosk). На локализованной
    # Windows группу "BUILTIN\Users" не резолвит (0x80070534) — берём юзера явно.
    $kioskUser = (Get-CimInstance Win32_ComputerSystem -ErrorAction Stop).UserName
    if (-not $kioskUser) { $kioskUser = "$env:USERDOMAIN\$env:USERNAME" }
    $argKiosk = "-ExecutionPolicy Bypass -WindowStyle Hidden -File `"$InstallDir\kiosk-start.ps1`" -Url http://localhost:$Port/ -HealthUrl http://localhost:$Port/api/health -Monitor $Monitor"
    $aK = New-ScheduledTaskAction -Execute "powershell.exe" -Argument $argKiosk
    $tK = New-ScheduledTaskTrigger -AtLogOn
    $pK = New-ScheduledTaskPrincipal -UserId $kioskUser -LogonType Interactive -RunLevel Highest
    $sK = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
          -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit ([TimeSpan]::Zero)
    Register-ScheduledTask -TaskName $KioskTask -Action $aK -Trigger $tK `
      -Principal $pK -Settings $sK -Force | Out-Null
    Write-Host "   kiosk для $kioskUser"
  } catch {
    Write-Warning "Kiosk-задачу создать не удалось ($_). Плеер работает; экран открой браузером на http://localhost:$Port/ вручную."
  }
}

Write-Host @"

✅ Установлено в $InstallDir. Плеер = $PlayerId → hub $HubUrl
   $BackendTask  → старт при загрузке (SYSTEM), авто-рестарт при сбое (каждые 5с)
$(if ($WithKiosk) { "   $KioskTask    → браузер на весь экран при входе пользователя (монитор #$Monitor)" })

Проверка:   http://localhost:$Port/api/health   и в hub → «Раздача» экран станет online
Логи:       Get-ScheduledTask $BackendTask | Get-ScheduledTaskInfo
Обновить токен/настройки: отредактируй $InstallDir\config.ps1, затем
            Stop-ScheduledTask $BackendTask ; Start-ScheduledTask $BackendTask
Снести:     powershell -ExecutionPolicy Bypass -File .\install.ps1 -Uninstall

Для 24/7 без ручного входа (если нужен kiosk): включи автологин (netplwiz).
"@
