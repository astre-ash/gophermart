-include .env

RUN_ADDRESS ?= :8080
DATABASE_URI ?= postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable
ACCRUAL_SYSTEM_ADDRESS ?= http://localhost:8081

export

SHELL := /bin/bash

.PHONY: build test-race clean run env-up env-down dev

build:
	@echo "Компиляция сервера в папку bin/..."
	@mkdir -p bin
	go build -o ./bin/gophermart ./cmd/gophermart

test-race:
	@echo "Запуск проверки на состояние гонки (race detector)..."
	go test -v -race ./...

clean:
	@echo "Очистка скомпилированных файлов..."
	rm -rf bin

run:
	go run ./cmd/gophermart

env-up:
	docker compose up -d --wait postgres

env-down:
	docker compose down

dev: env-up run
