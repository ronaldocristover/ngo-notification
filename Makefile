.PHONY: run build test test-v test-integration test-race dev db-up db-migrate docker-up docker-down clean

APP_NAME = notification-svc

MYSQL_TEST_DSN ?= notification:notification@tcp(127.0.0.1:3306)/notification_svc?parseTime=true&loc=UTC&timeTruncate=1us&charset=utf8mb4&tinyInt1IsBool=true&multiStatements=true&time_zone=%27%2B00%3A00%27

run:
	go run ./cmd/server/

build:
	go build -o bin/$(APP_NAME) ./cmd/server/

test:
	go test ./... -count=1

test-v:
	go test ./... -v -count=1

test-integration:
	MYSQL_TEST_DSN='$(MYSQL_TEST_DSN)' go test ./... -count=1

test-race:
	MYSQL_TEST_DSN='$(MYSQL_TEST_DSN)' go test -race ./... -count=1

db-up:
	docker compose up -d mysql mailhog

db-migrate:
	docker compose exec -T -e MYSQL_PWD=$${DB_PASSWORD:-notification} mysql \
		mysql -u notification notification_svc < migrations/001_init.sql

dev:
	@echo "==> Starting dev environment (MySQL + MailHog + app)"
	docker compose up -d mysql mailhog
	@echo "==> Waiting for MySQL..."
	@until docker compose exec -T mysql mysqladmin ping -h 127.0.0.1 -u notification -p$${DB_PASSWORD:-notification} --silent >/dev/null 2>&1; do sleep 1; done
	@echo "==> Running migration..."
	@$(MAKE) db-migrate
	@echo "==> Starting app..."
	go run ./cmd/server/

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin/
