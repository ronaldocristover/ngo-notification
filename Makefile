.PHONY: run build test dev docker-up docker-down clean

APP_NAME = notification-svc

run:
	go run ./cmd/server/

build:
	go build -o bin/$(APP_NAME) ./cmd/server/

test:
	go test ./... -count=1

test-v:
	go test ./... -v -count=1

dev:
	@echo "==> Starting dev environment (Postgres + MailHog + app)"
	docker compose up -d postgres mailhog
	@echo "==> Waiting for postgres..."
	@sleep 3
	@echo "==> Running migration..."
	@psql "postgres://notification:notification@localhost:5432/notification_svc?sslmode=disable" \
		-f migrations/001_init.sql 2>/dev/null || true
	@echo "==> Starting app..."
	go run ./cmd/server/

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin/
