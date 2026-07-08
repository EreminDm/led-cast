# ─────────────────────────────────────────────────────────────────────────────
# ledcast kiosk launcher (Windows): Chrome/Edge на весь экран выбранного монитора,
# поверх всего (--kiosk), с высоким приоритетом процесса. Запускается задачей
# ledcast-kiosk при входе в систему.
# ─────────────────────────────────────────────────────────────────────────────
param(
  [string]$Url       = "http://localhost:8080/",
  [string]$HealthUrl = "http://localhost:8080/api/health",
  [int]$Monitor      = 0   # индекс монитора: 0 = основной (приоритет по отображению)
)

# 1) Ждём backend (renderer тянет с него страницу и WS).
for ($i = 0; $i -lt 120; $i++) {
  try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 $HealthUrl | Out-Null; break }
  catch { Start-Sleep -Seconds 1 }
}

# 2) Находим браузер (Chrome, иначе Edge).
$paths = @(
  "$env:ProgramFiles\Google\Chrome\Application\chrome.exe",
  "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe",
  "$env:LocalAppData\Google\Chrome\Application\chrome.exe",
  "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
  "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
)
$browser = $paths | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $browser) { Write-Error "Не найден Chrome/Edge"; exit 1 }

# 3) Координаты выбранного монитора (вывод на конкретный экран).
Add-Type -AssemblyName System.Windows.Forms
$screens = [System.Windows.Forms.Screen]::AllScreens
$idx = [Math]::Max(0, [Math]::Min($Monitor, $screens.Count - 1))
$b = $screens[$idx].Bounds
$profile = "$env:LocalAppData\ledcast-kiosk"

$flags = @(
  "--kiosk", $Url,
  "--user-data-dir=$profile",
  "--window-position=$($b.X),$($b.Y)",
  "--window-size=$($b.Width),$($b.Height)",
  "--start-fullscreen",
  "--autoplay-policy=no-user-gesture-required",
  "--noerrdialogs", "--disable-infobars",
  "--disable-features=Translate",
  "--disable-session-crashed-bubble",
  "--check-for-update-interval=31536000"
)

# 4) Запуск с высоким приоритетом (плавное видео, приоритет отрисовки).
$p = Start-Process -FilePath $browser -ArgumentList $flags -PassThru
try { $p.PriorityClass = [System.Diagnostics.ProcessPriorityClass]::High } catch {}
