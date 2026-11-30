# Команды разработки для logan.

ifeq ($(OS),Windows_NT)
BIN := bin/logan.exe
else
BIN := bin/logan
endif

DB ?= logan.db
PORT ?= 8080

.PHONY: all build run test race vet fmt docker-build docker-up docker-down clean help

all: build

# build: собрать бинарник в bin/
build:
	go build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/logan

# run: собрать и запустить веб-панель
run: build
	$(BIN) serve --db $(DB) --port $(PORT)

# test: юнит- и интеграционные тесты
test:
	go test ./...

# race: тесты с детектором гонок (нужны CGO и gcc)
race:
	go test -race ./...

# vet: статический анализ
vet:
	go vet ./...

# fmt: форматирование gofmt
fmt:
	gofmt -w .

# docker-build: собрать образ
docker-build:
	docker compose build

# docker-up: поднять контейнер с веб-панелью
docker-up:
	docker compose up --build

# docker-down: остановить контейнер
docker-down:
	docker compose down

# clean: удалить каталог bin/
clean:
	rm -rf bin

# help: список команд
help:
	@echo "Доступные команды:"
	@echo "  make build        — собрать bin/logan"
	@echo "  make run          — собрать и запустить serve на :$(PORT)"
	@echo "  make test         — тесты"
	@echo "  make race         — тесты с -race (нужен gcc и CGO_ENABLED=1)"
	@echo "  make vet          — go vet"
	@echo "  make fmt          — gofmt"
	@echo "  make docker-build — docker compose build"
	@echo "  make docker-up    — docker compose up --build"
	@echo "  make docker-down  — docker compose down"
	@echo "  make clean        — удалить bin/"
