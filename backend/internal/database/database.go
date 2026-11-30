package database

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"comfyui-console/internal/config"
	"comfyui-console/internal/models"
)

func Init(cfg *config.Config) (*gorm.DB, error) {
	dbPath, err := filepath.Abs(cfg.Storage.DBPath)
	if err != nil {
		return nil, fmt.Errorf("resolve sqlite path: %w", err)
	}
	cfg.Storage.DBPath = filepath.Clean(dbPath)
	log.Printf("[database] opening sqlite %s", cfg.Storage.DBPath)
	if err := os.MkdirAll(filepath.Dir(cfg.Storage.DBPath), 0o755); err != nil {
		return nil, err
	}
	// WAL lets readers proceed while the single SQLite writer commits. Configure pragmas
	// in the DSN so every pooled connection receives the same busy timeout and safety policy.
	params := url.Values{}
	for _, pragma := range []string{"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)"} {
		params.Add("_pragma", pragma)
	}
	dsn := "file:" + filepath.ToSlash(cfg.Storage.DBPath) + "?" + params.Encode()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("sqlite connection pool: %w", err)
	}
	// Keep the pool bounded: SQLite has one writer, while a few readers can benefit from WAL.
	sqlDB.SetMaxOpenConns(4)
	sqlDB.SetMaxIdleConns(4)
	// 早期 Skill 原型曾给 name/code 建单列唯一索引；版本化后同一技能必须共享它们。
	// 在 AutoMigrate 新的 (code, version) 联合唯一索引前清理旧索引，兼容已启动过原型的数据库。
	if db.Migrator().HasTable(&models.ProjectSkillConfig{}) && db.Migrator().HasIndex(&models.ProjectSkillConfig{}, "idx_proj_stage") {
		if err := db.Migrator().DropIndex(&models.ProjectSkillConfig{}, "idx_proj_stage"); err != nil {
			return nil, fmt.Errorf("drop obsolete project skill index: %w", err)
		}
	}
	if db.Migrator().HasTable(&models.Skill{}) {
		for _, index := range []string{"idx_skills_name", "idx_skills_code"} {
			if db.Migrator().HasIndex(&models.Skill{}, index) {
				if err := db.Migrator().DropIndex(&models.Skill{}, index); err != nil {
					return nil, fmt.Errorf("drop obsolete skill index %s: %w", index, err)
				}
			}
		}
	}
	// Archived scenes retain their original order, so the former unique order index
	// must become a normal lookup index before the archived column is introduced.
	if db.Migrator().HasTable(&models.Scene{}) && db.Migrator().HasIndex(&models.Scene{}, "idx_scene_project_generation_episode_order") {
		if err := db.Migrator().DropIndex(&models.Scene{}, "idx_scene_project_generation_episode_order"); err != nil {
			return nil, fmt.Errorf("replace obsolete unique scene order index: %w", err)
		}
	}
	if err := db.AutoMigrate(
		&models.Instance{},
		&models.Template{},
		&models.UploadFile{},
		&models.Task{},
		&models.PlaygroundRun{},
		&models.Event{},
		&models.Setting{},
		&models.Project{},
		&models.Episode{},
		&models.ScriptRevision{},
		&models.Scene{},
		&models.MergeTask{},
		&models.EditingDraft{},
		&models.Material{},
		&models.Character{},
		&models.CharacterFaceDesign{},
		&models.CharacterFaceReference{},
		&models.LocationReferenceDesign{},
		&models.LocationReferenceDesignFile{},
		&models.Asset{},
		&models.AssetVariant{},
		&models.CharacterMergeRedirect{},
		&models.Dialogue{},
		&models.VoiceStudioSRTImport{},
		&models.DialogueSynthesisBatch{},
		&models.DialogueSynthesisItem{},
		&models.ShotSplitBatch{},
		&models.ShotSplitItem{},
		&models.SceneEndState{},
		&models.GenerationSnapshot{},
		&models.PreparationStage{},
		&models.ScenePrevisualization{},
		&models.ShotPrevisFrame{},
		&models.StoryboardSheet{},
		&models.SceneOrbitTake{},
		&models.DialogueAudioCandidate{},
		&models.SceneAudioCandidate{},
		&models.Skill{},
		&models.ProjectSkillConfig{},
		&models.SkillAuditLog{},
		&models.Chapter{},
		&models.ChapterTask{},
		&models.StoryArc{},
		&models.StoryBible{},
		&models.StoryBibleChange{},
		&models.AnalysisWindow{},
		&models.AdaptationStrategy{},
		&models.EpisodeAdaptation{},
		&models.CharacterAliasCandidate{},
		&models.NovelJob{},
		&models.PlanningBatch{},
		&models.BatchEpisode{},
		&models.BatchStateSnapshot{},
		&models.StoryClue{},
		&models.Shot{},
		&models.PromptVersion{},
		&models.StylePreset{},
		&models.CharacterLook{},
		&models.SceneCharacterLook{},
		&models.ShotCharacterLook{},
		&models.CharacterAgeStage{},
		&models.CharacterOutfit{},
		&models.CharacterOutfitLook{},
		&models.SceneCharacterOutfit{},
		&models.ShotCharacterOutfit{},
		&models.FrameCandidate{},
		&models.GenerationCandidate{},
		&models.AudioLayer{},
		&models.ScreenTextCue{},
		&models.MusicCueSheet{},
		&models.MusicCandidate{},
		&models.PromptPolicyOverride{},
		&models.CharacterMotionReference{},
		&models.SharedAssetReference{},
		&models.SceneReferenceFaceCover{},
		&models.CharacterVoiceExtraction{},
		&models.SceneSubtitleCheck{},
		&models.SceneContinuity{},
		&models.SceneArchive{},
	); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	// SQLite partial uniqueness keeps active timeline positions collision-free while
	// allowing archived history to retain the position it originally occupied.
	if err := db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS uniq_scene_active_order ON scenes(project_id, generation, episode_n, `order`) WHERE archived = 0").Error; err != nil {
		return nil, fmt.Errorf("create active scene order index: %w", err)
	}
	if err := db.Exec("UPDATE project_skill_configs SET operation = COALESCE((SELECT CASE WHEN TRIM(operation) <> '' THEN operation ELSE code END FROM skills WHERE skills.id = project_skill_configs.skill_id), stage) WHERE TRIM(COALESCE(operation, '')) = ''").Error; err != nil {
		return nil, fmt.Errorf("backfill project skill operation: %w", err)
	}
	if err := migrateLegacyDialogueAudioState(db); err != nil {
		return nil, fmt.Errorf("migrate legacy dialogue audio: %w", err)
	}
	return db, nil
}

// Legacy ready rows predate audio_hash and cannot prove that their audio matches the current
// speech inputs. Keep the file for QA/recovery, but require an explicit re-synthesis before use.
func migrateLegacyDialogueAudioState(db *gorm.DB) error {
	return db.Model(&models.Dialogue{}).
		Where("status = ? AND (audio_hash IS NULL OR TRIM(audio_hash) = '')", "ready").
		Updates(map[string]any{
			"status": "pending", "audio_stale": true,
			"audio_stale_reason": "旧版配音缺少输入摘要，需重新合成", "audio_token": "",
		}).Error
}
