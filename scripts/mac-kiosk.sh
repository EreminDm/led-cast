#!/usr/bin/env bash
# Предпросмотр renderer на macOS в полноэкранном kiosk-режиме Chrome:
# никакого хрома браузера — только блоки плеера. Выход — ⌘Q.
# На боевом Linux-ПК за это отвечает cage + chromium (deploy/kiosk-start.sh).
set -euo pipefail

URL="${1:-http://localhost:8080/}"
PROFILE="${LEDCAST_KIOSK_PROFILE:-/tmp/ledcast-kiosk-profile}"

# Закрываем предыдущее preview с этим профилем (иначе флаги kiosk игнорируются).
pkill -f "user-data-dir=$PROFILE" 2>/dev/null || true
sleep 1
rm -f "$PROFILE/SingletonLock" 2>/dev/null || true

open -na "Google Chrome" --args \
  --kiosk "$URL" \
  --user-data-dir="$PROFILE" \
  --autoplay-policy=no-user-gesture-required \
  --disable-infobars \
  --disable-features=Translate \
  --noerrdialogs \
  --check-for-update-interval=31536000

echo "kiosk preview: $URL  (выход — ⌘Q)"
