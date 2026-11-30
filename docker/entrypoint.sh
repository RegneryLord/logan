#!/bin/sh
set -eu

# Контейнер стартует от root только чтобы поправить права на смонтированный
# том /data, после чего сразу сбрасывает привилегии до пользователя logan.
if [ "$(id -u)" = "0" ]; then
    mkdir -p /data
    chown -R logan:logan /data 2>/dev/null || true
    exec su-exec logan /usr/local/bin/logan "$@"
fi

exec /usr/local/bin/logan "$@"
