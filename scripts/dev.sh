#!/usr/bin/env bash
# Dev-режим: backend (:8080) + Vite dev-сервер renderer'а (:5173 c HMR, прокси /api,/ws).
# Открой http://localhost:5173
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

# ffmpeg/ffprobe (ingest, M4): если не в PATH — берём из ~/.ffmpeg-bin.
[ -x "$HOME/.ffmpeg-bin/ffmpeg" ] && export PATH="$HOME/.ffmpeg-bin:$PATH"

cleanup() { kill 0 2>/dev/null || true; }
trap cleanup EXIT INT TERM

# Привязка к hub (spec_7.4/7.7): если задан HUB_URL — плеер шлёт репорты в hub и
# экран становится online. HUB_TOKEN — pull-токен экрана, PLAYER_ID — его id.
HUB_ARGS=()
if [ -n "${HUB_URL:-}" ]; then
  # --transfer-allow-private: hub локальный (loopback/LAN), иначе media-sync режет
  # SSRF-защита и медиа не качается (плеер online, но ничего не играет).
  HUB_ARGS=(--hub-url "$HUB_URL" --hub-token "${HUB_TOKEN:-}" --player-id "${PLAYER_ID:-}" --transfer-allow-private)
  echo "    (привязка → hub $HUB_URL как ${PLAYER_ID:-?})"
fi

echo "==> backend on :8080"
( cd "$ROOT/backend" && "$GO" run ./cmd/ledcast --addr :8080 ${HUB_ARGS[@]+"${HUB_ARGS[@]}"} ) &

echo "==> renderer dev on :5173 (открой http://localhost:5173)"
( cd "$ROOT/renderer" && npm run dev ) &

echo "==> admin dev on :5174 (открой http://localhost:5174)"
( cd "$ROOT/admin" && npm run dev ) &

wait
