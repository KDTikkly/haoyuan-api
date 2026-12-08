package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultGeminiBaseURL   = "https://generativelanguage.googleapis.com"
	DefaultDeepSeekBaseURL = "https://api.deepseek.com"
	DefaultAIChatTimeout   = 30 * time.Second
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
	GeminiAPIKey       string
	DeepSeekAPIKey     string
	GeminiBaseURL      string
	DeepSeekBaseURL    string
	AIChatTimeout      time.Duration
	AdminUsername      string
	AdminPasswordHash  string
	JWTSecret          string
	GoogleClientID     string
	AdminGoogleEmails  []string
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

	geminiBaseURL := strings.TrimSpace(os.Getenv("GEMINI_BASE_URL"))
	if geminiBaseURL == "" {
		geminiBaseURL = DefaultGeminiBaseURL
	}

	deepseekBaseURL := strings.TrimSpace(os.Getenv("DEEPSEEK_BASE_URL"))
	if deepseekBaseURL == "" {
		deepseekBaseURL = DefaultDeepSeekBaseURL
	}

	chatTimeout := DefaultAIChatTimeout
	if rawSec := strings.TrimSpace(os.Getenv("AI_CHAT_TIMEOUT_SEC")); rawSec != "" {
		sec, err := strconv.Atoi(rawSec)
		if err != nil || sec <= 0 {
			return nil, fmt.Errorf("invalid AI_CHAT_TIMEOUT_SEC %q: must be positive integer", rawSec)
		}
		chatTimeout = time.Duration(sec) * time.Second
	}

	adminUsername := strings.TrimSpace(os.Getenv("ADMIN_USERNAME"))
	if adminUsername == "" {
		adminUsername = "haoyuan"
	}

	var adminGoogleEmails []string
	if rawEmails := strings.TrimSpace(os.Getenv("ADMIN_GOOGLE_EMAILS")); rawEmails != "" {
		seen := make(map[string]struct{})
		for _, part := range strings.Split(rawEmails, ",") {
			normalized := strings.ToLower(strings.TrimSpace(part))
			if normalized == "" {
				continue
			}
			if _, exists := seen[normalized]; exists {
				continue
			}
			seen[normalized] = struct{}{}
			adminGoogleEmails = append(adminGoogleEmails, normalized)
		}
	}

	return &Config{
		Port:               port,
		Version:            version,
		DBPath:             dbPath,
		AllowedOrigins:     origins,
		AllowedOriginRegex: originRegex,
		SteamAPIKey:        strings.TrimSpace(os.Getenv("STEAM_API_KEY")),
		SteamID:            strings.TrimSpace(os.Getenv("STEAM_ID")),
		GeminiAPIKey:       strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		DeepSeekAPIKey:     strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")),
		GeminiBaseURL:      strings.TrimRight(geminiBaseURL, "/"),
		DeepSeekBaseURL:    strings.TrimRight(deepseekBaseURL, "/"),
		AIChatTimeout:      chatTimeout,
		AdminUsername:      adminUsername,
		AdminPasswordHash:  strings.TrimSpace(os.Getenv("ADMIN_PASSWORD_HASH")),
		JWTSecret:          strings.TrimSpace(os.Getenv("JWT_SECRET")),
		GoogleClientID:     strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		AdminGoogleEmails:  adminGoogleEmails,
	}, nil
}
