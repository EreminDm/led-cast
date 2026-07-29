# syntax=docker/dockerfile:1
# ledcast hub — single-binary hub (backend + admin) в Docker (spec_12).
# Мультистейдж: собирает admin (node) → статический Go-бинарь (CGO off) →
# тонкий runtime с ffmpeg. Арх-независимо: собирается под платформу образа
# (amd64/arm64), кросс-тулчейн на хосте не нужен — только Docker.
#
# Сборка из КОРНЯ репозитория:
#   docker build -f deploy/hub/Dockerfile -t ledcast-hub:latest .
# (проще — через deploy/hub/docker-compose.yml, см. README.md рядом.)

# ---- stage 1: фронтенд (admin) ----
FROM node:20-slim AS frontend
WORKDIR /src

# Сначала манифесты — слой npm ci кэшируется, пока не менялись зависимости.
COPY hub/admin/package.json hub/admin/package-lock.json ./admin/
RUN cd admin && npm ci

# Исходники и сборка (tsc --noEmit && vite build).
COPY hub/admin/ ./admin/
RUN cd admin && npm run build

# ---- stage 2: Go-бинарь ----
FROM golang:1.26-bookworm AS backend
WORKDIR /src/backend

# Модули — отдельным слоем для кэша.
COPY hub/backend/go.mod hub/backend/go.sum ./
RUN go mod download

# Исходники бэкенда + встроенный admin в место go:embed (all:admin).
COPY hub/backend/ ./
COPY --from=frontend /src/admin/dist/ ./internal/static/admin/

# Статический бинарь (modernc.org/sqlite — чистый Go, CGO не нужен).
ARG VERSION=docker
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/ledcast-hub ./cmd/ledcast-hub

# ---- stage 3: runtime ----
FROM debian:bookworm-slim
# ffmpeg/ffprobe — ingest/нормализация креативов (spec_6); ca-certificates — HTTPS;
# tzdata — TZ парка; curl — HEALTHCHECK.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/*

COPY --from=backend /out/ledcast-hub /usr/local/bin/ledcast-hub
COPY deploy/hub/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh && mkdir -p /data

# /data — hub.db + hub-media/ (+ nats/hub.creds ro-mount). Смонтируй volume.
VOLUME ["/data"]
EXPOSE 9090
ENV TZ=Asia/Almaty

# Проба идёт в /api/health, а не в /api/time: health заведён ровно для этого и
# не отдаёт ничего. Раньше здесь стоял /api/time, и он же был единственной
# причиной считать его открытым — маршрут ушёл бы под сессию, и контейнер
# оказался бы «unhealthy» при полностью исправном хабе.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:9090/api/health >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
