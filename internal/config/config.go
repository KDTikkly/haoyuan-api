package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	Port               string
	Version            string
	DBPath             string
	AllowedOrigins     []string
	AllowedOriginRegex *regexp.Regexp
	SteamAPIKey        string
	SteamID            string
}

// DefaultAllowedOrigins is used when ALLOWED_ORIGINS is not configured.
var DefaultAllowedOrigins = []string{
	"http://localhost:5173",
	"http://localhost:3000",
	"http://localhost:4173",
	"https://haoyuanlin.uk",
	"https://www.haoyuanlin.uk",
}

// Load reads configuration from environment variables with safe defaults.
func Load() (*Config, error) {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}

	version := strings.TrimSpace(os.Getenv("APP_VERSION"))
	if version == "" {
		version = "1.0.0-dev"
	}

	dbPath := strings.TrimSpace(os.Getenv("DB_PATH"))
	if dbPath == "" {
		dbPath = "/data/portfolio.db"
	}

	var origins []string
	if raw := strings.TrimSpace(os.Getenv("ALLOWED_ORIGINS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
	} else {
		origins = append([]string(nil), DefaultAllowedOrigins...)
	}

	var originRegex *regexp.Regexp
	if rawRegex := strings.TrimSpace(os.Getenv("ALLOWED_ORIGIN_REGEX")); rawRegex != "" {
		compiled, err := regexp.Compile(rawRegex)
		if err != nil {
			return nil, fmt.Errorf("invalid ALLOWED_ORIGIN_REGEX %q: %w", rawRegex, err)
		}
		originRegex = compiled
	}

	return &Config{
		Port:               port,
		Version:            version,
		DBPath:             dbPath,
		AllowedOrigins:     origins,
		AllowedOriginRegex: originRegex,
		SteamAPIKey:        strings.TrimSpace(os.Getenv("STEAM_API_KEY")),
		SteamID:            strings.TrimSpace(os.Getenv("STEAM_ID")),
	}, nil
}
