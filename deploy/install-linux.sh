#!/usr/bin/env bash
# ─────────────────────────────────────────────────────────────────────────────
# ledcast — установка на Ubuntu/Debian киоск-ПК ОДНОЙ командой.
# Запустить один раз:   sudo ./deploy/install-linux.sh
# Дальше при каждом старте ПК плеер сам поднимается на весь экран (cage+chromium),
# backend и watchdog — под systemd. Удаление:  sudo ./deploy/install-linux.sh --uninstall
# ─────────────────────────────────────────────────────────────────────────────
set -euo pipefail

USER_NAME=ledcast
INSTALL=/opt/ledcast
DATA=/var/lib/ledcast
PORT="${LEDCAST_PORT:-8080}"

[ "$(id -u)" -eq 0 ] || { echo "Запусти через sudo: sudo $0"; exit 1; }
SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"   # корень репозитория

# ── Удаление ────────────────────────────────────────────────────────────────
if [ "${1:-}" = "--uninstall" ]; then
  systemctl disable --now ledcast-watchdog.service ledcast-backend.service 2>/dev/null || true
  rm -f /etc/systemd/system/ledcast-*.service
  rm -f /etc/systemd/system/getty@tty1.service.d/autologin.conf
  rm -f /etc/default/ledcast
  rm -f /etc/chromium/policies/managed/ledcast.json /etc/chromium-browser/policies/managed/ledcast.json
  systemctl daemon-reload
  echo "ledcast удалён (данные в $DATA сохранены). Перезагрузи ПК."
  exit 0
fi

# ── Бинарь ──────────────────────────────────────────────────────────────────
BIN="${LEDCAST_BIN:-$SRC/bin/ledcast}"
if [ ! -x "$BIN" ]; then
  echo "Не найден бинарь $BIN."
  echo "Собери под Linux на dev-машине:  GOOS=linux GOARCH=amd64 ./scripts/build.sh"
  echo "(или GOARCH=arm64 для ARM мини-ПК), скопируй репозиторий на этот ПК и запусти снова."
  exit 1
fi

echo "==> Зависимости (cage, chromium, ffmpeg, curl, python3)"
apt-get update -qq
apt-get install -y cage ffmpeg curl python3 >/dev/null
apt-get install -y chromium >/dev/null 2>&1 || apt-get install -y chromium-browser >/dev/null
CHROME_BIN="$(command -v chromium || command -v chromium-browser || echo chromium)"

echo "==> Политика Chromium (без бара Google Translate в киоске)"
# --disable-features=Translate на части сборок бар не глушит; enterprise-политика
# TranslateEnabled=false — надёжно. Кладём в оба возможных каталога (пакет chromium
# и chromium-browser); лишний каталог безвреден.
for d in /etc/chromium/policies/managed /etc/chromium-browser/policies/managed; do
  install -d -m 0755 "$d"
  printf '{ "TranslateEnabled": false }\n' > "$d/ledcast.json"
done

echo "==> Пользователь и каталоги"
id "$USER_NAME" &>/dev/null || useradd --system --create-home --home-dir "$DATA" --shell /bin/bash "$USER_NAME"
for g in video render input seat tty; do usermod -aG "$g" "$USER_NAME" 2>/dev/null || true; done
mkdir -p "$INSTALL" "$DATA/media"
install -m 0755 "$BIN" "$INSTALL/ledcast"
rm -rf "$INSTALL/deploy"; cp -r "$SRC/deploy" "$INSTALL/deploy"
chmod +x "$INSTALL/deploy/"*.sh
chown -R "$USER_NAME:$USER_NAME" "$INSTALL" "$DATA"

echo "==> Конфиг /etc/default/ledcast"
cat > /etc/default/ledcast <<EOF
# Параметры запуска ledcast (читаются kiosk-start.sh и юнитами).
CHROMIUM=$CHROME_BIN
LEDCAST_URL=http://localhost:$PORT/api/health
EOF

echo "==> systemd: backend + watchdog"
cp "$INSTALL/deploy/systemd/ledcast-backend.service"  /etc/systemd/system/
cp "$INSTALL/deploy/systemd/ledcast-watchdog.service" /etc/systemd/system/
# Прокидываем порт в ExecStart backend, если отличается от дефолта.
sed -i "s|--addr :8080|--addr :$PORT|" /etc/systemd/system/ledcast-backend.service
systemctl daemon-reload
systemctl enable --now ledcast-backend.service
systemctl enable ledcast-watchdog.service

echo "==> Автологин на tty1 (нужен seat для cage)"
mkdir -p /etc/systemd/system/getty@tty1.service.d
cat > /etc/systemd/system/getty@tty1.service.d/autologin.conf <<EOF
[Service]
ExecStart=
ExecStart=-/sbin/agetty --autologin $USER_NAME --noclear %I \$TERM
EOF

echo "==> Запуск киоска при логине на tty1"
PROFILE="$DATA/.bash_profile"
if ! grep -q "ledcast kiosk" "$PROFILE" 2>/dev/null; then
  cat >> "$PROFILE" <<'EOF'

# ledcast kiosk: на первом терминале запускаем плеер на весь экран (cage+chromium)
if [ "$(tty)" = "/dev/tty1" ] && [ -z "${WAYLAND_DISPLAY:-}" ] && [ -z "${DISPLAY:-}" ]; then
  exec /opt/ledcast/deploy/kiosk-start.sh
fi
EOF
  chown "$USER_NAME:$USER_NAME" "$PROFILE"
fi

systemctl set-default multi-user.target >/dev/null
systemctl daemon-reload

cat <<EOF

✅ Установлено. Перезагрузи ПК:   sudo reboot
   После старта: backend (systemd) + Chromium-kiosk на весь экран автоматически.

   Управление:   http://<ip-этого-ПК>:$PORT/admin/   (с ноутбука/телефона)
   Логи:         journalctl -u ledcast-backend -f
   Снести:       sudo $INSTALL/deploy/install-linux.sh --uninstall

   ВАЖНО (§13): задай реальное разрешение панели / геометрию зон / HDMI-режим
   и GPU-флаги в $INSTALL/deploy/chromium-flags.conf.
EOF
