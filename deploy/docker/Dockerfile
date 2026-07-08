# syntax=docker/dockerfile:1
# ledcast player — single-binary плеер (backend + renderer + admin) в Docker.
# Мультистейдж: собирает фронты (node) → статический Go-бинарь (CGO off) →
# тонкий runtime с ffmpeg. Арх-независимо: собирается под платформу образа
# (amd64/arm64), кросс-тулчейн на хосте не нужен — только Docker.
#
# Сборка из КОРНЯ репозитория:
#   docker build -f deploy/docker/Dockerfile -t ledcast-player:latest .
# (проще — через deploy/docker/docker-compose.yml, см. README.md рядом.)

# ---- stage 1: фронтенды (renderer + admin) ----
FROM node:20-slim AS frontend
WORKDIR /src

# Сначала манифесты — слой npm ci кэшируется, пока не менялись зависимости.
COPY renderer/package.json renderer/package-lock.json ./renderer/
RUN cd renderer && npm ci
COPY admin/package.json admin/package-lock.json ./admin/
RUN cd admin && npm ci

# Исходники и сборка (tsc --noEmit && vite build).
COPY renderer/ ./renderer/
RUN cd renderer && npm run build
COPY admin/ ./admin/
RUN cd admin && npm run build

# ---- stage 2: Go-бинарь ----
FROM golang:1.26-bookworm AS backend
WORKDIR /src/backend

# Модули — отдельным слоем для кэша.
COPY backend/go.mod backend/go.sum ./
RUN go mod download

# Исходники бэкенда + встроенные фронты в места go:embed (all:dist / all:admin).
COPY backend/ ./
COPY --from=frontend /src/renderer/dist/ ./internal/static/dist/
COPY --from=frontend /src/admin/dist/ ./internal/static/admin/

# Статический бинарь (modernc.org/sqlite — чистый Go, CGO не нужен).
ARG VERSION=docker
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/ledcast ./cmd/ledcast

# ---- stage 3: runtime ----
FROM debian:bookworm-slim
# ffmpeg/ffprobe — для ingest (spec_3/7.5); ca-certificates — HTTPS к hub;
# tzdata — TZ парка; curl — HEALTHCHECK.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/*

COPY --from=backend /out/ledcast /usr/local/bin/ledcast
COPY deploy/docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh && mkdir -p /data

# /data — БД (ledcast.db) + медиа (media/). Смонтируй volume, чтобы пережить рестарты.
VOLUME ["/data"]
EXPOSE 8080
ENV TZ=Asia/Almaty

# Плеер жив, если отвечает /api/health.
HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/api/health >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
