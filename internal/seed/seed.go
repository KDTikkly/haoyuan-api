package seed

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// FS embeds the authoritative projects.json, gaming.json, experiences.json, and all Markdown files.
//
//go:embed data/projects.json data/gaming.json data/experiences.json data/content/*.md
var FS embed.FS

// LocationSeed represents optional geographic coordinates for a project.
type LocationSeed struct {
	Name string   `json:"name"`
	Lat  *float64 `json:"lat,omitempty"`
	Lng  *float64 `json:"lng,omitempty"`
}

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
	LocationName  string
	Lat           *float64
	Lng           *float64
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

// ExperienceSeed represents a single experience row to be seeded into the experiences table.
type ExperienceSeed struct {
	ID               string
	Category         string
	OrgZh            string
	OrgEn            string
	RoleZh           string
	RoleEn           string
	LocationZh       string
	LocationEn       string
	Lat              *float64
	Lng              *float64
	StartDate        string
	EndDate          string
	SummaryZh        string
	SummaryEn        string
	HighlightsZhJSON string
	HighlightsEnJSON string
	TagsJSON         string
	SortOrder        int
}

// InitialData bundles the default datasets used by Store.SeedIfEmpty.
type InitialData struct {
	Projects       []ProjectSeed
	GamingProfiles []GamingProfileSeed
	Experiences    []ExperienceSeed
}

type rawI18n struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

type rawProject struct {
	ID            string          `json:"id"`
	Title         rawI18n         `json:"title"`
	Subtitle      rawI18n         `json:"subtitle"`
	Tags          json.RawMessage `json:"tags"`
	Cover         string          `json:"cover"`
	Description   rawI18n         `json:"description"`
	ContentType   string          `json:"content_type"`
	ContentPath   rawI18n         `json:"content_path"`
	Media         json.RawMessage `json:"media"`
	ExternalLinks json.RawMessage `json:"external_links"`
	Location      *LocationSeed   `json:"location,omitempty"`
	Featured      bool            `json:"featured"`
	Date          string          `json:"date"`
}

type rawGamingMeta struct {
	ID             string `json:"id"`
	ReviewMarkdown string `json:"reviewMarkdown"`
}

type rawExperience struct {
	ID           string          `json:"id"`
	Category     string          `json:"category"`
	OrgZh        string          `json:"org_zh"`
	OrgEn        string          `json:"org_en"`
	RoleZh       string          `json:"role_zh"`
	RoleEn       string          `json:"role_en"`
	LocationZh   string          `json:"location_zh"`
	LocationEn   string          `json:"location_en"`
	Lat          *float64        `json:"lat,omitempty"`
	Lng          *float64        `json:"lng,omitempty"`
	StartDate    string          `json:"start_date"`
	EndDate      string          `json:"end_date"`
	SummaryZh    string          `json:"summary_zh"`
	SummaryEn    string          `json:"summary_en"`
	HighlightsZh json.RawMessage `json:"highlights_zh"`
	HighlightsEn json.RawMessage `json:"highlights_en"`
	Tags         json.RawMessage `json:"tags"`
	SortOrder    int             `json:"sort_order"`
}

// LoadDefault parses the embedded projects.json, gaming.json, experiences.json, and Markdown content files.
func LoadDefault() (InitialData, error) {
	projectsRawBytes, err := FS.ReadFile("data/projects.json")
	if err != nil {
		return InitialData{}, fmt.Errorf("read embedded projects.json: %w", err)
	}

	var rawProjects []rawProject
	if err := json.Unmarshal(projectsRawBytes, &rawProjects); err != nil {
		return InitialData{}, fmt.Errorf("unmarshal embedded projects.json: %w", err)
	}

	projects := make([]ProjectSeed, 0, len(rawProjects))
	for i, rp := range rawProjects {
		contentZh, err := readEmbeddedMarkdown(rp.ContentPath.Zh)
		if err != nil {
			return InitialData{}, fmt.Errorf("read zh markdown for %q: %w", rp.ID, err)
		}
		contentEn, err := readEmbeddedMarkdown(rp.ContentPath.En)
		if err != nil {
			return InitialData{}, fmt.Errorf("read en markdown for %q: %w", rp.ID, err)
		}

		ps := ProjectSeed{
			ID:            rp.ID,
			TitleZh:       rp.Title.Zh,
			TitleEn:       rp.Title.En,
			SubtitleZh:    rp.Subtitle.Zh,
			SubtitleEn:    rp.Subtitle.En,
			DescriptionZh: rp.Description.Zh,
			DescriptionEn: rp.Description.En,
			TagsJSON:      rawOrDefault(rp.Tags, "[]"),
			CoverURL:      rp.Cover,
			ContentType:   rp.ContentType,
			MediaJSON:     rawOrDefault(rp.Media, "[]"),
			ExternalLinks: rawOrDefault(rp.ExternalLinks, "[]"),
			Featured:      rp.Featured,
			SortOrder:     i + 1,
			Date:          rp.Date,
			ContentZh:     contentZh,
			ContentEn:     contentEn,
		}
		if rp.Location != nil {
			ps.LocationName = rp.Location.Name
			ps.Lat = rp.Location.Lat
			ps.Lng = rp.Location.Lng
		}
		projects = append(projects, ps)
	}

	gamingRawBytes, err := FS.ReadFile("data/gaming.json")
	if err != nil {
		return InitialData{}, fmt.Errorf("read embedded gaming.json: %w", err)
	}

	var rawGamingItems []json.RawMessage
	if err := json.Unmarshal(gamingRawBytes, &rawGamingItems); err != nil {
		return InitialData{}, fmt.Errorf("unmarshal embedded gaming.json: %w", err)
	}

	gamingProfiles := make([]GamingProfileSeed, 0, len(rawGamingItems))
	for i, item := range rawGamingItems {
		var meta rawGamingMeta
		if err := json.Unmarshal(item, &meta); err != nil {
			return InitialData{}, fmt.Errorf("unmarshal gaming item %d: %w", i, err)
		}
		reviewMD, err := readEmbeddedMarkdown(meta.ReviewMarkdown)
		if err != nil {
			return InitialData{}, fmt.Errorf("read review markdown for %q: %w", meta.ID, err)
		}
		gamingProfiles = append(gamingProfiles, GamingProfileSeed{
			ID:          meta.ID,
			PayloadJSON: string(item),
			ReviewMD:    reviewMD,
			SortOrder:   i + 1,
		})
	}

	expRawBytes, err := FS.ReadFile("data/experiences.json")
	if err != nil {
		return InitialData{}, fmt.Errorf("read embedded experiences.json: %w", err)
	}

	var rawExperiences []rawExperience
	if err := json.Unmarshal(expRawBytes, &rawExperiences); err != nil {
		return InitialData{}, fmt.Errorf("unmarshal embedded experiences.json: %w", err)
	}

	experiences := make([]ExperienceSeed, 0, len(rawExperiences))
	for i, re := range rawExperiences {
		sortOrder := re.SortOrder
		if sortOrder == 0 {
			sortOrder = (i + 1) * 10
		}
		endDate := strings.TrimSpace(re.EndDate)
		if endDate == "" {
			endDate = "present"
		}
		experiences = append(experiences, ExperienceSeed{
			ID:               re.ID,
			Category:         re.Category,
			OrgZh:            re.OrgZh,
			OrgEn:            re.OrgEn,
			RoleZh:           re.RoleZh,
			RoleEn:           re.RoleEn,
			LocationZh:       re.LocationZh,
			LocationEn:       re.LocationEn,
			Lat:              re.Lat,
			Lng:              re.Lng,
			StartDate:        re.StartDate,
			EndDate:          endDate,
			SummaryZh:        re.SummaryZh,
			SummaryEn:        re.SummaryEn,
			HighlightsZhJSON: rawOrDefault(re.HighlightsZh, "[]"),
			HighlightsEnJSON: rawOrDefault(re.HighlightsEn, "[]"),
			TagsJSON:         rawOrDefault(re.Tags, "[]"),
			SortOrder:        sortOrder,
		})
	}

	return InitialData{
		Projects:       projects,
		GamingProfiles: gamingProfiles,
		Experiences:    experiences,
	}, nil
}

// readEmbeddedMarkdown resolves paths like "/data/content/foo.md" safely inside embed.FS "data/content/".
func readEmbeddedMarkdown(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", nil
	}
	cleaned := path.Clean(strings.TrimPrefix(trimmed, "/"))
	if !strings.HasPrefix(cleaned, "data/content/") {
		return "", fmt.Errorf("invalid embedded markdown path: %q", p)
	}
	b, err := FS.ReadFile(cleaned)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func rawOrDefault(raw json.RawMessage, fallback string) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return fallback
	}
	return s
}
