# ledcast player — runtime-образ из ПРЕДсобранных бинарей (без репозитория,
# без Go/Node). Собирается на целевой машине за ~минуту: base + ffmpeg + бинари.
# В образе оба арха; нужный выбирает entrypoint по uname — не зависит от билдера
# (работает и без BuildKit).
#
#   docker compose up -d --build     # (см. README.md)
FROM debian:bookworm-slim

# ffmpeg/ffprobe — ingest; ca-certificates — HTTPS к hub; tzdata — TZ; curl — health.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/*

# Оба бинаря (self-contained: renderer + admin внутри); entrypoint берёт нужный.
COPY ledcast-linux-amd64 ledcast-linux-arm64 /usr/local/bin/
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/ledcast-linux-amd64 /usr/local/bin/ledcast-linux-arm64 \
      /usr/local/bin/entrypoint.sh && mkdir -p /data

VOLUME ["/data"]
EXPOSE 8080
ENV TZ=Asia/Almaty

HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/api/health >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
