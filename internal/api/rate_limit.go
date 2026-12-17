package api

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/ratelimit"
)

func rateLimitBucket(c *fiber.Ctx) string {
	if key := c.Get("X-API-Key"); key != "" {
		sum := sha256.Sum256([]byte(key))
		return "api:" + hex.EncodeToString(sum[:])
	}
	return "ip:" + c.IP()
}

func rateLimitMiddleware(limiter ratelimit.Limiter, limit int, window time.Duration) fiber.Handler {
	if limiter == nil || limit <= 0 || window <= 0 {
		return func(c *fiber.Ctx) error { return c.Next() }
	}
	return func(c *fiber.Ctx) error {
		allowed, retryAfter, err := limiter.Allow(
			c.UserContext(), rateLimitBucket(c), limit, window, time.Now().UTC(),
		)
		if err != nil {
			slog.ErrorContext(c.UserContext(), "rate limiter failed", "error", err)
			return c.Next()
		}
		if !allowed {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			c.Set("Retry-After", strconv.Itoa(seconds))
			return c.Status(fiber.StatusTooManyRequests).JSON(ErrorResponse{
				Error: "rate limit exceeded",
			})
		}
		return c.Next()
	}
}

func authFailureMiddleware(limiter ratelimit.Limiter, limit int, window time.Duration) fiber.Handler {
	if limiter == nil || limit <= 0 || window <= 0 {
		return func(c *fiber.Ctx) error { return c.Next() }
	}
	return func(c *fiber.Ctx) error {
		bucket := "authfail:" + c.IP()
		now := time.Now().UTC()
		if count, err := limiter.Count(c.UserContext(), bucket, window, now); err == nil && count >= limit {
			seconds := int(window.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			c.Set("Retry-After", strconv.Itoa(seconds))
			return c.Status(fiber.StatusTooManyRequests).JSON(ErrorResponse{
				Error: "too many failed authentication attempts",
			})
		} else if err != nil {
			slog.ErrorContext(c.UserContext(), "auth failure limiter count failed", "error", err)
		}

		err := c.Next()
		status := c.Response().StatusCode()
		if status == fiber.StatusUnauthorized || status == fiber.StatusForbidden {
			if _, _, lerr := limiter.Allow(c.UserContext(), bucket, limit+1, window, now); lerr != nil {
				slog.ErrorContext(c.UserContext(), "auth failure limiter update failed", "error", lerr)
			}
		}
		return err
	}
}
