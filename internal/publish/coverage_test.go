package publish

import (
	"context"
	"fmt"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupCoverageDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&model.PublishGroup{},
		&model.PublishGroupMember{},
		&model.PublishTask{},
		&model.PublishCandidate{},
		&model.PublishResultRecord{},
		&model.RSSSubscription{},
		&model.SiteFieldMapping{},
		&model.PublishExclusion{},
		&model.ClientConfig{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestPipeline_OnTorrents_WithWatcherError(t *testing.T) {
	db := setupCoverageDB(t)
	p := NewPipeline(db, zap.NewNop(), nil)

	p.SetCompletionWatcher(&mockCompletionWatcher{
		submitFn: func(ctx context.Context, candidate model.PublishCandidate) error {
			return fmt.Errorf("watcher error")
		},
	})

	events := []model.TorrentEvent{
		{
			SiteName:        "site1",
			TorrentID:       "t-001",
			Title:           "Test Movie",
			Size:            1073741824,
			InfoHash:        "abc123",
			MatchedRuleName: "auto-publish",
		},
	}

	if err := p.OnTorrents(context.Background(), events); err != nil {
		t.Fatal(err)
	}
}

func TestPipeline_mapFieldValues_ResolutionFallback(t *testing.T) {
	db := setupCoverageDB(t)
	p := NewPipeline(db, zap.NewNop(), nil)
	ctx := context.Background()

	mappings := []model.SiteFieldMapping{
		{SiteName: "target", FieldType: "resolution", SourceValue: "1080p", TargetValue: "HD"},
	}
	for _, m := range mappings {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}

	fields := map[string]string{
		"resolution": "1080p",
	}
	p.mapFieldValues(ctx, "target", fields)

	if fields["resolution"] != "HD" {
		t.Errorf("expected resolution fallback to work, got %q", fields["resolution"])
	}
}

func TestPipeline_mapFieldValues_CodecFallback(t *testing.T) {
	db := setupCoverageDB(t)
	p := NewPipeline(db, zap.NewNop(), nil)
	ctx := context.Background()

	mappings := []model.SiteFieldMapping{
		{SiteName: "target", FieldType: "videoCodec", SourceValue: "x265", TargetValue: "HEVC"},
	}
	for _, m := range mappings {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}

	fields := map[string]string{
		"codec": "x265",
	}
	p.mapFieldValues(ctx, "target", fields)

	if fields["codec"] != "HEVC" {
		t.Errorf("expected codec fallback to work, got %q", fields["codec"])
	}
}

func TestPipeline_mapFieldValues_SourceFallback(t *testing.T) {
	db := setupCoverageDB(t)
	p := NewPipeline(db, zap.NewNop(), nil)
	ctx := context.Background()

	mappings := []model.SiteFieldMapping{
		{SiteName: "target", FieldType: "source", SourceValue: "blu-ray", TargetValue: "BluRay"},
	}
	for _, m := range mappings {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}

	fields := map[string]string{
		"source": "blu-ray",
	}
	p.mapFieldValues(ctx, "target", fields)

	if fields["source"] != "BluRay" {
		t.Errorf("expected source fallback to work, got %q", fields["source"])
	}
}

type mockCompletionWatcher struct {
	submitFn func(ctx context.Context, candidate model.PublishCandidate) error
}

func (m *mockCompletionWatcher) Start(ctx context.Context) error { return nil }
func (m *mockCompletionWatcher) Stop()                           {}
func (m *mockCompletionWatcher) Watch(ctx context.Context, clientUID uint, infoHash string, candidateID uint) error {
	return nil
}
func (m *mockCompletionWatcher) SubmitCandidate(ctx context.Context, candidate model.PublishCandidate) error {
	if m.submitFn != nil {
		return m.submitFn(ctx, candidate)
	}
	return nil
}
