package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"portfolio/internal/seed"
)

// SQLiteStore wraps a pure-Go SQLite database connection.
type SQLiteStore struct {
	db *sql.DB
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS projects (
	id             TEXT PRIMARY KEY,
	title_zh       TEXT NOT NULL,
	title_en       TEXT NOT NULL,
	subtitle_zh    TEXT NOT NULL DEFAULT '',
	subtitle_en    TEXT NOT NULL DEFAULT '',
	description_zh TEXT NOT NULL DEFAULT '',
	description_en TEXT NOT NULL DEFAULT '',
	tags           TEXT NOT NULL DEFAULT '[]',
	cover_url      TEXT NOT NULL DEFAULT '',
	content_type   TEXT NOT NULL DEFAULT 'markdown',
	media          TEXT NOT NULL DEFAULT '[]',
	external_links TEXT NOT NULL DEFAULT '[]',
	location_name  TEXT NOT NULL DEFAULT '',
	lat            REAL,
	lng            REAL,
	featured       INTEGER NOT NULL DEFAULT 0,
	sort_order     INTEGER NOT NULL DEFAULT 0,
	date           TEXT NOT NULL DEFAULT '',
	content_zh     TEXT NOT NULL DEFAULT '',
	content_en     TEXT NOT NULL DEFAULT '',
	updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS gaming_profiles (
	id         TEXT PRIMARY KEY,
	payload    TEXT NOT NULL DEFAULT '{}',
	review_md  TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS experiences (
	id            TEXT PRIMARY KEY,
	category      TEXT NOT NULL,
	org_zh        TEXT NOT NULL DEFAULT '',
	org_en        TEXT NOT NULL DEFAULT '',
	role_zh       TEXT NOT NULL DEFAULT '',
	role_en       TEXT NOT NULL DEFAULT '',
	location_zh   TEXT NOT NULL DEFAULT '',
	location_en   TEXT NOT NULL DEFAULT '',
	lat           REAL,
	lng           REAL,
	start_date    TEXT NOT NULL,
	end_date      TEXT NOT NULL DEFAULT 'present',
	summary_zh    TEXT NOT NULL DEFAULT '',
	summary_en    TEXT NOT NULL DEFAULT '',
	highlights_zh TEXT NOT NULL DEFAULT '[]',
	highlights_en TEXT NOT NULL DEFAULT '[]',
	tags          TEXT NOT NULL DEFAULT '[]',
	sort_order    INTEGER NOT NULL DEFAULT 0,
	updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS payment_orders (
	id                TEXT PRIMARY KEY,
	product_id        TEXT NOT NULL,
	product_name      TEXT NOT NULL,
	provider          TEXT NOT NULL,
	chain             TEXT NOT NULL DEFAULT '',
	asset             TEXT NOT NULL DEFAULT 'USDT',
	amount_usd        REAL NOT NULL,
	recipient_address TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL DEFAULT 'pending',
	tx_hash           TEXT,
	stripe_session_id TEXT,
	payer_address     TEXT NOT NULL DEFAULT '',
	unlock_token      TEXT NOT NULL DEFAULT '',
	created_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	paid_at           DATETIME,
	expires_at        DATETIME NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_orders_tx_hash
	ON payment_orders(tx_hash) WHERE tx_hash IS NOT NULL AND tx_hash != '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_orders_stripe_session
	ON payment_orders(stripe_session_id) WHERE stripe_session_id IS NOT NULL AND stripe_session_id != '';

CREATE TABLE IF NOT EXISTS site_settings (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

// OpenSQLite opens (or creates) a SQLite database at dbPath, configures WAL + busy_timeout
// with a single open connection, and ensures the schema tables exist.
func OpenSQLite(dbPath string) (*SQLiteStore, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("dbPath must not be empty")
	}

	if !isMemoryDSN(dbPath) {
		dir := filepath.Dir(dbPath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db directory %s: %w", dir, err)
			}
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	// SQLite allows a single writer at a time; restricting MaxOpenConns to 1
	// prevents SQLITE_BUSY contention and preserves :memory: DB lifetime.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}

	return &SQLiteStore{db: db}, nil
}

func isMemoryDSN(dsn string) bool {
	return dsn == ":memory:" || strings.Contains(dsn, "mode=memory") || strings.HasPrefix(dsn, "file::memory:")
}

// DB exposes the underlying *sql.DB for repository queries and tests.
func (s *SQLiteStore) DB() *sql.DB {
	return s.db
}

// Ping verifies database connectivity.
func (s *SQLiteStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close closes the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// SeedIfEmpty idempotently populates empty tables with initial seed data.
// If a table already contains rows, it is left untouched.
func (s *SQLiteStore) SeedIfEmpty(ctx context.Context, data seed.InitialData) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(data.Projects) > 0 {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects`).Scan(&count); err != nil {
			return fmt.Errorf("count projects: %w", err)
		}
		if count == 0 {
			stmt, err := tx.PrepareContext(ctx, `
				INSERT INTO projects (
					id, title_zh, title_en, subtitle_zh, subtitle_en,
					description_zh, description_en, tags, cover_url, content_type,
					media, external_links, location_name, lat, lng,
					featured, sort_order, date, content_zh, content_en
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				return fmt.Errorf("prepare project seed: %w", err)
			}
			for _, p := range data.Projects {
				featured := 0
				if p.Featured {
					featured = 1
				}
				tagsJSON := defaultJSON(p.TagsJSON, "[]")
				mediaJSON := defaultJSON(p.MediaJSON, "[]")
				linksJSON := defaultJSON(p.ExternalLinks, "[]")
				contentType := p.ContentType
				if contentType == "" {
					contentType = "markdown"
				}
				var latVal, lngVal any
				if p.Lat != nil {
					latVal = *p.Lat
				}
				if p.Lng != nil {
					lngVal = *p.Lng
				}
				if _, err := stmt.ExecContext(
					ctx,
					p.ID, p.TitleZh, p.TitleEn, p.SubtitleZh, p.SubtitleEn,
					p.DescriptionZh, p.DescriptionEn, tagsJSON, p.CoverURL, contentType,
					mediaJSON, linksJSON, p.LocationName, latVal, lngVal,
					featured, p.SortOrder, p.Date, p.ContentZh, p.ContentEn,
				); err != nil {
					_ = stmt.Close()
					return fmt.Errorf("insert seed project %q: %w", p.ID, err)
				}
			}
			if err := stmt.Close(); err != nil {
				return fmt.Errorf("close project seed stmt: %w", err)
			}
		}
	}

	if len(data.GamingProfiles) > 0 {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM gaming_profiles`).Scan(&count); err != nil {
			return fmt.Errorf("count gaming_profiles: %w", err)
		}
		if count == 0 {
			stmt, err := tx.PrepareContext(ctx, `
				INSERT INTO gaming_profiles (id, payload, review_md, sort_order)
				VALUES (?, ?, ?, ?)
			`)
			if err != nil {
				return fmt.Errorf("prepare gaming_profiles seed: %w", err)
			}
			for _, g := range data.GamingProfiles {
				payloadJSON := defaultJSON(g.PayloadJSON, "{}")
				if _, err := stmt.ExecContext(ctx, g.ID, payloadJSON, g.ReviewMD, g.SortOrder); err != nil {
					_ = stmt.Close()
					return fmt.Errorf("insert seed gaming_profile %q: %w", g.ID, err)
				}
			}
			if err := stmt.Close(); err != nil {
				return fmt.Errorf("close gaming_profiles seed stmt: %w", err)
			}
		}
	}

	if len(data.Experiences) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT OR IGNORE INTO experiences (
				id, category, org_zh, org_en, role_zh, role_en,
				location_zh, location_en, lat, lng, start_date, end_date,
				summary_zh, summary_en, highlights_zh, highlights_en,
				tags, sort_order
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if err != nil {
			return fmt.Errorf("prepare experiences seed: %w", err)
		}
		for _, e := range data.Experiences {
			hlZh := defaultJSON(e.HighlightsZhJSON, "[]")
			hlEn := defaultJSON(e.HighlightsEnJSON, "[]")
			tagsJSON := defaultJSON(e.TagsJSON, "[]")
			endDate := strings.TrimSpace(e.EndDate)
			if endDate == "" {
				endDate = "present"
			}
			var latVal, lngVal any
			if e.Lat != nil {
				latVal = *e.Lat
			}
			if e.Lng != nil {
				lngVal = *e.Lng
			}
			if _, err := stmt.ExecContext(
				ctx,
				e.ID, e.Category, e.OrgZh, e.OrgEn, e.RoleZh, e.RoleEn,
				e.LocationZh, e.LocationEn, latVal, lngVal, e.StartDate, endDate,
				e.SummaryZh, e.SummaryEn, hlZh, hlEn,
				tagsJSON, e.SortOrder,
			); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert seed experience %q: %w", e.ID, err)
			}
		}
		if err := stmt.Close(); err != nil {
			return fmt.Errorf("close experiences seed stmt: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}
	return nil
}

func defaultJSON(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}
