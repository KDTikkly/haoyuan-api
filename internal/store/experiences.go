package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ExperienceRecord is the domain model stored in the experiences SQLite table.
type ExperienceRecord struct {
	ID           string
	Category     string // work | education | research | award
	OrgZh        string
	OrgEn        string
	RoleZh       string
	RoleEn       string
	LocationZh   string
	LocationEn   string
	Lat          *float64
	Lng          *float64
	StartDate    string
	EndDate      string
	SummaryZh    string
	SummaryEn    string
	HighlightsZh []string
	HighlightsEn []string
	Tags         []string
	SortOrder    int
	UpdatedAt    string
}

const experienceSelectColumns = `
	id, category, org_zh, org_en, role_zh, role_en,
	location_zh, location_en, lat, lng, start_date, end_date,
	summary_zh, summary_en, highlights_zh, highlights_en,
	tags, sort_order, updated_at
`

// ListExperiences returns experiences ordered by sort_order ASC, start_date DESC.
// Optionally filters by category; always returns an empty slice (never nil) when no rows match.
func (s *SQLiteStore) ListExperiences(ctx context.Context, category string) ([]ExperienceRecord, error) {
	query := `SELECT ` + experienceSelectColumns + ` FROM experiences`
	var args []any
	if cat := strings.TrimSpace(category); cat != "" && cat != "all" {
		query += ` WHERE category = ?`
		args = append(args, cat)
	}
	query += ` ORDER BY sort_order ASC, start_date DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query experiences: %w", err)
	}
	defer rows.Close()

	result := make([]ExperienceRecord, 0)
	for rows.Next() {
		rec, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate experiences: %w", err)
	}
	return result, nil
}

// GetExperience fetches a single experience by ID or returns ErrNotFound.
func (s *SQLiteStore) GetExperience(ctx context.Context, id string) (ExperienceRecord, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+experienceSelectColumns+` FROM experiences WHERE id = ?`, id)
	rec, err := scanExperience(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ExperienceRecord{}, ErrNotFound
	}
	if err != nil {
		return ExperienceRecord{}, err
	}
	return rec, nil
}

// CreateExperience inserts a new experience row into SQLite. Returns ErrConflict on duplicate ID.
func (s *SQLiteStore) CreateExperience(ctx context.Context, rec ExperienceRecord) (ExperienceRecord, error) {
	hlZhJSON := marshalOrDefault(rec.HighlightsZh, "[]")
	hlEnJSON := marshalOrDefault(rec.HighlightsEn, "[]")
	tagsJSON := marshalOrDefault(rec.Tags, "[]")
	endDate := strings.TrimSpace(rec.EndDate)
	if endDate == "" {
		endDate = "present"
	}

	var latVal, lngVal any
	if rec.Lat != nil {
		latVal = *rec.Lat
	}
	if rec.Lng != nil {
		lngVal = *rec.Lng
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO experiences (
			id, category, org_zh, org_en, role_zh, role_en,
			location_zh, location_en, lat, lng, start_date, end_date,
			summary_zh, summary_en, highlights_zh, highlights_en,
			tags, sort_order
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		rec.ID, rec.Category, rec.OrgZh, rec.OrgEn, rec.RoleZh, rec.RoleEn,
		rec.LocationZh, rec.LocationEn, latVal, lngVal, rec.StartDate, endDate,
		rec.SummaryZh, rec.SummaryEn, hlZhJSON, hlEnJSON,
		tagsJSON, rec.SortOrder,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") || strings.Contains(err.Error(), "PRIMARY KEY constraint failed") {
			return ExperienceRecord{}, ErrConflict
		}
		return ExperienceRecord{}, fmt.Errorf("insert experience %q: %w", rec.ID, err)
	}
	return s.GetExperience(ctx, rec.ID)
}

// UpdateExperience updates an existing experience row. Returns ErrNotFound if absent.
func (s *SQLiteStore) UpdateExperience(ctx context.Context, rec ExperienceRecord) (ExperienceRecord, error) {
	hlZhJSON := marshalOrDefault(rec.HighlightsZh, "[]")
	hlEnJSON := marshalOrDefault(rec.HighlightsEn, "[]")
	tagsJSON := marshalOrDefault(rec.Tags, "[]")
	endDate := strings.TrimSpace(rec.EndDate)
	if endDate == "" {
		endDate = "present"
	}

	var latVal, lngVal any
	if rec.Lat != nil {
		latVal = *rec.Lat
	}
	if rec.Lng != nil {
		lngVal = *rec.Lng
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE experiences SET
			category = ?, org_zh = ?, org_en = ?, role_zh = ?, role_en = ?,
			location_zh = ?, location_en = ?, lat = ?, lng = ?, start_date = ?, end_date = ?,
			summary_zh = ?, summary_en = ?, highlights_zh = ?, highlights_en = ?,
			tags = ?, sort_order = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`,
		rec.Category, rec.OrgZh, rec.OrgEn, rec.RoleZh, rec.RoleEn,
		rec.LocationZh, rec.LocationEn, latVal, lngVal, rec.StartDate, endDate,
		rec.SummaryZh, rec.SummaryEn, hlZhJSON, hlEnJSON,
		tagsJSON, rec.SortOrder, rec.ID,
	)
	if err != nil {
		return ExperienceRecord{}, fmt.Errorf("update experience %q: %w", rec.ID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ExperienceRecord{}, fmt.Errorf("rows affected update experience %q: %w", rec.ID, err)
	}
	if affected == 0 {
		return ExperienceRecord{}, ErrNotFound
	}
	return s.GetExperience(ctx, rec.ID)
}

// DeleteExperience removes an experience row by ID. Returns ErrNotFound if absent.
func (s *SQLiteStore) DeleteExperience(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM experiences WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete experience %q: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected delete experience %q: %w", id, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func scanExperience(scanner rowScanner) (ExperienceRecord, error) {
	var (
		rec     ExperienceRecord
		lat     sql.NullFloat64
		lng     sql.NullFloat64
		hlZhRaw string
		hlEnRaw string
		tagsRaw string
	)
	if err := scanner.Scan(
		&rec.ID, &rec.Category, &rec.OrgZh, &rec.OrgEn, &rec.RoleZh, &rec.RoleEn,
		&rec.LocationZh, &rec.LocationEn, &lat, &lng, &rec.StartDate, &rec.EndDate,
		&rec.SummaryZh, &rec.SummaryEn, &hlZhRaw, &hlEnRaw,
		&tagsRaw, &rec.SortOrder, &rec.UpdatedAt,
	); err != nil {
		return ExperienceRecord{}, err
	}

	if lat.Valid {
		v := lat.Float64
		rec.Lat = &v
	}
	if lng.Valid {
		v := lng.Float64
		rec.Lng = &v
	}

	rec.HighlightsZh = make([]string, 0)
	if hlZhRaw != "" {
		_ = json.Unmarshal([]byte(hlZhRaw), &rec.HighlightsZh)
	}
	rec.HighlightsEn = make([]string, 0)
	if hlEnRaw != "" {
		_ = json.Unmarshal([]byte(hlEnRaw), &rec.HighlightsEn)
	}
	rec.Tags = make([]string, 0)
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &rec.Tags)
	}

	return rec, nil
}
