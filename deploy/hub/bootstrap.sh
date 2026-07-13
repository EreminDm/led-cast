#!/usr/bin/env bash
# Bootstrap голого Ubuntu 24.04 (spec_12 §12): Docker Engine + compose-плагин +
# swapfile 2G (страховка от OOM при ffmpeg-ингесте на 2 ГБ RAM) + firewall.
# Идемпотентно. Запуск: sudo make bootstrap  (или  sudo bash bootstrap.sh)
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
  echo "нужен root: sudo make bootstrap" >&2
  exit 1
fi

# ── Базовые пакеты (make — для целей Makefile; curl/gnupg — для репо Docker) ──
echo "== базовые пакеты (make, curl, ca-certificates, gnupg)"
apt-get update -y
apt-get install -y make ca-certificates curl gnupg

# ── Docker Engine + compose plugin (официальный репозиторий Docker) ──
if command -v docker >/dev/null 2>&1; then
  echo "== docker уже установлен: $(docker --version)"
else
  echo "== ставлю Docker Engine + compose plugin"
  apt-get update -y
  apt-get install -y ca-certificates curl gnupg
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
  chmod a+r /etc/apt/keyrings/docker.asc
  . /etc/os-release
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu ${VERSION_CODENAME} stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -y
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  systemctl enable --now docker
fi

# Доступ к docker без sudo для пользователя (применится в НОВОЙ ssh-сессии).
usermod -aG docker "${SUDO_USER:-ubuntu}" || true

# ── swapfile 2G (у сервера 2 ГБ RAM; транскод крупного ролика может дать пик) ──
if swapon --show | grep -q '/swapfile'; then
  echo "== swapfile уже активен"
else
  echo "== создаю swapfile 2G"
  if ! fallocate -l 2G /swapfile 2>/dev/null; then
    dd if=/dev/zero of=/swapfile bs=1M count=2048
  fi
  chmod 600 /swapfile
  mkswap /swapfile
  swapon /swapfile
  grep -q '/swapfile' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
fi

# ── firewall (ufw): SSH + Caddy(80/443) + NATS(4222). ufw enable — ВРУЧНУЮ,
#    чтобы не оборвать текущую SSH-сессию. ──
if command -v ufw >/dev/null 2>&1; then
  echo "== правила ufw (22/80/443/4222)"
  ufw allow 22/tcp   || true
  ufw allow 80/tcp   || true
  ufw allow 443/tcp  || true
  ufw allow 4222/tcp || true
  echo "   правила добавлены. Включить firewall: sudo ufw enable  (проверь SSH!)"
fi

echo
echo "bootstrap готов. Дальше: make secrets"
