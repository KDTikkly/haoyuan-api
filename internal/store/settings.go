package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	SettingKeySiteTheme = "site_theme"
	SiteThemeDefault    = "default"
	SiteThemeChristmas  = "christmas"
)

// AvailableSiteThemes returns a fresh copy of supported site theme identifiers.
func AvailableSiteThemes() []string {
	return []string{SiteThemeDefault, SiteThemeChristmas}
}

// SiteThemeSetting represents the persisted global site theme configuration.
type SiteThemeSetting struct {
	Theme     string `json:"theme"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ErrInvalidSiteTheme is returned when an unsupported site theme identifier is supplied.
var ErrInvalidSiteTheme = errors.New("invalid site theme")

// IsValidSiteTheme checks whether theme matches a supported site theme identifier.
func IsValidSiteTheme(theme string) bool {
	return theme == SiteThemeDefault || theme == SiteThemeChristmas
}

// GetSiteTheme retrieves the global site theme from site_settings, defaulting to "default".
func (s *SQLiteStore) GetSiteTheme(ctx context.Context) (SiteThemeSetting, error) {
	var val, updatedAt string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT value, updated_at FROM site_settings WHERE key = ?`,
		SettingKeySiteTheme,
	).Scan(&val, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SiteThemeSetting{Theme: SiteThemeDefault}, nil
		}
		return SiteThemeSetting{}, fmt.Errorf("query site_theme: %w", err)
	}

	normalized := strings.ToLower(strings.TrimSpace(val))
	if !IsValidSiteTheme(normalized) {
		return SiteThemeSetting{Theme: SiteThemeDefault}, nil
	}
	return SiteThemeSetting{
		Theme:     normalized,
		UpdatedAt: updatedAt,
	}, nil
}

// SetSiteTheme validates and upserts the global site theme in site_settings.
func (s *SQLiteStore) SetSiteTheme(ctx context.Context, theme string) (SiteThemeSetting, error) {
	normalized := strings.ToLower(strings.TrimSpace(theme))
	if !IsValidSiteTheme(normalized) {
		return SiteThemeSetting{}, ErrInvalidSiteTheme
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO site_settings (key, value, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		SettingKeySiteTheme,
		normalized,
		now,
	)
	if err != nil {
		return SiteThemeSetting{}, fmt.Errorf("upsert site_theme: %w", err)
	}

	return SiteThemeSetting{
		Theme:     normalized,
		UpdatedAt: now,
	}, nil
}
