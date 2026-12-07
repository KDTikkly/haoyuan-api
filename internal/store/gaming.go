package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// GamingProfileRecord is the domain model stored in gaming_profiles.
type GamingProfileRecord struct {
	ID        string
	Payload   json.RawMessage
	ReviewMD  string
	SortOrder int
	UpdatedAt string
}

// ListGamingProfiles returns all gaming profiles ordered by sort_order ASC.
func (s *SQLiteStore) ListGamingProfiles(ctx context.Context) ([]GamingProfileRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, payload, review_md, sort_order, updated_at
		FROM gaming_profiles
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query gaming_profiles: %w", err)
	}
	defer rows.Close()

	result := make([]GamingProfileRecord, 0)
	for rows.Next() {
		var (
			rec        GamingProfileRecord
			payloadRaw string
		)
		if err := rows.Scan(&rec.ID, &payloadRaw, &rec.ReviewMD, &rec.SortOrder, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan gaming_profile: %w", err)
		}
		if payloadRaw == "" {
			payloadRaw = "{}"
		}
		rec.Payload = json.RawMessage(payloadRaw)
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate gaming_profiles: %w", err)
	}
	return result, nil
}

// GetGamingProfileByID returns a single gaming profile by ID or ErrNotFound.
func (s *SQLiteStore) GetGamingProfileByID(ctx context.Context, id string) (GamingProfileRecord, error) {
	var (
		rec        GamingProfileRecord
		payloadRaw string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, payload, review_md, sort_order, updated_at
		FROM gaming_profiles
		WHERE id = ?
	`, id).Scan(&rec.ID, &payloadRaw, &rec.ReviewMD, &rec.SortOrder, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return GamingProfileRecord{}, ErrNotFound
	}
	if err != nil {
		return GamingProfileRecord{}, fmt.Errorf("query gaming_profile %q: %w", id, err)
	}
	if payloadRaw == "" {
		payloadRaw = "{}"
	}
	rec.Payload = json.RawMessage(payloadRaw)
	return rec, nil
}
