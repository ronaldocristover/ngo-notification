.PHONY: run build test test-v test-integration test-nats test-race test-cover test-notification-unit test-notification-integration test-notification-all dev db-up db-migrate docker-up docker-down clean

APP_NAME = ngo-notification

MYSQL_TEST_DSN ?= notification:notification@tcp(127.0.0.1:3306)/ngo_notification?parseTime=true&loc=UTC&timeTruncate=1us&charset=utf8mb4&tinyInt1IsBool=true&multiStatements=true&time_zone=%27%2B00%3A00%27
COVER_MIN ?= 80
NATS_TEST_URL ?= nats://127.0.0.1:4223

run:
	go run ./cmd/server/

build:
	go build -o bin/$(APP_NAME) ./cmd/server/

test:
	go test ./... -count=1

test-v:
	go test ./... -v -count=1

test-integration:
	MYSQL_TEST_DSN='$(MYSQL_TEST_DSN)' go test ./... -count=1 -p 1

test-nats:
	NATS_TEST_URL='$(NATS_TEST_URL)' go test ./internal/natsjs -count=1 -p 1 -run Integration -v

test-race:
	MYSQL_TEST_DSN='$(MYSQL_TEST_DSN)' go test -race ./... -count=1 -p 1

test-cover:
	MYSQL_TEST_DSN='$(MYSQL_TEST_DSN)' go test ./... -count=1 -p 1 -coverprofile=coverage.out
	@total=$$(go tool cover -func=coverage.out | tail -1 | awk '{print $$3}' | tr -d '%'); \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { if (t+0 < m+0) { printf "coverage %.1f%% < %s%%\n", t, m; exit 1 } printf "coverage %.1f%% >= %s%%\n", t, m }'
	@rm -f coverage.out
test-notification-unit:
	./scripts/test-notification.sh unit

test-notification-integration:
	./scripts/test-notification.sh integration

test-notification-all:
	./scripts/test-notification.sh all


db-up:
	docker compose up -d mysql mailhog

db-migrate:
	@set -e; for f in migrations/*.sql; do \
		echo "applying $$f"; \
		docker compose exec -T -e MYSQL_PWD=$${DB_PASSWORD:-notification} mysql \
			mysql -u notification ngo_notification < "$$f"; \
	done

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
