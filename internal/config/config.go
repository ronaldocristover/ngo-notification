package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port          int
	DatabaseURL   string
	LogLevel      string
	EncryptionKey string
	NATSURL       string
}

func Load() Config {
	return Config{
		Port:          getEnvInt("PORT", 8080),
		DatabaseURL:   getEnv("DATABASE_URL", "notification:notification@tcp(localhost:3306)/notification_svc?parseTime=true&loc=UTC&timeTruncate=1us&charset=utf8mb4&tinyInt1IsBool=true&time_zone=%27%2B00%3A00%27"),
		LogLevel:      getEnv("LOG_LEVEL", "info"),
		EncryptionKey: getEnv("ENCRYPTION_KEY", ""),
		NATSURL:       getEnv("NATS_URL", ""),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
