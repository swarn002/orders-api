SHELL := /bin/sh

# Defaults target the PostgreSQL container started by `make docker-up`.
DATABASE_URL ?= postgres://orders:orders@localhost:5433/orders?sslmode=disable
SEED_PASSWORD ?= orders-demo-pass
# TEST_DATABASE_URL must point at a database the test user can use to CREATE DATABASE.
TEST_DATABASE_URL ?= postgres://localhost:5432/postgres?sslmode=disable

.DEFAULT_GOAL := help
.PHONY: help fmt vet test test-race build run seed docker-up docker-seed docker-down

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

fmt: ## Format Go source
	gofmt -w cmd internal

vet: ## Run go vet
	go vet ./...

test: ## Run unit and integration tests (requires PostgreSQL)
	TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test ./...

test-race: ## Run tests with the race detector
	TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race ./...

build: ## Build API and seed binaries into bin/
	mkdir -p bin
	go build -o bin/api ./cmd/api
	go build -o bin/seed ./cmd/seed

run: ## Run the API locally against DATABASE_URL
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/api

seed: ## Seed demo data locally using SEED_PASSWORD
	DATABASE_URL="$(DATABASE_URL)" SEED_PASSWORD="$(SEED_PASSWORD)" go run ./cmd/seed

docker-up: ## Build and start the API and PostgreSQL with Docker Compose
	docker compose up --build -d

docker-seed: ## Seed demo data inside the running API container
	docker compose exec api /app/seed

docker-down: ## Stop containers and remove the database volume
	docker compose down -v
