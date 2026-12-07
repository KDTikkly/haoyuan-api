package seed

import "embed"

// FS embeds initial seed data files (JSON + Markdown) placed under internal/seed/data/.
// Populated in subsequent phases for idempotent SQLite seeding on cold boot.
//
//go:embed data/*
var FS embed.FS

// ProjectSeed represents a single project row to be seeded into the projects table.
type ProjectSeed struct {
	ID            string
	TitleZh       string
	TitleEn       string
	SubtitleZh    string
	SubtitleEn    string
	DescriptionZh string
	DescriptionEn string
	TagsJSON      string
	CoverURL      string
	ContentType   string
	MediaJSON     string
	ExternalLinks string
	Featured      bool
	SortOrder     int
	Date          string
	ContentZh     string
	ContentEn     string
}

// GamingProfileSeed represents a single gaming profile row to be seeded into gaming_profiles.
type GamingProfileSeed struct {
	ID          string
	PayloadJSON string
	ReviewMD    string
	SortOrder   int
}

// InitialData bundles the default datasets used by Store.SeedIfEmpty.
type InitialData struct {
	Projects       []ProjectSeed
	GamingProfiles []GamingProfileSeed
}

// LoadDefault returns the embedded seed dataset.
// Currently returns an empty set until Phase 1B migrates the static JSON/Markdown assets.
func LoadDefault() (InitialData, error) {
	return InitialData{}, nil
}
