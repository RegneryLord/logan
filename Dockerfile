# syntax=docker/dockerfile:1

# ---------- сборка ----------
FROM golang:1.24-alpine AS build

WORKDIR /src

# Зависимости отдельным слоем: пересобираются только при изменении go.mod/go.sum.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO не нужен: SQLite — modernc.org/sqlite (чистый Go).
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/logan ./cmd/logan

# ---------- запуск ----------
FROM alpine:latest

RUN apk add --no-cache ca-certificates tzdata su-exec \
    && mkdir -p /data \
    && addgroup -S logan \
    && adduser -S -G logan -h /data logan \
    && chown -R logan:logan /data

COPY --from=build /out/logan /usr/local/bin/logan
COPY docker/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

WORKDIR /data
EXPOSE 8080

ENTRYPOINT ["/entrypoint.sh"]
CMD ["serve", "--host", "0.0.0.0", "--port", "8080", "--db", "/data/logan.db"]
