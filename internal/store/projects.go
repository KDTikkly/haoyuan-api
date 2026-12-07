package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

// ErrConflict is returned when inserting a record with a duplicate primary key.
var ErrConflict = errors.New("record already exists")

// MediaItem represents an embedded media reference on a project.
type MediaItem struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

// ExternalLink represents an external URL associated with a project.
type ExternalLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// ProjectRecord is the domain model stored in SQLite.
type ProjectRecord struct {
	ID            string
	TitleZh       string
	TitleEn       string
	SubtitleZh    string
	SubtitleEn    string
	DescriptionZh string
	DescriptionEn string
	Tags          []string
	CoverURL      string
	ContentType   string
	Media         []MediaItem
	ExternalLinks []ExternalLink
	LocationName  string
	Lat           *float64
	Lng           *float64
	Featured      bool
	SortOrder     int
	Date          string
	ContentZh     string
	ContentEn     string
	UpdatedAt     string
}

// ProjectFilter defines optional filters for ListProjects.
type ProjectFilter struct {
	Tag      string
	Featured *bool
}

const projectSelectColumns = `
	id, title_zh, title_en, subtitle_zh, subtitle_en,
	description_zh, description_en, tags, cover_url, content_type,
	media, external_links, location_name, lat, lng,
	featured, sort_order, date, content_zh, content_en, updated_at
`

// ListProjects returns projects ordered by sort_order ASC, date DESC, filtered by featured and tag.
func (s *SQLiteStore) ListProjects(ctx context.Context, filter ProjectFilter) ([]ProjectRecord, error) {
	query := `SELECT ` + projectSelectColumns + ` FROM projects`
	var args []any
	if filter.Featured != nil {
		query += ` WHERE featured = ?`
		if *filter.Featured {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	query += ` ORDER BY sort_order ASC, date DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query projects: %w", err)
	}
	defer rows.Close()

	result := make([]ProjectRecord, 0)
	for rows.Next() {
		rec, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		if filter.Tag != "" && filter.Tag != "All" && !containsTag(rec.Tags, filter.Tag) {
			continue
		}
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate projects: %w", err)
	}
	return result, nil
}

// GetProjectByID fetches a single project by ID, returning ErrNotFound if absent.
func (s *SQLiteStore) GetProjectByID(ctx context.Context, id string) (ProjectRecord, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectSelectColumns+` FROM projects WHERE id = ?`, id)
	rec, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectRecord{}, ErrNotFound
	}
	if err != nil {
		return ProjectRecord{}, err
	}
	return rec, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProject(scanner rowScanner) (ProjectRecord, error) {
	var (
		rec       ProjectRecord
		tagsRaw   string
		mediaRaw  string
		linksRaw  string
		lat       sql.NullFloat64
		lng       sql.NullFloat64
		featured  int
	)
	if err := scanner.Scan(
		&rec.ID, &rec.TitleZh, &rec.TitleEn, &rec.SubtitleZh, &rec.SubtitleEn,
		&rec.DescriptionZh, &rec.DescriptionEn, &tagsRaw, &rec.CoverURL, &rec.ContentType,
		&mediaRaw, &linksRaw, &rec.LocationName, &lat, &lng,
		&featured, &rec.SortOrder, &rec.Date, &rec.ContentZh, &rec.ContentEn, &rec.UpdatedAt,
	); err != nil {
		return ProjectRecord{}, err
	}

	rec.Featured = featured != 0
	if lat.Valid {
		v := lat.Float64
		rec.Lat = &v
	}
	if lng.Valid {
		v := lng.Float64
		rec.Lng = &v
	}

	rec.Tags = make([]string, 0)
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &rec.Tags)
	}
	rec.Media = make([]MediaItem, 0)
	if mediaRaw != "" {
		_ = json.Unmarshal([]byte(mediaRaw), &rec.Media)
	}
	rec.ExternalLinks = make([]ExternalLink, 0)
	if linksRaw != "" {
		_ = json.Unmarshal([]byte(linksRaw), &rec.ExternalLinks)
	}

	return rec, nil
}

func containsTag(tags []string, target string) bool {
	for _, t := range tags {
		if t == target {
			return true
		}
	}
	return false
}

// CreateProject inserts a new project row into SQLite. Returns ErrConflict on duplicate ID.
func (s *SQLiteStore) CreateProject(ctx context.Context, rec ProjectRecord) (ProjectRecord, error) {
	tagsJSON := marshalOrDefault(rec.Tags, "[]")
	mediaJSON := marshalOrDefault(rec.Media, "[]")
	linksJSON := marshalOrDefault(rec.ExternalLinks, "[]")
	contentType := rec.ContentType
	if contentType == "" {
		contentType = "markdown"
	}
	featured := 0
	if rec.Featured {
		featured = 1
	}
	var latVal, lngVal any
	if rec.Lat != nil {
		latVal = *rec.Lat
	}
	if rec.Lng != nil {
		lngVal = *rec.Lng
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO projects (
			id, title_zh, title_en, subtitle_zh, subtitle_en,
			description_zh, description_en, tags, cover_url, content_type,
			media, external_links, location_name, lat, lng,
			featured, sort_order, date, content_zh, content_en
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		rec.ID, rec.TitleZh, rec.TitleEn, rec.SubtitleZh, rec.SubtitleEn,
		rec.DescriptionZh, rec.DescriptionEn, tagsJSON, rec.CoverURL, contentType,
		mediaJSON, linksJSON, rec.LocationName, latVal, lngVal,
		featured, rec.SortOrder, rec.Date, rec.ContentZh, rec.ContentEn,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") || strings.Contains(err.Error(), "PRIMARY KEY constraint failed") {
			return ProjectRecord{}, ErrConflict
		}
		return ProjectRecord{}, fmt.Errorf("insert project %q: %w", rec.ID, err)
	}
	return s.GetProjectByID(ctx, rec.ID)
}

// UpdateProject updates an existing project row in SQLite. Returns ErrNotFound if absent.
func (s *SQLiteStore) UpdateProject(ctx context.Context, rec ProjectRecord) (ProjectRecord, error) {
	tagsJSON := marshalOrDefault(rec.Tags, "[]")
	mediaJSON := marshalOrDefault(rec.Media, "[]")
	linksJSON := marshalOrDefault(rec.ExternalLinks, "[]")
	contentType := rec.ContentType
	if contentType == "" {
		contentType = "markdown"
	}
	featured := 0
	if rec.Featured {
		featured = 1
	}
	var latVal, lngVal any
	if rec.Lat != nil {
		latVal = *rec.Lat
	}
	if rec.Lng != nil {
		lngVal = *rec.Lng
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE projects SET
			title_zh = ?, title_en = ?, subtitle_zh = ?, subtitle_en = ?,
			description_zh = ?, description_en = ?, tags = ?, cover_url = ?, content_type = ?,
			media = ?, external_links = ?, location_name = ?, lat = ?, lng = ?,
			featured = ?, sort_order = ?, date = ?, content_zh = ?, content_en = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`,
		rec.TitleZh, rec.TitleEn, rec.SubtitleZh, rec.SubtitleEn,
		rec.DescriptionZh, rec.DescriptionEn, tagsJSON, rec.CoverURL, contentType,
		mediaJSON, linksJSON, rec.LocationName, latVal, lngVal,
		featured, rec.SortOrder, rec.Date, rec.ContentZh, rec.ContentEn,
		rec.ID,
	)
	if err != nil {
		return ProjectRecord{}, fmt.Errorf("update project %q: %w", rec.ID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ProjectRecord{}, fmt.Errorf("rows affected update %q: %w", rec.ID, err)
	}
	if affected == 0 {
		return ProjectRecord{}, ErrNotFound
	}
	return s.GetProjectByID(ctx, rec.ID)
}

// DeleteProject removes a project row from SQLite. Returns ErrNotFound if absent.
func (s *SQLiteStore) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete project %q: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected delete %q: %w", id, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func marshalOrDefault(v any, fallback string) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return fallback
	}
	return string(b)
}
