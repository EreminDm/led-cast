#!/usr/bin/env bash
# Dev-режим hub: backend (:9090) + Vite dev admin (:5175, прокси /api,/media).
# Открой http://localhost:5175
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO="${GO:-$HOME/.go-sdk/go/bin/go}"
command -v "$GO" >/dev/null 2>&1 || GO=go

# ffmpeg/ffprobe для медиатеки hub: если не в PATH — берём из ~/.ffmpeg-bin.
[ -x "$HOME/.ffmpeg-bin/ffmpeg" ] && export PATH="$HOME/.ffmpeg-bin:$PATH"

cleanup() { kill 0 2>/dev/null || true; }
trap cleanup EXIT INT TERM

echo "==> hub backend on :9090"
( cd "$ROOT/hub/backend" && "$GO" run ./cmd/ledcast-hub --addr :9090 ) &

echo "==> hub admin dev on :5175 (открой http://localhost:5175)"
( cd "$ROOT/hub/admin" && npm run dev ) &

wait
