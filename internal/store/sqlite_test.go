package store

import (
	"context"
	"testing"

	"portfolio/internal/seed"
)

func TestOpenSQLite_MemorySchemaAndPing(t *testing.T) {
	s, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite(:memory:) failed: %v", err)
	}
	defer s.Close()

	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	// Verify both tables exist
	for _, table := range []string{"projects", "gaming_profiles"} {
		var name string
		err := s.DB().QueryRow(
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`,
			table,
		).Scan(&name)
		if err != nil {
			t.Fatalf("expected table %q to exist: %v", table, err)
		}
	}

	// Verify busy_timeout pragma took effect
	var busyTimeout int
	if err := s.DB().QueryRow(`PRAGMA busy_timeout;`).Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout pragma: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("expected busy_timeout=5000, got %d", busyTimeout)
	}
}

func TestSQLiteStore_SeedIfEmptyIsIdempotent(t *testing.T) {
	s, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite(:memory:) failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	initial := seed.InitialData{
		Projects: []seed.ProjectSeed{
			{
				ID:            "cosmolyra",
				TitleZh:       "Cosmolyra",
				TitleEn:       "Cosmolyra",
				SubtitleZh:    "多智能体模拟与交易平台",
				SubtitleEn:    "Multi-Agent Simulation & Trading Platform",
				TagsJSON:      `["Web3","AI"]`,
				CoverURL:      "https://example.com/cosmolyra.png",
				Featured:      true,
				SortOrder:     1,
				Date:          "2025-09",
				ContentZh:     "# 中文内容",
				ContentEn:     "# English Content",
			},
		},
		GamingProfiles: []seed.GamingProfileSeed{
			{
				ID:          "zenless-zone-zero",
				PayloadJSON: `{"title":"绝区零"}`,
				ReviewMD:    "# ZZZ Review",
				SortOrder:   1,
			},
		},
	}

	// First seed populates both tables
	if err := s.SeedIfEmpty(ctx, initial); err != nil {
		t.Fatalf("first SeedIfEmpty failed: %v", err)
	}

	// Second seed with different data must NOT overwrite or duplicate rows
	second := seed.InitialData{
		Projects: []seed.ProjectSeed{
			{ID: "another-project", TitleZh: "不应插入", TitleEn: "Should Not Insert"},
		},
		GamingProfiles: []seed.GamingProfileSeed{
			{ID: "another-game", PayloadJSON: `{}`},
		},
	}
	if err := s.SeedIfEmpty(ctx, second); err != nil {
		t.Fatalf("second SeedIfEmpty failed: %v", err)
	}

	var projCount, gameCount int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&projCount); err != nil {
		t.Fatalf("count projects: %v", err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM gaming_profiles`).Scan(&gameCount); err != nil {
		t.Fatalf("count gaming_profiles: %v", err)
	}

	if projCount != 1 {
		t.Fatalf("expected 1 project after idempotent seed, got %d", projCount)
	}
	if gameCount != 1 {
		t.Fatalf("expected 1 gaming profile after idempotent seed, got %d", gameCount)
	}
}

func TestSQLiteStore_ExperiencesSeedAndCleanupIdempotent(t *testing.T) {
	s, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite(:memory:) failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()

	// Pre-populate a legacy Engineering Physics RA record that must be purged idempotently.
	if _, err := s.CreateExperience(ctx, ExperienceRecord{
		ID:        "sztu-engineering-physics-ra",
		Category:  "research",
		OrgZh:     "深圳技术大学 工程物理学院",
		OrgEn:     "SZTU College of Engineering Physics",
		RoleZh:    "研究助理（科研项目管理）",
		RoleEn:    "Research Assistant",
		StartDate: "2023-03",
		EndDate:   "2023-09",
	}); err != nil {
		t.Fatalf("pre-insert legacy RA record: %v", err)
	}

	data, err := seed.LoadDefault()
	if err != nil {
		t.Fatalf("seed.LoadDefault: %v", err)
	}
	if len(data.Experiences) == 0 {
		t.Fatalf("expected non-empty default experiences seed")
	}

	// Run SeedIfEmpty twice to verify idempotency.
	if err := s.SeedIfEmpty(ctx, data); err != nil {
		t.Fatalf("first SeedIfEmpty failed: %v", err)
	}
	if err := s.SeedIfEmpty(ctx, data); err != nil {
		t.Fatalf("second SeedIfEmpty failed: %v", err)
	}

	// 1. Legacy Engineering Physics RA record must be gone.
	all, err := s.ListExperiences(ctx, "")
	if err != nil {
		t.Fatalf("ListExperiences: %v", err)
	}
	if len(all) != len(data.Experiences) {
		t.Fatalf("expected %d seeded experiences after idempotent re-seed, got %d", len(data.Experiences), len(all))
	}
	for _, exp := range all {
		if exp.ID == "sztu-engineering-physics-ra" || exp.OrgZh == "深圳技术大学 工程物理学院" {
			t.Fatalf("legacy Engineering Physics RA record was not removed: %+v", exp)
		}
	}

	// 2. Work items must be reverse-chronological: PikPak (2026-04) #1, Tencent Bodian (2026-01) #2.
	works, err := s.ListExperiences(ctx, "work")
	if err != nil {
		t.Fatalf("ListExperiences(work): %v", err)
	}
	if len(works) < 4 {
		t.Fatalf("expected at least 4 work experiences, got %d", len(works))
	}
	if works[0].ID != "xunlei-pikpak" || works[0].StartDate != "2026-04" {
		t.Fatalf("expected work[0] to be xunlei-pikpak (2026-04), got %s (%s)", works[0].ID, works[0].StartDate)
	}
	if works[1].ID != "tencent-bodian" || works[1].StartDate != "2026-01" {
		t.Fatalf("expected work[1] to be tencent-bodian (2026-01), got %s (%s)", works[1].ID, works[1].StartDate)
	}
	if works[2].ID != "qiyue-optoelectronics" || works[3].ID != "bank-of-china" {
		t.Fatalf("expected qiyue-optoelectronics and bank-of-china next, got %s, %s", works[2].ID, works[3].ID)
	}

	// 3. Preserved research (ICMC + ACG Club) must still exist.
	research, err := s.ListExperiences(ctx, "research")
	if err != nil {
		t.Fatalf("ListExperiences(research): %v", err)
	}
	if len(research) != 2 || research[0].ID != "sztu-icmc-research" {
		t.Fatalf("expected 2 research entries starting with sztu-icmc-research, got %+v", research)
	}
}
