package api

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/intake"
	"ngo-notification/internal/provider"
	"ngo-notification/internal/ratelimit"
	"ngo-notification/internal/repository"
)

type routerOptions struct {
	limiter            ratelimit.Limiter
	rateLimitPerMinute int
	rateLimitWindow    time.Duration
	authFailureLimit   int
	authFailureWindow  time.Duration
	webhookVerifier    *WebhookVerifier
	idempotencyRepo    repository.IdempotencyRepository
	idempotencyTTL     time.Duration
	bodyLimit          int
	readTimeout        time.Duration
	writeTimeout       time.Duration
	providerConfigRepo repository.ProviderConfigRepository
	providerSender     provider.Provider
}

type RouterOption func(*routerOptions)

func WithRateLimiter(limiter ratelimit.Limiter, perMinute int, window time.Duration) RouterOption {
	return func(o *routerOptions) {
		o.limiter = limiter
		o.rateLimitPerMinute = perMinute
		o.rateLimitWindow = window
	}
}

func WithAuthFailureLimiter(limiter ratelimit.Limiter, limit int, window time.Duration) RouterOption {
	return func(o *routerOptions) {
		o.limiter = limiter
		o.authFailureLimit = limit
		o.authFailureWindow = window
	}
}

func WithWebhookVerifier(verifier *WebhookVerifier) RouterOption {
	return func(o *routerOptions) {
		o.webhookVerifier = verifier
	}
}

func WithHTTPLimits(bodyLimit int, readTimeout, writeTimeout time.Duration) RouterOption {
	return func(o *routerOptions) {
		o.bodyLimit = bodyLimit
		o.readTimeout = readTimeout
		o.writeTimeout = writeTimeout
	}
}

func WithIdempotency(repo repository.IdempotencyRepository, ttl time.Duration) RouterOption {
	return func(o *routerOptions) {
		o.idempotencyRepo = repo
		o.idempotencyTTL = ttl
	}
}

func WithProviderAdmin(repo repository.ProviderConfigRepository, sender provider.Provider) RouterOption {
	return func(o *routerOptions) {
		o.providerConfigRepo = repo
		o.providerSender = sender
	}
}

func NewRouter(
	eng *engine.Engine,
	tenantRepo repository.TenantRepository,
	emailLogRepo repository.EmailLogRepository,
	proc *intake.Processor,
	healthChecks HealthChecks,
	opts ...RouterOption,
) *fiber.App {
	cfg := routerOptions{
		bodyLimit:    1 << 20,
		readTimeout:  10 * time.Second,
		writeTimeout: 30 * time.Second,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	app := fiber.New(fiber.Config{
		AppName:      "ngo-notification",
		BodyLimit:    cfg.bodyLimit,
		ReadTimeout:  cfg.readTimeout,
		WriteTimeout: cfg.writeTimeout,
	})

	app.Use(recover.New())
	app.Use(RequestIDMiddleware)
	app.Use(LoggerMiddleware)

	handler := NewHandler(eng, emailLogRepo, proc,
		WithHandlerWebhookVerifier(cfg.webhookVerifier),
		WithHandlerIdempotency(cfg.idempotencyRepo, cfg.idempotencyTTL),
	)

	app.Get("/health", NewHealthHandler(healthChecks))

	authFailureMW := authFailureMiddleware(cfg.limiter, cfg.authFailureLimit, cfg.authFailureWindow)
	rateLimitMW := rateLimitMiddleware(cfg.limiter, cfg.rateLimitPerMinute, cfg.rateLimitWindow)

	app.Post("/v1/notifications", authFailureMW, rateLimitMW, handler.IntakeNotifications)

	apiGroup := app.Group("/api/v1", authFailureMW, rateLimitMW, AuthMiddleware(tenantRepo))
	apiGroup.Post("/send", handler.Send)
	apiGroup.Get("/emails/:id", handler.GetStatus)

	if cfg.providerConfigRepo != nil {
		providerHandler := newProviderAdminHandler(cfg.providerConfigRepo, cfg.providerSender)
		apiGroup.Get("/providers", providerHandler.ListProviders)
		apiGroup.Put("/providers/sendgrid", providerHandler.UpsertSendGrid)
		apiGroup.Post("/providers/sendgrid/test", providerHandler.TestSendGrid)
	}

	webhookGroup := app.Group("/webhooks")
	webhookGroup.Post("/sendgrid", handler.WebhookSendGrid)

	return app
}
