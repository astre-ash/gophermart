-include .env

RUN_ADDRESS ?= :8080
DATABASE_URI ?= postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable
TEST_DATABASE_URI ?= $(DATABASE_URI)
ACCRUAL_SYSTEM_ADDRESS ?= http://localhost:8081
ACCRUAL_LISTEN_ADDR ?= :8081
ACCRUAL_BIN ?= ./cmd/accrual/accrual_linux_amd64

export

SHELL := /bin/bash

.PHONY: build test-race lint clean run env-up env-down dev \
		run-accrual test-unit test-integration test-cover

build:
	@echo "Building server binary to bin/..."
	@mkdir -p bin
	go build -o ./bin/gophermart ./cmd/gophermart

test-race:
	@echo "Running tests with race detector..."
	go test -v -race ./...

lint:
	@echo "Running golangci-lint..."
	golangci-lint run ./...

clean:
	@echo "Cleaning build artifacts..."
	rm -rf bin coverage.out coverage.html

run:
	go run ./cmd/gophermart

env-up:
	docker compose up -d --wait postgres

env-down:
	docker compose down

dev: env-up run

run-accrual:
	$(ACCRUAL_BIN) -a $(ACCRUAL_LISTEN_ADDR)

test-unit:
	@echo "Running unit tests..."
	TEST_DATABASE_URI= go test -race -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | tail -n 1

test-integration: env-up
	@echo "Running full test suite with PostgreSQL..."
	TEST_DATABASE_URI="$(TEST_DATABASE_URI)" go test -race -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out

test-cover:
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"