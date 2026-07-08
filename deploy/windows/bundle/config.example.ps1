# Конфиг pull-плеера (Windows). Скопируй в config.ps1 и заполни значениями из
# hub → «Экраны → Конфиг» (spec_7.9). config.ps1 не передавай третьим лицам —
# в нём секрет-токен.

# --- идентичность (должна совпадать с id экрана в реестре hub) ---
$PlayerId   = "abaya-5"
$PlayerName = "Экран №5 (Абая)"

# --- подключение к hub ---
$HubUrl     = "http://192.168.8.5:9090"          # как ЭТОТ ПК достучится до hub
$HubToken   = "<pull-token-из-провижн-бандла>"    # секрет
$HubNatsUrl = ""                                  # tls://nats:4222 или пусто (только поллинг)

# --- сеть/поведение ---
$AllowPrivate = $true      # $true если hub на приватном IP (LAN/VPN); $false для публичного https
$ReportEvery  = "30s"      # период heartbeat в hub
$Tz           = "Asia/Almaty"

# --- локальные параметры ---
$Port       = 8080         # порт плеера (renderer/admin: http://localhost:8080/)
$InstallDir = "C:\ledcast" # куда установить (exe + data + ffmpeg)
$WithKiosk  = $true        # $true = открывать браузер на весь экран (LED-дисплей)
$Monitor    = 0            # монитор для kiosk (0 = основной)
