.PHONY: task1-up task1-down task1-test task1-run task1-client \
        task2-up task2-down task2-test task2-run \
        task3-up task3-down task3-test task3-run task3-demo \
        test-all

# Task 1 — Offline-first sync engine
task1-up:
	cd task1-sync && docker compose up -d

task1-down:
	cd task1-sync && docker compose down

task1-test:
	cd task1-sync && go test ./...

task1-run:
	cd task1-sync && go run ./cmd/server

task1-client:
	cd task1-sync && go run ./cmd/client

# Task 2 — Multi-tenant inventory API
task2-up:
	cd task2-inventory && docker compose up -d

task2-down:
	cd task2-inventory && docker compose down

task2-test:
	cd task2-inventory && go test ./...

task2-run:
	cd task2-inventory && go run ./cmd/server

# Task 3 — Payment reliability layer
task3-up:
	cd task3-payments && docker compose up -d

task3-down:
	cd task3-payments && docker compose down

task3-test:
	cd task3-payments && go test ./...

task3-run:
	cd task3-payments && go run ./cmd/server

task3-demo:
	cd task3-payments && go run ./cmd/demo

test-all: task1-test task2-test task3-test
