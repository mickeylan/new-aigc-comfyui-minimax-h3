package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"comfyui-console/internal/models"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func assertStudioSourceProjection(t *testing.T, s *Service, id uint) string {
	t.Helper()
	source, hash, err := s.studioExecutionSource(id)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := NewShotService(s.DB).GetSceneShots(id)
	if err != nil {
		t.Fatal(err)
	}
	fragments, err := NewShotService(s.DB).ResolveDialogueFragments(id, listed)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		models.Shot
		DialogueFragments []ShotDialogueFragment `json:"dialogue_fragments"`
	}
	expected := make([]row, len(listed))
	for i, shot := range listed {
		expected[i] = row{shot, fragments[shot.ID]}
	}
	wantBytes, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	sourceBytes, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Shots json.RawMessage `json:"shots"`
	}
	if err := json.Unmarshal(sourceBytes, &got); err != nil {
		t.Fatal(err)
	}
	var wantJSON, gotJSON any
	if err := json.Unmarshal(wantBytes, &wantJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got.Shots, &gotJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wantJSON, gotJSON) {
		t.Fatalf("scene %d: reviewed list and execution source shot projections differ", id)
	}
	if hash == "" {
		t.Fatal("empty source hash")
	}
	return hash
}

func TestStudioExecutionSourceProjectionMatchesReviewedList(t *testing.T) {
	db := newTestDBWithNewModels(t)
	p := models.Project{Title: "projection"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	sc := models.Scene{ProjectID: p.ID, Content: "你好世界", Duration: 4}
	if err := db.Create(&sc).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Dialogue{ProjectID: p.ID, SceneID: sc.ID, Order: 1, Character: "林夏", SpeechType: "dialogue", Text: "你好世界"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	shots := []models.Shot{
		{SceneID: sc.ID, Order: 1, Duration: 2, DialogueRanges: []models.ShotDialogueRange{{DialogueID: d.ID, GroupKey: "group:1", StartRune: 0, EndRune: 2}}},
		{SceneID: sc.ID, Order: 2, Duration: 2, DialogueRanges: []models.ShotDialogueRange{{DialogueID: d.ID, GroupKey: "group:1", StartRune: 2, EndRune: 4}}},
	}
	if err := db.Create(&shots).Error; err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: db}
	hash := assertStudioSourceProjection(t, s, sc.ID)
	var stored []models.Shot
	if err := db.Where("scene_id = ?", sc.ID).Order("order_num ASC").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored[0].ContinuesToNext || stored[1].ContinuesFromPrevious {
		t.Fatal("read projection persisted derived continuity flags")
	}
	if err := db.Model(&d).Update("text", "您好世界").Error; err != nil {
		t.Fatal(err)
	}
	if assertStudioSourceProjection(t, s, sc.ID) == hash {
		t.Fatal("authoritative speech edit did not invalidate hash")
	}
	projected, _, err := s.studioExecutionSource(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !projected.Shots[0].ContinuesToNext || !projected.Shots[1].ContinuesFromPrevious {
		t.Fatal("source lost computed cross-shot continuity")
	}
	if err := db.Model(&d).Update("text", "短").Error; err != nil {
		t.Fatal(err)
	}
	if _, hash, err := s.studioExecutionSource(sc.ID); err == nil || hash != "" {
		t.Fatal("invalid authoritative dialogue range silently accepted")
	}
}

// Opt-in real-content check: read-only SQLite connection; no migration, settings read or model.
func TestStudioExecutionSourceProjectionRealReadOnly(t *testing.T) {
	path := os.Getenv("STUDIO_SOURCE_REAL_DB")
	if path == "" {
		t.Skip("STUDIO_SOURCE_REAL_DB not set")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open("file:"+filepath.ToSlash(absolute)+"?mode=ro"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("open read-only project database failed")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	var scenes []models.Scene
	if err := db.Where("project_id = ? AND director_source_stale = ? AND archived = ?", 1, false, false).Find(&scenes).Error; err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, sc := range scenes {
		var n int64
		if err := db.Model(&models.Shot{}).Where("scene_id = ?", sc.ID).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			continue
		}
		assertStudioSourceProjection(t, &Service{DB: db}, sc.ID)
		count++
	}
	if count == 0 {
		t.Fatal("no eligible real scenes checked")
	}
	t.Logf("READ_ONLY_SOURCE_PROJECTION_PASS=%d", count)
}
