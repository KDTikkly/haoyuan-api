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

func TestSQLiteStore_ExperiencesSeedIdempotent(t *testing.T) {
	s, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite(:memory:) failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()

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

	all, err := s.ListExperiences(ctx, "")
	if err != nil {
		t.Fatalf("ListExperiences: %v", err)
	}
	if len(all) != len(data.Experiences) {
		t.Fatalf("expected %d seeded experiences after idempotent re-seed, got %d", len(data.Experiences), len(all))
	}

	// Work items must be reverse-chronological: PikPak (2026-04) -> Tencent Bodian (2026-01) -> Engineering Physics RA (2025-06) -> Qiyue -> Bank of China.
	works, err := s.ListExperiences(ctx, "work")
	if err != nil {
		t.Fatalf("ListExperiences(work): %v", err)
	}
	expectedWorkIDs := []string{
		"xunlei-pikpak",
		"tencent-bodian",
		"sztu-engineering-physics-ra",
		"qiyue-optoelectronics",
		"bank-of-china",
	}
	if len(works) != len(expectedWorkIDs) {
		t.Fatalf("expected %d work experiences, got %d", len(expectedWorkIDs), len(works))
	}
	for i, wantID := range expectedWorkIDs {
		if works[i].ID != wantID {
			t.Fatalf("work[%d]: expected %s, got %s", i, wantID, works[i].ID)
		}
	}

	// Preserved research (ICMC + ACG Club) must still exist.
	research, err := s.ListExperiences(ctx, "research")
	if err != nil {
		t.Fatalf("ListExperiences(research): %v", err)
	}
	if len(research) != 2 || research[0].ID != "sztu-icmc-research" {
		t.Fatalf("expected 2 research entries starting with sztu-icmc-research, got %+v", research)
	}
}
