# Запускается задачей планировщика ledcast-player при загрузке системы (SYSTEM).
# Читает config.ps1 рядом, выставляет env, запускает ledcast.exe и перезапускает
# его при падении (рестарт-луп). Reboot покрывает триггер AtStartup самой задачи.
$ErrorActionPreference = "Stop"
$dir = Split-Path -Parent $MyInvocation.MyCommand.Path
. (Join-Path $dir "config.ps1")

# Идентичность и креды hub плеер читает из env (spec_5/7.4).
$env:LEDCAST_PLAYER_ID   = $PlayerId
$env:LEDCAST_PLAYER_NAME = $PlayerName
$env:LEDCAST_HUB_URL     = $HubUrl
$env:LEDCAST_HUB_TOKEN   = $HubToken
if ($HubNatsUrl) { $env:LEDCAST_HUB_NATS_URL = $HubNatsUrl }
if ($Tz)         { $env:TZ = $Tz }

$data = Join-Path $dir "data"
New-Item -ItemType Directory -Force -Path (Join-Path $data "media") | Out-Null

$a = @(
  "--addr", ":$Port",
  "--db",      (Join-Path $data "ledcast.db"),
  "--media",   (Join-Path $data "media"),
  "--ffmpeg",  (Join-Path $dir "ffmpeg\ffmpeg.exe"),
  "--ffprobe", (Join-Path $dir "ffmpeg\ffprobe.exe")
)
if ($AllowPrivate) { $a += "--transfer-allow-private" }
if ($ReportEvery)  { $a += @("--hub-report-every", $ReportEvery) }

$exe = Join-Path $dir "ledcast.exe"
while ($true) {
  try { & $exe @a } catch { Write-Host "ledcast упал: $_" }
  Start-Sleep -Seconds 5   # авто-рестарт при сбое
}
