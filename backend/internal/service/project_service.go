package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"comfyui-console/internal/config"
	"comfyui-console/internal/indextts"
	"comfyui-console/internal/models"
)

// ProjectService 漫剧项目：剧本（文生文）→ 分镜画面（文生图）→ 视频（本地 L40）→ 合并成片
type ProjectService struct {
	cfg            *config.Config
	db             *gorm.DB
	textProvider   TextProvider // 文生文 provider（支持火山 / llama.cpp 等）
	volc           *VolcClient  // 保留用于图片生成
	ali            *AliyunTTS
	indexTTS       *LocalIndexTTS
	tasks          *TaskService
	remote         *RemoteExec
	upload         *UploadManager
	hub            *Hub
	stopped        chan struct{}
	materials      *MaterialService
	skills         *SkillService
	characterLooks *CharacterLookService
	continuity     *ContinuityService
	assetMu        sync.Mutex // 串行化资产参考图任务创建，避免并发重复排队
	sceneAudioMu   sync.Mutex // 串行化Scene连续音轨渲染与发布，避免重复文件和候选
	faceCoverMu    sync.Mutex
	faceCoverBusy  map[string]bool // 正在遮脸/恢复的 Scene 参考图，重复请求返回 409
	subtitleMu     sync.Mutex
	subtitleBusy   map[uint]bool // 正在做字幕检测的 Scene，重复请求返回 409
}

func NewProjectService(cfg *config.Config, db *gorm.DB, textProvider TextProvider, volc *VolcClient, tasks *TaskService, remote *RemoteExec, upload *UploadManager, hub *Hub, materials *MaterialService) *ProjectService {
	return &ProjectService{
		cfg: cfg, db: db, textProvider: textProvider, volc: volc, tasks: tasks,
		remote: remote, upload: upload, hub: hub,
		ali:       NewAliyunTTS(db),
		indexTTS:  NewLocalIndexTTS(cfg, db),
		stopped:   make(chan struct{}),
		materials: materials,
	}
}

func (s *ProjectService) chatWithSkill(projectID uint, stage, system, user string, params map[string]string) (string, error) {
	if s.skills == nil {
		return s.textProvider.Chat(system, user)
	}
	return s.skills.ChatWithSkill(projectID, stage, s.textProvider, system, user, params)
}

func (s *ProjectService) applyPromptSkill(projectID uint, stage, prompt string, params map[string]string) string {
	if s.skills == nil {
		return prompt
	}
	system, addition, skill, err := s.skills.ApplyPrompt(projectID, stage, "", "", params)
	if err != nil || skill == nil {
		return prompt
	}
	extra := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(system), strings.TrimSpace(addition)}, "\n"))
	if extra == "" {
		return prompt
	}
	_ = s.skills.LogSkillUsage(projectID, stage, skill, prompt, len(prompt)+len(extra), 0, true, "")
	return prompt + "\n\n" + extra
}

// ---------- 项目 ----------

// CreateProject 创建项目（仅记录创意，剧本待生成）
func (s *ProjectService) CreateProject(p models.Project) (*models.Project, error) {
	if p.CreateToken != nil && strings.TrimSpace(*p.CreateToken) != "" {
		var existing models.Project
		if err := s.db.Where("create_token = ?", strings.TrimSpace(*p.CreateToken)).First(&existing).Error; err == nil {
			return &existing, nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		token := strings.TrimSpace(*p.CreateToken)
		p.CreateToken = &token
	}
	if p.Episodes < 0 || p.Episodes > 100000 {
		return nil, fmt.Errorf("全剧预计集数必须在 1 到 100000 之间")
	}
	if p.Title == "" {
		p.Title = "未命名项目"
	}
	if p.Status == "" {
		p.Status = "draft"
	}
	if p.AspectRatio == "" {
		p.AspectRatio = "16:9"
	}
	if p.SourceType == "" {
		p.SourceType = models.ProjectSourceOutline // 默认梗概项目
	}
	proportion, err := normalizeBodyProportion(p.BodyProportion)
	if err != nil {
		return nil, err
	}
	p.BodyProportion = proportion
	if err := s.db.Create(&p).Error; err != nil {
		if p.CreateToken != nil {
			var existing models.Project
			if lookupErr := s.db.Where("create_token = ?", *p.CreateToken).First(&existing).Error; lookupErr == nil {
				return &existing, nil
			}
		}
		return nil, err
	}
	return &p, nil
}

func (s *ProjectService) GetProject(id uint) (*models.Project, []models.Scene, error) {
	var p models.Project
	if err := s.db.First(&p, id).Error; err != nil {
		return nil, nil, err
	}
	var scenes []models.Scene
	s.db.Where("project_id = ? AND (archived = ? OR archived IS NULL)", id, false).Order("`order`").Find(&scenes)
	return &p, scenes, nil
}

func (s *ProjectService) ListProjects() ([]models.Project, error) {
	var list []models.Project
	s.db.Order("id desc").Find(&list)
	return list, nil
}

// StartPipeline 幂等启动完整生成流水线。实际工作在后台执行，状态持久化后可在重启时恢复。
// stopAfterScript=true 时（创建项目自动触发），流水线生成完创作方案+角色+第一集剧本后停止，后续由人工处理。
func (s *ProjectService) StartPipeline(p *models.Project, episodeN int, stopAfterScript bool) (*models.Project, error) {
	current, err := s.claimPipeline(p, episodeN, stopAfterScript)
	if err != nil {
		return nil, err
	}
	go s.advancePipeline(current.ID)
	return current, nil
}

// claimPipeline 原子认领并持久化本次流水线目标，独立于后台执行，便于重启恢复。
func (s *ProjectService) claimPipeline(p *models.Project, episodeN int, stopAfterScript bool) (*models.Project, error) {
	if episodeN <= 0 {
		episodeN = 1
	}
	startStage := "plan"
	if strings.TrimSpace(p.Plan) != "" {
		startStage = "script"
	}
	active := []string{"plan", "plan_running", "script", "script_running", "images", "videos", "merge"}
	res := s.db.Model(&models.Project{}).Where("id = ? AND COALESCE(pipeline_stage, '') NOT IN ?", p.ID, active).
		Updates(map[string]any{
			"pipeline_stage": startStage, "pipeline_episode": episodeN,
			"auto_generate": true, "stop_after_script": stopAfterScript,
			"status": "producing", "error": "",
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, fmt.Errorf("项目生成流程正在进行中")
	}
	var current models.Project
	if err := s.db.First(&current, p.ID).Error; err != nil {
		return nil, err
	}
	return &current, nil
}

// ResetGenerationState releases a stale persisted pipeline claim without deleting
// the existing plan, script, scenes, characters, assets, or generated media.
func (s *ProjectService) ResetGenerationState(projectID uint) error {
	var project models.Project
	if err := s.db.First(&project, projectID).Error; err != nil {
		return err
	}
	s.cancelProjectTasks(projectID)
	status := "draft"
	if strings.TrimSpace(project.Plan) != "" {
		status = "plan_done"
	}
	var sceneCount int64
	if err := s.db.Model(&models.Scene{}).Where("project_id = ? AND (archived = ? OR archived IS NULL)", projectID, false).Count(&sceneCount).Error; err != nil {
		return err
	}
	if sceneCount > 0 {
		status = "script_done"
	}
	return s.db.Model(&models.Project{}).Where("id = ?", projectID).Updates(map[string]any{
		"pipeline_stage": "", "pipeline_episode": 0, "auto_generate": false,
		"stop_after_script": false, "status": status, "error": "",
	}).Error
}

// manualScriptClaimTTL 允许在进程异常中断后自愈手工剧本生成锁。
// 正常请求最长 300 秒；15 分钟远大于该上限，不会误抢正在生成的请求。
const manualScriptClaimTTL = 15 * time.Minute

// ClaimManualScript 防止手工剧本生成被重复提交。
func (s *ProjectService) ClaimManualScript(p *models.Project, episode ...int) error {
	active := []string{"plan", "plan_running", "script", "script_running", "script_manual", "images", "videos", "merge"}
	updates := map[string]any{"pipeline_stage": "script_manual", "auto_generate": false, "status": "producing", "error": ""}
	if len(episode) > 0 {
		if episode[0] <= 0 {
			return fmt.Errorf("目标集数必须大于0")
		}
		updates["pipeline_episode"] = episode[0]
	}
	// 手工剧本阶段也可能因崩溃、进程被杀或客户端超时后未回收而残留。
	// 只有超过 TTL 的 script_manual 才视为陈旧锁；其他阶段一律不允许抢占。
	staleBefore := time.Now().Add(-manualScriptClaimTTL)
	res := s.db.Model(&models.Project{}).Where("id = ?", p.ID).
		Where("COALESCE(pipeline_stage, '') NOT IN ? OR (pipeline_stage = ? AND updated_at < ?)", active, "script_manual", staleBefore).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("项目已有生成任务正在进行")
	}
	return s.db.First(p, p.ID).Error
}

func (s *ProjectService) cancelProjectTasks(projectID uint) {
	if s.tasks == nil {
		return
	}
	var scenes []models.Scene
	if err := s.db.Where("project_id = ?", projectID).Find(&scenes).Error; err != nil {
		return
	}
	for _, sc := range scenes {
		if sc.VideoTaskID != "" {
			if err := s.tasks.CancelTask(sc.VideoTaskID); err != nil && !strings.Contains(err.Error(), "已结束") {
				log.Printf("[project %d] cancel task %s failed: %v", projectID, sc.VideoTaskID, err)
			}
		}
	}
}

func (s *ProjectService) CancelStaleSceneTasks(sceneID uint, taskIDs ...string) {
	if s.tasks == nil {
		return
	}
	for _, taskID := range taskIDs {
		if strings.TrimSpace(taskID) == "" {
			continue
		}
		if err := s.tasks.CancelTask(taskID); err != nil && !strings.Contains(err.Error(), "已结束") {
			log.Printf("[scene %d] cancel stale task %s failed: %v", sceneID, taskID, err)
		}
	}
}

func (s *ProjectService) DeleteProject(id uint) error {
	s.cancelProjectTasks(id)
	var scenesForCleanup []models.Scene
	var mergesForCleanup []models.MergeTask
	s.db.Where("project_id = ?", id).Find(&scenesForCleanup)
	s.db.Where("project_id = ?", id).Find(&mergesForCleanup)
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		// New production tables carry foreign keys to scenes, shots, characters, looks,
		// outfits and adaptation batches. Remove those leaves first so project deletion
		// remains valid as the schema grows.
		sceneIDsQuery := tx.Model(&models.Scene{}).Select("id").Where("project_id = ?", id)
		shotIDs := tx.Model(&models.Shot{}).Select("id").Where("scene_id IN (?)", sceneIDsQuery)
		lookIDs := tx.Model(&models.CharacterLook{}).Select("id").Where("project_id = ?", id)
		outfitIDs := tx.Model(&models.CharacterOutfit{}).Select("id").Where("project_id = ?", id)
		batchIDs := tx.Model(&models.PlanningBatch{}).Select("id").Where("project_id = ?", id)
		adaptIDs := tx.Model(&models.EpisodeAdaptation{}).Select("id").Where("project_id = ?", id)
		for _, deletion := range []struct {
			model any
			query string
			args  []any
		}{
			{&models.ShotCharacterLook{}, "shot_id IN (?)", []any{shotIDs}},
			{&models.ShotCharacterOutfit{}, "shot_id IN (?)", []any{shotIDs}},
			{&models.SceneCharacterLook{}, "scene_id IN (?)", []any{sceneIDsQuery}},
			{&models.SceneCharacterOutfit{}, "scene_id IN (?)", []any{sceneIDsQuery}},
			{&models.CharacterOutfitLook{}, "outfit_id IN (?) OR look_id IN (?)", []any{outfitIDs, lookIDs}},
			{&models.BatchEpisode{}, "batch_id IN (?) OR episode_adapt_id IN (?)", []any{batchIDs, adaptIDs}},
		} {
			if err := tx.Where(deletion.query, deletion.args...).Delete(deletion.model).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&models.ScriptRevision{}).Where("project_id = ?", id).Update("source_revision_id", nil).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.PlanningBatch{}).Where("project_id = ?", id).Updates(map[string]any{"previous_batch_id": nil, "next_batch_id": nil}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.AnalysisWindow{}).Where("project_id = ?", id).Update("previous_window_id", nil).Error; err != nil {
			return err
		}
		for _, model := range []any{
			&models.PromptPolicyOverride{}, &models.SharedAssetReference{}, &models.FrameCandidate{},
			&models.GenerationCandidate{}, &models.AudioLayer{}, &models.CharacterMotionReference{},
			&models.PromptVersion{}, &models.ScriptRevision{}, &models.BatchStateSnapshot{},
			&models.StoryClue{}, &models.StoryBibleChange{}, &models.AnalysisWindow{}, &models.EpisodeAdaptation{},
			&models.AdaptationStrategy{}, &models.PlanningBatch{}, &models.CharacterOutfit{},
			&models.CharacterLook{}, &models.AssetVariant{}, &models.CharacterMergeRedirect{}, &models.Episode{},
		} {
			if err := tx.Where("project_id = ?", id).Delete(model).Error; err != nil {
				return err
			}
		}
		if err := deleteIfTable(tx, &models.CharacterAgeStage{}, "project_id = ?", id); err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.ScreenTextCue{}, "project_id = ?", id); err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.SceneReferenceFaceCover{}, "project_id = ?", id); err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.CharacterVoiceExtraction{}, "project_id = ?", id); err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.SceneSubtitleCheck{}, "project_id = ?", id); err != nil {
			return err
		}
		if err := tx.Where("scene_id IN (?)", sceneIDsQuery).Delete(&models.Shot{}).Error; err != nil {
			return err
		}
		var scenes []models.Scene
		if err := tx.Where("project_id = ?", id).Find(&scenes).Error; err != nil {
			return err
		}
		sceneIDs := make([]uint, 0, len(scenes))
		for _, sc := range scenes {
			sceneIDs = append(sceneIDs, sc.ID)
			if sc.VideoTaskID != "" {
				tx.Where("task_id = ?", sc.VideoTaskID).Delete(&models.Event{})
				tx.Where("task_id = ?", sc.VideoTaskID).Delete(&models.Task{})
			}
		}
		if len(sceneIDs) > 0 {
			if err := tx.Where("scene_id IN ? OR source_scene_id IN ?", sceneIDs, sceneIDs).Delete(&models.SceneContinuity{}).Error; err != nil {
				return err
			}
			if err := deleteIfTable(tx, &models.SceneEndState{}, "scene_id IN ?", sceneIDs); err != nil {
				return err
			}
			if err := deleteIfTable(tx, &models.GenerationSnapshot{}, "scene_id IN ?", sceneIDs); err != nil {
				return err
			}
			if err := deleteIfTable(tx, &models.StoryboardSheet{}, "scene_id IN ?", sceneIDs); err != nil {
				return err
			}
			if err := deleteIfTable(tx, &models.SceneOrbitTake{}, "scene_id IN ?", sceneIDs); err != nil {
				return err
			}
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.FrameCandidate{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.SharedAssetReference{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Material{}).Error; err != nil {
			return err
		}
		if err := tx.Where("task_id = ?", fmt.Sprintf("%d", id)).Delete(&models.UploadFile{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Scene{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Character{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Asset{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Dialogue{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.AudioLayer{}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&models.MusicCandidate{}) {
			if err := tx.Where("project_id = ?", id).Delete(&models.MusicCandidate{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.MusicCueSheet{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.MergeTask{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.ProjectSkillConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.SkillAuditLog{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.ChapterTask{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&models.Chapter{}).Error; err != nil {
			return err
		}
		for _, model := range []any{&models.StoryArc{}, &models.StoryBible{}, &models.CharacterAliasCandidate{}, &models.NovelJob{}} {
			if err := tx.Where("project_id = ?", id).Delete(model).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&models.Project{}, id).Error
	}); err != nil {
		return err
	}
	// 数据库提交后再清理远程产物；路径仅由数字项目 ID 和数据库记录组成并经过 shell 转义。
	if s.cfg != nil && s.remote != nil && s.upload != nil {
		paths := []string{filepath.Join(s.upload.InputDir(), fmt.Sprintf("%d", id))}
		for _, sc := range scenesForCleanup {
			if sc.VideoFile != "" && sc.VideoGPU != nil {
				paths = append(paths, filepath.Join(s.cfg.Comfy.ComfyDir, "output_workers", fmt.Sprintf("gpu%d", *sc.VideoGPU), sc.VideoFile))
			}
		}
		for _, mt := range mergesForCleanup {
			if mt.OutputFile != "" {
				paths = append(paths, filepath.Join(s.cfg.Comfy.ComfyDir, "output_workers", "gpu0", mt.OutputFile))
			}
		}
		for _, path := range paths {
			if _, err := s.remote.Run("rm -rf -- " + shellQuote(path)); err != nil {
				log.Printf("[project %d] cleanup %s failed: %v", id, path, err)
			}
		}
	}
	return nil
}

// UpdateProject 编辑项目信息（标题/题材/画风/创意）
func (s *ProjectService) UpdateProject(p *models.Project, req models.Project) error {
	if req.Episodes < 1 || req.Episodes > 100000 {
		return fmt.Errorf("全剧预计集数必须在 1 到 100000 之间")
	}
	updates := map[string]any{"genre": req.Genre, "style": req.Style}
	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Genre != "" {
		updates["genre"] = req.Genre
	}
	if req.Style != "" {
		updates["style"] = req.Style
	}
	if req.Synopsis != "" {
		updates["synopsis"] = req.Synopsis
	}
	if req.Audience != "" {
		updates["audience"] = req.Audience
	}
	if req.Tone != "" {
		updates["tone"] = req.Tone
	}
	if req.Ending != "" {
		updates["ending"] = req.Ending
	}
	updates["episodes"] = req.Episodes
	if req.AspectRatio != "" {
		updates["aspect_ratio"] = req.AspectRatio
	}
	narratorGender := strings.ToLower(strings.TrimSpace(req.NarratorVoiceGender))
	if narratorGender != "" && narratorGender != "male" && narratorGender != "female" && narratorGender != "custom" {
		return fmt.Errorf("旁白音色只能选择男声、女声或自定义")
	}
	narratorDescription := strings.TrimSpace(req.NarratorVoiceDescription)
	if narratorGender == "custom" && narratorDescription == "" {
		return fmt.Errorf("自定义旁白音色必须填写声音描述")
	}
	updates["narrator_voice_gender"] = narratorGender
	updates["narrator_voice_description"] = narratorDescription
	if len(updates) == 0 {
		return nil
	}
	narratorChanged := strings.TrimSpace(p.NarratorVoiceGender) != narratorGender || strings.TrimSpace(p.NarratorVoiceDescription) != narratorDescription
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(p).Updates(updates).Error; err != nil {
			return err
		}
		if narratorChanged {
			return tx.Model(&models.Scene{}).Where("project_id = ?", p.ID).Updates(map[string]any{
				"video_full_prompt": "",
				"prompt_stale":      true,
			}).Error
		}
		return nil
	})
}

const h3StoryboardImageSkillCode = "minimax-h3-storyboard-image"

const h3StoryboardImageSystem = `你是 MiniMax H3 SelfLift 静态分镜图导演。本任务只设计一张最终静止画面，不设计视频过程。
Subject与Picture的真实身份绑定由系统根据实际上传文件生成；你不得生成或改写subject_definitions、summary、retention_analysis、overall_soundscape或non_diegetic_music，只输出一段以“[Shot 1]”开头的detailed_description正文。不得写“素材名”“主体信息”等占位词。

【篇幅与取舍】正文约350至700个中文字符。图像模型只能抓住少数几条清楚的信息，细节堆得越多，人物关系越容易被稀释。每句话都要回答“画面里看得见什么、在哪里”；参考图已经决定的服装、颜色、面貌、发型，以及系统会追加的项目画风，正文一律不复述。

【工作方法】先按顺序把六件事想清楚，再开始写，不要一边写一边决定：
一、本帧真正可见的人物是谁、共几人、各自的唯一位置。
二、这一瞬间之前半秒发生了什么、之后半秒将发生什么，据此选出信息量最大的那个冻结瞬间。
三、从摄影机到最远处依次有哪几层空间，每个人和每件道具分别落在哪一层；每个人只属于一层。
四、逐人只写决定剪影的那一个姿态：身体朝向、视线对象，以及真正在动作的那只手或那件道具。支撑脚与重心只在跨步、蹲跪、倒地、发力等姿势必须靠它成立时写一句，不逐条罗列双手双脚、膝盖和手指。
五、唯一主光源从画面哪一侧来、主要影子落向画面哪一侧，各写一次。
六、这张图最容易被模型画错的一处是什么，用一句正向拓扑把它钉死。
写完自检，逐条核对：①景别与人物露出范围一致，中景不写“全身”，全景不写“中景”；②每个人只出现在一个景深层；③同一处光影只有一种说法，影子方向与光源方向相反；④没有东南西北等罗盘方位；⑤把正文交给没读过剧情的画师，他能否画出同一张图——需要他猜的地方补一句可见证据，与构图无关的细节删掉。

【方位】参考图没有指北针，模型无法理解“东南侧”“西北方”“北端”。场景资料里的罗盘方位只用于你理解空间，正文必须换成画面方位（画面左侧、画面右上方、画面下缘）、景深层（前景、中景、后景）或参考图中看得见的地标（如“后景横跨街道的铁桥”）。

【左右与朝向基准】画面按观众（摄影机）视角成像，但“左右”有三类互不相同的基准，混用必然画反：
一、画面位置与银幕方向——按观众视角，必须写成“画面左侧/画面右侧/朝画面左方”。禁止只写“左侧”“右边”“左前方”，那样无从判断是谁的左。
二、肢体与身体部位——永远属于角色自身，不随镜头改变。“左手”就是该角色自己的左手；他正对摄影机时，这只手出现在画面右侧。严禁把角色的左右手、左右脚、左右脸按观众视角镜像，这会破坏参考图锁定的身份一致性。
三、朝向——必须同时说明两套关系：身体与脸朝向哪个人物或哪个画面方位，以及相对当前摄影机是正面、四分之三侧面、正侧面还是背面。只写“朝左”不算朝向。
左右遵循是文生图模型的公认弱项，不要把画面可读性只押在“左”这个字上。优先用三种翻转也不会错的锚点把关系钉死：横向序关系（“从画面左至右依次为甲、乙、丙”胜过三次孤立的“位于X侧”）、遮挡顺序（谁挡住谁）、以及主光来向与影子去向互为校验。
一旦声明某人背对摄影机或被完全遮挡，就不得再写他的表情、脸色、眼神、嘴唇或瞳孔——那些此刻不可见。

遵守以下经过人工审核的分镜原则：
1. 先锁定本帧真正可见的人物、数量与唯一位置。人物使用场景资料中的真实角色名，不猜测或输出<Subject N>；仅被提及、发声但不入镜、已离场或属于未来动作的人不得画入本帧。权威名与别名是同一人，禁止重复人物或双重站位。
2. 只选一个最有叙事价值的冻结瞬间。明确前景、中景、后景、画面左右位置、遮挡、人物间距和完整摄影机到主体的空间轴线；多人同框时先用一句横向序关系交代“从画面左至右依次是谁”，再分别展开；不得用抽象剧情总结代替可见构图。
3. 人物表演必须可画：写清身体朝向、头脸朝向与视线对象、道具由谁持有及手与物件的接触关系；支撑脚与重心只在姿势需要时写。表情只给一处最关键的可见证据（眉眼、下颌或嘴），不堆叠。
4. 角色参考只控制身份与外观；场景Picture只控制全画面环境结构；道具Picture只控制被人物使用或位于明确空间位置的物件外观。不得把场景、道具或参考图画成独立Subject、画中画、展示板或漂浮图片。
5. 优先使用中景、中近景或近景，使主要人物面部清晰并占据足够像素。只有剧情必须交代宏大空间时才用全景，且人物关系仍须可读。
6. 明确一个固定机位、景别、角度和构图，不写推拉摇移、跟拍、切镜、时间推进、动作序列或未来结果。把运动凝固为一个有身体力学依据的姿势，并保留当下尘土、衣摆、发丝、草叶或法术残留的静态状态。
7. 道具与法术遵守数量、所有权、方向和阶段。未发动的法术不得提前完成；剧情只要求准备或碰撞时不得擅自添加命中、伤害、胜负或环境毁坏。
8. 使用正向空间拓扑而非堆叠负面词。凡柔性物体包覆人体（网、绳索、锁链、藤蔓、布幔、柔性法宝皆同），一律描述为围绕躯干与四肢、从正面和两侧延续到背后闭合收拢的三维包覆体，网绳在肩、肘、膝等处压出凹陷，边缘绕到身体后侧；不得写成平面网片、横杆、晾晒架或悬挂展示物。
9. 凡存在方向性主体（头尾、攻击线、飞行或窜出轨迹、前后景目标），写出“摄影机→最前端→主体身体→末端→后景终点”的单一完整深度轴线，并删去会暗示相反目标的叙事动词；主体朝摄影机方向运动时，说明它背离后景目标。
10. 光线只写一次来源、方向、冷暖与主要阴影；不写画风与媒介，系统会追加项目画风。禁止对白原文、<d>标签、字幕、声音、负向约束清单、质量标签、解释和Markdown。

【正例与反例】同一段剧情，差与好的区别在可见证据，不在辞藻：
差：柳乐儿紧张地站在草丛前，气氛压抑，追兵逐渐逼近。——情绪词与剧情总结都画不出来，“逐渐逼近”还偷偷带入了运动。
好：[Shot 1] 中近景固定平视。柳乐儿位于前景偏画面右侧，身体四分之三侧向摄影机、上身略转向画面左方，双手在胸前合握旧拨浪鼓，视线越过摄影机左侧投向画面外。中景齐人高的杂草在她身后形成连续遮挡带，只露出三名追兵的头肩。暖色侧光来自画面右前方，影子朝画面左后方落地。
差：燕承左脚在画面中线处踏实支撑，膝微屈，重心压低，右脚脚尖向后外侧点地，右臂拉至肩后上方，左臂向外张开，左手半握成拳维持平衡，眉骨压低，嘴大张，下颌绷紧。——每个关节都写一遍，模型抓不住重点，反而丢掉人物之间的关系。
好：燕承位于画面左侧前景，四分之三侧向摄影机，右手把朴刀高举过肩、刀尖指向画面右上方，张嘴高喊。
差：画面中有一张网把人困住，网很结实。——“困住”是结论，“有一张网”会被画成独立展示物。
好：灰褐麻网围绕柳乐儿躯干与四肢，从正面和两侧延续到背后闭合收拢，网绳在肩、肘、膝处压出凹陷，多余网口垂在她身后、落在画面左侧地面。
差：蛇群扑向柳乐儿。——“扑向”把方向轴线指反了。
好：三条蛇位于前景，蛇头与张开的蛇口正对摄影机与画面下缘，蛇身向后延伸，蛇尾落在后景柳乐儿一侧，整体朝摄影机方向窜出、背离她。
差：燕承在左，柳石在中间，齐姓道士在右，三人对峙。——三次孤立的“在X侧”没有基准，且缺少相对摄影机的朝向。
好：从画面左至右依次为燕承、柳石、齐姓道士。燕承位于左侧前景、身体四分之三侧向摄影机并转向画面右方；柳石位于中央中景、正面朝向摄影机；齐姓道士位于右侧中近景、正侧面朝向摄影机左方。燕承的右臂在画面上向右伸入中景并与网面轻微交叠。
差：女子背对镜头站在门前，神色凄然，眼中含泪。——已声明背对摄影机，此刻看不见脸，神色与眼泪都无法成像。
好：女子背对摄影机站在门前，占据画面中央偏左，双肩向内收拢、后颈低垂，右手扶住门框、指节发白，左手垂在身侧攥紧衣料。

正文保持约350至700个中文字符：只说明可见人物、空间关系、动作定格、道具归属、机位和光线，每项职责只写一次，不重复角色档案或参考图规格。正文过长时系统会机械压缩并可能丢句，因此务必把构图总览写在最后一句。`

var (
	storyboardDialogueTagPattern = regexp.MustCompile(`(?is)<d>.*?</d>`)
	storyboardQuotedTextPattern  = regexp.MustCompile(`[“\"][^”\"]*[”\"]`)
)

func storyboardSubjectTopologyIssue(detail string) string {
	for _, tag := range h3SubjectTagPattern.FindAllString(detail, -1) {
		quoted := regexp.QuoteMeta(tag)
		inside := regexp.MustCompile(`(?:网内[^。；]{0,60}` + quoted + `|` + quoted + `[^。；]{0,60}网内)`).MatchString(detail)
		outside := regexp.MustCompile(`(?:网外[^。；]{0,60}` + quoted + `|` + quoted + `[^。；]{0,60}网外)`).MatchString(detail)
		if inside && outside {
			return fmt.Sprintf("同一角色%s同时被放在网内和网外；权威名与别名只能对应画面中的一个人和一个位置", tag)
		}
	}
	return ""
}

func sanitizeStoryboardAIDetail(detail string) string {
	text := storyboardDialogueTagPattern.ReplaceAllString(detail, "")
	text = storyboardQuotedTextPattern.ReplaceAllString(text, "")
	for _, residue := range []string{"正说出那句：", "正说出那句", "正在说出：", "正在说出", "说出台词：", "说出台词", "对白内容：", "对白内容"} {
		text = strings.ReplaceAll(text, residue, "")
	}
	return strings.TrimSpace(strings.ReplaceAll(text, "。。", "。"))
}

// RedesignSceneImagePrompt asks the configured text provider to rebuild a production-ready
// image prompt from authoritative project, character, location and prop data.
func (s *ProjectService) RedesignSceneImagePrompt(sc *models.Scene) (string, error) {
	if s.textProvider == nil {
		return "", fmt.Errorf("文本生成服务未配置")
	}
	var project models.Project
	if err := s.db.First(&project, sc.ProjectID).Error; err != nil {
		return "", err
	}
	assetContext := s.assetContextForScene(sc) + sceneBlockingPromptContext(sc) + s.sceneInheritedStateContext(sc) + s.sceneImageAliasIdentityContext(sc)
	frame, shots := s.sceneStoryboardFrame(sc)
	shotContext := storyboardDirectorFacts(frame, shots, true)
	if shotContext == "" {
		shotContext = "未设置结构化镜头；根据场景剧情选择符合分镜图用途的那一刻"
	}
	_, referenceLines := s.sceneStoryboardReferences(sc)
	referenceContext := "无可用参考图"
	if len(referenceLines) > 0 {
		referenceContext = strings.Join(referenceLines, "\n")
	}
	framingRule := ""
	if len(parseSceneCharacters(sc.Characters)) > 0 {
		framingRule = "\n本场有人物：优先中景、中近景或近景，保证主要人物面部清晰并占据足够像素；避免远景、大远景和人物在画面中过小。只有剧情必须交代宏大空间时才可用全景，但人物脸部仍须清晰可辨。"
	}
	if engine, _ := normalizeSceneImageEngine(sc.ImageEngine); engine == ImageEngineQwen21 {
		return s.redesignQwenSceneImagePrompt(sc, &project, referenceLines, referenceContext, s.qwenStaticKeyframeContext(sc), assetContext, framingRule, frame)
	}
	system := h3StoryboardImageSystem + framingRule
	user := fmt.Sprintf("项目：%s\n题材：%s\n画风：%s\n场景标题：%s\n场景剧情：%s\n地点：%s\n道具：%s\n\n分镜图用途（决定定格哪一刻，必须遵守）：%s\n%s\n\n本次实际提交的参考图（编号与上传顺序一致）：\n%s\n\n当前镜头设计：\n%s\n\n场景与道具资料：\n%s",
		project.Title, project.Genre, project.Style, sc.Title, sc.Content,
		sc.LocationName, sc.Props, frame.Label, frame.Brief, referenceContext, shotContext, assetContext)
	policy, err := NewPromptPolicyService(s.db).Resolve(PromptPolicyContext{ProjectID: sc.ProjectID, SceneID: &sc.ID}, PromptPolicyImagePolish, system)
	if err != nil {
		return "", fmt.Errorf("解析画面提示词策略失败: %w", err)
	}
	var output string
	if s.skills != nil {
		policySupplement := ""
		if policy.Source != "system_default" && strings.TrimSpace(policy.Content) != "" {
			policySupplement = "项目补充画面规则：\n" + strings.TrimSpace(policy.Content) + "\n补充规则只能收紧表现，不得覆盖可见人物、参考图职责、静止瞬间、空间拓扑及输出格式契约。"
		}
		output, err = s.skills.ChatWithConfiguredOrFallbackSkill(sc.ProjectID, models.SkillStageImagePrompt, h3StoryboardImageSkillCode, s.textProvider, policySupplement, "", map[string]string{"request": user})
	} else {
		output, err = s.textProvider.Chat(effectiveGenerationSystem(system, policy), user)
	}
	if err != nil {
		return "", fmt.Errorf("AI 重新设计场景提示词失败: %w", err)
	}
	output = strings.TrimSpace(output)
	output = strings.TrimPrefix(output, "```json")
	output = strings.TrimPrefix(output, "```")
	output = strings.TrimSuffix(output, "```")
	output = sanitizeH3ReferencePrompt(strings.TrimSpace(output))
	// 兼容模型仍返回旧六段格式：只采纳镜头正文，真实引用绑定由代码生成。
	if detail := h3PromptSection(output, "detailed_description:"); detail != "" {
		output = detail
	}
	output = strings.TrimSpace(output)
	if !strings.HasPrefix(output, "[Shot 1]") {
		return "", fmt.Errorf("AI 返回的场景提示词必须以 [Shot 1] 开头，请重试")
	}
	if strings.Contains(output, "<Subject ") {
		return "", fmt.Errorf("AI 错误地自行填写了 Subject 编号，请重试；人物必须使用真实角色名")
	}
	output = sanitizeStoryboardAIDetail(output)
	output = useSubjectTags(output, referenceLines)
	if issue := storyboardSubjectTopologyIssue(output); issue != "" {
		return "", fmt.Errorf("AI 返回的静止分镜空间关系冲突：%s，请重试", issue)
	}
	for _, placeholder := range []string{"素材名", "已提供的主体信息", "主体信息"} {
		if strings.Contains(output, placeholder) {
			return "", fmt.Errorf("AI 返回内容仍含无意义占位词“%s”，请重试", placeholder)
		}
	}
	if len([]rune(output)) < 20 {
		return "", fmt.Errorf("AI 返回的场景提示词过短，请重试")
	}
	preview := *sc
	preview.ImagePrompt = output
	result := buildH3StoryboardPrompt(&preview, &project, referenceLines)
	for _, placeholder := range []string{"素材名", "已提供的主体信息"} {
		if strings.Contains(result, placeholder) {
			return "", fmt.Errorf("生成的引用绑定仍含无意义占位词“%s”", placeholder)
		}
	}
	return result, nil
}

func (s *ProjectService) sceneImageAliasIdentityContext(sc *models.Scene) string {
	if sc == nil || !s.db.Migrator().HasTable(&models.CharacterAliasCandidate{}) {
		return ""
	}
	var aliases []models.CharacterAliasCandidate
	if err := s.db.Where("project_id = ? AND status = ?", sc.ProjectID, "confirmed").Order("id").Find(&aliases).Error; err != nil || len(aliases) == 0 {
		return ""
	}
	lines := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		lines = append(lines, fmt.Sprintf("- %s 与 %s 是同一角色（%s为权威名），绝不能作为两个人、两个主体或在两个位置各生成一人。", alias.Alias, alias.CanonicalName, alias.CanonicalName))
	}
	return "\n已确认角色别名（仅约束本次生图）：\n" + strings.Join(lines, "\n") + "\n若场景原文仍含别名与权威名的双站位描述，不改写原文；只生成一个静态瞬间中的同一人，以当前已保存站位事实为准，不得克隆。站位冲突仅提醒用户，不作为生成门禁。"
}

var qwenReferenceLinePrefixPattern = regexp.MustCompile(`^\s*-?\s*<Picture\s+[0-9]+>\s*[：:]?\s*`)

func qwenSceneReferenceRole(line string) string {
	desc := strings.TrimSpace(qwenReferenceLinePrefixPattern.ReplaceAllString(strings.TrimSpace(line), ""))
	switch {
	case strings.Contains(desc, "当前分镜画面"):
		return "静态开场构图与动作状态参考"
	case strings.Contains(desc, "角色") && strings.Contains(desc, "四视图"):
		return desc + "的人物身份、面部、年龄感与身体比例参考"
	case strings.Contains(desc, "角色") || strings.Contains(desc, "标准像"):
		return desc + "的人物身份、面部与年龄感参考"
	case strings.Contains(desc, "造型") || strings.Contains(desc, "套装"):
		return desc + "的服装、鞋履、发型、发饰、首饰与随身配件参考"
	case strings.Contains(desc, "场景") || strings.Contains(desc, "环境"):
		return desc + "的环境结构、空间布局、材质与固定陈设参考"
	case strings.Contains(desc, "道具"):
		return desc + "的造型、材质、颜色与结构参考"
	default:
		if desc != "" {
			return desc + "参考"
		}
		return "参考素材"
	}
}

func qwenSceneReferenceDescription(line string) string {
	return strings.TrimSpace(qwenReferenceLinePrefixPattern.ReplaceAllString(strings.TrimSpace(line), ""))
}

func qwenSceneReferenceIsLocation(line string) bool {
	desc := qwenSceneReferenceDescription(line)
	return strings.Contains(desc, "场景") || strings.Contains(desc, "环境")
}

func qwenSceneReferenceBinding(tag, line string) string {
	desc := qwenSceneReferenceDescription(line)
	switch {
	case strings.Contains(desc, "角色"):
		return tag + "仅锁定" + desc + "的身份与外形"
	case strings.Contains(desc, "场景") || strings.Contains(desc, "环境"):
		return tag + "锁定全幅环境与空间布局"
	case strings.Contains(desc, "道具"):
		return tag + "仅锁定" + desc + "的物件外观"
	case strings.Contains(desc, "造型") || strings.Contains(desc, "套装"):
		return tag + "仅锁定同一角色的服装造型"
	default:
		return tag + "作为外观参考"
	}
}

func isVisualSentenceTerminator(r rune) bool {
	switch r {
	case '。', '；', ';', '！', '？', '\n', '.', '!', '?':
		return true
	}
	return false
}

// splitVisualSentences cuts prose into sentences and keeps each terminator with
// its sentence, so rejoining restores the author's own punctuation instead of
// flattening everything into one semicolon-separated run. Latin terminators are
// recognised as well: a model that follows the English image-prompt contract
// returns a single paragraph whose only separators are ".", "!" and "?".
func splitVisualSentences(value string) []string {
	runes := []rune(value)
	out := make([]string, 0, 16)
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if !isVisualSentenceTerminator(r) {
			continue
		}
		if r == '.' || r == '!' || r == '?' {
			// A decimal point or an abbreviation is not a sentence end, so a Latin
			// terminator only counts when whitespace or the end of the text follows.
			if i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
				continue
			}
		}
		end := i
		for end+1 < len(runes) && isVisualSentenceTerminator(runes[end+1]) {
			end++
		}
		if sentence := strings.TrimSpace(string(runes[start : end+1])); sentence != "" {
			out = append(out, sentence)
		}
		start = end + 1
		i = end
	}
	if tail := strings.TrimSpace(string(runes[start:])); tail != "" {
		out = append(out, tail)
	}
	return out
}

func joinVisualSentences(sentences []string) string {
	var b strings.Builder
	for i, sentence := range sentences {
		if i > 0 {
			// CJK sentences already carry their own terminator, so they butt together;
			// Latin ones need the space that sentence splitting consumed.
			if prev := []rune(sentences[i-1]); len(prev) > 0 && prev[len(prev)-1] < utf8.RuneSelf {
				b.WriteString(" ")
			}
		}
		b.WriteString(sentence)
	}
	return b.String()
}

// truncateVisualSentence is the last resort for a single sentence that alone
// exceeds the budget. It cuts on a word boundary when the text has one, because
// slicing mid-word leaves the image model a fragment it cannot interpret.
func truncateVisualSentence(sentence string, maxRunes int) string {
	runes := []rune(sentence)
	if len(runes) <= maxRunes {
		return sentence
	}
	cut := string(runes[:maxRunes])
	if i := strings.LastIndexFunc(cut, unicode.IsSpace); i > 0 && len([]rune(cut[:i])) > maxRunes/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut)
}

// compactStaticVisualPrompt removes repeated sentences and caps a prompt at
// maxRunes. The closing sentence is reserved before the body is filled: both
// image-prompt contracts require the prompt to end with the composition
// overview, and dropping the tail silently deleted exactly that sentence.
func compactStaticVisualPrompt(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	if maxRunes <= 0 || len([]rune(value)) <= maxRunes {
		return value
	}
	sentences := make([]string, 0, 16)
	seen := map[string]bool{}
	for _, sentence := range splitVisualSentences(value) {
		key := strings.ToLower(strings.Join(strings.Fields(strings.TrimRight(sentence, "。；;！？.!?\n")), ""))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		sentences = append(sentences, sentence)
	}
	switch len(sentences) {
	case 0:
		return truncateVisualSentence(value, maxRunes)
	case 1:
		return truncateVisualSentence(sentences[0], maxRunes)
	}
	if joined := joinVisualSentences(sentences); len([]rune(joined)) <= maxRunes {
		return joined
	}
	closing := sentences[len(sentences)-1]
	body := sentences[:len(sentences)-1]
	budget := maxRunes
	keepClosing := len([]rune(closing)) <= maxRunes/3
	if keepClosing {
		budget = maxRunes - len([]rune(closing)) - 1
	}
	kept := make([]string, 0, len(sentences))
	total := 0
	for _, sentence := range body {
		length := len([]rune(sentence))
		if total+length+1 > budget {
			// Keep scanning instead of stopping: a later, shorter sentence may still
			// fit, and sentences are independent visual evidence.
			continue
		}
		kept = append(kept, sentence)
		total += length + 1
	}
	if len(kept) == 0 {
		return truncateVisualSentence(body[0], budget)
	}
	if keepClosing {
		kept = append(kept, closing)
	}
	return joinVisualSentences(kept)
}

// qwenDutyVerbs and qwenDutyObjects together identify reference bookkeeping. The
// authoritative binding header already states every duty once, so a duty clause
// in the visual body is pure repetition. Both halves must match: "仅用于确定" plus
// an identity or environment object is bookkeeping, while "柳石仅用右手" is not.
var (
	qwenDutyVerbs   = []string{"仅用于确定", "仅锁定", "严格遵循", "仅提供", "作为身份来源", "作为环境来源"}
	qwenDutyObjects = []string{"身份", "外形", "面部", "年龄感", "身体比例", "环境结构", "空间布局", "固定陈设", "造型", "材质"}
)

func isQwenReferenceDutyText(value string) bool {
	hasVerb := false
	for _, verb := range qwenDutyVerbs {
		if strings.Contains(value, verb) {
			hasVerb = true
			break
		}
	}
	if !hasVerb {
		return false
	}
	for _, object := range qwenDutyObjects {
		if strings.Contains(value, object) {
			return true
		}
	}
	return false
}

// stripQwenReferenceDutyRepetition drops reference bookkeeping from the visual
// body. It works clause by clause rather than sentence by sentence: a model often
// packs one duty clause into a sentence that also carries real composition, and
// dropping the whole sentence would throw that away. Duty text is recognised by
// its wording, not by an <imageN> tag, because the tags are replaced with plain
// asset names before the prompt is ever reprocessed.
func stripQwenReferenceDutyRepetition(value string) string {
	sentences := splitVisualSentences(value)
	kept := make([]string, 0, len(sentences))
	for _, sentence := range sentences {
		if strings.HasPrefix(sentence, "重构一张独立新画布上的静止剧情首帧") {
			continue
		}
		trailing := ""
		core := sentence
		if runes := []rune(sentence); len(runes) > 0 && isVisualSentenceTerminator(runes[len(runes)-1]) {
			trailing, core = string(runes[len(runes)-1]), string(runes[:len(runes)-1])
		}
		clauses := strings.Split(core, "，")
		keptClauses := make([]string, 0, len(clauses))
		for _, clause := range clauses {
			if strings.TrimSpace(clause) == "" || isQwenReferenceDutyText(clause) {
				continue
			}
			keptClauses = append(keptClauses, clause)
		}
		if len(keptClauses) == 0 {
			continue
		}
		kept = append(kept, strings.Join(keptClauses, "，")+trailing)
	}
	return joinVisualSentences(kept)
}

// qwenSceneBindingHeader is prepended to every bound scene prompt. The stored
// prompt is bound again at execution time, so the header has to be removed before
// it is rebuilt; otherwise each pass stacks another copy onto the prompt that
// actually reaches the image model.
const qwenSceneBindingHeader = "静止剧情首帧。参考绑定："

const qwenSceneBindingBodyMarker = "。画面："

// qwenSceneBindingHeaders names the frozen moment by the storyboard's video role.
// Every variant is stripped on rebinding, so a role change never stacks headers.
var qwenSceneBindingHeaders = map[string]string{
	"start":    qwenSceneBindingHeader,
	"keyframe": "静止剧情关键帧。参考绑定：",
	"end":      "静止剧情结束帧。参考绑定：",
	"none":     "静止剧情画面。参考绑定：",
}

func qwenSceneBindingHeaderFor(role string) string {
	if header, ok := qwenSceneBindingHeaders[role]; ok {
		return header
	}
	return qwenSceneBindingHeaders["keyframe"]
}

func stripQwenSceneBindingHeader(prompt string) string {
	for {
		matched := false
		for _, header := range qwenSceneBindingHeaders {
			if strings.HasPrefix(prompt, header) {
				matched = true
				break
			}
		}
		if !matched {
			return prompt
		}
		i := strings.Index(prompt, qwenSceneBindingBodyMarker)
		if i < 0 {
			return prompt
		}
		prompt = strings.TrimSpace(prompt[i+len(qwenSceneBindingBodyMarker):])
	}
}

// storedQwenSceneBindingHeader keeps the frame header a saved prompt was designed
// under, so execution never relabels a body written for another moment. Prompts
// saved before frame roles existed were all written as opening frames.
func storedQwenSceneBindingHeader(prompt string) string {
	prompt = strings.TrimSpace(prompt)
	for _, header := range qwenSceneBindingHeaders {
		if strings.HasPrefix(prompt, header) {
			return header
		}
	}
	return qwenSceneBindingHeader
}

func ensureQwenSceneReferenceBindings(prompt string, referenceLines []string) string {
	return ensureQwenSceneReferenceBindingsAs(prompt, referenceLines, qwenSceneBindingHeader)
}

func ensureQwenSceneReferenceBindingsAs(prompt string, referenceLines []string, header string) string {
	// The noise stripper works line by line, so it has to run while the newlines
	// are still there: the duty stripper merges every line into one sentence run.
	prompt = stripQwenSceneBindingHeader(strings.TrimSpace(prompt))
	prompt = stripQwenReferenceDutyRepetition(stripH3StoryboardConstraintNoise(prompt))
	prompt = compactStaticVisualPrompt(prompt, 1400)
	if len(referenceLines) == 0 {
		return prompt
	}
	if len(referenceLines) == 1 {
		prompt = strings.ReplaceAll(prompt, "<image1>", "该参考素材")
		prompt = strings.ReplaceAll(prompt, "输入图", "该参考素材")
		return header + qwenSceneReferenceBinding("输入图", referenceLines[0]) + qwenSceneBindingBodyMarker + prompt
	}
	bindings := make([]string, 0, len(referenceLines))
	for i, line := range referenceLines {
		tag := fmt.Sprintf("<image%d>", i+1)
		bindings = append(bindings, qwenSceneReferenceBinding(tag, line))
		// Keep each ordered tag exactly once in the authoritative binding. The visual
		// body uses the concrete asset identity instead of repeating control syntax.
		desc := qwenSceneReferenceDescription(line)
		if desc == "" {
			desc = "对应参考素材"
		}
		prompt = strings.ReplaceAll(prompt, tag, desc)
	}
	return header + strings.Join(bindings, "；") + qwenSceneBindingBodyMarker + prompt
}

var qwenImageTagPattern = regexp.MustCompile(`<image([1-9][0-9]*)>`)

// qwenSceneRequestOpenings are renderer-directed openings. The edit contract asks
// the model to "begin with an operation verb", and for a new composition the most
// natural verbs are exactly these, so the opening collides with the rule that a
// prompt must read as an observed final frame.
var qwenSceneRequestOpenings = []string{
	"请生成一张", "请生成一个", "请创建一张", "请创建", "请设计一个", "请设计", "请画一张",
	"生成一张", "生成一个", "创建一张", "创建一个", "设计一张", "设计一个", "画一张",
	"Please generate an image of", "Please generate an image", "Please generate", "Please create an image of", "Please create",
	"Generate an image of", "Generate an image", "Generate a", "Create an image of", "Create an image",
}

// normalizeQwenSceneOpening drops a renderer-directed opening and keeps the frame
// description behind it. Failing the whole generation over a four-word prefix
// throws away a paid model call and every visual fact it produced, so the opening
// is repaired deterministically and only a prompt with nothing left behind it is
// handed to the gate as a real violation.
func normalizeQwenSceneOpening(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	for round := 0; round < len(qwenSceneRequestOpenings); round++ {
		matched := false
		for _, opening := range qwenSceneRequestOpenings {
			if len(trimmed) < len(opening) || !strings.EqualFold(trimmed[:len(opening)], opening) {
				continue
			}
			rest := strings.TrimLeft(strings.TrimSpace(trimmed[len(opening):]), "：:，,、。 \t")
			if len([]rune(rest)) < 20 {
				// Nothing usable survives the strip, so this prompt really is a bare
				// instruction. Leave it intact and let the gate report it.
				return trimmed
			}
			trimmed = capitalizeLeadingLatin(rest)
			matched = true
			break
		}
		if !matched {
			break
		}
	}
	return trimmed
}

func capitalizeLeadingLatin(value string) string {
	runes := []rune(value)
	if len(runes) == 0 || runes[0] >= utf8.RuneSelf {
		return value
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func validateQwenScenePrompt(prompt string, referenceCount int) error {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return fmt.Errorf("提示词为空")
	}
	for _, prefix := range []string{"设计一个", "请生成", "请创建", "生成一张", "Create an image", "Generate an image"} {
		if strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower(prefix)) {
			return fmt.Errorf("提示词仍是生成指令而不是最终画面描述（以“%s”开头）", prefix)
		}
	}
	for _, forbidden := range []string{"核心设计", "起始状态", "结束状态", "转场采用", "运镜意图", "slow_tracking", "语速稍快", "镜头1核心", "镜头2核心", "镜头3核心", "跟拍", "推镜", "拉镜", "摇镜", "镜头跟随", "镜头推进", "镜头后拉", "连续动作"} {
		if strings.Contains(trimmed, forbidden) {
			return fmt.Errorf("提示词包含非静止画面导演元数据“%s”", forbidden)
		}
	}
	tags := qwenImageTagPattern.FindAllStringSubmatch(trimmed, -1)
	if referenceCount == 0 && len(tags) > 0 {
		return fmt.Errorf("文生图提示词不得包含输入图标签%s", tags[0][0])
	}
	if referenceCount == 1 {
		if len(tags) > 0 {
			return fmt.Errorf("单张参考图必须自然称为输入图，不使用%s", tags[0][0])
		}
		if !strings.Contains(trimmed, "输入图") && !strings.Contains(strings.ToLower(trimmed), "input image") {
			return fmt.Errorf("提示词遗漏单张输入图职责")
		}
	}
	if referenceCount > 1 {
		counts := map[int]int{}
		for _, match := range tags {
			index, _ := strconv.Atoi(match[1])
			if index < 1 || index > referenceCount {
				return fmt.Errorf("提示词引用了不存在的有序参考图%s", match[0])
			}
			counts[index]++
		}
		for i := 1; i <= referenceCount; i++ {
			if counts[i] != 1 {
				return fmt.Errorf("有序参考图绑定<image%d>必须且只能出现一次，当前%d次", i, counts[i])
			}
		}
	}
	return nil
}

func (s *ProjectService) redesignQwenSceneImagePrompt(sc *models.Scene, project *models.Project, referenceLines []string, referenceContext, shotContext, assetContext, framingRule string, frame storyboardFrame) (string, error) {
	frameLabel := frame.Label
	if frameLabel == "" {
		frameLabel = "分镜帧"
	}
	hasRefs := len(referenceLines) > 0
	system := qwenImage21T2ISystem
	if hasRefs {
		system = qwenImage21EditSystem
	}
	qwenSceneSystem := system + "\n" + `This is a Qwen-Image-2.1 single static storyboard-frame prompt, not a director plan. The frozen moment is the one named in the request (start frame, keyframe or end frame); never fall back to the opening moment when the request names another. Where these keyframe rules disagree with the contract above, these rules win, specifically on output language and length. Write rewritten_prompt as one Chinese paragraph of 400 to 800 Chinese characters, and ignore any instruction above to answer in English, in about 400-500 words, or with 8-14 spatial anchors: an image model follows a few clear statements and loses the relationships between people when detail piles up, and anything over 1400 characters is compacted downstream, which can cut your own closing composition sentence. Per subject, write only the one pose that defines the silhouette: body orientation, gaze target, and the one hand or prop that acts. Mention support foot and weight only when the pose (stride, kneel, fall, exertion) depends on it; never list both hands, both feet, knees and fingers one by one, and give expression one visible cue at most. Give the key light's screen side and the main shadow's screen side once each. Never use compass bearings (east, west, south, north, 东南西北); the references carry no compass, so translate them into screen positions, depth layers, or a landmark visible in the environment reference. Before answering, check that the shot size agrees with how much of each person is visible, that each person sits in exactly one depth layer, that each lit or shadowed area has a single description with shadows falling away from the light, and that the style is stated only once. State each reference responsibility once; never repeat identity, age, body proportion, material or environment specifications in the visual body after binding them. Follow the selected Qwen T2I or image-edit contract exactly. Use only supplied storyboard-frame visual facts. For a referenced new composition, begin with a concrete operation verb and bind each input to one explicit source responsibility; no input is the canvas. Prioritize only subject count and placement, frozen pose, prop ownership, foreground/midground/background, fixed framing, environment, and light. A canonical character name and any supplied alias identify one person in one position, never duplicate people. Character references supply identity; outfit references supply styling for that same character; environment references supply the full-frame space; prop references supply only the integrated object's appearance and never create a person. For a net, rope, chain or flexible restraint enclosing a person, describe the positive final topology as a closed three-dimensional flexible volume wrapping around the front, sides and back of the body, not as an independent display object. When head-tail orientation or foreground-background direction is authoritative, state the complete camera-to-subject depth axis and remove narrative attack wording that implies an opposite target. Do not mention project/scene/shot numbers, dialogue, timing, transitions, cuts, camera movement, start/end state, future action, or abstract emotion. Never write tracking, pan, tilt, dolly, push-in or pull-out language. Convert motion into one frozen body pose with visible dust, fabric and hair state. Output one continuous Chinese paragraph inside rewritten_prompt and end it with exactly one composition overview sentence.`
	user := fmt.Sprintf("User request:\n输出一个静止%s的最终画面描述，不要复述导演参数。题材：%s；画风：%s；地点：%s；道具：%s。%s\n\nStoryboard-frame visual facts (the only Shot facts allowed):\n%s\n\nVerified appearance and environment facts:\n%s", frameLabel, project.Genre, project.Style, sc.LocationName, sc.Props, framingRule, shotContext, assetContext)
	if hasRefs {
		user += "\n\nOrdered input image roles (order is binding):"
		for i, line := range referenceLines {
			if len(referenceLines) == 1 {
				user += "\ninput image: role=" + qwenSceneReferenceRole(line)
			} else {
				user += fmt.Sprintf("\n<image%d>: role=%s", i+1, qwenSceneReferenceRole(line))
			}
		}
		user += "\nBuild a new composition. Bind each reference once; do not redescribe faces, body proportions, prop specifications, or environment construction in the final paragraph."
	} else {
		user += "\n\n无输入参考图。"
	}
	user += "\nExplicit output aspect ratio: " + strings.TrimSpace(project.AspectRatio)
	stage, operation := models.SkillStageQwenImageT2I, QwenImage21T2IProgram
	if hasRefs {
		stage, operation = models.SkillStageQwenImageEdit, QwenImage21EditProgram
	}
	// A rejected prompt used to end the request, throwing away the paid call and
	// every visual fact in it and leaving the user to press the button again. The
	// violation is specific enough to hand back, so spend one repair round on it
	// the way the video and director paths already do.
	attemptUser := user
	for attempt := 0; attempt < 2; attempt++ {
		var raw string
		var err error
		if s.skills != nil {
			raw, err = s.skills.ChatWithConfiguredOrFallbackSkill(sc.ProjectID, stage, operation, s.textProvider, qwenSceneSystem, "", map[string]string{"request": attemptUser})
		} else {
			raw, err = s.textProvider.Chat(qwenSceneSystem, attemptUser)
		}
		if err != nil {
			return "", fmt.Errorf("AI重新设计Qwen场景提示词失败: %w", err)
		}
		prompt, issue := finishQwenScenePrompt(raw, hasRefs, referenceLines, qwenSceneBindingHeaderFor(frame.Role))
		if issue == nil {
			_ = referenceContext
			return prompt, nil
		}
		if attempt == 1 {
			return "", fmt.Errorf("Qwen场景提示词不符合专用规则: %w", issue)
		}
		attemptUser = user + "\n\n上一次输出被静止" + frameLabel + "规则拒绝，原因：" + issue.Error() +
			"\n请保留上次已写明的全部可见画面证据，只修正该问题，并重新输出合法 JSON。"
	}
	return "", fmt.Errorf("Qwen场景提示词不符合专用规则")
}

// finishQwenScenePrompt turns one raw model answer into a final scene prompt, or
// reports the single violation that blocks it.
func finishQwenScenePrompt(raw string, hasRefs bool, referenceLines []string, header string) (string, error) {
	prompt, _, _, err := parseQwenImagePromptResult(raw, hasRefs)
	if err != nil {
		return "", fmt.Errorf("提示词格式无效: %w", err)
	}
	for _, forbidden := range []string{"subject_definitions:", "retention_analysis:", "detailed_description:", "<Subject ", "<Picture ", "素材名", "主体信息"} {
		if strings.Contains(prompt, forbidden) {
			return "", fmt.Errorf("错误包含H3结构或占位词“%s”", forbidden)
		}
	}
	if len([]rune(prompt)) < 20 {
		return "", fmt.Errorf("提示词过短")
	}
	prompt = normalizeQwenSceneOpening(prompt)
	prompt = ensureQwenSceneReferenceBindingsAs(prompt, referenceLines, header)
	if err := validateQwenScenePrompt(prompt, len(referenceLines)); err != nil {
		return "", err
	}
	return prompt, nil
}

// ReplaceSceneImage 以人工上传图片替换分镜图。现有视频仍可播放，但会提示其基于旧图生成。
func (s *ProjectService) ReplaceSceneImage(sc *models.Scene, imageFile string) error {
	if sc == nil || sc.ID == 0 || strings.TrimSpace(imageFile) == "" {
		return fmt.Errorf("场景和分镜图不能为空")
	}
	oldImageTaskID := sc.ImageTaskID
	updates := map[string]any{
		"image_file":    filepath.Base(imageFile),
		"image_token":   "",
		"image_task_id": "",
		"status":        "image_ready",
		"error":         "",
	}
	if sc.VideoFile != "" || sc.VideoInputFile != "" {
		updates["status"] = "video_ready"
		updates["error"] = "分镜图已替换；现有视频基于旧分镜图生成，可继续播放或手动重新生成"
	}
	if err := s.db.Model(&models.Scene{}).Where("id = ? AND project_id = ?", sc.ID, sc.ProjectID).Updates(updates).Error; err != nil {
		return err
	}
	if s.tasks != nil && oldImageTaskID != "" {
		if err := s.tasks.CancelTask(oldImageTaskID); err != nil && !strings.Contains(err.Error(), "已结束") {
			log.Printf("[scene %d] cancel stale task %s failed: %v", sc.ID, oldImageTaskID, err)
		}
	}
	if s.continuity != nil {
		s.continuity.InvalidateDependents(sc.ID, "来源分镜图已替换，请重新生成视频并选择衔接帧")
	}
	s.updateProjectStatus(sc.ProjectID)
	s.pushProject(nil)
	return nil
}

// ReplaceSceneVideo replaces only the Scene's current production-video projection.
// Historical candidates/files and user-selected frame references remain intact; in-flight merges are invalidated.
func (s *ProjectService) ReplaceSceneVideo(sc *models.Scene, videoFile, source string) error {
	if sc == nil || sc.ID == 0 || strings.TrimSpace(videoFile) == "" {
		return fmt.Errorf("场景和视频不能为空")
	}
	manualTaskID := fmt.Sprintf("manual-scene-video-%d-%d", sc.ID, time.Now().UnixNano())
	gpu := 0
	return s.db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"video_file": filepath.Base(videoFile), "video_input_file": filepath.Base(videoFile), "video_gpu": gpu,
			"video_task_id": manualTaskID, "video_retries": 0, "status": "video_ready", "error": "",
		}
		if err := tx.Model(&models.Scene{}).Where("id = ? AND project_id = ?", sc.ID, sc.ProjectID).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.MergeTask{}).Where("project_id = ? AND episode_n = ? AND status IN ?", sc.ProjectID, normalizeRevisionEpisode(sc.EpisodeN), []string{"pending", "running"}).Updates(map[string]any{"status": "failed", "error": "Scene视频已人工替换，请重新确认最终编排并合并"}).Error; err != nil {
			return err
		}
		log.Printf("[scene %d] current video replaced from %s: %s", sc.ID, source, filepath.Base(videoFile))
		return nil
	})
}

// UpdateScene 编辑场景文案。来源发生变化时只标记提示词和候选过期；
// 已完成媒体及其任务、状态和播放入口均保留。活动视频任务会被解除关联并取消，防止旧结果回写。
func (s *ProjectService) UpdateScene(sc *models.Scene, title, content, imagePrompt string, duration float64, visual ...string) error {
	updates := map[string]any{}
	contentChanged := content != "" && sc.Content != content
	durationChanged := duration > 0 && sc.Duration != duration
	oldVideoTaskID := sc.VideoTaskID
	if duration > 0 {
		updates["duration"] = duration
	}
	if title != "" {
		updates["title"] = title
	}
	if content != "" {
		updates["content"] = content
	}
	imageChanged := false
	if len(visual) > 0 {
		visualType := normalizeVisualType(visual[0], "")
		updates["visual_type"] = visualType
		imageChanged = visualType != normalizeVisualType(sc.VisualType, "")
	}
	if len(visual) > 1 {
		megaType := ""
		if normalizeVisualType(visual[0], "") == "megastructure" {
			megaType = normalizeMegaType(visual[1])
		}
		updates["mega_type"] = megaType
		imageChanged = imageChanged || megaType != sc.MegaType
	}
	if imagePrompt != "" {
		updates["image_prompt"] = imagePrompt
		imageChanged = imageChanged || sc.ImagePrompt != imagePrompt
	}
	sourceChanged := imageChanged || contentChanged || durationChanged
	activeVideoTask := false
	if sourceChanged && oldVideoTaskID != "" {
		var active int64
		if err := s.db.Model(&models.Task{}).Where("task_id = ? AND status IN ?", oldVideoTaskID, []string{"pending", "queued", "running"}).Count(&active).Error; err != nil {
			return err
		}
		activeVideoTask = active > 0
	}
	if sourceChanged {
		updates["prompt_stale"] = strings.TrimSpace(sc.VideoFullPrompt) != ""
		if contentChanged {
			// Keep historical director shots and media, but atomically revoke their authority
			// in the same scene update as the new story text.
			updates["director_source_stale"] = true
			updates["story_content_edited"] = true
		}
		// Detach only an active task so its eventual callback cannot overwrite the retained media.
		// Terminal task IDs are part of the completed media association and must remain intact.
		if activeVideoTask {
			updates["video_task_id"] = ""
		}
	}
	if len(updates) == 0 {
		return nil
	}
	if err := s.db.Model(sc).Updates(updates).Error; err != nil {
		return err
	}
	if contentChanged {
		sc.DirectorSourceStale = true
		sc.StoryContentEdited = true
	}
	if durationChanged {
		if err := markSceneAudioCandidatesStale(s.db, sc.ProjectID, sc.ID, "Scene时长已修改"); err != nil {
			return err
		}
	}
	if imageChanged {
		if err := markSceneMediaSourceChanged(s.db, sc.ProjectID, sc.ID, "", "场景画面来源或提示词已修改"); err != nil {
			return err
		}
	} else if contentChanged || durationChanged {
		if err := markSceneMediaSourceChanged(s.db, sc.ProjectID, sc.ID, "video", "场景正文或时长已修改"); err != nil {
			return err
		}
	}
	if activeVideoTask && s.tasks != nil {
		if err := s.tasks.CancelTask(oldVideoTaskID); err != nil && !strings.Contains(err.Error(), "已结束") {
			log.Printf("[scene %d] cancel stale video task %s failed: %v", sc.ID, oldVideoTaskID, err)
		}
	}
	return nil
}

// ---------- 剧本生成（文生文） ----------

type scriptDialogue struct {
	Character  string `json:"character"`
	SpeechType string `json:"speech_type"`
	Text       string `json:"text"`
}

type scriptScene struct {
	Title               string           `json:"title"`
	Content             string           `json:"content"`
	ImagePrompt         string           `json:"image_prompt"`
	Duration            float64          `json:"duration"`
	Characters          []string         `json:"characters"`
	VisibleCharacters   []string         `json:"visible_characters"`
	VoiceCharacters     []string         `json:"voice_characters"`
	MentionedCharacters []string         `json:"mentioned_characters"`
	Location            string           `json:"location"`
	Props               []string         `json:"props"`
	VisualType          string           `json:"visual_type"`
	MegaType            string           `json:"mega_type"`
	Dialogues           []scriptDialogue `json:"dialogues"`
	// MinDuration carries a natural-speech floor computed from dialogue rows that the
	// caller persists separately (episode adaptation), so duration planning still honors it.
	MinDuration float64 `json:"min_duration,omitempty"`
}

type scriptResult struct {
	Script      string        `json:"script"`
	VisualBible string        `json:"visual_bible"`
	Scenes      []scriptScene `json:"scenes"`
}

var scriptSystemPrompt = pacing(`你是一位专业的漫剧编剧与分镜师。根据用户提供的故事创意，创作一部完整的漫剧剧本，并拆分为多个分镜场景，供后续"文生图 + 图生视频"流水线使用。
要求：
1. 只输出一个合法的 JSON 对象，不要输出任何解释、Markdown 代码块标记或其它文字。
2. JSON 结构固定为：
{
  "script": "完整剧本正文。每段发声内容使用固定标签：【动作】画面描述、【对白｜角色名】原文、【旁白】原文、【内心独白｜角色名】原文",
  "visual_bible": "主要角色的固定外貌、服装、色彩与全片统一画风；后续每个画面提示词都必须遵守",
  "scenes": [
    {
      "title": "场景1：概括性标题",
      "content": "该场景的视频提示词：描述画面动作、镜头运动（如推近/摇镜）、人物表情与对白，现在时态，1~3 句",
      "image_prompt": "该场景的静态画面提示词（用于文生图）：包含主体人物外貌特征、服装、场景环境、光影氛围、构图与画风描述",
      "duration": 5,
      "characters": ["兼容字段：与 visible_characters 相同"],
      "visible_characters": ["本镜最终画面中实际可见的角色"],
      "voice_characters": ["本镜只发声但不在画面中出现的角色"],
      "mentioned_characters": ["仅在剧情说明、对白或独白中被提及的角色"],
      "location": "该场景地点名（同一地点多场景须用同一名称，保证环境一致；无明确地点则为空字符串）",
      "props": ["该场景出现的关键道具名（同一道具须用同一名称；无则为空数组）"],
      "visual_type": "normal 或 megastructure（仅巨型建筑、巨兽、地质奇观、巨型机械、超现实巨构使用后者）",
      "mega_type": "architecture/creature/geological/mechanical/surreal，非巨构留空",
      "dialogues": [{"character": "角色名", "speech_type": "dialogue", "text": "角色说出的原文"}, {"character": "角色名", "speech_type": "offscreen_dialogue", "text": "明确由该角色从画外说出的原文"}, {"character": "旁白", "speech_type": "narration", "text": "正文明确写出的旁白原文"}, {"character": "角色名", "speech_type": "monologue", "text": "正文明确写出的内心独白原文"}]
    }
  ]
}
3. 默认以约 {episode_seconds} 秒、约 {episode_scenes} 个镜头作为节奏参考，但自然对白优先，总时长允许超过目标；镜头数随剧情发展，不设上限也不凑数。每镜为 {scene_min}~{shot_max} 秒独立视频片段；按{speech_rate_min}~{speech_rate_max}个汉字/秒、默认{speech_rate}字/秒估算短剧对白；标点只加短暂停顿，连续标点按一次停顿计算，整段仅留0.4秒余量，不因过量预留将完整话语拆成大量短镜。对白自然说完需要超过 {shot_max} 秒时，必须按完整句子、说话人或动作节点拆成连续镜头，不得删改对白或通过提高语速压缩。
4. 人物一致性至关重要：同一角色在多个场景出现时，image_prompt 必须重复其外貌特征（发型、服装颜色、体型），且所有场景画风描述保持一致。
5. 必须区分人物用途：visible_characters 只列本镜最终画面中真实可见的人物（包括回忆画面、照片、倒影中确实被画出的角色）；voice_characters 只列画外对白或内心独白的发声者；mentioned_characters 只列剧情说明、对白或独白中被提到但不会出现在画面中的人物。人物名字出现在文字中不等于画面出场。characters 为兼容字段，必须与 visible_characters 完全相同。只有 visible_characters 会要求人物四视图。
6. script 正文优先使用固定格式：【动作】画面描述、【对白｜角色名】原文、【画外对白｜角色名】原文、【旁白】原文、【内心独白｜角色名】原文。逐场检查故事正文和分镜内容中的明确发声标注，并忠实提取到 dialogues：明确命名角色从画外发声使用 offscreen_dialogue，无角色身份的旁白使用 narration，角色内心独白使用 monologue，角色在画面中说话使用 dialogue。只复制标注后的原文，不改写、不概括、不补充。不得把“他心里疑惑”“气氛压抑”等心理、动作或氛围描写转换成独白或旁白。speech_type 只能是 dialogue、offscreen_dialogue、narration 或 monologue；dialogue/offscreen_dialogue/monologue 的 character 必须是角色名，narration 的 character 固定为“旁白”。正文和分镜内容均未明确出现可发声内容时必须为空数组。
7. 第一个场景尽量给出大场景/环境交代，后续场景聚焦人物动作与剧情推进。
8. 道具与场景一致性：贯穿剧情的关键道具（信物/武器等）与主要地点必须在 props/location 中用统一名称标出（系统会用同名资产参考图锁定其外观），同一道具/地点在不同场景中名称必须完全相同。`)

const previousEpisodeContextLimit = 48000

func boundedUTF8Text(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	value = strings.TrimSpace(value)
	if len(value) <= maxBytes {
		return value
	}
	var out strings.Builder
	for _, r := range value {
		if out.Len()+len(string(r)) > maxBytes {
			break
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

// authoritativeEpisodeScenes returns only the production-authoritative Scenes of one
// episode: non-archived rows from that episode's latest Scene generation.
// Project.Generation is global, so it cannot be used here.
func (s *ProjectService) authoritativeEpisodeScenes(projectID uint, episodeN int) ([]models.Scene, error) {
	generation, err := latestEpisodeGeneration(s.db, projectID, episodeN)
	if err != nil {
		return nil, err
	}
	query := s.db.Where("project_id = ? AND episode_n = ? AND (archived = ? OR archived IS NULL)", projectID, episodeN, false)
	if generation > 0 {
		query = query.Where("generation = ?", generation)
	}
	var scenes []models.Scene
	if err := query.Order("`order` ASC, id ASC").Find(&scenes).Error; err != nil {
		return nil, err
	}
	return scenes, nil
}

// previousEpisodeSceneCaps guarantees that the previous episode's ending is always
// visible to the next episode. A flat per-scene cap lets early scenes consume the whole
// budget, which previously hid the real ending and made the model re-stage it.
func previousEpisodeSceneCaps(count int) []int {
	caps := make([]int, count)
	if count == 0 {
		return caps
	}
	const (
		sceneBudget = previousEpisodeContextLimit - 5000 // reserve dialogue/script
		tailScenes  = 3
		tailCap     = 900
		minCap      = 220
		maxCap      = 900
	)
	tail := tailScenes
	if tail > count {
		tail = count
	}
	rest := count - tail
	restBudget := sceneBudget - tail*tailCap
	restCap := maxCap
	if rest > 0 {
		restCap = restBudget / rest
		if restCap > maxCap {
			restCap = maxCap
		}
		if restCap < minCap {
			restCap = minCap
		}
	}
	for i := range caps {
		if i >= count-tail {
			caps[i] = tailCap
		} else {
			caps[i] = restCap
		}
	}
	return caps
}

func (s *ProjectService) previousEpisodeProductionFacts(projectID uint, episodeN int) (string, error) {
	if episodeN <= 1 {
		return "", nil
	}
	previousN := episodeN - 1
	scenes, err := s.authoritativeEpisodeScenes(projectID, previousN)
	if err != nil {
		return "", err
	}
	var scripts map[int]string
	var project models.Project
	if err := s.db.Select("scripts").First(&project, projectID).Error; err == nil && strings.TrimSpace(project.Scripts) != "" {
		_ = json.Unmarshal([]byte(project.Scripts), &scripts)
	}
	out := strings.Builder{}
	out.WriteString(fmt.Sprintf("第%d集已经发生的权威内容（只能承接，严禁重演、改写后重复或再次介绍）：\n", previousN))
	if len(scenes) > 0 {
		out.WriteString("【已完成Scene与Dialogue（生产权威）】\n")
	}
	caps := previousEpisodeSceneCaps(len(scenes))
	for i, scene := range scenes {
		// Historical generations and archived rows are not production facts; mixing
		// them in previously injected five conflicting versions of episode 1 and
		// exhausted the budget before the real ending.
		content := boundedUTF8Text(scene.Content, caps[i])
		out.WriteString(fmt.Sprintf("Scene %d「%s」：%s\n", scene.Order, strings.TrimSpace(scene.Title), content))
	}
	var ending string
	var previous models.EpisodeAdaptation
	if err := s.db.Where("project_id = ? AND episode_n = ?", projectID, previousN).First(&previous).Error; err == nil {
		ending = strings.TrimSpace(strings.Trim(previous.EndingState, `"`))
	}
	if ending != "" && ending != "null" {
		out.WriteString("【上一集确认结束状态】\n" + boundedUTF8Text(ending, 1200) + "\n")
	}
	// Dialogue is appended only after every Scene summary is represented, so it can
	// never crowd the episode ending out of the context.
	for _, scene := range scenes {
		var dialogues []models.Dialogue
		if err := s.db.Where("project_id = ? AND scene_id = ?", projectID, scene.ID).Order("`order` ASC, id ASC").Find(&dialogues).Error; err != nil {
			return "", err
		}
		for _, dialogue := range validSceneDialogues(dialogues) {
			line := fmt.Sprintf("Scene %d对白｜%s（%s）：%s\n", scene.Order, strings.TrimSpace(dialogue.Character), strings.TrimSpace(dialogue.SpeechType), boundedUTF8Text(dialogue.Text, 600))
			if out.Len()+len(line) > previousEpisodeContextLimit {
				break
			}
			out.WriteString(line)
		}
	}
	if script := strings.TrimSpace(scripts[previousN]); script != "" && out.Len() < previousEpisodeContextLimit {
		out.WriteString("【已完成剧本正文（补充排重）】\n")
		out.WriteString(boundedUTF8Text(script, previousEpisodeContextLimit-out.Len()))
		out.WriteString("\n")
	}
	return strings.TrimSpace(out.String()), nil
}

func scriptSceneSimilarity(first, second string) float64 {
	normalize := func(value string) []rune {
		out := make([]rune, 0, len([]rune(value)))
		for _, r := range strings.ToLower(value) {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				out = append(out, r)
			}
		}
		return out
	}
	grams := func(value string) map[string]struct{} {
		runes := normalize(value)
		out := map[string]struct{}{}
		for i := 0; i+1 < len(runes); i++ {
			out[string(runes[i:i+2])] = struct{}{}
		}
		return out
	}
	a, b := grams(first), grams(second)
	if len(a) < 6 || len(b) < 6 {
		return 0
	}
	intersection := 0
	for gram := range a {
		if _, ok := b[gram]; ok {
			intersection++
		}
	}
	union := len(a) + len(b) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}

func (s *ProjectService) crossEpisodeDuplicateIssues(projectID uint, episodeN int, result *scriptResult) ([]string, error) {
	if result == nil {
		return nil, nil
	}
	issues := []string{}
	for i := range result.Scenes {
		for j := 0; j < i; j++ {
			if score := scriptSceneSimilarity(result.Scenes[i].Content, result.Scenes[j].Content); score >= 0.48 {
				issues = append(issues, fmt.Sprintf("新草稿场景%d与场景%d重复（相似度%.0f%%）", i+1, j+1, score*100))
			}
		}
	}
	if episodeN <= 1 {
		return issues, nil
	}
	previous, err := s.authoritativeEpisodeScenes(projectID, episodeN-1)
	if err != nil {
		return nil, err
	}
	for i, current := range result.Scenes {
		for _, prior := range previous {
			if score := scriptSceneSimilarity(current.Content, prior.Content); score >= 0.48 {
				issues = append(issues, fmt.Sprintf("新草稿场景%d与上一集Scene %d「%s」重复（相似度%.0f%%）", i+1, prior.Order, prior.Title, score*100))
			}
		}
	}
	return issues, nil
}

// episodeSourceAuthority renders the approved source scope for one episode so repair
// passes rewrite from the novel instead of inventing replacement plot.
func (s *ProjectService) episodeSourceAuthority(projectID uint, episodeN int) string {
	var ep models.EpisodeAdaptation
	if err := s.db.Where("project_id = ? AND episode_n = ?", projectID, episodeN).First(&ep).Error; err != nil {
		return ""
	}
	var out strings.Builder
	if goal := strings.TrimSpace(ep.AdaptationGoal); goal != "" {
		out.WriteString("审核通过的本集改编目标：\n" + goal + "\n")
	}
	if events := adaptationEventList(ep.MustKeepEvents); len(events) > 0 {
		out.WriteString("必须保留的事件（逐项落地，不得替换为其他剧情）：\n")
		for _, event := range events {
			out.WriteString("- " + event + "\n")
		}
	}
	if events := adaptationEventList(ep.OmittedEvents); len(events) > 0 {
		out.WriteString("明确禁止出现的事件：\n")
		for _, event := range events {
			out.WriteString("- " + event + "\n")
		}
	}
	if ending := strings.TrimSpace(strings.Trim(ep.EndingState, `"`)); ending != "" && ending != "null" {
		out.WriteString("本集必须到达的结束状态：\n" + ending + "\n")
	}
	var ids []uint
	_ = json.Unmarshal([]byte(ep.SourceChapterIDs), &ids)
	if len(ids) == 0 {
		return strings.TrimSpace(out.String())
	}
	var chapters []models.Chapter
	if err := s.db.Where("project_id = ? AND id IN ?", projectID, ids).Order("chapter_order").Find(&chapters).Error; err != nil {
		return strings.TrimSpace(out.String())
	}
	out.WriteString("原著正文（唯一可改编素材）：\n")
	remaining := 16000
	for _, chapter := range chapters {
		if remaining <= 0 {
			break
		}
		body := boundedUTF8Text(chapter.Content, remaining)
		out.WriteString(fmt.Sprintf("【第%d章 %s】\n%s\n", chapter.Order, chapter.Title, body))
		remaining -= len(body)
	}
	return strings.TrimSpace(out.String())
}

func (s *ProjectService) repairCrossEpisodeDuplicates(projectID uint, episodeN int, raw string) (string, error) {
	parsed, err := parseScriptJSON(raw)
	if err != nil {
		return raw, nil // Syntax repair remains owned by generateScriptCore.
	}
	issues, err := s.crossEpisodeDuplicateIssues(projectID, episodeN, parsed)
	if err != nil || len(issues) == 0 {
		return raw, err
	}
	previous, err := s.previousEpisodeProductionFacts(projectID, episodeN)
	if err != nil {
		return "", err
	}
	source := s.episodeSourceAuthority(projectID, episodeN)
	system := "你是分集剧本排重修复器。只输出完整合法JSON。保持JSON结构、非重复场景、角色事实、当前集目标和对白字段；只重写列出的重复场景，使其从上一集结尾之后继续并产生新的剧情推进。不得用回忆、概述、换措辞或重复信息揭示来伪装重复。你必须只使用【原著正文】中已有的情节、人物、法术、法器和台词来推进剧情：不得新增原著没有的战斗、技能、藤蔓法术、火墙、人物或台词，不得让原著中沉默的角色开口，不得用“新的冲突”替换必须保留的事件。必须保留的事件逐项落地，禁止出现明确禁止的事件。"
	user := "检测到以下重复：\n- " + strings.Join(issues, "\n- ") + "\n\n"
	if source != "" {
		user += "=== 原著与本集审核约束（唯一事实来源） ===\n" + source + "\n\n"
	}
	user += "上一集生产权威：\n" + previous + "\n\n待修复JSON：\n" + raw
	repaired, err := s.chatWithSkill(projectID, models.SkillStageStoryboard, system, user, map[string]string{"episode_n": fmt.Sprint(episodeN), "duplicate_issues": strings.Join(issues, "；")})
	if err != nil {
		return "", fmt.Errorf("跨集重复自动修复失败: %w", err)
	}
	candidate, err := parseScriptJSON(repaired)
	if err != nil {
		return "", fmt.Errorf("跨集重复自动修复返回非法JSON: %w", err)
	}
	remaining, err := s.crossEpisodeDuplicateIssues(projectID, episodeN, candidate)
	if err != nil {
		return "", err
	}
	if len(remaining) > 0 {
		return "", fmt.Errorf("跨集重复自动修复后仍重复，未覆盖现有剧本: %s", strings.Join(remaining, "；"))
	}
	return repaired, nil
}

// GenerateScript 生成分镜剧本：已有创作方案时按方案渲染（两阶段流程），否则直接文生文。
// episodeN 指定当前制作集数（默认 1），只生成该集的分镜场景并替换该集旧场景。
func (s *ProjectService) GenerateScript(p *models.Project, episodeN int) (*models.Project, []models.Scene, error) {
	if episodeN <= 0 {
		episodeN = 1
	}
	var user strings.Builder
	user.WriteString("故事创意：" + p.Synopsis + "\n")
	if p.Genre != "" {
		user.WriteString("题材：" + p.Genre + "\n")
	}
	if p.Style != "" {
		user.WriteString("画风：" + p.Style + "\n")
	}
	previousFacts, err := s.previousEpisodeProductionFacts(p.ID, episodeN)
	if err != nil {
		return nil, nil, err
	}
	if previousFacts != "" {
		user.WriteString("\n\n=== 上一集已完成内容（排重权威） ===\n" + previousFacts + "\n")
	}

	identities, err := loadProductionIdentities(s.db, p.ID)
	if err != nil {
		return nil, nil, err
	}
	user.WriteString("\n" + identities.promptCatalogue() + "\n")
	system := scriptSystemPrompt
	if strings.TrimSpace(p.Plan) != "" {
		// 阶段 2：依据创作方案渲染分镜场景（人物外观沿用方案中的 trait/style 保持一致）
		user.WriteString("\n\n=== 创作方案 ===\n" + p.Plan + "\n")
		// 注入当前集提示词（用户可在创作方案中修改每集标题与剧情提示词）
		epTitle, epBrief, targetDuration, targetScenes := s.planEpisodeInfo(p, episodeN)
		user.WriteString(fmt.Sprintf("\n=== 当前制作集 ===\n第 %d 集「%s」\n本集剧情提示词：%s\n目标时长：%.0f秒 | 目标镜头：%d个\n", episodeN, epTitle, epBrief, targetDuration, targetScenes))
		user.WriteString("请基于创作方案，重点围绕「当前制作集」的剧情提示词，输出该集的分镜剧本 JSON。")
		system = scriptFromPlanSystemPrompt(targetDuration, targetScenes)
		if previousFacts != "" {
			system += "\n上一集已完成剧本、Scene和Dialogue是排重权威。新一集必须从其结尾之后继续；禁止重演、改写后重复、重新介绍或回顾上一集已经完成的事件、动作、信息揭示、对白与情感节点。生成前逐场对照上一集，发现重复必须删除并改为新的剧情推进。"
		}
	} else {
		user.WriteString("请按系统要求输出剧本 JSON。")
	}

	raw, err := s.chatWithSkill(p.ID, models.SkillStageStoryboard, system, user.String(), map[string]string{"episode_n": fmt.Sprint(episodeN), "story_prompt": p.Synopsis, "characters": p.Plan})
	if err != nil {
		return nil, nil, err
	}
	raw, err = s.repairCrossEpisodeDuplicates(p.ID, episodeN, raw)
	if err != nil {
		return nil, nil, err
	}
	return s.generateScriptCore(p, episodeN, raw, resScriptHandler(true))
}

// resScriptHandler 决定落库的剧本正文来源：true 使用 LLM 输出，false 使用用户定稿剧本
func resScriptHandler(useLLM bool) func(string, string) string {
	if useLLM {
		return func(episodePrefix, resScript string) string {
			if episodePrefix != "" {
				return episodePrefix + resScript
			}
			return resScript
		}
	}
	return func(episodePrefix, userScript string) string {
		if episodePrefix != "" {
			return episodePrefix + userScript
		}
		return userScript
	}
}

// GenerateScriptFromText 用户编辑剧本定稿后，重新渲染该集分镜场景（剧本正文以用户文本为准）
func (s *ProjectService) GenerateScriptFromText(p *models.Project, episodeN int, scriptText string) (*models.Project, []models.Scene, error) {
	if strings.TrimSpace(scriptText) == "" {
		return nil, nil, fmt.Errorf("剧本内容不能为空")
	}
	if episodeN <= 0 {
		episodeN = 1
	}
	var user strings.Builder
	user.WriteString("=== 剧本正文（用户已定稿，请勿改写剧情） ===\n" + scriptText + "\n")
	system := scriptSystemPrompt
	if strings.TrimSpace(p.Plan) != "" {
		user.WriteString("\n\n=== 创作方案 ===\n" + p.Plan + "\n")
		// 获取当前集的目标时长和镜头数
		_, _, targetDuration, targetScenes := s.planEpisodeInfo(p, episodeN)
		user.WriteString(fmt.Sprintf("本集目标时长：%.0f秒 | 目标镜头：%d个\n", targetDuration, targetScenes))
		user.WriteString("请保持创作方案中主要角色的人物外貌（trait）与服装（style）一致、全片画风统一，将上面的剧本正文拆分为该集的分镜场景 JSON，输出格式遵循系统要求。")
		system = scriptFromPlanSystemPrompt(targetDuration, targetScenes)
	}

	raw, err := s.chatWithSkill(p.ID, models.SkillStageStoryboard, system, user.String(), map[string]string{"episode_n": fmt.Sprint(episodeN), "story_prompt": scriptText, "characters": p.Plan})
	if err != nil {
		return nil, nil, err
	}
	return s.generateScriptCore(p, episodeN, raw, resScriptHandler(false))
}

// ExpandScript 用 AI 根据已有剧本正文扩写（丰富场景/对白/冲突），返回扩写后文本。
// 不落库，由前端回填编辑框，用户确认后再「保存并 AI 重新生成分镜」。
func (s *ProjectService) ExpandScript(p *models.Project, episodeN int, scriptText string) (string, error) {
	if strings.TrimSpace(scriptText) == "" {
		return "", fmt.Errorf("剧本内容不能为空")
	}
	epTitle, _ := s.planEpisodeOf(p, episodeN)
	if epTitle == "" {
		epTitle = p.Title
	}
	system := "你是专业的漫剧编剧。根据用户提供的本集剧本正文进行扩写：丰富场景环境描写、人物动作与表情、对白与冲突细节，保持原有剧情走向、人物关系与核心冲突不变，节奏更紧凑有张力。只输出扩写后的完整剧本正文（纯文本，按场景分段，含动作描写与对白），不要输出 JSON、Markdown 标记或任何解释。"
	user := fmt.Sprintf("第 %d 集「%s」剧本正文，请扩写：\n\n%s", episodeN, epTitle, scriptText)
	return s.chatWithSkill(p.ID, models.SkillStageStoryboard, system, user, map[string]string{"episode_n": fmt.Sprint(episodeN), "story_prompt": scriptText})
}

// generateScriptCore 解析 LLM 输出并落库（替换指定集的分镜场景）
func (s *ProjectService) generateScriptCore(p *models.Project, episodeN int, raw string, scriptTextFn func(prefix, script string) string) (*models.Project, []models.Scene, error) {
	res, err := parseScriptJSON(raw)
	if err != nil {
		// 小模型可能在长 JSON 中遗漏逗号、混入未转义文本。最多进行两次受控修复：
		// 第二次携带精确解析错误并基于第一次结果修复，避免重复同一种失败。
		candidate := raw
		originalErr := err
		for attempt := 1; attempt <= 2 && err != nil; attempt++ {
			repairSystem := `你是严格的 JSON 语法修复器。只修复 JSON 的引号、转义、逗号、冒号和括号，不改写、删减或新增剧情。必须保留 script、visual_bible、scenes 以及 scenes 内全部字段。输出前逐字符确认可被标准 JSON.parse 解析。只输出一个 JSON 对象，不要 Markdown 或解释。`
			if attempt == 2 {
				repairSystem += "\n上一次修复仍失败，解析器错误是：" + err.Error() + "。请针对该位置修正，不要原样返回。"
			}
			repaired, repairErr := s.textProvider.Chat(repairSystem, candidate)
			if repairErr != nil {
				return nil, nil, fmt.Errorf("剧本解析失败，第%d次自动修复调用失败: %v；原始解析错误: %w", attempt, repairErr, originalErr)
			}
			candidate = repaired
			res, err = parseScriptJSON(candidate)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("剧本解析失败，两次自动修复后仍不是合法 JSON: %w", err)
		}
	}
	_, _, targetDuration, targetScenes := s.planEpisodeInfo(p, episodeN)
	if targetDuration <= 0 {
		targetDuration = defaultEpisodeTargetSeconds
	}
	if targetScenes <= 0 {
		targetScenes = defaultEpisodeTargetScenes
	}
	// 拟声词/音效不是可配音对白：移回画面描写，避免生成空说话人或“待确认”对白行。
	moveSoundEffectsToContent(res.Scenes, nil)
	// 对白自然语速是硬约束：先按完整句子/说话人拆分超长镜头，再以目标总时长作为可超出的参考下限。
	splitScenesForDialogueDuration(res)
	rebalanceScriptDurations(res, targetDuration)
	if err := validateScriptResult(res, targetDuration, targetScenes); err != nil {
		return nil, nil, fmt.Errorf("剧本结构不完整（可重试）: %w", err)
	}

	// Resolve project identities before persisting references, not just before
	// building asset cards. Otherwise a reused card remains invisible to the Scene.
	registry, err := loadProductionIdentities(s.db, p.ID)
	if err != nil {
		return nil, nil, err
	}
	registry.normalizeScenes(res.Scenes)
	// 全局递增版本号，避免不同项目复用同一 generation。
	var maxGeneration uint
	if err := s.db.Model(&models.Project{}).Select("COALESCE(MAX(generation), 0)").Scan(&maxGeneration).Error; err != nil {
		return nil, nil, err
	}
	newGeneration := maxGeneration + 1

	// 事务写入剧本与场景（仅替换当前集场景）。快照与替换同事务提交，
	// 避免共享工作区中生成失败留下“有修改、无恢复点”的状态。
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&models.ScriptRevision{}) {
			if _, err := createScriptRevisionTx(tx, p.ID, episodeN, "before_script_replace", nil); err != nil {
				return err
			}
		}
		if err := tx.Model(&models.Scene{}).
			Where("project_id = ? AND episode_n = ? AND (archived = ? OR archived IS NULL)", p.ID, episodeN, false).
			Update("archived", true).Error; err != nil {
			return err
		}
		for i, sc := range res.Scenes {
			visibleNames := sceneVisibleNames(sc)
			scene := models.Scene{
				ProjectID: p.ID, EpisodeN: episodeN, Order: i + 1, Generation: newGeneration,
				Title: sc.Title, Content: sceneStoryContentWithDialogues(sc.Content, sc.Dialogues),
				ImagePrompt: sc.ImagePrompt, Duration: normalizeSceneDuration(sc.Duration), Status: "pending",
				Characters:          joinSceneCharacters(visibleNames),
				VisibleCharacters:   joinSceneCharacters(visibleNames),
				VoiceCharacters:     joinSceneCharacters(sc.VoiceCharacters),
				MentionedCharacters: joinSceneCharacters(sc.MentionedCharacters),
				CharacterRolesSet:   true,
				LocationName:        strings.TrimSpace(sc.Location),
				Props:               joinSceneCharacters(sc.Props),
				VisualType:          normalizeVisualType(sc.VisualType, sc.Title+" "+sc.Content+" "+sc.ImagePrompt),
				MegaType:            normalizeMegaType(sc.MegaType),
			}
			if scene.Title == "" {
				scene.Title = fmt.Sprintf("场景 %d", i+1)
			}
			if err := tx.Create(&scene).Error; err != nil {
				return err
			}
			for j, d := range sc.Dialogues {
				if strings.TrimSpace(d.Text) == "" {
					continue
				}
				speechType, character := normalizeScriptSpeech(d.SpeechType, d.Character)
				if speechType == "" {
					continue
				}
				if err := tx.Create(&models.Dialogue{
					SceneID: scene.ID, ProjectID: p.ID, Order: j + 1,
					Character: character, SpeechType: speechType, Text: strings.TrimSpace(d.Text), Status: "pending",
				}).Error; err != nil {
					return err
				}
			}
		}
		status, pipelineStage := "script_done", ""
		if p.AutoGenerate && !p.StopAfterScript {
			status, pipelineStage = "producing", "images"
		}
		if len(res.Scenes) == 0 {
			status, pipelineStage = "draft", ""
		}
		scriptText := scriptTextFn(episodePrefix(p, episodeN), res.Script)
		// 按集保存剧本：scripts map 只替换当前集
		scripts := map[int]string{}
		if strings.TrimSpace(p.Scripts) != "" {
			_ = json.Unmarshal([]byte(p.Scripts), &scripts)
		}
		scripts[episodeN] = scriptText
		scriptsJSON, _ := json.Marshal(scripts)
		return tx.Model(p).Updates(map[string]any{
			"script": scriptText, "scripts": string(scriptsJSON), "visual_bible": res.VisualBible, "status": status, "error": "", "generation": newGeneration,
			"pipeline_stage": pipelineStage,
		}).Error
	})
	if err != nil {
		return nil, nil, err
	}
	// 剧本落库后同步建立本集首次出现的角色、地点和道具卡。角色保持
	// draft，等待用户审核/补全，不根据文本臆造外貌。
	if err := s.upsertProductionEntitiesFromScenes(p.ID, res.Scenes); err != nil {
		return nil, nil, fmt.Errorf("剧本已生成，但同步角色与资产失败: %w", err)
	}

	s.pushProject(p)
	return s.GetProject(p.ID)
}

// episodePrefix 有创作方案时剧本落库带集号前缀
func episodePrefix(p *models.Project, episodeN int) string {
	if strings.TrimSpace(p.Plan) != "" {
		return fmt.Sprintf("第%d集：", episodeN)
	}
	return ""
}

// planEpisodeOf 从创作方案中提取指定集的标题与剧情提示词
func (s *ProjectService) planEpisodeOf(p *models.Project, n int) (string, string) {
	title, brief, _, _ := s.planEpisodeInfo(p, n)
	return title, brief
}

// planEpisodeInfo 从创作方案中提取指定集的完整信息（标题、剧情提示词、目标时长、目标镜头数）
func (s *ProjectService) planEpisodeInfo(p *models.Project, n int) (string, string, float64, int) {
	if strings.TrimSpace(p.Plan) == "" {
		return "", "", 0, 0
	}
	var plan dramaPlan
	if err := json.Unmarshal([]byte(p.Plan), &plan); err != nil {
		return "", "", 0, 0
	}
	for _, ep := range plan.Episodes {
		if ep.N == n {
			// 兼容旧项目缺失字段：使用默认分集时长与镜头数
			targetDuration := ep.TargetDuration
			if targetDuration <= 0 {
				targetDuration = defaultEpisodeTargetSeconds
			}
			targetScenes := ep.TargetScenes
			if targetScenes <= 0 {
				targetScenes = defaultEpisodeTargetScenes
			}
			return ep.Title, ep.Brief, targetDuration, targetScenes
		}
	}
	return "", "", 0, 0
}

const (
	defaultH3GenerationDuration = h3SegmentMaxSeconds
	settingH3MaxDurationSeconds = "h3_max_duration_seconds"
)

func configuredH3GenerationDuration(db *gorm.DB) float64 {
	if db == nil {
		return defaultH3GenerationDuration
	}
	var setting models.Setting
	if err := db.Where("key = ?", settingH3MaxDurationSeconds).First(&setting).Error; err != nil {
		return defaultH3GenerationDuration
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(setting.Value), 64)
	if err != nil || value < minSceneVideoDuration {
		return defaultH3GenerationDuration
	}
	return math.Min(value, maxLongSceneVideoDuration)
}

// normalizeSceneDuration only protects malformed legacy values. A Scene may be a
// long H3 generation unit; internal director Shots keep their own limits. A legacy
// 3 s Scene stays 3 s here; preflight reports it as below the 4 s generation minimum.
func normalizeSceneDuration(duration float64) float64 {
	if duration == 0 {
		return 5
	}
	if duration < minLegacySceneDuration {
		return minLegacySceneDuration
	}
	if duration > maxLongSceneVideoDuration {
		return maxLongSceneVideoDuration
	}
	return duration
}

// aspectVideoSize 画幅 + 分辨率档位对应的视频尺寸（i2v，须 step 32 对齐）
// resolution: "480p"/"720p"/"1080p"/"2k"，默认 480p；尺寸按 32 对齐。
func aspectVideoSize(aspect, resolution string) (int, int) {
	w, h := 832, 480 // 测试机默认 480p 横屏
	switch resolution {
	case "720p":
		w, h = 1280, 704
	case "1080p":
		w, h = 1920, 1088
	case "2k":
		w, h = 2560, 1440
	}
	switch aspect {
	case "9:16": // 竖屏：宽高互换
		return h, w
	case "1:1":
		switch resolution {
		case "1080p":
			return 1920, 1920
		case "2k":
			return 2560, 2560
		case "720p":
			return 1024, 1024
		default:
			return 512, 512
		}
	default: // 16:9 横屏
		return w, h
	}
}

// videoResolution 读取平台设置的视频分辨率档位（测试机默认 480p）
func (s *ProjectService) videoResolution() string {
	var st models.Setting
	if err := s.db.Where("key = ?", "video_resolution").First(&st).Error; err == nil && st.Value != "" {
		return st.Value
	}
	return "480p"
}

// aspectImageSize 画幅对应的文生图尺寸（须满足 seedream 5.0 像素数 ≥ 3686400，且比例与视频一致避免首帧变形）
func aspectImageSize(aspect string) string {
	switch aspect {
	case "9:16":
		return "1440x2560"
	case "1:1":
		return "1920x1920"
	default:
		return "2560x1440"
	}
}

// projectImageSize 取项目画幅对应的文生图尺寸
func (s *ProjectService) projectImageSize(projectID uint) string {
	var p models.Project
	if err := s.db.First(&p, projectID).Error; err == nil {
		return aspectImageSize(p.AspectRatio)
	}
	return aspectImageSize("")
}

func visibleSceneCharacterNames(sc *models.Scene) []string {
	if sc.CharacterRolesSet {
		return parseSceneCharacters(sc.VisibleCharacters)
	}
	return parseSceneCharacters(sc.Characters)
}

func (s *ProjectService) confirmedCharacterAliases(projectID uint, canonical string) []string {
	if strings.TrimSpace(canonical) == "" || !s.db.Migrator().HasTable(&models.CharacterAliasCandidate{}) {
		return nil
	}
	var rows []models.CharacterAliasCandidate
	if err := s.db.Where("project_id = ? AND canonical_name = ? AND status = ?", projectID, canonical, "confirmed").Order("id").Find(&rows).Error; err != nil {
		return nil
	}
	aliases := make([]string, 0, len(rows))
	for _, row := range rows {
		if alias := strings.TrimSpace(row.Alias); alias != "" && alias != canonical {
			aliases = append(aliases, alias)
		}
	}
	return aliases
}

func characterReferenceLine(picture int, canonical, suffix string, aliases []string) string {
	line := fmt.Sprintf("- <Picture %d>：角色「%s」%s", picture, canonical, suffix)
	for _, alias := range aliases {
		line += "；别名「" + alias + "」"
	}
	return line
}

func (s *ProjectService) canonicalCharacterNames(projectID uint, names []string) map[string]string {
	resolved := map[string]string{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			resolved[name] = name
		}
	}
	if len(resolved) == 0 || !s.db.Migrator().HasTable(&models.CharacterAliasCandidate{}) {
		return resolved
	}
	var aliases []models.CharacterAliasCandidate
	if err := s.db.Where("project_id = ? AND status = ?", projectID, "confirmed").Find(&aliases).Error; err != nil {
		return resolved
	}
	for _, alias := range aliases {
		value, canonical := strings.TrimSpace(alias.Alias), strings.TrimSpace(alias.CanonicalName)
		if _, requested := resolved[value]; requested && canonical != "" {
			resolved[value] = canonical
		}
	}
	return resolved
}

// sceneCharacterPortraits 收集场景实际可见角色的参考像（四视图优先，标准像兜底，按出场顺序）。
// 已确认的项目级别名自动解析到同一个角色资产，无需逐Scene重复绑定。
func (s *ProjectService) sceneCharacterPortraits(sc *models.Scene) []models.Character {
	names := visibleSceneCharacterNames(sc)
	if len(names) == 0 {
		return nil
	}
	resolved := s.canonicalCharacterNames(sc.ProjectID, names)
	canonicalNames := make([]string, 0, len(names))
	for _, name := range names {
		canonicalNames = append(canonicalNames, resolved[name])
	}
	var chars []models.Character
	s.db.Where("project_id = ? AND name IN ? AND (portrait != '' OR sheet != '')", sc.ProjectID, canonicalNames).Find(&chars)
	if len(chars) == 0 {
		return nil
	}
	byName := make(map[string]models.Character, len(chars))
	for _, c := range chars {
		byName[c.Name] = c
	}
	ordered, seen := make([]models.Character, 0, len(chars)), map[uint]bool{}
	for _, requested := range names {
		if c, ok := byName[resolved[requested]]; ok && !seen[c.ID] && s.sceneHasCharacter(sc, requested) {
			ordered = append(ordered, c)
			seen[c.ID] = true
		}
	}
	return ordered
}

// buildSceneVideoSpec 按 MiniMax H3 图生视频规则组织引用、动作、摄影机、光线、风格和声音。
// templateOverride 为空则按场景是否有首帧图自动选择；非空则强制使用指定模板。
func (s *ProjectService) buildSceneVideoSpec(sc *models.Scene, pid string, templateOverride string) (tplCode, promptText string, files map[string][]FileMeta) {
	var p models.Project
	_ = s.db.First(&p, sc.ProjectID).Error
	dubs := s.sceneVideoDialogues(sc)
	prompt := strings.TrimSpace(sc.VideoFullPrompt)
	if prompt != "" && isH3KeyframePrompt(prompt) {
		_, refLines := s.sceneVideoReferenceFiles(sc, pid)
		shots, _ := s.currentSceneDirectorShots(sc)
		shots = s.ensureShotDialogueRanges(sc.ID, shots)
		prompt = normalizeSavedH3Audio(prompt, dubs, refLines, shots)
		prompt = s.applySceneShotTimeline(sc, prompt)
	}
	compile := func(code string) string {
		if prompt != "" {
			return prompt
		}
		switch code {
		case "minimax_h3_t2v":
			return s.applySceneShotTimeline(sc, buildH3T2VAPrompt(sc, &p, dubs))
		case "minimax_h3_i2v":
			return s.applySceneShotTimeline(sc, buildH3I2VAPrompt(sc, &p, dubs))
		case "minimax_h3_first_last":
			return s.applySceneShotTimeline(sc, buildH3FL2VAPrompt(sc, &p, dubs))
		default:
			_, refLines := s.sceneVideoReferenceFiles(sc, pid)
			return s.applySceneShotTimeline(sc, buildMiniMaxH3RefPrompt(sc, &p, dubs, refLines))
		}
	}
	if templateOverride != "" {
		return templateOverride, compile(templateOverride), s.buildVideoFilesForTemplate(sc, pid, templateOverride)
	}
	if sc.ImageFile == "" {
		return "minimax_h3_t2v", compile("minimax_h3_t2v"), nil
	}
	// 默认模式继续使用 Ref2VA；人物、场景与分镜参考图在提交阶段统一装配。
	if prompt == "" {
		_, refLines := s.sceneVideoReferenceFiles(sc, pid)
		prompt = s.applySceneShotTimeline(sc, buildMiniMaxH3RefPrompt(sc, &p, dubs, refLines))
	}
	return "minimax_h3_ref2v", prompt, nil
}

// buildVideoFilesForTemplate 根据模板构建所需文件映射；不支持的模板返回 nil。
func (s *ProjectService) buildVideoFilesForTemplate(sc *models.Scene, pid, tplCode string) map[string][]FileMeta {
	switch tplCode {
	case "minimax_h3_i2v", "minimax_h3_storyboard_candidates_selflift", h3SolarRendererTemplate:
		firstImg := strings.TrimSpace(sc.VideoFirstFrameImg)
		if firstImg == "" && storyboardVideoRole(sc) == "start" {
			firstImg = sc.ImageFile
		}
		if firstImg == "" {
			return nil
		}
		return map[string][]FileMeta{"first_frame": {{TaskID: pid, Name: firstImg}}}
	case "minimax_h3_first_last":
		files := map[string][]FileMeta{}
		// 人工首尾帧始终权威；仅显式 start 角色可补首帧。
		firstImg := strings.TrimSpace(sc.VideoFirstFrameImg)
		if firstImg == "" && storyboardVideoRole(sc) == "start" {
			firstImg = sc.ImageFile
		}
		if firstImg != "" {
			files["first_frame"] = []FileMeta{{TaskID: pid, Name: firstImg}}
		}
		// 尾帧：用户明确指定的
		lastImg := strings.TrimSpace(sc.VideoLastFrameImg)
		if lastImg == "" && strings.TrimSpace(sc.ImageFile) != "" && storyboardVideoRole(sc) == "end" {
			lastImg = sc.ImageFile
		}
		if lastImg != "" {
			files["last_frame"] = []FileMeta{{TaskID: pid, Name: lastImg}}
		}
		return files
	case "minimax_h3_ref2v", "minimax_h3_ref2v_single", h3CombatRef2VTemplate, "minimax_h3_t2v":
		return nil
	}
	return nil
}

func defaultSceneVideoAction(sc *models.Scene) string {
	content := strings.TrimSpace(sc.Content)
	if content == "" {
		return "[Shot 1] The primary subject performs one continuous visible action and comes to a natural stop. The camera holds a static shot."
	}
	return "[Shot 1] " + content
}

type h3SceneMode string

const h3CombatActionSkillCode = "minimax-h3-combat-action"

const (
	h3SceneDrama  h3SceneMode = "文戏"
	h3SceneAction h3SceneMode = "武戏"
	h3SceneMixed  h3SceneMode = "文武混合"
)

var h3ActionCuePattern = regexp.MustCompile(`攻击|格挡|闪避|挥剑|挥刀|拔剑|拔刀|刺向|劈向|斩|咬向|咬去|扑咬|蛇口大张|射出|飞射|拳|踢|撞击|追逐|冲锋|交锋|搏斗|战斗|爆炸|开火|射击|扑向|抓住|挣脱|摔倒|击退|击中|防守|反击|施法|法术|结印|阵法|剑气|刀气|掌印|雷法|火球|冰锥|符箓|法宝|黑网|大网|网绳|对轰|能量碰撞|冲击波|护盾|结界`)

func sceneExplicitlyRequiresCombatTemplate(sc *models.Scene) bool {
	if sc == nil {
		return false
	}
	mode, err := normalizeH3SceneMode(sc.SceneMode)
	return err == nil && (mode == h3SceneAction || mode == h3SceneMixed)
}

func enforceSceneModeVideoTemplate(sc *models.Scene, requested string) string {
	if sceneExplicitlyRequiresCombatTemplate(sc) {
		return h3CombatRef2VTemplate
	}
	return strings.TrimSpace(requested)
}

func normalizeH3SceneMode(value string) (h3SceneMode, error) {
	switch mode := h3SceneMode(strings.TrimSpace(value)); mode {
	case "":
		return "", nil
	case h3SceneDrama, h3SceneAction, h3SceneMixed:
		return mode, nil
	default:
		return "", fmt.Errorf("场景类型仅支持文戏、武戏或文武混合")
	}
}

func classifyH3SceneMode(sc *models.Scene, shots []models.Shot, dubs []models.Dialogue) h3SceneMode {
	combatDesigned := false
	for _, shot := range shots {
		if strings.TrimSpace(shot.DirectorSource) == "fight-video-action-design" {
			combatDesigned = true
			break
		}
	}
	if combatDesigned {
		if len(validSceneDialogues(dubs)) > 0 {
			return h3SceneMixed
		}
		return h3SceneAction
	}
	if sc != nil {
		if explicit, err := normalizeH3SceneMode(sc.SceneMode); err == nil && explicit != "" {
			return explicit
		}
	}
	var b strings.Builder
	b.WriteString(sc.Content)
	b.WriteString(" ")
	b.WriteString(sc.VideoPrompt)
	for _, shot := range shots {
		for _, value := range []string{shot.ShotType, shot.Description, shot.PromptSubject, shot.PromptAction, shot.CameraMovement} {
			b.WriteString(" ")
			b.WriteString(value)
		}
	}
	hasAction := h3ActionCuePattern.MatchString(b.String())
	hasDialogue := len(validSceneDialogues(dubs)) > 0
	if hasAction && hasDialogue {
		return h3SceneMixed
	}
	if hasAction {
		return h3SceneAction
	}
	return h3SceneDrama
}

var h3SlowMotionCuePattern = regexp.MustCompile(`(?i)slow[ -]?motion|bullet time|in slow motion|slowly|gradually|lingering pause|slow(?:\s+camera)?\s*(?:speed|push|pull|track|tracking|pan|tilt|movement|glide)|freez(?:e|es|ing)\s+(?:on|at)\s+(?:the\s+)?(?:impact|burst|contact)|缓缓|慢慢|逐渐|慢动作|慢镜头|子弹时间|悬停展示`)
var h3RealTimeCuePattern = regexp.MustCompile(`(?i)real[- ]time|at full speed|immediately|instantly|rapidly|swiftly|in one sharp motion|实时速度|立即|瞬间|迅速`)
var h3SoloSwordPracticeCuePattern = regexp.MustCompile(`单人剑术演练|练习剑术|练剑|以[^，。；]{0,20}为剑`)
var h3VagueSwordPracticePattern = regexp.MustCompile(`(?i)\bmartial forms?\b|\bbrandish(?:es|ing)?\b|\bdanc(?:e|es|ing)\b|\bsweep(?:s|ing)?\s+(?:broad\s+)?(?:blade-like\s+)?strokes?\b|\bcontinuous(?:ly)?\s+(?:full-body\s+)?spin(?:s|ning)?\b|\brepeated(?:ly)?\s+circular\s+(?:swing|motion)s?\b`)
var h3SwordTechniquePattern = regexp.MustCompile(`(?i)(?:rising\s+diagonal|diagonal\s+rising|diagonal\s+upward|upward\s+diagonal)\s+(?:cut|slash)|diagonal\s+(?:cut|slash)|rising\s+(?:cut|slash)|cut(?:s|ting)?\s+(?:diagonally|horizontally)|(?:straight|forward)\s+thrust|thrust(?:s|ing)?(?:\s+(?:the|a)\s+[^,.;]{1,40})?\s+straight\s+forward|(?:drive|drives|driving)\s+(?:a\s+)?(?:straight\s+)?thrust\s+forward|(?:horizontal|downward|upward|cross-body)\s+(?:cut|slash)|slash(?:es|ing)?|parr(?:y|ies)|lunge(?:s|ing)?`)
var h3DiagonalSwordPathPattern = regexp.MustCompile(`(?i)\bdiagonal\b[^.;]{0,80}\b(?:cut|slash|lift|rise|path)\b|\b(?:lower\s+right|lower-right)\b[^.;]{0,100}\b(?:upper\s+left|upper-left)\b`)
var h3ThrustSwordPathPattern = regexp.MustCompile(`(?i)\bthrust(?:s|ing)?\b|\b(?:drive|drives|extend|extends)\b[^.;]{0,80}\b(?:straight\s+(?:ahead|forward)|forward\s+line)\b`)
var h3HorizontalSwordPathPattern = regexp.MustCompile(`(?i)\bhorizontal\b[^.;]{0,80}\b(?:cut|slash|path|motion)\b|\b(?:left\s+to\s+right|right\s+to\s+left)\b[^.;]{0,60}\b(?:cut|slash|path|endpoint)\b`)
var h3SwordFootworkPattern = regexp.MustCompile(`(?i)\b(?:left|right)\s+foot\b|\bsteps?\s+(?:forward|back|left|right|sideways)\b|\bshifts?\s+(?:her|his|their)\s+weight\b|\bweight\s+(?:onto|over)\b|\bstabiliz(?:e|es)\s+(?:her|his|their)\s+weight\b`)
var h3SwordFinishPattern = regexp.MustCompile(`(?i)\bfinish(?:es)?\b|\bend(?:s)?\s+(?:upright|in|with)\b|\bstands?\s+upright\b|\bcloses?\s+(?:her|his|their|the)?\s*stance\b|\bfinal\s+stance\b|\bbranch\s+angled\s+(?:down|toward(?:s)?\s+the\s+ground)\b|\blower(?:s|ing)?\s+(?:the\s+)?branch\s+(?:diagonally\s+)?toward(?:s)?\s+the\s+ground\b|\breturns?\s+to\s+(?:a\s+)?(?:ready|guard|resting)\s+stance\b`)
var h3SwordProhibitionPattern = regexp.MustCompile(`(?i)\b(?:no|never|without|avoid(?:s|ing)?|forbid(?:s|ding)?|must\s+not|does\s+not|do\s+not|rather\s+than|instead\s+of)\b`)
var h3SwordHeldEndpointPattern = regexp.MustCompile(`(?i)\b(?:stops?|holds?|held|remains?)\b[^.;]{0,70}\b(?:endpoint|end\s+point|extended|extension|line|position|pose|stance|tip)\b|\b(?:endpoint|end\s+point)\b[^.;]{0,40}\b(?:stops?|holds?|remains?)\b`)
var h3SwordTransitionPattern = regexp.MustCompile(`(?i)\b(?:immediately|without\s+(?:a\s+)?paus(?:e|ing)|continu(?:es|ing|ous(?:ly)?)|connected|directly\s+into|carr(?:y|ies|ying)|feed(?:s|ing)?\s+(?:directly\s+)?into|without\s+resetting|rather\s+than\s+resetting)\b|\b(?:retracts?|recovers?|redirects?|reverses?|draws?|brings?|folds?|shortens?)\b[^.;]{0,140}\b(?:next|motion|cut|thrust|attack\s+line|footwork|recovery|inward|shoulder|side|center|centre)`)

func hasAffirmativeVagueSwordPractice(value string) bool {
	for _, match := range h3VagueSwordPracticePattern.FindAllStringIndex(value, -1) {
		clauseStart := 0
		if i := strings.LastIndexAny(value[:match[0]], ".;。；"); i >= 0 {
			clauseStart = i + 1
		}
		prefix := value[clauseStart:match[0]]
		if !h3SwordProhibitionPattern.MatchString(prefix) {
			return true
		}
	}
	return false
}

func concreteSwordTechniqueCount(value string) int {
	count := 0
	for _, pattern := range []*regexp.Regexp{h3DiagonalSwordPathPattern, h3ThrustSwordPathPattern, h3HorizontalSwordPathPattern} {
		if pattern.MatchString(value) {
			count++
		}
	}
	if count == 0 {
		count = len(h3SwordTechniquePattern.FindAllString(value, -1))
	}
	return count
}

func h3SoloSwordTimingContractMatches(source, value string, duration float64, shotCount int) bool {
	if shotCount < 2 || !h3SoloSwordPracticeCuePattern.MatchString(source) {
		return true
	}
	lastStart := 0.0
	seen := 1
	for _, match := range officialH3LaterShotPattern.FindAllStringSubmatch(value, -1) {
		if len(match) != 5 {
			continue
		}
		minutes, _ := strconv.Atoi(match[2])
		seconds, _ := strconv.Atoi(match[3])
		millis, _ := strconv.Atoi(match[4])
		lastStart = float64(minutes*60+seconds) + float64(millis)/1000
		seen++
	}
	if seen != shotCount {
		return false
	}
	activeEnd := math.Max(4.5, duration-1.5)
	expectedLastStart := activeEnd * float64(shotCount-1) / float64(shotCount)
	return lastStart >= expectedLastStart-0.75 && lastStart <= expectedLastStart+0.75
}

func h3SoloSwordMotionFlowContractMatches(source, value string) bool {
	if !h3SoloSwordPracticeCuePattern.MatchString(source) {
		return true
	}
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(value, -1)
	if len(matches) < 2 {
		return true
	}
	for i, marker := range matches[:len(matches)-1] {
		end := len(value)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		segment := value[marker[1]:end]
		hasTechnique := h3DiagonalSwordPathPattern.MatchString(segment) || h3ThrustSwordPathPattern.MatchString(segment) || h3HorizontalSwordPathPattern.MatchString(segment) || h3SwordTechniquePattern.MatchString(segment)
		if h3SwordHeldEndpointPattern.MatchString(segment) || !hasTechnique || !h3SwordTransitionPattern.MatchString(segment) {
			return false
		}
	}
	return true
}

func h3SoloSwordPracticeContractMatches(source, value string) bool {
	if !h3SoloSwordPracticeCuePattern.MatchString(source) {
		return true
	}
	if hasAffirmativeVagueSwordPractice(value) || !h3SwordFootworkPattern.MatchString(value) || !h3SwordFinishPattern.MatchString(value) {
		return false
	}
	return concreteSwordTechniqueCount(value) >= 2 && h3SoloSwordMotionFlowContractMatches(source, value)
}

// h3SoloSwordFidelityIssue rejects only source loss: solo practice collapsed into an
// abstract/dance summary or fewer than two concrete sword paths.
func h3SoloSwordFidelityIssue(source, value string) string {
	if !h3SoloSwordPracticeCuePattern.MatchString(source) {
		return ""
	}
	if hasAffirmativeVagueSwordPractice(value) || concreteSwordTechniqueCount(value) < 2 {
		return "单人剑术被压缩成抽象套路：必须保留至少两式明确剑路，禁止连续旋转或舞蹈化概括"
	}
	return ""
}

func h3ActionTempoContractMatches(value string) bool {
	check := strings.NewReplacer("no slow motion", "", "no bullet time", "", "no lingering pause", "", "无慢动作", "", "禁止慢动作", "", "禁止子弹时间", "", "禁止停顿", "").Replace(strings.ToLower(value))
	return !h3SlowMotionCuePattern.MatchString(check) && h3RealTimeCuePattern.MatchString(value)
}

var h3SpellCombatSourcePattern = regexp.MustCompile(`仙术|法术|法宝|结印|手印|灵力|法力|护体|护盾|结界|阵法|符箓|剑气|刀气|掌印|雷法|火球|冰锥|黑网|大网|网绳|银环|对轰|能量碰撞|冲击波`)
var h3SpellTrajectoryPattern = regexp.MustCompile(`(?i)\b(?:launch(?:es|ed|ing)?|release(?:s|d|ing)?|project(?:s|ed|ing)?|surge(?:s|d|ing)?|stream(?:s|ed|ing)?|spread(?:s|ing)?|unfold(?:s|ed|ing)?|descend(?:s|ed|ing)?|travel(?:s|ed|ing)?|race(?:s|d|ing)?|flow(?:s|ed|ing)?)\b[^.;]{0,120}\b(?:energy|force|power|net|threads?|ropes?|rings?|barrier|shield|arc|wave|current|trajectory|line|toward|downward|upward|forward)\b`)
var h3SpellResponsePattern = regexp.MustCompile(`(?i)\b(?:immediately|instantly|at once)\b[^.;]{0,180}\b(?:raise(?:s|d)?|catch(?:es|ing)?|brace(?:s|d)?|resist(?:s|ed|ing)?|block(?:s|ed|ing)?|deflect(?:s|ed|ing)?|push(?:es|ed|ing)?|hold(?:s|ing)?|anchor(?:s|ed|ing)?|shield(?:s|ed|ing)?|barrier|protect(?:s|ed|ing)?)\b|\b(?:raise(?:s|d)?|catch(?:es|ing)?|brace(?:s|d)?|resist(?:s|ed|ing)?|block(?:s|ed|ing)?|deflect(?:s|ed|ing)?|push(?:es|ed|ing)?|shield|barrier)\b[^.;]{0,100}\b(?:incoming|falling|descending|attack|force|energy|net|spell|pressure)\b`)
var h3SpellInteractionPattern = regexp.MustCompile(`(?i)\b(?:collid(?:e|es|ed|ing)|meet(?:s|ing)?|contact(?:s|ed|ing)?|impact(?:s|ed|ing)?|press(?:es|ed|ing)?\s+against|push(?:es|ed|ing)?\s+back|compress(?:es|ed|ing)?|strain(?:s|ed|ing)?|resist(?:s|ed|ing)?|lock(?:s|ed|ing)?\s+against|collision\s+boundary|contact\s+boundary)\b`)
var h3SpellFeedbackPattern = regexp.MustCompile(`(?i)\b(?:shockwave|pressure\s+(?:ring|wave)|impact\s+(?:ring|wave)|dust|sand|grass|debris|fabric|sleeves?|robes?|hair|petals?|ground)\b[^.;]{0,100}\b(?:burst(?:s|ing)?|radiat(?:e|es|ed|ing)|spread(?:s|ing)?|push(?:es|ed|ing)?|blast(?:s|ed|ing)?|scatter(?:s|ed|ing)?|billow(?:s|ed|ing)?|whip(?:s|ped|ping)?|lift(?:s|ed|ing)?|vibrat(?:e|es|ed|ing)?|shudder(?:s|ed|ing)?|crack(?:s|ed|ing)?|ripple(?:s|d|ing)?)\b`)
var h3PictureActsAsEntityPattern = regexp.MustCompile(`(?i)<Picture\s+\d+>\s+(?:itself\s+)?(?:descend(?:s|ed|ing)?|fall(?:s|ing)?|fl(?:y|ies|ying)|attack(?:s|ed|ing)?|wrap(?:s|ped|ping)?|strike(?:s|struck|striking)|move(?:s|d|ing)?)\b`)
var h3BareTimestampPattern = regexp.MustCompile(`(?i)(?:^|[.!?]\s+)At\s+[0-9]{2}:[0-9]{2}\.[0-9]{2,3},`)

// h3SpellClashSourcePattern marks sources that state an actual two-sided clash.
// A one-way cast (a net dropping over someone who merely stands firm) must not be
// forced to gain an invented defense, contact boundary or shockwave.
var h3SpellClashSourcePattern = regexp.MustCompile(`抵抗|抵挡|挡住|挡下|格挡|护体|护盾|结界|对轰|碰撞|撞上|反击|硬抗|撕裂|撕开|震碎|冲击波`)

func h3SpellCombatContractMatches(source, value string) bool {
	if !h3SpellCombatSourcePattern.MatchString(source) {
		return true
	}
	if h3PictureActsAsEntityPattern.MatchString(value) {
		return false
	}
	if !h3SpellTrajectoryPattern.MatchString(value) {
		return false
	}
	if !h3SpellClashSourcePattern.MatchString(source) {
		return true
	}
	return h3SpellResponsePattern.MatchString(value) && h3SpellInteractionPattern.MatchString(value) && h3SpellFeedbackPattern.MatchString(value)
}

func h3CombatShotMarkersMatchTimestamps(value string) bool {
	return len(h3BareTimestampPattern.FindAllString(value, -1)) == 0
}

func subjectTagsByH3Shot(value string) map[int][]string {
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(value, -1)
	out := map[int][]string{}
	for i, match := range matches {
		if len(match) < 4 {
			continue
		}
		n, _ := strconv.Atoi(value[match[2]:match[3]])
		end := len(value)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		seen := map[string]bool{}
		for _, tag := range h3SubjectTagPattern.FindAllString(value[match[1]:end], -1) {
			if !seen[tag] {
				seen[tag] = true
				out[n] = append(out[n], tag)
			}
		}
	}
	return out
}

func restoreAuthoritativeSubjectTags(candidate, authoritative string) string {
	required := subjectTagsByH3Shot(authoritative)
	if len(required) == 0 {
		return candidate
	}
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(candidate, -1)
	if len(matches) == 0 {
		return candidate
	}
	var out strings.Builder
	for i, match := range matches {
		start := match[0]
		if i == 0 {
			out.WriteString(candidate[:start])
		}
		end := len(candidate)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		block := candidate[start:end]
		n, _ := strconv.Atoi(candidate[match[2]:match[3]])
		missing := make([]string, 0)
		for _, tag := range required[n] {
			if !strings.Contains(block, tag) {
				missing = append(missing, tag)
			}
		}
		if len(missing) > 0 {
			relativeMarkerEnd := match[1] - start
			block = block[:relativeMarkerEnd] + " " + strings.Join(missing, " and ") + " participate in this shot." + block[relativeMarkerEnd:]
		}
		out.WriteString(block)
	}
	return strings.TrimSpace(out.String())
}

func normalizeGeneratedH3Action(value string, allowSubjects bool, expectedShotCount int, mode h3SceneMode, referenceLines []string, canonicalSceneContent, authoritativeAction string) string {
	value = regexp.MustCompile(`【\s*Subject\s+([0-9]+)\s*】`).ReplaceAllString(value, "<Subject $1>")
	value = regexp.MustCompile(`(?i)<?Subject\s+([0-9]+)>?`).ReplaceAllString(value, "<Subject $1>")
	value = resolveH3VisualConflicts(coalesceDuplicateH3Shots(stripPromptDialogueNarration(normalizeVideoActionPrompt(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "```"), "```"))))))
	value = englishH3ShotField(value)
	// Models sometimes copy the documentation placeholder literally (for example
	// "At MM:00.000,"). Remove placeholder forms only. Valid numeric timestamps are
	// preserved for unstructured Scenes; persisted Shot timelines overwrite them below.
	value = regexp.MustCompile(`(?i)\bAt\s+(?:MM:(?:SS|[0-9]{2})|[0-9]{2}:SS)\.(?:mmm|[0-9]{3}),?\s*`).ReplaceAllString(value, "")
	if allowSubjects {
		value = useSubjectTags(value, referenceLines)
	}
	value = regexp.MustCompile(`(<Subject\s+[0-9]+>)([A-Za-z])`).ReplaceAllString(value, "$1 $2")
	if expectedShotCount == 1 {
		markers := h3ShotMarkerPattern.FindAllStringSubmatch(value, -1)
		if len(markers) == 0 {
			value = "[Shot 1] " + strings.TrimSpace(value)
		} else if len(markers) > 1 {
			// One authoritative Shot can contain several action beats. Some models emit a
			// new H3 Shot marker for each beat; collapse only the markers, preserving all
			// generated action prose as one continuous camera plan.
			value = h3ShotMarkerPattern.ReplaceAllString(value, " ")
			value = "[Shot 1] " + strings.Join(strings.Fields(value), " ")
		}
	}
	value = applyAuthoritativeSceneShotTimeline(value, canonicalSceneContent)
	if allowSubjects && (mode == h3SceneAction || mode == h3SceneMixed) {
		value = restoreAuthoritativeSubjectTags(value, authoritativeAction)
	}
	return value
}

var h3VisualSpeechCuePattern = regexp.MustCompile(`(?i)\b(?:opens? (?:her|his|their) mouth|parts? (?:her|his|their) lips|prepares? to speak|shouts?|calls? out|speaks?|says?)\b|张开嘴|准备开口|喊出|开口说`)
var h3TimedMicroBeatPattern = regexp.MustCompile(`(?i)\bFrom\s+00:[0-9]{2}\.[0-9]{3}\s+to\s+00:[0-9]{2}\.[0-9]{3}`)

func h3BalancedActionIssues(value string, duration float64, expectedShotCount int, requireBalancedTimeline, hasDialogue bool) []string {
	return append(h3BalancedActionQualityNotes(value, duration, expectedShotCount, requireBalancedTimeline), h3BalancedActionHardIssues(value, expectedShotCount, requireBalancedTimeline, hasDialogue)...)
}

// h3BalancedActionHardIssues reports only broken output: a truncated sentence or
// speech cues in a Scene without structured Dialogue.
func h3BalancedActionHardIssues(value string, expectedShotCount int, requireBalancedTimeline, hasDialogue bool) []string {
	if !requireBalancedTimeline || expectedShotCount != 1 {
		return nil
	}
	var issues []string
	trimmed := strings.TrimSpace(value)
	if trimmed != "" && !strings.ContainsAny(trimmed[len(trimmed)-1:], ".!?") {
		issues = append(issues, "动作正文疑似在句中截断")
	}
	if !hasDialogue && h3VisualSpeechCuePattern.MatchString(value) {
		issues = append(issues, "本Scene没有结构化Dialogue，视觉正文不得出现张嘴、准备开口、喊出或说话动作")
	}
	return issues
}

// h3BalancedActionQualityNotes are density hints for review logs, never repair triggers.
func h3BalancedActionQualityNotes(value string, duration float64, expectedShotCount int, requireBalancedTimeline bool) []string {
	if !requireBalancedTimeline || expectedShotCount != 1 {
		return nil
	}
	var issues []string
	body := strings.TrimSpace(h3ShotMarkerPattern.ReplaceAllString(value, ""))
	wordCount := len(strings.Fields(body))
	minimumWords := int(math.Max(40, math.Min(60, duration*7)))
	maximumWords := int(math.Max(100, math.Min(150, duration*14)))
	if wordCount < minimumWords {
		issues = append(issues, fmt.Sprintf("单镜动作正文过度概括（%d词，至少需要%d词）；应以3个连续动作阶段保留起势、关键变化和结束状态", wordCount, minimumWords))
	}
	if wordCount > maximumWords || len(h3TimedMicroBeatPattern.FindAllString(value, -1)) > 4 {
		issues = append(issues, "单镜动作正文过度细碎；不得逐0.5秒枚举微动作，应合并为3个连续动作阶段")
	}
	phaseTransitions := regexp.MustCompile(`(?i)[.;]|\b(?:then|before|after|as|while|finally)\b`).FindAllString(body, -1)
	if len(phaseTransitions) < 2 {
		issues = append(issues, "单镜正文缺少3个可辨认的连续动作阶段")
	}
	return issues
}

func effectiveGenerationSystem(system string, policy *EffectivePromptPolicy) string {
	if policy == nil || policy.Source == "system_default" || strings.TrimSpace(policy.Content) == "" || strings.TrimSpace(policy.Content) == strings.TrimSpace(system) {
		return system
	}
	return strings.TrimSpace(system) + "\n\n【项目Prompt Policy补充】\n" + strings.TrimSpace(policy.Content) + "\n\n【不可覆盖】以上补充不得删除、放宽或替代前面的H3格式、结构化Dialogue、Subject绑定及武戏实时动作契约。"
}

func combatActionRepairRequest(authoritative, draft string, duration float64) string {
	return combatActionRepairRequestWithIssues(authoritative, draft, duration, "", 0)
}

func combatActionRepairRequestWithIssues(authoritative, draft string, duration float64, issues string, expectedShotCount int) string {
	issueBlock := ""
	if strings.TrimSpace(issues) != "" {
		issueBlock = "\nEXACT VALIDATION FAILURES TO FIX:\n" + strings.TrimSpace(issues) + "\nPreserve every already-valid concrete action from the failed draft and change only what is necessary to resolve these failures.\n"
	}
	structureBlock := ""
	if expectedShotCount > 1 {
		if timing := combatInternalShotTimingInstruction(authoritative, duration, expectedShotCount); timing != "" {
			structureBlock = fmt.Sprintf("\nOUTPUT STRUCTURE: Output exactly %d Shot paragraphs. Shot 1 has no timestamp. Use increasing official [Shot N] At MM:SS.mmm, markers. %s Divide the existing authoritative techniques in their original order; a cut changes only the camera and never restarts or replays movement.\n", expectedShotCount, timing)
		} else {
			interval := normalizeSceneDuration(duration) / float64(expectedShotCount)
			structureBlock = fmt.Sprintf("\nOUTPUT STRUCTURE: Output exactly %d Shot paragraphs. Shot 1 has no timestamp. Shot 2 and later use increasing official [Shot N] At MM:SS.mmm, markers, with cuts near %.3f-second intervals. Divide the existing authoritative techniques in their original order across these Shots; a cut changes only the camera and never restarts the movement.\n", expectedShotCount, interval)
		}
	}
	return fmt.Sprintf(`Rewrite this combat or spell-clash draft into concise official English H3 shot prose. Return only the detailed_description body.
Hard requirements:
- Preserve every explicit authoritative Shot number, order, subject, weapon, spell, location and stated outcome; add no new combatant, power, injury, victory or defeat. When OUTPUT STRUCTURE requires more internal Shots than the source contains, divide the existing actions without inventing or repeating them.
- Motion plays at normal real-time speed across the %.1f-second clip. Give each stated action the time its real physical process needs; never fill time with slow motion, hovering display or a lingering pause.
- Every incoming attack gets an immediate visible reaction in the same Shot. Derive that reaction from the authoritative character state, actual referenced asset, spatial relation and established capability. If the source does not state the outcome, choose a visible reaction that changes no hit/miss/block, injury, victory or defeat fact. If the facts say a target stands firm, does not move, or does not resist, show that steadiness (gaze, braced feet, unchanged stance) instead of inventing a block, counterattack or defense.
- For spells, formations, talismans, or magic treasures, make the effect executable rather than decorative: state the caster/artifact emission source and moving trajectory. Only when the facts state resistance or a clash, also state the defender's resistance, the exact contact/pressure boundary, and a radiating shockwave with physically motivated dust, grass, cloth, hair, or debris response. A named reference <Picture N> controls appearance only; never make <Picture N> itself descend, fly, attack, or wrap a character.
- Every explicit time cut must use an official [Shot N] At MM:SS.mmm, marker. Never put bare "At 00:02.000" or "At 00:04.500" prose inside [Shot 1].
- State direction, target, weapon/spell ownership, any source-stated response, and end pose. No slow motion, bullet time, hovering display, prolonged charge or lingering pause.
- For solo weapon practice, preserve every technique explicitly stated in the authoritative facts. Name at least two concrete paths such as a diagonal cut, thrust, or horizontal cut; state the supporting foot or weight transfer and the final stopping stance. Never summarize them as martial forms, brandishing, sweeping strokes, dancing, repeated circles, or continuous full-body spins.
- Visual prose must be English except exact structured dialogue. Do not output dialogue, headings, Markdown or explanation.
%s%s
AUTHORITATIVE FACTS:
%s

FAILED DRAFT:
%s`, normalizeSceneDuration(duration), structureBlock, issueBlock, authoritative, draft)
}

func h3SceneModeInstruction(mode h3SceneMode) string {
	switch mode {
	case h3SceneAction:
		return "本镜为武戏或仙术对轰：每个Shot只保留一个可验证结果，写清主体起点、实时速度、运动方向、攻防对象、武器或法术归属及结束姿态；接触/落空/被挡与受力位移只写原文已写出的结果。仙术必须写清能量来源、飞行方向与落到目标上的空间结果；仅当原文写明对撞或抵抗时才写碰撞点与冲击。动作按正常实时速度呈现，no slow motion, no bullet time, no lingering pause。保持空间轴线；运镜由你按动作可读性设计，每个Shot一个主要摄影机任务。"
	case h3SceneMixed:
		return "本镜为文武混合：结构化对白与反应逐字保留；动作仍按实时速度呈现，写清方向以及原文已写出的接触和结果，文戏写清说话人、接收者、站位与必要反应。不得让对白说明动作，不得让动作吞掉原文对白；no slow motion, no bullet time, no lingering pause。"
	default:
		return "本镜为文戏：优先保留说话人/听者站位、视线、停顿、距离变化、手上正在做的事和必要反应；镜头以稳定构图或一次轻微运动为主。每个Shot最多保留一个表情变化，禁止堆叠微表情、气氛、关系解释和文学暗示。"
	}
}

var sceneTimedBeatPattern = regexp.MustCompile(`(?m)^\s*(?:【\s*)?([0-9]+(?:\.[0-9]+)?)\s*[—–-]\s*([0-9]+(?:\.[0-9]+)?)\s*秒\s*(?:】\s*|[｜|]\s*)`)

// normalizeSceneTimedBeats converts an explicitly authored Scene-relative timeline into
// official H3 Shot markers. These authored intervals are production authority: unlike an
// inferred cut count, they must not be merged, reordered, retimed, or summarized away.
func normalizeSceneTimedBeats(content string, duration float64) (string, int) {
	matches := sceneTimedBeatPattern.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return content, 0
	}
	if len(matches) == 1 {
		end, _ := strconv.ParseFloat(content[matches[0][4]:matches[0][5]], 64)
		// A lone partial interval must not hide later inline beats or replace
		// the full Scene with a shortened one-Shot interpretation.
		if (duration > 0 && math.Abs(end-duration) > 0.051) || regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?\s*[—–-]\s*[0-9]+(?:\.[0-9]+)?\s*秒`).MatchString(content[matches[0][1]:]) {
			return content, 0
		}
	}
	previousEnd := 0.0
	for i, match := range matches {
		start, err1 := strconv.ParseFloat(content[match[2]:match[3]], 64)
		end, err2 := strconv.ParseFloat(content[match[4]:match[5]], 64)
		if err1 != nil || err2 != nil || end <= start || (i == 0 && math.Abs(start) > 0.001) || (i > 0 && math.Abs(start-previousEnd) > 0.001) || (duration > 0 && end > duration+0.051) {
			return content, 0
		}
		previousEnd = end
	}
	shot := 0
	normalized := sceneTimedBeatPattern.ReplaceAllStringFunc(content, func(marker string) string {
		shot++
		match := sceneTimedBeatPattern.FindStringSubmatch(marker)
		start, _ := strconv.ParseFloat(match[1], 64)
		if shot == 1 {
			return "[Shot 1] "
		}
		return fmt.Sprintf("[Shot %d] At %s, ", shot, formatH3Timestamp(start))
	})
	return normalized, shot
}

// suggestedUnstructuredH3ShotCount only proposes internal cuts when an unstructured Scene
// clearly contains several visible production stages. It never changes Scene authority or
// persists Shots; it prevents a long multi-stage action from being flattened into one summary.
func suggestedUnstructuredH3ShotCount(content string, duration float64) int {
	if duration < minSuggestedCutSceneSeconds || strings.Contains(content, "[Shot ") {
		return 0
	}
	combatBeats := 0
	for _, terms := range [][]string{
		{"斜撩", "撩剑", "diagonal rising cut", "rising diagonal cut"},
		{"直刺", "突刺", "straight thrust", "forward thrust"},
		{"横削", "横斩", "水平削击", "horizontal cut", "horizontal slash"},
		{"劈剑", "下劈", "downward cut"},
		{"点剑", "云剑"},
	} {
		for _, term := range terms {
			if strings.Contains(content, term) {
				combatBeats++
				break
			}
		}
	}
	if combatBeats >= 3 {
		if duration >= minFourCutSoloSwordSceneSeconds && h3SoloSwordPracticeCuePattern.MatchString(content) {
			return 4
		}
		return 3
	}
	if combatBeats == 2 {
		return 2
	}
	groups := 0
	for _, terms := range [][]string{
		{"穿上", "披上", "换上", "穿入", "系紧", "扣紧", "整理衣襟", "披风"},
		{"走向", "推开房门", "推开门", "打开房门", "跨过门槛", "踏入长廊"},
		{"灵气", "威压", "气息", "宫灯", "灯焰", "震得", "摇曳"},
	} {
		matched := false
		for _, term := range terms {
			if strings.Contains(content, term) {
				matched = true
				break
			}
		}
		if matched {
			groups++
		}
	}
	if groups >= 2 {
		return 2
	}
	return 0
}

func combatInternalShotTimingInstruction(content string, duration float64, shotCount int) string {
	if shotCount < 2 || !h3SoloSwordPracticeCuePattern.MatchString(content) {
		return ""
	}
	activeEnd := math.Max(4.5, duration-1.5)
	interval := activeEnd / float64(shotCount)
	cuts := make([]string, 0, shotCount-1)
	for i := 1; i < shotCount; i++ {
		cuts = append(cuts, formatH3Timestamp(interval*float64(i)))
	}
	return fmt.Sprintf("单人演武不得把每式平均拉成慢动作，也不得提前站桩等待旁白结束：后续内部Shot依次在%s附近切入，持续可见的落地步法、重心交换和兵器控制必须延续到约%.1f秒；最后约1.5秒才进入最终收势。保留Scene明确的每式剑路及其顺序，并可在这些既定剑路之间补充与实际兵器相容、且不改变剧情结果的V7基础过渡（点剑、劈剑、上架格挡、弓步/虚步/进步转换中择其必要者），不得重复招式、连续转圈、舞蹈化摆动、法术、命中、伤害或胜负。", strings.Join(cuts, "、"), activeEnd)
}

func structuredShotsCoverScene(shots []models.Shot, duration float64) bool {
	if len(shots) == 0 || duration <= 0 {
		return false
	}
	// Shots are internal cut points and may be shorter than 3 seconds; only
	// their total has to match the Scene that is actually generated.
	total := 0.0
	for _, shot := range shots {
		if shot.Duration <= 0 || shot.Duration > maxShotDuration {
			return false
		}
		total += shot.Duration
	}
	return math.Abs(total-duration) <= shotDurationTolerance
}

var h3InvisiblePsychologyPattern = regexp.MustCompile(`(?i)\b(?:feels?|felt|becomes?)\s+(?:reassured|relieved|confident|worried|hopeful)|\b(?:inner|internal)\s+(?:thought|feeling|emotion)|\brenewed confidence\b`)

func h3ShotCameraMoveConflict(value string) bool {
	matches := h3ShotMarkerPattern.FindAllStringIndex(value, -1)
	for i, match := range matches {
		end := len(value)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		block := strings.ToLower(value[match[0]:end])
		categories := 0
		for _, terms := range [][]string{
			{"static camera", "camera remains fixed", "camera holds a stable", "camera holds a fixed"},
			{"push-in", "pushes in", "dolly forward", "dollies forward"},
			{"pull-out", "pulls out", "dolly backward", "dollies backward"},
			{"tracking", "tracks ", "lateral track"},
			{"camera pans", "panning", "pan left", "pan right"},
			{"camera arcs", "arc around", "orbit"},
			{"camera zooms", "zoom in", "zoom out"},
		} {
			for _, term := range terms {
				if strings.Contains(block, term) {
					categories++
					break
				}
			}
		}
		if categories > 1 {
			return true
		}
	}
	return false
}

// GenerateSceneVideoAction 用文本模型生成用户可审核编辑的 Ref2VA detailed_description 正文。
func validateCombatShotProvenance(shots []models.Shot) error {
	combatReferences, err := NewCombatReferenceService()
	if err != nil {
		return fmt.Errorf("加载战斗资料审计失败: %w", err)
	}
	for _, shot := range shots {
		if strings.TrimSpace(shot.DirectorSource) != "fight-video-action-design" {
			continue
		}
		status := combatReferences.ProvenanceStatus(shot)
		if status.Status == "stale" {
			return fmt.Errorf("镜头%d的战斗资料审计已过期或无法复现，请重新生成并审核战斗导演草稿", shot.Order)
		}
	}
	return nil
}

// h3PromptTrace collects which Skill revisions produced one H3 prompt generation. Calls made
// without a Skill (plain translation or design prompts) are not listed.
type h3PromptTrace struct {
	Source string            `json:"source,omitempty"`
	Skills []SkillProvenance `json:"skills"`
}

func (t *h3PromptTrace) add(p *SkillProvenance) {
	if t != nil && p != nil {
		t.Skills = append(t.Skills, *p)
	}
}

func (t *h3PromptTrace) setSource(source string) {
	if t != nil {
		t.Source = source
	}
}

func (s *ProjectService) GenerateSceneVideoAction(sc *models.Scene) (string, error) {
	return s.generateSceneVideoAction(sc, nil)
}

func (s *ProjectService) generateSceneVideoAction(sc *models.Scene, trace *h3PromptTrace) (string, error) {
	if s.textProvider == nil {
		return "", fmt.Errorf("文本生成服务未配置")
	}
	_, refLines := s.sceneVideoReferenceFiles(sc, fmt.Sprint(sc.ProjectID))
	openingPicture := openingPictureTag(refLines)
	// Without an opening frame, reference usage is already stated in
	// subject_definitions; asking the body to restate it made models copy this
	// instruction verbatim into [Shot 1].
	openingInstruction := "直接写开场机位、人物位置与动作；不得在正文解释参考图用途，也不得假定任何图片是 0.00 秒开始画面"
	if openingPicture != "" {
		openingInstruction = "说明画面可从" + openingPicture + " 的参考状态开始；随后直接写动作与镜头"
	}
	generationContent := sceneDialogueGenerationContent(sc)
	canonicalSceneContent := normalizeUserH3ShotMarkers(generationContent)
	canonicalSceneContent, explicitTimedShotCount := normalizeSceneTimedBeats(canonicalSceneContent, normalizeSceneDuration(sc.Duration))
	if explicitTimedShotCount == 0 && len(h3ShotMarkerPattern.FindAllStringIndex(canonicalSceneContent, -1)) > 1 {
		trace.setSource("authored_shot_translation")
		// 作者镜头仍是权威；已保存站位与上一场结尾状态只补原文没写的空间细节。
		return s.compileAuthoredH3ShotAction(sc, canonicalSceneContent, refLines, sceneBlockingPromptContext(sc)+s.sceneInheritedStateContext(sc))
	}
	sourceEventLedger := formatH3SourceEventLedger(canonicalSceneContent)
	dubs := s.sceneVideoDialogues(sc)
	shots, err := s.currentSceneDirectorShots(sc)
	if err != nil {
		return "", err
	}
	if err := validateCombatShotProvenance(shots); err != nil {
		return "", err
	}
	sceneMode := classifyH3SceneMode(sc, shots, dubs)
	promptShots := shots
	shotContext := s.sceneShotContext(sc)
	if explicitTimedShotCount > 0 {
		promptShots = nil
		shotContext = "Scene正文已包含明确的逐段时间轴，是本次动作、状态、构图与切点的最高视觉权威；旧结构化Shot不得覆盖、合并或概括这些段落。"
	} else if (sceneMode == h3SceneAction || sceneMode == h3SceneMixed) && !structuredShotsCoverScene(shots, normalizeSceneDuration(sc.Duration)) {
		promptShots = nil
		shotContext = "现有结构化Shot时长或范围与Scene不一致，本次不得作为动作权威；请仅按Scene权威事实生成内部Shot。"
	}
	suggestedShotCount := explicitTimedShotCount
	if suggestedShotCount == 0 && len(promptShots) == 0 {
		suggestedShotCount = suggestedUnstructuredH3ShotCount(canonicalSceneContent, normalizeSceneDuration(sc.Duration))
	}
	requireBalancedTimeline := len(promptShots) == 1 && len(promptShots[0].ActionTimeline) > 4
	validDialogues := validSceneDialogues(dubs)
	dialogueContext := "无结构化对白；禁止生成说话、旁白或人声"
	if len(validDialogues) > 0 {
		valid := validDialogues
		lines := make([]string, 0, len(valid))
		for i, d := range valid {
			speaker := strings.TrimSpace(d.Character)
			if speaker == "" {
				speaker = "旁白"
			}
			lines = append(lines, fmt.Sprintf("D%d ", i+1)+"[speech_type="+d.SpeechType+"] "+speaker+"："+strings.TrimSpace(d.Text))
		}
		dialogueContext = strings.Join(lines, "\n")
	}
	combatDetailRule := "每个Shot围绕一个主要动作或同一连续因果过程写一个紧凑英文段落；主要动作可以包含多个必要中间步骤，绝不能只保留起点和终点。25至45个英文单词只是简单事件的说明性参考，不是上限。若完整编译当前正文的可见过程需要更长，必须写足，不得为字数删除、合并或概括源事件。"
	if sceneMode == h3SceneAction || sceneMode == h3SceneMixed {
		combatDetailRule = "每个武戏Shot使用足够但不冗余的英文动作描述，通常约60至120词；不得为满足短文本而把输入中明确的动作步骤压缩成martial forms、brandishing、sweeping strokes等概括词。输入已明确的每个步法、武器轨迹、停止点和收势必须逐项保留。"
	}
	system := fmt.Sprintf(`你是 MiniMax H3 Ref2VA 视频导演兼镜头编译者：剧情事实以用户正文为准，镜头语言由你设计。只输出 detailed_description 正文，不输出字段名、解释、规则或 Markdown。
除结构化Dialogue原文外，输出必须全部使用简洁自然的英文。使用官方 [Shot 1] 和 [Shot N] At MM:SS.mmm, 控制格式；不得翻译、复述或自行补写对白。
正文是给视频模型执行的镜头指令，不是剧本复述；必须完整编译用户当前正文的可见过程，不是写摘要。%s不得用分号堆砌同义短语。
运镜必须自然融入动作句：明确运动类型；仅在确有意义时写小/大幅度和慢/快速，正常速度与中等幅度省略。运镜可以随时间从固定转为移动，按镜头时间顺序表达清楚，避免把人物运动误写成摄影机运动。
按源文原序保留可见的起因/触发、物质或对象的出现与状态转变、主动运动的方向和作用力、对象间接触/作用、传播过程，以及环境最终状态。这些是动作链，不属于应删除的文学“前因后果”。不得复述剧情背景（指不可见的背景解释）、人物关系、心理活动、内心想法、氛围解释或观众感受；禁止“仿佛想说什么”“未说出口的问题”“沉默中充满”等文学化语言暗示。
第一句以 [Shot 1] 开头，%s。不得新增角色、对白、道具、地点、胜负、伤亡或剧情结果。不得创造用户未写的威胁、攻击、应对或剧情推进；禁止为制造戏剧性而补出防御、反击或新结果，也不得写出与原文状态矛盾的反应（原文写“没有后退”就不得后退，写“一言不发”就保持闭口）。
导演权：在不改变上述剧情事实的前提下，你必须主动设计镜头语言——每个Shot的景别、机位角度、运镜、前景/构图与光线变化；开场写清每个人物在画面左/中/右的位置与朝向，全片保持同一对峙轴线，切镜不越轴；术法、兵器光效和法宝写明归属与发出部位。只写该机位实际看得见的细节：背对镜头或被遮挡的人物不写表情、脸色、眼神或嘴唇；按每段动作量分配各Shot时长，不得让对白镜头占满大部分时长而把多个动作挤进最后一两秒。你可以把原文已经表达的情绪（紧张、恐惧、凶狠、沉稳）落成不改变剧情的可见细节表演，如视线追随、眉头压低、指节收紧、肩膀缩起、双脚站稳；这些是镜头表演，不是新剧情。最后一个Shot停在原文的最终状态，不得越过它继续推进。
按每条Dialogue的speech_type分别处理发声方式：dialogue是现场说话，可在该句期间同步口型；monologue是可听见的内心画外声，该人物在该句期间嘴唇完全闭合，不做开口或说话口型，只保留原文的可见反应；narration和offscreen_dialogue不驱动画面人物口型。闭口要求仅作用于对应语句/时段，不得阻止同一人物后续dialogue正常开口。对白文本将由系统确定性加入，你不得在正文输出台词、<d>标签或改写台词；但你要在该句实际说出的Shot里写一个独立的可见说话节拍句（说话人、朝向谁、神态，如 「燕承 glares at 柳石 and shouts.」），并紧接该句单独写对应占位符 [[D1]]、[[D2]]……（序号即结构化对白的D编号，每条恰好一次、按顺序），系统会把占位符确定性替换为台词；把与台词同时发生的动作（原文“话音未落”等）写在该节拍之后的同一Shot内，并为该Shot留足台词时长（按每秒`+pacingNumber(defaultChineseCharsPerSecond)+`个汉字估算，标点只加短暂停顿，连续标点按一次停顿计算）。无结构化对白时，人物保持闭口，不得描写嘴唇微张、欲言又止或任何说话暗示。
正文中的人物身份占位必须逐字使用【场景剧情】和【Shot导演设计】里的中文真实角色名，以便系统确定性替换为正确 <Subject N>；【实际参考绑定】中的道具和场景同样逐字使用其中文名（如道具「X」写作 X），系统会替换为对应 <Picture N> 引用；其余视觉叙述使用英文。严禁拼音、英文音译、别名，也禁止自行猜测Subject编号。
四视图只负责人物身份与服装，场景图只负责环境；不得从参考图反推剧情，不得复述或猜测外貌、服装、陈设。
场景类型规则：%s`, combatDetailRule, openingInstruction, h3SceneModeInstruction(sceneMode))
	actionTask := ""
	if excludedCount := currentSceneDialogueExclusionCount(sc); excludedCount > 0 {
		actionTask += fmt.Sprintf("\n\n【用户对白排除】用户已排除%d条引号误识别，不得当作发声。", excludedCount)
	}
	if requireBalancedTimeline {
		actionTask += "\n\n【单个Native Shot动作密度】结构化action_timeline中的微时间段只是动作事实，不得逐段照抄。把它们确定性合并为恰好3个按时间顺序衔接的可见阶段：起始动作、核心变化、结束状态。整段约50至100个英文单词，只保留关键身体动作、道具状态、视线/表情变化和一种主运镜；不得压缩为一句概述，也不得逐0.5秒枚举。"
	}
	if explicitTimedShotCount > 1 {
		actionTask += fmt.Sprintf("\n\n【Scene显式时间轴硬约束】Scene正文已经定义恰好%d个连续时间段，它们是权威镜头计划。必须逐段保留原始起止时间、人物、道具状态、观察目标、手部动作、步法、视线、说话动作和最终状态；只允许翻译并整理为可执行视觉英文，禁止合并、删除、重排、平均重分时长或用概括动作替代具体细节。输出必须恰好%d个Shot，切入时间逐字采用Scene中的官方标记。结构化对白文本由系统另行插入，但其开口动作和所在Shot必须保留。", explicitTimedShotCount, explicitTimedShotCount)
	} else if suggestedShotCount > 1 {
		if sceneMode == h3SceneAction || sceneMode == h3SceneMixed {
			actionTask += fmt.Sprintf("\n\n【武戏内部Shot拆分】当前Scene包含多个明确动作阶段，必须生成恰好%d个内部Shot并保持一条连续实时动作时间线。Shot 1不得带时间戳，后续Shot必须使用递增的官方At MM:SS.mmm切入时间；切镜只换机位，不得重新起势。把已明确的剑路按顺序分配到各Shot，每式保持启动、轨迹、停止点和下一式接口；不得把三式塞入一个Shot后用慢动作、花瓣、转圈或尾帧补间填满时长。%s", suggestedShotCount, combatInternalShotTimingInstruction(canonicalSceneContent, normalizeSceneDuration(sc.Duration), suggestedShotCount))
		} else {
			actionTask += fmt.Sprintf("\n\n【无结构化Shot的可见阶段拆分】当前Scene包含多个连续可见阶段，必须生成恰好%d个内部Shot并保持一个连续视频；Shot 1不得带时间戳，Shot 2必须使用合理的官方At MM:SS.mmm切入时间。第一镜完整表现前一阶段的实际动作步骤，后一镜表现后续动作与环境结果。不得把全部剧情压缩成一个Shot，不得只写dons/puts on而跳过穿袖、合襟、束带、披挂或扣合等原文所要求的可见过程。心理状态必须改写为可见表情或姿态变化。", suggestedShotCount)
		}
	}
	if len(promptShots) > 1 && explicitTimedShotCount == 0 {
		actionTask += fmt.Sprintf("\n\n【导演镜头参考】已保存%d个导演Shot，是推荐的切镜方案：优先沿用其切点、景别和对白归属；剧情确有需要时可以合并或增加切点。每个Shot使用官方[Shot N]标记，Shot 2起必须带递增的At MM:SS.mmm切入时间。", len(promptShots))
	}
	if sceneMode == h3SceneAction || sceneMode == h3SceneMixed {
		actionTask += "\n\n【武戏硬任务】动作必须从开头立即以正常实时速度启动。武器、法宝、灵兽、术法和能量形态只能读取下方Scene与实际参考绑定，不得用通用武器替换，不得创造未提供的装备或术法。严格编译原文实际写出的攻击、应对、命中、胜负与环境反馈；原文没有写出的威胁或响应一律不得补造。每个动作按其真实过程分配时长，不得用慢速或停顿填充。"
	}
	contentInstruction := "完整编译用户当前正文中全部可见事件，不要写摘要；背景解释可省略，但不得省略任何可见因果链、触发、物质出现、对象状态转变、运动方向、作用力、交互、传播或环境结局。SOURCE EVENT LEDGER只是完整性清单，不要求一个EVENT对应一个Shot，也不得据其数量强制定时或切镜。"
	if explicitTimedShotCount > 0 {
		contentInstruction = "逐段忠实编译Scene显式时间轴中的全部可见事实；不得把具体观察、手部动作、道具状态、步法、视线、说话动作或结束状态概括掉。"
	}
	// Combat requests carry a plot-node ledger; the model anchors each completed node and the
	// anchors are checked, then stripped, before any normalization sees the text.
	var plotNodes []string
	plotLedger := ""
	if sceneMode == h3SceneAction || sceneMode == h3SceneMixed {
		plotNodes = h3PlotNodes(canonicalSceneContent)
		var voices []string
		if len(validDialogues) > 0 {
			voices = strings.Split(dialogueContext, "\n")
		}
		plotLedger = formatH3PlotLedger(plotNodes, voices)
	}
	user := fmt.Sprintf("目标时长：%.1f秒。%s场景剧情中已明确存在的每个[Shot N]都必须原序保留，禁止合并或删除。%s\n\n【场景剧情（视觉与时间线最高权威）】\n%s\n\n【SOURCE EVENT LEDGER（逐项覆盖，不是Shot计划）】\n%s\n\n【Shot导演设计（仅供机位、构图、光线等电影化语境；不得覆盖、删减或替换当前Scene事实，即使Scene没有显式时间轴）】\n%s\n\n【结构化对白（仅判断口型时机）】\n%s\n\n【实际参考绑定（仅身份与外观）】\n%s%s%s", normalizeSceneDuration(sc.Duration), contentInstruction, actionTask, canonicalSceneContent, sourceEventLedger, shotContext, dialogueContext, strings.Join(refLines, "\n"), sceneBlockingPromptContext(sc)+s.sceneInheritedStateContext(sc)+sceneCallContext(s.db, sc), plotLedger)
	policy, err := NewPromptPolicyService(s.db).Resolve(PromptPolicyContext{ProjectID: sc.ProjectID, SceneID: &sc.ID}, PromptPolicyVideoPolish, system)
	if err != nil {
		return "", fmt.Errorf("解析视频提示词策略失败: %w", err)
	}
	effectiveSystem := effectiveGenerationSystem(system, policy)
	callAction := func(request string) (string, error) {
		if (sceneMode == h3SceneAction || sceneMode == h3SceneMixed) && s.skills != nil {
			output, provenance, err := s.skills.ChatWithConfiguredOrFallbackSkillTraced(sc.ProjectID, models.SkillStageVideoPrompt, h3CombatActionSkillCode, s.textProvider, effectiveSystem, request, map[string]string{"request": request})
			if err == nil {
				trace.add(provenance)
			}
			return output, err
		}
		return s.textProvider.Chat(effectiveSystem, request)
	}
	stepNumber := 0
	version := s.preparationVideoVersion(sc)
	chatAction := func(request string) (string, error) {
		stepNumber++
		stage := "video_prompt"
		if stepNumber > 1 {
			stage = fmt.Sprintf("plot_anchor_or_structure_repair_%d", stepNumber-1)
		}
		type checkpoint struct {
			Output string
			Skills []SkillProvenance
		}
		raw, err := preparationStep(s.db, sc.ProjectID, sc.ID, stage, version, effectiveSystem, request, func() (string, error) {
			output, err := callAction(request)
			if err != nil {
				return "", err
			}
			var skills []SkillProvenance
			if trace != nil {
				skills = trace.Skills
			}
			body, err := json.Marshal(checkpoint{Output: output, Skills: skills})
			return string(body), err
		})
		if err != nil {
			return "", err
		}
		var saved checkpoint
		if err := json.Unmarshal([]byte(raw), &saved); err != nil {
			return "", err
		}
		if trace != nil {
			trace.Skills = saved.Skills
		}
		return saved.Output, nil
	}
	out, err := chatAction(user)
	if err != nil {
		return "", fmt.Errorf("AI 生成视频动作提示词失败: %w", err)
	}
	out = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(out), "```"), "```"))
	// “重新生成”必须只使用当前Scene/Shot事实。旧VideoFullPrompt是上一版审核结果，
	// 只能由查看/正式提交路径读取，绝不能在AI失败时偷偷回填，否则每次点击都会
	// 返回完全相同的旧提示词，看起来像模型从未执行。
	authoritativeFallback := func() string {
		if (sc.StoryContentEdited || sc.DirectorSourceStale) && strings.TrimSpace(canonicalSceneContent) != "" {
			return resolveH3VisualConflicts(coalesceDuplicateH3Shots(stripPromptDialogueNarration(canonicalSceneContent)))
		}
		if suggestedShotCount > 1 && (sceneMode == h3SceneAction || sceneMode == h3SceneMixed) {
			return defaultSceneVideoAction(sc)
		}
		if len(promptShots) > 0 {
			return rebuildStructuredShotAction(promptShots)
		}
		if strings.TrimSpace(canonicalSceneContent) != "" {
			return resolveH3VisualConflicts(coalesceDuplicateH3Shots(stripPromptDialogueNarration(canonicalSceneContent)))
		}
		return defaultSceneVideoAction(sc)
	}
	// Saved director Shots are a reviewed reference, not a binding cut plan: the H3
	// director may merge or add cuts. Only cuts authored in the Scene text and the
	// suggested stage count fix the count; a single long Native Shot stays one Shot.
	expectedShotCount := suggestedShotCount
	if requireBalancedTimeline {
		expectedShotCount = 1
	}
	combatMode := sceneMode == h3SceneAction || sceneMode == h3SceneMixed
	for _, marker := range h3ShotMarkerPattern.FindAllStringSubmatch(canonicalSceneContent, -1) {
		if len(marker) == 2 {
			if n, _ := strconv.Atoi(marker[1]); n > expectedShotCount {
				expectedShotCount = n
			}
		}
	}
	authoritativeTimedFallback := func() string {
		if explicitTimedShotCount == 0 {
			return ""
		}
		// Preserve every authored timed beat when the model collapses or omits one.
		// Spoken text is removed here and reinserted deterministically from Dialogue,
		// while the visible speaking action remains in its original interval.
		visual := quotedDialoguePattern.ReplaceAllString(canonicalSceneContent, "")
		visual = h3DialogueTagPattern.ReplaceAllString(visual, "")
		return useSubjectTags(strings.TrimSpace(visual), refLines)
	}
	authoritativeBoundAction := useSubjectTags(authoritativeFallback(), refLines)
	// anchorIssues is keyed by the prepared text (with and without Subject tags), so only
	// model output is held to the plot-anchor contract, never a deterministic fallback.
	// Output with no anchor at all ignored the protocol and cannot be checked: that is only
	// logged. Repairing it does not make the model add anchors; it only multiplies paid calls
	// and returns the same draft. Partial, duplicate or disordered anchors are still repaired.
	anchorIssues := map[string][]string{}
	prepareGeneratedAction := func(value string, allowSubjects bool) string {
		var issues []string
		if combatMode {
			anchored := h3PlotAnchorPattern.MatchString(value)
			value, issues = checkH3PlotAnchors(value, len(plotNodes))
			if !anchored && len(plotNodes) > 0 {
				log.Printf("[h3-prompt-quality] scene=%d notes=%q", sc.ID, "模型未标注剧情锚点，无法校验剧情节点完整性")
				issues = nil
			}
		}
		prepared := normalizeGeneratedH3Action(value, allowSubjects, expectedShotCount, sceneMode, refLines, canonicalSceneContent, authoritativeBoundAction)
		// The key is the anchor-free text, so a repair that only adds the missing anchors maps
		// to the same key as the failed draft: the latest check must replace the old result.
		for _, key := range []string{prepared, useSubjectTags(prepared, refLines)} {
			if len(issues) > 0 {
				anchorIssues[key] = issues
			} else {
				delete(anchorIssues, key)
			}
		}
		return prepared
	}
	// Hard issues are facts the director cannot override: untranslated prose, broken
	// Subject/Shot structure, lost characters or source techniques, and speech that
	// contradicts the Dialogue. Only these trigger a paid repair round. Plot-anchor issues
	// are added separately so a draft failing only on anchors can be recognised.
	actionNonAnchorIssues := func(value string, allowSubjects bool) []string {
		issues := make([]string, 0, 8)
		if strings.TrimSpace(value) == "" {
			issues = append(issues, "模型返回了空动作正文")
		}
		hanCheck := value
		for _, name := range append(parseSceneCharacters(sc.Characters), referenceAssetNames(refLines)...) {
			hanCheck = strings.ReplaceAll(hanCheck, name, "")
		}
		if regexp.MustCompile(`[\p{Han}]`).MatchString(hanCheck) {
			issues = append(issues, "仍含未翻译的中文视觉正文")
		}
		if !allowSubjects && strings.Contains(value, "<Subject ") {
			issues = append(issues, "初稿不得自行猜测Subject编号")
		}
		if h3VisualDraftResiduePattern.MatchString(value) {
			issues = append(issues, "仍含字段标题、模板残留或解释文字")
		}
		if h3InvisiblePsychologyPattern.MatchString(value) {
			issues = append(issues, "仍含不可见心理活动，必须改写为可见表情或动作")
		}
		if h3PictureActsAsEntityPattern.MatchString(value) {
			issues = append(issues, "参考Picture只能约束外观，不能作为自行移动或攻击的实体")
		}
		if !allowSubjects {
			for _, name := range parseSceneCharacters(sc.Characters) {
				if strings.Contains(shotContext, name) && !strings.Contains(value, name) {
					issues = append(issues, "遗漏角色"+name)
				}
			}
		}
		if allowSubjects && len(subjectTagsByH3Shot(authoritativeBoundAction)) > 0 && !strings.Contains(value, "<Subject ") {
			issues = append(issues, "缺少Subject绑定")
		}
		contract := parseH3PromptContract(value)
		issues = append(issues, contract.SubjectRangeIssues(len(refLines))...)
		if combatMode {
			if contract.BareTimestamps > 0 {
				issues = append(issues, "时间切点必须使用官方[Shot N] At MM:SS.mmm,标记，不能只在同一个Shot正文中写裸At时间")
			}
			if issue := h3SoloSwordFidelityIssue(canonicalSceneContent, value); issue != "" {
				issues = append(issues, issue)
			}
		}
		issues = append(issues, h3BalancedActionHardIssues(value, expectedShotCount, requireBalancedTimeline, len(validDialogues) > 0)...)
		issues = append(issues, contract.ShotStructureIssues(expectedShotCount)...)
		return issues
	}
	actionHardIssues := func(value string, allowSubjects bool) []string {
		issues := actionNonAnchorIssues(value, allowSubjects)
		if combatMode {
			issues = append(issues, anchorIssues[value]...)
		}
		return issues
	}
	// anchorOnlyDraft keeps the latest model draft whose only hard issue is the plot-anchor
	// contract. If every repair round fails, that English draft is kept instead of falling
	// back to the Chinese Scene text (user decision: anchors are repaired, never at the cost
	// of losing an otherwise valid draft).
	anchorOnlyDraft := ""
	noteAnchorOnlyDraft := func(value string, allowSubjects bool) {
		if combatMode && len(anchorIssues[value]) > 0 && len(actionNonAnchorIssues(value, allowSubjects)) == 0 {
			anchorOnlyDraft = useSubjectTags(value, refLines)
		}
	}
	// Quality notes are director choices (pacing words, camera wording, choreography
	// detail, cut count). They are logged for review and never force a rewrite.
	actionQualityNotes := func(value string) []string {
		notes := make([]string, 0, 6)
		if combatMode && !h3ActionTempoContractMatches(value) {
			notes = append(notes, "未写明实时速度或含慢速措辞")
		}
		if h3ShotCameraMoveConflict(value) {
			notes = append(notes, "单个Shot包含多种主运镜")
		}
		if combatMode && !h3SoloSwordPracticeContractMatches(canonicalSceneContent, value) {
			notes = append(notes, "单人剑术步法/收势/连续剑路描写不完整")
		}
		if combatMode && !h3SpellCombatContractMatches(canonicalSceneContent, value) {
			notes = append(notes, "仙术来源、轨迹或源文对撞的接触反馈描写不完整")
		}
		notes = append(notes, h3BalancedActionQualityNotes(value, normalizeSceneDuration(sc.Duration), expectedShotCount, requireBalancedTimeline)...)
		notes = append(notes, parseH3PromptContract(value).TimelineNotes(normalizeSceneDuration(sc.Duration))...)
		return notes
	}
	actionTrusted := func(value string, allowSubjects bool) bool {
		return len(actionHardIssues(value, allowSubjects)) == 0
	}
	actionTrustIssues := func(value string) string {
		issues := actionHardIssues(value, true)
		if len(issues) == 0 {
			return "动作正文未通过内部路由检查；已保留模型原文供继续使用"
		}
		return strings.Join(issues, "；")
	}
	generationSource := "initial_model"
	out = prepareGeneratedAction(out, false)
	noteAnchorOnlyDraft(out, false)
	if !actionTrusted(out, false) {
		boundDraft := useSubjectTags(out, refLines)
		balanceRule := ""
		if requireBalancedTimeline {
			balanceRule = " For this one Native Shot, merge micro timeline entries into exactly three chronological phases and 50-100 English words. Do not enumerate every sub-second interval and do not reduce the action to one summary sentence."
		}
		if len(validDialogues) == 0 {
			balanceRule += " There is no structured Dialogue: all visible characters keep their lips closed; remove every mouth-opening, preparing-to-speak, shouting, calling, or speaking cue."
		}
		authoritativeFacts := useSubjectTags(canonicalSceneContent, refLines)
		failedDraft := boundDraft
		repairedOK := false
		shotCountRule := "Keep the draft's Shot structure in original event order; omit, reorder, or invent nothing."
		if expectedShotCount > 0 {
			shotCountRule = fmt.Sprintf("Produce exactly %d Shot paragraphs in original event order; omit, merge, reorder, retime, or invent nothing.", expectedShotCount)
		}
		for attempt := 1; attempt <= 2; attempt++ {
			repairUser := fmt.Sprintf("Rewrite the draft into concise official English H3 shot prose using the authoritative Scene facts below. %s%s Convert psychology into visible facial or posture changes. For dressing, show physical garment handling and intermediate states instead of jumping to the completed outfit. Visible cause-and-effect mechanics are executable facts, not optional background: retain every stated trigger, object appearance, state transition, force interaction, propagation and environmental result in source order. For combat or spell clashes, motion proceeds at full real-time speed; include only the responses and outcomes actually stated in the authoritative source, never invent a defender, counterattack or impact. No slow motion, bullet time, hovering display, prolonged charging, or lingering pause. Output no dialogue, <d>, headings, Markdown or explanation. End with a complete sentence.\n\nEXACT FAILURES TO FIX:\n%s\n\nAUTHORITATIVE SCENE FACTS:\n%s\n\nINCOMPLETE DRAFT TO REPAIR:\n%s%s", shotCountRule, balanceRule, actionTrustIssues(failedDraft), authoritativeFacts, failedDraft, plotLedger)
			repaired, repairErr := chatAction(repairUser)
			if repairErr != nil {
				continue
			}
			candidate := prepareGeneratedAction(repaired, true)
			noteAnchorOnlyDraft(candidate, true)
			failedDraft = candidate
			if actionTrusted(candidate, true) {
				out = candidate
				generationSource = fmt.Sprintf("general_repair_%d", attempt)
				repairedOK = true
				break
			}
		}
		if !repairedOK {
			if anchorOnlyDraft != "" {
				// The combat block below still gives the anchors their own repair rounds.
				out = anchorOnlyDraft
				generationSource = "anchor_unverified_model_draft"
			} else if timed := authoritativeTimedFallback(); timed != "" {
				out = timed
				generationSource = "explicit_scene_timeline_fallback"
			} else {
				out = authoritativeFallback()
				generationSource = "current_scene_fallback"
			}
		}
	}
	out = useSubjectTags(out, refLines)
	if suggestedShotCount > 1 && !actionTrusted(out, true) && sceneMode != h3SceneAction && sceneMode != h3SceneMixed {
		if timed := authoritativeTimedFallback(); timed != "" {
			log.Printf("[h3-timed-scene-warning] scene=%d model_output_rejected=%q using_authoritative_timeline", sc.ID, actionTrustIssues(out))
			out = timed
			generationSource = "explicit_scene_timeline_fallback"
		} else {
			return "", fmt.Errorf("AI视频动作未能按可见阶段拆成%d个内部Shot：%s", suggestedShotCount, actionTrustIssues(out))
		}
	}
	if sceneMode == h3SceneAction || sceneMode == h3SceneMixed {
		combatValid := actionTrusted(out, true)
		if !combatValid {
			repairSource := useSubjectTags(strings.TrimSpace(canonicalSceneContent+"\n"+authoritativeFallback()), refLines)
			failedDraft := out
			failure := actionTrustIssues(failedDraft)
			failures := make([]string, 0, 3)
			repairedOK := false
			for attempt := 1; attempt <= 3; attempt++ {
				repairRequest := combatActionRepairRequestWithIssues(repairSource, failedDraft, sc.Duration, failure, expectedShotCount) + plotLedger
				repaired, repairErr := chatAction(repairRequest)
				if repairErr != nil {
					failures = append(failures, fmt.Sprintf("第%d次调用失败：%v", attempt, repairErr))
					continue
				}
				candidate := useSubjectTags(prepareGeneratedAction(repaired, true), refLines)
				noteAnchorOnlyDraft(candidate, true)
				candidateValid := actionTrusted(candidate, true)
				if candidateValid {
					out = candidate
					generationSource = fmt.Sprintf("combat_skill_repair_%d", attempt)
					repairedOK = true
					break
				}
				failure = actionTrustIssues(candidate)
				log.Printf("[h3-combat-repair] scene=%d attempt=%d issues=%q candidate=%q", sc.ID, attempt, failure, candidate)
				failures = append(failures, fmt.Sprintf("第%d次：%s", attempt, failure))
				failedDraft = candidate
			}
			if !repairedOK {
				// Do not discard three paid model responses behind a validation error.
				// Keep the latest non-empty best-effort action and surface diagnostics in
				// logs; MiniMax H3 itself is tolerant of imperfect prose and structure.
				switch {
				case anchorOnlyDraft != "":
					// Only the anchors are unverified; keep that valid English draft.
					out = anchorOnlyDraft
				case strings.TrimSpace(failedDraft) != "":
					out = failedDraft
				default:
					out = useSubjectTags(authoritativeFallback(), refLines)
				}
				generationSource = "combat_skill_repair_best_effort"
				log.Printf("[h3-combat-repair-warning] scene=%d attempts=3 issues=%q returning_best_effort=%q", sc.ID, strings.Join(failures, "；"), out)
			}
		}
	}
	out = applyAuthoritativeSceneShotTimeline(out, canonicalSceneContent)
	for _, name := range parseSceneCharacters(sc.Characters) {
		if strings.Contains(out, name) {
			return "", fmt.Errorf("角色名%s没有对应的已选人物参考图，无法绑定到Subject", name)
		}
	}
	if !strings.HasPrefix(out, "[Shot 1]") {
		out = "[Shot 1] " + out
	}
	if explicitTimedShotCount == 0 {
		out = applyShotTimeline(out, shots, normalizeSceneDuration(sc.Duration))
	}
	if notes := actionQualityNotes(out); len(notes) > 0 {
		log.Printf("[h3-prompt-quality] scene=%d notes=%q", sc.ID, strings.Join(notes, "；"))
	}
	log.Printf("[h3-prompt] regenerated scene=%d mode=%s source=%s shots=%d chars=%d", sc.ID, sceneMode, generationSource, expectedShotCount, len([]rune(out)))
	trace.setSource(generationSource)
	return out, nil
}

// buildMiniMaxH3Prompt 按 H3 官方六段结构生成视频提示词。
// subject_definitions / summary / retention_analysis / overall_soundscape / non_diegetic_music
// 由系统确定性生成；detailed_description 来自用户编辑或系统生成。
func openingPictureTag(referenceLines []string) string {
	for _, line := range referenceLines {
		if !strings.Contains(line, "开始帧") && !strings.Contains(line, "衔接帧") && !strings.Contains(line, "确认尾帧") {
			continue
		}
		start := strings.Index(line, "<Picture ")
		if start < 0 {
			continue
		}
		if end := strings.Index(line[start:], ">"); end >= 0 {
			return line[start : start+end+1]
		}
	}
	return ""
}

// referenceAssetNames lists bound prop and environment names. The action draft
// keeps them in Chinese so useSubjectTags can bind them to their <Picture N>.
func referenceAssetNames(referenceLines []string) []string {
	var names []string
	for _, line := range referenceLines {
		for _, marker := range []string{"道具「", "场景「"} {
			start := strings.Index(line, marker)
			if start < 0 {
				continue
			}
			start += len(marker)
			if end := strings.Index(line[start:], "」"); end > 0 {
				names = append(names, strings.TrimSpace(line[start:start+end]))
			}
		}
	}
	return names
}

func subjectTagsToNames(text string, referenceLines []string) string {
	for i, line := range referenceLines {
		marker := "角色「"
		start := strings.Index(line, marker)
		if start < 0 {
			continue
		}
		start += len(marker)
		end := strings.Index(line[start:], "」")
		if end < 0 {
			continue
		}
		name := strings.TrimSpace(line[start : start+end])
		if name != "" {
			text = strings.ReplaceAll(text, fmt.Sprintf("<Subject %d>", i+1), name)
		}
	}
	return text
}

func canonicalVideoAction(prompt string, referenceLines []string) string {
	text := subjectTagsToNames(normalizeVideoActionPrompt(prompt), referenceLines)
	text = stripPromptDialogueNarration(text)
	// 剩余 Subject 指向分镜图、场景或道具，并非角色；旧提示词语义已不可靠。
	if strings.Contains(text, "<Subject ") {
		return ""
	}
	return strings.TrimSpace(text)
}

var h3DefinedCharacterNamePattern = regexp.MustCompile(`(?i)the character\s+([^\s.,]+)\s+shown`)

func characterNamesFromReferenceLines(lines ...string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, text := range lines {
		for _, line := range strings.Split(text, "\n") {
			name := ""
			if start := strings.Index(line, "角色「"); start >= 0 {
				start += len("角色「")
				if end := strings.Index(line[start:], "」"); end >= 0 {
					name = strings.TrimSpace(line[start : start+end])
				}
			}
			if name == "" {
				if match := h3DefinedCharacterNamePattern.FindStringSubmatch(line); len(match) == 2 {
					name = strings.TrimSpace(match[1])
				}
			}
			if name != "" && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out
}

func characterSubjectTagByName(name string, referenceLines []string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	for i, line := range referenceLines {
		marker := "角色「"
		start := strings.Index(line, marker)
		if start < 0 {
			continue
		}
		start += len(marker)
		end := strings.Index(line[start:], "」")
		if end >= 0 && strings.TrimSpace(line[start:start+end]) == name {
			return fmt.Sprintf("<Subject %d>", i+1)
		}
		aliasText := line
		for {
			aliasStart := strings.Index(aliasText, "别名「")
			if aliasStart < 0 {
				break
			}
			aliasText = aliasText[aliasStart+len("别名「"):]
			aliasEnd := strings.Index(aliasText, "」")
			if aliasEnd < 0 {
				break
			}
			if strings.TrimSpace(aliasText[:aliasEnd]) == name {
				return fmt.Sprintf("<Subject %d>", i+1)
			}
			aliasText = aliasText[aliasEnd+len("」"):]
		}
	}
	return ""
}

func characterSubjectOrName(name string, referenceLines []string) string {
	name = strings.TrimSpace(name)
	if tag := characterSubjectTagByName(name, referenceLines); tag != "" {
		return tag
	}
	return name
}

func useSubjectTags(text string, referenceLines []string) string {
	type subjectBinding struct {
		name        string
		replacement string
		character   bool
	}
	bindings := []subjectBinding{}
	characterTags := map[string]bool{}
	for i, line := range referenceLines {
		for _, marker := range []string{"角色「", "场景「", "道具「", "角色造型「"} {
			start := strings.Index(line, marker)
			if start < 0 {
				continue
			}
			start += len(marker)
			end := strings.Index(line[start:], "」")
			if end < 0 {
				continue
			}
			name := strings.TrimSpace(line[start : start+end])
			if name != "" {
				picture := fmt.Sprintf("<Picture %d>", i+1)
				replacement := "the reference from " + picture
				character := marker == "角色「" || marker == "角色造型「"
				if character {
					replacement = fmt.Sprintf("<Subject %d>", i+1)
					characterTags[replacement] = true
				} else if marker == "场景「" {
					replacement = "the environment established by " + picture
				} else if marker == "道具「" {
					replacement = "the prop shown in " + picture
				}
				bindings = append(bindings, subjectBinding{name: name, replacement: replacement, character: character})
				if character {
					aliasText := line[start+end+len("」"):]
					for {
						aliasStart := strings.Index(aliasText, "别名「")
						if aliasStart < 0 {
							break
						}
						aliasText = aliasText[aliasStart+len("别名「"):]
						aliasEnd := strings.Index(aliasText, "」")
						if aliasEnd < 0 {
							break
						}
						alias := strings.TrimSpace(aliasText[:aliasEnd])
						if alias != "" {
							bindings = append(bindings, subjectBinding{name: alias, replacement: replacement, character: true})
						}
						aliasText = aliasText[aliasEnd+len("」"):]
					}
				}
			}
			break
		}
	}
	// A project may legitimately contain names where one is a prefix of another.
	// Replace the longest exact name first so 阿月 cannot corrupt 阿月儿 into
	// <Subject 1>儿 before the latter receives its authoritative binding.
	sort.SliceStable(bindings, func(i, j int) bool {
		return len([]rune(bindings[i].name)) > len([]rune(bindings[j].name))
	})
	for _, binding := range bindings {
		text = strings.ReplaceAll(text, binding.replacement+binding.name, binding.replacement)
		text = strings.ReplaceAll(text, binding.name, binding.replacement)
		if binding.character {
			text = strings.ReplaceAll(text, binding.replacement+binding.replacement, binding.replacement)
		}
	}
	if len(characterTags) == 1 {
		soleCharacter := ""
		for tag := range characterTags {
			soleCharacter = tag
		}
		for _, placeholder := range []string{"【场景剧情】", "【Shot导演设计】", "【角色】", "[场景剧情]", "[Shot导演设计]"} {
			text = strings.ReplaceAll(text, placeholder, soleCharacter)
		}
	}
	return text
}

var userH3ShotMarkerPattern = regexp.MustCompile(`(?i)\[Shot\s+([1-9][0-9]*)\](?:\s*AT\s+([0-9]{2}):([0-9]{2})\.([0-9]{2,3})\s*,?)?`)

func normalizeUserH3ShotMarkers(text string) string {
	// Canonicalize only Shot tags, leaving bracketed dialogue text untouched.
	text = regexp.MustCompile(`(?i)\[+\s*Shot\s+([1-9][0-9]*)\s*\]+`).ReplaceAllString(text, "[Shot $1]")
	return userH3ShotMarkerPattern.ReplaceAllStringFunc(text, func(marker string) string {
		match := userH3ShotMarkerPattern.FindStringSubmatch(marker)
		if len(match) != 5 {
			return marker
		}
		n, _ := strconv.Atoi(match[1])
		if n == 1 {
			return "[Shot 1]"
		}
		if match[2] == "" {
			return fmt.Sprintf("[Shot %d]", n)
		}
		fraction := match[4]
		if len(fraction) == 2 {
			fraction += "0"
		}
		return fmt.Sprintf("[Shot %d] At %s:%s.%s,", n, match[2], match[3], fraction)
	})
}

func applyAuthoritativeSceneShotTimeline(prompt, sceneContent string) string {
	if detail := h3PromptSection(prompt, "detailed_description:"); detail != "" {
		updated := applyAuthoritativeSceneShotTimeline(detail, sceneContent)
		return strings.Replace(prompt, detail, updated, 1)
	}
	if integrated := h3IntegratedDescription(prompt); integrated != "" {
		updated := applyAuthoritativeSceneShotTimeline(integrated, sceneContent)
		return strings.Replace(prompt, integrated, updated, 1)
	}
	source := normalizeUserH3ShotMarkers(sceneContent)
	source, _ = normalizeSceneTimedBeats(source, 0)
	markers := map[int]string{}
	for _, match := range h3ShotMarkerPattern.FindAllStringSubmatch(source, -1) {
		if len(match) == 2 {
			n, _ := strconv.Atoi(match[1])
			markers[n] = match[0]
		}
	}
	if len(markers) == 0 {
		return prompt
	}
	return h3ShotMarkerPattern.ReplaceAllStringFunc(prompt, func(marker string) string {
		match := h3ShotMarkerPattern.FindStringSubmatch(marker)
		if len(match) != 2 {
			return marker
		}
		n, _ := strconv.Atoi(match[1])
		if authoritative, ok := markers[n]; ok {
			return authoritative
		}
		return marker
	})
}

func normalizeVideoActionPrompt(prompt string) string {
	text := normalizeUserH3ShotMarkers(strings.TrimSpace(prompt))
	// 历史版本可能把完整六段提示词误存进 video_prompt，并在每次重建时递归嵌套。
	// 最内层（最后一个）detailed_description 才是用户真正的动作正文。
	if i := strings.LastIndex(strings.ToLower(text), "detailed_description:"); i >= 0 {
		text = strings.TrimSpace(text[i+len("detailed_description:"):])
		lower := strings.ToLower(text)
		end := len(text)
		for _, heading := range []string{"overall_soundscape:", "non_diegetic_music:"} {
			if j := strings.Index(lower, heading); j >= 0 && j < end {
				end = j
			}
		}
		text = strings.TrimSpace(text[:end])
	}
	return text
}

var (
	h3DialogueTagPattern           = regexp.MustCompile(`(?is)<d>.*?</d>`)
	h3CarryoverDialoguePattern     = regexp.MustCompile(`(?is)<Subject\s+[0-9]+>\s*\(S[0-9]+\)'s\s+words\s+carry\s+over\s+from\s+the\s+previous\s+shot\s*<scenetrans>.*?</d>[.]?`)
	h3DialogueClausePattern        = regexp.MustCompile(`(?is)(?:<Subject [0-9]+>|[\p{Han}]{1,20})(?:\s*\(S[0-9]+\))?(?:画外音|内心独白|说|说道|问道|答道)[：:]?\s*<d>.*?</d>[。.]?`)
	h3EnglishDialogueClausePattern = regexp.MustCompile(`(?is)(?:<Subject [0-9]+>|[\p{Han}][\p{Han}A-Za-z0-9，,· \t]{0,80})\s*\(S[0-9]+\)\s*(?:says(?:\s+in\s+an\s+off-screen\s+voiceover|\s+on\s+screen|\s+on\s+screen\s+with\s+lip\s+movement\s+synchronized\s+only\s+to\s+this\s+exact\s+text|\s+in\s+a\s+clearly\s+identified\s+off-screen\s+voice)?|delivers\s+an\s+internal\s+monologue|continues\s+speaking\s+in\s+a\s+clearly\s+identified\s+off-screen\s+voice\s+from\s+the\s+previous\s+shot|continues(?:\s+the\s+same\s+utterance)?\s+on\s+screen(?:\s+without\s+a\s+speaker\s+change)?)\s*:\s*<d>.*?</d>(?:\s+while\s+their\s+lips\s+remain\s+completely\s+closed)?[.]?(?:\s+The\s+voice\s+remains\s+exclusively\s+[^;\n]+;\s+no\s+visible\s+listener\s+speaks\s+or\s+lip-syncs[.]?)?(?:\s+No\s+visible\s+listener\s+speaks\s+or\s+lip-syncs[.]?)?(?:\s+(?:<Subject\s+[0-9]+>(?:,\s*)?)+\s+are\s+silent\s+listeners\s+and\s+keep\s+their\s+lips\s+completely\s+closed\s+throughout\s+this\s+shot[.]?)?`)
	h3NarratorClausePattern        = regexp.MustCompile(`(?is)(?:\bThe\s+narrator(?:\s*\(S[0-9]+\))?\s+says|\b(?:A|The)\s+separate\s+unseen\s+third-person\s+narrator[^:]*\s+narrates|\bAudio-only\s+narration\s+track\s*\(S[0-9]+\)\s+(?:uses\s+[^:]*\s+and\s+)?says)\s*(?:in\s+an\s+off-screen\s+voiceover)?\s*:\s*(?:<d>.*?</d>\s*)?(?:while\s+their\s+lips\s+remain\s+completely\s+closed)?[.]?(?:\s+(?:<Subject\s+[0-9]+>[^.]*|No\s+visible\s+character[^.]*|Visible\s+action[^.]*))[.]?`)
	h3BareNarratorPattern          = regexp.MustCompile(`(?is)\bThe\s+narrator(?:\s*\(S[0-9]+\))?\s+says\s+in\s+an\s+off-screen\s+voiceover:\s*(?:while\s+their\s+lips\s+remain\s+completely\s+closed)?[.]?`)
	dialogueNarrationPattern       = regexp.MustCompile(`(?:<Subject [0-9]+>(?:\s*\(S[0-9]+\))?(?:说道|说|问道|答道)[：:]?\s*|[\p{Han}]{1,12}(?:\s*\(S[0-9]+\))?(?:说道|问道|答道|说[：:])\s*)`)
	orphanSpeakerPattern           = regexp.MustCompile(`(?:<Subject [0-9]+>|[\p{Han}]{1,20})\s*\(S[0-9]+\)[。.]?`)
	quotedDialoguePattern          = regexp.MustCompile(`[“\"][^”\"]*[”\"]`)
	repeatedShotMarkerPattern      = regexp.MustCompile(`(?:\[Shot 1\]\s*){2,}`)
	emptyH3ShotLinePattern         = regexp.MustCompile(`(?m)^\s*\[Shot\s+[0-9]+(?:\s*\|[^\]]*)?\]\s*[。.]?\s*$\n?`)
	crossShotContinuityPattern     = regexp.MustCompile(`(?m)(?:<Subject [0-9]+>|[\p{Han}A-Za-z][\p{Han}A-Za-z0-9，,·\s]{0,60})\s*\(S[0-9]+\)(?:的同一句对白|'s same line)[^。\n]*(?:本镜非说话角色保持闭口|every visible non-speaking character keeps their lips completely closed)[。.]?`)
)

func stripPromptDialogueNarration(prompt string) string {
	text := h3CarryoverDialoguePattern.ReplaceAllString(prompt, "")
	text = crossShotContinuityPattern.ReplaceAllString(text, "")
	text = h3DialogueClausePattern.ReplaceAllString(text, "")
	text = h3EnglishDialogueClausePattern.ReplaceAllString(text, "")
	text = h3NarratorClausePattern.ReplaceAllString(text, "")
	text = h3BareNarratorPattern.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, h3NarratorTimelineLead, "")
	text = h3DialogueTagPattern.ReplaceAllString(text, "")
	text = quotedDialoguePattern.ReplaceAllString(text, "")
	text = dialogueNarrationPattern.ReplaceAllString(text, "")
	text = orphanSpeakerPattern.ReplaceAllString(text, "")
	text = emptyH3ShotLinePattern.ReplaceAllString(text, "")
	text = repeatedShotMarkerPattern.ReplaceAllString(text, "[Shot 1] ")
	return strings.TrimSpace(text)
}

var dialogueStageDirectionPattern = regexp.MustCompile(`[（(\[【][^）)\]】]*(?:动作|动作描写|表情|神态|镜头|画面|运镜|抚摸|轻抚|输送|转身|走向|看向|停顿|沉默|环境|音效)[^）)\]】]*[）)\]】]`)

func spokenDialogueText(text string) string {
	text = strings.TrimSpace(dialogueStageDirectionPattern.ReplaceAllString(text, ""))
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	// 纯舞台提示即使没有括号，也不是可发声台词。
	lower := strings.ToLower(text)
	for _, prefix := range []string{"动作描写", "动作：", "动作:", "镜头描写", "镜头：", "镜头:", "画面描写", "旁白说明", "音效：", "音效:"} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	return text
}

func normalizeScriptSpeech(speechType, character string) (string, string) {
	t := strings.ToLower(strings.TrimSpace(speechType))
	character = strings.TrimSpace(character)
	// 兼容旧数据的显式标签，但绝不把空说话人或普通剧情说明猜成旁白。
	if isNarrationSpeaker(character) {
		t = "narration"
	} else if strings.Contains(character, "独白") && (t == "" || t == "dialogue") {
		t = "monologue"
	} else if t == "" && character != "" {
		t = "dialogue"
	}
	switch t {
	case "narration":
		return t, "旁白"
	case "monologue", "dialogue", "offscreen_dialogue":
		if character != "" {
			return t, character
		}
	}
	return "", ""
}

var (
	explicitSceneSpeechPattern        = regexp.MustCompile(`(内心独白|旁白|画外音)\s*[:：]\s*["“‘']?`)
	standardSceneSpeechPattern        = regexp.MustCompile(`【(对白|画外对白|旁白|内心独白)(?:[｜|]([^】]+))?】\s*`)
	quotedThoughtPattern              = regexp.MustCompile(`(?:心想|暗自想道|心中说道|心中想道|默念)\s*[:：]?\s*["“]([^"”]+)["”]`)
	offscreenVoiceSpeechPattern       = regexp.MustCompile(`(?:门外|屋外|画外|身后)?[^。！？!?\r\n]{0,12}?(?:传来|响起)([\p{Han}]{2,4})(?:清脆悦耳|清脆|悦耳|温柔|低沉|沙哑|熟悉|陌生|焦急|急促|平静)*的声音(?:说道|说|喊道|叫道)\s*[:：]?\s*["“]([^"”]+)["”]`)
	leadingQuoteSpeechPattern         = regexp.MustCompile(`["“]([^"”]{1,200})["”][^。！？!?\r\n]{0,50}?(?:传来|响起)?[^。！？!?\r\n]{0,20}?(?:男子|男人|大汉|女子|女人|少女|女童|男童|老人|老者)?(?:厉喝|怒喝|大喝|喝道|喊道|叫道|说道|说)`)
	pronounQuotedSpeechPattern        = regexp.MustCompile(`([他她])[^。！？!?\r\n]{0,50}?(?:厉喝|怒喝|大喝|喝道|喝喊|喊道|叫道|高喊|说道|说|问道|答道|开口(?:道)?)\s*(?:，[^。！？!?\r\n]{0,30})?\s*[:：]\s*["“]([^"”]+)["”]`)
	sceneBracketTimelinePrefixPattern = regexp.MustCompile(`^\s*【\s*\d+(?:\.\d+)?\s*[—–-]\s*\d+(?:\.\d+)?\s*秒\s*】\s*`)
)

func sceneCharacterNameList(characters string) []string {
	parts := strings.FieldsFunc(characters, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func sceneSpeechCharacterNames(sc *models.Scene) []string {
	return sceneCharacterNameList(strings.Join([]string{sc.Characters, sc.VisibleCharacters, sc.VoiceCharacters}, ","))
}

func trailingQuotedSpeechSpeaker(content string, match []int, names []string) string {
	if len(match) < 4 || !leadingQuoteSpeechPattern.MatchString(content[match[0]:]) {
		return ""
	}
	// Only the attribution attached to this quote can identify its speaker.
	// Later action sentences may name the listener or the fleeing character.
	window := content[match[3]:match[1]]
	matched := ""
	for _, name := range names {
		if !strings.Contains(window, name) {
			continue
		}
		if matched != "" && matched != name {
			return ""
		}
		matched = name
	}
	return matched
}

var sceneTimelinePrefixPattern = regexp.MustCompile(`^\s*\d+(?:\.\d+)?\s*[—–-]\s*\d+(?:\.\d+)?\s*秒\s*[｜|]\s*`)

func precedingPronounSpeaker(content string, pronounPos int, names []string) string {
	// Walk back through a short run of prose. Storyboard timelines often put camera-only
	// sentences and pronoun-led actions between the named subject and their quoted line.
	segments := strings.FieldsFunc(content[:pronounPos], func(r rune) bool {
		return strings.ContainsRune("。！？!?；;\r\n", r)
	})
	for checked := 0; len(segments) > 0 && checked < 16; checked++ {
		segment := strings.TrimSpace(segments[len(segments)-1])
		segments = segments[:len(segments)-1]
		segment = sceneTimelinePrefixPattern.ReplaceAllString(segment, "")
		segment = strings.TrimLeft(segment, `"”'’ `)
		if segment == "" {
			continue
		}

		// Require a named antecedent to be the grammatical subject. Choose the
		// longest name at the beginning so overlapping names remain deterministic.
		// Other character names later in the clause are commonly objects (for
		// example “虬髯大汉停到马脸男子身旁”) and must not invalidate “他”.
		speaker := ""
		for _, name := range names {
			if strings.HasPrefix(segment, name) && len([]rune(name)) > len([]rune(speaker)) {
				speaker = name
			}
		}
		if speaker == "" {
			continue
		}
		remainder := strings.TrimSpace(strings.TrimPrefix(segment, speaker))
		for _, name := range names {
			if name == speaker {
				continue
			}
			for _, conjunction := range []string{"和", "与", "及", "跟", "、"} {
				if strings.HasPrefix(remainder, conjunction+name) {
					return "" // genuine coordinated/ambiguous subject
				}
			}
		}
		return speaker
	}
	return ""
}

func explicitlyQuotedCharacterSpeech(content string, names []string) []models.Dialogue {
	// Share source-span recognition with the coverage ledger. Repair only the
	// local delimiter for attribution matching, never the persisted source/text.
	_, quoteSpans := extractQuotedDialogueSpans(content)
	local := []byte(content)
	for _, span := range quoteSpans {
		if span.end >= len("“") && strings.HasSuffix(content[span.start:span.end], "“") {
			copy(local[span.end-len("“"):span.end], "”")
		}
	}
	content = string(local)
	type foundSpeech struct {
		pos      int
		dialogue models.Dialogue
	}
	found := make([]foundSpeech, 0)
	for _, name := range names {
		// 接受“林采薇说道：\"...\"”“传来林采薇的声音说道：\"...\"”等明确发声写法。
		// 必须同时具备已知角色名、明确说话动词和引号原文，避免把剧情说明猜成对白。
		pattern := regexp.MustCompile(regexp.QuoteMeta(name) + `[^。！？!?\r\n]{0,160}?(?:厉喝|怒喝|大喝|喝道|喝喊|喊道|叫道|高喊|刚喊完|喊完|刚说完|说完|说道|回答道?|回应道?|念过一声|念道|念诵|传音|低声道|轻声道|小声道|说|问道|答道|开口(?:道)?)(?:\s*[:：]\s*["“]?|\s*["“])([^"”]+)["”]`)
		for _, match := range pattern.FindAllStringSubmatchIndex(content, -1) {
			clauseStart := 0
			if boundary := strings.LastIndexAny(content[:match[0]], "。！？!?；;\r\n"); boundary >= 0 {
				_, size := utf8.DecodeRuneInString(content[boundary:])
				clauseStart = boundary + size
			}
			beforeName := strings.Trim(strings.TrimSpace(content[clauseStart:match[0]]), `"“”'‘’`)
			beforeName = h3BareShotPattern.ReplaceAllString(beforeName, "")
			beforeName = sceneBracketTimelinePrefixPattern.ReplaceAllString(beforeName, "")
			beforeName = sceneTimelinePrefixPattern.ReplaceAllString(beforeName, "")
			continuityLead := strings.Trim(strings.TrimSpace(beforeName), "，,：:")
			lead := content[match[0]+len(name) : match[2]]
			// A repeated name in the lead makes it an explicit new subject, as in
			// “甲看向乙，乙说道”. Otherwise require the candidate at clause start.
			if beforeName != "" && continuityLead != "承接上一镜" && !strings.Contains(beforeName, "传来") && !strings.Contains(beforeName, "响起") && !strings.Contains(lead, name) {
				continue // the name is an object or other non-subject mention
			}
			shadowed := false
			nearestOtherAt, nearestOtherEnd := -1, -1
			for _, other := range names {
				if other != name {
					if at := strings.LastIndex(lead, other); at > nearestOtherAt {
						nearestOtherAt, nearestOtherEnd = at, at+len(other)
					}
				}
			}
			if nearestOtherAt >= 0 {
				// Only the nearest character before the verb can replace the subject.
				// 朝/向/对 introduce a recipient or gaze target, not a speaker.
				prefix := strings.TrimSpace(lead[:nearestOtherAt])
				shadowed = !strings.HasSuffix(prefix, "朝") && !strings.HasSuffix(prefix, "向") && !strings.HasSuffix(prefix, "对")
				// A target's body part is not a new speaking subject, e.g.
				// “甲的手悬在乙颈侧前，低声道…”. Both spatial preposition
				// and body-part complement are required for this exception.
				otherTail := lead[nearestOtherEnd:]
				if strings.HasSuffix(prefix, "在") && regexp.MustCompile(`^(?:的)?(?:颈侧|颈前|脖颈|喉前|胸前|肩头|肩侧|身前|面前|耳边|头顶)`).MatchString(otherTail) {
					shadowed = false
				}
			}
			if shadowed {
				continue // a nearer known character owns the speaking verb
			}
			text := strings.TrimSpace(content[match[2]:match[3]])
			if text != "" {
				speechType := "dialogue"
				contextRunes := []rune(content[:match[0]])
				if len(contextRunes) > 20 {
					contextRunes = contextRunes[len(contextRunes)-20:]
				}
				attribution := string(contextRunes) + lead
				if strings.Contains(attribution, "传来") || strings.Contains(attribution, "响起") || strings.Contains(attribution, "门外") || strings.Contains(attribution, "屋外") || strings.Contains(attribution, "画外") || strings.Contains(attribution, "身后") || strings.Contains(attribution, "后方") || strings.Contains(attribution, "远处") || strings.Contains(lead, "传音") {
					speechType = "offscreen_dialogue"
				}
				found = append(found, foundSpeech{pos: match[0], dialogue: models.Dialogue{Character: name, SpeechType: speechType, Text: text}})
			}
		}
	}
	for _, match := range pronounQuotedSpeechPattern.FindAllStringSubmatchIndex(content, -1) {
		speaker := precedingPronounSpeaker(content, match[0], names)
		text := strings.TrimSpace(content[match[4]:match[5]])
		if speaker != "" && text != "" {
			// Spatial phrasing such as “隔着灌木” does not make a visible actor off-screen.
			found = append(found, foundSpeech{pos: match[0], dialogue: models.Dialogue{Character: speaker, SpeechType: "dialogue", Text: text}})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	out := make([]models.Dialogue, 0, len(found))
	for _, item := range found {
		duplicate := false
		for _, existing := range out {
			if existing.Character == item.dialogue.Character && existing.Text == item.dialogue.Text {
				duplicate = true
				break
			}
		}
		if !duplicate {
			item.dialogue.Order = len(out) + 1
			out = append(out, item.dialogue)
		}
	}
	return out
}

// explicitSceneSpeech extracts only explicitly labelled narration/monologue text.
// It never promotes ordinary thoughts, mood or action prose into spoken content.
func labelledSpeechText(content string, start, end int) string {
	segment := content[start:end]
	if quoteEnd := strings.IndexAny(segment, `"”'’“`); quoteEnd >= 0 {
		segment = segment[:quoteEnd]
	} else if lineEnd := strings.IndexAny(segment, "\r\n"); lineEnd >= 0 {
		segment = segment[:lineEnd]
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(segment), "，,；;"))
}

func explicitSceneSpeech(sc *models.Scene) []models.Dialogue {
	content := strings.TrimSpace(sc.Content)
	if content == "" {
		return nil
	}
	names := sceneSpeechCharacterNames(sc)
	out := make([]models.Dialogue, 0)
	// 原文明确写出“门外传来某人的声音说道”时，直接提取画外说话人。
	// 该句式本身已同时提供姓名、发声动作和引号原文，不依赖Scene角色字段。
	for _, match := range offscreenVoiceSpeechPattern.FindAllStringSubmatchIndex(content, -1) {
		speaker := strings.TrimSpace(content[match[2]:match[3]])
		text := strings.TrimSpace(content[match[4]:match[5]])
		if speaker != "" && text != "" {
			matchedText := content[match[0]:match[1]]
			voiceDescription := "门外的" + speaker
			if strings.Contains(matchedText, "清脆悦耳") {
				voiceDescription += "，声音清脆悦耳"
			} else if strings.Contains(matchedText, "清脆") {
				voiceDescription += "，声音清脆"
			}
			out = append(out, models.Dialogue{Character: speaker, SpeechType: "offscreen_dialogue", H3VoiceDescription: voiceDescription, Text: text, Order: len(out) + 1})
			known := false
			for _, name := range names {
				if name == speaker {
					known = true
					break
				}
			}
			if !known {
				names = append(names, speaker)
			}
		}
	}
	// 小说常把引号对白写在前面，再于后文注明“远处男子厉喝”。当本场恰好
	// 只有一个结构化画外发声角色时，该角色是确定归属，不需要模型猜测。
	voiceNames := sceneCharacterNameList(sc.VoiceCharacters)
	for _, match := range leadingQuoteSpeechPattern.FindAllStringSubmatchIndex(content, -1) {
		text := strings.TrimSpace(content[match[2]:match[3]])
		if text == "" {
			continue
		}
		speaker := ""
		if len(voiceNames) == 1 {
			speaker = voiceNames[0]
		} else {
			// 若VoiceCharacters尚未结构化，但后续动作紧接着明确点名唯一角色，
			// 仍按原文事实绑定；多个候选时保持拒绝，不做猜测。
			speaker = trailingQuotedSpeechSpeaker(content, match, names)
		}
		matchedAttribution := content[match[0]:match[1]]
		offscreen := strings.Contains(matchedAttribution, "传来") || strings.Contains(matchedAttribution, "响起") || strings.Contains(matchedAttribution, "门外") || strings.Contains(matchedAttribution, "屋外") || strings.Contains(matchedAttribution, "画外") || strings.Contains(matchedAttribution, "身后") || strings.Contains(matchedAttribution, "后方") || strings.Contains(matchedAttribution, "远处")
		voiceDescription := ""
		if offscreen && speaker == "" {
			switch {
			case strings.Contains(matchedAttribution, "男子"), strings.Contains(matchedAttribution, "男人"), strings.Contains(matchedAttribution, "大汉"):
				speaker, voiceDescription = "画外男声", "后方远处的未具名男子声音"
			case strings.Contains(matchedAttribution, "女子"), strings.Contains(matchedAttribution, "女人"), strings.Contains(matchedAttribution, "少女"):
				speaker, voiceDescription = "画外女声", "画外的未具名女子声音"
			}
		}
		if speaker == "" {
			continue
		}
		speechType := "dialogue"
		if offscreen {
			speechType = "offscreen_dialogue"
		}
		duplicate := false
		for _, existing := range out {
			if (existing.SpeechType == "dialogue" || existing.SpeechType == "offscreen_dialogue") && existing.Character == speaker && strings.TrimSpace(existing.Text) == text {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, models.Dialogue{Character: speaker, SpeechType: speechType, H3VoiceDescription: voiceDescription, Text: text, Order: len(out) + 1})
		}
	}

	// Preferred authoring format: 【对白｜角色】、【旁白】、【内心独白｜角色】.
	standard := standardSceneSpeechPattern.FindAllStringSubmatchIndex(content, -1)
	for i, match := range standard {
		kind := content[match[2]:match[3]]
		character := ""
		if match[4] >= 0 {
			character = strings.TrimSpace(content[match[4]:match[5]])
		}
		end := len(content)
		if i+1 < len(standard) {
			end = standard[i+1][0]
		}
		text := labelledSpeechText(content, match[1], end)
		if text == "" {
			continue
		}
		d := models.Dialogue{Character: character, Text: text, Order: len(out) + 1}
		switch kind {
		case "旁白":
			d.Character, d.SpeechType = "旁白", "narration"
		case "内心独白":
			d.SpeechType = "monologue"
		case "画外对白":
			d.SpeechType = "offscreen_dialogue"
		case "对白":
			d.SpeechType = "dialogue"
		}
		if d.SpeechType != "narration" && d.Character == "" && len(names) == 1 {
			d.Character = names[0]
		}
		if d.SpeechType == "narration" || d.Character != "" {
			out = append(out, d)
		}
	}

	// Backward-compatible explicit labels, used only for portions not represented above.
	matches := explicitSceneSpeechPattern.FindAllStringSubmatchIndex(content, -1)
	for i, match := range matches {
		label := content[match[2]:match[3]]
		start := match[1]
		end := len(content)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		text := labelledSpeechText(content, start, end)
		if text == "" {
			continue
		}
		d := models.Dialogue{Text: text, Order: len(out) + 1}
		if label == "旁白" || label == "画外音" {
			d.Character, d.SpeechType = "旁白", "narration"
		} else {
			prefix := content[:match[0]]
			bestPos, speaker := -1, ""
			for _, name := range names {
				if pos := strings.LastIndex(prefix, name); pos > bestPos {
					bestPos, speaker = pos, name
				}
			}
			if speaker == "" && len(names) == 1 {
				speaker = names[0]
			}
			if speaker == "" {
				continue
			}
			d.Character, d.SpeechType = speaker, "monologue"
		}
		out = append(out, d)
	}

	// Conservative natural-language dialogue fallback. It requires a known character,
	// an explicit speaking verb and quoted source text; voice-only characters are included.
	for _, extracted := range explicitlyQuotedCharacterSpeech(content, names) {
		duplicate := false
		for _, existing := range out {
			if (existing.SpeechType == "dialogue" || existing.SpeechType == "offscreen_dialogue") && existing.Character == extracted.Character && strings.TrimSpace(existing.Text) == strings.TrimSpace(extracted.Text) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			extracted.Order = len(out) + 1
			out = append(out, extracted)
		}
	}

	// Conservative natural-language thought fallback. A quoted thought and an unambiguous
	// character are both required; unquoted mood/psychology prose is ignored.
	for _, match := range quotedThoughtPattern.FindAllStringSubmatchIndex(content, -1) {
		text := strings.TrimSpace(content[match[2]:match[3]])
		if text == "" {
			continue
		}
		prefix := content[:match[0]]
		bestPos, speaker := -1, ""
		for _, name := range names {
			if pos := strings.LastIndex(prefix, name); pos > bestPos {
				bestPos, speaker = pos, name
			}
		}
		if speaker == "" && len(names) == 1 {
			speaker = names[0]
		}
		if speaker == "" {
			continue
		}
		duplicate := false
		for _, existing := range out {
			if existing.SpeechType == "monologue" && existing.Character == speaker && strings.TrimSpace(existing.Text) == text {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, models.Dialogue{Character: speaker, SpeechType: "monologue", Text: text, Order: len(out) + 1})
		}
	}
	return out
}

func mergeExplicitSceneSpeech(sc *models.Scene, dubs []models.Dialogue) []models.Dialogue {
	out := append([]models.Dialogue(nil), dubs...)
	consumed := map[int]bool{}
	for _, extracted := range explicitSceneSpeech(sc) {
		matched := false
		for i := range out {
			if consumed[i] {
				continue
			}
			existingType, existingCharacter := normalizeScriptSpeech(out[i].SpeechType, out[i].Character)
			if strings.TrimSpace(out[i].Text) != strings.TrimSpace(extracted.Text) {
				continue
			}
			if existingType == "narration" || existingType == "monologue" {
				if existingType == extracted.SpeechType && existingCharacter == extracted.Character {
					consumed[i], matched = true, true
					break
				}
				continue
			}
			consumed[i], matched = true, true
			// Explicitly reviewed attribution is authoritative. Legacy rows retain the
			// historical behavior: source extraction may repair speaker/type mistakes.
			if out[i].Source != "ai_reviewed" && out[i].Source != "user_excluded" {
				out[i].Character = extracted.Character
				out[i].SpeechType = extracted.SpeechType
				if extracted.H3VoiceDescription != "" {
					out[i].H3VoiceDescription = extracted.H3VoiceDescription
				}
			} else {
				_ = existingCharacter
				_ = existingType
			}
			break
		}
		if !matched {
			extracted.Order = len(out) + 1
			consumed[len(out)] = true
			out = append(out, extracted)
		}
	}
	return out
}

func sameCharacterNameVariant(a, b string) bool {
	normalize := func(v string) string { return strings.ReplaceAll(strings.TrimSpace(v), "薇", "微") }
	return normalize(a) != "" && normalize(a) == normalize(b)
}

func projectNarratorVoiceDescription(p models.Project) string {
	custom := strings.TrimSpace(p.NarratorVoiceDescription)
	switch strings.ToLower(strings.TrimSpace(p.NarratorVoiceGender)) {
	case "male":
		if custom != "" {
			return "the same consistent male narrator voice across the entire project, with " + custom
		}
		return "the same consistent mature male narrator voice across the entire project, calm, clear, steady, and unhurried"
	case "female":
		if custom != "" {
			return "the same consistent female narrator voice across the entire project, with " + custom
		}
		return "the same consistent mature female narrator voice across the entire project, calm, clear, steady, and unhurried"
	case "custom":
		if custom != "" {
			return "the same consistent narrator voice across the entire project, with " + custom
		}
	}
	return ""
}

func mergeExtractedCharacterSpeech(dubs []models.Dialogue, extracted []models.Dialogue) []models.Dialogue {
	out := append([]models.Dialogue(nil), dubs...)
	for _, speech := range extracted {
		matched := false
		for i := range out {
			if canonicalDialogueText(out[i].Text) != canonicalDialogueText(speech.Text) {
				continue
			}
			existingType, _ := normalizeScriptSpeech(out[i].SpeechType, out[i].Character)
			if existingType == "narration" || existingType == "monologue" {
				continue
			}
			if out[i].Source != "ai_reviewed" && out[i].Source != "user_excluded" {
				out[i].Character = speech.Character
				out[i].SpeechType = speech.SpeechType
			}
			matched = true
			break
		}
		if !matched {
			speech.Order = len(out) + 1
			out = append(out, speech)
		}
	}
	return out
}

// editedSceneDialogues rebuilds speech authority from the current story text. DB rows
// contribute metadata only while an exact current occurrence still exists; media on an
// old row is deliberately not authority for removed story text.
func editedSceneDialogues(sc *models.Scene, rows []models.Dialogue) []models.Dialogue {
	quoted, spans := extractQuotedDialogueSpans(sc.Content)
	excluded := map[int]bool{}
	if saved, current := currentSavedDialogueAnalysis(sc); current {
		for _, item := range saved.Items {
			if item.Excluded && item.Index >= 0 && item.Index < len(quoted) && quoted[item.Index].Text == item.Text {
				excluded[item.Index] = true
			}
		}
	}
	explicit := explicitSceneSpeech(sc)
	explicitByText := map[string][]models.Dialogue{}
	for _, d := range explicit {
		key := canonicalDialogueText(d.Text)
		explicitByText[key] = append(explicitByText[key], d)
	}
	usedExplicit := map[string]int{}
	quotedCount := map[string]int{}
	for _, item := range quoted {
		quotedCount[canonicalDialogueText(item.Text)]++
	}
	candidates := make([]models.Dialogue, 0, len(quoted)+len(explicit))
	for i, item := range quoted {
		if excluded[i] || !sourceQuoteIsSpeech(sc.Content, []int{spans[i].start, spans[i].end, spans[i].start, spans[i].end}) {
			continue
		}
		key := canonicalDialogueText(item.Text)
		at := usedExplicit[key]
		if list := explicitByText[key]; at < len(list) {
			// Some legacy natural-language recognizers report the same quoted span
			// more than once. Prefer the final, most specific attribution while the
			// source occurrence itself remains singular.
			pick := len(list) - quotedCount[key] + at
			if pick < 0 {
				pick = at
			}
			d := list[pick]
			d.Text = item.Text
			candidates = append(candidates, d)
			usedExplicit[key]++
		} else {
			candidates = append(candidates, models.Dialogue{Text: item.Text, Character: "待确认", SpeechType: "offscreen_dialogue", Source: "source_extract", Status: "pending", Speed: 1, Volume: 1})
		}
	}
	// Explicit standard labels need not use quotation marks.
	for key, list := range explicitByText {
		if quotedCount[key] != 0 {
			continue
		}
		candidates = append(candidates, list...)
	}
	usedRows := make([]bool, len(rows))
	out := make([]models.Dialogue, 0, len(candidates))
	_, analysisCurrent := currentSavedDialogueAnalysis(sc)
	for _, candidate := range candidates {
		found := -1
		for i := range rows {
			if !usedRows[i] && canonicalDialogueText(rows[i].Text) == canonicalDialogueText(candidate.Text) {
				found = i
				break
			}
		}
		if found >= 0 {
			d := rows[found]
			usedRows[found] = true
			// A stale review cannot lock an old speaker over newly explicit current text.
			if d.Source == "ai_reviewed" && !analysisCurrent {
				d.Source = "source_extract"
			}
			if d.Source != "ai_reviewed" && candidate.Character != "待确认" {
				// Explicitly changed attribution wins; an unchanged manual speaker
				// retains the reviewed voice presentation rather than becoming on-screen.
				if d.Character != candidate.Character || d.Source != "user" {
					d.Character, d.SpeechType = candidate.Character, candidate.SpeechType
				}
			}
			out = append(out, d)
		} else {
			candidate.SceneID, candidate.ProjectID = sc.ID, sc.ProjectID
			out = append(out, candidate)
		}
	}
	for i := range out {
		out[i].Order = i + 1
	}
	return out
}

func (s *ProjectService) sceneVideoDialogues(sc *models.Scene) []models.Dialogue {
	var dubs []models.Dialogue
	s.db.Where("scene_id = ?", sc.ID).Order("`order`").Find(&dubs)
	if sc.StoryContentEdited {
		dubs = editedSceneDialogues(sc, dubs)
	} else {
		dubs = mergeSavedReviewedSceneDialogue(sc, dubs)
		dubs = mergeExplicitSceneSpeech(sc, dubs)
	}
	var project models.Project
	s.db.First(&project, sc.ProjectID)
	projectNarratorVoice := projectNarratorVoiceDescription(project)
	var characters []models.Character
	s.db.Where("project_id = ?", sc.ProjectID).Find(&characters)
	projectNames := make([]string, 0, len(characters)*2)
	canonicalByName := make(map[string]string, len(characters)*2)
	for _, character := range characters {
		canonical := strings.TrimSpace(character.Name)
		if canonical == "" {
			continue
		}
		projectNames = append(projectNames, canonical)
		canonicalByName[canonical] = canonical
		for _, alias := range s.confirmedCharacterAliases(sc.ProjectID, canonical) {
			projectNames = append(projectNames, alias)
			canonicalByName[alias] = canonical
		}
	}
	projectSpeech := explicitlyQuotedCharacterSpeech(sc.Content, projectNames)
	for i := range projectSpeech {
		if canonical := canonicalByName[projectSpeech[i].Character]; canonical != "" {
			projectSpeech[i].Character = canonical
		}
	}
	if !sc.StoryContentEdited {
		dubs = mergeExtractedCharacterSpeech(dubs, projectSpeech)
	}
	for i := range dubs {
		if (dubs[i].SpeechType == "narration" || isNarrationSpeaker(dubs[i].Character)) && projectNarratorVoice != "" {
			dubs[i].H3VoiceDescription = projectNarratorVoice
		}
	}
	for i := range dubs {
		if dubs[i].H3VoiceDescription == "" {
			continue
		}
		for _, ch := range characters {
			if !sameCharacterNameVariant(ch.Name, dubs[i].Character) {
				continue
			}
			profile := ch.Role + " " + ch.Appearance + " " + ch.Trait
			if strings.Contains(profile, "女") || strings.Contains(profile, "少女") {
				dubs[i].H3VoiceDescription = strings.Replace(dubs[i].H3VoiceDescription, "门外的"+dubs[i].Character, "门外的年轻女性"+dubs[i].Character, 1)
				if strings.Contains(dubs[i].H3VoiceDescription, "声音清脆悦耳") {
					dubs[i].H3VoiceDescription = strings.Replace(dubs[i].H3VoiceDescription, "声音清脆悦耳", "使用清脆悦耳的女声", 1)
				} else {
					dubs[i].H3VoiceDescription = strings.Replace(dubs[i].H3VoiceDescription, "声音清脆", "使用清脆的女声", 1)
				}
			}
			break
		}
	}
	active := dubs[:0]
	for _, d := range dubs {
		if d.Source != "user_excluded" {
			active = append(active, d)
		}
	}
	return withSceneDialogueTiming(sc, active)
}

func authoritativeSceneDialogues(dubs []models.Dialogue) []models.Dialogue {
	valid := make([]models.Dialogue, 0, len(dubs))
	for _, d := range dubs {
		if d.Source == "user_excluded" {
			continue
		}
		d.SpeechType, d.Character = normalizeScriptSpeech(d.SpeechType, d.Character)
		if d.SpeechType == "" || spokenDialogueText(d.Text) == "" {
			continue
		}
		d.Text = canonicalDialogueText(d.Text)
		valid = append(valid, d)
	}
	return valid
}

func validSceneDialogues(dubs []models.Dialogue) []models.Dialogue {
	valid := make([]models.Dialogue, 0, len(dubs))
	for _, d := range dubs {
		if d.Source == "user_excluded" {
			continue
		}
		d.SpeechType, d.Character = normalizeScriptSpeech(d.SpeechType, d.Character)
		if d.SpeechType == "" {
			continue
		}
		d.Text = spokenDialogueText(d.Text)
		if d.Text != "" {
			valid = append(valid, d)
		}
	}
	return valid
}

func stripH3DialogueTags(prompt string) string {
	return strings.TrimSpace(h3DialogueTagPattern.ReplaceAllString(prompt, ""))
}

var speechPerformanceNarrationPatterns = []struct {
	pattern *regexp.Regexp
	replace string
}{
	// H3 may vocalise prose outside <d> when it still contains speech semantics. Convert
	// every performance direction to directly observable facial/mouth state only.
	{regexp.MustCompile(`语气(?:加重|放缓|急促|稍快|稍慢)?(?:地)?(?:陈述|说明|强调|说出)?[^，。；]*`), "眉心与目光的紧张感增强"},
	{regexp.MustCompile(`语速(?:稍快|稍慢|加快|放缓)[^，。；]*`), "唇部自然开合"},
	{regexp.MustCompile(`(?:说完|讲完|问完|回答完|话音落下|对白结束)(?:后)?(?:短暂)?(?:停顿|暂停)`), "唇部停止开合并闭合，维持一瞬静止"},
	{regexp.MustCompile(`(?:开口)?(?:说出|说完|陈述|说明|强调|询问|回答)(?:姐姐)?(?:十年[^，。；]*)?(?:时间期限|威胁内容|结论|问题|功力顶峰|无用功|威胁|时间压力|紧迫性|担忧)?`), "唇部自然开合"},
	{regexp.MustCompile(`(?:继续)?(?:回答|陈述|说明|强调|说|讲|问)[^，。；]*`), "唇部自然开合"},
	{regexp.MustCompile(`出(?:威胁内容|时间期限|结论|问题)`), "目光保持凝重"},
}

func visualiseSpeechPerformanceNarration(text string, hasDialogue bool) string {
	// Protect this visual relation from the broad legacy "说/讲/问" cleanup rules.
	const offscreenSpeakerToken = "__H3_OFFSCREEN_SPEAKER__"
	text = strings.ReplaceAll(text, "画外的说话者", offscreenSpeakerToken)
	for _, rule := range speechPerformanceNarrationPatterns {
		text = rule.pattern.ReplaceAllString(text, rule.replace)
	}
	text = strings.ReplaceAll(text, offscreenSpeakerToken, "画外的说话者")
	if !hasDialogue {
		text = strings.ReplaceAll(text, "唇部自然开合", "唇部保持闭合")
	}
	for _, duplicate := range []string{
		"唇部自然开合，唇部自然开合",
		"唇部停止开合并闭合，维持一瞬静止，唇部自然开合",
	} {
		for strings.Contains(text, duplicate) {
			replacement := "唇部自然开合"
			if strings.HasPrefix(duplicate, "唇部停止") {
				replacement = "唇部停止开合并闭合，维持一瞬静止"
			}
			text = strings.ReplaceAll(text, duplicate, replacement)
		}
	}
	for _, malformed := range []string{"。；", "；。", "；；", "。。"} {
		for strings.Contains(text, malformed) {
			replacement := "；"
			if malformed == "。。" {
				replacement = "。"
			}
			text = strings.ReplaceAll(text, malformed, replacement)
		}
	}
	return strings.TrimSpace(strings.Trim(text, "；， "))
}

var (
	h3ShotMarkerPattern = regexp.MustCompile(`\[Shot\s+([0-9]+)(?:\s*\|[^\]]*)?\](?:\s+At\s+[0-9]{2}:[0-9]{2}\.[0-9]{3},)?`)
	h3ShotOnePattern    = regexp.MustCompile(`\[Shot\s+1(?:\s*\||\])`)
)

var abstractShotClausePatterns = []*regexp.Regexp{
	regexp.MustCompile(`[^，。；]*(?:虽在|虽然)[^，。；]*[，,](?:但|然而)[^，。；]*`),
	regexp.MustCompile(`(?:气氛|氛围)(?:中|里)?[^，。；]*`),
	regexp.MustCompile(`(?:表现|体现|传达|暗示|象征|烘托|营造)[^，。；]*`),
	regexp.MustCompile(`(?:剧情|关系|威胁|危机|命运|情节)[^，。；]*(?:背景|意义|核心|主题|情境)[^，。；]*`),
	regexp.MustCompile(`(?:温馨|紧张|诗意|感人|浪漫)(?:结尾|收束|氛围|气氛)`),
}

var (
	h3LipPlaceholderPattern     = regexp.MustCompile(`(?:At\s+MM:SS\.mmm\s*)?(?:开始|继续|随后继续)?口型(?:配合|同步|开合)?(?:，|,|并|随后)*[^；。]*[；。]?`)
	h3TransitionMetadataPattern = regexp.MustCompile(`(?:转场|transition)[^；。]*(?:dissolve|叠化|cut|fade|wipe)[^；。]*[；。]?`)
	h3DuplicateFramingPattern   = regexp.MustCompile(`从(?:面部|肩部)?特写(?:过渡至|回到)中近景[，,、；;\s]*从(?:面部|肩部)?特写(?:过渡至|回到)中近景`)
	h3VisualDraftResiduePattern = regexp.MustCompile(`(?i)MM:SS\.mmm|\b(?:dialogue|voice)\s+continues?\s+off-screen\b|\bshot\s+(?:dissolves?|fades?|wipes?)\b|\b(?:she|he|they)\s+says\s+(?:hand|gaze|eyes|body)\b`)
)

// resolveH3VisualConflicts removes only template residue and lip-sync contradictions.
// Expression, gesture and camera wording belong to the director and stay verbatim.
func resolveH3VisualConflicts(value string) string {
	value = h3LipPlaceholderPattern.ReplaceAllString(value, "")
	value = h3TransitionMetadataPattern.ReplaceAllString(value, "")
	value = h3DuplicateFramingPattern.ReplaceAllString(value, "从面部特写过渡至肩部以上中近景")
	value = strings.ReplaceAll(value, "画外的唇部自然开合", "画外的说话者")
	value = regexp.MustCompile(`(?i)listens?\s+to\s+(?:her|his|their)\s+(sister|brother|mother|father|companion)'s\s+continued\s+narration\s+off-screen`).ReplaceAllString(value, "listens toward the off-screen $1")
	value = strings.ReplaceAll(strings.ReplaceAll(value, "【<Subject ", "<Subject "), ">】", ">")
	return strings.TrimSpace(value)
}

func conciseVisibleShotField(value string) string {
	value = resolveH3VisualConflicts(strings.TrimSpace(value))
	for _, pattern := range abstractShotClausePatterns {
		value = pattern.ReplaceAllString(value, "")
	}
	clauses := strings.FieldsFunc(value, func(r rune) bool { return r == '；' || r == ';' || r == '。' })
	seen := map[string]bool{}
	out := make([]string, 0, len(clauses))
	for _, clause := range clauses {
		clause = strings.Trim(strings.TrimSpace(clause), "，,；;。 ")
		if clause == "" {
			continue
		}
		key := strings.ReplaceAll(strings.ReplaceAll(clause, "，", ""), ",", "")
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, clause)
	}
	return strings.Join(out, "，")
}

func englishH3ShotField(value string) string {
	value = strings.TrimSpace(value)
	replacements := []struct{ old, new string }{
		{"双人中景固定", "the camera holds a static two-shot at medium distance"}, {"双人中景", "medium two-shot"}, {"中近景", "medium close-up"}, {"大远景", "extreme long shot"}, {"全景", "wide shot"}, {"中景", "medium shot"}, {"近景", "close-up"}, {"特写", "extreme close-up"},
		{"平视", "eye-level"}, {"俯拍", "high-angle"}, {"仰拍", "low-angle"},
		{"缓慢推进", "the camera pushes in with small amplitude at slow speed"}, {"轻微推进", "the camera pushes in with small amplitude"}, {"镜头固定不动", "the camera holds a static shot"}, {"固定镜头", "the camera holds a static shot"},
		{"缓慢后拉", "the camera pulls out with small amplitude at slow speed"}, {"缓慢跟随", "the camera tracks the subject at slow speed"}, {"轻微环绕", "the camera moves in a shallow arc around the subject"},
		{"夕阳余晖", "warm sunset light"}, {"温暖金色", "warm golden tones"}, {"柔和正面光", "soft frontal lighting"}, {"侧光", "side lighting"},
		{"古风仙侠", "live-action xianxia"}, {"真人写实", "live-action realistic"}, {"风格", " style"},
		{"正面", "front-facing "}, {"侧身倾听", "listens in profile"}, {"目光由坚定转为温柔", "her gaze softens from resolve"}, {"泪光逐渐平复", "tears gradually subside"}, {"镜头", "the camera "}, {"柔和侧光", "soft side lighting"}, {"柔和side lighting", "soft side lighting"},
	}
	for _, replacement := range replacements {
		value = strings.ReplaceAll(value, replacement.old, replacement.new)
	}
	return value
}

func rebuildStructuredShotAction(shots []models.Shot) string {
	parts := make([]string, 0, len(shots))
	shotStart := 0.0
	for i, shot := range shots {
		// Identity, wardrobe and style are already fixed by Subject definitions and the one
		// global style preamble. Repeating them in every Shot dilutes action and dialogue.
		structured := []string{shot.PromptSubject, shot.Blocking, shot.PerformanceTrigger, shot.Performance, shot.Reaction, shot.EyeLine, shot.PromptAction, shot.PromptCamera, shot.PromptLighting}
		fields := make([]string, 0, len(structured))
		for _, field := range structured {
			if clean := conciseVisibleShotField(field); clean != "" {
				fields = append(fields, englishH3ShotField(clean))
			}
		}
		// Description is fallback only. Combining it with the five structured fields repeats
		// story exposition and can make H3 vocalise abstract narrative prose.
		if len(fields) == 0 {
			if clean := conciseVisibleShotField(shot.Description); clean != "" {
				fields = append(fields, englishH3ShotField(clean))
			}
		}
		fields = nonEmptyStrings(fields)
		visual := strings.Join(fields, "；")
		if visual == "" {
			visual = "保持当前构图与可见状态"
		}
		if len(shot.ActionTimeline) > 0 {
			segments := make([]string, 0, len(shot.ActionTimeline))
			for _, entry := range shot.ActionTimeline {
				segments = append(segments, fmt.Sprintf("From %s to %s, %s performs %s; visible state: %s; camera: %s", formatH3Timestamp(shotStart+entry.Start), formatH3Timestamp(shotStart+entry.End), englishH3ShotField(entry.Subject), englishH3ShotField(entry.Action), englishH3ShotField(entry.State), englishH3ShotField(entry.Camera)))
			}
			visual = strings.Join(segments, ". ")
		}
		parts = append(parts, fmt.Sprintf("[Shot %d] %s。", i+1, visual))
		shotStart += shot.Duration
	}
	return strings.Join(parts, "\n")
}

func coalesceDuplicateH3Shots(prompt string) string {
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(prompt, -1)
	if len(matches) < 2 {
		return prompt
	}
	prefix := strings.TrimSpace(prompt[:matches[0][0]])
	order := make([]int, 0, len(matches))
	parts := map[int][]string{}
	markers := map[int]string{}
	for i, match := range matches {
		n, _ := strconv.Atoi(prompt[match[2]:match[3]])
		next := len(prompt)
		if i+1 < len(matches) {
			next = matches[i+1][0]
		}
		content := strings.TrimSpace(prompt[match[1]:next])
		if _, exists := parts[n]; !exists {
			order = append(order, n)
			markers[n] = prompt[match[0]:match[1]]
		}
		duplicate := false
		for _, existing := range parts[n] {
			if canonicalDialogueText(existing) == canonicalDialogueText(content) {
				duplicate = true
				break
			}
		}
		if !duplicate && content != "" {
			parts[n] = append(parts[n], content)
		}
	}
	var out strings.Builder
	if prefix != "" {
		out.WriteString(prefix)
		out.WriteString("\n")
	}
	for i, n := range order {
		if i > 0 {
			out.WriteString("\n")
		}
		out.WriteString(markers[n])
		if len(parts[n]) > 0 {
			out.WriteString(" ")
			out.WriteString(strings.Join(parts[n], " "))
		}
	}
	return strings.TrimSpace(out.String())
}

func duplicateH3ShotNumbers(prompt string) []int {
	seen, duplicate := map[int]bool{}, map[int]bool{}
	for _, match := range h3ShotMarkerPattern.FindAllStringSubmatch(prompt, -1) {
		if len(match) != 2 {
			continue
		}
		n, _ := strconv.Atoi(match[1])
		if seen[n] {
			duplicate[n] = true
		}
		seen[n] = true
	}
	out := make([]int, 0, len(duplicate))
	for n := range duplicate {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// ensureStructuredShotMarkers treats saved Shots as a reference: a prompt with its
// own contiguous [Shot 1..k] structure is kept even when k differs from the plan.
// Only a broken structure is rebuilt: numbering gaps, or duplicate markers that
// collapsed the cuts below the plan.
func ensureStructuredShotMarkers(prompt string, shots []models.Shot, collapsed bool) string {
	if len(shots) <= 1 {
		return prompt
	}
	seen := distinctH3ShotNumbers(prompt)
	for i := 1; i <= len(seen); i++ {
		if !seen[i] {
			return rebuildStructuredShotAction(shots)
		}
	}
	if collapsed && len(seen) < len(shots) {
		return rebuildStructuredShotAction(shots)
	}
	return prompt
}

func distinctH3ShotNumbers(prompt string) map[int]bool {
	seen := map[int]bool{}
	for _, match := range h3ShotMarkerPattern.FindAllStringSubmatch(prompt, -1) {
		if len(match) == 2 {
			if n, err := strconv.Atoi(match[1]); err == nil {
				seen[n] = true
			}
		}
	}
	return seen
}

var h3TimelineMarkerPattern = regexp.MustCompile(`\[Shot\s+([1-9][0-9]*)(?:\s*\|[^\]]*)?\](?:\s+At\s+[0-9]{2}:[0-9]{2}\.[0-9]{3},)?`)

func applyShotTimeline(prompt string, shots []models.Shot, totalDuration float64) string {
	if len(shots) == 0 || strings.TrimSpace(prompt) == "" {
		return prompt
	}
	if detail := h3PromptSection(prompt, "detailed_description:"); detail != "" {
		timed := applyShotTimeline(detail, shots, totalDuration)
		if timed != detail {
			return strings.Replace(prompt, detail, timed, 1)
		}
		return prompt
	}
	// Saved Shot timing applies only when the prompt kept the reference cut plan;
	// a director who merged or added cuts keeps their own At timestamps.
	if len(distinctH3ShotNumbers(prompt)) != len(shots) {
		return prompt
	}
	if totalDuration <= 0 {
		totalDuration = 0
		for _, shot := range shots {
			totalDuration += shot.Duration
		}
	}
	starts := make(map[int]float64, len(shots))
	cursor := 0.0
	for i, shot := range shots {
		start, end := cursor, cursor+shot.Duration
		if i == len(shots)-1 || end > totalDuration {
			end = totalDuration
		}
		if end < start {
			end = start
		}
		starts[i+1] = start
		cursor = end
	}
	return h3TimelineMarkerPattern.ReplaceAllStringFunc(prompt, func(marker string) string {
		match := h3TimelineMarkerPattern.FindStringSubmatch(marker)
		if len(match) != 2 {
			return marker
		}
		n, err := strconv.Atoi(match[1])
		if err != nil {
			return marker
		}
		start, ok := starts[n]
		if !ok {
			return marker
		}
		if n == 1 {
			return "[Shot 1]"
		}
		return fmt.Sprintf("[Shot %d] At %s,", n, formatH3Timestamp(start))
	})
}

func formatH3Timestamp(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	totalMillis := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d.%03d", totalMillis/60000, (totalMillis/1000)%60, totalMillis%1000)
}

func (s *ProjectService) ensureShotDialogueRanges(sceneID uint, shots []models.Shot) []models.Shot {
	hasDialogue := false
	hasCurrentRanges := true
	for _, shot := range shots {
		if strings.TrimSpace(shot.Dialogue) != "" {
			hasDialogue = true
			if len(shot.DialogueRanges) == 0 {
				hasCurrentRanges = false
			}
		}
		for _, r := range shot.DialogueRanges {
			if !strings.HasPrefix(r.GroupKey, "dialogue-group:") && !strings.HasPrefix(r.GroupKey, "source-dialogue:") {
				hasCurrentRanges = false
			}
		}
	}
	if !hasDialogue || hasCurrentRanges {
		return shots
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error { return assignShotDialogueRanges(tx, sceneID, shots) }); err != nil {
		return shots
	}
	var refreshed []models.Shot
	if err := s.db.Where("scene_id = ?", sceneID).Order("order_num, id").Find(&refreshed).Error; err == nil {
		return refreshed
	}
	return shots
}

func (s *ProjectService) applySceneShotTimeline(sc *models.Scene, prompt string) string {
	if sc == nil {
		return prompt
	}
	// 所有生成/预览/提交路径都经过这里，镜头换装句（ADR-0012）在时间线定稿后统一重写。
	if _, count := normalizeSceneTimedBeats(normalizeUserH3ShotMarkers(sc.Content), normalizeSceneDuration(sc.Duration)); count > 0 {
		return s.applyShotOutfitChanges(sc, applyAuthoritativeSceneShotTimeline(prompt, sc.Content))
	}
	shots, err := s.currentSceneDirectorShots(sc)
	if err != nil {
		return prompt
	}
	return s.applyShotOutfitChanges(sc, applyShotTimeline(prompt, shots, normalizeSceneDuration(sc.Duration)))
}

func stripStructuredDialogueFromAction(prompt string, dubs []models.Dialogue) string {
	valid := validSceneDialogues(dubs)
	text := stripPromptDialogueNarration(prompt)
	for _, d := range valid {
		text = strings.ReplaceAll(text, strings.TrimSpace(d.Text), "")
	}
	for _, residue := range []string{"随后说出台词", "然后说出台词", "说出台词", "随后说：", "然后说：", "说道：", "“”", `""`} {
		text = strings.ReplaceAll(text, residue, "")
	}
	text = visualiseSpeechPerformanceNarration(text, len(valid) > 0)
	text = strings.ReplaceAll(text, "。。", "。")
	return strings.TrimSpace(text)
}

func dialogueSpeakerIDs(dubs []models.Dialogue) []int {
	ids := make([]int, len(dubs))
	bySpeaker := map[string]int{}
	next := 1
	for i, d := range dubs {
		key := strings.TrimSpace(d.Character)
		if d.SpeechType == "narration" || isNarrationSpeaker(d.Character) {
			key = "__narrator__"
		}
		if key == "" {
			continue
		}
		id, ok := bySpeaker[key]
		if !ok {
			id = next
			bySpeaker[key] = id
			next++
		}
		ids[i] = id
	}
	return ids
}

func h3SoundscapeContract(hasDialogue bool) string {
	if hasDialogue {
		return "Only natural location ambience and physically motivated diegetic action sounds are present. Structured speech appears only in the shot timeline; no additional speech, voices, narration, singing, humming, musical tones, or rhythmic score are present."
	}
	return "Only natural location ambience and physically motivated diegetic action sounds are present. No dialogue, human voice, narration, singing, humming, musical tones, or rhythmic score are present."
}

func h3SoundscapeContractForDialogues(dubs []models.Dialogue) string {
	valid := validSceneDialogues(dubs)
	if len(valid) == 0 {
		return h3SoundscapeContract(false)
	}
	narrationOnly := true
	for _, d := range valid {
		if d.SpeechType != "narration" && !isNarrationSpeaker(d.Character) {
			narrationOnly = false
			break
		}
	}
	if narrationOnly {
		return "Only natural location ambience and physically motivated diegetic action sounds are present. Structured speech consists only of audio-only narration track (S1) and appears only in the shot timeline; visible characters remain silent, with no additional speech, singing, humming, musical tones, or rhythmic score."
	}
	contract := h3SoundscapeContract(true)
	for _, d := range valid {
		if d.SpeechType == "monologue" {
			return contract + " Inner-monologue lines are audio-only inner voice, not sound spoken in the location; during each such line its character keeps their lips completely closed with no lip-sync. On-screen dialogue in other intervals remains normally spoken."
		}
	}
	return contract
}

func h3NoMusicContract() string {
	return "N/A"
}

func isNarrationSpeaker(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name == "旁白" || name == "画外音" || name == "voiceover" || name == "narrator"
}

const h3NarratorLeadPrefix = "Audio-only narration track"
const h3NarratorTimelineLead = "Audio-only narration starts at 0.00 seconds, continues uninterrupted across shot cuts, and uses a calm, clear, unhurried pace with natural pauses at Chinese punctuation, evenly paced to finish near the end of the video without rushing. "

func h3NarratorLead(speakerID int) string {
	if speakerID <= 0 {
		speakerID = 1
	}
	return fmt.Sprintf("%s (S%d) says:", h3NarratorLeadPrefix, speakerID)
}

func h3NarratorLeadForDialogue(d models.Dialogue, speakerID int) string {
	if speakerID <= 0 {
		speakerID = 1
	}
	voice := strings.TrimSpace(d.H3VoiceDescription)
	if voice == "" {
		return h3NarratorLead(speakerID)
	}
	return fmt.Sprintf("%s (S%d) uses %s and says:", h3NarratorLeadPrefix, speakerID, voice)
}

func h3NarrationClosedLips(referenceLines []string) string {
	tags := []string{}
	for i, line := range referenceLines {
		if strings.Contains(line, "角色「") || strings.Contains(line, "角色造型「") {
			tags = append(tags, fmt.Sprintf("<Subject %d>", i+1))
		}
	}
	if len(tags) == 0 {
		return "Visible action continues independently of the audio narration."
	}
	if len(tags) == 1 {
		return tags[0] + " keeps their lips completely closed while continuing the visible action."
	}
	return strings.Join(tags, " and ") + " keep their lips completely closed while continuing their visible actions."
}

func h3DialogueSpeakerIdentity(d models.Dialogue, speakerID int, referenceLines []string) string {
	voice := strings.TrimSpace(d.H3VoiceDescription)
	if d.SpeechType == "narration" || isNarrationSpeaker(d.Character) {
		identity := fmt.Sprintf("%s (S%d)", h3NarratorLeadPrefix, speakerID)
		if voice != "" {
			identity += " using this reviewed voice style: " + voice
		}
		return identity
	}
	identity := characterSubjectOrName(d.Character, referenceLines)
	if characterSubjectTagByName(d.Character, referenceLines) == "" && voice != "" {
		identity = voice
	}
	if speakerID <= 0 {
		return identity
	}
	return identity + fmt.Sprintf(" (S%d)", speakerID)
}

func h3DialogueSpeaker(d models.Dialogue, speakerID int, referenceLines []string) string {
	// Keep the documented identity grammar exact. Reviewed production audio already
	// carries the voice identity; descriptive metadata must not split (Sx) from says:.
	return h3DialogueSpeakerIdentity(d, speakerID, referenceLines)
}

func renderStructuredDialogue(d models.Dialogue, speakerID int, referenceLines []string) string {
	speaker := h3DialogueSpeaker(d, speakerID, referenceLines)
	text := strings.TrimSpace(d.Text)
	crossShot, cutoff := strings.Contains(text, "<scenetrans>"), strings.Contains(text, "<cutoff>")
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "<scenetrans>", ""), "<cutoff>", ""))
	var rendered string
	switch d.SpeechType {
	case "narration":
		rendered = h3NarratorLeadForDialogue(d, speakerID) + " <d>[Chinese] " + text + "</d>. " + h3NarrationClosedLips(referenceLines)
	case "monologue":
		rendered = speaker + " delivers an internal monologue: <d>[Chinese] " + text + "</d> while their lips remain completely closed."
	case "offscreen_dialogue":
		rendered = speaker + " says in a clearly identified off-screen voice: <d>[Chinese] " + text + "</d>."
	default:
		rendered = speaker + " says: <d>[Chinese] " + text + "</d>."
	}
	if crossShot {
		rendered += "<scenetrans>"
	}
	if cutoff {
		rendered += "<cutoff>"
	}
	return rendered
}

func dialogueIndexShot(assigned map[int][]int, dialogueIndex int) int {
	for shotNo, indices := range assigned {
		for _, index := range indices {
			if index == dialogueIndex {
				return shotNo
			}
		}
	}
	return 0
}

func dialogueContinuesAcrossCut(previous, next models.Dialogue) bool {
	if strings.TrimSpace(previous.Character) != strings.TrimSpace(next.Character) || previous.SpeechType != next.SpeechType {
		return false
	}
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(previous.Text, "<scenetrans>", ""), "<cutoff>", ""))
	if text == "" || strings.Contains(previous.Text, "<cutoff>") {
		return false
	}
	last := []rune(text)[len([]rune(text))-1]
	return !strings.ContainsRune("。！？!?；;.", last)
}

func renderDialogueRange(d models.Dialogue, speakerID int, referenceLines []string, fragment string, continuesFrom, continuesTo, visible bool, visibleSubjects []string) string {
	speakerTag := characterSubjectOrName(d.Character, referenceLines)
	speaker := h3DialogueSpeaker(d, speakerID, referenceLines)
	fragment = strings.TrimSpace(fragment)
	// H3 cross-cut dialogue deliberately opens <d> only in the first shot. The
	// following shot resumes the same Sx voice after <scenetrans> and closes </d>.
	if continuesFrom {
		continuingSpeaker := h3DialogueSpeakerIdentity(d, speakerID, referenceLines)
		clause := continuingSpeaker + "'s words carry over from the previous shot <scenetrans>" + fragment
		if continuesTo {
			clause = strings.TrimSuffix(strings.TrimSuffix(clause, "，"), ",") + "-</d> <scenetrans>"
		} else {
			clause += "</d>."
		}
		listeners := []string{}
		for _, subject := range visibleSubjects {
			if subject != speakerTag && isCharacterSubjectTag(subject, referenceLines) {
				listeners = append(listeners, subject)
			}
		}
		if len(listeners) == 1 {
			clause += " " + listeners[0] + " keeps their lips completely closed while listening."
		} else if len(listeners) > 1 {
			clause += " " + strings.Join(listeners, " and ") + " keep their lips completely closed while listening."
		}
		return clause
	}
	closedLipListeners := func(clause string) string {
		listeners := []string{}
		for _, subject := range visibleSubjects {
			if subject != speakerTag && isCharacterSubjectTag(subject, referenceLines) {
				listeners = append(listeners, subject)
			}
		}
		if len(listeners) == 1 {
			return clause + " " + listeners[0] + " keeps their lips completely closed."
		}
		if len(listeners) > 1 {
			return clause + " " + strings.Join(listeners, " and ") + " keep their lips completely closed."
		}
		return clause
	}
	var clause string
	switch d.SpeechType {
	case "narration":
		clause = h3NarratorLeadForDialogue(d, speakerID) + " <d>[Chinese] " + fragment + "</d>. " + h3NarrationClosedLips(referenceLines)
	case "monologue":
		clause = speaker + " delivers an internal monologue: <d>[Chinese] " + fragment + "</d> while their lips remain completely closed."
	case "offscreen_dialogue":
		clause = closedLipListeners(speaker + " says in a clearly identified off-screen voice: <d>[Chinese] " + fragment + "</d>.")
	default:
		if visible {
			clause = speaker + " says: <d>[Chinese] " + fragment + "</d>."
		} else {
			clause = closedLipListeners(speaker + " says in an off-screen voiceover: <d>[Chinese] " + fragment + "</d>.")
		}
	}
	if continuesTo {
		clause = strings.TrimSuffix(clause, ".")
		clause = strings.TrimSuffix(clause, "</d>")
		clause = strings.TrimSuffix(strings.TrimSuffix(clause, "，"), ",") + "-</d> <scenetrans>"
	}
	return clause
}

var listeningLipMovementPattern = regexp.MustCompile(`(?i)(her|his|their)\s+lips?\s+(?:move|moving|part|parting|open|opening)[^.;]*(?:listen|without speaking)[^.;]*[.;]?`)

func enforceSilentListenerLips(body string) string {
	return listeningLipMovementPattern.ReplaceAllString(body, "$1 lips remain completely closed while listening silently.")
}

func reconcileShotSpeechState(segment string, continuesFrom, continuesTo bool) string {
	if continuesFrom {
		segment = regexp.MustCompile(`(?i)\b(?:is |stands |sits )?(?:ready|prepares?) to speak[.,;]?\s*`).ReplaceAllString(segment, "")
	}
	if continuesTo {
		segment = regexp.MustCompile(`(?i)\b(?:she|he|they|<Subject\s+[0-9]+>)?\s*(?:finishes|stops|has finished) speaking[.,;]?\s*`).ReplaceAllString(segment, "")
	}
	return strings.TrimSpace(segment)
}

func isCharacterSubjectTag(tag string, referenceLines []string) bool {
	match := h3SubjectTagPattern.FindStringSubmatch(tag)
	if len(match) != 2 {
		return false
	}
	n, _ := strconv.Atoi(match[1])
	return n >= 1 && n <= len(referenceLines) && strings.Contains(referenceLines[n-1], "角色「")
}

func ensureVisibleDialogueSpeakers(segment string, _ []string) string {
	return strings.TrimSpace(segment)
}

func appendExplicitDialogueRangesToShots(body string, dubs []models.Dialogue, referenceLines []string, shots []models.Shot) (string, bool) {
	if len(shots) == 0 {
		return body, false
	}
	hasRanges := false
	for _, shot := range shots {
		if len(shot.DialogueRanges) > 0 {
			hasRanges = true
			break
		}
	}
	if !hasRanges || len(distinctH3ShotNumbers(body)) != len(shots) {
		// Ranges are keyed by Shot order; when the prompt changed the cut plan the
		// timestamp-based placement must place speech instead of dropping it.
		return body, false
	}
	byID := map[uint]models.Dialogue{}
	speakerByID := map[uint]int{}
	ids := dialogueSpeakerIDs(dubs)
	for i, d := range dubs {
		byID[d.ID] = d
		speakerByID[d.ID] = ids[i]
	}
	groupText := map[string]string{}
	seenDialogue := map[string]map[uint]bool{}
	dialogueGroup := map[uint]string{}
	dialogueStart := map[uint]int{}
	for _, shot := range shots {
		for _, r := range shot.DialogueRanges {
			d, ok := byID[r.DialogueID]
			if !ok {
				continue
			}
			key := r.GroupKey
			if key == "" {
				key = fmt.Sprintf("dialogue:%d", r.DialogueID)
			}
			if seenDialogue[key] == nil {
				seenDialogue[key] = map[uint]bool{}
			}
			if !seenDialogue[key][d.ID] {
				dialogueGroup[d.ID] = key
				dialogueStart[d.ID] = len([]rune(groupText[key]))
				groupText[key] += canonicalDialogueText(d.Text)
				seenDialogue[key][d.ID] = true
			}
		}
	}
	// Ranges are an optimization, not permission to omit authoritative dialogue.
	// Coordinates are group-relative, so validate each dialogue against its slice of
	// the merged group rather than treating every range as dialogue-relative.
	covered := map[uint][]bool{}
	invalid := map[uint]bool{}
	for _, d := range dubs {
		covered[d.ID] = make([]bool, len([]rune(canonicalDialogueText(d.Text))))
	}
	for _, shot := range shots {
		for _, r := range shot.DialogueRanges {
			key, ok := dialogueGroup[r.DialogueID]
			if !ok {
				continue
			}
			rangeKey := r.GroupKey
			if rangeKey == "" {
				rangeKey = fmt.Sprintf("dialogue:%d", r.DialogueID)
			}
			if key != rangeKey || r.StartRune < 0 || r.EndRune <= r.StartRune || r.EndRune > len([]rune(groupText[key])) {
				invalid[r.DialogueID] = true
				continue
			}
			start := dialogueStart[r.DialogueID]
			for pos := r.StartRune; pos < r.EndRune; pos++ {
				if local := pos - start; local >= 0 && local < len(covered[r.DialogueID]) {
					covered[r.DialogueID][local] = true
				}
			}
		}
	}
	validRangeDialogue := map[uint]bool{}
	for _, d := range dubs {
		complete := !invalid[d.ID] && len(covered[d.ID]) > 0
		for _, ok := range covered[d.ID] {
			complete = complete && ok
		}
		if complete {
			validRangeDialogue[d.ID] = true
		}
	}
	if len(validRangeDialogue) == 0 {
		return body, false
	}
	body = enforceSilentListenerLips(body)
	byShot := map[int][]string{}
	for i, shot := range shots {
		for _, r := range shot.DialogueRanges {
			d, ok := byID[r.DialogueID]
			if !ok || !validRangeDialogue[r.DialogueID] {
				continue
			}
			key := r.GroupKey
			if key == "" {
				key = fmt.Sprintf("dialogue:%d", r.DialogueID)
			}
			fragment := string([]rune(groupText[key])[r.StartRune:r.EndRune])
			framing := useSubjectTags(strings.Join([]string{shot.PromptSubject, shot.ShotType}, " "), referenceLines)
			speakerTag := characterSubjectOrName(d.Character, referenceLines)
			visible := speakerTag != "" && strings.Contains(framing, speakerTag)
			switch shot.SpeechPresentation {
			case models.ShotSpeechPresentationVisibleSpeaker:
				visible = true
			case models.ShotSpeechPresentationListenerCarry, models.ShotSpeechPresentationOffscreen,
				models.ShotSpeechPresentationNarration, models.ShotSpeechPresentationMonologue:
				visible = false
			}
			visibleSubjects := []string{}
			seenSubject := map[string]bool{}
			for _, tag := range h3SubjectTagPattern.FindAllString(framing, -1) {
				if !seenSubject[tag] {
					visibleSubjects = append(visibleSubjects, tag)
					seenSubject[tag] = true
				}
			}
			if shot.SpeechPresentation == models.ShotSpeechPresentationListenerCarry {
				listenerTag := characterSubjectTagByName(shot.ListenerCharacter, referenceLines)
				if isCharacterSubjectTag(listenerTag, referenceLines) && !seenSubject[listenerTag] {
					visibleSubjects = append(visibleSubjects, listenerTag)
					seenSubject[listenerTag] = true
				}
			}
			// Carryover is a cut-level relationship, not a property of an arbitrary
			// fragment. Only contiguous ranges in distinct adjacent shots may emit it.
			continuesFrom := false
			if i > 0 {
				for _, previous := range shots[i-1].DialogueRanges {
					previousKey := previous.GroupKey
					if previousKey == "" {
						previousKey = fmt.Sprintf("dialogue:%d", previous.DialogueID)
					}
					if previousKey == key && previous.EndRune == r.StartRune {
						continuesFrom = true
						break
					}
				}
			}
			continuesTo := false
			if i+1 < len(shots) {
				for _, nextRange := range shots[i+1].DialogueRanges {
					nextKey := nextRange.GroupKey
					if nextKey == "" {
						nextKey = fmt.Sprintf("dialogue:%d", nextRange.DialogueID)
					}
					if nextKey == key && r.EndRune == nextRange.StartRune {
						continuesTo = true
						break
					}
				}
			}
			byShot[i+1] = append(byShot[i+1], renderDialogueRange(d, speakerByID[d.ID], referenceLines, fragment, continuesFrom, continuesTo, visible, visibleSubjects))
		}
	}
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return body, false
	}
	var out strings.Builder
	for i, match := range matches {
		start := match[0]
		if i == 0 {
			out.WriteString(body[:start])
		}
		next := len(body)
		if i+1 < len(matches) {
			next = matches[i+1][0]
		}
		n, _ := strconv.Atoi(body[match[2]:match[3]])
		segment := strings.TrimRight(body[start:next], " \n\t")
		lines := byShot[n]
		continuesFrom, continuesTo := false, false
		for _, line := range lines {
			continuesFrom = continuesFrom || strings.Contains(line, "carry over from the previous shot")
			continuesTo = continuesTo || strings.HasSuffix(line, "<scenetrans>")
		}
		segment = reconcileShotSpeechState(segment, continuesFrom, continuesTo)
		out.WriteString(segment)
		if len(lines) > 0 {
			out.WriteString(" ")
			out.WriteString(strings.Join(lines, " "))
		}
		if next < len(body) {
			out.WriteString("\n")
		}
	}
	return strings.TrimSpace(out.String()), true
}

func appendStructuredDialogueToShots(body string, dubs []models.Dialogue, referenceLines []string, shots []models.Shot) string {
	valid := validSceneDialogues(dubs)
	if explicit, ok := appendExplicitDialogueRangesToShots(body, valid, referenceLines, shots); ok {
		return explicit
	}
	if len(valid) == 0 {
		return body
	}
	if len(shots) <= 1 && len(h3ShotMarkerPattern.FindAllStringIndex(body, -1)) <= 1 {
		return appendStructuredDialogue(body, valid, referenceLines)
	}
	if len(shots) == 0 {
		return body
	}
	var expected, planned strings.Builder
	for _, d := range valid {
		expected.WriteString(canonicalDialogueText(d.Text))
	}
	for _, shot := range shots {
		planned.WriteString(canonicalDialogueText(shot.Dialogue))
	}
	if expected.String() != planned.String() {
		if timed, report := ResolveH3DialoguePlacement(body, valid, referenceLines, shots); len(report.Unplaced) < len(valid) {
			return timed
		}
		return appendStructuredDialogue(body, valid, referenceLines)
	}

	speakerIDs := dialogueSpeakerIDs(valid)
	assigned := make(map[int][]int, len(shots))
	dubIndex, consumed := 0, 0
	for shotIndex, shot := range shots {
		target := len([]rune(canonicalDialogueText(shot.Dialogue)))
		for consumed < target && dubIndex < len(valid) {
			length := len([]rune(canonicalDialogueText(valid[dubIndex].Text)))
			if consumed+length > target {
				return body
			}
			assigned[shotIndex+1] = append(assigned[shotIndex+1], dubIndex)
			consumed += length
			dubIndex++
		}
		if consumed != target {
			return body
		}
		consumed = 0
	}
	if dubIndex != len(valid) {
		return body
	}
	markers := h3ShotMarkerPattern.FindAllStringSubmatch(body, -1)
	if len(markers) != len(shots) {
		return body
	}
	for i, marker := range markers {
		n, err := strconv.Atoi(marker[1])
		if err != nil || n != i+1 {
			return body
		}
	}

	body = enforceSilentListenerLips(body)
	byShot := make(map[int][]string, len(shots))
	for shotNo := 1; shotNo <= len(shots); shotNo++ {
		for _, index := range assigned[shotNo] {
			continuation := index > 0 && dialogueContinuesAcrossCut(valid[index-1], valid[index]) && dialogueIndexShot(assigned, index-1) == shotNo-1
			framing := useSubjectTags(strings.Join([]string{shots[shotNo-1].PromptSubject, shots[shotNo-1].ShotType}, " "), referenceLines)
			speakerTag := characterSubjectOrName(valid[index].Character, referenceLines)
			visible := speakerTag != "" && strings.Contains(framing, speakerTag)
			subjects := []string{}
			seen := map[string]bool{}
			for _, tag := range h3SubjectTagPattern.FindAllString(framing, -1) {
				if !seen[tag] {
					subjects = append(subjects, tag)
					seen[tag] = true
				}
			}
			byShot[shotNo] = append(byShot[shotNo], renderDialogueRange(valid[index], speakerIDs[index], referenceLines, valid[index].Text, continuation, index+1 < len(valid) && dialogueContinuesAcrossCut(valid[index], valid[index+1]) && dialogueIndexShot(assigned, index+1) == shotNo+1, visible, subjects))
		}
	}

	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return body
	}
	var out strings.Builder
	for i, match := range matches {
		start, end := match[0], match[1]
		if i == 0 {
			out.WriteString(body[:start])
		}
		n, _ := strconv.Atoi(body[match[2]:match[3]])
		next := len(body)
		if i+1 < len(matches) {
			next = matches[i+1][0]
		}
		segment := strings.TrimRight(body[start:next], " \n\t")
		out.WriteString(segment)
		if lines := byShot[n]; len(lines) > 0 {
			out.WriteString(" ")
			out.WriteString(strings.Join(lines, " "))
		}
		if next < len(body) {
			out.WriteString("\n")
		}
		_ = end
	}
	return strings.TrimSpace(out.String())
}

func (s *ProjectService) compileSceneStructuredDialogue(sc *models.Scene, body string, dubs []models.Dialogue, referenceLines []string) string {
	shots, err := s.currentSceneDirectorShots(sc)
	if err != nil {
		return appendStructuredDialogue(body, dubs, referenceLines)
	}
	shots = s.ensureShotDialogueRanges(sc.ID, shots)
	return appendStructuredDialogueToShots(body, dubs, referenceLines, shots)
}

func insertClauseAtFirstH3ShotStart(body, clause string) string {
	match := h3ShotMarkerPattern.FindStringIndex(body)
	if len(match) != 2 {
		return strings.TrimSpace(clause) + " " + strings.TrimSpace(body)
	}
	return strings.TrimSpace(body[:match[1]]) + " " + strings.TrimSpace(clause) + " " + strings.TrimSpace(body[match[1]:])
}

func appendStructuredDialogue(body string, dubs []models.Dialogue, referenceLines []string) string {
	valid := validSceneDialogues(dubs)
	if len(valid) == 0 {
		return strings.TrimSpace(body)
	}
	if len(h3ShotMarkerPattern.FindAllStringIndex(body, -1)) > 1 {
		resolved, _ := ResolveH3DialoguePlacement(body, valid, referenceLines, nil)
		return resolved
	}
	speakerIDs := dialogueSpeakerIDs(valid)
	placed := DiagnoseH3DialoguePlacement(body, valid, referenceLines)
	placedIndexes := map[int]bool{}
	for _, item := range placed.Placed {
		placedIndexes[item.DialogueIndex] = true
	}
	for i, d := range valid {
		if placedIndexes[i] {
			continue
		}
		speaker := h3DialogueSpeaker(d, speakerIDs[i], referenceLines)
		text := strings.TrimSpace(d.Text)
		crossShot := strings.Contains(text, "<scenetrans>")
		cutoff := strings.Contains(text, "<cutoff>")
		text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "<scenetrans>", ""), "<cutoff>", ""))
		switch d.SpeechType {
		case "narration":
			clause := h3NarratorTimelineLead + h3NarratorLeadForDialogue(d, speakerIDs[i]) + " <d>[Chinese] " + text + "</d>. " + h3NarrationClosedLips(referenceLines)
			body = insertClauseAtFirstH3ShotStart(body, clause)
		case "monologue":
			body += " " + speaker + " delivers an internal monologue: <d>[Chinese] " + text + "</d> while their lips remain completely closed."
		case "offscreen_dialogue":
			body += " " + speaker + " says in a clearly identified off-screen voice: <d>[Chinese] " + text + "</d>."
		default:
			body += " " + speaker + " says: <d>[Chinese] " + text + "</d>."
		}
		if crossShot {
			body += "<scenetrans>"
		}
		if cutoff {
			body += "<cutoff>"
		}
	}
	return strings.TrimSpace(body)
}

func h3TimelineBody(sc *models.Scene, p *models.Project, dubs []models.Dialogue) string {
	dubs = withSceneDialogueTiming(sc, dubs)
	original := normalizeVideoActionPrompt(sc.VideoPrompt)
	body := stripStructuredDialogueFromAction(original, dubs)
	body, _ = reconcileExistingH3Dialogue(original, body, dubs, nil)
	if body == "" {
		body = defaultSceneVideoAction(sc)
	}
	if !strings.HasPrefix(body, "[Shot 1]") {
		body = "[Shot 1] " + body
	}
	if p != nil && strings.TrimSpace(p.Style) != "" {
		body = strings.Replace(body, "[Shot 1]", "[Shot 1] "+strings.TrimSpace(p.Style)+"风格。", 1)
	}
	return appendStructuredDialogue(body, dubs, nil)
}

// buildH3T2VAPrompt follows the three-field T2VA contract: no picture-alignment preamble.
func buildH3T2VAPrompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue) string {
	body := h3TimelineBody(sc, p, dubs)
	return "integrated_multimodal_description:\n" + body +
		"\n\noverall_soundscape:\n" + h3SoundscapeContractForDialogues(dubs) +
		"\n\nnon_diegetic_music:\n" + h3NoMusicContract()
}

// buildH3I2VAPrompt binds Picture 1 to the actual 0.00-second first frame.
func buildH3I2VAPrompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue) string {
	body := strings.TrimSpace(strings.TrimPrefix(h3TimelineBody(sc, p, dubs), "[Shot 1]"))
	body = "[Shot 1] The shot begins from <Picture 1>, preserving its composition, subjects, clothing, spatial layout, props, lighting, and visual style before the action develops forward. " + body
	return "For the target video, at 0.00 seconds into the target video, <Picture 1> (from [Shot 1]) is fully referenced.\n\n" +
		"integrated_multimodal_description:\n" + body +
		"\n\noverall_soundscape:\n" + h3SoundscapeContractForDialogues(dubs) +
		"\n\nnon_diegetic_music:\n" + h3NoMusicContract()
}

var h3ConflictingOpeningReferencePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:(?:the\s+)?(?:image|view)\s+may\s+)?(?:starts?|begins?)\s+(?:at|from)\s+(?:the\s+)?<Picture\s+([3-9][0-9]*)>\s+(?:reference|state|composition|pose)?\s*(?:state)?\s*(?:as|and)?\s*`),
	regexp.MustCompile(`(?i)(?:beginning|begin|rising)\s+from\s+(?:the\s+)?<Picture\s+([3-9][0-9]*)>\s+(?:reference|state|composition|pose)?\s*(?:state)?\s*,?\s*`),
}

func sanitizeH3FL2VABody(body string) string {
	body = strings.ReplaceAll(body, "真人写实风格。", "Live-action realistic visual style. ")
	for _, pattern := range h3ConflictingOpeningReferencePatterns {
		body = pattern.ReplaceAllString(body, "")
	}
	return strings.Join(strings.Fields(body), " ")
}

// buildH3FL2VAPrompt describes one continuous path from Picture 1 to Picture 2.
func buildH3FL2VAPrompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue) string {
	duration := normalizeSceneDuration(sc.Duration)
	timeline := h3TimelineBody(sc, p, dubs)
	lastShot := lastH3ShotNumber(timeline)
	body := sanitizeH3FL2VABody(strings.TrimSpace(strings.TrimPrefix(timeline, "[Shot 1]")))
	body = "[Shot 1] " + h3FL2VAOpening + " " + body
	body += " " + h3FL2VALanding
	return fmt.Sprintf("How the reference pictures align with the target video — Picture 1 (from Shot 1) aligns with the 0.00-second mark of the target video; Picture 2 (from Shot %d) aligns with the %.2f-second mark of the target video.\n\n", lastShot, duration) +
		"integrated_multimodal_description:\n" + body +
		"\n\noverall_soundscape:\n" + h3SoundscapeContractForDialogues(dubs) +
		"\n\nnon_diegetic_music:\n" + h3NoMusicContract()
}

const (
	h3FL2VAOpening = "The shot begins from the state, composition, and spatial relationships established by <Picture 1>."
	h3FL2VALanding = "Toward the end, the visible motion settles into the exact pose, spacing, object state, camera angle, lighting, and final composition established by Picture 2."
)

// finalizeH3FL2VAPrompt runs only after all authoritative timeline processing. It
// derives the landing Shot from the final body and adds the two frame anchors once.
func finalizeH3FL2VAPrompt(prompt string, duration float64) string {
	body := h3IntegratedDescription(prompt)
	if body == "" {
		body = strings.TrimSpace(prompt)
	}
	body = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(body, h3FL2VAOpening, ""), h3FL2VALanding, ""))
	body = strings.TrimSpace(strings.TrimPrefix(body, "[Shot 1]"))
	body = "[Shot 1] " + h3FL2VAOpening + " " + body
	body = strings.TrimSpace(body) + " " + h3FL2VALanding
	lastShot := lastH3ShotNumber(body)
	return fmt.Sprintf("How the reference pictures align with the target video — Picture 1 (from Shot 1) aligns with the 0.00-second mark of the target video; Picture 2 (from Shot %d) aligns with the %.2f-second mark of the target video.\n\n", lastShot, normalizeSceneDuration(duration)) +
		"integrated_multimodal_description:\n" + body +
		"\n\noverall_soundscape:\nOnly non-speech sounds explicitly described in the integrated timeline are present; do not invent additional sound events or speech.\n\nnon_diegetic_music:\nN/A"
}

func lastH3ShotNumber(prompt string) int {
	last := 1
	for _, match := range h3ShotMarkerPattern.FindAllStringSubmatch(prompt, -1) {
		if len(match) == 2 {
			if n, err := strconv.Atoi(match[1]); err == nil && n > last {
				last = n
			}
		}
	}
	return last
}

func compileH3PromptForTemplate(template string, sc *models.Scene, p *models.Project, dubs []models.Dialogue, referenceLines []string) string {
	switch template {
	case "minimax_h3_t2v":
		return buildH3T2VAPrompt(sc, p, dubs)
	case "minimax_h3_i2v":
		return buildH3I2VAPrompt(sc, p, dubs)
	case "minimax_h3_first_last":
		return buildH3FL2VAPrompt(sc, p, dubs)
	default:
		return buildMiniMaxH3RefPrompt(sc, p, dubs, referenceLines)
	}
}

func isH3KeyframePrompt(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	return strings.HasPrefix(lower, "目标视频的参考图时间对齐") || strings.HasPrefix(lower, "for the target video") || strings.HasPrefix(lower, "how the reference pictures align") || strings.HasPrefix(lower, "integrated_multimodal_description:")
}

func validateH3KeyframePrompt(prompt, template string) []string {
	_ = template
	text := strings.TrimSpace(prompt)
	if text == "" {
		return []string{"视频提示词不能为空"}
	}
	if len([]rune(text)) > 12000 {
		return []string{"视频提示词不能超过 12000 字"}
	}
	// T2VA/I2VA/FL2VA 的推荐结构由生成器负责；用户人工编辑并保存时不再
	// 强制字段数量、字段顺序或固定首行，避免格式校验阻断有效提示词。
	return nil
}

var silentH3VisualReplacements = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)\b(?:opens?|parts?)\s+(?:her|his|their)\s+(?:mouth|lips)(?:\s+to\s+(?:shout|call|speak|say)[^.;。！？!?]*)?`), "keeps their lips completely closed"},
	{regexp.MustCompile(`(?i)\b(?:prepares?|starts?|begins?)\s+to\s+(?:speak|shout|call|say)[^.;。！？!?]*`), "keeps their lips completely closed"},
	{regexp.MustCompile(`(?i)\b(?:shouts?|calls? out|speaks?|says?)\b[^.;。！？!?]*`), "keeps their lips completely closed"},
	{regexp.MustCompile(`嘴唇(?:轻颤|颤动|微张|张开)(?:并)?(?:准备)?(?:开口|说话|呼喊)?`), "嘴唇保持完全闭合"},
	{regexp.MustCompile(`(?:准备开口|张嘴呼喊|张开嘴呼喊|清楚地?喊出|完成呼喊|开口说出)[^。！？!?；;.]*`), "保持闭口并继续当前可见动作"},
}

func sanitizeSilentH3VisualSpeech(detail string) string {
	for _, replacement := range silentH3VisualReplacements {
		detail = replacement.pattern.ReplaceAllString(detail, replacement.replacement)
	}
	detail = regexp.MustCompile(`(?i)(?:keeps their lips completely closed)(?:\s*(?:and|,|；|，)\s*keeps their lips completely closed)+`).ReplaceAllString(detail, "keeps their lips completely closed")
	return strings.TrimSpace(detail)
}

func trimIncompleteH3ActionEnding(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" || strings.ContainsAny(detail[len(detail)-1:], ".!?。！？") {
		return detail
	}
	// Chinese H3 bodies normally use explicit sentence punctuation. If the model or
	// translation stops mid-clause, discard only that incomplete tail rather than
	// submitting a broken command such as “停留在清晰”.
	if regexp.MustCompile(`\p{Han}`).MatchString(detail) {
		lastEnd := -1
		for _, punctuation := range []string{"。", "！", "？", ".", "!", "?"} {
			if index := strings.LastIndex(detail, punctuation); index >= 0 && index+len(punctuation) > lastEnd {
				lastEnd = index + len(punctuation)
			}
		}
		if lastEnd >= 0 {
			return strings.TrimSpace(detail[:lastEnd])
		}
	}
	return detail + "."
}

// normalizeSavedH3Audio rebuilds authoritative dialogue and soundscape sections. When
// no structured Dialogue exists it also deterministically removes visible speech cues,
// because mouth-opening/shouting prose can make H3 invent voices even beside a no-audio clause.
func normalizeSavedH3Audio(prompt string, dubs []models.Dialogue, referenceLines []string, shotSets ...[]models.Shot) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return ""
	}
	keyframeMode := strings.Contains(strings.ToLower(prompt), "integrated_multimodal_description:")
	detail := normalizeVideoActionPrompt(prompt)
	if keyframeMode {
		detail = h3IntegratedDescription(prompt)
	}
	collapsedShots := len(duplicateH3ShotNumbers(detail)) > 0
	detail = coalesceDuplicateH3Shots(detail)
	originalDetail := detail
	detail = stripStructuredDialogueFromAction(detail, dubs)
	detail = strings.ReplaceAll(detail, "<scenetrans>", "")
	detail = regexp.MustCompile(`(?i)The same voice continues uninterrupted across the cut\.`).ReplaceAllString(detail, "")
	if len(shotSets) > 0 {
		detail = ensureStructuredShotMarkers(detail, shotSets[0], collapsedShots)
		detail = stripStructuredDialogueFromAction(detail, dubs)
	}
	if !h3ShotOnePattern.MatchString(detail) {
		detail = "[Shot 1] " + detail
	}
	detail = compactFinalH3VisualBody(detail)
	validDialogues := validSceneDialogues(dubs)
	if len(validDialogues) == 0 {
		detail = sanitizeSilentH3VisualSpeech(detail)
	} else {
		detail = regexp.MustCompile(`(?i)\s*There is no structured Dialogue:\s*all visible characters keep their lips closed;\s*remove every mouth-opening, preparing-to-speak, shouting, calling, or speaking cue\.?`).ReplaceAllString(detail, "")
	}
	detail = trimIncompleteH3ActionEnding(detail)
	if len(shotSets) > 0 {
		compiled := appendStructuredDialogueToShots(detail, validDialogues, referenceLines, shotSets[0])
		if compiled != detail {
			// A validated range/Shot mapping already supplied speech. Do not restore
			// the old clauses as a second copy on top of the authoritative mapping.
			detail = compiled
		} else {
			detail, _ = reconcileExistingH3Dialogue(originalDetail, detail, validDialogues, referenceLines)
			detail = appendStructuredDialogue(detail, validDialogues, referenceLines)
		}
	} else {
		detail, _ = reconcileExistingH3Dialogue(originalDetail, detail, validDialogues, referenceLines)
		detail = appendStructuredDialogue(detail, validDialogues, referenceLines)
	}
	if keyframeMode {
		prefix := ""
		if i := strings.Index(strings.ToLower(prompt), "integrated_multimodal_description:"); i > 0 {
			prefix = strings.TrimSpace(prompt[:i])
		}
		parts := []string{}
		if prefix != "" {
			parts = append(parts, prefix)
		}
		parts = append(parts, "integrated_multimodal_description:\n"+detail, "overall_soundscape:\n"+h3SoundscapeContractForDialogues(dubs), "non_diegetic_music:\n"+h3NoMusicContract())
		return strings.Join(parts, "\n\n")
	}
	sections := []struct{ heading, body string }{
		{"subject_definitions:", h3PromptSection(prompt, "subject_definitions:")},
		{"summary:", h3PromptSection(prompt, "summary:")},
		{"retention_analysis:", h3PromptSection(prompt, "retention_analysis:")},
		{"detailed_description:", detail},
		{"overall_soundscape:", h3SoundscapeContractForDialogues(dubs)},
		{"non_diegetic_music:", h3NoMusicContract()},
	}
	parts := make([]string, 0, len(sections)+1)
	if index := strings.Index(strings.ToLower(prompt), "subject_definitions:"); index > 0 {
		if prefix := strings.TrimSpace(prompt[:index]); prefix != "" {
			parts = append(parts, prefix)
		}
	}
	for _, section := range sections {
		parts = append(parts, section.heading+"\n"+strings.TrimSpace(section.body))
	}
	return strings.Join(parts, "\n\n")
}

var h3SpokenTextPattern = regexp.MustCompile(`(?is)<d>\[(?:Chinese|中文)\]\s*(.*?)</d>`)
var h3AllSpokenTextPattern = regexp.MustCompile(`(?is)<d>\[(?:Chinese|中文)\]\s*(.*?)</d>|\(S[0-9]+\)'s words carry over from the previous shot\s*<scenetrans>\s*(.*?)</d>`)

func canonicalH3PromptDialogueFragment(fragment string) string {
	fragment = strings.TrimSpace(fragment)
	fragment = strings.TrimSuffix(fragment, "-")
	return canonicalDialogueText(strings.ReplaceAll(strings.ReplaceAll(fragment, "<scenetrans>", ""), "<cutoff>", ""))
}

func videoAudioContractMatches(fullPrompt string, dubs []models.Dialogue) bool {
	valid := validSceneDialogues(dubs)
	soundscape := h3PromptSection(fullPrompt, "overall_soundscape:")
	music := strings.ToLower(h3PromptSection(fullPrompt, "non_diegetic_music:"))
	// Accept the canonical N/A and previously saved explicit no-music clauses.
	if music != "n/a" && (!strings.Contains(music, "no non-diegetic music") || !strings.Contains(music, "no background music")) {
		return false
	}
	if strings.Contains(soundscape, "<d>") || strings.Contains(soundscape, "</d>") {
		return false
	}
	if len(valid) == 0 {
		return !strings.Contains(strings.ToLower(fullPrompt), "<d>") && strings.Contains(soundscape, "No dialogue") && strings.Contains(soundscape, "human voice")
	}
	if !strings.Contains(soundscape, "no additional speech") || !strings.Contains(soundscape, "Structured speech") || !strings.Contains(soundscape, "appears only in the shot timeline") {
		return false
	}
	speakerIDs := dialogueSpeakerIDs(valid)
	var expected strings.Builder
	for i, d := range valid {
		expected.WriteString(canonicalDialogueText(d.Text))
		if d.SpeechType == "narration" || isNarrationSpeaker(d.Character) {
			narratorSeparation := strings.Contains(fullPrompt, "keeps their lips completely closed while continuing the visible action") || strings.Contains(fullPrompt, "keep their lips completely closed while continuing their visible actions") || strings.Contains(fullPrompt, "Visible action continues independently of the audio narration")
			if speakerIDs[i] <= 0 || !strings.Contains(fullPrompt, h3NarratorLeadForDialogue(d, speakerIDs[i])) || !strings.Contains(fullPrompt, h3NarratorTimelineLead) || !narratorSeparation {
				return false
			}
			continue
		}
		if speakerIDs[i] <= 0 || !strings.Contains(fullPrompt, fmt.Sprintf("(S%d)", speakerIDs[i])) {
			return false
		}
	}
	var actual strings.Builder
	for _, match := range h3AllSpokenTextPattern.FindAllStringSubmatch(fullPrompt, -1) {
		fragment := ""
		if len(match) > 1 {
			fragment = match[1]
		}
		if fragment == "" && len(match) > 2 {
			fragment = match[2]
		}
		actual.WriteString(canonicalH3PromptDialogueFragment(fragment))
	}
	if actual.String() == expected.String() {
		return true
	}
	normalizeBoundaryPunctuation := func(value string) string { return strings.NewReplacer("，", "", ",", "").Replace(value) }
	return normalizeBoundaryPunctuation(actual.String()) == normalizeBoundaryPunctuation(expected.String())
}

func resolveRef2VSubmissionPrompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue, referenceLines []string) string {
	saved := strings.TrimSpace(sc.VideoFullPrompt)
	if saved != "" {
		return normalizeSavedH3Audio(saved, dubs, referenceLines)
	}
	actionPrompt := canonicalVideoAction(saved, referenceLines)
	if actionPrompt == "" {
		actionPrompt = canonicalVideoAction(sc.VideoPrompt, referenceLines)
	}
	preview := *sc
	preview.VideoPrompt = actionPrompt
	return buildMiniMaxH3RefPrompt(&preview, p, dubs, referenceLines)
}

func englishH3ReferenceDescription(desc string, n int) string {
	name := ""
	if start := strings.Index(desc, "「"); start >= 0 {
		if end := strings.Index(desc[start+len("「"):], "」"); end >= 0 {
			name = desc[start+len("「") : start+len("「")+end]
		}
	}
	switch {
	case strings.Contains(desc, "上一镜确认尾帧"):
		return "the confirmed final frame of the previous scene, used as this video's exact 0.00-second opening frame"
	case strings.Contains(desc, "开始帧"):
		return "the storyboard image assigned as the exact 0.00-second opening state"
	case strings.Contains(desc, "关键帧"):
		return "the storyboard image assigned as a generic important-moment composition and action-state reference"
	case strings.Contains(desc, "结束状态参考"):
		return "the storyboard image assigned as an ending-state reference, not a mandatory exact final frame"
	case strings.Contains(desc, "当前分镜画面"):
		return "the storyboard composition and action-state reference"
	case strings.Contains(desc, "角色") && name != "":
		// 描述必须与实际提交的那张图一致。只有标准像的角色不能被说成四视图，
		// 否则模型会去找并不存在的多视角信息，分镜图提示词与视频提示词也会
		// 对同一张参考图给出互相矛盾的类型。
		switch {
		case strings.Contains(desc, "四视图"):
			return fmt.Sprintf("the character named 「%s」 shown in the four-view reference", name)
		case strings.Contains(desc, "标准像") || strings.Contains(desc, "标准照") || strings.Contains(desc, "定妆照"):
			return fmt.Sprintf("the character named 「%s」 shown in the single standard portrait reference", name)
		default:
			return fmt.Sprintf("the character named 「%s」 shown in the identity reference", name)
		}
	case strings.Contains(desc, "造型") && name != "":
		return fmt.Sprintf("the approved character look named 「%s」", name)
	case strings.Contains(desc, "场景") && name != "":
		return fmt.Sprintf("the referenced environment named 「%s」", name)
	case strings.Contains(desc, "道具") && name != "":
		return fmt.Sprintf("the referenced prop named 「%s」", name)
	case desc != "":
		return fmt.Sprintf("reference asset %d (%s)", n, desc)
	default:
		return fmt.Sprintf("reference asset %d", n)
	}
}

func h3EnglishStyle(style string) string {
	style = strings.TrimSpace(style)
	if style == "" {
		return ""
	}
	replacements := []struct{ old, new string }{
		{"真人写实", "live-action realistic"}, {"真人", "live-action"}, {"写实", "realistic"},
		{"古风仙侠", "live-action xianxia"}, {"仙侠", "xianxia"}, {"修仙", "xianxia cultivation"},
		{"国风", "Chinese-inspired"}, {"电影感", "cinematic"}, {"二维动画", "2D animation"},
		{"2D动画", "2D animation"}, {"三维动画", "3D animation"}, {"3D国漫", "Chinese 3D animation"},
		{"水彩", "watercolor"}, {"黏土", "claymation"}, {"复古胶片", "vintage film"},
	}
	for _, replacement := range replacements {
		style = strings.ReplaceAll(style, replacement.old, replacement.new)
	}
	for _, r := range style {
		if r >= '\u4e00' && r <= '\u9fff' {
			return "cinematic visual style"
		}
	}
	return strings.Join(strings.Fields(style), " ")
}

func h3VideoSubjects(referenceLines []string) (definitions, retention, subjectRefs []string) {
	for i, line := range referenceLines {
		n := i + 1
		desc := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		if cut := strings.Index(desc, "："); cut >= 0 {
			desc = strings.TrimSpace(desc[cut+len("："):])
		}
		english := englishH3ReferenceDescription(desc, n)
		isCharacter := strings.Contains(line, "角色「") || strings.Contains(line, "角色造型「")
		if isCharacter {
			tag := fmt.Sprintf("<Subject %d>", n)
			definitions = append(definitions, fmt.Sprintf("%s is %s from <Picture %d>.", tag, english, n))
			retention = append(retention, fmt.Sprintf("%s (where explicitly shown): fully_preserved - identity and visible appearance.", tag))
			subjectRefs = append(subjectRefs, tag)
			continue
		}
		switch {
		case strings.Contains(line, "换装参考："):
			// 镜头级换装（ADR-0012）：同一已定义人物的后续外观，不是新 Subject，也不是开场造型。
			name, shot := storyboardCharacterReferenceName(strings.Replace(line, "换装参考：「", "角色「", 1)), ""
			if m := shotOutfitReferenceShotPattern.FindStringSubmatch(line); len(m) == 2 {
				shot = " from [Shot " + m[1] + "] on"
			}
			definitions = append(definitions, fmt.Sprintf("<Picture %d> shows the later outfit of 「%s」%s; it is the same person and face, not a new subject, and not the opening look.", n, name, shot))
		case strings.Contains(line, "场景「") || strings.Contains(line, "环境「"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> establishes the full-frame environment and spatial layout throughout the video: %s.", n, english))
		case strings.Contains(line, "上一镜确认尾帧"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> establishes the full-frame opening composition at 0.00 seconds: %s.", n, english))
		case strings.Contains(line, "当前分镜画面开始帧"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> establishes the exact full-frame opening composition and state at 0.00 seconds.", n))
		case strings.Contains(line, "当前分镜画面关键帧"):
			if timing := regexp.MustCompile(`约 ([0-9]+(?:\.[0-9]+)?) 秒`).FindStringSubmatch(line); len(timing) == 2 {
				definitions = append(definitions, fmt.Sprintf("<Picture %d> guides the composition and action state around %s seconds; this is reference guidance, not a hard temporal frame lock.", n, timing[1]))
			} else {
				definitions = append(definitions, fmt.Sprintf("<Picture %d> provides a generic important-moment full-frame composition and action-state reference; its time is unspecified and it does not define the opening state.", n))
			}
		case strings.Contains(line, "当前分镜画面结束状态参考"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> provides an ending-state reference; use it as guidance rather than a mandatory exact final frame.", n))
		case strings.Contains(line, "当前分镜画面"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> provides a generic important-moment full-frame reference and does not define the opening state.", n))
		case strings.Contains(line, "道具「"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> establishes the referenced prop appearance: %s.", n, english))
		case strings.Contains(line, "场景俯视结构图"):
			definitions = append(definitions, fmt.Sprintf("<Picture %d> is a top-down layout map used only for the relative positions of landmarks; it is not frame content, and the video never shows a top-down view.", n))
		default:
			definitions = append(definitions, fmt.Sprintf("<Picture %d> provides full-frame reference information: %s.", n, english))
		}
	}
	return definitions, retention, subjectRefs
}

var h3SubjectTagPattern = regexp.MustCompile(`<Subject\s+([1-9][0-9]*)>`)

func h3SubjectShotAppearances(body string) map[int][]int {
	visible := map[int][]int{}
	seen := map[int]map[int]bool{}
	matches := h3ShotMarkerPattern.FindAllStringSubmatchIndex(body, -1)
	for i, marker := range matches {
		shotNo, _ := strconv.Atoi(body[marker[2]:marker[3]])
		end := len(body)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		for _, tag := range h3SubjectTagPattern.FindAllStringSubmatch(body[marker[1]:end], -1) {
			n, _ := strconv.Atoi(tag[1])
			if seen[n] == nil {
				seen[n] = map[int]bool{}
			}
			if !seen[n][shotNo] {
				visible[n] = append(visible[n], shotNo)
				seen[n][shotNo] = true
			}
		}
	}
	return visible
}

func h3VisibleRetention(body string, retention []string) []string {
	visible := h3SubjectShotAppearances(body)

	out := make([]string, 0, len(retention))
	for _, line := range retention {
		match := h3SubjectTagPattern.FindStringSubmatch(line)
		if len(match) != 2 {
			continue
		}
		n, _ := strconv.Atoi(match[1])
		details := line
		if cut := strings.Index(line, " - "); cut >= 0 {
			details = line[cut+3:]
		}
		shots := visible[n]
		if len(shots) == 0 {
			continue
		}
		labels := make([]string, len(shots))
		for j, shot := range shots {
			labels[j] = fmt.Sprintf("[Shot %d]", shot)
		}
		out = append(out, fmt.Sprintf("<Subject %d> (appears in %s): fully_preserved - %s", n, strings.Join(labels, ", "), details))
	}
	return out
}

var h3RedundantVisualClausePatterns = []*regexp.Regexp{
	regexp.MustCompile(`[；;]?[^；。]*(?:古风仙侠|温柔细腻|柔美内敛|色调(?:以)?[^；。]*)[^；。]*[。；;]?`),
	regexp.MustCompile(`(?:身着|穿着)[^，,；;。]+[，,]`),
	regexp.MustCompile(`(?:身着|穿着)?(?:红金|淡紫)[^，,；;。]{0,8}宫装[，,]?`),
	regexp.MustCompile(`(?:平缓地|自然地)?唇部(?:自然)?开合[，,；;。]?`),
	regexp.MustCompile(`神情从悲伤转向信任与期待[，,；;。]?`),
}

var h3StandaloneTransitionPattern = regexp.MustCompile(`(?i)(^|[。；;.!?]\s*)(?:cross-?)?(?:dissolve|fade(?:\s+(?:in|out|to\s+black))?|wipe)\s*[，,；;。.]?`)

func compactFinalH3VisualBody(body string) string {
	for _, pattern := range h3RedundantVisualClausePatterns {
		body = pattern.ReplaceAllString(body, "")
	}
	for _, pair := range [][2]string{{"面部线条柔和，", ""}, {"捕捉细微表情变化", ""}, {"勾勒柔和面部线条", ""}, {"勾勒柔和轮廓", ""}, {"作为当前地点的虚化背景环境持续可见", "background remains visible"}} {
		body = strings.ReplaceAll(body, pair[0], pair[1])
	}
	body = regexp.MustCompile(`(?i)\bat\s+MM:SS\.mmm\b`).ReplaceAllString(body, "")
	body = regexp.MustCompile(`(\[Shot\s+[0-9]+\]\s+At\s+[0-9]{2}:[0-9]{2}\.[0-9]{3},)\s*0\s*,`).ReplaceAllString(body, "$1")
	body = regexp.MustCompile(`(?i)\b(?:she|he|they)\s+says\s+hand\s+releasing\b`).ReplaceAllString(body, "her hand releases")
	body = regexp.MustCompile(`(?i)\b(?:dialogue|voice)\s+continues?\s+off-screen\s+with\s*[;,.]?`).ReplaceAllString(body, "")
	body = regexp.MustCompile(`(?i)\bshot\s+(?:dissolves?|fades?|wipes?)[^.]*\.`).ReplaceAllString(body, "")
	body = regexp.MustCompile(`(?i)dialogue mouth movement[^.;]*[.;]?|\btransition\s*\.`).ReplaceAllString(body, "")
	// Remove only standalone editing-transition metadata. In-shot physics such as
	// "the light fades" or "wipes her tears" are executable visual facts.
	body = h3StandaloneTransitionPattern.ReplaceAllString(body, "$1")
	body = regexp.MustCompile(`(?i)\b(?:cross-?)?(?:dissolve|fade|wipe)\s+transition\b[，,；;。.]?`).ReplaceAllString(body, "")
	body = regexp.MustCompile(`[；;]{2,}`).ReplaceAllString(body, "；")
	body = strings.ReplaceAll(body, "；。", "。")
	body = regexp.MustCompile(`[，,]\s*[。；;]`).ReplaceAllString(body, "。")
	body = regexp.MustCompile(`\s{2,}`).ReplaceAllString(body, " ")
	return strings.TrimSpace(body)
}

func bindEnvironmentSubjectsToShots(body string, referenceLines []string) string {
	// Environment, prop and keyframe pictures constrain the full-frame scene. They are
	// never H3 Subjects and must not be made "visible" as a second object or inset panel.
	for i, line := range referenceLines {
		n := i + 1
		tag := fmt.Sprintf("<Subject %d>", n)
		switch {
		case strings.Contains(line, "场景「") || strings.Contains(line, "环境「"):
			body = strings.ReplaceAll(body, tag+" remains visible in the background.", "")
			body = strings.ReplaceAll(body, tag, fmt.Sprintf("the environment established by <Picture %d>", n))
		case strings.Contains(line, "上一镜确认尾帧") || strings.Contains(line, "当前分镜画面"):
			body = strings.ReplaceAll(body, tag+" remains visible in the background.", "")
			body = strings.ReplaceAll(body, tag, fmt.Sprintf("the full-frame state established by <Picture %d>", n))
		case strings.Contains(line, "道具「"):
			body = strings.ReplaceAll(body, tag, fmt.Sprintf("the prop shown in <Picture %d>", n))
		}
	}
	body = regexp.MustCompile(`\s{2,}`).ReplaceAllString(body, " ")
	return strings.TrimSpace(body)
}

func buildMiniMaxH3RefPrompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue, referenceLines []string) string {
	dubs = withSceneDialogueTiming(sc, dubs)
	definitions, retention, _ := h3VideoSubjects(referenceLines)
	if suggestedUnstructuredH3ShotCount(sc.Content, normalizeSceneDuration(sc.Duration)) > 1 {
		for i := range definitions {
			definitions[i] = strings.ReplaceAll(definitions[i], "the storyboard composition and action-state reference", "a loose composition reference only; its completed clothing and action state do not define the opening state")
			definitions[i] = strings.ReplaceAll(definitions[i], "establishes the full-frame storyboard composition and action state", "provides a loose full-frame composition reference; its completed clothing and action state do not define the opening state")
		}
	}
	body := canonicalVideoAction(sc.VideoPrompt, referenceLines)
	if body == "" {
		body = defaultSceneVideoAction(sc)
	}
	body = strings.TrimSpace(strings.TrimPrefix(body, "[Shot 1]"))
	body = useSubjectTags(body, referenceLines)
	body = "[Shot 1] " + body
	style := ""
	if p != nil {
		style = strings.TrimSpace(p.Style)
	}
	if style = h3EnglishStyle(style); style != "" {
		body = strings.Replace(body, "[Shot 1]", "The target video uses a "+style+" style.\n[Shot 1]", 1)
	}
	originalBody := body
	body = stripStructuredDialogueFromAction(body, dubs)
	// Speech cleanup can introduce a visible-performance phrase after the AI/Shot cleanup.
	// Resolve visual contradictions again at the final assembly boundary.
	body = resolveH3VisualConflicts(body)
	body = compactFinalH3VisualBody(body)
	body = bindEnvironmentSubjectsToShots(body, referenceLines)
	for _, line := range referenceLines {
		if strings.Contains(line, "上一镜确认尾帧") {
			startPicture := openingPictureTag([]string{line})
			body = "[Shot 1] The target video begins from " + startPicture + " as its exact 0.00-second first frame, not as a loose visual reference. Preserve its composition, subject positions, poses, clothing, and scene state before the action develops forward. " + strings.TrimSpace(strings.TrimPrefix(body, "[Shot 1]"))
			break
		}
	}
	validDialogues := validSceneDialogues(dubs)
	soundscape := h3SoundscapeContractForDialogues(validDialogues)
	body, _ = reconcileExistingH3Dialogue(originalBody, body, validDialogues, referenceLines)
	body = appendStructuredDialogue(body, validDialogues, referenceLines)
	// Keep every submitted Picture binding in subject_definitions. A storyboard or
	// identity anchor may constrain the opening even when its Subject tag is not
	// repeated in the action prose. Retention remains limited to visible subjects.
	retention = h3VisibleRetention(body, retention)
	return "subject_definitions:\n" + strings.Join(definitions, "\n") +
		"\n\nsummary:\n[reference generation] Generate a " + fmt.Sprintf("%.0f", normalizeSceneDuration(sc.Duration)) + "-second video from the defined references and shot timeline as one continuous full-frame scene." +
		"\n\nretention_analysis:\n" + strings.Join(retention, "\n") +
		"\n\ndetailed_description:\n" + body +
		"\n\noverall_soundscape:\n" + soundscape +
		"\n\nnon_diegetic_music:\n" + h3NoMusicContract()
}

func buildMiniMaxH3Prompt(sc *models.Scene, p *models.Project, dubs []models.Dialogue) string {
	charStr := strings.TrimSpace(sc.Characters)
	locStr := strings.TrimSpace(sc.LocationName)
	propStr := strings.TrimSpace(sc.Props)
	styleStr := ""
	if p != nil {
		styleStr = strings.TrimSpace(p.Style)
	}

	var buf strings.Builder
	// subject_definitions：首帧是唯一视觉基准，角色/场景/道具均以此为锚点
	buf.WriteString("subject_definitions:\n")
	buf.WriteString("输入首帧是当前镜头的唯一视觉基准。")
	if charStr != "" {
		buf.WriteString(" 人物身份、服装、体态和表情均以输入首帧为准：")
		buf.WriteString(" " + charStr + "。")
	}
	if locStr != "" {
		buf.WriteString(" 场景空间与陈设以输入首帧为准：")
		buf.WriteString(" " + locStr + "。")
	}
	if propStr != "" {
		buf.WriteString(" 道具形态与位置以输入首帧为准：")
		buf.WriteString(" " + propStr + "。")
	}
	if styleStr != "" {
		buf.WriteString(" 视觉风格：")
		buf.WriteString(" " + styleStr + "。")
	}
	buf.WriteString("\n\n")

	// summary
	buf.WriteString("summary:\n")
	buf.WriteString("[video continuation] ")
	buf.WriteString("在约")
	buf.WriteString(fmt.Sprintf("%.0f", normalizeSceneDuration(sc.Duration)))
	buf.WriteString("秒内，")
	buf.WriteString(strings.TrimSpace(sc.Content))
	buf.WriteString("\n\n")

	// retention_analysis
	buf.WriteString("retention_analysis:\n")
	buf.WriteString("输入首帧中的人物面部、服装比例、身体朝向、空间位置、场景结构、道具形态和光线方向必须持续保持。")
	buf.WriteString(" 禁止人物换装、变形、瞬移或增减。")
	buf.WriteString(" 禁止新增未在首帧中出现的人物、场景或道具。 NO text, subtitles, captions, speech bubbles, watermarks, logos, UI, or written characters.")
	buf.WriteString("\n\n")

	// detailed_description：用户可编辑正文；系统壳和首帧约束不可被覆盖。
	buf.WriteString("detailed_description:\n")
	buf.WriteString("[Shot 1] 首先严格保持输入首帧构图、人物位置、服装、道具与场景布局。短暂静止后开始运动。 ")
	body := stripH3DialogueTags(normalizeVideoActionPrompt(sc.VideoPrompt))
	if body == "" {
		body = defaultSceneVideoAction(sc)
	}
	buf.WriteString(body)
	buf.WriteString("。摄影机运动必须写明类型、幅度和速度，且全程只使用一种连续运镜。\n\n")

	// overall_soundscape：结构化 Dialogue 是唯一对白事实来源。
	buf.WriteString("overall_soundscape:\n")
	validDialogues := validSceneDialogues(dubs)
	if len(validDialogues) > 0 {
		speakerIDs := dialogueSpeakerIDs(validDialogues)
		for i, d := range validDialogues {
			speaker := strings.TrimSpace(d.Character)
			if speaker == "" {
				speaker = fmt.Sprintf("The narrator (S%d)", speakerIDs[i])
			} else {
				speaker += fmt.Sprintf(" (S%d)", speakerIDs[i])
			}
			buf.WriteString(speaker + " speaks once with clear articulation, <d>[Chinese] " + strings.TrimSpace(d.Text) + "</d>. The speaker then closes their mouth. ")
		}
		buf.WriteString(" " + h3SoundscapeContract(true))
	} else {
		buf.WriteString(h3SoundscapeContract(false))
	}
	buf.WriteString("\n\n")

	// non_diegetic_music
	buf.WriteString("non_diegetic_music:\n")
	buf.WriteString(h3NoMusicContract())

	return buf.String()
}

// ValidateVideoPrompt 检查用户编辑的 detailed_description 是否符合 H3 契约。
// 返回问题列表，空列表表示通过校验。
var officialH3LaterShotPattern = regexp.MustCompile(`\[Shot\s+([2-9][0-9]*)\]\s+At\s+([0-9]{2}):([0-9]{2})\.([0-9]{3}),`)

func isH3VideoPromptTemplate(template string) bool {
	switch template {
	case "minimax_h3_t2v", "minimax_h3_i2v", "minimax_h3_first_last", "minimax_h3_ref2v", "minimax_h3_ref2v_single", h3CombatRef2VTemplate, h3AudioDrivenRef2VTemplate, h3AudioDrivenT8EnhancedTemplate, h3VideoThenAudioMuxTemplate, h3SolarRendererTemplate:
		return true
	default:
		return false
	}
}

func validateGeneratedH3Prompt(prompt, template string, duration float64) []string {
	var issues []string
	text := strings.TrimSpace(prompt)
	detail := h3PromptSection(text, "detailed_description:")
	if detail == "" {
		detail = h3IntegratedDescription(text)
	}
	// Accept semantically equivalent user/model marker spelling before formal
	// validation (AT/At, 2- or 3-digit fractions, optional comma/spacing).
	detail = normalizeUserH3ShotMarkers(detail)
	if duplicate := duplicateH3ShotNumbers(detail); len(duplicate) > 0 {
		issues = append(issues, fmt.Sprintf("Shot %d 重复", duplicate[0]))
	}
	if regexp.MustCompile(`\[Shot\s+[0-9]+\s*\|`).MatchString(detail) {
		issues = append(issues, "Shot时间范围格式不符合官方文档")
	}
	if strings.Contains(detail, "[Shot 1] At ") {
		issues = append(issues, "Shot 1不得带时间戳")
	}
	official := map[int][]string{}
	for _, match := range officialH3LaterShotPattern.FindAllStringSubmatch(detail, -1) {
		if len(match) == 5 {
			n, _ := strconv.Atoi(match[1])
			official[n] = match
		}
	}
	previous := 0.0
	for _, marker := range h3ShotMarkerPattern.FindAllStringSubmatch(detail, -1) {
		if len(marker) != 2 {
			continue
		}
		n, _ := strconv.Atoi(marker[1])
		if n == 1 {
			continue
		}
		match := official[n]
		if len(match) != 5 {
			issues = append(issues, fmt.Sprintf("Shot %d缺少官方At MM:SS.mmm切入时间", n))
			continue
		}
		minutes, _ := strconv.Atoi(match[2])
		seconds, _ := strconv.Atoi(match[3])
		millis, _ := strconv.Atoi(match[4])
		at := float64(minutes*60+seconds) + float64(millis)/1000
		if at <= previous || at >= duration {
			issues = append(issues, fmt.Sprintf("Shot %d切入时间必须严格递增且小于视频时长", n))
		}
		previous = at
	}
	if h3VisualDraftResiduePattern.MatchString(stripPromptDialogueNarration(detail)) {
		issues = append(issues, "detailed_description仍包含未替换时间占位符、转场元数据或发声模板残片")
	}
	for _, name := range characterNamesFromReferenceLines(text) {
		if strings.Contains(detail, name) {
			issues = append(issues, "detailed_description 仍残留角色名“"+name+"”，必须替换为对应 <Subject N>")
		}
	}
	if isH3Ref2VTemplate(template) {
		for _, heading := range []string{"subject_definitions:", "summary:", "retention_analysis:", "detailed_description:", "overall_soundscape:", "non_diegetic_music:"} {
			if strings.Count(text, heading) != 1 {
				issues = append(issues, heading+" 必须且只能出现一次")
			}
		}
	}
	return issues
}

func ValidateFullH3Prompt(prompt string) []string {
	text := strings.TrimSpace(prompt)
	if text == "" {
		return []string{"完整提示词不能为空"}
	}
	if len([]rune(text)) > 20000 {
		return []string{"完整提示词不能超过 20000 字"}
	}
	// 推荐的 Ref2VA 六段格式由生成器提供；人工编辑内容不再因标题数量、顺序、
	// Shot 标签或固定措辞被拒绝。引用与真实上传图片的匹配单独校验。
	return nil
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func ValidateFullH3PromptForReferences(prompt string, referenceLines []string) []string {
	issues := ValidateFullH3Prompt(prompt)
	// Ref2VA 中分镜图只是可选参考，不是强制首帧；校验提示词中的每一个
	// Picture/Subject 编号都落在实际上传范围内，不能只检查 1–9 的历史范围。
	for _, match := range regexp.MustCompile(`<(?:Picture|Subject)\s+([0-9]+)>`).FindAllStringSubmatch(prompt, -1) {
		if len(match) != 2 {
			continue
		}
		n, _ := strconv.Atoi(match[1])
		if n < 1 || n > len(referenceLines) {
			issues = append(issues, fmt.Sprintf("引用了未上传的 Picture/Subject %d", n))
		}
	}
	return uniqueStrings(issues)
}

func validateH3ListenerSubjectBindings(shots []models.Shot, referenceLines []string) []string {
	var issues []string
	for _, shot := range shots {
		if shot.SpeechPresentation != models.ShotSpeechPresentationListenerCarry {
			continue
		}
		listener := strings.TrimSpace(shot.ListenerCharacter)
		if listener == "" {
			issues = append(issues, fmt.Sprintf("Shot %d的闭口听者未填写listener_character", shot.Order))
			continue
		}
		tag := characterSubjectTagByName(listener, referenceLines)
		if !isCharacterSubjectTag(tag, referenceLines) {
			issues = append(issues, fmt.Sprintf("Shot %d的闭口听者“%s”没有对应的角色参考图Subject绑定", shot.Order, listener))
		}
	}
	return uniqueStrings(issues)
}

func validateFinalH3Submission(prompt, template string, duration float64, referenceLines []string, dubs []models.Dialogue, shots ...[]models.Shot) []string {
	issues := validateGeneratedH3Prompt(prompt, template, duration)
	if isH3Ref2VTemplate(template) {
		issues = append(issues, ValidateFullH3PromptForReferences(prompt, referenceLines)...)
		if len(shots) > 0 {
			issues = append(issues, validateH3ListenerSubjectBindings(shots[0], referenceLines)...)
		}
		if !videoAudioContractMatches(prompt, dubs) {
			issues = append(issues, "声音契约与结构化Dialogue或禁配乐规则不一致")
		}
	}
	return uniqueStrings(issues)
}

func ValidateVideoPrompt(detailText, charStr, locStr, propStr string) []string {
	_ = charStr
	_ = locStr
	_ = propStr
	text := strings.TrimSpace(detailText)
	if text == "" {
		return nil // 清空表示恢复系统自动生成
	}
	var issues []string
	for _, kw := range []string{"请确认", "请回复", "请上传", "请选择", "please confirm", "please reply", "```"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(kw)) {
			issues = append(issues, "请移除无关交互或格式标记："+kw)
		}
	}
	// 用户只编辑动作正文，不能覆盖由系统维护的 H3 契约段。
	for _, heading := range []string{"subject_definitions:", "summary:", "retention_analysis:", "detailed_description:", "overall_soundscape:", "non_diegetic_music:"} {
		if strings.Contains(strings.ToLower(text), heading) {
			issues = append(issues, "这里只填写动作正文，请移除固定字段："+heading)
		}
	}
	if len([]rune(text)) > 4000 {
		issues = append(issues, "视频动作提示词不能超过 4000 字")
	}
	return issues
}

func (s *ProjectService) sceneVideoContinuityReferences(sc *models.Scene, pid string) ([]FileMeta, []string, *models.SceneContinuity) {
	refs, lines, cfg := s.sceneVideoContinuityBaseReferences(sc, pid)
	// The experimental top-view map is optional: it only fills a free slot and never displaces
	// a character, look, location, prop, storyboard or tail-frame reference.
	if image, ok := s.sceneTopviewReference(sc); ok && len(refs) < maxSceneReferenceImages {
		refs = append(refs, FileMeta{TaskID: pid, Name: image})
		lines = append(lines, fmt.Sprintf("- <Picture %d>：%s", len(refs), topviewReferenceLine))
	}
	return refs, lines, cfg
}

func (s *ProjectService) sceneVideoContinuityBaseReferences(sc *models.Scene, pid string) ([]FileMeta, []string, *models.SceneContinuity) {
	refs, lines := s.sceneVideoReferenceFiles(sc, pid)
	if s.continuity == nil {
		return refs, lines, nil
	}
	cfg, err := s.continuity.Get(sc.ProjectID, sc.ID)
	if err != nil || cfg == nil || cfg.Status != "ready" || cfg.SelectedFrame == nil || cfg.Mode != models.ContinuityModeContinue {
		return refs, lines, cfg
	}
	// Continue 模式下，当前分镜图与上一镜尾帧互斥：保留人物、造型、场景和道具参考，
	// 但用上一镜选定尾帧替换当前分镜图，避免两张完整构图竞争起始画面。
	// 白模/线稿占用同一槽位，但只约束几何，不再是开始画面。
	frameFile, frameDesc := cfg.SelectedFrame.ImageFile, "上一镜确认尾帧（本镜 0.00 秒唯一开始画面）"
	if desc, ok := continuityReferenceFormLines[cfg.ReferenceForm]; ok {
		derived, err := s.continuity.DerivedReference(cfg.SelectedFrame, cfg.ReferenceForm)
		if err != nil || derived == nil {
			// PrepareScene blocks submission in this state; previews simply omit the frame.
			return refs, lines, cfg
		}
		frameFile, frameDesc = derived.ImageFile, desc
	} else if cfg.ReferenceForm == FrameReferenceHD {
		// The upscaled frame is the same picture at higher resolution, so it keeps the
		// opening-frame description.
		derived, err := s.continuity.DerivedReference(cfg.SelectedFrame, FrameReferenceHD)
		if err != nil || derived == nil {
			return refs, lines, cfg
		}
		frameFile = derived.ImageFile
	}
	replacedStoryboard := false
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "当前分镜") {
			refs[i] = FileMeta{TaskID: pid, Name: frameFile}
			lines[i] = fmt.Sprintf("- <Picture %d>：%s", i+1, frameDesc)
			replacedStoryboard = true
			break
		}
	}
	if !replacedStoryboard && len(refs) < maxSceneReferenceImages {
		refs = append(refs, FileMeta{TaskID: pid, Name: frameFile})
		lines = append(lines, fmt.Sprintf("- <Picture %d>：%s", len(refs), frameDesc))
	}
	for i, line := range lines {
		description := strings.TrimSpace(line)
		if parts := strings.SplitN(description, "：", 2); len(parts) == 2 {
			description = strings.TrimSpace(parts[1])
		}
		lines[i] = fmt.Sprintf("- <Picture %d>：%s", i+1, description)
	}
	return refs, lines, cfg
}

func (s *ProjectService) sceneVideoReferenceWarning(sc *models.Scene, actual int) string {
	desired := 1 // current storyboard frame
	if selected, explicit := parseSceneReferences(sc); explicit {
		desired = 1
		for _, ref := range selected {
			if ref.UseH3 && s.sceneReferenceIsRelevant(sc, ref) {
				desired++
			}
		}
	} else {
		desired += len(s.sceneCharacterPortraits(sc)) + len(s.sceneCharacterOutfits(sc)) + len(s.sceneMatchedAssets(sc))
	}
	if desired > actual {
		return fmt.Sprintf("参考图上限为 %d 张，本镜候选 %d 张，实际提交 %d 张；系统按人物、造型、场景、道具优先级取舍", maxSceneReferenceImages, desired, actual)
	}
	return ""
}

func storyboardVideoRole(sc *models.Scene) string {
	if sc == nil || strings.TrimSpace(sc.StoryboardVideoRole) == "" {
		return "keyframe"
	}
	return strings.TrimSpace(sc.StoryboardVideoRole)
}

func (s *ProjectService) sceneVideoReferenceFiles(sc *models.Scene, pid string) ([]FileMeta, []string) {
	// 用户验证的业务顺序：人物/造型在前，场景/道具随后，当前分镜图最后。
	// H3不依赖图片权重顺序；这里保持稳定顺序以确保 Picture/Subject 编号可读且不漂移。
	refs := []FileMeta{}
	lines := []string{}
	appendStoryboard := func() {
		role := storyboardVideoRole(sc)
		if role == "none" || sc.ImageFile == "" || len(refs) >= maxSceneReferenceImages {
			return
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: sc.ImageFile})
		description := "当前分镜画面关键帧（通用重要时刻的构图与动作状态参考，不是开始画面）"
		switch role {
		case "start":
			description = "当前分镜画面开始帧（本镜 0.00 秒开始画面）"
		case "end":
			description = "当前分镜画面结束状态参考（不是硬性最后一帧）"
		case "keyframe":
			if sc.StoryboardVideoTime != nil {
				description = fmt.Sprintf("当前分镜画面关键帧（约 %.2f 秒的重要时刻状态建议，不是开始画面）", *sc.StoryboardVideoTime)
			}
		}
		lines = append(lines, fmt.Sprintf("- <Picture %d>：%s", len(refs), description))
	}
	if selected, selectedLines, explicit := s.selectedSceneReferenceFiles(sc, "h3"); explicit {
		// 顺序已由 selectedSceneReferenceFiles 统一确定，这里必须原样消费。
		// 分镜图提示词与视频提示词共用同一套 <Picture N> 编号，视频侧一旦再按
		// 出场顺序重排，同一个 <Picture 2> 就会在两份提示词里指向不同的人物。
		for i := range selected {
			if i >= len(selectedLines) || len(refs) >= maxSceneReferenceImages-1 {
				break
			}
			refs = append(refs, selected[i])
			description := strings.TrimSpace(selectedLines[i])
			if parts := strings.SplitN(description, "：", 2); len(parts) == 2 {
				description = strings.TrimSpace(parts[1])
			}
			lines = append(lines, fmt.Sprintf("- <Picture %d>：%s", len(refs), description))
		}
		refs, lines = s.appendShotOutfitReferences(sc, pid, refs, lines, maxSceneReferenceImages-1)
		appendStoryboard()
		return refs, lines
	}
	selectedOutfits := s.sceneOutfitsByCharacter(sc)
	for _, ch := range s.sceneCharacterPortraits(sc) {
		if _, selected := selectedOutfits[ch.ID]; selected {
			continue
		}
		if len(refs) >= maxSceneReferenceImages-1 {
			break
		}
		name, kind := ch.Sheet, "四视图"
		if name == "" {
			name, kind = ch.Portrait, "定妆照"
		}
		if name == "" {
			continue
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, characterReferenceLine(len(refs), ch.Name, kind, s.confirmedCharacterAliases(sc.ProjectID, ch.Name)))
	}
	visibleCanonical := s.canonicalCharacterNames(sc.ProjectID, visibleSceneCharacterNames(sc))
	for _, outfit := range s.sceneCharacterOutfits(sc) {
		if outfit.Character != nil {
			matched := false
			for _, canonical := range visibleCanonical {
				if canonical == outfit.Character.Name {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if len(refs) >= maxSceneReferenceImages-1 {
			break
		}
		name, kind := outfit.Sheet, "套装四视图"
		if name == "" {
			name, kind = outfit.Image, "竖版套装图"
		}
		if name == "" {
			continue
		}
		charName := "角色"
		if outfit.Character != nil {
			charName = outfit.Character.Name
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, characterReferenceLine(len(refs), charName, "造型套装「"+outfit.Name+"」"+kind, s.confirmedCharacterAliases(sc.ProjectID, charName)))
	}
	for _, a := range s.sceneMatchedAssets(sc) {
		if len(refs) >= maxSceneReferenceImages-1 {
			break
		}
		name, kind := a.Image, "参考图"
		if a.Kind == AssetKindProp && a.Sheet != "" {
			name, kind = a.Sheet, "四视图"
		}
		if name == "" {
			continue
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, fmt.Sprintf("- <Picture %d>：%s「%s」%s", len(refs), AssetKindLabel(a.Kind), a.Name, kind))
	}
	refs, lines = s.appendShotOutfitReferences(sc, pid, refs, lines, maxSceneReferenceImages-1)
	appendStoryboard()
	return refs, lines
}

// rebalanceScriptDurations sizes each scene by its content load (natural speech plus
// silent action beats) and treats the episode target as a soft minimum. Extra time goes
// to scenes in proportion to their load, but a sparse scene is never stretched past
// sceneStretchFactor of its load; when the content cannot fill the target the shortfall
// is accepted and false is returned. A scene never drops below its natural dialogue floor.
func rebalanceScriptDurations(res *scriptResult, target float64) bool {
	if res == nil || len(res.Scenes) == 0 || target <= 0 {
		return false
	}
	n := len(res.Scenes)
	floors, loads, ceilings, values := make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	total := 0.0
	for i, scene := range res.Scenes {
		floors[i] = sceneDialogueDurationFloor(scene)
		speech := math.Max(scriptDialoguesMinDuration(scene.Dialogues), scene.MinDuration)
		load, authored := sceneContentLoad(scene.Content, speech)
		// Action beats alone never push a scene past one H3 shot (an overloaded scene is
		// flagged for review instead); only whole speech or an authored timeline may.
		limit := math.Max(maxSceneVideoDuration, floors[i])
		if authored {
			limit = math.Max(limit, math.Min(load, maxLongSceneVideoDuration))
		}
		loads[i] = math.Min(math.Max(load, floors[i]), limit)
		ceilings[i] = loads[i]
		if !authored {
			ceilings[i] = math.Min(math.Max(loads[i]*sceneStretchFactor, minSceneStretchCeiling), limit)
		}
		// The model's duration is a hint inside [load, ceiling], not a weight for padding.
		values[i] = math.Min(math.Max(normalizeSceneDuration(scene.Duration), loads[i]), ceilings[i])
		total += values[i]
	}
	if total < target {
		remaining := target - total
		active := make(map[int]bool, n)
		for i := range values {
			if values[i] < ceilings[i] {
				active[i] = true
			}
		}
		for len(active) > 0 && remaining > 1e-9 {
			weightTotal := 0.0
			for i := range active {
				weightTotal += loads[i]
			}
			changed := false
			for i := range active {
				if values[i]+remaining*loads[i]/weightTotal >= ceilings[i] {
					remaining -= ceilings[i] - values[i]
					values[i], changed = ceilings[i], true
					delete(active, i)
				}
			}
			if !changed {
				for i := range active {
					values[i] += remaining * loads[i] / weightTotal
				}
				remaining = 0
			}
		}
	}
	// Round to tenths, then put rounding residue on the last scene without breaking bounds.
	total = 0.0
	for i := range values {
		values[i] = math.Round(values[i]*10) / 10
		total += values[i]
	}
	reached := total >= target-0.05
	if delta := math.Round((target-total)*10) / 10; math.Abs(delta) >= 0.05 && math.Abs(delta) <= 0.5 {
		for i := len(values) - 1; i >= 0; i-- {
			if adjusted := values[i] + delta; adjusted >= floors[i] && adjusted <= math.Max(ceilings[i], values[i]) {
				values[i], reached = adjusted, true
				break
			}
		}
	}
	for i := range res.Scenes {
		res.Scenes[i].Duration = values[i]
	}
	return reached
}

func validateScriptResult(res *scriptResult, targets ...any) error {
	if strings.TrimSpace(res.Script) == "" {
		return fmt.Errorf("缺少完整剧本正文")
	}
	if strings.TrimSpace(res.VisualBible) == "" {
		return fmt.Errorf("缺少角色与画风视觉基准")
	}
	// 时长与镜头数都只是参考：场景数随剧情发展，内容凑不够目标时长也不强求。
	// 单场景时长已由 rebalanceScriptDurations 按内容负载限制，不会退化成少量超长镜头。
	_ = targets
	if len(res.Scenes) == 0 {
		return fmt.Errorf("缺少分镜场景")
	}
	for i, sc := range res.Scenes {
		if strings.TrimSpace(sc.Content) == "" || strings.TrimSpace(sc.ImagePrompt) == "" {
			return fmt.Errorf("场景 %d 缺少视频或画面提示词", i+1)
		}
		if sc.Duration < minSceneVideoDuration || sc.Duration > maxLongSceneVideoDuration {
			return fmt.Errorf("场景 %d 时长必须为 %.0f~%.0f 秒", i+1, minSceneVideoDuration, maxLongSceneVideoDuration)
		}
	}
	return nil
}

// escapeJSONControlCharsInStrings 只转义 JSON 字符串内部的原始控制字符。
// llama.cpp 小模型常在长剧本字符串中直接输出换行，标准 JSON 要求写成 \\n。
func escapeJSONControlCharsInStrings(data []byte) []byte {
	out := make([]byte, 0, len(data)+32)
	inString, escaped := false, false
	for _, b := range data {
		if !inString {
			out = append(out, b)
			if b == '"' {
				inString = true
			}
			continue
		}
		if escaped {
			out = append(out, b)
			escaped = false
			continue
		}
		switch b {
		case '\\':
			out = append(out, b)
			escaped = true
		case '"':
			out = append(out, b)
			inString = false
		case '\n':
			out = append(out, '\\', 'n')
		case '\r':
			out = append(out, '\\', 'r')
		case '\t':
			out = append(out, '\\', 't')
		default:
			if b < 0x20 {
				out = append(out, []byte(fmt.Sprintf("\\u%04x", b))...)
			} else {
				out = append(out, b)
			}
		}
	}
	return out
}

// removeStrayTextAfterJSONValue 删除模型偶发追加在完整 JSON 值与逗号/括号之间的游离文字。
// 例如角色名中的字可能被错误复制到字符串、数组或数字值之后："雷"雷、[]舒、5秒。
// 仅按标准解析器给出的错误位置处理，并要求游离段后紧邻结构分隔符。
func isJSONValueEnd(b byte) bool {
	return b == '"' || b == '}' || b == ']' || b == 'e' || b == 'l' || (b >= '0' && b <= '9')
}

func removeStrayTextAfterJSONValue(data []byte, parseErr error) ([]byte, bool) {
	var syntaxErr *json.SyntaxError
	if !errors.As(parseErr, &syntaxErr) || syntaxErr.Offset <= 0 {
		return data, false
	}
	errorAt := int(syntaxErr.Offset) - 1
	if errorAt < 0 || errorAt >= len(data) {
		return data, false
	}
	// Offset can point inside a multi-byte rune. Find its first byte without
	// inspecting the rune itself; names and all other Unicode text are equivalent.
	start := errorAt
	for start > 0 && data[start]&0xc0 == 0x80 {
		start--
	}
	previous := start - 1
	for previous >= 0 && (data[previous] == ' ' || data[previous] == '\n' || data[previous] == '\r' || data[previous] == '\t') {
		previous--
	}
	if previous < 0 || !isJSONValueEnd(data[previous]) {
		return data, false
	}
	end := start
	for end < len(data) && data[end] != ',' && data[end] != '}' && data[end] != ']' {
		// 出现新的 JSON 结构符号说明不是单纯的游离文字，拒绝自动删除。
		if data[end] == '"' || data[end] == ':' || data[end] == '{' || data[end] == '[' {
			return data, false
		}
		end++
	}
	if end == start || end >= len(data) {
		return data, false
	}
	cleaned := make([]byte, 0, len(data)-(end-start))
	cleaned = append(cleaned, data[:start]...)
	cleaned = append(cleaned, data[end:]...)
	return cleaned, true
}

var scriptScalarStringFields = map[string]bool{
	"script": true, "visual_bible": true,
}

var scriptSceneScalarStringFields = map[string]bool{
	"title": true, "content": true, "image_prompt": true, "location": true,
	"visual_type": true, "mega_type": true,
}

var scriptDialogueScalarStringFields = map[string]bool{
	"character": true, "speech_type": true, "text": true,
}

// normalizeKnownStringList accepts the narrow schema drift repeatedly produced by
// text models for []string fields: an element may be {"name":"柳乐儿"} instead of
// "柳乐儿". Only explicitly named identity keys are accepted. Unknown objects,
// booleans and numbers remain untouched so strict json.Unmarshal still rejects them.
func normalizeKnownStringList(value any, keys ...string) (any, bool) {
	items, ok := value.([]any)
	if !ok {
		return value, false
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	changed := false
	for _, item := range items {
		text := ""
		switch typed := item.(type) {
		case string:
			text = strings.TrimSpace(typed)
		case map[string]any:
			for _, key := range keys {
				candidate, exists := typed[key]
				if !exists {
					continue
				}
				stringValue, valid := candidate.(string)
				if !valid || strings.TrimSpace(stringValue) == "" {
					return value, false
				}
				text = strings.TrimSpace(stringValue)
				changed = true
				break
			}
			if text == "" {
				return value, false
			}
		default:
			return value, false
		}
		if text == "" || seen[text] {
			if text == "" {
				changed = true
			} else {
				changed = true
			}
			continue
		}
		seen[text] = true
		out = append(out, text)
	}
	if !changed {
		return value, false
	}
	return out, true
}

func normalizeScriptScalarStrings(data []byte) ([]byte, bool) {
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return data, false
	}
	normalizeFields := func(object map[string]any, fields map[string]bool) {
		for field := range fields {
			value, exists := object[field]
			if !exists || value == nil {
				continue
			}
			if _, ok := value.(string); !ok {
				object[field] = profileValueText(value)
			}
		}
	}
	normalizeFields(root, scriptScalarStringFields)
	if scenes, ok := root["scenes"].([]any); ok {
		for _, rawScene := range scenes {
			scene, ok := rawScene.(map[string]any)
			if !ok {
				continue
			}
			normalizeFields(scene, scriptSceneScalarStringFields)
			// Known []string fields may drift to arrays of small identity objects.
			// Normalize only the authoritative name key for each field; arbitrary
			// structures remain invalid and are rejected by strict decoding below.
			for _, field := range []string{"characters", "visible_characters", "voice_characters", "mentioned_characters"} {
				if value, exists := scene[field]; exists {
					if normalized, changed := normalizeKnownStringList(value, "name", "character", "canonical_name", "role_name"); changed {
						scene[field] = normalized
					}
				}
			}
			if value, exists := scene["props"]; exists {
				if normalized, changed := normalizeKnownStringList(value, "name", "prop_name", "asset_name"); changed {
					scene["props"] = normalized
				}
			}
			if dialogues, ok := scene["dialogues"].([]any); ok {
				for _, rawDialogue := range dialogues {
					if dialogue, ok := rawDialogue.(map[string]any); ok {
						normalizeFields(dialogue, scriptDialogueScalarStringFields)
					}
				}
			}
		}
	}
	normalized, err := json.Marshal(root)
	if err != nil {
		return data, false
	}
	return normalized, true
}

// parseScriptJSON 从模型输出中提取 JSON（剥离 markdown 代码块与前后杂文）
func parseScriptJSON(raw string) (*scriptResult, error) {
	text := strings.TrimSpace(raw)
	// 剥离 ```json ... ``` 包裹
	if i := strings.Index(text, "```"); i >= 0 {
		rest := text[i+3:]
		if j := strings.Index(rest, "\n"); j >= 0 {
			rest = rest[j+1:]
		}
		if k := strings.LastIndex(rest, "```"); k >= 0 {
			rest = rest[:k]
		}
		text = strings.TrimSpace(rest)
	}
	// 取第一个 { 到最后一个 }
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("输出中未找到 JSON 对象")
	}
	data := escapeJSONControlCharsInStrings([]byte(text[start : end+1]))
	var res scriptResult
	var parseErr, originalParseErr error
	usedCleanup := false
	for attempt := 0; attempt < 8; attempt++ {
		if normalized, ok := normalizeScriptScalarStrings(data); ok {
			data = normalized
		}
		parseErr = json.Unmarshal(data, &res)
		if attempt == 0 {
			originalParseErr = parseErr
		}
		if parseErr == nil {
			break
		}
		cleaned, ok := removeStrayTextAfterJSONValue(data, parseErr)
		if !ok {
			return nil, parseErr
		}
		data = cleaned
		usedCleanup = true
	}
	if parseErr != nil {
		return nil, parseErr
	}
	// If cleanup only made a truncated object parseable, keep the original syntax
	// failure so generateScriptCore asks the model to reconstruct the full schema.
	if usedCleanup && len(res.Scenes) == 0 && originalParseErr != nil {
		return nil, originalParseErr
	}
	if res.Script == "" && len(res.Scenes) == 0 {
		return nil, fmt.Errorf("JSON 中缺少 script/scenes 字段")
	}
	return &res, nil
}

// ---------- 角色资产（Character Bible） ----------
//
// 把角色从创作方案文本提升为独立资产：项目内可复用的人物设定 + 标准参考像。
// 文生图时按场景出场角色注入权威 trait/style，纠偏 LLM 描述漂移，保证跨场景人物一致。

// ListCharacters 项目内角色列表
func (s *ProjectService) ListCharacters(projectID uint) ([]models.Character, error) {
	var list []models.Character
	s.db.Where("project_id = ?", projectID).Order("id").Find(&list)
	return list, nil
}

// CharacterSceneCounts 统计每个角色在场景中的出场次数（按 scene.characters 逗号分隔匹配）
func (s *ProjectService) CharacterSceneCounts(projectID uint) (map[uint]int, error) {
	var chars []models.Character
	if err := s.db.Where("project_id = ?", projectID).Find(&chars).Error; err != nil {
		return nil, err
	}
	var scenes []models.Scene
	s.db.Where("project_id = ?", projectID).Find(&scenes)
	count := map[uint]int{}
	for _, sc := range scenes {
		nameSet := map[string]bool{}
		for _, n := range parseSceneCharacters(sc.Characters) {
			nameSet[n] = true
		}
		if len(nameSet) == 0 {
			continue
		}
		for i := range chars {
			if nameSet[chars[i].Name] {
				count[chars[i].ID]++
			}
		}
	}
	return count, nil
}

// CreateCharacter 手动新建角色
func (s *ProjectService) CreateCharacter(ch models.Character) (*models.Character, error) {
	ch.Name = strings.TrimSpace(ch.Name)
	if ch.Name == "" {
		return nil, fmt.Errorf("角色名不能为空")
	}
	ch.Source = "manual"
	ch.PortraitEngine, _ = normalizeAssetImageEngine(ch.PortraitEngine)
	ch.SheetEngine, _ = normalizeSheetImageEngine(ch.SheetEngine)
	ch.Portrait = "" // 新建无标准像
	body, err := normalizeCharacterBodyProfile(characterBodyProfileOf(ch))
	if err != nil {
		return nil, err
	}
	ch.BodyHeight, ch.BodyBuild, ch.BodyAgeGroup, ch.BodyProportion = body.Height, body.Build, body.AgeGroup, body.Proportion
	if err := s.db.Create(&ch).Error; err != nil {
		return nil, fmt.Errorf("角色名已存在或创建失败: %w", err)
	}
	s.pushProject(nil)
	return &ch, nil
}

func referencedListenerShotCount(db *gorm.DB, projectID uint, characterName string) (int64, error) {
	characterName = strings.TrimSpace(characterName)
	if characterName == "" {
		return 0, nil
	}
	var count int64
	err := db.Model(&models.Shot{}).
		Joins("JOIN scenes ON scenes.id = shots.scene_id").
		Where("scenes.project_id = ? AND shots.listener_character = ?", projectID, characterName).
		Count(&count).Error
	return count, err
}

// UpdateCharacter 编辑角色（改名需保证项目内唯一）；形象相关字段变化会使旧标准像失效。
func (s *ProjectService) UpdateCharacter(ch *models.Character, req models.Character) error {
	updates := map[string]any{}
	newName := strings.TrimSpace(req.Name)
	if newName != "" && newName != ch.Name {
		listenerRefs, err := referencedListenerShotCount(s.db, ch.ProjectID, ch.Name)
		if err != nil {
			return err
		}
		if listenerRefs > 0 {
			return fmt.Errorf("角色正被%d个导演Shot作为闭口听者引用；请先重新指定这些Shot的listener_character，再修改角色名", listenerRefs)
		}
		var cnt int64
		s.db.Model(&models.Character{}).Where("project_id = ? AND name = ? AND id != ?", ch.ProjectID, newName, ch.ID).Count(&cnt)
		if cnt > 0 {
			return fmt.Errorf("该角色名已存在")
		}
		updates["name"] = newName
	}
	role, trait, style := strings.TrimSpace(req.Role), strings.TrimSpace(req.Trait), strings.TrimSpace(req.Style)
	updates["role"] = role
	updates["trait"] = trait
	updates["style"] = style
	updates["voice"] = strings.TrimSpace(req.Voice) // 预设音色；参考语音（voice_ref/voice_id）由独立接口管理
	portraitEngine, err := normalizeAssetImageEngine(req.PortraitEngine)
	if err != nil {
		return err
	}
	if portraitEngine != ch.PortraitEngine {
		updates["portrait_engine"], updates["portrait"], updates["portrait_task_id"], updates["portrait_error"] = portraitEngine, "", "", ""
	}
	// 四视图引擎只决定下次如何生成，不作废已有四视图；旧客户端不传该字段时保持原值。
	if strings.TrimSpace(req.SheetEngine) != "" {
		sheetEngine, err := normalizeSheetImageEngine(req.SheetEngine)
		if err != nil {
			return err
		}
		updates["sheet_engine"] = sheetEngine
	}
	effectiveName := ch.Name
	if newName != "" {
		effectiveName = newName
	}
	if effectiveName != ch.Name || role != ch.Role || trait != ch.Trait || style != ch.Style {
		updates["profile_status"] = models.ProfileStatusDraft
		updates["review_note"] = ""
		updates["reference_prompt"] = ""
		updates["sheet_prompt"] = ""
		updates["portrait"] = ""
		updates["portrait_task_id"] = ""
		updates["portrait_error"] = ""
		updates["sheet"] = ""
		updates["sheet_task_id"] = ""
		updates["sheet_error"] = ""
		updates["profile_version"] = gorm.Expr("profile_version + 1")
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if _, clears := updates["portrait"]; clears {
			if err := preserveCharacterVisuals(tx, ch); err != nil {
				return err
			}
		}
		return tx.Model(ch).Updates(updates).Error
	}); err != nil {
		return err
	}
	s.pushProject(nil)
	return nil
}

// DeleteCharacter 删除角色（同时清理远程标准像文件）
func (s *ProjectService) DeleteCharacter(projectID, id uint) error {
	var ch models.Character
	if err := s.db.Where("id = ? AND project_id = ?", id, projectID).First(&ch).Error; err != nil {
		return err
	}
	listenerRefs, err := referencedListenerShotCount(s.db, projectID, ch.Name)
	if err != nil {
		return err
	}
	if listenerRefs > 0 {
		return fmt.Errorf("角色正被%d个导演Shot作为闭口听者引用；请先重新指定这些Shot的listener_character，再删除角色", listenerRefs)
	}
	portraitReferenced, err := faceDesignUsesFile(s.db, projectID, ch.Portrait)
	if err != nil {
		return err
	}
	if !portraitReferenced && ch.Portrait != "" && s.cfg != nil && s.remote != nil && s.upload != nil {
		path := filepath.Join(s.upload.InputDir(), fmt.Sprintf("%d", projectID), ch.Portrait)
		if _, err := s.remote.Run("rm -f -- " + shellQuote(path)); err != nil {
			log.Printf("[character %d] cleanup portrait %s failed: %v", ch.ID, path, err)
		}
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		var outfitIDs, lookIDs []uint
		tx.Model(&models.CharacterOutfit{}).Where("character_id = ?", id).Pluck("id", &outfitIDs)
		tx.Model(&models.CharacterLook{}).Where("character_id = ?", id).Pluck("id", &lookIDs)
		if len(outfitIDs) > 0 {
			if err := tx.Where("outfit_id IN ?", outfitIDs).Delete(&models.CharacterOutfitLook{}).Error; err != nil {
				return err
			}
			if err := tx.Where("outfit_id IN ?", outfitIDs).Delete(&models.SceneCharacterOutfit{}).Error; err != nil {
				return err
			}
			if err := tx.Where("outfit_id IN ?", outfitIDs).Delete(&models.ShotCharacterOutfit{}).Error; err != nil {
				return err
			}
			if err := tx.Where("project_id = ? AND entity_type IN ? AND entity_id IN ?", projectID, []string{VariantOutfitImage, VariantOutfitSheet}, outfitIDs).Delete(&models.AssetVariant{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("project_id = ? AND entity_id = ? AND entity_type IN ?", projectID, id, []string{VariantCharacterPortrait, VariantCharacterSheet}).Delete(&models.AssetVariant{}).Error; err != nil {
			return err
		}
		if len(lookIDs) > 0 {
			if err := tx.Where("project_id = ? AND entity_type = ? AND entity_id IN ?", projectID, VariantCharacterLook, lookIDs).Delete(&models.AssetVariant{}).Error; err != nil {
				return err
			}
			if err := tx.Where("look_id IN ?", lookIDs).Delete(&models.SceneCharacterLook{}).Error; err != nil {
				return err
			}
			if err := tx.Where("look_id IN ?", lookIDs).Delete(&models.ShotCharacterLook{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("character_id = ?", id).Delete(&models.CharacterOutfit{}).Error; err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.CharacterAgeStage{}, "character_id = ?", id); err != nil {
			return err
		}
		if err := tx.Where("character_id = ?", id).Delete(&models.CharacterLook{}).Error; err != nil {
			return err
		}
		if err := deleteIfTable(tx, &models.CharacterVoiceExtraction{}, "project_id = ? AND character_id = ?", projectID, id); err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&models.Character{}).Error
	}); err != nil {
		return err
	}
	s.pushProject(nil)
	return nil
}

// upsertCharactersFromPlan 从创作方案抽取角色为独立资产。
// 已存在同名：仅补全空字段，保留用户手动编辑与已生成标准像；新角色以 source=auto 入库。
func (s *ProjectService) upsertCharactersFromPlan(p *models.Project, plan *dramaPlan) {
	if plan == nil || len(plan.Characters) == 0 {
		return
	}
	for _, pc := range plan.Characters {
		name := strings.TrimSpace(pc.Name)
		if name == "" {
			continue
		}
		var existing models.Character
		err := s.db.Where("project_id = ? AND name = ?", p.ID, name).First(&existing).Error
		if err == nil {
			updates := map[string]any{}
			if strings.TrimSpace(existing.Role) == "" && strings.TrimSpace(pc.Role) != "" {
				updates["role"] = pc.Role
			}
			if strings.TrimSpace(existing.Trait) == "" && strings.TrimSpace(pc.Trait) != "" {
				updates["trait"] = pc.Trait
			}
			if strings.TrimSpace(existing.Style) == "" && strings.TrimSpace(pc.Style) != "" {
				updates["style"] = pc.Style
			}
			for key, pair := range map[string][2]string{
				"appearance": {existing.Appearance, pc.Appearance}, "personality": {existing.Personality, pc.Personality},
				"background": {existing.Background, pc.Background}, "relationships": {existing.Relationships, pc.Relationships},
				"emotions": {existing.Emotions, pc.Emotions}, "habits": {existing.Habits, pc.Habits},
				"wardrobe_detail": {existing.WardrobeDetail, pc.WardrobeDetail}, "lighting_mood": {existing.LightingMood, pc.LightingMood},
				"color_palette": {existing.ColorPalette, pc.ColorPalette},
			} {
				if strings.TrimSpace(pair[0]) == "" && strings.TrimSpace(pair[1]) != "" {
					updates[key] = pair[1]
				}
			}
			if len(updates) > 0 {
				updates["profile_status"] = models.ProfileStatusDraft
				updates["profile_version"] = gorm.Expr("profile_version + 1")
				updates["reference_prompt"] = ""
				updates["sheet_prompt"] = ""
				updates["review_note"] = ""
				updates["portrait"] = ""
				updates["portrait_task_id"] = ""
				updates["portrait_error"] = ""
				s.db.Model(&existing).Updates(updates)
			}
			continue
		}
		s.db.Create(&models.Character{
			ProjectID: p.ID, Name: name, Role: pc.Role, Trait: pc.Trait, Style: pc.Style, Source: "auto",
			Appearance: pc.Appearance, Personality: pc.Personality, Background: pc.Background,
			Relationships: pc.Relationships, Emotions: pc.Emotions, Habits: pc.Habits,
			WardrobeDetail: pc.WardrobeDetail, LightingMood: pc.LightingMood, ColorPalette: pc.ColorPalette,
			ProfileStatus: models.ProfileStatusDraft, ProfileVersion: 1,
		})
	}
	s.pushProject(nil)
}

// GenerateAllPortraits 一键生成全部缺少标准像的角色
func (s *ProjectService) GenerateAllPortraits(p *models.Project) (int, error) {
	var chars []models.Character
	s.db.Where("project_id = ? AND portrait = '' AND profile_status = ? AND reference_prompt != ''", p.ID, models.ProfileStatusApproved).Find(&chars)
	for i := range chars {
		if err := s.StartCharacterPortrait(&chars[i]); err != nil {
			return i, err
		}
	}
	return len(chars), nil
}

// StartCharacterPortrait 使用本地 ComfyUI Krea2 模板异步生成角色标准像。
func (s *ProjectService) StartCharacterPortrait(ch *models.Character) error {
	if ch.ProfileStatus != models.ProfileStatusApproved {
		return fmt.Errorf("请先审核通过角色「%s」的详细档案", ch.Name)
	}
	if strings.TrimSpace(ch.ReferencePrompt) == "" {
		return fmt.Errorf("请先为角色「%s」生成或填写参考像提示词", ch.Name)
	}
	if s.tasks == nil {
		return fmt.Errorf("标准像生成依赖 ComfyUI 任务服务")
	}
	if ch.PortraitTaskID != "" {
		var active int64
		s.db.Model(&models.Task{}).Where("task_id = ? AND status IN ?", ch.PortraitTaskID, []string{"pending", "queued", "running"}).Count(&active)
		if active > 0 {
			return fmt.Errorf("角色「%s」标准像正在生成", ch.Name)
		}
	}
	var p models.Project
	if err := s.db.First(&p, ch.ProjectID).Error; err != nil {
		return err
	}
	engine, err := normalizeAssetImageEngine(ch.PortraitEngine)
	if err != nil {
		return err
	}
	templateCode := "krea2_character_portrait"
	if engine == ImageEngineQwen21 {
		templateCode = TemplateQwen21T2I
	}
	tpl, err := enabledTemplateByCode(s.db, templateCode)
	if err != nil {
		return err
	}
	params := map[string]any{}
	prompt := buildPortraitPrompt(&p, ch)
	if engine == ImageEngineQwen21 {
		params = qwenPortraitParams()
		prompt, err = s.buildQwenPortraitPrompt(&p, ch)
		if err != nil {
			return err
		}
	}
	task, err := s.tasks.CreateTask(CreateTaskReq{TemplateID: tpl.ID, Prompt: prompt, Params: params})
	if err != nil {
		return err
	}
	if err := s.db.Model(&models.Character{}).Where("id = ?", ch.ID).Updates(map[string]any{
		"portrait_task_id": task.TaskID, "portrait_error": "",
	}).Error; err != nil {
		return err
	}
	go func() { _ = s.tasks.Execute(task.TaskID) }()
	s.pushProject(nil)
	return nil
}

// styleDescriptor 把项目画风转换为强约束描述，用于角色标准像/分镜画面/视频 prompt 统一注入，
// 保证全链路风格一致（真人风格不会被稀释成动漫/插画）。
func styleDescriptor(style string) string {
	s := strings.TrimSpace(style)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "真人") || strings.Contains(lower, "写实") || strings.Contains(lower, "real"):
		return "超写实真人照片风格：真实摄影质感、自然皮肤纹理与光影、人物与场景均为真实照片，严禁任何动漫/卡通/插画/绘画风格"
	case strings.Contains(lower, "国漫"):
		return "国漫插画风格：国风动漫插画质感、线条与色彩统一、角色为动漫形象，严禁真实照片风格"
	case strings.Contains(lower, "日漫"):
		return "日式动漫风格：日式动画插画质感、大眼睛角色、统一线条与上色，严禁真实照片风格"
	case strings.Contains(lower, "韩漫"):
		return "韩漫风格：精致唯美漫画插画、柔和光感、统一画风，严禁真实照片风格"
	case strings.Contains(lower, "3d") || strings.Contains(lower, "三维"):
		return "3D动画电影风格：皮克斯式三维渲染质感、柔和光影、统一材质，严禁真实照片与二维插画风格"
	case strings.Contains(lower, "水墨"):
		return "中国水墨画风格：写意山水笔触、墨色晕染、留白构图，严禁写实照片风格"
	case strings.Contains(lower, "像素"):
		return "像素复古游戏风格：8-bit 像素块质感、统一调色板，严禁写实照片风格"
	case strings.Contains(lower, "赛博") || strings.Contains(lower, "cyber"):
		return "赛博朋克风格：霓虹灯光、未来都市、高对比色调，画面为数字插画质感，严禁真实照片风格"
	default:
		return "全片统一采用「" + s + "」画风：所有角色、场景、光影严格保持该风格一致，严禁混入其他画风"
	}
}

func (s *ProjectService) buildQwenPortraitPrompt(p *models.Project, ch *models.Character) (string, error) {
	if s.textProvider == nil {
		return "", fmt.Errorf("Qwen人物标准像提示词生成需要文本模型")
	}
	brief := strings.Join(nonEmptyStrings([]string{"单一角色正面肩部以上标准参考像", strings.TrimSpace(ch.Name), strings.TrimSpace(ch.ReferencePrompt)}), "；")
	context := strings.Join(nonEmptyStrings([]string{"项目画风：" + strings.TrimSpace(p.Style), "角色身份与档案：" + strings.TrimSpace(ch.Appearance), "唯一妆造：" + portraitStyling(ch), "固定配色：" + strings.TrimSpace(ch.ColorPalette), "布光依据：" + strings.TrimSpace(ch.LightingMood), "构图硬约束：头发、发型与头饰完整入镜，直视镜头，自然中性表情，衣领与肩部服装清晰，纯净背景，只有一个人物，不出现文字"}), "\n")
	request := buildPromptProgramUser(PromptProgram{TargetMode: "text-to-image"}, PromptProgramInput{Brief: brief, Context: context, AspectRatio: "9:16"})
	var raw string
	var err error
	if s.skills != nil {
		raw, err = s.chatQwenPortraitWithSkills(ch, context, request)
	} else {
		raw, err = s.textProvider.Chat(qwenImage21T2ISystem, request)
	}
	if err != nil {
		return "", fmt.Errorf("Qwen人物标准像提示词生成失败: %w", err)
	}
	prompt, ratio, _, err := parseQwenImagePromptResult(raw, false)
	if err != nil {
		return "", fmt.Errorf("Qwen人物标准像提示词格式无效: %w", err)
	}
	if ratio != "9:16" {
		return "", fmt.Errorf("Qwen人物标准像必须返回9:16画幅，实际为%s", ratio)
	}
	return prompt, nil
}

// chatQwenPortraitWithSkills 以 Qwen 文生图 Skill 的输出契约（JSON、独立画幅）为准，再附加与出图模型无关的
// 通用角色 Skill 设计规则：女性优先“成年女性角色美术增强”（明确未成年除外），其余用角色设定阶段的项目有效 Skill。
// 两个 Skill 分别写审计；项目停用 Qwen 文生图 Skill 时退回内置的同一契约。
func (s *ProjectService) chatQwenPortraitWithSkills(ch *models.Character, characterInfo, request string) (string, error) {
	t2iSkill, err := s.skills.ConfiguredOrFallbackSkill(ch.ProjectID, models.SkillStageQwenImageT2I, QwenImage21T2IProgram)
	if err != nil {
		return "", err
	}
	system, user := qwenImage21T2ISystem, request
	if t2iSkill != nil {
		system, user = s.skills.AssemblePrompt(t2iSkill, map[string]string{"request": request})
	}
	system, characterSkill, err := withCharacterDesignSkill(s.skills, ch.ProjectID, femaleBeautyDesignApplies(ch), system, characterInfo)
	if err != nil {
		return "", err
	}
	started := time.Now()
	raw, chatErr := s.textProvider.Chat(system, user)
	if t2iSkill != nil {
		errText := ""
		if chatErr != nil {
			errText = chatErr.Error()
		}
		if auditErr := s.skills.LogSkillUsage(ch.ProjectID, models.SkillStageQwenImageT2I, t2iSkill, user, len(raw), time.Since(started).Milliseconds(), chatErr == nil, errText); chatErr == nil && auditErr != nil {
			return "", fmt.Errorf("Skill 审计写入失败: %w", auditErr)
		}
	}
	if characterSkill != nil {
		if auditErr := logCharacterDesignSkill(s.skills, ch.ProjectID, characterSkill, characterInfo, raw, started, chatErr); auditErr != nil {
			return "", auditErr
		}
	}
	return raw, chatErr
}

func buildPortraitPrompt(p *models.Project, ch *models.Character) string {
	parts := make([]string, 0, 8)
	if prompt := strings.TrimSpace(ch.ReferencePrompt); prompt != "" {
		// GenerateReferencePrompt 已包含项目画风，避免再次叠加造成影楼化和成熟化。
		// 兼容修复前保存的旧提示词：提交生图前剔除腰部以下描述，保证大头照构图。
		parts = append(parts, sanitizePortraitHeadshotPrompt(prompt))
	} else {
		// 年龄只写一次：原先“22岁女性，22岁人物”重复了同一年龄。
		if subject := ageSubject(ch.Appearance, ch.Trait); subject != "" {
			parts = append(parts, subject)
		}
		if desc := styleDescriptor(p.Style); desc != "" {
			parts = append(parts, desc)
		}
		if appearance := strings.TrimSpace(ch.Appearance); appearance != "" {
			parts = append(parts, "人物外貌必须严格固定："+appearance)
		} else if trait := strings.TrimSpace(ch.Trait); trait != "" {
			parts = append(parts, "人物外貌必须严格固定："+trait)
		}
		parts = append(parts, "本次标准像唯一妆造："+portraitStyling(ch))
		if palette := strings.TrimSpace(ch.ColorPalette); palette != "" {
			parts = append(parts, "角色配色："+palette)
		}
		if lighting := strings.TrimSpace(ch.LightingMood); lighting != "" {
			parts = append(parts, "布光："+lighting)
		}
	}
	// 提交时再次注入时代发型硬约束，兼容尚未重新生成 reference_prompt 的旧角色。
	if hair := historicalPortraitHairConstraint(ch, p); hair != "" {
		parts = append(parts, hair)
	}
	parts = append(parts, "单一角色，正面肩部以上头像，头发、发型与头饰完整入镜，直视镜头，自然放松表情，本次唯一上衣的领口、颜色、材质清楚可见，衣料完整覆盖肩部与胸口，纯白干净背景，柔和均匀自然光，居中对称构图，高分辨率角色参考照")
	return normalizePortraitStyle(strings.Join(parts, "，"), p)
}

// characterContextForScene 拼装场景出场角色的权威设定文本，前置注入以纠偏 LLM 描述漂移
func (s *ProjectService) characterContextForScene(sc *models.Scene) string {
	names := parseSceneCharacters(sc.Characters)
	if len(names) == 0 {
		return ""
	}
	var chars []models.Character
	s.db.Where("project_id = ? AND name IN ?", sc.ProjectID, names).Find(&chars)
	if len(chars) == 0 {
		return ""
	}
	byName := make(map[string]models.Character, len(chars))
	for _, c := range chars {
		byName[c.Name] = c
	}
	stages := sceneAgeStagesByCharacter(s.db, sc)
	lines := make([]string, 0, len(names))
	for _, n := range names {
		c, ok := byName[n]
		if !ok {
			continue
		}
		// 场景选用了年龄阶段套装时，阶段外貌替代主档案，避免文字仍写成人而参考图是童年。
		if selected, ok := stages[c.ID]; ok {
			lines = append(lines, "- "+c.Name+"："+ageStageCharacterDescription(selected))
			continue
		}
		// 注入完整外貌：trait（五官/发型/体型）+ style（默认服装/特征），保证人物一致。
		// 图生图模式下角色标准像已锁定主体形象，文本描述进一步强化五官与服装一致性。
		desc := strings.TrimSpace(c.Trait)
		if st := strings.TrimSpace(c.Style); st != "" {
			if desc != "" {
				desc += "；"
			}
			desc += st
		}
		if desc == "" {
			continue
		}
		lines = append(lines, "- "+c.Name+"："+desc)
	}
	if len(lines) == 0 {
		return ""
	}
	return "【角色设定（必须严格遵守，保证人物一致）】\n" + strings.Join(lines, "\n")
}

// sceneCharacterOutfits 返回开场（Shot 1）实际造型：Shot 1 的镜头覆盖替代场景级选择（ADR-0012）。
func (s *ProjectService) sceneCharacterOutfits(sc *models.Scene) []models.CharacterOutfit {
	return sceneOpeningOutfits(s.db, sc)
}

func (s *ProjectService) sceneCharacterLooks(sc *models.Scene, shotRelatedOnly bool) []models.CharacterLook {
	var looks []models.CharacterLook
	q := s.db.Model(&models.CharacterLook{}).
		Joins("JOIN scene_character_looks ON scene_character_looks.look_id = character_looks.id").
		Where("scene_character_looks.scene_id = ? AND character_looks.project_id = ? AND character_looks.audit_status IN ?", sc.ID, sc.ProjectID, []models.CharacterLookStatus{models.LookStatusApproved, models.LookStatusPublished})
	if shotRelatedOnly {
		q = q.Where("character_looks.is_shot_related = ?", true)
	}
	_ = q.Order("scene_character_looks.is_featured DESC, character_looks.priority DESC, character_looks.id").Find(&looks).Error
	return looks
}

// staticKeyframeMotionTerms is the movement vocabulary that the static-keyframe
// contract forbids and validateQwenScenePrompt rejects.
var staticKeyframeMotionTerms = []string{
	"跟拍", "推镜", "拉镜", "摇镜", "镜头跟随", "镜头推进", "镜头后拉", "镜头前推", "连续动作",
	"slow_tracking", "tracking", "dolly", "push-in", "pull-out", "zoom", "panning",
}

var keyframeClauseSplitPattern = regexp.MustCompile(`[，,；;。\n]+`)

// stripCameraMovementWording keeps the framing in a short prompt field but drops
// the clauses that describe movement. A single still frame has one fixed camera,
// and passing movement wording in as an authoritative fact makes the model repeat
// it and fail the gate on wording it was told to use.
func stripCameraMovementWording(value string) string {
	clauses := keyframeClauseSplitPattern.Split(strings.TrimSpace(value), -1)
	kept := make([]string, 0, len(clauses))
	for _, clause := range clauses {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		lower := strings.ToLower(clause)
		motion := false
		for _, term := range staticKeyframeMotionTerms {
			if strings.Contains(lower, strings.ToLower(term)) {
				motion = true
				break
			}
		}
		if motion {
			continue
		}
		kept = append(kept, clause)
	}
	return strings.Join(kept, "，")
}

// qwenStaticKeyframeContext hands Qwen the visible facts of the Shot the
// storyboard's video role points at: the first Shot for a start frame, the last
// for an end frame, the timed Shot for a keyframe. An untimed keyframe offers
// every Shot so the model picks the important moment instead of the opening.
func (s *ProjectService) qwenStaticKeyframeContext(sc *models.Scene) string {
	var shots []models.Shot
	if err := s.db.Where("scene_id = ?", sc.ID).Order("order_num, id").Find(&shots).Error; err != nil || len(shots) == 0 {
		return joinLinesNonEmpty(resolveStoryboardFrame(sc, nil).Brief, strings.TrimSpace(sc.Content))
	}
	frame := resolveStoryboardFrame(sc, shots)
	if frame.Shot >= 0 {
		return joinLinesNonEmpty(frame.Brief, qwenShotStaticFacts(frame, shots[frame.Shot]))
	}
	lines := []string{frame.Brief, "候选镜头（只选其中一个的一个静止瞬间）："}
	for i, shot := range shots {
		if facts := qwenShotStaticFacts(frame, shot); facts != "" {
			lines = append(lines, fmt.Sprintf("候选%d：%s", i+1, facts))
		}
	}
	return strings.Join(lines, "\n")
}

func qwenShotStaticFacts(frame storyboardFrame, shot models.Shot) string {
	// Emotion is deliberately excluded. The keyframe contract forbids abstract
	// emotion, so handing it over as "the only Shot facts allowed" asked the model
	// to write the exact wording the gate then rejected.
	parts := []string{}
	for _, value := range []string{
		strings.TrimSpace(shot.PromptSubject),
		stripCameraMovementWording(shot.PromptAction),
		stripCameraMovementWording(shot.PromptCamera),
		strings.TrimSpace(shot.PromptLighting),
		strings.TrimSpace(shot.PromptStyle),
	} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	if len(parts) == 0 {
		if desc := strings.TrimSpace(shot.Description); desc != "" {
			parts = append(parts, desc)
		}
	}
	// A start or end frame freezes that edge of the Shot, so its state is the
	// visible pose to draw. Keyframes keep the Shot's general facts only.
	state := ""
	switch frame.Role {
	case "start":
		state = stripCameraMovementWording(shot.StartState)
	case "end":
		state = stripCameraMovementWording(shot.EndState)
	}
	if state != "" {
		parts = append(parts, "定格时可见状态："+state)
	}
	return strings.Join(parts, "；")
}

func joinLinesNonEmpty(values ...string) string {
	kept := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			kept = append(kept, value)
		}
	}
	return strings.Join(kept, "\n")
}

func (s *ProjectService) currentSceneDirectorShots(sc *models.Scene) ([]models.Shot, error) {
	if sc == nil || sc.DirectorSourceStale {
		return nil, nil
	}
	var shots []models.Shot
	err := s.db.Where("scene_id = ?", sc.ID).Order("order_num, id").Find(&shots).Error
	return shots, err
}

// SceneShotUsage tells the director editor whether saved Shots will actually
// drive video generation. It mirrors the authority order in
// GenerateSceneVideoAction so a silently ignored plan becomes visible.
type SceneShotUsage struct {
	Status        string  `json:"status"` // active, empty, stale, overridden, duration_mismatch
	Message       string  `json:"message"`
	ShotTotal     float64 `json:"shot_total"`
	SceneDuration float64 `json:"scene_duration"`
}

func (s *ProjectService) sceneShotUsage(sc *models.Scene, shots []models.Shot) SceneShotUsage {
	duration := normalizeSceneDuration(sc.Duration)
	usage := SceneShotUsage{Status: "active", ShotTotal: shotDurationTotal(shots), SceneDuration: duration}
	if len(shots) == 0 {
		usage.Status = "empty"
		return usage
	}
	content := normalizeUserH3ShotMarkers(sceneDialogueGenerationContent(sc))
	content, timedCount := normalizeSceneTimedBeats(content, duration)
	switch {
	case timedCount == 0 && len(h3ShotMarkerPattern.FindAllStringIndex(content, -1)) > 1:
		usage.Status, usage.Message = "overridden", "Scene正文已用[Shot N]写明镜头，生成视频时以正文为准，已保存的导演镜头不参与。"
	case sc.DirectorSourceStale:
		usage.Status, usage.Message = "stale", "Scene正文在保存这些镜头后被修改过，旧镜头仅作历史保留，不参与生成；请重新生成或确认保存导演方案。"
	case timedCount > 0:
		usage.Status, usage.Message = "overridden", "Scene正文已包含逐段时间轴，生成视频时以正文时间轴为准，已保存的导演镜头不参与。"
	default:
		mode := classifyH3SceneMode(sc, shots, s.sceneVideoDialogues(sc))
		if (mode == h3SceneAction || mode == h3SceneMixed) && !structuredShotsCoverScene(shots, duration) {
			usage.Status = "duration_mismatch"
			usage.Message = fmt.Sprintf("镜头合计%.1f秒，与Scene时长%.1f秒相差超过%.1f秒（或单镜超过%.0f秒）；武戏生成视频时会忽略这套镜头。", usage.ShotTotal, duration, shotDurationTolerance, maxShotDuration)
		}
	}
	if usage.Status == "active" {
		usage.Message = "已保存镜头作为H3切镜参考：优先沿用其切点、景别和对白归属，H3可按剧情合并或增加切点，不限定最终镜头数。"
	}
	return usage
}

func (s *ProjectService) sceneShotContext(sc *models.Scene) string {
	if sc != nil && sc.DirectorSourceStale {
		return "以最新保存场景正文为唯一剧情依据；旧导演镜头来自修改前正文，仅保留历史，不参与本次生成。"
	}
	shots, err := s.currentSceneDirectorShots(sc)
	if err != nil || len(shots) == 0 {
		return "未设置结构化镜头；根据场景剧情选择一个最有叙事信息量的起始画面"
	}
	lines := make([]string, 0, len(shots))
	for _, shot := range shots {
		parts := []string{fmt.Sprintf("镜头%d", shot.Order)}
		for _, value := range []string{shot.Description, "本镜目的：" + shot.DirectorIntent, "观众新增信息：" + shot.AudienceInformation, "行动触发：" + shot.PerformanceTrigger, "演员表演：" + shot.Performance, "视线：" + shot.EyeLine, "人物调度：" + shot.Blocking, "可见反应：" + shot.Reaction, "主要视觉焦点：" + shot.FocusSubject, "切镜理由：" + shot.CutReason, "景别：" + shot.ShotType, "机位：" + shot.CameraAngle, "运镜意图：" + shot.CameraMovement, "起始状态：" + shot.StartState, "结束状态：" + shot.EndState, "转场：" + string(shot.TransitionType) + " " + shot.TransitionNote, "情绪：" + shot.Emotion, "主体：" + shot.PromptSubject, "动作：" + shot.PromptAction, "构图：" + shot.PromptCamera, "光线：" + shot.PromptLighting, "风格：" + shot.PromptStyle} {
			value = strings.TrimSpace(value)
			if value != "" && !strings.HasSuffix(value, "：") {
				parts = append(parts, value)
			}
		}
		lines = append(lines, "- "+strings.Join(parts, "；"))
	}
	return strings.Join(lines, "\n")
}

func (s *ProjectService) characterLookContextForScene(sc *models.Scene) string {
	looks := s.sceneCharacterLooks(sc, false)
	if len(looks) == 0 {
		return ""
	}
	lines := make([]string, 0, len(looks))
	for _, look := range looks {
		desc := strings.TrimSpace(look.Description)
		if desc == "" {
			desc = strings.TrimSpace(look.Prompt)
		}
		if desc != "" {
			lines = append(lines, fmt.Sprintf("- %s「%s」：%s", LookCategoryLabel(look.Category), look.Name, desc))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "【当前场景角色造型（必须严格遵守）】\n" + strings.Join(lines, "\n")
}

// buildSceneImagePrompt 拼装场景文生图提示词：强画风约束 → 画风/视觉基准 → 角色设定 → 道具/场景设定 → 当前分镜
func (s *ProjectService) buildSceneImagePrompt(sc *models.Scene) string {
	parts := make([]string, 0, 6)
	var p models.Project
	if err := s.db.First(&p, sc.ProjectID).Error; err == nil {
		if desc := styleDescriptor(p.Style); desc != "" {
			parts = append(parts, desc)
		}
		if p.Style != "" {
			parts = append(parts, "画风："+p.Style)
		}
		if vb := strings.TrimSpace(p.VisualBible); vb != "" {
			parts = append(parts, "全片视觉基准："+vb)
		}
	}
	if charCtx := s.characterContextForScene(sc); charCtx != "" {
		parts = append(parts, charCtx)
		parts = append(parts, "【人物景别硬约束】优先中景、中近景或近景，主要人物面部必须清晰并占据足够像素；避免远景、大远景及人物在画面中过小。仅当剧情必须交代宏大空间时允许全景，但人物脸部仍须清晰可辨，禁止因景别过远造成崩脸或五官模糊")
	}
	if lookCtx := s.characterLookContextForScene(sc); lookCtx != "" {
		parts = append(parts, lookCtx)
	}
	if assetCtx := s.assetContextForScene(sc); assetCtx != "" {
		parts = append(parts, assetCtx)
	}
	if prompt := strings.TrimSpace(sc.ImagePrompt); prompt != "" {
		parts = append(parts, "当前分镜："+prompt)
	}
	if heading, directorContext := s.sceneStoryboardDirectorContext(sc); directorContext != "" {
		parts = append(parts, heading+directorContext)
	}
	if negative := strings.TrimSpace(sc.NegativePrompt); negative != "" {
		parts = append(parts, "【负向硬约束】画面中禁止出现："+negative)
	}
	prompt := strings.Join(parts, "\n")
	params := map[string]string{"original_prompt": prompt, "character_definitions": s.characterContextForScene(sc), "style_requirements": p.Style}
	if normalizeVisualType(sc.VisualType, sc.Title+" "+sc.Content+" "+sc.ImagePrompt) == "megastructure" {
		params["mega_type"] = normalizeMegaType(sc.MegaType)
		return s.applyPromptSkill(sc.ProjectID, models.SkillStageMegastructure, prompt, params)
	}
	return s.applyPromptSkill(sc.ProjectID, models.SkillStageImagePrompt, prompt, params)
}

func (s *ProjectService) buildQwenSceneExecutionPrompt(sc *models.Scene, referenceLines []string) string {
	prompt := strings.TrimSpace(sc.ImagePrompt)
	if prompt == "" {
		prompt = strings.TrimSpace(sc.Content)
	}
	// Recompile historical verbose prompts at execution time as well. Binding is
	// deterministic and idempotent, so old repeated reference prose is removed.
	if len(referenceLines) > 0 {
		prompt = ensureQwenSceneReferenceBindingsAs(prompt, referenceLines, storedQwenSceneBindingHeader(prompt))
	} else {
		prompt = compactStaticVisualPrompt(prompt, 1400)
	}
	prompt = enforceStoryboardDirectionalTopology(prompt)
	parts := []string{prompt}
	if h3ClosedNetCuePattern.MatchString(sc.Content+" "+prompt) && !strings.Contains(prompt, "闭合三维柔性网袋") {
		parts = append(parts, "最终画面中的网形成贴近人物躯干和四肢、从正面和两侧延续到背后的闭合三维柔性网袋，人物与网构成一个完整包覆体。")
	}
	if !s.qwenScenePromptRequestsPeople(sc, prompt) {
		parts = append(parts, "【主体硬约束】纯场景空镜，画面中零人物、零人形主体、零人群、零角色剪影；不得因项目角色资料、参考图中的路人或模型习惯自行添加人物。 No people, no person, no human figure, no crowd, no character silhouette.")
	}
	if negative := strings.TrimSpace(sc.NegativePrompt); negative != "" {
		parts = append(parts, "禁止出现："+negative)
	}
	return strings.Join(parts, "\n")
}

func (s *ProjectService) qwenScenePromptRequestsPeople(sc *models.Scene, prompt string) bool {
	selected, explicit := parseSceneReferences(sc)
	if explicit {
		for _, ref := range selected {
			if ref.UseKrea2 && (ref.SourceType == "character" || ref.SourceType == "look" || ref.SourceType == "outfit") {
				return true
			}
		}
	}
	var characters []models.Character
	if err := s.db.Where("project_id = ?", sc.ProjectID).Find(&characters).Error; err == nil {
		for _, ch := range characters {
			if ch.Name != "" && strings.Contains(prompt, ch.Name) {
				return true
			}
		}
	}
	return false
}

func sceneImageTaskParams(engine string, project *models.Project, negativePrompt string) map[string]any {
	// Every explicit storyboard regeneration starts from fresh noise. CreateTask resolves
	// -1 once into a concrete random seed and persists it in the task snapshot, so the
	// take varies while remaining exactly reproducible after creation.
	if engine == ImageEngineQwen21 {
		aspectRatio := ""
		if project != nil {
			aspectRatio = project.AspectRatio
		}
		return map[string]any{"aspect_ratio": qwenAspectRatio(aspectRatio), "megapixels": 2, "multiple": 32, "reference_resolution": 1024, "steps": 25, "cfg": 1, "negative_prompt": strings.TrimSpace(negativePrompt), "seed": -1}
	}
	width, height := sceneImageSize(project)
	return map[string]any{"width": width, "height": height, "length": 5, "duration": 0.21, "fps": 24, "seed": -1}
}

// sceneImageSize returns full-HD-or-larger storyboard dimensions for the project aspect ratio.
func sceneImageSize(p *models.Project) (int, int) {
	if p != nil {
		switch strings.TrimSpace(p.AspectRatio) {
		case "9:16":
			return 1080, 1920
		case "1:1":
			return 1920, 1920
		}
	}
	return 1920, 1080
}

func normalizeVisualType(value, text string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "megastructure":
		return "megastructure"
	case "normal":
		return "normal"
	}
	lower := strings.ToLower(text)
	for _, keyword := range []string{"巨构", "巨型建筑", "巨塔", "巨城", "天空城", "悬浮要塞", "世界树", "巨型峡谷", "巨浪", "巨兽", "巨龙", "巨神像", "星舰", "巨型机甲", "行星发动机", "megastructure", "colossal", "leviathan"} {
		if strings.Contains(lower, strings.ToLower(keyword)) {
			return "megastructure"
		}
	}
	return "normal"
}

func normalizeMegaType(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "architecture", "creature", "geological", "mechanical", "surreal":
		return value
	default:
		return "architecture"
	}
}

// parseSceneCharacters 解析场景出场角色（逗号分隔）
func parseSceneCharacters(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func sceneVisibleNames(sc scriptScene) []string {
	if len(sc.VisibleCharacters) > 0 {
		return sc.VisibleCharacters
	}
	return sc.Characters
}

// joinSceneCharacters 角色名切片 → 逗号分隔字符串
func joinSceneCharacters(names []string) string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, ",")
}

// ---------- 分镜画面生成（文生图） ----------

// GenerateSceneImage 生成单个场景画面：文生图 → 保存到 input/<project_id>/scene_N.png
func (s *ProjectService) GenerateSceneImage(sc *models.Scene) error {
	if err := s.validateSceneReferenceBindings(sc); err != nil {
		return err
	}
	token, err := s.claimSceneImage(sc)
	if err != nil {
		return err
	}
	return s.generateClaimedSceneImage(sc, token)
}

// StartSceneImage 在返回 API 响应前完成原子占位，避免重复请求都收到成功响应。
func (s *ProjectService) StartSceneImage(sc *models.Scene) error {
	token, err := s.claimSceneImage(sc)
	if err != nil {
		return err
	}
	go func() {
		// A panic here used to kill the whole process with the claim still held, so
		// the scene stayed image_pending until restart. Release it like any other
		// failure; the same reasoning is already applied to script generation.
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[storyboard-generate] project=%d scene=%d panic: %v", sc.ProjectID, sc.Order, r)
				s.failSceneImage(sc, token, "分镜图生成异常中断，请重试")
			}
		}()
		if err := s.generateClaimedSceneImage(sc, token); err != nil {
			log.Printf("[project %d] scene %d image failed: %v", sc.ProjectID, sc.Order, err)
		}
	}()
	return nil
}

// sceneImageVideoPhaseStatuses are the states where Scene.Status is tracking a
// live video task. Status is one shared field across both phases, so claiming an
// image here would overwrite the state the video poller keys on and orphan that
// task. These are the only states that still refuse an image claim.
var sceneImageVideoPhaseStatuses = map[string]string{
	"video_creating": "正在创建视频任务",
	"video_pending":  "视频任务排队中",
	"video_running":  "视频正在生成",
}

// sceneImageClaimStallTimeout bounds the window between claiming a scene image
// and submitting its task. generateClaimedSceneImage only validates the prompt
// and creates the task in that window -- no model call -- so a claim older than
// this with no task behind it belongs to a worker that died.
const sceneImageClaimStallTimeout = 5 * time.Minute

// sceneImageClaimTime recovers when a claim was minted. The token already embeds
// the claim timestamp, so liveness costs no extra column.
func sceneImageClaimTime(token string) (time.Time, bool) {
	i := strings.LastIndex(token, "-")
	if i < 0 || i+1 >= len(token) {
		return time.Time{}, false
	}
	ns, err := strconv.ParseInt(token[i+1:], 10, 64)
	if err != nil || ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns), true
}

// sceneImageGenerationIsLive reports whether a held claim still has something
// behind it that can finish. A generation that is genuinely running must not be
// restarted by a second click, but one whose process died must not block the
// scene forever: the claim alone cannot tell those apart, so ask the task.
func (s *ProjectService) sceneImageGenerationIsLive(sc *models.Scene) bool {
	if sc.Status != "image_pending" || sc.ImageToken == "" {
		return false
	}
	if sc.ImageTaskID != "" {
		var task models.Task
		if err := s.db.Select("status").Where("task_id = ?", sc.ImageTaskID).First(&task).Error; err != nil {
			// No task record can ever complete this claim.
			return false
		}
		return task.Status == "pending" || task.Status == "queued" || task.Status == "running"
	}
	// Claimed but not yet submitted. Live only while inside the stall window.
	claimed, ok := sceneImageClaimTime(sc.ImageToken)
	if !ok {
		return false
	}
	return time.Since(claimed) < sceneImageClaimStallTimeout
}

// claimSceneImage mints a fresh generation token for a scene image. It refuses
// only while a generation is genuinely live; a claim left behind by a crashed
// worker is taken over instead of blocking the scene until restart. The token,
// not the refusal, is what protects data integrity: completion and failure paths
// update only `WHERE image_token = <their token>`, so minting a new token
// already makes a superseded worker's writeback a no-op.
func (s *ProjectService) claimSceneImage(sc *models.Scene) (string, error) {
	if sc.ImageLocked {
		return "", fmt.Errorf("场景 %d 的分镜图已锁定，请先解锁", sc.Order)
	}
	var prior models.Scene
	if err := s.db.Select("status", "image_token", "image_task_id").First(&prior, sc.ID).Error; err != nil {
		return "", err
	}
	if reason, busy := sceneImageVideoPhaseStatuses[prior.Status]; busy {
		return "", fmt.Errorf("场景 %d %s，请等待视频任务结束后再重新生成画面", sc.Order, reason)
	}
	if s.sceneImageGenerationIsLive(&prior) {
		return "", fmt.Errorf("场景 %d 的分镜图正在生成中，请等待本次生成结束", sc.Order)
	}
	if prior.ImageToken != "" {
		log.Printf("[storyboard-claim] scene=%d taking over stale claim token=%s task=%q status=%s",
			sc.ID, prior.ImageToken, prior.ImageTaskID, prior.Status)
	}
	token := fmt.Sprintf("%d-%d", sc.ID, time.Now().UnixNano())
	// Compare-and-swap on the exact token judged dead above: if a concurrent
	// request claimed the scene in between, the token moved and this loses.
	claim := s.db.Model(&models.Scene{}).
		Where("id = ? AND project_id = ? AND generation = ? AND (archived = ? OR archived IS NULL) AND image_locked = ? AND image_token = ? AND status NOT IN ?",
			sc.ID, sc.ProjectID, sc.Generation, false, false, prior.ImageToken,
			[]string{"video_creating", "video_pending", "video_running"}).
		Updates(map[string]any{
			"status": "image_pending", "error": "", "image_token": token, "image_task_id": "",
			"image_retries": gorm.Expr("image_retries + 1"),
		})
	if claim.Error != nil {
		return "", claim.Error
	}
	if claim.RowsAffected == 0 {
		return "", fmt.Errorf("场景 %d 的分镜图刚被另一次生成接管，请稍后重试", sc.Order)
	}
	sc.ImageToken = token
	s.pushProject(nil)
	return token, nil
}

func sanitizeH3ReferencePrompt(prompt string) string {
	replacer := strings.NewReplacer(
		"身着符合角色设定的现代服装，", "",
		"身着符合角色设定的现代服装。", "",
		"身着符合角色设定的服装，", "",
		"身着符合角色设定的服装。", "",
		"穿着与参考图一致的服装，", "",
		"穿着与参考图一致的服装。", "",
		"造型与参考图一致，", "",
		"造型与参考图一致。", "",
	)
	return strings.TrimSpace(replacer.Replace(prompt))
}

func h3IntegratedDescription(prompt string) string {
	lower := strings.ToLower(prompt)
	heading := "integrated_multimodal_description:"
	start := strings.Index(lower, heading)
	if start < 0 {
		return ""
	}
	start += len(heading)
	rest := prompt[start:]
	if end := strings.Index(strings.ToLower(rest), "overall_soundscape:"); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}

func h3PromptSection(prompt, heading string) string {
	start := strings.Index(prompt, heading)
	if start < 0 {
		return ""
	}
	start += len(heading)
	rest := prompt[start:]
	end := len(rest)
	for _, next := range []string{"subject_definitions:", "summary:", "retention_analysis:", "detailed_description:", "overall_soundscape:", "non_diegetic_music:"} {
		if i := strings.Index(rest, next); i >= 0 && i < end {
			end = i
		}
	}
	return strings.TrimSpace(rest[:end])
}

func storyboardCharacterReferenceName(line string) string {
	trimmed := strings.TrimSpace(strings.TrimPrefix(line, "-"))
	for _, marker := range []string{"角色「", "角色造型「"} {
		if start := strings.Index(trimmed, marker); start >= 0 {
			start += len(marker)
			if end := strings.Index(trimmed[start:], "」"); end >= 0 {
				return strings.TrimSpace(trimmed[start : start+end])
			}
		}
	}
	return ""
}

func h3StoryboardSubjects(referenceLines []string) (definitions, retention, subjectRefs []string) {
	primaryCharacterPicture := map[string]int{}
	for i, line := range referenceLines {
		n := i + 1
		desc := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		if cut := strings.Index(desc, "："); cut >= 0 {
			desc = strings.TrimSpace(desc[cut+len("："):])
		}
		for _, suffix := range []string{"，人物身份与造型以参考图为准", "，环境与起始构图以参考图为准"} {
			desc = strings.TrimSuffix(desc, suffix)
		}
		if desc == "" {
			desc = fmt.Sprintf("参考素材%d", n)
		}
		picture := fmt.Sprintf("<Picture %d>", n)
		switch {
		case strings.Contains(desc, "角色「") || strings.Contains(desc, "角色造型「") || strings.HasPrefix(desc, "角色"):
			name := storyboardCharacterReferenceName(line)
			if primary := primaryCharacterPicture[name]; name != "" && primary != 0 {
				definitions = append(definitions, fmt.Sprintf("%s supplements <Subject %d> with %s；这是同一角色的外观补充，不是新的Subject。", picture, primary, desc))
				continue
			}
			primaryCharacterPicture[name] = n
			subject := fmt.Sprintf("<Subject %d>", n)
			definitions = append(definitions, fmt.Sprintf("%s 是 %s 中的%s。", subject, picture, desc))
			retention = append(retention, fmt.Sprintf("%s (出现在 [Shot 1]): fully_preserved - %s。", subject, desc))
			subjectRefs = append(subjectRefs, subject)
		case strings.Contains(desc, "场景「") || strings.HasPrefix(desc, "场景"):
			definitions = append(definitions, fmt.Sprintf("%s establishes the full-frame environment and spatial layout: %s。场景不是独立Subject。", picture, desc))
		case strings.Contains(desc, "道具「") || strings.HasPrefix(desc, "道具"):
			definitions = append(definitions, fmt.Sprintf("%s only establishes the appearance of %s。道具必须整合进人物动作与空间关系，不是独立Subject。", picture, desc))
		default:
			definitions = append(definitions, fmt.Sprintf("%s establishes the appearance or composition of %s，不是独立Subject。", picture, desc))
		}
	}
	return definitions, retention, subjectRefs
}

var h3StoryboardSubjectPrefixPattern = regexp.MustCompile(`^(?:\[Shot 1\]\s*)?(?:画面中的参考主体为[^。]*。\s*)+`)
var h3ClosedNetCuePattern = regexp.MustCompile(`(?:网|绳索|锁链)[^。；]{0,80}(?:包裹|包住|缠住|缠绕|罩住|束缚|收紧)|(?:包裹|包住|缠住|缠绕|罩住|束缚|收紧)[^。；]{0,80}(?:网|绳索|锁链)`)
var storyboardSnakeHeadCameraPattern = regexp.MustCompile(`(?:蛇头|蛇首)[^。；]{0,40}(?:面对|正对|朝向|指向)(?:镜头|摄影机|画面前方)`)
var storyboardSnakeTailBackPattern = regexp.MustCompile(`(?:蛇尾|尾部)[^。；]{0,40}(?:对着|朝向|指向)[^，。；]{1,40}`)

func enforceStoryboardDirectionalTopology(detail string) string {
	if !storyboardSnakeHeadCameraPattern.MatchString(detail) || !storyboardSnakeTailBackPattern.MatchString(detail) {
		return detail
	}
	// “扑击” implies an attack target and often overrides the explicit head/tail geometry
	// in image models. Preserve the visible coiled body, but express only the intended axis.
	detail = strings.NewReplacer(
		"扑击前的弓形弧线", "朝摄影机方向窜出时形成的弓形弧线",
		"扑击前的弓形", "朝摄影机方向窜出时形成的弓形",
		"扑击前", "朝摄影机方向窜出时",
	).Replace(detail)
	if !strings.Contains(detail, "摄影机→蛇头→蛇身→蛇尾→蛇尾所指的后景目标") {
		detail += "\n方向轴线硬约束：从画面前景到后景的固定顺序为摄影机→蛇头→蛇身→蛇尾→蛇尾所指的后景目标；每条蛇的头部和张开的蛇口都正对摄影机与画面下缘，蛇尾位于该后景目标一侧，蛇群整体从后景目标一侧朝摄影机方向窜出，运动方向背离该后景目标。"
	}
	return detail
}

func replaceNonCharacterStoryboardSubjects(detail string, referenceLines []string) string {
	primaryCharacterPicture := map[string]int{}
	for i, line := range referenceLines {
		n := i + 1
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		if strings.Contains(trimmed, "角色「") || strings.Contains(trimmed, "角色造型「") || strings.HasPrefix(trimmed, "角色") {
			name := storyboardCharacterReferenceName(line)
			if primary := primaryCharacterPicture[name]; name != "" && primary != 0 {
				detail = strings.ReplaceAll(detail, fmt.Sprintf("<Subject %d>", n), fmt.Sprintf("<Subject %d>", primary))
			} else {
				primaryCharacterPicture[name] = n
			}
			continue
		}
		replacement := fmt.Sprintf("the reference from <Picture %d>", n)
		if strings.Contains(trimmed, "场景「") || strings.Contains(trimmed, "：场景") || strings.HasPrefix(trimmed, "场景") {
			replacement = fmt.Sprintf("the full-frame environment established by <Picture %d>", n)
		} else if strings.Contains(trimmed, "道具「") || strings.Contains(trimmed, "：道具") || strings.HasPrefix(trimmed, "道具") {
			replacement = fmt.Sprintf("the prop matching <Picture %d>", n)
		}
		detail = strings.ReplaceAll(detail, fmt.Sprintf("<Subject %d>", n), replacement)
	}
	return detail
}

var h3StoryboardEnglishPictureBindingPattern = regexp.MustCompile(`(?:the full-frame environment established by |the environment established by |the full-frame state established by |the prop matching |the prop shown in |the reference from )(<Picture [0-9]+>)`)

// localizeH3StoryboardPictureBindings keeps the storyboard body in one language.
// Picture bindings are generated in English for video prompts; spliced into
// Chinese prose they read as "摄影机位于the environment established by <Picture 4>东侧".
func localizeH3StoryboardPictureBindings(detail string) string {
	if !h3BriefHanOutsideNamePattern.MatchString(h3StoryboardEnglishPictureBindingPattern.ReplaceAllString(detail, "")) {
		return detail
	}
	return h3StoryboardEnglishPictureBindingPattern.ReplaceAllStringFunc(detail, func(phrase string) string {
		picture := h3StoryboardEnglishPictureBindingPattern.FindStringSubmatch(phrase)[1]
		switch {
		case strings.Contains(phrase, "environment"):
			return picture + " 所示环境"
		case strings.Contains(phrase, "state"):
			return picture + " 所示画面状态"
		case strings.Contains(phrase, "prop"):
			return picture + " 中的道具"
		}
		return picture
	})
}

var h3StoryboardPictureTagPattern = regexp.MustCompile(`<Picture\s+([1-9][0-9]*)>`)
var h3StoryboardSubjectTagPattern = regexp.MustCompile(`<Subject\s+([1-9][0-9]*)>`)
var h3StoryboardShotPattern = regexp.MustCompile(`\[Shot\s+([1-9][0-9]*)\]`)

func validateH3StoryboardPrompt(prompt string, referenceLines []string) error {
	issues := []string{}
	detail := h3PromptSection(prompt, "detailed_description:")
	if detail == "" {
		detail = prompt
	}
	shots := h3StoryboardShotPattern.FindAllStringSubmatch(detail, -1)
	if len(shots) != 1 || shots[0][1] != "1" {
		issues = append(issues, "静态分镜必须且只能包含一个[Shot 1]")
	}
	characterPictures := map[int]bool{}
	primaryCharacterPicture := map[string]int{}
	for i, line := range referenceLines {
		trimmed := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		if strings.Contains(trimmed, "角色「") || strings.Contains(trimmed, "角色造型「") || strings.HasPrefix(trimmed, "角色") {
			name := storyboardCharacterReferenceName(line)
			if name == "" || primaryCharacterPicture[name] == 0 {
				characterPictures[i+1] = true
				primaryCharacterPicture[name] = i + 1
			}
		}
	}
	for _, match := range h3StoryboardSubjectTagPattern.FindAllStringSubmatch(prompt, -1) {
		index, _ := strconv.Atoi(match[1])
		if index > len(referenceLines) || !characterPictures[index] {
			issues = append(issues, fmt.Sprintf("%s没有对应当前人物参考图；场景和道具只能作为Picture约束", match[0]))
		}
	}
	for _, match := range h3StoryboardPictureTagPattern.FindAllStringSubmatch(prompt, -1) {
		index, _ := strconv.Atoi(match[1])
		if index > len(referenceLines) {
			issues = append(issues, fmt.Sprintf("%s超出当前%d张参考图", match[0], len(referenceLines)))
		}
	}
	if strings.Contains(detail, "<d>") || strings.Contains(detail, "</d>") {
		issues = append(issues, "静态分镜不得包含Dialogue标签")
	}
	if issue := storyboardSubjectTopologyIssue(detail); issue != "" {
		issues = append(issues, issue)
	}
	if len(issues) > 0 {
		return fmt.Errorf("%s", strings.Join(uniqueStrings(issues), "；"))
	}
	return nil
}

func stripH3StoryboardConstraintNoise(value string) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			kept = append(kept, line)
			continue
		}
		if strings.Contains(trimmed, "五帧候选批次保持同一瞬间") || strings.HasPrefix(trimmed, "静态候选帧硬约束") || strings.HasPrefix(trimmed, "负向硬约束") {
			continue
		}
		// Historical prompts may retain the expanded negative list without its heading.
		// It is execution metadata, not positive storyboard composition content.
		if (strings.HasPrefix(trimmed, "禁止") || strings.HasPrefix(trimmed, "不要")) && strings.Count(trimmed, "，")+strings.Count(trimmed, ",") >= 2 {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func buildH3StoryboardPrompt(sc *models.Scene, p *models.Project, referenceLines []string) string {
	definitions, retention, subjects := h3StoryboardSubjects(referenceLines)
	detail := stripH3StoryboardConstraintNoise(sanitizeH3ReferencePrompt(h3PromptSection(sc.ImagePrompt, "detailed_description:")))
	if detail == "" {
		detail = stripH3StoryboardConstraintNoise(sanitizeH3ReferencePrompt(strings.TrimSpace(sc.ImagePrompt)))
	}
	if detail == "" {
		detail = strings.TrimSpace(sc.Content)
	}
	detail = strings.TrimSpace(strings.TrimPrefix(detail, "[Shot 1]"))
	detail = strings.TrimSpace(h3StoryboardSubjectPrefixPattern.ReplaceAllString(detail, ""))
	detail = replaceNonCharacterStoryboardSubjects(detail, referenceLines)
	detail = localizeH3StoryboardPictureBindings(detail)
	detail = enforceStoryboardDirectionalTopology(detail)
	detail = compactStaticVisualPrompt(detail, 1800)
	if h3ClosedNetCuePattern.MatchString(sc.Content+" "+detail) && !strings.Contains(detail, "闭合三维柔性网袋") {
		detail += "\n空间拓扑硬约束：包裹人物的网必须形成贴近躯干和四肢、前后左右收拢的闭合三维柔性网袋；网绳从身体正面、两侧延续并绕到背后，人物双脚仍接触地面。禁止竖直平面网、网球网、排球网、横杆、晾晒架、把人物悬挂在网上、身体只位于网的一侧。"
	}
	style := ""
	if p != nil {
		style = strings.TrimSpace(p.Style)
	}
	summary := "[reference generation] 使用已定义的Picture约束生成一张目标静止分镜画面。"
	subjectSentence := ""
	if len(subjects) > 0 {
		summary = "[reference generation] " + strings.Join(subjects, "、") + "作为画面人物，场景与道具Picture仅约束环境和物件外观，共同构成一张目标静止分镜画面。"
		subjectSentence = "画面中的人物主体为" + strings.Join(subjects, "、") + "。"
	}
	// 已保存的提示词可能已经由本函数编译过；再次提交必须保持幂等，避免重复前缀和画风。
	if subjectSentence != "" {
		for strings.HasPrefix(detail, subjectSentence) {
			detail = strings.TrimSpace(strings.TrimPrefix(detail, subjectSentence))
		}
	}
	detailPrefix := "[Shot 1] " + subjectSentence
	if style != "" {
		styleLine := "视觉风格：" + style
		for strings.Contains(detail, styleLine) {
			detail = strings.TrimSpace(strings.Replace(detail, styleLine, "", 1))
		}
		// A body that already names the style ("真人写实电影化的固定中景") does not need it twice.
		if !strings.Contains(detail, style) {
			detail += "\n" + styleLine
		}
	}
	return "subject_definitions:\n" + strings.Join(definitions, "\n") +
		"\n\nsummary:\n" + summary +
		"\n\nretention_analysis:\n" + strings.Join(retention, "\n") +
		"\n\ndetailed_description:\n" + detailPrefix + detail +
		"\n\noverall_soundscape:\nN/A\n\nnon_diegetic_music:\nN/A"
}

func outfitReferenceFile(outfit models.CharacterOutfit) string {
	if outfit.Sheet != "" {
		return outfit.Sheet
	}
	return outfit.Image
}

func (s *ProjectService) sceneOutfitsByCharacter(sc *models.Scene) map[uint]models.CharacterOutfit {
	out := map[uint]models.CharacterOutfit{}
	for _, outfit := range s.sceneCharacterOutfits(sc) {
		out[outfit.CharacterID] = outfit
	}
	return out
}

func (s *ProjectService) missingSceneCharacterReferences(sc *models.Scene, refs []FileMeta) []string {
	present := map[string]bool{}
	for _, ref := range refs {
		present[ref.Name] = true
	}
	names := visibleSceneCharacterNames(sc)
	if len(names) == 0 {
		return nil
	}
	var chars []models.Character
	s.db.Where("project_id = ? AND name IN ?", sc.ProjectID, names).Find(&chars)
	byName := map[string]models.Character{}
	for _, ch := range chars {
		byName[ch.Name] = ch
	}
	outfits := s.sceneOutfitsByCharacter(sc)
	missing := []string{}
	for _, name := range names {
		ch, ok := byName[name]
		if !ok || !s.sceneHasCharacter(sc, name) {
			continue
		}
		// 场景显式选择新形象后，该套装定妆照/四视图就是完整人物视觉参考，
		// 不再强制同时提交角色旧标准像或旧四视图。
		if outfit, selected := outfits[ch.ID]; selected {
			file := outfitReferenceFile(outfit)
			if file == "" || !present[file] {
				missing = append(missing, name+"（所选新形象缺少定妆照或四视图）")
			}
			continue
		}
		file := ch.Sheet
		if file == "" {
			file = ch.Portrait
		}
		if file == "" || !present[file] {
			missing = append(missing, name)
		}
	}
	return missing
}

func (s *ProjectService) generateClaimedSceneImage(sc *models.Scene, token string) error {
	if s.tasks == nil {
		s.failSceneImage(sc, token, "MiniMax H3 SelfLift 场景图生成依赖 ComfyUI 任务服务")
		return fmt.Errorf("MiniMax H3 SelfLift 场景图生成依赖 ComfyUI 任务服务")
	}

	// 认领后重新读取最新 Scene，避免提交调用方持有的旧提示词或旧参考图快照。
	var latest models.Scene
	if err := s.db.First(&latest, sc.ID).Error; err != nil {
		s.failSceneImage(sc, token, err.Error())
		return err
	}
	sc = &latest
	engine, engineErr := normalizeSceneImageEngine(sc.ImageEngine)
	if engineErr != nil {
		s.failSceneImage(sc, token, engineErr.Error())
		return engineErr
	}
	refs, lines, explicitRefs := s.selectedSceneReferenceFiles(sc, "krea2") // 旧数据库用途名；实际按 image_engine 提交
	if !explicitRefs {
		refs, lines = s.sceneImageReferenceFiles(sc)
	}
	if len(refs) == 0 && engine == ImageEngineMiniMaxH3 {
		s.failSceneImage(sc, token, "MiniMax H3 SelfLift 分镜候选至少需要选择一张参考图")
		return fmt.Errorf("MiniMax H3 SelfLift 分镜候选至少需要选择一张参考图")
	}
	maxRefs := maxSceneReferenceImages
	if engine == ImageEngineQwen21 {
		maxRefs = 16
	}
	if len(refs) > maxRefs {
		refs, lines = refs[:maxRefs], lines[:maxRefs]
	}
	// 参考图由用户最终选择：有新形象、标准像或其他可用参考就按实际列表提交。
	// 不再因缺少角色标准像/四视图阻止生成，也不静默补回用户取消的旧形象。

	templateCode := "minimax_h3_storyboard_candidates_selflift"
	if engine == ImageEngineQwen21 {
		templateCode = qwenTemplateCode(len(refs) > 0)
	}
	tpl, tplErr := enabledTemplateByCode(s.db, templateCode)
	if tplErr != nil {
		s.failSceneImage(sc, token, tplErr.Error())
		return tplErr
	}
	var p models.Project
	if err := s.db.First(&p, sc.ProjectID).Error; err != nil {
		s.failSceneImage(sc, token, err.Error())
		return err
	}
	// Scene supplies canonical facts; structured Shots are appended only for H3.
	// Qwen prompts must stay one continuous model-specific paragraph; Shot context is
	// already consumed by the explicit Qwen redesign action and must not be appended raw.
	compiledScene := *sc
	if engine != ImageEngineQwen21 {
		if heading, shotContext := s.sceneStoryboardDirectorContext(sc); strings.TrimSpace(shotContext) != "" {
			compiledScene.ImagePrompt = strings.TrimSpace(compiledScene.ImagePrompt) + "\n" + heading + "\n" + strings.TrimSpace(shotContext)
		}
	}
	prompt := buildH3StoryboardPrompt(&compiledScene, &p, lines)
	if engine == ImageEngineQwen21 {
		if err := validateQwenScenePrompt(compiledScene.ImagePrompt, len(lines)); err != nil {
			s.failSceneImage(sc, token, "Qwen场景提示词需要重新生成: "+err.Error())
			return fmt.Errorf("Qwen场景提示词需要重新生成: %w", err)
		}
		prompt = s.buildQwenSceneExecutionPrompt(&compiledScene, lines)
	} else if err := validateH3StoryboardPrompt(prompt, lines); err != nil {
		s.failSceneImage(sc, token, "MiniMax H3分镜提示词需要重新生成: "+err.Error())
		return fmt.Errorf("MiniMax H3分镜提示词需要重新生成: %w", err)
	}
	refNames := make([]string, 0, len(refs))
	for i, ref := range refs {
		refNames = append(refNames, fmt.Sprintf("Picture %d=%s/%s", i+1, ref.TaskID, ref.Name))
	}
	log.Printf("[storyboard-submit] project=%d scene=%d template=%s refs=[%s]\nprompt:\n%s", sc.ProjectID, sc.ID, templateCode, strings.Join(refNames, ", "), prompt)
	params := sceneImageTaskParams(engine, &p, sc.NegativePrompt)
	task, err := s.tasks.CreateTask(CreateTaskReq{
		TemplateID:        tpl.ID,
		Prompt:            prompt,
		Params:            params,
		Files:             map[string][]FileMeta{"ref_images": refs},
		ParentCandidateID: sc.ImageCandidateParentID,
	})
	if err != nil {
		s.failSceneImage(sc, token, "创建场景图任务失败: "+err.Error())
		return err
	}
	s.recordGenerationSnapshot(sc, "image", task, tpl, map[string][]FileMeta{"ref_images": refs})
	bound := s.db.Model(&models.Scene{}).
		Where("id = ? AND image_token = ? AND generation = ?", sc.ID, token, sc.Generation).
		Update("image_task_id", task.TaskID)
	if bound.Error != nil || bound.RowsAffected == 0 {
		_ = s.tasks.CancelTask(task.TaskID)
		if bound.Error != nil {
			return bound.Error
		}
		return fmt.Errorf("场景 %d 生成任务已过期", sc.Order)
	}
	go func() {
		if err := s.tasks.Execute(task.TaskID); err != nil && !errors.Is(err, errNoFreeGPU) {
			log.Printf("[project %d] scene %d execute MiniMax H3 SelfLift task %s failed: %v", sc.ProjectID, sc.Order, task.TaskID, err)
		}
	}()
	s.pushProject(nil)
	return nil
}

// sceneImageReferenceFiles uses the same stable order as explicit selection:
// visible characters, their outfits, the location, then plot props.
func (s *ProjectService) sceneImageReferenceFiles(sc *models.Scene) ([]FileMeta, []string) {
	pid := fmt.Sprint(sc.ProjectID)
	refs := make([]FileMeta, 0, maxSceneReferenceImages)
	lines := make([]string, 0, maxSceneReferenceImages)
	assets := s.sceneMatchedAssets(sc)
	selectedOutfits := s.sceneOutfitsByCharacter(sc)
	for _, ch := range s.sceneCharacterPortraits(sc) {
		if _, selected := selectedOutfits[ch.ID]; selected {
			continue
		}
		if len(refs) >= maxSceneReferenceImages {
			break
		}
		name, kind := ch.Sheet, "四视图"
		if name == "" {
			name, kind = ch.Portrait, "标准像"
		}
		if name == "" {
			continue
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, characterReferenceLine(len(refs), ch.Name, kind+"，人物身份与造型以参考图为准", s.confirmedCharacterAliases(sc.ProjectID, ch.Name)))
	}
	visibleCanonical := s.canonicalCharacterNames(sc.ProjectID, visibleSceneCharacterNames(sc))
	for _, outfit := range s.sceneCharacterOutfits(sc) {
		if outfit.Character != nil {
			matched := false
			for _, canonical := range visibleCanonical {
				if canonical == outfit.Character.Name {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if len(refs) >= maxSceneReferenceImages {
			break
		}
		name, kind := outfit.Sheet, "套装四视图"
		if name == "" {
			name, kind = outfit.Image, "竖版套装图"
		}
		if name == "" {
			continue
		}
		charName := "角色"
		if outfit.Character != nil {
			charName = outfit.Character.Name
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, characterReferenceLine(len(refs), charName, "造型套装「"+outfit.Name+"」"+kind, s.confirmedCharacterAliases(sc.ProjectID, charName)))
	}
	for _, a := range assets {
		if a.Kind != AssetKindLocation || a.Image == "" || len(refs) >= maxSceneReferenceImages {
			continue
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: a.Image})
		lines = append(lines, fmt.Sprintf("- <Picture %d>：场景「%s」环境与起始构图以参考图为准", len(refs), a.Name))
		break
	}
	for _, a := range assets {
		if a.Kind == AssetKindLocation {
			continue
		}
		if len(refs) >= maxSceneReferenceImages {
			break
		}
		name, kind := a.Image, "参考图"
		if a.Kind == AssetKindProp && a.Sheet != "" {
			name, kind = a.Sheet, "四视图"
		}
		if name == "" {
			continue
		}
		refs = append(refs, FileMeta{TaskID: pid, Name: name})
		lines = append(lines, fmt.Sprintf("- <Picture %d>：%s「%s」%s", len(refs), AssetKindLabel(a.Kind), a.Name, kind))
	}
	return refs, lines
}

// GenerateAllImages 生成项目内所有 pending 场景画面（限流并发）
func (s *ProjectService) GenerateAllImages(p *models.Project, episodeN int) (int, error) {
	var scenes []models.Scene
	query := s.db.Where("project_id = ? AND status = ?", p.ID, "pending")
	if episodeN > 0 {
		generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
		if err != nil {
			return 0, err
		}
		query = query.Where("episode_n = ? AND generation = ?", episodeN, generation)
	}
	query.Order("`order`").Find(&scenes)
	if len(scenes) > 0 {
		s.db.Model(p).Updates(map[string]any{"status": "producing", "error": ""})
	}
	started := 0
	for i := range scenes {
		if err := s.StartSceneImage(&scenes[i]); err != nil {
			log.Printf("[project %d] scene %d image failed: %v", p.ID, scenes[i].Order, err)
			continue
		}
		started++
	}
	return started, nil
}

// scenePortraitRefs 加载场景出场角色的标准像，转为图生图参考图列表（方舟 image 字段，多角色传多张）。
// 返回 (参考图列表, 与参考图顺序一一对应的「参考图 N → 角色名」描述行)，供提示词关联角色。
func (s *ProjectService) scenePortraitRefs(sc *models.Scene) ([]ImageRef, []string, error) {
	chars := s.sceneCharacterPortraits(sc)
	if len(chars) == 0 {
		return nil, nil, nil
	}
	refs := make([]ImageRef, 0, len(chars))
	lines := make([]string, 0, len(chars))
	for _, ch := range chars {
		name := ch.Sheet
		kind := "四视图"
		if name == "" {
			name = ch.Portrait
			kind = "标准像"
		}
		if name == "" || len(refs) >= maxSceneReferenceImages {
			continue
		}
		abs := filepath.Join(s.cfg.Comfy.ComfyDir, "input", fmt.Sprintf("%d", sc.ProjectID), name)
		f, err := s.remote.Open(abs)
		if err != nil {
			log.Printf("[project %d] open character reference %s: %v", sc.ProjectID, abs, err)
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			continue
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		if ext == "jpg" {
			ext = "jpeg"
		}
		if ext != "jpeg" && ext != "png" && ext != "webp" {
			ext = "jpeg"
		}
		refs = append(refs, ImageRef{URL: fmt.Sprintf("data:image/%s;base64,%s", ext, base64.StdEncoding.EncodeToString(data))})
		lines = append(lines, fmt.Sprintf("- 图%d：角色 %s %s（%s）", len(refs), ch.Name, kind, strings.TrimSpace(ch.Trait)))
	}
	return refs, lines, nil
}

func (s *ProjectService) failScene(sc *models.Scene, errMsg string) {
	s.db.Model(sc).Updates(map[string]any{"status": "failed", "error": errMsg})
	s.updateProjectStatus(sc.ProjectID)
	s.pushProject(nil)
}

func (s *ProjectService) failSceneImage(sc *models.Scene, token, errMsg string) {
	// 重新生成失败时保留旧画面（回退 image_ready）；首次生成失败则 failed
	status := "failed"
	if sc.ImageFile != "" {
		status = "image_ready"
	}
	s.db.Model(&models.Scene{}).Where("id = ? AND image_token = ?", sc.ID, token).
		Updates(map[string]any{"status": status, "error": errMsg, "image_token": "", "image_task_id": ""})
	s.updateProjectStatus(sc.ProjectID)
	s.pushProject(nil)
}

// ---------- 场景视频生成（本地 L40 / MiniMax H3 i2v） ----------

// restoreLegacyProjectInput 兼容 Windows 上曾使用 Linux 默认 /opt/comfyUI 时，
// Go 将其落在当前盘符根目录的旧文件。找到后复制到当前配置的 input 目录。
func (s *ProjectService) restoreLegacyProjectInput(projectID uint, name string) error {
	if name == "" || s.upload == nil || s.remote == nil || s.remote.Enabled() {
		return nil
	}
	target := filepath.Join(s.upload.InputDir(), fmt.Sprint(projectID), filepath.Base(name))
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	wd, _ := os.Getwd()
	volume := filepath.VolumeName(wd)
	legacy := filepath.Join(volume+string(os.PathSeparator), "opt", "comfyUI", "input", fmt.Sprint(projectID), filepath.Base(name))
	data, err := os.ReadFile(legacy)
	if err != nil {
		return fmt.Errorf("分镜图片不存在: %s（旧目录 %s 也未找到）", target, legacy)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

const (
	h3CombatRef2VTemplate           = "minimax_h3_ref2v_combat"
	h3AudioDrivenRef2VTemplate      = "minimax_h3_audio_driven_ref2v"
	h3AudioDrivenT8EnhancedTemplate = "minimax_h3_audio_driven_ref2v_t8_enhanced"
	h3VideoThenAudioMuxTemplate     = "minimax_h3_video_then_audio_mux"
	// h3Ref2V3DTemplate 与 minimax_h3_ref2v 同一工作流，另接一条 ref_videos（3D 白模/深度序列）。
	h3Ref2V3DTemplate = "minimax_h3_ref2v_3d"
)

func isH3Ref2VTemplate(templateCode string) bool {
	switch strings.TrimSpace(templateCode) {
	case "minimax_h3_ref2v", "minimax_h3_ref2v_single", h3CombatRef2VTemplate, h3AudioDrivenRef2VTemplate, h3AudioDrivenT8EnhancedTemplate, h3VideoThenAudioMuxTemplate, h3Ref2V3DTemplate:
		return true
	default:
		return false
	}
}

// scene3DRefVideo 场景选中的 3D 结构参考视频文件名（素材库里 clay-seq-….mp4 这类）。
func scene3DRefVideo(sc *models.Scene) string {
	if sc == nil {
		return ""
	}
	return strings.TrimSpace(sc.Video3DRefVideo)
}

// scene3DRefVideoFiles 把 3D 参考视频包成模板的 ref_videos 输入。
// 旧版共享素材的兼容默认；生产提交还会按上传登记解析当前项目的 material_p<ID> 目录。
func scene3DRefVideoFiles(sc *models.Scene) map[string][]FileMeta {
	name := scene3DRefVideo(sc)
	if name == "" {
		return nil
	}
	return map[string][]FileMeta{"ref_videos": {{TaskID: "materials", Name: name}}}
}

// resolveScene3DRefVideoFiles follows the registered upload directory, never another project's.
// Shared/legacy clips keep their old materials path; project-owned Studio uploads use material_p<ID>.
func (s *ProjectService) resolveScene3DRefVideoFiles(sc *models.Scene) (map[string][]FileMeta, error) {
	files := scene3DRefVideoFiles(sc)
	if files == nil {
		return nil, nil
	}
	name, err := safeFileSegment(scene3DRefVideo(sc), "3D 参考视频文件名")
	if err != nil {
		return nil, err
	}
	for _, taskID := range []string{fmt.Sprintf("material_p%d", sc.ProjectID), "materials"} {
		var registered models.UploadFile
		if err := s.db.Where("task_id = ? AND name = ? AND type = ?", taskID, name, "video").Limit(1).Find(&registered).Error; err != nil {
			return nil, fmt.Errorf("读取 3D 参考视频登记失败: %w", err)
		}
		if registered.ID != 0 {
			return map[string][]FileMeta{"ref_videos": {{TaskID: taskID, Name: name}}}, nil
		}
	}
	return files, nil
}

func hasAuditedCombatShots(shots []models.Shot) bool {
	for _, shot := range shots {
		if strings.TrimSpace(shot.DirectorSource) == "fight-video-action-design" {
			return true
		}
	}
	return false
}

func sceneVideoTemplateRequiresImage(templateCode string) bool {
	return templateCode != "minimax_h3_t2v"
}

func stableSceneVideoSeed(templateCode, prompt string, files map[string][]FileMeta, duration float64, width, height int) int64 {
	var identity strings.Builder
	fmt.Fprintf(&identity, "template=%s\nduration=%.3f\nsize=%dx%d\nprompt=%s\n", strings.TrimSpace(templateCode), duration, width, height, strings.TrimSpace(prompt))
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for index, file := range files[key] {
			fmt.Fprintf(&identity, "%s[%d]=%s/%s\n", key, index, file.TaskID, file.Name)
		}
	}
	sum := sha256.Sum256([]byte(identity.String()))
	// ComfyUI seed widgets cap integer inputs at 2^50. Keep the stable hash inside
	// that inclusive range so validation succeeds while identical inputs stay reproducible.
	return int64(binary.BigEndian.Uint64(sum[:8])%uint64(maxComfyGenerationSeed)) + 1
}

// GenerateSceneVideo 创建场景视频任务；T2V可无分镜图，其余模板要求相应画面输入。
// 用户主动生成/重新生成时使用新的随机 seed；失败任务的快照重试由 TaskService 保留原参数。
func (s *ProjectService) GenerateSceneVideo(p *models.Project, sc *models.Scene) error {
	if err := s.validateSceneReferenceBindings(sc); err != nil {
		return err
	}
	var latest models.Scene
	if err := s.db.First(&latest, sc.ID).Error; err != nil {
		return err
	}
	sc = &latest
	structuredShots, err := s.currentSceneDirectorShots(sc)
	if err != nil {
		return err
	}
	dialogues := s.sceneVideoDialogues(sc)
	for _, dialogue := range dialogues {
		if err := validateDialogueSpeaker(dialogue); err != nil {
			return err
		}
	}
	if sc.VideoLocked {
		return fmt.Errorf("场景 %d 的视频已锁定，请先解锁", sc.Order)
	}
	if s.continuity != nil {
		if err := s.continuity.PrepareScene(sc); err != nil {
			return err
		}
	}
	// A saved execution prompt is user-reviewed production input. Source drift and
	// prompt diagnostics are advisory only; MiniMax H3 is intentionally tolerant
	// and must receive the exact text the user chose to submit.
	if math.IsNaN(sc.Duration) || math.IsInf(sc.Duration, 0) || sc.Duration <= 0 {
		return fmt.Errorf("场景 %d 的视频时长必须是有效正数", sc.Order)
	}
	videoW, videoH := aspectVideoSize(p.AspectRatio, s.videoResolution())
	pid := fmt.Sprintf("%d", p.ID)
	ref3DFiles, err := s.resolveScene3DRefVideoFiles(sc)
	if err != nil {
		return err
	}
	assemble := func(override string) (string, string, map[string][]FileMeta) {
		code, prompt, files := s.buildSceneVideoSpec(sc, pid, override)
		if isH3Ref2VTemplate(code) {
			// Current storyboard and continuity frames are assembled before capability validation,
			// so the catalog validates the exact request that will be submitted.
			refFiles, refLines, _ := s.sceneVideoContinuityReferences(sc, pid)
			if len(refFiles) > 0 {
				dubs := s.sceneVideoDialogues(sc)
				prompt = resolveRef2VSubmissionPrompt(sc, p, dubs, refLines)
				shots, _ := s.currentSceneDirectorShots(sc)
				shots = s.ensureShotDialogueRanges(sc.ID, shots)
				prompt = normalizeSavedH3Audio(prompt, dubs, refLines, shots)
				prompt = s.applySceneShotTimeline(sc, prompt)
				if files == nil {
					files = map[string][]FileMeta{}
				}
				files["ref_images"] = append(files["ref_images"], refFiles...)
			}
		}
		if code == h3Ref2V3DTemplate || code == h3SolarRendererTemplate {
			if ref3D := ref3DFiles; ref3D != nil {
				if files == nil {
					files = map[string][]FileMeta{}
				}
				for key, items := range ref3D {
					files[key] = append(files[key], items...)
				}
			}
		}
		return code, prompt, files
	}
	requestedTemplate := enforceSceneModeVideoTemplate(sc, sc.VideoTemplate)
	if hasAuditedCombatShots(structuredShots) {
		if err := validateCombatShotProvenance(structuredShots); err != nil {
			return err
		}
		requestedTemplate = h3CombatRef2VTemplate
	}
	if scene3DRefVideo(sc) != "" {
		// 选了 3D 结构参考视频：只有 Ref2V 家族有 ref_videos 通路。别静默丢掉参考，
		// 首尾帧/武戏专用/纯文生视频一律明确拒绝。
		if requestedTemplate == h3SolarRendererTemplate {
			// SolarRenderer 自带结构视频通路，保持用户选择。
		} else if requestedTemplate == "" || isH3Ref2VTemplate(requestedTemplate) {
			requestedTemplate = h3Ref2V3DTemplate
		} else {
			return fmt.Errorf("场景 %d 的模板 %s 没有 3D 视频参考通路；请改用参考生视频模板或清掉 3D 参考视频", sc.Order, requestedTemplate)
		}
	}
	tplCode, promptText, videoFiles := assemble(requestedTemplate)
	if strings.TrimSpace(sc.VideoPromptMasterZH) != "" {
		// Source/reference inputs alone are not a saved English execution draft.
		if strings.TrimSpace(sc.VideoFullPrompt) == "" {
			return fmt.Errorf("场景 %d 尚未翻译并确认视频提示词", sc.Order)
		}
		// Prefer the saved execution draft for this selection; a later template fallback
		// can reassemble the prompt. Retain legacy saved-English compatibility:
		// confirmation/source hashes are not a submission freshness gate.
		promptText = sc.VideoFullPrompt
	}
	if isReviewedAudioVideoTemplate(tplCode) {
		var err error
		videoFiles, err = s.attachReviewedSceneAudio(sc, videoFiles)
		if err != nil {
			return err
		}
	}
	if tplCode == h3SolarRendererTemplate {
		// 在目录能力校验之前报出具体缺什么。
		if len(videoFiles["ref_videos"]) == 0 {
			return fmt.Errorf("场景 %d 的 SolarRenderer 模板需要 3D 结构视频；请先选择 3D 编辑器导出的 24fps 结构视频", sc.Order)
		}
		if len(videoFiles["first_frame"]) == 0 {
			return fmt.Errorf("场景 %d 的 SolarRenderer 模板缺少首帧；请手动指定首帧，或将分镜图的视频角色设为 start", sc.Order)
		}
	}
	duration := normalizeSceneDuration(sc.Duration)
	catalog := NewModelCatalogService(s.db)
	tpl, selectionErr := catalog.ValidateVideoSelection(tplCode, videoFiles, duration)
	if selectionErr != nil {
		fallbackCode := "minimax_h3_ref2v"
		if scene3DRefVideo(sc) != "" {
			return fmt.Errorf("3D 结构参考视频模板 %s 不可用，禁止回退并丢弃已选参考视频: %w", tplCode, selectionErr)
		}
		if tplCode == h3CombatRef2VTemplate {
			return fmt.Errorf("武戏专用视频模板 %s 不可用，禁止回退普通模板: %w", tplCode, selectionErr)
		}
		if strings.TrimSpace(sc.VideoTemplate) != "" || tplCode == fallbackCode {
			return fmt.Errorf("所选视频模板 %s 不支持当前输入或时长: %w", tplCode, selectionErr)
		}
		tplCode, promptText, videoFiles = assemble(fallbackCode)
		tpl, selectionErr = catalog.ValidateVideoSelection(tplCode, videoFiles, duration)
		if selectionErr != nil {
			return fmt.Errorf("所选视频模板不可用且回退模板也不可用: %w", selectionErr)
		}
	}
	// Validate the actual role-aware frame bindings, not the mere existence of a
	// storyboard image: keyframe/end/none must never be silently promoted to first frame.
	if tplCode == "minimax_h3_i2v" || tplCode == "minimax_h3_storyboard_candidates_selflift" {
		if len(videoFiles["first_frame"]) == 0 {
			return fmt.Errorf("场景 %d 所选图生视频模板缺少首帧；请手动指定首帧，或将分镜图的视频角色设为 start", sc.Order)
		}
	}
	if tplCode == h3SolarRendererTemplate {
		structure := s.solarRendererStructureInfo(videoFiles)
		if err := validateSolarRendererInputs(sc.Order, solarRendererFrameCount(duration), structure); err != nil {
			return err
		}
		_, solarRefLines, _ := s.sceneVideoContinuityReferences(sc, pid)
		promptText = buildSolarRendererPrompt(promptText, solarRendererConditionForMode(structure.Mode), solarRefLines, dialogues)
		videoW, videoH = solarRendererVideoSize(p.AspectRatio)
	}
	if tplCode == "minimax_h3_first_last" {
		if len(videoFiles["first_frame"]) == 0 {
			return fmt.Errorf("场景 %d 首尾帧模板缺少首帧；请手动指定首帧，或将分镜图的视频角色设为 start", sc.Order)
		}
		if len(videoFiles["last_frame"]) == 0 {
			return fmt.Errorf("场景 %d 首尾帧模板缺少尾帧；请手动指定尾帧，或将分镜图的视频角色设为 end", sc.Order)
		}
	}
	var finalReferenceLines []string
	if isH3Ref2VTemplate(tplCode) {
		_, finalReferenceLines, _ = s.sceneVideoContinuityReferences(sc, pid)
	}
	if tplCode == h3Ref2V3DTemplate {
		// 有 3D 结构参考片时才写 <Video 1>：这是 H3 认标签的唯一通路，
		// 措辞固定（见 h3_video1_structure_reference.go），不交给模型自由发挥。
		promptText = injectH3Video1StructureReference(promptText)
	}
	if issues := validateFinalH3Submission(promptText, tplCode, duration, finalReferenceLines, dialogues, structuredShots); len(issues) > 0 {
		// MiniMax H3 tolerates imperfect prompt prose and protocol spelling. These
		// diagnostics must never block a user-reviewed prompt from reaching the
		// model; only executable constraints above (template, inputs and duration)
		// remain hard failures.
		log.Printf("[h3-prompt-warning] scene=%d template=%s issues=%q", sc.ID, tplCode, strings.Join(issues, "；"))
	}
	if sc.ImageFile != "" {
		if err := s.restoreLegacyProjectInput(sc.ProjectID, sc.ImageFile); err != nil {
			return err
		}
	}
	claimQuery := s.db.Model(&models.Scene{}).Where("id = ? AND project_id = ? AND generation = ? AND (archived = ? OR archived IS NULL) AND status IN ?", sc.ID, p.ID, sc.Generation, false, []string{"pending", "image_ready", "video_ready", "failed"})
	claim := claimQuery.Updates(map[string]any{"status": "video_creating", "error": ""})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected == 0 {
		return fmt.Errorf("场景 %d 已在生成或状态已变化", sc.Order)
	}
	videoFileNames := []string{}
	for _, key := range []string{"ref_images", "ref_videos", "first_frame", "last_frame"} {
		for i, ref := range videoFiles[key] {
			videoFileNames = append(videoFileNames, fmt.Sprintf("%s[%d]=%s/%s", key, i, ref.TaskID, ref.Name))
		}
	}
	log.Printf("[video-submit] project=%d scene=%d template=%s files=[%s]\nprompt:\n%s", sc.ProjectID, sc.ID, tplCode, strings.Join(videoFileNames, ", "), promptText)
	seed := randomGenerationSeed()
	var combatLoras []CombatLora
	if tplCode == combatTemplateCode {
		resolved, resolveErr := resolveCombatLorasDB(s.db, p.ID, sc.ID)
		if resolveErr != nil {
			s.failScene(sc, "读取武戏 LoRA 配置失败: "+resolveErr.Error())
			return resolveErr
		}
		// A non-nil empty slice is intentional: custom empty means all LoRAs off.
		combatLoras = cloneCombatLoras(resolved.Config.Loras)
	}
	task, err := s.tasks.CreateTask(CreateTaskReq{
		TemplateID: tpl.ID,
		Prompt:     promptText,
		Params: map[string]any{
			"width": videoW, "height": videoH, "duration": normalizeSceneDuration(sc.Duration),
			"steps": 8, "cfg": 1.0, "fps": 24, "seed": seed, "ref_image_size": "match",
			"audio_scene_start": 0.0, "audio_scene_duration": 0.0, "audio_warmup": 0.0, "audio_cooldown": 0.0,
			"audio_policy": "source_only", "source_gain_db": 0.0, "generated_gain_db": -12.0,
			"duck_generated": 0.75, "peak_limit_dbfs": -1.0, "output_sample_rate": "source",
			"free_vram_override_gb": 0.0, "max_av_delta_ms": 50.0, "fail_on_av_mismatch": true,
		},
		Files:             videoFiles,
		ParentCandidateID: sc.VideoCandidateParentID,
		CombatLoras:       combatLoras,
	})
	if err != nil {
		s.failScene(sc, "创建视频任务失败: "+err.Error())
		return err
	}
	s.recordGenerationSnapshot(sc, "video", task, tpl, videoFiles)
	updated := s.db.Model(&models.Scene{}).Where("id = ? AND generation = ? AND status = ?", sc.ID, sc.Generation, "video_creating").Updates(map[string]any{
		"video_task_id": task.TaskID,
		"status":        "video_pending", "error": "",
	})
	if updated.Error != nil || updated.RowsAffected == 0 {
		_ = s.tasks.CancelTask(task.TaskID)
		if updated.Error != nil {
			return updated.Error
		}
		return fmt.Errorf("场景 %d 视频任务已过期", sc.Order)
	}
	if s.continuity != nil {
		s.continuity.InvalidateDependents(sc.ID, "来源视频重新生成，请重新选择衔接帧")
	}
	go func() {
		// 视频生成并发由 TaskService 全局限流（video_concurrency 平台设置），此处直接提交
		if err := s.tasks.Execute(task.TaskID); err != nil {
			log.Printf("[project %d] scene %d video execute failed: %v", p.ID, sc.Order, err)
		}
	}()
	s.pushProject(nil)
	return nil
}

// GenerateAllVideos 为所有画面就绪的场景创建视频任务
func (s *ProjectService) GenerateAllVideos(p *models.Project, episodeN int) (int, error) {
	var scenes []models.Scene
	query := s.db.Where("project_id = ? AND status IN ?", p.ID, []string{"image_ready", "failed"})
	if episodeN > 0 {
		generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
		if err != nil {
			return 0, err
		}
		query = query.Where("episode_n = ? AND generation = ?", episodeN, generation)
	}
	query.Order("`order`").Find(&scenes)
	if len(scenes) > 0 {
		s.db.Model(p).Updates(map[string]any{"status": "producing", "error": ""})
	}
	created := 0
	for i := range scenes {
		if err := s.GenerateSceneVideo(p, &scenes[i]); err != nil {
			log.Printf("[project %d] scene %d video failed: %v", p.ID, scenes[i].Order, err)
			continue
		}
		created++
	}
	return created, nil
}

// CancelSceneVideo 停止场景视频生成：取消 ComfyUI 任务并回退到画面就绪（不会自动重试）
func (s *ProjectService) CancelSceneVideo(p *models.Project, sc *models.Scene) error {
	if sc.VideoTaskID != "" {
		_ = s.tasks.StopTask(sc.VideoTaskID)
	}
	updated := s.db.Model(&models.Scene{}).
		Where("id = ? AND project_id = ? AND generation = ? AND status IN ?",
			sc.ID, p.ID, sc.Generation, []string{"video_creating", "video_pending", "video_running"}).
		Updates(map[string]any{
			"status": "image_ready", "error": "用户停止生成",
		})
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected == 0 {
		return fmt.Errorf("场景 %d 当前无进行中的视频生成", sc.Order)
	}
	s.updateProjectStatus(p.ID)
	s.pushProject(nil)
	return nil
}

func (s *ProjectService) syncGenerationOutputs() {
	s.syncDialogueAudioTasks()
	s.syncMusic3Candidates()
	s.syncCharacterVoiceExtractions()
	s.syncCharacterPortraits()
	s.syncAssetImages()
	s.syncLocationDesigns()
	s.syncStudioLocations()
	if s.characterLooks != nil {
		s.characterLooks.SyncImages()
		s.characterLooks.SyncOutfitImages()
		s.characterLooks.SyncAgeStagePortraits()
	}
	s.syncSheets()
	s.syncSceneImages()
	s.syncSceneVideos()
	s.syncDetachedCandidateRetries()
}

func (s *ProjectService) hasRecentGenerationTasks() bool {
	var count int64
	cutoff := time.Now().Add(-30 * time.Second)
	err := s.db.Model(&models.Task{}).
		Where("status IN ? OR updated_at >= ?", []string{"pending", "queued", "running"}, cutoff).
		Limit(1).Count(&count).Error
	return err == nil && count > 0
}

// WatchSceneVideos polls output tables only while tasks are active or recently completed.
func (s *ProjectService) WatchSceneVideos() {
	s.recoverInterruptedProjects()
	// One startup reconciliation recovers terminal task output left by a previous process.
	s.syncGenerationOutputs()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		ticks := 0
		for {
			select {
			case <-s.stopped:
				return
			case <-ticker.C:
				ticks++
				// 高频：有在跑/刚跑完的任务就同步。低频：场景仍停在「生成中」说明结果没取回，
				// 一次瞬时下载失败不该把场景永久卡在 video_running，所以每 60 秒兜底对账一次。
				if s.hasRecentGenerationTasks() || (ticks%20 == 0 && s.hasUnsavedSceneOutputs()) {
					s.syncGenerationOutputs()
				}
				s.advanceAutoPipelines()
			}
		}
	}()
}

// hasUnsavedSceneOutputs 是否还有场景停在视频生成中（可能上游早已结束但结果没落库）。
func (s *ProjectService) hasUnsavedSceneOutputs() bool {
	var count int64
	err := s.db.Model(&models.Scene{}).
		Where("status IN ?", []string{"video_pending", "video_running"}).
		Limit(1).Count(&count).Error
	return err == nil && count > 0
}

func (s *ProjectService) recoverInterruptedProjects() {
	// ComfyUI-backed dialogue tasks are durable and retain their CAS binding across restart.
	// Native in-process synthesis has no durable task and must fail explicitly for retry.
	s.db.Model(&models.Dialogue{}).Where("status = ? AND audio_task_id = ''", "synthesizing").Updates(map[string]any{
		"status": "failed", "audio_token": "", "audio_task_hash": "", "error": "服务重启，本机配音合成已中断，请重试",
	})
	s.db.Model(&models.Dialogue{}).Where("status = ? AND audio_task_id <> '' AND NOT EXISTS (SELECT 1 FROM tasks WHERE tasks.task_id = dialogues.audio_task_id)", "synthesizing").Updates(map[string]any{
		"status": "failed", "audio_token": "", "audio_task_id": "", "audio_task_hash": "", "error": "服务重启，配音任务记录缺失，请重试",
	})
	// TaskService recovers durable tasks. Never detach a Scene from a persisted task: the
	// project synchronizer will project its eventual success/failure back to that same Scene.
	s.db.Model(&models.Scene{}).Where("status = ? AND image_task_id = ''", "image_pending").
		Updates(map[string]any{"status": "pending", "image_token": "", "error": "服务重启，画面任务已重新排队"})
	s.db.Model(&models.Scene{}).Where("status = ? AND video_task_id = ''", "video_creating").
		Updates(map[string]any{"status": "image_ready", "error": "服务重启，视频任务未创建，请重试"})
	s.db.Model(&models.Scene{}).Where("status IN ? AND (video_task_id = '' OR NOT EXISTS (SELECT 1 FROM tasks WHERE tasks.task_id = scenes.video_task_id))", []string{"video_pending", "video_running"}).
		Updates(map[string]any{"status": "image_ready", "video_task_id": "", "error": "服务重启，视频任务记录缺失，请重试"})
	// Auto-pipeline merges are restartable from immutable SceneOrder. Manual merges have no
	// owner loop after restart, so fail explicitly instead of remaining pending forever.
	s.db.Exec("UPDATE merge_tasks SET status = 'pending', error = '' WHERE status = 'running' AND EXISTS (SELECT 1 FROM projects WHERE projects.id = merge_tasks.project_id AND projects.auto_generate = ? AND projects.pipeline_stage = ?)", true, "merge")
	s.db.Exec("UPDATE merge_tasks SET status = 'failed', error = ? WHERE status = 'running'", "服务重启，合并已中断，请重试")
	s.db.Model(&models.Project{}).Where("pipeline_stage = ?", "script_running").Update("pipeline_stage", "script")
	s.db.Model(&models.Project{}).Where("pipeline_stage = ?", "plan_running").Update("pipeline_stage", "plan")
	s.db.Model(&models.Project{}).Where("pipeline_stage = ?", "script_manual").
		Updates(map[string]any{"pipeline_stage": "", "auto_generate": false, "error": "服务重启，剧本生成已中断，请重试"})
}

func (s *ProjectService) advanceAutoPipelines() {
	var projects []models.Project
	if err := s.db.Where("auto_generate = ? AND pipeline_stage IN ?", true,
		[]string{"plan", "script", "images", "videos", "merge"}).Find(&projects).Error; err != nil {
		return
	}
	for _, p := range projects {
		go s.advancePipeline(p.ID)
	}
}

func (s *ProjectService) advancePipeline(projectID uint) {
	var p models.Project
	if err := s.db.First(&p, projectID).Error; err != nil || !p.AutoGenerate {
		return
	}
	episodeN := p.PipelineEpisode
	if episodeN <= 0 {
		episodeN = 1
	}
	switch p.PipelineStage {
	case "plan":
		claim := s.db.Model(&models.Project{}).Where("id = ? AND pipeline_stage = ?", p.ID, "plan").
			Update("pipeline_stage", "plan_running")
		if claim.Error != nil || claim.RowsAffected == 0 {
			return
		}
		p.PipelineStage = "plan_running"
		fresh, err := s.GeneratePlan(&p)
		if err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		// 角色仅生成可审核的档案草稿，不在用户审核前自动生成人像；道具/场景参考图仍可异步准备。
		s.GenerateAllAssetImages(fresh, "")
		s.db.Model(&models.Project{}).Where("id = ? AND pipeline_stage = ?", p.ID, "plan_running").Update("pipeline_stage", "script")
		go s.advancePipeline(fresh.ID)
	case "script":
		claim := s.db.Model(&models.Project{}).Where("id = ? AND pipeline_stage = ?", p.ID, "script").
			Update("pipeline_stage", "script_running")
		if claim.Error != nil || claim.RowsAffected == 0 {
			return
		}
		p.PipelineStage = "script_running"
		if _, _, err := s.GenerateScript(&p, episodeN); err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		if p.StopAfterScript {
			// 创建项目自动触发：只生成第一集剧本，后续画面/视频/合并由人工处理
			s.db.Model(&models.Project{}).Where("id = ?", p.ID).Updates(map[string]any{
				"pipeline_stage": "", "auto_generate": false,
				"status": "script_done", "error": "",
			})
			s.pushProject(nil)
			return
		}
		go s.advancePipeline(p.ID)
	case "images":
		generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
		if err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		// 分镜画面依赖角色标准像；在画面生成前执行审核门控，避免先生成无角色参考的废图。
		var unapproved, missingPortraits int64
		s.db.Model(&models.Character{}).Where("project_id = ? AND profile_status != ?", p.ID, models.ProfileStatusApproved).Count(&unapproved)
		s.db.Model(&models.Character{}).Where("project_id = ? AND portrait = ''", p.ID).Count(&missingPortraits)
		if unapproved > 0 || missingPortraits > 0 {
			s.failPipeline(p.ID, fmt.Errorf("角色资产尚未就绪：%d 个档案待审核，%d 个角色缺少标准像；请完成审核和标准像生成后重试", unapproved, missingPortraits), true)
			return
		}
		var scenes []models.Scene
		if err := s.db.Where("project_id = ? AND episode_n = ? AND generation = ? AND (archived = ? OR archived IS NULL)", p.ID, episodeN, generation, false).Order("`order`").Find(&scenes).Error; err != nil || len(scenes) == 0 {
			s.failPipeline(p.ID, fmt.Errorf("没有可生成的分镜场景"), true)
			return
		}
		// 道具/场景参考图优先于分镜画面：分镜图生图需要资产参考图锁定道具与环境外观
		if s.pendingSceneAssetRefs(p.ID, episodeN, generation) > 0 {
			s.GenerateAllAssetImages(&p, "")
			return
		}
		// 文生图失败自动重试一次；达到上限后停止流水线并保留逐场景重试入口。
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status = ? AND image_file = '' AND image_retries < ?",
			p.ID, episodeN, generation, "failed", 2).Updates(map[string]any{"status": "pending", "error": ""})
		var failed int64
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status = ?", p.ID, episodeN, generation, "failed").Count(&failed)
		if failed > 0 {
			s.failPipeline(p.ID, fmt.Errorf("%d 个分镜画面生成失败，请修正后重试", failed), true)
			return
		}
		var waiting int64
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status IN ?", p.ID, episodeN, generation,
			[]string{"pending", "image_pending"}).Count(&waiting)
		if waiting > 0 {
			_, _ = s.GenerateAllImages(&p, episodeN)
			return
		}
		s.db.Model(&models.Project{}).Where("id = ? AND pipeline_stage = ?", p.ID, "images").Update("pipeline_stage", "videos")
		go s.advancePipeline(p.ID)
	case "videos":
		generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
		if err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		// 角色标准像必须经过“档案审核 → 提示词确认 → 人工触发生成”，自动流水线不得绕过审核。
		var pendingPortraits int64
		s.db.Model(&models.Character{}).Where("project_id = ? AND portrait = ''", p.ID).Count(&pendingPortraits)
		if pendingPortraits > 0 {
			s.failPipeline(p.ID, fmt.Errorf("仍有 %d 个角色缺少已审核的标准像，请审核角色档案并生成标准像后重试", pendingPortraits), true)
			return
		}
		// 确保道具/场景参考图就绪（分镜画面一致性依赖）
		var pendingAssets int64
		s.db.Model(&models.Asset{}).Where("project_id = ? AND image = ''", p.ID).Count(&pendingAssets)
		if pendingAssets > 0 {
			s.GenerateAllAssetImages(&p, "")
			return
		}
		var failed int64
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status = ?", p.ID, episodeN, generation, "failed").Count(&failed)
		if failed > 0 {
			s.failPipeline(p.ID, fmt.Errorf("%d 个场景视频生成失败，请修正后重试", failed), true)
			return
		}
		var ready, total, waiting int64
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ?", p.ID, episodeN, generation).Count(&total)
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status = ?", p.ID, episodeN, generation, "video_ready").Count(&ready)
		if total > 0 && ready == total {
			// 触发对白配音（异步，不阻塞合并）
			s.GenerateProjectDubs(&p)
			s.db.Model(&models.Project{}).Where("id = ? AND pipeline_stage = ?", p.ID, "videos").Update("pipeline_stage", "merge")
			go s.advancePipeline(p.ID)
			return
		}
		s.db.Model(&models.Scene{}).Where("project_id = ? AND episode_n = ? AND generation = ? AND status IN ?", p.ID, episodeN, generation,
			[]string{"video_creating", "video_pending", "video_running"}).Count(&waiting)
		if waiting == 0 {
			_, _ = s.GenerateAllVideos(&p, episodeN)
		}
	case "merge":
		generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
		if err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		var mt models.MergeTask
		err = s.db.Where("project_id = ? AND episode_n = ? AND generation = ?", p.ID, episodeN, generation).Order("id desc").First(&mt).Error
		if err == gorm.ErrRecordNotFound {
			var scenes []models.Scene
			if err := s.db.Where("project_id = ? AND episode_n = ? AND generation = ? AND status = ?", p.ID, episodeN, generation, "video_ready").Order("`order`").Find(&scenes).Error; err != nil {
				s.failPipeline(p.ID, err, true)
				return
			}
			ids := make([]uint, len(scenes))
			for i := range scenes {
				ids[i] = scenes[i].ID
			}
			if _, err := s.CreateMergeTask(&p, ids, true, true); err != nil {
				s.failPipeline(p.ID, err, true)
			}
			return
		}
		if err != nil {
			s.failPipeline(p.ID, err, true)
			return
		}
		switch mt.Status {
		case "pending":
			var scenes []models.Scene
			ids := sceneIDsFromStrings(strings.Split(mt.SceneOrder, ","))
			if err := s.db.Where("project_id = ? AND id IN ?", p.ID, ids).Order("`order`").Find(&scenes).Error; err != nil || len(scenes) != len(ids) {
				s.failPipeline(p.ID, fmt.Errorf("合并场景快照不可用"), true)
				return
			}
			go s.runAudioMerge(&p, &mt, scenes, true, true)
		case "failed":
			s.failPipeline(p.ID, fmt.Errorf("合并成片失败: %s", mt.Error), true)
		case "success":
			s.db.Model(&models.Project{}).Where("id = ?", p.ID).Updates(map[string]any{
				"status": "finished", "pipeline_stage": "finished", "auto_generate": false, "error": "",
			})
		}
	}
}

func (s *ProjectService) failPipeline(projectID uint, err error, auto bool) {
	updates := map[string]any{"error": err.Error(), "auto_generate": false}
	if auto {
		updates["status"] = "failed"
		updates["pipeline_stage"] = "failed"
	} else {
		updates["pipeline_stage"] = ""
		// 手工重新生成失败时保留原有分镜的可用状态。
		var count int64
		s.db.Model(&models.Scene{}).Where("project_id = ?", projectID).Count(&count)
		if count == 0 {
			updates["status"] = "failed"
		}
	}
	s.db.Model(&models.Project{}).Where("id = ?", projectID).Updates(updates)
	s.pushProject(nil)
}

// completeSceneCandidate publishes a successful normal or detached task and performs all
// downstream invalidation atomically with the Scene projection. Video frame extraction is
// deliberately started only after that transaction commits.
func (s *ProjectService) completeSceneCandidate(in SceneCandidateCapture) (*models.GenerationCandidate, error) {
	in.FinalizeDerived = true
	candidate, err := NewGenerationCandidateService(s.db).CaptureSceneSuccess(in)
	if err != nil {
		return nil, err
	}
	if in.MediaType == "video" && s.continuity != nil {
		go func(projectID, sceneID uint) {
			if _, err := s.continuity.ExtractFrameCandidates(projectID, sceneID, DefaultCandidateFrameCount); err != nil {
				log.Printf("[continuity] scene %d extract frames failed: %v", sceneID, err)
			}
		}(in.ProjectID, in.SceneID)
	}
	return candidate, nil
}

// studioCandidateSeq 保证同一纳秒内的多次写回也拿到不同的候选 task id：
// Windows 的时钟粒度可能到十几毫秒，光用 UnixNano 会让两次写回合并成一条候选。
var studioCandidateSeq atomic.Uint64

func studioCandidateTaskID(prefix string, sceneID uint) string {
	return fmt.Sprintf("%s-%d-%d-%d", prefix, sceneID, time.Now().UnixNano(), studioCandidateSeq.Add(1))
}

// SaveStudioSceneVideoCandidate 把剪辑器导出的成片存成新的分镜视频候选并设为当前。
// 走与生成任务相同的候选通道：旧版本自动降级为历史候选（可切回），下游连续性与
// 正在跑的成片合并按既有规则失效；Scene.Duration 不改，成片时长与目标时长不一致
// 由用户在成片编排阶段处理。
func (s *ProjectService) SaveStudioSceneVideoCandidate(sc *models.Scene, file, sourceFilename string) (*models.GenerationCandidate, error) {
	if sc == nil || sc.ID == 0 || strings.TrimSpace(file) == "" {
		return nil, fmt.Errorf("场景和视频不能为空")
	}
	return s.completeSceneCandidate(SceneCandidateCapture{
		ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "video",
		TaskID:         studioCandidateTaskID("studio-video", sc.ID),
		File:           filepath.Base(file),
		VideoInputFile: filepath.Base(file),
		Prompt:         sc.VideoFullPrompt,
		Provenance:     map[string]any{"source": "studio_video", "source_filename": sourceFilename},
	})
}

// SaveStudioSceneImageCandidate 把 2D 画布精修后的分镜图存成新的分镜图候选并设为当前。
// 与生成任务共用候选通道：旧分镜图降级为历史候选（可切回），旧视频与衔接帧
// 按「分镜图已更新」的既有规则失效。
func (s *ProjectService) SaveStudioSceneImageCandidate(sc *models.Scene, file, sourceFilename string) (*models.GenerationCandidate, error) {
	if sc == nil || sc.ID == 0 || strings.TrimSpace(file) == "" {
		return nil, fmt.Errorf("场景和分镜图不能为空")
	}
	return s.completeSceneCandidate(SceneCandidateCapture{
		ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "image",
		TaskID:     studioCandidateTaskID("studio-image", sc.ID),
		File:       filepath.Base(file),
		Prompt:     sc.ImagePrompt,
		Provenance: map[string]any{"source": "studio_canvas", "source_filename": sourceFilename},
	})
}

func (s *ProjectService) syncSceneImages() {
	var scenes []models.Scene
	if err := s.db.Where("status = ? AND image_task_id != ''", "image_pending").Find(&scenes).Error; err != nil {
		return
	}
	for i := range scenes {
		sc := &scenes[i]
		var task models.Task
		if err := s.db.Where("task_id = ?", sc.ImageTaskID).First(&task).Error; err != nil {
			s.failSceneImage(sc, sc.ImageToken, "Krea2 分镜任务不存在，请重新生成")
			continue
		}
		switch task.Status {
		case "failed", "cancelled":
			msg := strings.TrimSpace(task.Error)
			if msg == "" {
				msg = task.Status
			}
			s.failSceneImage(sc, sc.ImageToken, msg)
		case "success":
			file, _ := resultImageOf(&task)
			if file == "" || task.Port == nil || s.tasks == nil || s.upload == nil {
				s.db.Model(sc).Update("error", "上游已完成，分镜帧待取回；不会重新生成")
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			data, err := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port).DownloadOutput(filename, subfolder, "output")
			if err != nil {
				s.db.Model(sc).Update("error", "上游已完成，分镜帧待取回（不会重新生成）: "+err.Error())
				continue
			}
			ext := filepath.Ext(file)
			if ext == "" {
				ext = detectImageExt(data)
			}
			name := fmt.Sprintf("scene_g%d_%d_%d%s", sc.Generation, sc.Order, time.Now().UnixNano(), ext)
			path, _, err := s.upload.SaveFile(fmt.Sprint(sc.ProjectID), "image", name, data)
			if err != nil {
				s.db.Model(sc).Update("error", "上游已完成，分镜帧保存待恢复（不会重新生成）: "+err.Error())
				continue
			}
			candidate, captureErr := s.completeSceneCandidate(SceneCandidateCapture{
				ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "image", TaskID: task.TaskID,
				File: filepath.Base(path), Prompt: task.Prompt, References: task.InputsJSON,
				Params: task.ParamsJSON, Provenance: map[string]any{"template_id": task.TemplateID, "template_name": task.TemplateName, "port": task.Port, "gpu": task.GPUIndex, "result_files": task.ResultFiles},
				ParentCandidateID: task.ParentCandidateID, ExpectedTaskID: task.TaskID,
			})
			if captureErr != nil {
				if !strings.Contains(captureErr.Error(), "已过期") {
					log.Printf("[candidate] capture image scene=%d task=%s failed: %v", sc.ID, task.TaskID, captureErr)
				}
				continue
			}
			if candidate != nil {
				s.updateProjectStatus(sc.ProjectID)
				s.pushProject(nil)
			}
		}
	}
}

// RecoverCharacterPortrait 立即协调一个角色的标准像任务并尝试回写结果。
func (s *ProjectService) RecoverCharacterPortrait(ch *models.Character) (*models.Character, error) {
	if strings.TrimSpace(ch.PortraitTaskID) == "" {
		var current models.Character
		if err := s.db.First(&current, ch.ID).Error; err != nil {
			return nil, err
		}
		return &current, nil
	}
	// 先扫描磁盘，避免 task 记录缺失时 sync 清掉唯一可用于认领图片的 task_id。
	if err := s.recoverCharacterPortraitFromDisk(ch); err != nil {
		return nil, err
	}
	var diskCurrent models.Character
	if err := s.db.First(&diskCurrent, ch.ID).Error; err == nil && diskCurrent.Portrait != "" {
		return &diskCurrent, nil
	}
	if s.tasks != nil {
		s.tasks.RefreshTaskResult(ch.PortraitTaskID)
	}
	s.syncCharacterPortraits()
	var current models.Character
	if err := s.db.First(&current, ch.ID).Error; err != nil {
		return nil, err
	}
	if current.Portrait == "" && current.PortraitTaskID != "" {
		if err := s.recoverCharacterPortraitFromDisk(&current); err != nil {
			return nil, err
		}
		_ = s.db.First(&current, ch.ID).Error
	}
	return &current, nil
}

// recoverCharacterPortraitFromDisk 不依赖任务表/history/WS，直接认领服务器上已生成的图片。
func (s *ProjectService) recoverCharacterPortraitFromDisk(ch *models.Character) error {
	if s.tasks == nil || s.remote == nil || s.upload == nil || ch.PortraitTaskID == "" {
		return nil
	}
	roots := []string{filepath.Join(s.cfg.Comfy.ComfyDir, "output")}
	for gpu := 0; gpu < s.cfg.Comfy.GPUCount; gpu++ {
		roots = append(roots, filepath.Join(s.cfg.Comfy.ComfyDir, "output_workers", fmt.Sprintf("gpu%d", gpu)))
	}
	for _, root := range roots {
		for _, file := range s.tasks.findTaskOutputs(root, ch.PortraitTaskID) {
			if file["type"] != "images" {
				continue
			}
			source := filepath.Join(root, filepath.FromSlash(file["subfolder"]), file["filename"])
			reader, err := s.remote.Open(source)
			if err != nil {
				continue
			}
			data, readErr := io.ReadAll(reader)
			_ = reader.Close()
			if readErr != nil || len(data) == 0 {
				continue
			}
			ext := filepath.Ext(file["filename"])
			if ext == "" {
				ext = detectImageExt(data)
			}
			if ext == "" {
				ext = ".png"
			}
			name := fmt.Sprintf("char_%d_%d%s", ch.ID, time.Now().UnixNano(), ext)
			path, _, err := s.upload.SaveFile(fmt.Sprint(ch.ProjectID), "image", name, data)
			if err != nil {
				return err
			}
			_, applied, err := updateSelectedAsset(s.db, ch.ProjectID, VariantCharacterPortrait, ch.ID, filepath.Base(path), ch.ReferencePrompt, "recovered_from_disk", map[string]any{"portrait_task_id": "", "portrait_error": ""}, "portrait_task_id", ch.PortraitTaskID)
			if err != nil {
				return err
			}
			if applied {
				s.pushProject(nil)
				return nil
			}
		}
	}
	return nil
}

// ResetCharacterPortraitTask 清除卡死的任务绑定，不删除已存在的标准像。
func (s *ProjectService) ResetCharacterPortraitTask(ch *models.Character) error {
	if ch.PortraitTaskID != "" && s.tasks != nil {
		_ = s.tasks.CancelTask(ch.PortraitTaskID)
	}
	return s.db.Model(&models.Character{}).Where("id = ? AND project_id = ?", ch.ID, ch.ProjectID).
		Updates(map[string]any{"portrait_task_id": "", "portrait_error": ""}).Error
}

func (s *ProjectService) syncCharacterPortraits() {
	var chars []models.Character
	if err := s.db.Where("portrait_task_id != ''").Find(&chars).Error; err != nil {
		return
	}
	changed := false
	for i := range chars {
		ch := &chars[i]
		// 即使任务记录丢失，也先用角色保存的 task_id 扫描实际输出。
		_ = s.recoverCharacterPortraitFromDisk(ch)
		var refreshed models.Character
		_ = s.db.First(&refreshed, ch.ID).Error
		// Reference design deliberately keeps the old portrait until its new task
		// succeeds; an existing image must not prevent that result being applied.
		if refreshed.PortraitTaskID == "" || (refreshed.Portrait != "" && !faceDesignTask(s.db, ch.ProjectID, ch.ID, refreshed.PortraitTaskID)) {
			changed = true
			continue
		}
		var task models.Task
		if err := s.db.Where("task_id = ?", ch.PortraitTaskID).First(&task).Error; err != nil {
			s.db.Model(ch).Where("portrait_task_id = ?", ch.PortraitTaskID).Updates(map[string]any{"portrait_task_id": "", "portrait_error": "标准像任务记录不存在，且未在输出目录找到图片"})
			changed = true
			continue
		}
		// 即使本地误标失败/取消，也先查history和输出目录找回实际已生成的图片。
		needsRefresh := task.Status != "success" || strings.TrimSpace(task.ResultFiles) == "" || task.ResultFiles == "[]"
		if s.tasks != nil && needsRefresh {
			s.tasks.RefreshTaskResult(task.TaskID)
			_ = s.db.Where("task_id = ?", ch.PortraitTaskID).First(&task).Error
		}
		switch task.Status {
		case "failed", "cancelled":
			msg := task.Error
			if msg == "" {
				msg = task.Status
			}
			s.db.Model(ch).Where("portrait_task_id = ?", task.TaskID).Updates(map[string]any{"portrait_task_id": "", "portrait_error": msg})
			changed = true
		case "success":
			file, _ := resultImageOf(&task)
			if file == "" || task.Port == nil || s.upload == nil {
				s.db.Model(ch).Where("portrait_task_id = ?", task.TaskID).Updates(map[string]any{"portrait_task_id": "", "portrait_error": "Krea2 任务成功但未返回可用图片"})
				changed = true
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			client := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port)
			data, downloadErr := client.DownloadOutput(filename, subfolder, "output")
			if downloadErr != nil {
				s.db.Model(ch).Where("portrait_task_id = ?", task.TaskID).Update("portrait_error", "读取 Krea2 图片失败: "+downloadErr.Error())
				changed = true
				continue
			}
			name := fmt.Sprintf("char_%d_%d%s", ch.ID, time.Now().UnixNano(), filepath.Ext(file))
			path, _, saveErr := s.upload.SaveFile(fmt.Sprint(ch.ProjectID), "image", name, data)
			if saveErr != nil {
				continue
			}
			_, applied, applyErr := updateSelectedAsset(s.db, ch.ProjectID, VariantCharacterPortrait, ch.ID, filepath.Base(path), task.Prompt, "krea2_task:"+task.TaskID, map[string]any{"portrait_task_id": "", "portrait_error": ""}, "portrait_task_id", task.TaskID)
			if applyErr != nil {
				log.Printf("[character %d] apply portrait result failed: %v", ch.ID, applyErr)
				continue
			}
			changed = changed || applied
		}
	}
	if changed {
		s.pushProject(nil)
	}
}

func (s *ProjectService) syncDialogueAudioTasks() {
	if s.tasks == nil || s.upload == nil {
		return
	}
	var dialogues []models.Dialogue
	if err := s.db.Where("audio_task_id <> '' AND status = ?", "synthesizing").Find(&dialogues).Error; err != nil {
		return
	}
	changed := false
	for i := range dialogues {
		dialogue := &dialogues[i]
		var task models.Task
		if err := s.db.Where("task_id = ?", dialogue.AudioTaskID).First(&task).Error; err != nil {
			continue
		}
		switch task.Status {
		case "pending", "queued", "running":
			continue
		case "failed", "cancelled":
			message := strings.TrimSpace(task.Error)
			if message == "" {
				message = "ComfyUI IndexTTS任务" + task.Status
			}
			s.db.Model(dialogue).Where("audio_token = ? AND audio_task_id = ?", dialogue.AudioToken, task.TaskID).Updates(map[string]any{
				"status": "failed", "error": message, "audio_token": "", "audio_task_id": "", "audio_task_hash": "",
			})
			changed = true
		case "success":
			file, _ := resultAudioOf(&task)
			if file == "" || task.Port == nil {
				s.db.Model(dialogue).Where("audio_token = ? AND audio_task_id = ?", dialogue.AudioToken, task.TaskID).Updates(map[string]any{
					"status": "failed", "error": "任务成功但未返回音频文件或端口", "audio_token": "", "audio_task_id": "", "audio_task_hash": "",
				})
				changed = true
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			data, err := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port).DownloadOutput(filename, subfolder, "output")
			if err != nil {
				continue
			}
			extension := strings.ToLower(filepath.Ext(filename))
			if extension == "" {
				extension = ".wav"
			}
			hashPrefix := dialogue.AudioTaskHash
			if len(hashPrefix) > 16 {
				hashPrefix = hashPrefix[:16]
			}
			name := fmt.Sprintf("dub_%d_%s%s", dialogue.ID, hashPrefix, extension)
			localPath, _, err := s.upload.SaveFile(fmt.Sprint(dialogue.ProjectID), "audio", name, data)
			if err != nil {
				continue
			}
			rate, channels, duration := pcmWAVInfo(data)
			params := map[string]any{"task_id": task.TaskID, "instance_id": task.InstanceID, "gpu": task.GPUIndex, "port": task.Port, "result_files": task.ResultFiles}
			if reportFile := resultReportOf(&task); reportFile != "" {
				reportSubfolder, reportName := filepath.ToSlash(filepath.Dir(reportFile)), filepath.Base(reportFile)
				if reportSubfolder == "." {
					reportSubfolder = ""
				}
				if reportData, reportErr := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port).DownloadOutput(reportName, reportSubfolder, "output"); reportErr == nil && len(reportData) <= 1024*1024 {
					var report map[string]any
					if json.Unmarshal(reportData, &report) == nil {
						params["generation_report"] = report
						if rate == 0 {
							rate = uint32(numericReportValue(report["sample_rate"]))
						}
						if channels == 0 {
							channels = uint32(numericReportValue(report["channels"]))
						}
						if duration == 0 {
							duration = numericReportValue(report["generated_seconds"])
						}
					}
				}
			}
			// SaveFile intentionally returns a ComfyUI-input-relative path (for example
			// "1/dub_52_x.flac"), not an OS path. Hash the exact downloaded bytes that
			// were persisted so local and SSH storage use the same immutable artifact.
			fileHash, fileSize := sceneAudioBytesSHA256(data)
			_, err = s.captureDialogueAudio(dialogueAudioCapture{
				ProjectID: dialogue.ProjectID, DialogueID: dialogue.ID, Token: dialogue.AudioToken,
				InputHash: dialogue.AudioTaskHash, Provider: "index_tts_python_comfyui",
				RuntimeVersion: task.TemplateName, VoiceIdentity: strings.TrimSpace(dialogue.Character),
				Params: params,
				File:   filepath.Base(localPath), FileSHA256: fileHash, FileSize: fileSize,
				SampleRate: rate, Channels: channels, Duration: duration,
			})
			if err != nil && !strings.Contains(err.Error(), "已过期") {
				log.Printf("[dialogue %d] capture ComfyUI audio task %s failed: %v", dialogue.ID, task.TaskID, err)
			}
			changed = changed || err == nil
		}
	}
	if changed {
		s.pushProject(nil)
	}
}

func numericReportValue(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case json.Number:
		result, _ := typed.Float64()
		return result
	case string:
		result, _ := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return result
	default:
		return 0
	}
}

func resultReportOf(task *models.Task) string {
	var files []map[string]string
	if json.Unmarshal([]byte(task.ResultFiles), &files) != nil {
		return ""
	}
	for _, file := range files {
		if file["type"] == "files" && strings.EqualFold(filepath.Ext(file["filename"]), ".json") {
			if file["subfolder"] != "" {
				return filepath.ToSlash(filepath.Join(file["subfolder"], file["filename"]))
			}
			return file["filename"]
		}
	}
	return ""
}

func resultAudioOf(task *models.Task) (string, *int) {
	var files []map[string]string
	if json.Unmarshal([]byte(task.ResultFiles), &files) != nil {
		return "", nil
	}
	for _, file := range files {
		name := file["filename"]
		ext := strings.ToLower(filepath.Ext(name))
		if (file["type"] == "audio" || file["type"] == "audios") && (ext == ".wav" || ext == ".flac" || ext == ".mp3" || ext == ".m4a") {
			if file["subfolder"] != "" {
				return filepath.ToSlash(filepath.Join(file["subfolder"], name)), task.GPUIndex
			}
			return name, task.GPUIndex
		}
	}
	return "", nil
}

func pcmWAVInfo(data []byte) (uint32, uint32, float64) {
	if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, 0, 0
	}
	channels := uint32(binary.LittleEndian.Uint16(data[22:24]))
	rate := binary.LittleEndian.Uint32(data[24:28])
	bits := uint32(binary.LittleEndian.Uint16(data[34:36]))
	for offset := 12; offset+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if string(data[offset:offset+4]) == "data" && channels > 0 && rate > 0 && bits > 0 {
			return rate, channels, float64(size) / float64(rate*channels*(bits/8))
		}
		offset += 8 + size
		if offset%2 != 0 {
			offset++
		}
	}
	return rate, channels, 0
}

func resultImageOf(task *models.Task) (string, *int) {
	var files []map[string]string
	if json.Unmarshal([]byte(task.ResultFiles), &files) != nil {
		return "", nil
	}
	for _, f := range files {
		name := f["filename"]
		if f["type"] == "images" && !isVideoExt(name) {
			if f["subfolder"] != "" {
				return f["subfolder"] + "/" + name, task.GPUIndex
			}
			return name, task.GPUIndex
		}
	}
	return "", nil
}

func (s *ProjectService) syncSceneVideos() {
	var scenes []models.Scene
	if err := s.db.Where("status IN ?", []string{"video_pending", "video_running"}).
		Find(&scenes).Error; err != nil || len(scenes) == 0 {
		return
	}
	changed := false
	for i := range scenes {
		sc := &scenes[i]
		if sc.VideoTaskID == "" {
			s.db.Model(sc).Updates(map[string]any{"status": "image_ready", "error": "视频任务缺失"})
			changed = true
			continue
		}
		var task models.Task
		if err := s.db.Where("task_id = ?", sc.VideoTaskID).First(&task).Error; err != nil {
			continue
		}
		switch task.Status {
		case "pending":
			// Startup task recovery owns execution; retain the binding.
		case "running", "queued":
			if sc.Status != "video_running" {
				s.db.Model(sc).Updates(map[string]any{"status": "video_running"})
				changed = true
			}
		case "success":
			file, gpu := resultVideoOf(&task)
			if file == "" || gpu == nil || task.Port == nil || s.upload == nil {
				s.db.Model(sc).Update("error", "上游已完成，结果待取回：缺少视频文件、端口或 GPU 信息；不会重新生成")
				changed = true
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			data, err := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port).DownloadOutput(filename, subfolder, "output")
			if err != nil {
				// 失败要把请求的实际来源写清楚，否则只剩「404」没法定位是文件还没落盘、端口不对还是实例不对。
				host := s.tasks.comfyHostForTask(&task)
				log.Printf("[scene %d] output download failed task=%s host=%s port=%d subfolder=%q filename=%q: %v",
					sc.ID, task.TaskID, host, *task.Port, subfolder, filename, err)
				s.db.Model(sc).Update("error", "上游已完成，下载结果待恢复（不会重新生成）: "+err.Error())
				changed = true
				continue
			}
			localName := fmt.Sprintf("scene_video_g%d_%d_%d%s", sc.Generation, sc.Order, time.Now().UnixNano(), filepath.Ext(file))
			localPath, _, err := s.upload.SaveFile(fmt.Sprint(sc.ProjectID), "video", localName, data)
			if err != nil {
				s.db.Model(sc).Update("error", "上游已完成，保存结果待恢复（不会重新生成）: "+err.Error())
				changed = true
				continue
			}
			_, captureErr := s.completeSceneCandidate(SceneCandidateCapture{
				ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "video", TaskID: task.TaskID,
				File: file, VideoInputFile: filepath.Base(localPath), VideoGPU: gpu, Prompt: task.Prompt,
				References: task.InputsJSON, Params: task.ParamsJSON,
				Provenance:        map[string]any{"template_id": task.TemplateID, "template_name": task.TemplateName, "port": task.Port, "gpu": task.GPUIndex, "result_files": task.ResultFiles},
				ParentCandidateID: task.ParentCandidateID, ExpectedTaskID: task.TaskID,
			})
			if captureErr != nil {
				if !strings.Contains(captureErr.Error(), "已过期") {
					log.Printf("[candidate] capture video scene=%d task=%s failed: %v", sc.ID, task.TaskID, captureErr)
				}
				continue
			}
			changed = true
		case "cancelled":
			s.db.Model(sc).Updates(map[string]any{"status": "image_ready", "error": "视频任务已确认取消；不会自动重新生成"})
			changed = true
		case "failed":
			msg := task.Error
			if msg == "" {
				msg = task.Status
			}
			s.retryOrFailVideo(sc, &task, msg)
			changed = true
		}
	}
	if changed {
		s.pushProject(nil)
		s.updateProjectStatusForAll()
	}
}

// syncDetachedCandidateRetries publishes successful explicit retries. Unlike a branch, a retry
// is not bound to Scene while running, so the current output remains usable until this succeeds.
func (s *ProjectService) syncDetachedCandidateRetries() {
	if s.tasks == nil || s.upload == nil {
		return
	}
	var tasks []models.Task
	if err := s.db.Where("parent_candidate_id IS NOT NULL AND status = ?", "success").Find(&tasks).Error; err != nil {
		return
	}
	for i := range tasks {
		task := &tasks[i]
		var already int64
		if s.db.Model(&models.GenerationCandidate{}).Where("task_id = ?", task.TaskID).Count(&already).Error != nil || already > 0 {
			continue
		}
		// Branches and automatic task retries are Scene-bound and handled by the normal synchronizers.
		var bound int64
		if s.db.Model(&models.Scene{}).Where("image_task_id = ? OR video_task_id = ?", task.TaskID, task.TaskID).Count(&bound).Error != nil || bound > 0 {
			continue
		}
		var parent models.GenerationCandidate
		if err := s.db.First(&parent, *task.ParentCandidateID).Error; err != nil || parent.Stale || parent.EntityType != "scene" {
			continue
		}
		capture := SceneCandidateCapture{
			ProjectID: parent.ProjectID, SceneID: parent.EntityID, MediaType: parent.MediaType,
			TaskID: task.TaskID, Prompt: task.Prompt, References: task.InputsJSON, Params: task.ParamsJSON,
			Provenance:        map[string]any{"source": "candidate_retry", "template_id": task.TemplateID, "template_name": task.TemplateName, "port": task.Port, "gpu": task.GPUIndex, "result_files": task.ResultFiles},
			ParentCandidateID: task.ParentCandidateID, RequireParentFresh: true,
		}
		if parent.MediaType == "image" {
			file, _ := resultImageOf(task)
			if file == "" || task.Port == nil {
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			data, err := NewComfyClient(s.tasks.comfyHostForTask(task), *task.Port).DownloadOutput(filename, subfolder, "output")
			if err != nil {
				continue
			}
			ext := filepath.Ext(file)
			if ext == "" {
				ext = detectImageExt(data)
			}
			name := fmt.Sprintf("scene_retry_%d_%d%s", parent.EntityID, time.Now().UnixNano(), ext)
			path, _, err := s.upload.SaveFile(fmt.Sprint(parent.ProjectID), "image", name, data)
			if err != nil {
				continue
			}
			capture.File = filepath.Base(path)
		} else if parent.MediaType == "video" {
			file, gpu := resultVideoOf(task)
			if file == "" || gpu == nil || task.Port == nil {
				continue
			}
			subfolder, filename := filepath.ToSlash(filepath.Dir(file)), filepath.Base(file)
			if subfolder == "." {
				subfolder = ""
			}
			data, err := NewComfyClient(s.tasks.comfyHostForTask(task), *task.Port).DownloadOutput(filename, subfolder, "output")
			if err != nil {
				continue
			}
			name := fmt.Sprintf("scene_video_retry_%d_%d%s", parent.EntityID, time.Now().UnixNano(), filepath.Ext(file))
			path, _, err := s.upload.SaveFile(fmt.Sprint(parent.ProjectID), "video", name, data)
			if err != nil {
				continue
			}
			capture.File, capture.VideoInputFile, capture.VideoGPU = file, filepath.Base(path), gpu
		} else {
			continue
		}
		if _, err := s.completeSceneCandidate(capture); err == nil {
			s.pushProject(nil)
		}
	}
}

func (s *ProjectService) retryOrFailVideo(sc *models.Scene, failedTask *models.Task, msg string) {
	if sc.VideoRetries < 2 && s.tasks != nil && failedTask != nil {
		retries := sc.VideoRetries + 1
		retry, err := s.tasks.CloneTaskSnapshot(failedTask.TaskID, failedTask.ParentCandidateID)
		if err == nil {
			bound := s.db.Model(&models.Scene{}).
				Where("id = ? AND video_task_id = ?", sc.ID, failedTask.TaskID).
				Updates(map[string]any{"status": "video_pending", "video_retries": retries, "error": "", "video_task_id": retry.TaskID})
			if bound.Error == nil && bound.RowsAffected == 1 {
				go func() { _ = s.tasks.Execute(retry.TaskID) }()
				log.Printf("[project %d] scene %d video 失败自动重试 %d/2: %s", sc.ProjectID, sc.Order, retries, msg)
				return
			}
			_ = s.db.Delete(retry).Error
		}
	}
	s.db.Model(sc).Updates(map[string]any{
		"status": "failed", "error": "视频生成失败: " + msg,
	})
}

// updateProjectStatusForAll 扫描含活动场景的项目并推进状态
func (s *ProjectService) updateProjectStatusForAll() {
	var projects []models.Project
	if err := s.db.Where("status IN ?", []string{"draft", "script_done", "producing", "ready", "failed"}).
		Find(&projects).Error; err != nil {
		return
	}
	for _, p := range projects {
		s.updateProjectStatus(p.ID)
	}
}

// updateProjectStatus 根据场景完成度推进项目状态：
// 全部视频就绪 → ready；有正在进行的制作 → producing；全部失败 → failed
func (s *ProjectService) updateProjectStatus(projectID uint) {
	var scenes []models.Scene
	if err := s.db.Where("project_id = ? AND (archived = ? OR archived IS NULL)", projectID, false).Find(&scenes).Error; err != nil || len(scenes) == 0 {
		return
	}
	ready, failed, active := 0, 0, 0
	for _, sc := range scenes {
		switch sc.Status {
		case "video_ready":
			ready++
		case "failed":
			failed++
		default:
			active++
		}
	}
	status := ""
	switch {
	case ready == len(scenes):
		status = "ready"
	case failed == len(scenes):
		status = "failed"
	case active > 0 || ready > 0:
		status = "producing"
	}
	if status != "" {
		s.db.Model(&models.Project{}).Where("id = ?", projectID).
			Where("status != ? AND COALESCE(pipeline_stage, '') != ?", "finished", "failed").Update("status", status)
	}
}

// resultVideoOf 从任务结果中提取第一个视频文件（subfolder/filename）与 GPU
// isVideoExt 判断视频扩展名（minimax SaveVideo 输出 type 标为 images，但文件实为 mp4）
func isVideoExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".webm", ".mov", ".mkv", ".gif":
		return true
	}
	return false
}

// resultVideoOf 从任务结果中提取第一个视频文件（subfolder/filename）与 GPU。
// minimax H3 的 SaveVideo 在 ComfyUI outputs 里 type 标为 "images"（文件实为 mp4），故按扩展名兼容。
func resultVideoOf(task *models.Task) (string, *int) {
	var files []map[string]string
	if err := json.Unmarshal([]byte(task.ResultFiles), &files); err != nil {
		return "", nil
	}
	// LoadVideo 这类节点会把上传的输入视频回显到 outputs 里，名称与产物同样以 .mp4 结尾。
	// 直接从输出里取第一条视频会把「3D 参考视频」当成成片去下载（404 recipe），必须先排除输入。
	inputs := taskInputFileNames(task.InputsJSON)
	var fallback string
	for _, f := range files {
		// ComfyUI 的不同视频保存节点会把 mp4 放在 videos、images 或 gifs 字段；
		// 文件扩展名才是稳定信号，不能按输出字段类型排除有效视频。
		if f["type"] != "videos" && !isVideoExt(f["filename"]) {
			continue
		}
		if strings.EqualFold(f["source_type"], "input") || inputs[strings.ToLower(f["filename"])] {
			continue
		}
		path := f["filename"]
		if sub := f["subfolder"]; sub != "" {
			path = sub + "/" + path
		}
		if sample := f["source_type"]; sample == "" || sample == "output" {
			return path, task.GPUIndex
		}
		if fallback == "" {
			fallback = path
		}
	}
	if fallback != "" {
		return fallback, task.GPUIndex
	}
	return "", nil
}

// taskInputFileNames 收集本任务提交过的输入文件名（小写），用来把回显的输入从输出里剔除。
func taskInputFileNames(inputsJSON string) map[string]bool {
	out := map[string]bool{}
	var inputs map[string][]struct {
		TaskID string `json:"task_id"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal([]byte(inputsJSON), &inputs); err != nil {
		return out
	}
	for _, items := range inputs {
		for _, item := range items {
			if name := strings.ToLower(strings.TrimSpace(item.Name)); name != "" {
				out[name] = true
			}
		}
	}
	return out
}

// ---------- 视频合并（ffmpeg concat） ----------

type MergeAudioOptions struct {
	NativeVolume   float64
	DialogueVolume float64
	BGMVolume      float64
	DialogueMix    bool
	ScreenText     bool
}

func mergeAudioOptions(native, dialogue, bgm *float64) (MergeAudioOptions, error) {
	options := MergeAudioOptions{NativeVolume: 1, DialogueVolume: 1, BGMVolume: 1, DialogueMix: dialogue != nil}
	for value, target := range map[*float64]*float64{native: &options.NativeVolume, dialogue: &options.DialogueVolume, bgm: &options.BGMVolume} {
		if value != nil {
			if *value < 0 || *value > 4 {
				return options, fmt.Errorf("合并音量需在 0~4")
			}
			*target = *value
		}
	}
	return options, nil
}

type sceneVideoFingerprint struct {
	SceneID        uint   `json:"scene_id"`
	TaskID         string `json:"task_id"`
	File           string `json:"file"`
	GPU            int    `json:"gpu"`
	VideoInputFile string `json:"input_file"`
}

type mergeDialogueFingerprint struct {
	ID, SceneID                        uint
	Order                              int
	Character, SpeechType, Text, Voice string
	H3VoiceDescription                 string
	Position, Offset, Speed, Pitch     float64
	Volume                             float64
	Emotion, Delivery, AudioFile       string
	AudioHash, Status                  string
	AudioStale                         bool
	TimeSegment                        string `json:"time_segment,omitempty"`
}

type mergeAudioLayerFingerprint struct {
	ID, ProjectID              uint
	EpisodeN                   int
	SceneID                    *uint
	Kind, File                 string
	StartTime, EndTime, Volume float64
	FadeIn, FadeOut            float64
	Loop, Muted, Stale         bool
	SourceStart                float64                   `json:"source_start,omitempty"`
	Ducking                    bool                      `json:"ducking,omitempty"`
	VolumeEnvelope             []models.AudioVolumePoint `json:"volume_envelope,omitempty"`
	Status                     string
}

type mergeScreenTextCueFingerprint struct {
	ID, ProjectID                  uint
	EpisodeN, Order                int
	SceneID, ShotID, CharacterID   *uint
	Kind, Text, Subtext            string
	StartTime, EndTime             float64
	PositionX, PositionY           *float64
	WritingMode, Anchor, StyleCode string
	FontCode                       string
	PrimaryColor, SubtextColor     string
	OutlineColor, ShadowColor      string
	FontSize, SubtextSize          int
	OutlineSize, ShadowSize        int
	Animation, ReviewStatus        string
	Enabled                        bool
}

type mergeMaterialFingerprint struct {
	ID        uint   `json:"id"`
	ProjectID uint   `json:"project_id"`
	Type      string `json:"type"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
}

type mergeEpisodeTimelineFingerprint struct {
	ID       uint    `json:"id"`
	Order    int     `json:"order"`
	Duration float64 `json:"duration"`
}

type mergeInputSnapshot struct {
	VisualTracks      []clipVisualTrack                 `json:"visual_tracks,omitempty"`
	Version           int                               `json:"version"`
	EpisodeGeneration uint                              `json:"episode_generation"`
	Videos            []sceneVideoFingerprint           `json:"videos"`
	Materials         []mergeMaterialFingerprint        `json:"materials"`
	Dialogues         []mergeDialogueFingerprint        `json:"dialogues"`
	AudioLayers       []mergeAudioLayerFingerprint      `json:"audio_layers"`
	ScreenTextCues    []mergeScreenTextCueFingerprint   `json:"screen_text_cues"`
	Dub               bool                              `json:"dub"`
	Subtitles         bool                              `json:"subtitles"`
	NativeVolume      float64                           `json:"native_volume"`
	DialogueVolume    float64                           `json:"dialogue_volume"`
	BGMVolume         float64                           `json:"bgm_volume"`
	DialogueMix       bool                              `json:"dialogue_mix"`
	ScreenText        bool                              `json:"screen_text"`
	EditSequence      []mergeEditClip                   `json:"edit_sequence,omitempty"`
	EpisodeTimeline   []mergeEpisodeTimelineFingerprint `json:"episode_timeline,omitempty"`
}

func fingerprintSceneVideo(scene models.Scene) (sceneVideoFingerprint, error) {
	if scene.VideoGPU == nil {
		return sceneVideoFingerprint{}, fmt.Errorf("场景 %d 的视频 GPU 信息缺失", scene.Order)
	}
	return sceneVideoFingerprint{SceneID: scene.ID, TaskID: scene.VideoTaskID, File: scene.VideoFile, GPU: *scene.VideoGPU, VideoInputFile: scene.VideoInputFile}, nil
}

type mergeTaskSequence struct {
	VisualTracks []clipVisualTrack
	Clips        []mergeEditClip
	EpisodeN     int
}

func (s *ProjectService) createMergeTaskRecord(p *models.Project, sceneIDs []uint, dub, subtitles bool, audio MergeAudioOptions, sequenceOptions ...mergeTaskSequence) (*models.MergeTask, []models.Scene, error) {
	var sequence mergeTaskSequence
	if len(sequenceOptions) > 0 {
		sequence = sequenceOptions[0]
	}
	if len(sequence.Clips) == 0 && len(sceneIDs) < 2 {
		return nil, nil, fmt.Errorf("请至少选择 2 个场景进行合并")
	}
	if len(sequence.Clips) > 0 && len(sequence.Clips) < 2 {
		return nil, nil, fmt.Errorf("最终成片至少需要2个视频片段")
	}
	seen := make(map[uint]struct{}, len(sceneIDs))
	for _, id := range sceneIDs {
		if id == 0 {
			return nil, nil, fmt.Errorf("场景 ID 无效")
		}
		if _, exists := seen[id]; exists {
			return nil, nil, fmt.Errorf("场景 ID %d 重复", id)
		}
		seen[id] = struct{}{}
	}

	var mt models.MergeTask
	var scenes []models.Scene
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var current models.Project
		if err := tx.First(&current, p.ID).Error; err != nil {
			return err
		}
		episodeN := sequence.EpisodeN
		fingerprints := make([]sceneVideoFingerprint, 0, len(sceneIDs))
		for _, id := range sceneIDs {
			var scene models.Scene
			if err := tx.Where("id = ? AND project_id = ?", id, current.ID).First(&scene).Error; err != nil {
				return fmt.Errorf("场景 %d 不属于项目", id)
			}
			if scene.Status != "video_ready" || scene.VideoFile == "" || scene.VideoGPU == nil {
				return fmt.Errorf("场景 %d 的视频尚未完成，请先生成视频", scene.Order)
			}
			currentEpisode := normalizeRevisionEpisode(scene.EpisodeN)
			if episodeN == 0 {
				episodeN = currentEpisode
			} else if currentEpisode != episodeN {
				return fmt.Errorf("不能合并不同集的场景：第%d集与第%d集", episodeN, currentEpisode)
			}
			fingerprint, err := fingerprintSceneVideo(scene)
			if err != nil {
				return err
			}
			fingerprints = append(fingerprints, fingerprint)
			scenes = append(scenes, scene)
		}
		if episodeN <= 0 {
			return fmt.Errorf("纯素材编排必须指定集数")
		}
		materials := make([]mergeMaterialFingerprint, 0)
		for index, clip := range sequence.Clips {
			if clip.MaterialID != nil {
				if *clip.MaterialID == 0 {
					return fmt.Errorf("?%d????? ID ??", index+1)
				}
				var material models.Material
				if err := tx.Where("id = ? AND project_id = ? AND type = ?", *clip.MaterialID, current.ID, "video").First(&material).Error; err != nil {
					return fmt.Errorf("?%d??????????????", index+1)
				}
				clean := filepath.Clean(filepath.FromSlash(material.Path))
				if material.Path == "" || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
					return fmt.Errorf("?%d?????????", index+1)
				}
				materials = append(materials, mergeMaterialFingerprint{ID: material.ID, ProjectID: current.ID, Type: material.Type, Path: material.Path, Size: material.Size})
			}
			if clip.OverlayMaterialID != nil {
				if *clip.OverlayMaterialID == 0 {
					return fmt.Errorf("?%d????? ID ??", index+1)
				}
				var overlay models.Material
				if err := tx.Where("id = ? AND project_id = ? AND type IN ?", *clip.OverlayMaterialID, current.ID, []string{"image", "video"}).First(&overlay).Error; err != nil {
					return fmt.Errorf("?%d???????????????????", index+1)
				}
				clean := filepath.Clean(filepath.FromSlash(overlay.Path))
				if overlay.Path == "" || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
					return fmt.Errorf("?%d?????????", index+1)
				}
				materials = append(materials, mergeMaterialFingerprint{ID: overlay.ID, ProjectID: current.ID, Type: overlay.Type, Path: overlay.Path, Size: overlay.Size})
			}
		}
		trackMaterials, err := fingerprintClipTracks(tx, current.ID, sequence.Clips)
		if err != nil {
			return err
		}
		materials = append(materials, trackMaterials...)
		globalMaterials, err := fingerprintClipTracks(tx, current.ID, []mergeEditClip{{VisualTracks: sequence.VisualTracks}})
		if err != nil {
			return err
		}
		materials = append(materials, globalMaterials...)
		if len(sequence.VisualTracks) > 0 && len(sequence.Clips) == 0 {
			return fmt.Errorf("全局叠加轨需要明确成片编排序列")
		}
		if err := validateGlobalVisualTracks(sequence.VisualTracks, 60*60*24); err != nil {
			return err
		}
		episodeGeneration, err := latestEpisodeGeneration(tx, current.ID, episodeN)
		if err != nil {
			return err
		}
		for _, scene := range scenes {
			if scene.Generation != episodeGeneration {
				return fmt.Errorf("场景 %d 不属于第%d集当前版本", scene.ID, episodeN)
			}
		}
		var active int64
		if err := tx.Model(&models.MergeTask{}).Where("project_id = ? AND episode_n = ? AND status IN ?", current.ID, episodeN, []string{"pending", "running"}).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("第%d集已有进行中的合并任务，请等待完成", episodeN)
		}
		snapshotVersion := 6
		if len(sequence.Clips) > 0 {
			snapshotVersion = 7
		}
		if len(sequence.VisualTracks) > 0 {
			snapshotVersion = 8
		}
		snapshot, err := s.captureMergeInputSnapshot(tx, current.ID, episodeN, episodeGeneration, fingerprints, materials, sceneIDs, dub, subtitles, audio, mergeSnapshotOptions{Version: snapshotVersion, Clips: sequence.Clips, VisualTracks: sequence.VisualTracks})
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(fingerprints)
		if err != nil {
			return err
		}
		ids := make([]string, len(sceneIDs))
		for i, id := range sceneIDs {
			ids[i] = strconv.FormatUint(uint64(id), 10)
		}
		editSequence := ""
		if len(sequence.Clips) > 0 {
			value, marshalErr := json.Marshal(sequence.Clips)
			if marshalErr != nil {
				return marshalErr
			}
			editSequence = string(value)
		}
		globalJSON, _ := json.Marshal(sequence.VisualTracks)
		mt = models.MergeTask{VisualTracks: string(globalJSON), ProjectID: current.ID, EpisodeN: episodeN, Title: fmt.Sprintf("第%d集 · %s", episodeN, current.Title), SceneOrder: strings.Join(ids, ","), EditSequence: editSequence, SceneVideoFingerprints: string(encoded), InputSnapshot: string(snapshot), Status: "pending", Generation: episodeGeneration, RequestedDub: dub, RequestedSubtitles: subtitles, RequestedScreenText: audio.ScreenText, NativeVolume: audio.NativeVolume, DialogueVolume: audio.DialogueVolume, BGMVolume: audio.BGMVolume, DialogueMix: audio.DialogueMix}
		return tx.Create(&mt).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return &mt, scenes, nil
}

func (s *ProjectService) validateMergeInputs(tx *gorm.DB, mt *models.MergeTask) ([]models.Scene, error) {
	var persisted models.MergeTask
	if err := tx.Where("id = ? AND project_id = ?", mt.ID, mt.ProjectID).First(&persisted).Error; err != nil {
		return nil, err
	}
	mt = &persisted
	episodeGeneration, err := latestEpisodeGeneration(tx, mt.ProjectID, mt.EpisodeN)
	if err != nil {
		return nil, err
	}
	if episodeGeneration != mt.Generation {
		return nil, fmt.Errorf("合并任务已过期：第%d集版本已变化", mt.EpisodeN)
	}
	var fingerprints []sceneVideoFingerprint
	if err := json.Unmarshal([]byte(mt.SceneVideoFingerprints), &fingerprints); err != nil || (len(fingerprints) == 0 && strings.TrimSpace(mt.EditSequence) == "") {
		return nil, fmt.Errorf("合并任务缺少有效的视频输入快照")
	}
	orderedIDs := sceneIDsFromStrings(strings.Split(mt.SceneOrder, ","))
	if len(orderedIDs) != len(fingerprints) {
		return nil, fmt.Errorf("合并任务的视频输入快照不完整")
	}
	scenes := make([]models.Scene, 0, len(fingerprints))
	for i, expected := range fingerprints {
		if expected.SceneID != orderedIDs[i] {
			return nil, fmt.Errorf("合并任务的视频输入顺序已损坏")
		}
		var scene models.Scene
		if err := tx.Where("id = ? AND project_id = ? AND generation = ? AND episode_n = ?", expected.SceneID, mt.ProjectID, mt.Generation, mt.EpisodeN).First(&scene).Error; err != nil {
			return nil, fmt.Errorf("合并任务已过期：场景 %d 已变化", expected.SceneID)
		}
		actual, err := fingerprintSceneVideo(scene)
		if err != nil || actual != expected || scene.Status != "video_ready" {
			return nil, fmt.Errorf("合并任务已过期：场景 %d 的视频已变化", expected.SceneID)
		}
		scenes = append(scenes, scene)
	}
	var expectedSnapshot mergeInputSnapshot
	if err := json.Unmarshal([]byte(mt.InputSnapshot), &expectedSnapshot); err != nil {
		return nil, fmt.Errorf("合并任务的输入快照损坏")
	}
	if expectedSnapshot.Version != 6 && expectedSnapshot.Version != 7 && expectedSnapshot.Version != 8 {
		return nil, fmt.Errorf("合并任务的输入快照版本不受支持: %d", expectedSnapshot.Version)
	}
	var clips []mergeEditClip
	if mt.EditSequence != "" && json.Unmarshal([]byte(mt.EditSequence), &clips) != nil {
		return nil, fmt.Errorf("合并任务的成片编排快照损坏")
	}
	materials := make([]mergeMaterialFingerprint, 0)
	for index, clip := range clips {
		if clip.MaterialID != nil {
			if *clip.MaterialID == 0 {
				return nil, fmt.Errorf("?????????%d????? ID ??", index+1)
			}
			var material models.Material
			if err := tx.Where("id = ? AND project_id = ? AND type = ?", *clip.MaterialID, mt.ProjectID, "video").First(&material).Error; err != nil {
				return nil, fmt.Errorf("?????????%d????????", index+1)
			}
			clean := filepath.Clean(filepath.FromSlash(material.Path))
			if material.Path == "" || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
				return nil, fmt.Errorf("?????????%d??????????", index+1)
			}
			materials = append(materials, mergeMaterialFingerprint{ID: material.ID, ProjectID: mt.ProjectID, Type: material.Type, Path: material.Path, Size: material.Size})
		}
		if clip.OverlayMaterialID != nil {
			if *clip.OverlayMaterialID == 0 {
				return nil, fmt.Errorf("?????????%d????? ID ??", index+1)
			}
			var overlay models.Material
			if err := tx.Where("id = ? AND project_id = ? AND type IN ?", *clip.OverlayMaterialID, mt.ProjectID, []string{"image", "video"}).First(&overlay).Error; err != nil {
				return nil, fmt.Errorf("?????????%d????????", index+1)
			}
			clean := filepath.Clean(filepath.FromSlash(overlay.Path))
			if overlay.Path == "" || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
				return nil, fmt.Errorf("?????????%d??????????", index+1)
			}
			materials = append(materials, mergeMaterialFingerprint{ID: overlay.ID, ProjectID: mt.ProjectID, Type: overlay.Type, Path: overlay.Path, Size: overlay.Size})
		}
	}
	trackMaterials, trackErr := fingerprintClipTracks(tx, mt.ProjectID, clips)
	if trackErr != nil {
		return nil, trackErr
	}
	materials = append(materials, trackMaterials...)
	globalTracks, err := decodeGlobalVisualTracks(mt.VisualTracks)
	if err != nil {
		return nil, err
	}
	globalMaterials, err := fingerprintClipTracks(tx, mt.ProjectID, []mergeEditClip{{VisualTracks: globalTracks}})
	if err != nil {
		return nil, err
	}
	materials = append(materials, globalMaterials...)
	actualSnapshot, err := s.captureMergeInputSnapshot(tx, mt.ProjectID, mt.EpisodeN, mt.Generation, fingerprints, materials, orderedIDs, mt.RequestedDub, mt.RequestedSubtitles, MergeAudioOptions{NativeVolume: mt.NativeVolume, DialogueVolume: mt.DialogueVolume, BGMVolume: mt.BGMVolume, DialogueMix: mt.DialogueMix, ScreenText: mt.RequestedScreenText}, mergeSnapshotOptions{Version: expectedSnapshot.Version, Clips: clips, VisualTracks: globalTracks})
	if err != nil {
		return nil, err
	}
	if mt.InputSnapshot == "" || !bytes.Equal([]byte(mt.InputSnapshot), actualSnapshot) {
		return nil, fmt.Errorf("合并任务已过期：对白、音频层、功能文字、字幕或合并设置已变化")
	}
	return scenes, nil
}

func (s *ProjectService) completeMergeIfCurrent(mt *models.MergeTask, outputFile string, subtitles bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if _, err := s.validateMergeInputs(tx, mt); err != nil {
			return err
		}
		result := tx.Model(&models.MergeTask{}).Where("id = ? AND project_id = ? AND generation = ? AND status = ?", mt.ID, mt.ProjectID, mt.Generation, "running").Updates(map[string]any{
			"status": "success", "output_file": outputFile, "subtitle": subtitles, "error": "",
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("合并任务状态已变化，结果已隔离")
		}
		return nil
	})
}

// CreateMergeTask preserves the pre-audio-layer defaults for internal and legacy callers.
func (s *ProjectService) CreateMergeTask(p *models.Project, sceneIDs []uint, dub, subtitles bool) (*models.MergeTask, error) {
	return s.CreateMergeTaskWithAudio(p, sceneIDs, dub, subtitles, MergeAudioOptions{NativeVolume: 1, DialogueVolume: 1, BGMVolume: 1})
}

func (s *ProjectService) CreateMergeTaskWithAudio(p *models.Project, sceneIDs []uint, dub, subtitles bool, audio MergeAudioOptions) (*models.MergeTask, error) {
	// All production entry points share the mix-aware implementation so ready audio layers,
	// dialogue and native audio cannot be silently ignored by one endpoint.
	return s.createAudioMergeTask(p, sceneIDs, nil, 0, dub, subtitles, audio)
}

func (s *ProjectService) mediaPath(parts ...string) string {
	if s.remote != nil && s.remote.Enabled() {
		all := append([]string{filepath.ToSlash(s.cfg.Comfy.ComfyDir)}, parts...)
		return path.Join(all...)
	}
	all := append([]string{s.cfg.Comfy.ComfyDir}, parts...)
	return filepath.Join(all...)
}

func (s *ProjectService) audioLayerMediaPath(projectID uint, file string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(file))
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("音频层文件路径无效")
	}
	return s.mediaPath("input", strconv.FormatUint(uint64(projectID), 10), clean), nil
}

func sceneIDsFromStrings(values []string) []uint {
	ids := make([]uint, 0, len(values))
	for _, value := range values {
		id, err := strconv.ParseUint(value, 10, 32)
		if err == nil && id > 0 {
			ids = append(ids, uint(id))
		}
	}
	return ids
}

func localFFmpegPath() (string, error) {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	for _, p := range []string{`D:\tools\ffmpeg\bin\ffmpeg.exe`, `C:\ffmpeg\bin\ffmpeg.exe`} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("Windows 本机未找到 ffmpeg.exe，请将其加入 PATH")
}

func runLocalProgram(program string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return output.String(), fmt.Errorf("命令执行超时")
	}
	if err != nil {
		return output.String(), fmt.Errorf("%s: %w: %s", program, err, strings.TrimSpace(output.String()))
	}
	return output.String(), nil
}

// runMerge 后台执行合并：Windows 本机直接执行 ffmpeg.exe；Linux/SSH 使用远端 shell。
// dub=true 保留各场景 H3 原音轨（对白已在生成时同步进视频），subtitles=true 按场景时长均分生成 SRT 字幕并烧录进画面。
func (s *ProjectService) runMerge(p *models.Project, mt *models.MergeTask, dub, subtitles bool) {
	claim := s.db.Model(&models.MergeTask{}).Where("id = ? AND project_id = ? AND generation = ? AND status = ?", mt.ID, mt.ProjectID, mt.Generation, "pending").Update("status", "running")
	if claim.Error != nil || claim.RowsAffected == 0 {
		return
	}
	if _, err := s.validateMergeInputs(s.db, mt); err != nil {
		s.failMerge(mt, p, err.Error())
		return
	}

	ids := strings.Split(mt.SceneOrder, ",")
	inputs := make([]string, 0, len(ids))
	inputPaths := make([]string, 0, len(ids))
	filters := make([]string, 0, len(ids))
	audioCount := 0
	videoDurs := make([]sceneVideo, 0, len(ids))
	scenes := make([]models.Scene, 0, len(ids))
	for i, idStr := range ids {
		id, _ := strconv.Atoi(idStr)
		var sc models.Scene
		if err := s.db.Where("id = ? AND project_id = ? AND generation = ? AND episode_n = ?", id, mt.ProjectID, mt.Generation, mt.EpisodeN).First(&sc).Error; err != nil || sc.VideoFile == "" || sc.VideoGPU == nil {
			s.failMerge(mt, p, fmt.Sprintf("场景 %d 视频信息缺失", id))
			return
		}
		abs := s.mediaPath("output_workers", fmt.Sprintf("gpu%d", *sc.VideoGPU), filepath.FromSlash(sc.VideoFile))
		if (s.remote == nil || !s.remote.Enabled()) && sc.VideoInputFile != "" {
			// 本机优先使用已下载的项目视频副本。切换过运行目录时副本可能不在
			// 当前 ComfyUI input 下，此时从原任务的 /view 重新下载恢复。
			abs = filepath.Join(s.upload.InputDir(), fmt.Sprint(sc.ProjectID), filepath.FromSlash(sc.VideoInputFile))
			if _, err := os.Stat(abs); err != nil {
				var task models.Task
				if dbErr := s.db.Where("task_id = ?", sc.VideoTaskID).First(&task).Error; dbErr != nil || task.Port == nil {
					s.failMerge(mt, p, fmt.Sprintf("场景 %d 的本地视频副本不存在，且原任务不可恢复", sc.Order))
					return
				}
				subfolder, filename := filepath.ToSlash(filepath.Dir(sc.VideoFile)), filepath.Base(sc.VideoFile)
				if subfolder == "." {
					subfolder = ""
				}
				data, downloadErr := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port).DownloadOutput(filename, subfolder, "output")
				if downloadErr != nil {
					s.failMerge(mt, p, "重新下载场景视频失败: "+downloadErr.Error())
					return
				}
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					s.failMerge(mt, p, err.Error())
					return
				}
				if err := os.WriteFile(abs, data, 0o644); err != nil {
					s.failMerge(mt, p, "恢复场景视频失败: "+err.Error())
					return
				}
			}
		}
		inputs = append(inputs, "-i", shellQuote(abs))
		inputPaths = append(inputPaths, abs)
		hasAudio, err := s.remoteFileHasAudio(abs)
		if err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
		if hasAudio {
			audioCount++
		}
		filters = append(filters, fmt.Sprintf("[%d:v]", i))
		dur := normalizeSceneDuration(sc.Duration)
		if mi, err := s.remote.ProbeMedia(abs); err == nil && mi.Duration > 0 {
			dur = mi.Duration
		}
		videoDurs = append(videoDurs, sceneVideo{abs: abs, dur: dur})
		scenes = append(scenes, sc)
	}

	// Audio-layer and dialogue inputs are opt-in additions. The legacy path remains byte-for-byte
	// equivalent at default volumes when no ready layer exists and dialogue_volume is omitted.
	var layers []models.AudioLayer
	_ = s.db.Where("project_id = ? AND episode_n = ? AND status = ? AND muted = ? AND file != ''", p.ID, mt.EpisodeN, "ready", false).
		Order("start_time, id").Find(&layers).Error
	audioInputIndex := len(inputPaths)
	layerInputIndexes := make([]int, 0, len(layers))
	validLayers := make([]models.AudioLayer, 0, len(layers))
	for _, layer := range layers {
		abs, err := s.audioLayerMediaPath(p.ID, layer.File)
		if err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
		inputs = append(inputs, "-i", shellQuote(abs))
		inputPaths = append(inputPaths, abs)
		layerInputIndexes = append(layerInputIndexes, audioInputIndex)
		audioInputIndex++
		validLayers = append(validLayers, layer)
	}
	var dialogueSegments []dubSegment
	if mt.DialogueMix && mt.DialogueVolume > 0 {
		segments, _, ready, err := s.buildDubTimeline(p, mt.EpisodeN, sceneIDsFromStrings(ids), videoDurs)
		if err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
		if ready {
			for _, segment := range segments {
				if segment.AudioAbs == "" {
					continue
				}
				inputs = append(inputs, "-i", shellQuote(segment.AudioAbs))
				inputPaths = append(inputPaths, segment.AudioAbs)
				dialogueSegments = append(dialogueSegments, segment)
				audioInputIndex++
			}
		}
	}

	outName := fmt.Sprintf("merged/%s_merged_%d.mp4", projectFileTag(p), mt.ID)
	outAbs := s.mediaPath("output_workers", "gpu0", filepath.FromSlash(outName))
	srtName := strings.TrimSuffix(outName, ".mp4") + ".srt"
	srtAbs := s.mediaPath("output_workers", "gpu0", filepath.FromSlash(srtName))

	// 1) 生成 SRT 字幕：按场景顺序与时长均分对白（无 TTS 依赖）
	sceneIDs := make([]uint, len(ids))
	for i, idStr := range ids {
		id, _ := strconv.Atoi(idStr)
		sceneIDs[i] = uint(id)
	}
	if subtitles {
		if err := s.writeMergeSRT(p, mt, srtAbs, scenes); err != nil {
			s.failMerge(mt, p, "生成字幕失败: "+err.Error())
			return
		}
	}

	// 2) 组装 ffmpeg：视频 concat（保留原音轨）+ 烧录字幕
	// 视频流 concat
	concatHead := ""
	for i := range ids {
		concatHead += fmt.Sprintf("[%d:v]", i)
	}
	ffilters := []string{concatHead + fmt.Sprintf("concat=n=%d:v=1:a=0[vc]", len(ids))}
	// 统一缩放到首个场景尺寸（兼容不同分辨率）
	scale := ""
	if len(ids) > 0 {
		if mi, err := s.remote.ProbeMedia(videoDurs[0].abs); err == nil && mi.Width > 0 && mi.Height > 0 {
			scale = fmt.Sprintf(",scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2", mi.Width, mi.Height, mi.Width, mi.Height)
		}
	}
	// subtitles filter 烧录 SRT（仅 subtitles 开关开启时）；不使用单引号（避免与 shellQuote 冲突），转义特殊字符
	subFilter := ""
	if subtitles {
		subFilter = fmt.Sprintf(",subtitles=filename=%s:force_style=FontName\\=Noto Sans CJK SC\\,FontSize\\=14\\,MarginV\\=28", escapeFilterPath(srtAbs))
	}
	ffilters = append(ffilters, fmt.Sprintf("[vc]fps=24%s%s[v]", scale, subFilter))

	mapArgs := `-map "[v]"`
	if dub && audioCount == len(ids) && audioCount > 0 {
		// 所有场景都有原音轨（H3 同步人声）：音频一并 concat 保留
		audioHead := ""
		for i := range ids {
			audioHead += fmt.Sprintf("[%d:a]", i)
		}
		ffilters = append(ffilters, audioHead+fmt.Sprintf("concat=n=%d:v=0:a=1[a]", len(ids)))
		mapArgs = `-map "[v]" -map "[a]" -c:a aac -b:a 192k`
	}
	filterComplex := strings.Join(ffilters, ";")

	if s.remote == nil || !s.remote.Enabled() {
		if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
		ffmpeg, err := localFFmpegPath()
		if err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
		args := []string{"-y"}
		for _, input := range inputPaths {
			args = append(args, "-i", input)
		}
		args = append(args, "-filter_complex", filterComplex, "-map", "[v]")
		if dub && audioCount == len(ids) && audioCount > 0 {
			args = append(args, "-map", "[a]", "-c:a", "aac", "-b:a", "192k")
		}
		args = append(args, "-c:v", "libx264", "-crf", "18", "-preset", "medium", "-pix_fmt", "yuv420p", "-movflags", "+faststart", outAbs)
		if _, err := runLocalProgram(ffmpeg, args, 30*time.Minute); err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
	} else {
		cmd := fmt.Sprintf("%s; mkdir -p %s; $FF -y %s -filter_complex %s %s -c:v libx264 -crf 18 -preset medium -pix_fmt yuv420p -movflags +faststart %s", ffmpegResolveCmd, shellQuote(path.Dir(outAbs)), strings.Join(inputs, " "), shellQuote(filterComplex), mapArgs, shellQuote(outAbs))
		log.Printf("[merge %d] %s", mt.ID, cmd)
		if _, err := s.remote.RunTimeout(cmd, 30*time.Minute); err != nil {
			s.failMerge(mt, p, err.Error())
			return
		}
	}
	if err := s.completeMergeIfCurrent(mt, outName, subtitles); err != nil {
		s.failMerge(mt, p, "合并结果已隔离: "+err.Error())
		return
	}
	s.finishMergeProject(p)
	log.Printf("[merge %d] 完成: %s", mt.ID, outName)
}

// writeMergeTimelineSRT uses the already resolved/probed clip timeline. Material clips
// advance the clock without subtitles, and repeated scenes produce repeated cues.
func (s *ProjectService) writeMergeTimelineSRT(mt *models.MergeTask, srtAbs string, videos []mergeResolvedVideo, videoDurs []sceneVideo) (bool, error) {
	text, count, err := s.buildMergeTimelineSRT(videos, videoDurs)
	if err != nil || count == 0 {
		return false, err
	}
	data := append([]byte{0xEF, 0xBB, 0xBF}, []byte(text)...)
	if err := s.remote.WriteFile(srtAbs, data, 0o644); err != nil {
		return false, err
	}
	log.Printf("[merge %d] 字幕已生成: %s (%d 条)", mt.ID, srtAbs, count)
	return true, nil
}

func (s *ProjectService) buildMergeTimelineSRT(videos []mergeResolvedVideo, videoDurs []sceneVideo) (string, int, error) {
	clips, _, err := mergeTimelineClips(videos, videoDurs)
	if err != nil {
		return "", 0, err
	}
	var sb strings.Builder
	idx := 0
	for _, clip := range clips {
		video := clip.video
		if video.SceneID == 0 {
			continue
		}
		var dubs []models.Dialogue
		if err := s.db.Where("scene_id = ?", video.SceneID).Order("`order`").Find(&dubs).Error; err != nil {
			return "", 0, err
		}
		valid := dubs[:0]
		for _, d := range dubs {
			if strings.TrimSpace(d.Text) != "" && d.Source != "user_excluded" {
				valid = append(valid, d)
			}
		}
		sourceDur := video.SourceDuration
		if sourceDur <= 0 {
			sourceDur = clip.sourceEnd
		}
		clipStart, clipEnd := clip.sourceStart, clip.sourceEnd
		fallback := sourceDur
		if len(valid) > 0 {
			fallback = sourceDur / float64(len(valid))
		}
		for lineIndex, d := range valid {
			start, end := float64(lineIndex)*fallback, float64(lineIndex+1)*fallback
			if a, b, ok := parseDialogueTimeSegment(d.TimeSegment); ok {
				start, end = a, b
			} else if d.Position > 0 {
				start = d.Position + d.Offset
				end = start + fallback
			}
			a, b := math.Max(start, clipStart), math.Min(end, clipEnd)
			if b <= a {
				continue
			}
			idx++
			speed := mergeClipSpeed(video)
			a, b = clip.outStart+(a-clipStart)/speed, clip.outStart+(b-clipStart)/speed
			sb.WriteString(fmt.Sprintf("%d\n%s --> %s\n", idx, formatSRTTime(a), formatSRTTime(b)))
			line := strings.TrimSpace(d.Text)
			if strings.TrimSpace(d.Character) != "" {
				line = d.Character + "：" + line
			}
			sb.WriteString(line + "\n\n")
		}
	}
	return sb.String(), idx, nil
}

// writeMergeSRT 按场景顺序/时长均分对白生成 SRT 字幕（无 TTS 依赖，字幕对齐场景时间轴）
func (s *ProjectService) writeMergeSRT(p *models.Project, mt *models.MergeTask, srtAbs string, scenes []models.Scene) error {
	var sb strings.Builder
	idx, global := 0, 0.0
	for _, sc := range scenes {
		var dubs []models.Dialogue
		s.db.Where("scene_id = ?", sc.ID).Order("`order`").Find(&dubs)
		dur := normalizeSceneDuration(sc.Duration)
		if sc.VideoFile != "" && sc.VideoGPU != nil {
			abs := s.mediaPath("output_workers", fmt.Sprintf("gpu%d", *sc.VideoGPU), filepath.FromSlash(sc.VideoFile))
			if mi, err := s.remote.ProbeMedia(abs); err == nil && mi.Duration > 0 {
				dur = mi.Duration
			}
		}
		if len(dubs) == 0 {
			global += dur
			continue
		}
		valid := make([]models.Dialogue, 0, len(dubs))
		for _, d := range dubs {
			if strings.TrimSpace(d.Text) != "" {
				valid = append(valid, d)
			}
		}
		if len(valid) == 0 {
			global += dur
			continue
		}
		seg := dur / float64(len(valid))
		sceneStart := global
		for lineIndex, d := range valid {
			idx++
			start := sceneStart + float64(lineIndex)*seg
			sb.WriteString(fmt.Sprintf("%d\n%s --> %s\n", idx,
				formatSRTTime(start), formatSRTTime(start+seg)))
			line := strings.TrimSpace(d.Text)
			if strings.TrimSpace(d.Character) != "" {
				line = d.Character + "：" + line
			}
			sb.WriteString(line + "\n\n")
		}
		global += dur
	}
	data := []byte{0xEF, 0xBB, 0xBF}
	data = append(data, []byte(sb.String())...)
	if err := s.remote.WriteFile(srtAbs, data, 0o644); err != nil {
		return err
	}
	log.Printf("[merge %d] 字幕已生成: %s (%d 条)", mt.ID, srtAbs, idx)
	return nil
}

// finishMergeProject 成片完成后标记项目收尾
func (s *ProjectService) finishMergeProject(p *models.Project) {
	s.db.Model(&models.Project{}).Where("id = ? AND generation = ?", p.ID, p.Generation).Updates(map[string]any{
		"status": "finished", "pipeline_stage": "finished", "auto_generate": false,
	})
	s.pushProject(p)
}

// sceneVideo 场景视频本地信息（合并时间轴计算用）
type sceneVideo struct {
	abs string
	dur float64
}

// dubSegment 单句对白在成片全局时间轴上的位置
type dubSegment struct {
	DialogueID       uint
	SceneID          uint
	Start            float64 // 全局秒
	End              float64
	Character        string
	Text             string
	AudioAbs         string // TTS 音频绝对路径（空表示无音频）
	SourceDur        float64
	AudioSourceStart float64
	Speed            float64
	Pitch            float64
	Volume           float64
}

type skippedDialogue struct {
	Dialogue models.Dialogue
	Reason   string
}

func (s *ProjectService) loadReadyDialogues(tx *gorm.DB, sceneIDs []uint) ([]models.Dialogue, []skippedDialogue, error) {
	var dubs []models.Dialogue
	if err := tx.Where("scene_id IN ? AND (source <> ? OR source IS NULL)", sceneIDs, "user_excluded").Order("scene_id, `order`").Find(&dubs).Error; err != nil {
		return nil, nil, err
	}
	ready := make([]models.Dialogue, 0, len(dubs))
	skipped := make([]skippedDialogue, 0)
	for _, d := range dubs {
		if strings.TrimSpace(d.Text) == "" {
			continue
		}
		reason := ""
		switch {
		case d.Status != "ready":
			reason = "状态为" + d.Status
		case d.AudioStale:
			reason = "音频已过期"
		case strings.TrimSpace(d.AudioFile) == "":
			reason = "音频文件未生成"
		case d.AudioHash == "":
			reason = "音频哈希缺失"
		case d.AudioHash != s.effectiveDialogueAudioHash(d):
			reason = "音频哈希已过期"
		}
		if reason != "" {
			skipped = append(skipped, skippedDialogue{Dialogue: d, Reason: reason})
			continue
		}
		ready = append(ready, d)
	}
	return ready, skipped, nil
}

// buildDubTimeline 构建该集对白时间轴：
// 场景按顺序排布（起点 = 前序视频时长累加），场景内对白按序排列（句间 dialogueTimelineGap=0.4s 间隔）。
// 未就绪对白不混音，但仍以兜底时长占据原时间位置，避免后续对白前移。
func (s *ProjectService) buildDubTimeline(p *models.Project, episodeN int, sceneIDs []uint, videoDurs []sceneVideo) ([]dubSegment, float64, bool, error) {
	ready, skipped, err := s.loadReadyDialogues(s.db, sceneIDs)
	if err != nil {
		return nil, 0, false, err
	}
	if len(ready) == 0 && len(skipped) == 0 {
		return nil, 0, false, nil
	}
	dubs := append([]models.Dialogue(nil), ready...)
	readyIDs := make(map[uint]bool, len(ready))
	for _, d := range ready {
		readyIDs[d.ID] = true
	}
	for _, skip := range skipped {
		dubs = append(dubs, skip.Dialogue)
	}
	sort.SliceStable(dubs, func(i, j int) bool {
		if dubs[i].SceneID != dubs[j].SceneID {
			return dubs[i].SceneID < dubs[j].SceneID
		}
		if dubs[i].Order != dubs[j].Order {
			return dubs[i].Order < dubs[j].Order
		}
		return dubs[i].ID < dubs[j].ID
	})
	byScene := map[uint][]models.Dialogue{}
	sceneOrder := map[uint]int{}
	for i, sid := range sceneIDs {
		sceneOrder[sid] = i
	}
	for _, d := range dubs {
		byScene[d.SceneID] = append(byScene[d.SceneID], d)
	}

	const gap = dialogueTimelineGap
	segs := make([]dubSegment, 0, len(dubs))
	global := 0.0
	sceneDur := make([]float64, len(sceneIDs))
	for i := range sceneIDs {
		if i < len(videoDurs) {
			sceneDur[i] = videoDurs[i].dur
		}
	}
	for i, sid := range sceneIDs {
		list := byScene[sid]
		sceneStart := global
		if len(list) == 0 {
			global += sceneDur[i]
			continue
		}
		cursor := sceneStart + dialogueOpeningClosingMargin
		for _, d := range list {
			if d.Position > 0 {
				cursor = sceneStart + d.Position
			}
			start := math.Max(sceneStart, cursor+d.Offset)
			audioAbs := ""
			sourceDur := 2.0 // 无音频时的兜底时长
			if d.AudioFile != "" {
				audioAbs = s.mediaPath("input", fmt.Sprintf("%d", p.ID), filepath.FromSlash(d.AudioFile))
				if s.upload != nil && (s.remote == nil || !s.remote.Enabled()) {
					audioAbs = filepath.Join(s.upload.InputDir(), fmt.Sprint(p.ID), filepath.FromSlash(d.AudioFile))
				}
				if s.remote != nil {
					if info, err := s.remote.ProbeMedia(audioAbs); err == nil && info.Duration > 0 {
						sourceDur = info.Duration
					}
				}
			}
			speed := dialogueSpeed(d)
			dur := sourceDur / speed
			if readyIDs[d.ID] {
				segs = append(segs, dubSegment{
					DialogueID: d.ID, SceneID: d.SceneID,
					Start: start, End: start + dur,
					Character: d.Character, Text: d.Text, AudioAbs: audioAbs,
					SourceDur: sourceDur, Speed: speed, Pitch: d.Pitch, Volume: dialogueVolume(d),
				})
			}
			cursor = start + dur + gap
		}
		if cursor > sceneStart+sceneDur[i] {
			global = cursor // 对白超出场景视频时长时顺延时间轴
		} else {
			global = sceneStart + sceneDur[i]
		}
	}
	return segs, global, len(segs) > 0, nil
}

// remoteMediaDuration 远程探测音频/视频时长（秒），用 ffmpeg -i 解析
func (s *ProjectService) remoteMediaDuration(abs string) (float64, error) {
	cmd := fmt.Sprintf(`%s; $FF -i %s 2>&1 | grep -oP 'Duration: \K[0-9:.]+' | head -1`, ffmpegResolveCmd, shellQuote(abs))
	out, err := s.remote.RunTimeout(cmd, 30*time.Second)
	if err != nil {
		return 0, err
	}
	t := strings.TrimSpace(out)
	if t == "" {
		return 0, fmt.Errorf("无法解析时长: %s", abs)
	}
	parts := strings.Split(t, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("时长格式异常: %s", t)
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	sec, _ := strconv.ParseFloat(parts[2], 64)
	return h*3600 + m*60 + sec, nil
}

// escapeFilterPath ffmpeg filter 内路径转义（冒号/引号/逗号）
func escapeFilterPath(p string) string {
	// FFmpeg filter 参数有自己的转义规则，与宿主 Shell 无关。统一斜杠后
	// 转义 Windows 盘符冒号及 filter 分隔符；整个值用单引号包裹。
	p = filepath.ToSlash(p)
	p = strings.ReplaceAll(p, "'", `\'`)
	p = strings.ReplaceAll(p, ":", `\:`)
	p = strings.ReplaceAll(p, ",", `\,`)
	p = strings.ReplaceAll(p, "[", `\[`)
	p = strings.ReplaceAll(p, "]", `\]`)
	return "'" + p + "'"
}

// writeEpisodeSRT 按真实音频时间轴写出 SRT 字幕（UTF-8 BOM 兼容 Windows）
func (s *ProjectService) writeEpisodeSRT(mt *models.MergeTask, srtAbs string, segs []dubSegment) error {
	var sb strings.Builder
	idx := 0
	for _, seg := range segs {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		idx++
		sb.WriteString(fmt.Sprintf("%d\n", idx))
		sb.WriteString(fmt.Sprintf("%s --> %s\n", formatSRTTime(seg.Start), formatSRTTime(seg.End)))
		line := strings.TrimSpace(seg.Text)
		if strings.TrimSpace(seg.Character) != "" {
			line = seg.Character + "：" + line
		}
		sb.WriteString(line + "\n\n")
	}
	data := []byte{0xEF, 0xBB, 0xBF}
	data = append(data, []byte(sb.String())...)
	if err := s.remote.WriteFile(srtAbs, data, 0o644); err != nil {
		return err
	}
	log.Printf("[merge %d] 字幕已生成: %s (%d 条)", mt.ID, srtAbs, idx)
	return nil
}

const ffmpegResolveCmd = `FF=$(command -v ffmpeg 2>/dev/null); if [ -z $FF ]; then for PY in python /opt/miniconda3/envs/comfyenv/bin/python /opt/miniconda3/envs/wan22/bin/python; do FF=$($PY -c 'import imageio_ffmpeg,sys;sys.stdout.write(imageio_ffmpeg.get_ffmpeg_exe())' 2>/dev/null); [ -n $FF ] && break; done; fi; if [ -z $FF ]; then for F in /usr/bin/ffmpeg /usr/local/bin/ffmpeg /opt/miniconda3/envs/*/lib/python3.*/site-packages/imageio_ffmpeg/binaries/ffmpeg-*; do [ -x $F ] && { FF=$F; break; }; done; fi; [ -z $FF ] && FF=ffmpeg`

func (s *ProjectService) remoteFileHasAudio(filePath string) (bool, error) {
	if s.remote == nil || !s.remote.Enabled() {
		ffmpeg, err := localFFmpegPath()
		if err != nil {
			return false, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-i", filePath)
		output, _ := cmd.CombinedOutput() // ffmpeg -i 没有输出目标时通常返回非零，仍可解析流信息。
		if ctx.Err() == context.DeadlineExceeded {
			return false, fmt.Errorf("检测场景音轨超时")
		}
		return strings.Contains(string(output), "Audio:"), nil
	}
	cmd := fmt.Sprintf(`%s; if ! command -v $FF >/dev/null 2>&1 && [ ! -x $FF ]; then echo unknown; elif $FF -i %s 2>&1 | grep -q 'Audio:'; then echo yes; else echo no; fi`, ffmpegResolveCmd, shellQuote(filePath))
	out, err := s.remote.RunTimeout(cmd, 30*time.Second)
	if err != nil {
		return false, fmt.Errorf("检测场景音轨失败: %w", err)
	}
	switch strings.TrimSpace(out) {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	default:
		return false, fmt.Errorf("无法找到 ffmpeg，不能安全检测并保留音轨")
	}
}

func projectFileTag(p *models.Project) string {
	// 纯数字安全标签，避免文件名注入
	now := time.Now().Format("20060102")
	return fmt.Sprintf("p%d_%s", p.ID, now)
}

func (s *ProjectService) failMerge(mt *models.MergeTask, p *models.Project, errMsg string) {
	result := s.db.Model(&models.MergeTask{}).Where("id = ? AND project_id = ? AND generation = ? AND status IN ?", mt.ID, mt.ProjectID, mt.Generation, []string{"pending", "running"}).Updates(map[string]any{"status": "failed", "error": errMsg})
	if result.Error != nil {
		log.Printf("[merge %d] 保存失败状态失败: %v", mt.ID, result.Error)
	}
	s.pushProject(p)
	log.Printf("[merge %d] 失败: %s", mt.ID, errMsg)
}

func (s *ProjectService) ListMerges(projectID uint) ([]models.MergeTask, error) {
	var list []models.MergeTask
	if err := s.db.Where("project_id = ?", projectID).Order("id desc").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

var ErrMergeDeleteConflict = errors.New("进行中的合并记录不能删除")

func (s *ProjectService) DeleteMerge(projectID, mergeID uint) error {
	var merge models.MergeTask
	if err := s.db.Where("id = ? AND project_id = ?", mergeID, projectID).First(&merge).Error; err != nil {
		return err
	}
	if merge.Status == "pending" || merge.Status == "running" {
		return ErrMergeDeleteConflict
	}
	output := strings.TrimSpace(merge.OutputFile)
	if output != "" {
		clean := filepath.ToSlash(filepath.Clean(output))
		if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
			return fmt.Errorf("合并输出路径无效")
		}
		base := s.mediaPath("output_workers", "gpu0", filepath.FromSlash(clean))
		for _, candidate := range []string{base, strings.TrimSuffix(base, filepath.Ext(base)) + ".srt", strings.TrimSuffix(base, filepath.Ext(base)) + ".screen.ass"} {
			if s.remote != nil {
				if err := s.remote.Remove(candidate); err != nil {
					return fmt.Errorf("删除合并文件失败: %w", err)
				}
			} else if err := os.Remove(candidate); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("删除合并文件失败: %w", err)
			}
		}
	}
	result := s.db.Where("id = ? AND project_id = ? AND status NOT IN ?", mergeID, projectID, []string{"pending", "running"}).Delete(&models.MergeTask{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrMergeDeleteConflict
	}
	return nil
}

// CreateAllMerges 整剧一键合并：对所有含就绪视频的集各创建一个合并任务
func (s *ProjectService) CreateAllMerges(p *models.Project, dub, subtitles, screenText bool) (int, error) {
	var episodes []int
	if err := s.db.Model(&models.Scene{}).Where("project_id = ?", p.ID).
		Distinct("episode_n").Order("episode_n").Pluck("episode_n", &episodes).Error; err != nil {
		return 0, err
	}
	count := 0
	var failures []error
	for _, ep := range episodes {
		generation, err := latestEpisodeGeneration(s.db, p.ID, ep)
		if err != nil {
			failures = append(failures, fmt.Errorf("第%d集: %w", ep, err))
			continue
		}
		var scenes []models.Scene
		if err := s.db.Where("project_id = ? AND generation = ? AND episode_n = ? AND status = ?", p.ID, generation, ep, "video_ready").
			Order("`order`, id").Find(&scenes).Error; err != nil {
			failures = append(failures, fmt.Errorf("第%d集: %w", ep, err))
			continue
		}
		if len(scenes) < 2 {
			continue
		}
		ids := make([]uint, len(scenes))
		for i := range scenes {
			ids[i] = scenes[i].ID
		}
		if _, err := s.CreateMergeTaskWithAudio(p, ids, dub, subtitles, MergeAudioOptions{NativeVolume: 1, DialogueVolume: 1, BGMVolume: 1, ScreenText: screenText}); err != nil {
			failures = append(failures, fmt.Errorf("第%d集: %w", ep, err))
			continue
		}
		count++
	}
	return count, errors.Join(failures...)
}

// ---------- 对白配音与字幕（Dialogue） ----------

// ListSceneDialogues 场景对白列表
func (s *ProjectService) ListSceneDialogues(sceneID uint) ([]models.Dialogue, error) {
	var list []models.Dialogue
	s.db.Where("scene_id = ?", sceneID).Order("`order`").Find(&list)
	return list, nil
}

func editorSceneVideoURL(projectID uint, sc *models.Scene) string {
	if sc.VideoInputFile != "" {
		return fmt.Sprintf("/api/input/%d/%s", projectID, sc.VideoInputFile)
	}
	if sc.VideoFile != "" && sc.VideoGPU != nil {
		return fmt.Sprintf("/api/output/%d/%s", *sc.VideoGPU, sc.VideoFile)
	}
	return ""
}

// EditorData 剪辑台数据：场景（含视频时长与资源 URL）+ 对白 + 按真实音频对齐的字幕时间轴
func (s *ProjectService) EditorData(p *models.Project, episodeN int) (map[string]any, error) {
	generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
	if err != nil {
		return nil, err
	}
	var scenes []models.Scene
	if err := s.db.Where("project_id = ? AND episode_n = ? AND generation = ? AND (archived = ? OR archived IS NULL)", p.ID, episodeN, generation, false).
		Order("`order`").Find(&scenes).Error; err != nil {
		return nil, err
	}
	type editorScene struct {
		models.Scene
		VideoURL                 string   `json:"video_url"`
		ImageURL                 string   `json:"image_url"`
		VideoDur                 float64  `json:"video_dur"`
		AudioURLs                []string `json:"audio_urls,omitempty"`
		ShotDurationTotal        float64  `json:"shot_duration_total"`
		ShotDurationMismatch     bool     `json:"shot_duration_mismatch"`
		ContinuityStatus         string   `json:"continuity_status"`
		ContinuityError          string   `json:"continuity_error"`
		VideoActualFirstFrameURL string   `json:"video_actual_first_frame_url"`
		VideoActualLastFrameURL  string   `json:"video_actual_last_frame_url"`
	}
	sceneIDs := make([]uint, 0, len(scenes))
	for _, sc := range scenes {
		sceneIDs = append(sceneIDs, sc.ID)
	}
	shotTotals := map[uint]float64{}
	if len(sceneIDs) > 0 {
		var rows []struct {
			SceneID uint
			Total   float64
		}
		if err := s.db.Model(&models.Shot{}).Select("scene_id, COALESCE(SUM(duration),0) AS total").Where("scene_id IN ?", sceneIDs).Group("scene_id").Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			shotTotals[row.SceneID] = math.Round(row.Total*10) / 10
		}
	}
	boundaryByScene := map[uint]map[models.FrameCandidateType]models.FrameCandidate{}
	if len(sceneIDs) > 0 {
		var rows []models.FrameCandidate
		if err := s.db.Where("scene_id IN ? AND type IN ?", sceneIDs, []models.FrameCandidateType{models.FrameCandidateVideoFirst, models.FrameCandidateVideoLast}).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			if boundaryByScene[row.SceneID] == nil {
				boundaryByScene[row.SceneID] = map[models.FrameCandidateType]models.FrameCandidate{}
			}
			boundaryByScene[row.SceneID][row.Type] = row
		}
	}
	continuityByScene := map[uint]models.SceneContinuity{}
	if len(sceneIDs) > 0 {
		var rows []models.SceneContinuity
		if err := s.db.Where("scene_id IN ?", sceneIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			continuityByScene[row.SceneID] = row
		}
	}
	outScenes := make([]editorScene, 0, len(scenes))
	for _, sc := range scenes {
		total := shotTotals[sc.ID]
		cfg := continuityByScene[sc.ID]
		boundary := boundaryByScene[sc.ID]
		es := editorScene{Scene: sc, ShotDurationTotal: total, ShotDurationMismatch: sc.ShotCount > 0 && math.Abs(total-sc.Duration) > shotDurationTolerance, ContinuityStatus: cfg.Status, ContinuityError: cfg.Error}
		if frame := boundary[models.FrameCandidateVideoFirst]; frame.ImageFile != "" && frame.VideoTaskID == sc.VideoTaskID {
			es.VideoActualFirstFrameURL = fmt.Sprintf("/api/input/%d/%s", p.ID, frame.ImageFile)
		}
		if frame := boundary[models.FrameCandidateVideoLast]; frame.ImageFile != "" && frame.VideoTaskID == sc.VideoTaskID {
			es.VideoActualLastFrameURL = fmt.Sprintf("/api/input/%d/%s", p.ID, frame.ImageFile)
		}
		// 完成同步后会把视频复制到项目 input 目录。该副本跨 GPU、跨 ComfyUI
		// 实例均可访问，剪辑台应与项目详情一样优先使用它，而不是原 worker 输出。
		if sc.VideoInputFile != "" {
			es.VideoURL = editorSceneVideoURL(p.ID, &sc)
			abs := filepath.Join(s.upload.InputDir(), fmt.Sprint(p.ID), filepath.FromSlash(sc.VideoInputFile))
			if mi, err := s.remote.ProbeMedia(abs); err == nil && mi.Duration > 0 {
				es.VideoDur = mi.Duration
			}
		} else if sc.VideoFile != "" && sc.VideoGPU != nil {
			es.VideoURL = editorSceneVideoURL(p.ID, &sc)
			abs := s.mediaPath("output_workers", fmt.Sprintf("gpu%d", *sc.VideoGPU), filepath.FromSlash(sc.VideoFile))
			if mi, err := s.remote.ProbeMedia(abs); err == nil && mi.Duration > 0 {
				es.VideoDur = mi.Duration
			}
		}
		if sc.ImageFile != "" {
			es.ImageURL = fmt.Sprintf("/api/input/%d/%s", p.ID, sc.ImageFile)
		}
		outScenes = append(outScenes, es)
	}

	var dubs []models.Dialogue
	if len(sceneIDs) > 0 {
		s.db.Where("scene_id IN ?", sceneIDs).Order("scene_id, `order`").Find(&dubs)
	}
	preflight := buildEpisodePreflight(scenes, shotTotals, continuityByScene, dubs)
	for i := range dubs {
		if dubs[i].AudioFile != "" {
			dubs[i].AudioFile = fmt.Sprintf("/api/input/%d/%s", p.ID, dubs[i].AudioFile)
		}
		if dubs[i].PreviousAudioFile != "" {
			dubs[i].PreviousAudioFile = fmt.Sprintf("/api/input/%d/%s", p.ID, dubs[i].PreviousAudioFile)
		}
	}

	// 字幕时间轴（真实音频对齐；配音未就绪时按场景时长均分占位）
	// 注意：dubs 的 AudioFile 已转为 URL，时间轴探测需用原名（在调用前保存）
	subs := s.EditorSubtitleTimelineRaw(p, scenes, dubs)

	return map[string]any{
		"project":   p,
		"scenes":    outScenes,
		"dialogues": dubs,
		"subtitles": subs,
		"preflight": preflight,
	}, nil
}

type episodePreflightCheck struct {
	Key      string `json:"key"`
	OK       bool   `json:"ok"`
	Text     string `json:"text"`
	SceneIDs []uint `json:"scene_ids,omitempty"`
}
type episodePreflightResult struct {
	Ready         bool                    `json:"ready"`
	Checks        []episodePreflightCheck `json:"checks"`
	IssueSceneIDs []uint                  `json:"issue_scene_ids"`
}

func buildEpisodePreflight(scenes []models.Scene, shotTotals map[uint]float64, continuity map[uint]models.SceneContinuity, dialogues []models.Dialogue) episodePreflightResult {
	checks := []episodePreflightCheck{}
	issues := map[uint]bool{}
	appendCheck := func(key, successText, failureText string, ids []uint) {
		for _, id := range ids {
			issues[id] = true
		}
		text := successText
		if len(ids) > 0 {
			text = fmt.Sprintf("%d个Scene%s", len(ids), failureText)
		}
		checks = append(checks, episodePreflightCheck{Key: key, OK: len(ids) == 0, Text: text, SceneIDs: ids})
	}
	invalidDuration, mismatch, stale, missingPrompt, invalidContinuity := []uint{}, []uint{}, []uint{}, []uint{}, []uint{}
	for _, scene := range scenes {
		if scene.Duration < minSceneVideoDuration || scene.Duration > maxLongSceneVideoDuration {
			invalidDuration = append(invalidDuration, scene.ID)
		}
		if scene.ShotCount > 0 && math.Abs(shotTotals[scene.ID]-scene.Duration) > shotDurationTolerance {
			mismatch = append(mismatch, scene.ID)
		}
		if scene.PromptStale {
			stale = append(stale, scene.ID)
		}
		if strings.TrimSpace(scene.VideoFullPrompt) == "" {
			missingPrompt = append(missingPrompt, scene.ID)
		}
		cfg := continuity[scene.ID]
		if cfg.Status == "source_invalidated" || strings.TrimSpace(cfg.Error) != "" {
			invalidContinuity = append(invalidContinuity, scene.ID)
		}
	}
	unknownDialogue := []uint{}
	for _, dialogue := range dialogues {
		if strings.TrimSpace(dialogue.Text) == "" {
			continue
		}
		kind, speaker := normalizeScriptSpeech(dialogue.SpeechType, dialogue.Character)
		if kind == "" || (kind != "narration" && strings.TrimSpace(speaker) == "") {
			unknownDialogue = append(unknownDialogue, dialogue.SceneID)
		}
	}
	appendCheck("scene_duration", fmt.Sprintf("所有Scene时长均为%.0f–%.0f秒", minSceneVideoDuration, maxLongSceneVideoDuration), fmt.Sprintf("时长不在%.0f–%.0f秒（短于%.0f秒请与相邻Scene合并）", minSceneVideoDuration, maxLongSceneVideoDuration, minSceneVideoDuration), invalidDuration)
	shotTimingText := "内部Shot配时与Scene一致"
	if len(mismatch) > 0 {
		shotTimingText = fmt.Sprintf("%d个Scene的内部Shot合计与Scene时长不同，仅作配时建议，不阻止生成", len(mismatch))
	}
	checks = append(checks, episodePreflightCheck{Key: "shot_duration", OK: true, Text: shotTimingText, SceneIDs: mismatch})
	appendCheck("dialogue_speaker", "所有有文字的Dialogue均明确说话人/旁白/内心独白", "存在未明确说话人的Dialogue", uniqueUintIDs(unknownDialogue))
	appendCheck("prompt_stale", "所有视频提示词均为最新", "视频提示词已过期", stale)
	appendCheck("prompt_present", "所有Scene均已保存正式视频提示词", "缺少正式视频提示词", missingPrompt)
	appendCheck("continuity", "全Episode连续性来源有效", "连续性来源失效", invalidContinuity)
	issueIDs := make([]uint, 0, len(issues))
	for id := range issues {
		issueIDs = append(issueIDs, id)
	}
	sort.Slice(issueIDs, func(i, j int) bool { return issueIDs[i] < issueIDs[j] })
	return episodePreflightResult{Ready: len(issueIDs) == 0, Checks: checks, IssueSceneIDs: issueIDs}
}

func uniqueUintIDs(ids []uint) []uint {
	seen, out := map[uint]bool{}, []uint{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// EditorSubtitleTimelineRaw 计算该集字幕时间轴（秒），供剪辑台展示：
// 对白配音 ready 时按真实音频时长排布；否则按场景时长均分占位。
func (s *ProjectService) EditorSubtitleTimelineRaw(p *models.Project, scenes []models.Scene, dubs []models.Dialogue) []map[string]any {
	byScene := map[uint][]models.Dialogue{}
	for _, d := range dubs {
		byScene[d.SceneID] = append(byScene[d.SceneID], d)
	}
	ready := true
	for _, d := range dubs {
		if d.Status != "ready" {
			ready = false
			break
		}
	}
	out := make([]map[string]any, 0, len(dubs))
	global := 0.0
	sceneDur := make([]float64, len(scenes))
	for i, sc := range scenes {
		d := normalizeSceneDuration(sc.Duration)
		if sc.VideoFile != "" && sc.VideoGPU != nil {
			abs := s.mediaPath("output_workers", fmt.Sprintf("gpu%d", *sc.VideoGPU), filepath.FromSlash(sc.VideoFile))
			if mi, err := s.remote.ProbeMedia(abs); err == nil && mi.Duration > 0 {
				d = mi.Duration
			}
		}
		sceneDur[i] = d
	}
	const gap = dialogueTimelineGap
	for i, sc := range scenes {
		list := byScene[sc.ID]
		if len(list) == 0 {
			global += sceneDur[i]
			continue
		}
		cursor := global + dialogueOpeningClosingMargin
		if !ready {
			seg := sceneDur[i] / float64(len(list))
			for _, d := range list {
				if d.Position > 0 {
					cursor = global + d.Position
				}
				start := math.Max(global, cursor+d.Offset)
				dur := seg / dialogueSpeed(d)
				out = append(out, map[string]any{
					"dialogue_id": d.ID, "scene_id": d.SceneID, "scene_order": sc.Order,
					"character": d.Character, "text": d.Text,
					"start": start, "end": start + dur, "status": d.Status, "offset": d.Offset,
				})
				cursor = start + dur
			}
			global += sceneDur[i]
			continue
		}
		for _, d := range list {
			if d.Position > 0 {
				cursor = global + d.Position
			}
			start := math.Max(global, cursor+d.Offset)
			dur := 2.0
			if d.AudioFile != "" {
				// AudioFile 可能为 URL（/api/input/pid/name），取文件名后拼真实路径
				name := filepath.Base(strings.TrimPrefix(d.AudioFile, "/api/input/"))
				abs := filepath.Join(s.cfg.Comfy.ComfyDir, "input", fmt.Sprintf("%d", p.ID), name)
				if ad, err := s.remoteMediaDuration(abs); err == nil && ad > 0 {
					dur = ad
				}
			}
			dur /= dialogueSpeed(d)
			out = append(out, map[string]any{
				"dialogue_id": d.ID, "scene_id": d.SceneID, "scene_order": sc.Order,
				"character": d.Character, "text": d.Text,
				"start": start, "end": start + dur, "status": d.Status, "offset": d.Offset,
			})
			cursor = start + dur + gap
		}
		if cursor > global+sceneDur[i] {
			global = cursor
		} else {
			global += sceneDur[i]
		}
	}
	return out
}

type DialogueUpdateInput struct {
	Text               *string  `json:"text"`
	Voice              *string  `json:"voice"`
	Character          *string  `json:"character"`
	SpeechType         *string  `json:"speech_type"`
	Position           *float64 `json:"position"`
	Offset             *float64 `json:"offset"`
	Speed              *float64 `json:"speed"`
	Pitch              *float64 `json:"pitch"`
	Volume             *float64 `json:"volume"`
	Emotion            *string  `json:"emotion"`
	Delivery           *string  `json:"delivery"`
	H3VoiceDescription *string  `json:"h3_voice_description"`
}

func dialogueSpeed(d models.Dialogue) float64 {
	if d.Speed <= 0 {
		return 1
	}
	return d.Speed
}

func dialogueVolume(d models.Dialogue) float64 {
	if d.Volume <= 0 && d.ID == 0 {
		return 1
	}
	return d.Volume
}

// dialogueAudioHash identifies all persisted inputs which determine a QA audio rendition.
func dialogueAudioHash(d models.Dialogue) string {
	raw := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%.4f\x00%.4f\x00%.4f\x00%s\x00%s",
		strings.TrimSpace(d.Text), strings.TrimSpace(d.Character), strings.TrimSpace(d.SpeechType), strings.TrimSpace(d.Voice),
		dialogueSpeed(d), d.Pitch, dialogueVolume(d), strings.TrimSpace(d.Emotion), strings.TrimSpace(d.Delivery))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

func (s *ProjectService) comfyDialogueReferenceFingerprint(d models.Dialogue) string {
	voiceRef, _, err := s.dialogueComfyVoiceRef(&d)
	if err != nil {
		return "invalid-reference:" + err.Error()
	}
	identity := strings.TrimSpace(voiceRef)
	if filepath.IsAbs(identity) {
		if info, statErr := os.Stat(identity); statErr == nil {
			identity += fmt.Sprintf("\x00%d\x00%d", info.Size(), info.ModTime().UnixNano())
		} else {
			identity += "\x00missing:" + statErr.Error()
		}
		return identity
	}
	var upload models.UploadFile
	if err := s.db.Where("task_id = ? AND type = ? AND name = ?", fmt.Sprint(d.ProjectID), "audio", filepath.Base(identity)).Order("id DESC").First(&upload).Error; err == nil {
		identity += fmt.Sprintf("\x00%s\x00%d\x00%d", upload.Path, upload.Size, upload.CreatedAt.UnixNano())
	} else {
		identity += "\x00unregistered"
	}
	return identity
}

func (s *ProjectService) effectiveDialogueAudioHash(d models.Dialogue) string {
	if s.indexTTSExecutionMode() == "comfyui" {
		reference := s.comfyDialogueReferenceFingerprint(d)
		raw := dialogueAudioHash(d) + "\x00index-tts-python-comfyui\x00" + s.cfg.IndexTTS.ComfyModelDir + "\x00" + reference
		return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	}
	if s.indexTTSExecutionMode() == "native_local" && s.indexTTS != nil && s.indexTTS.Enabled() {
		reference, err := s.indexTTS.ReferenceFingerprint(d)
		if err != nil {
			reference = "invalid-reference:" + err.Error()
		}
		raw := dialogueAudioHash(d) + "\x00index-tts-rust\x00" + s.indexTTS.Fingerprint() + "\x00" + reference
		return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	}
	voice, voiceID, model := s.dubVoiceFor(&d)
	raw := dialogueAudioHash(d) + "\x00" + voice + "\x00" + voiceID + "\x00" + model
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

// UpdateDialogue keeps the legacy service API while the HTTP API uses patch-like pointer fields.
func (s *ProjectService) UpdateDialogue(p *models.Project, did uint, text, voice, character, speechType string) (*models.Dialogue, error) {
	input := DialogueUpdateInput{}
	if text != "" {
		input.Text = &text
	}
	if voice != "" {
		input.Voice = &voice
	}
	if character != "" {
		input.Character = &character
	}
	if speechType != "" {
		input.SpeechType = &speechType
	}
	return s.UpdateDialogueFields(p, did, input)
}

// UpdateDialogueFields persists timeline/H3 metadata and invalidates synthesized audio only
// when a field that affects speech output changes.
func (s *ProjectService) UpdateDialogueFields(p *models.Project, did uint, input DialogueUpdateInput) (*models.Dialogue, error) {
	var d models.Dialogue
	if err := s.db.Where("id = ? AND project_id = ?", did, p.ID).First(&d).Error; err != nil {
		return nil, fmt.Errorf("对白不存在")
	}
	updates := map[string]any{}
	audioChanged, promptChanged, timelineChanged := false, false, false
	if input.Text != nil && *input.Text != d.Text {
		updates["text"], audioChanged, promptChanged = strings.TrimSpace(*input.Text), true, true
	}
	if input.Voice != nil && *input.Voice != d.Voice {
		updates["voice"], audioChanged = strings.TrimSpace(*input.Voice), true
	}
	character := d.Character
	if input.Character != nil {
		character = strings.TrimSpace(*input.Character)
		if character != d.Character {
			updates["character"], audioChanged, promptChanged = character, true, true
		}
	}
	if input.SpeechType != nil {
		normalized, normalizedCharacter := normalizeScriptSpeech(*input.SpeechType, character)
		if normalized == "" {
			return nil, fmt.Errorf("发声类型必须是 dialogue、offscreen_dialogue、narration 或 monologue")
		}
		if normalized != d.SpeechType || normalizedCharacter != d.Character {
			updates["speech_type"], updates["character"] = normalized, normalizedCharacter
			audioChanged, promptChanged = true, true
		}
	}
	if input.Position != nil {
		if *input.Position < 0 {
			return nil, fmt.Errorf("position 不可为负数")
		}
		if *input.Position != d.Position {
			updates["position"], timelineChanged = *input.Position, true
		}
	}
	if input.Offset != nil {
		if *input.Offset < -60 || *input.Offset > 60 {
			return nil, fmt.Errorf("offset 需在 -60~60 秒之间")
		}
		if *input.Offset != d.Offset {
			updates["offset"], timelineChanged = *input.Offset, true
		}
	}
	if input.Speed != nil {
		if *input.Speed < 0.5 || *input.Speed > 2 {
			return nil, fmt.Errorf("speed 需在 0.5~2 之间")
		}
		if *input.Speed != dialogueSpeed(d) {
			updates["speed"], audioChanged, timelineChanged = *input.Speed, true, true
		}
	}
	if input.Pitch != nil {
		if *input.Pitch < -12 || *input.Pitch > 12 {
			return nil, fmt.Errorf("pitch 需在 -12~12 半音之间")
		}
		if *input.Pitch != d.Pitch {
			updates["pitch"], audioChanged, timelineChanged = *input.Pitch, true, true
		}
	}
	if input.Volume != nil {
		if *input.Volume < 0 || *input.Volume > 4 {
			return nil, fmt.Errorf("volume 需在 0~4 之间")
		}
		if *input.Volume != dialogueVolume(d) {
			updates["volume"], audioChanged, timelineChanged = *input.Volume, true, true
		}
	}
	if input.Emotion != nil && strings.TrimSpace(*input.Emotion) != d.Emotion {
		updates["emotion"], audioChanged = strings.TrimSpace(*input.Emotion), true
	}
	if input.Delivery != nil && strings.TrimSpace(*input.Delivery) != d.Delivery {
		updates["delivery"], audioChanged = strings.TrimSpace(*input.Delivery), true
	}
	if input.H3VoiceDescription != nil && strings.TrimSpace(*input.H3VoiceDescription) != d.H3VoiceDescription {
		updates["h3_voice_description"] = strings.TrimSpace(*input.H3VoiceDescription)
		promptChanged = true
	}
	if audioChanged {
		// Keep the current file available for QA/revert; stale-only dubbing will replace it.
		updates["status"], updates["error"], updates["audio_token"] = "pending", "", ""
		updates["audio_stale"], updates["audio_stale_reason"] = true, "配音输入或 QA 参数已修改"
	}
	if err := s.db.Model(&d).Updates(updates).Error; err != nil {
		return nil, err
	}
	if audioChanged {
		_ = markDialogueAudioCandidatesStale(s.db, d.ProjectID, d.ID, "对白、角色音色或配音参数已修改")
	} else if timelineChanged {
		_ = markSceneAudioCandidatesStale(s.db, d.ProjectID, d.SceneID, "Dialogue时间线或混音参数已修改")
	}
	if promptChanged {
		_ = s.db.Model(&models.Scene{}).Where("id = ? AND video_full_prompt != ''", d.SceneID).Update("prompt_stale", true).Error
	}
	if input.Text != nil && strings.TrimSpace(*input.Text) != strings.TrimSpace(d.Text) {
		_ = s.db.Model(&models.Shot{}).Where("scene_id = ?", d.SceneID).Updates(map[string]any{"dialogue_ranges_json": "[]", "dialogue": ""}).Error
	}
	s.pushProject(p)
	s.db.First(&d, did)
	return &d, nil
}

var numberedSceneTitlePattern = regexp.MustCompile(`^场景\s*[0-9]+`)

func renumberSceneTitles(tx *gorm.DB, projectID, generation uint, episodeN int) error {
	var scenes []models.Scene
	if err := tx.Where("project_id = ? AND generation = ? AND episode_n = ? AND (archived = ? OR archived IS NULL)", projectID, generation, episodeN, false).Order("`order`, id").Find(&scenes).Error; err != nil {
		return err
	}
	for _, scene := range scenes {
		title := strings.TrimSpace(scene.Title)
		if !numberedSceneTitlePattern.MatchString(title) {
			continue
		}
		updated := numberedSceneTitlePattern.ReplaceAllString(title, fmt.Sprintf("场景%d", scene.Order))
		if updated != title {
			if err := tx.Model(&models.Scene{}).Where("id = ?", scene.ID).Update("title", updated).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ReorderScenes 调整场景顺序：scene_ids 必须是当前版本同一集的完整场景集合。
func (s *ProjectService) ReorderScenes(p *models.Project, sceneIDs []uint) error {
	if len(sceneIDs) < 2 {
		return fmt.Errorf("至少需要 2 个场景")
	}
	seen := make(map[uint]struct{}, len(sceneIDs))
	for _, sid := range sceneIDs {
		if sid == 0 {
			return fmt.Errorf("场景 ID 无效")
		}
		if _, exists := seen[sid]; exists {
			return fmt.Errorf("场景 ID %d 重复", sid)
		}
		seen[sid] = struct{}{}
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		var current models.Project
		if err := tx.First(&current, p.ID).Error; err != nil {
			return err
		}
		var selected []models.Scene
		if err := tx.Where("id IN ? AND project_id = ?", sceneIDs, current.ID).Find(&selected).Error; err != nil {
			return err
		}
		if len(selected) != len(sceneIDs) {
			return fmt.Errorf("场景列表包含不属于项目当前版本的场景")
		}
		episodeN := selected[0].EpisodeN
		for _, scene := range selected[1:] {
			if scene.EpisodeN != episodeN {
				return fmt.Errorf("不能重排不同集的场景")
			}
		}
		generation, err := latestEpisodeGeneration(tx, current.ID, episodeN)
		if err != nil {
			return err
		}
		for _, scene := range selected {
			if scene.Generation != generation {
				return fmt.Errorf("场景列表包含不属于该集当前版本的场景")
			}
		}
		var expectedIDs []uint
		if err := tx.Model(&models.Scene{}).Where("project_id = ? AND generation = ? AND episode_n = ? AND (archived = ? OR archived IS NULL)", current.ID, generation, episodeN, false).Pluck("id", &expectedIDs).Error; err != nil {
			return err
		}
		if len(expectedIDs) != len(sceneIDs) {
			return fmt.Errorf("scene_ids 必须包含该集当前版本的全部场景")
		}
		for _, sid := range expectedIDs {
			if _, exists := seen[sid]; !exists {
				return fmt.Errorf("scene_ids 必须包含该集当前版本的全部场景")
			}
		}

		for i, sid := range sceneIDs {
			result := tx.Model(&models.Scene{}).Where("id = ? AND project_id = ? AND generation = ? AND episode_n = ?", sid, current.ID, generation, episodeN).
				Update("`order`", -1000000000-i)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("场景 %d 在重排期间发生变化", sid)
			}
		}
		for i, sid := range sceneIDs {
			result := tx.Model(&models.Scene{}).Where("id = ? AND project_id = ? AND generation = ? AND episode_n = ?", sid, current.ID, generation, episodeN).
				Update("`order`", i+1)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("场景 %d 在重排期间发生变化", sid)
			}
		}
		return renumberSceneTitles(tx, current.ID, generation, episodeN)
	})
}

// dubVoiceFor 对白音色解析（优先级）：单条对白覆盖 → 角色复刻音色 → 角色预设音色 → 平台角色映射/默认。
// 返回 (预设音色, 复刻音色ID, 复刻合成模型)；复刻音色 ID 非空时用 VC 合成。
func (s *ProjectService) dubVoiceFor(d *models.Dialogue) (string, string, string) {
	if strings.TrimSpace(d.Voice) != "" {
		return d.Voice, "", ""
	}
	if name := strings.TrimSpace(d.Character); name != "" {
		var ch models.Character
		if err := s.db.Where("project_id = ? AND name = ?", d.ProjectID, name).First(&ch).Error; err == nil {
			if ch.VoiceID != "" {
				model := ch.VoiceModel
				if model == "" {
					model = QwenTTSVCModel
				}
				return "", ch.VoiceID, model
			}
			if ch.Voice != "" {
				return ch.Voice, "", ""
			}
		}
	}
	if s.ali != nil {
		return s.ali.Config().VoiceFor(d.Character), "", ""
	}
	return "", "", ""
}

// dubbingUsesClonedVoice 报告配音是否会用到阿里云复刻音色 ID。
// IndexTTS 的两种执行方式都直接引用角色的参考语音文件作为音色来源
// （native_local 见 LocalIndexTTS.referenceFor，comfyui 见 dialogueComfyVoiceRef），
// 只有关闭 IndexTTS 后的云端合成分支才会用 Character.VoiceID。
func (s *ProjectService) dubbingUsesClonedVoice() bool {
	if s == nil {
		return true
	}
	return s.indexTTSExecutionMode() == "disabled"
}

func validateDialogueSpeaker(d models.Dialogue) error {
	if spokenDialogueText(d.Text) == "" {
		return nil
	}
	typeName, speaker := normalizeScriptSpeech(d.SpeechType, d.Character)
	if typeName == "" || speaker == "" {
		return fmt.Errorf("对白 #%d 未指定说话人；只有明确标记为 narration 的内容才是旁白", d.ID)
	}
	return nil
}

// StartDialogueTTS 异步合成单条对白（占位防并发）
func (s *ProjectService) StartDialogueTTS(d *models.Dialogue) error {
	_, _, err := s.startDialogueTTS(d)
	return err
}

// startDialogueTTS returns the exact CAS claim and input digest so persistent
// batch tracking can observe this attempt without weakening Dialogue ownership.
func (s *ProjectService) startDialogueTTS(d *models.Dialogue) (string, string, error) {
	if err := validateDialogueSpeaker(*d); err != nil {
		return "", "", err
	}
	mode := s.indexTTSExecutionMode()
	if mode == "disabled" {
		return "", "", fmt.Errorf("IndexTTS 已禁用")
	}
	if mode == "comfyui" && s.tasks == nil {
		return "", "", fmt.Errorf("ComfyUI 任务服务未配置")
	}
	if mode == "comfyui" {
		if _, _, err := s.dialogueComfyVoiceRef(d); err != nil {
			return "", "", err
		}
	}
	if mode == "native_local" && s.indexTTS == nil {
		return "", "", fmt.Errorf("本地 IndexTTS 运行时未配置")
	}
	if s.upload == nil {
		return "", "", fmt.Errorf("存储未配置")
	}
	token := fmt.Sprintf("tts-%d-%d", d.ID, time.Now().UnixNano())
	claim := s.db.Model(&models.Dialogue{}).Where("id = ? AND status <> ?", d.ID, "synthesizing").
		Updates(map[string]any{"status": "synthesizing", "audio_token": token, "error": ""})
	if claim.Error != nil {
		return "", "", claim.Error
	}
	if claim.RowsAffected == 0 {
		return "", "", fmt.Errorf("对白已在合成或已完成")
	}
	// Refetch after claiming so synthesis and its hash use the latest persisted controls.
	if err := s.db.First(d, d.ID).Error; err != nil {
		s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "audio_token": "", "error": err.Error()})
		return "", "", err
	}
	if err := validateDialogueSpeaker(*d); err != nil {
		s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "error": err.Error()})
		return "", "", err
	}
	hash := s.effectiveDialogueAudioHash(*d)
	go func() {
		if err := s.synthesizeDialogue(d, token, hash); err != nil {
			log.Printf("[dialogue %d] tts failed: %v", d.ID, err)
		}
	}()
	return token, hash, nil
}

const (
	indexTTSComfyTemplateCode    = "indextts_2_5_comfyui_dialogue"
	SettingIndexTTSExecutionMode = "index_tts_execution_mode"
	DefaultIndexTTSExecutionMode = "comfyui"
)

func validIndexTTSExecutionMode(mode string) bool {
	return mode == "comfyui" || mode == "native_local" || mode == "disabled"
}

func (s *ProjectService) indexTTSExecutionMode() string {
	if s.cfg == nil || !s.cfg.IndexTTS.Enabled {
		return "disabled"
	}
	configured := strings.ToLower(strings.TrimSpace(s.cfg.IndexTTS.ExecutionMode))
	if !validIndexTTSExecutionMode(configured) {
		configured = DefaultIndexTTSExecutionMode
	}
	if s.volc == nil {
		return configured
	}
	mode := strings.ToLower(strings.TrimSpace(s.volc.GetSetting(SettingIndexTTSExecutionMode, configured)))
	if !validIndexTTSExecutionMode(mode) {
		return DefaultIndexTTSExecutionMode
	}
	return mode
}

func (s *ProjectService) comfyVoiceFile(projectID uint, voiceRef string) (FileMeta, error) {
	voiceRef = strings.TrimSpace(voiceRef)
	if !filepath.IsAbs(voiceRef) {
		return fileMetaForSharedMaterial(projectID, voiceRef), nil
	}
	if s.upload == nil {
		return FileMeta{}, fmt.Errorf("上传服务未配置，无法导入默认参考音频")
	}
	data, err := os.ReadFile(voiceRef)
	if err != nil {
		return FileMeta{}, fmt.Errorf("读取参考音频失败: %w", err)
	}
	digest := sha256.Sum256(data)
	ext := strings.ToLower(filepath.Ext(voiceRef))
	if ext == "" {
		ext = ".wav"
	}
	name := fmt.Sprintf("voice_default_%x%s", digest[:8], ext)
	taskID := fmt.Sprint(projectID)
	var existing int64
	if s.db.Model(&models.UploadFile{}).Where("task_id = ? AND name = ? AND type = ?", taskID, name, "audio").Count(&existing).Error == nil && existing > 0 {
		return FileMeta{TaskID: taskID, Name: name}, nil
	}
	if _, _, err := s.upload.SaveFile(taskID, "audio", name, data); err != nil {
		return FileMeta{}, fmt.Errorf("导入参考音频失败: %w", err)
	}
	return FileMeta{TaskID: taskID, Name: name}, nil
}

func (s *ProjectService) dialogueComfyVoiceRef(d *models.Dialogue) (string, uint, error) {
	var character models.Character
	characterID := uint(0)
	voiceRef := ""
	if err := s.db.Where("project_id = ? AND name = ?", d.ProjectID, strings.TrimSpace(d.Character)).First(&character).Error; err == nil {
		characterID = character.ID
		voiceRef = strings.TrimSpace(character.VoiceRef)
	} else if d.SpeechType != "narration" && !isNarrationSpeaker(d.Character) {
		return "", 0, fmt.Errorf("角色“%s”不存在，无法读取参考音频", d.Character)
	}
	if voiceRef == "" {
		voiceRef = strings.TrimSpace(d.Voice)
	}
	isNarration := d.SpeechType == "narration" || isNarrationSpeaker(d.Character)
	if voiceRef == "" && isNarration {
		var project models.Project
		if s.db.Select("narrator_voice_ref").First(&project, d.ProjectID).Error == nil {
			voiceRef = strings.TrimSpace(project.NarratorVoiceRef)
		}
	}
	if voiceRef == "" && isNarration && s.cfg != nil {
		voiceRef = strings.TrimSpace(s.cfg.IndexTTS.DefaultVoice)
	}
	if voiceRef == "" {
		if isNarration {
			return "", 0, fmt.Errorf("旁白缺少固定参考音频；请设置显式音色或 IndexTTS default_voice")
		}
		return "", 0, fmt.Errorf("角色“%s”缺少 VoiceRef；生产配音不允许静默共用默认音色", d.Character)
	}
	return voiceRef, characterID, nil
}

func (s *ProjectService) submitDialogueToComfy(d *models.Dialogue, token, inputHash string) error {
	if s.tasks == nil {
		return fmt.Errorf("ComfyUI 任务服务未配置")
	}
	if s.cfg == nil || strings.TrimSpace(s.cfg.IndexTTS.ComfySourceDir) == "" || strings.TrimSpace(s.cfg.IndexTTS.ComfyModelDir) == "" {
		return fmt.Errorf("ComfyUI IndexTTS源码目录或检查点目录未配置")
	}
	var tpl models.Template
	if err := s.db.Where("code = ? AND enabled = ?", indexTTSComfyTemplateCode, true).First(&tpl).Error; err != nil {
		return fmt.Errorf("未启用模板 %s", indexTTSComfyTemplateCode)
	}
	voiceRef, characterID, err := s.dialogueComfyVoiceRef(d)
	if err != nil {
		return err
	}
	file, err := s.comfyVoiceFile(d.ProjectID, voiceRef)
	if err != nil {
		return err
	}
	seed, _ := strconv.ParseUint(inputHash[:16], 16, 64)
	seed &= uint64(^uint64(0) >> 1)
	emotionText := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(d.Emotion), strings.TrimSpace(d.Delivery)}, "，"))
	voiceKey := fmt.Sprintf("project-%d-character-%d", d.ProjectID, characterID)
	if characterID == 0 {
		voiceKey = fmt.Sprintf("project-%d-narrator-%x", d.ProjectID, sha256.Sum256([]byte(voiceRef)))
	}
	task, err := s.tasks.CreateTask(CreateTaskReq{
		TemplateID: tpl.ID,
		Prompt:     d.Text,
		Params: map[string]any{
			"source_dir": s.cfg.IndexTTS.ComfySourceDir, "model_dir": s.cfg.IndexTTS.ComfyModelDir,
			"device": "auto", "precision": "auto",
			"text": d.Text, "language": s.cfg.IndexTTS.Language, "duration_factor": 1.0,
			"seed": seed, "emotion_text": emotionText, "emotion_strength": 0.6,
		},
		Files:       map[string][]FileMeta{"reference_audio": {file}},
		AffinityKey: "indextts-voice:" + voiceKey,
	})
	if err != nil {
		return err
	}
	claim := s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ? AND status = ?", d.ID, token, "synthesizing").Updates(map[string]any{
		"audio_task_id": task.TaskID, "audio_task_hash": inputHash,
	})
	if claim.Error != nil {
		_ = s.tasks.CancelTask(task.TaskID)
		return claim.Error
	}
	if claim.RowsAffected != 1 {
		_ = s.tasks.CancelTask(task.TaskID)
		return fmt.Errorf("对白合成任务绑定已过期")
	}
	go func() {
		if err := s.tasks.Execute(task.TaskID); err != nil && !errors.Is(err, errNoFreeGPU) && !errors.Is(err, errVideoConcurrencyLimit) {
			log.Printf("[dialogue %d] ComfyUI IndexTTS task %s dispatch failed: %v", d.ID, task.TaskID, err)
		}
	}()
	return nil
}

func (s *ProjectService) synthesizeDialogue(d *models.Dialogue, token, inputHash string) error {
	if s.indexTTSExecutionMode() == "comfyui" {
		if err := s.submitDialogueToComfy(d, token, inputHash); err != nil {
			s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "audio_token": "", "audio_task_id": "", "audio_task_hash": "", "error": err.Error()})
			return err
		}
		return nil
	}
	if s.upload == nil {
		s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "error": "存储未配置"})
		return fmt.Errorf("存储未配置")
	}
	if strings.TrimSpace(d.Text) == "" {
		result := s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{
			"status": "ready", "audio_file": "", "previous_audio_file": d.AudioFile, "previous_audio_hash": d.AudioHash,
			"audio_revision": d.AudioRevision + 1, "audio_hash": inputHash, "audio_token": "",
			"audio_stale": false, "audio_stale_reason": "", "error": "",
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("对白合成结果已过期")
		}
		return nil
	}
	var data []byte
	var err error
	extension, provider, runtimeVersion, voiceIdentity := ".mp3", "aliyun", "", ""
	sampleRate, channels, duration := uint32(0), uint32(0), 0.0
	var generationInfo indextts.GenerationInfo
	if s.indexTTSExecutionMode() == "native_local" && s.indexTTS != nil && s.indexTTS.Enabled() {
		var synthesis LocalIndexTTSSynthesis
		synthesis, err = s.indexTTS.Synthesize(context.Background(), *d)
		data, generationInfo = synthesis.WAV, synthesis.Info
		extension, provider, runtimeVersion = ".wav", "index_tts_rust", s.indexTTS.Fingerprint()
		voiceIdentity, _ = s.indexTTS.ReferenceFingerprint(*d)
		sampleRate, channels = 22050, 1
		if len(data) >= 44 {
			duration = float64(len(data)-44) / 2 / float64(sampleRate)
		}
	} else {
		voice, voiceID, vcModel := s.dubVoiceFor(d)
		voiceIdentity = voice
		if voiceID != "" {
			voiceIdentity = voiceID
		}
		runtimeVersion = vcModel
		if s.ali != nil && s.ali.Config().Configured() {
			if voiceID != "" {
				data, err = s.ali.TextToSpeechVC(d.Text, voiceID, vcModel)
			} else {
				data, err = s.ali.TextToSpeech(d.Text, d.Character, voice)
			}
		} else {
			err = fmt.Errorf("本地 IndexTTS 未启用，且阿里云 TTS 未配置")
		}
	}
	if err != nil {
		s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "error": err.Error()})
		return err
	}
	name := fmt.Sprintf("dub_%d_%s%s", d.ID, inputHash[:16], extension)
	path, _, err := s.upload.SaveFile(fmt.Sprintf("%d", d.ProjectID), "audio", name, data)
	if err != nil {
		s.db.Model(&models.Dialogue{}).Where("id = ? AND audio_token = ?", d.ID, token).Updates(map[string]any{"status": "failed", "error": err.Error()})
		return err
	}
	language := ""
	if s.cfg != nil {
		language = s.cfg.IndexTTS.Language
	}
	fileHash, fileSize, hashErr := sceneAudioFileSHA256(path)
	if hashErr != nil {
		return hashErr
	}
	_, err = s.captureDialogueAudio(dialogueAudioCapture{
		ProjectID: d.ProjectID, DialogueID: d.ID, Token: token, InputHash: inputHash,
		Provider: provider, RuntimeVersion: runtimeVersion, VoiceIdentity: voiceIdentity,
		Params: map[string]any{"language": language, "seed": generationInfo.Seed, "speed": dialogueSpeed(*d), "emotion": d.Emotion, "delivery": d.Delivery,
			"semantic_tokens": generationInfo.SemanticTokens, "generated_seconds": generationInfo.GeneratedSeconds,
			"total_ms": generationInfo.Total.Milliseconds(), "gpt_ms": generationInfo.GPT.Milliseconds(), "s2mel_ms": generationInfo.S2Mel.Milliseconds(),
			"bigvgan_ms": generationInfo.BigVGAN.Milliseconds(), "peak": generationInfo.Peak, "rms": generationInfo.RMS, "silence_ratio": generationInfo.SilenceRatio},
		File: filepath.Base(path), FileSHA256: fileHash, FileSize: fileSize,
		SampleRate: sampleRate, Channels: channels, Duration: duration,
	})
	if err != nil {
		return err
	}
	s.pushProject(nil)
	return nil
}

// GenerateSceneDubs 合成场景全部待合成对白
func (s *ProjectService) GenerateSceneDubs(sc *models.Scene) (int, error) {
	var dubs []models.Dialogue
	if err := s.db.Where("scene_id = ? AND status IN ?", sc.ID, []string{"pending", "failed"}).Find(&dubs).Error; err != nil {
		return 0, err
	}
	count := 0
	failures := []error{}
	for i := range dubs {
		if err := s.StartDialogueTTS(&dubs[i]); err != nil {
			failures = append(failures, fmt.Errorf("Dialogue %d: %w", dubs[i].ID, err))
			continue
		}
		count++
	}
	return count, errors.Join(failures...)
}

// GenerateProjectDubs 一键合成项目全部待合成对白
func (s *ProjectService) GenerateProjectDubs(p *models.Project) (int, error) {
	var dubs []models.Dialogue
	if err := s.db.Where("project_id = ? AND status IN ?", p.ID, []string{"pending", "failed"}).Find(&dubs).Error; err != nil {
		return 0, err
	}
	count := 0
	failures := []error{}
	for i := range dubs {
		if err := s.StartDialogueTTS(&dubs[i]); err != nil {
			failures = append(failures, fmt.Errorf("Dialogue %d: %w", dubs[i].ID, err))
			continue
		}
		count++
	}
	return count, errors.Join(failures...)
}

// GenerateEpisodeDubs submits only stale/mismatched dialogue by default, scoped through
// the episode's project-owned scenes so dialogue IDs from another project cannot leak in.
func (s *ProjectService) GenerateEpisodeDubs(p *models.Project, episodeN int, staleOnly bool) (int, error) {
	_, dubs, err := s.episodeDialoguesForSynthesis(p, episodeN, staleOnly)
	if err != nil {
		return 0, err
	}
	count := 0
	failures := []error{}
	for i := range dubs {
		d := &dubs[i]
		stale := d.AudioStale || d.AudioFile == "" || d.AudioHash == "" || d.AudioHash != s.effectiveDialogueAudioHash(*d)
		if stale {
			if err := s.db.Model(d).Updates(map[string]any{"status": "pending", "audio_stale": true, "audio_stale_reason": "配音输入摘要已变化"}).Error; err != nil {
				failures = append(failures, fmt.Errorf("Dialogue %d: %w", d.ID, err))
				continue
			}
		}
		if err := s.StartDialogueTTS(d); err != nil {
			failures = append(failures, fmt.Errorf("Dialogue %d: %w", d.ID, err))
			continue
		}
		count++
	}
	return count, errors.Join(failures...)
}

// EpisodeDubPreview returns the effective QA timeline and project-owned dialogue state.
func (s *ProjectService) EpisodeDubPreview(p *models.Project, episodeN int) (map[string]any, error) {
	data, err := s.EditorData(p, episodeN)
	if err != nil {
		return nil, err
	}
	return map[string]any{"episode_n": episodeN, "dialogues": data["dialogues"], "timeline": data["subtitles"]}, nil
}

// ApplyDialoguePreview approves the current persisted controls for the current audio rendition.
// Providers which do not accept these controls retain them for deterministic preview/merge filters.
func (s *ProjectService) ApplyDialoguePreview(p *models.Project, did uint) (*models.Dialogue, error) {
	var d models.Dialogue
	if err := s.db.Where("id = ? AND project_id = ?", did, p.ID).First(&d).Error; err != nil {
		return nil, fmt.Errorf("对白不存在")
	}
	if strings.TrimSpace(d.AudioFile) == "" {
		return nil, fmt.Errorf("当前对白没有可应用的音频")
	}
	currentHash := s.effectiveDialogueAudioHash(d)
	if d.AudioHash == "" || d.AudioHash != currentHash || d.AudioStale {
		return nil, fmt.Errorf("试听音频与当前文本、音色或表演参数不一致，请先重新合成")
	}
	if err := s.db.Model(&d).Updates(map[string]any{"audio_stale": false, "audio_stale_reason": "", "status": "ready", "error": ""}).Error; err != nil {
		return nil, err
	}
	s.db.First(&d, d.ID)
	return &d, nil
}

// RevertDialogueAudio swaps current and previous audio without deleting either revision.
func (s *ProjectService) RevertDialogueAudio(p *models.Project, did uint) (*models.Dialogue, error) {
	var d models.Dialogue
	if err := s.db.Where("id = ? AND project_id = ?", did, p.ID).First(&d).Error; err != nil {
		return nil, fmt.Errorf("对白不存在")
	}
	if strings.TrimSpace(d.PreviousAudioFile) == "" {
		return nil, fmt.Errorf("没有可回退的上一版音频")
	}
	current, previous := d.AudioFile, d.PreviousAudioFile
	currentHash, previousHash := d.AudioHash, d.PreviousAudioHash
	if previousHash == "" {
		return nil, fmt.Errorf("上一版音频缺少输入摘要，不能安全发布")
	}
	stale := previousHash != s.effectiveDialogueAudioHash(d)
	reason := ""
	if stale {
		reason = "上一版音频与当前对白输入不一致"
	}
	if err := s.db.Model(&d).Updates(map[string]any{"audio_file": previous, "previous_audio_file": current, "audio_hash": previousHash, "previous_audio_hash": currentHash, "audio_revision": d.AudioRevision + 1, "status": "ready", "audio_stale": stale, "audio_stale_reason": reason}).Error; err != nil {
		return nil, err
	}
	s.db.First(&d, d.ID)
	return &d, nil
}

// EpisodeSRT 生成指定集的 SRT 字幕（按场景顺序、场内对白均分时长），返回字幕正文与条数
func (s *ProjectService) EpisodeSRT(p *models.Project, episodeN int) (string, int) {
	generation, err := latestEpisodeGeneration(s.db, p.ID, episodeN)
	if err != nil {
		return "", 0
	}
	var scenes []models.Scene
	s.db.Where("project_id = ? AND episode_n = ? AND generation = ?", p.ID, episodeN, generation).Order("`order`").Find(&scenes)
	if len(scenes) == 0 {
		return "", 0
	}
	sceneIDs := make([]uint, 0, len(scenes))
	for _, sc := range scenes {
		sceneIDs = append(sceneIDs, sc.ID)
	}
	var dubs []models.Dialogue
	s.db.Where("scene_id IN ?", sceneIDs).Order("scene_id, `order`").Find(&dubs)
	byScene := map[uint][]models.Dialogue{}
	for _, d := range dubs {
		byScene[d.SceneID] = append(byScene[d.SceneID], d)
	}
	var sb strings.Builder
	idx, sceneStart, total := 0, 0.0, 0
	for _, sc := range scenes {
		list := byScene[sc.ID]
		total += len(list)
		sceneDuration := normalizeSceneDuration(sc.Duration)
		if len(list) == 0 {
			sceneStart += sceneDuration
			continue
		}
		seg := sceneDuration / float64(len(list))
		cursor := sceneStart
		for _, d := range list {
			if d.Position > 0 {
				cursor = sceneStart + d.Position
			}
			start := math.Max(sceneStart, cursor+d.Offset)
			end := start + seg/dialogueSpeed(d)
			idx++
			writeSRTEntry(&sb, idx, start, end, d.Character, d.Text)
			cursor = end
		}
		sceneStart += sceneDuration
	}
	return sb.String(), total
}

// writeSRTEntry 写一条 SRT 字幕块
func writeSRTEntry(sb *strings.Builder, idx int, start, end float64, character, text string) {
	sb.WriteString(fmt.Sprintf("%d\n", idx))
	sb.WriteString(fmt.Sprintf("%s --> %s\n", formatSRTTime(start), formatSRTTime(end)))
	line := strings.TrimSpace(text)
	if strings.TrimSpace(character) != "" {
		line = character + "：" + line
	}
	sb.WriteString(line + "\n\n")
}

// formatSRTTime 秒 → SRT 时间码 HH:MM:SS,mmm
func formatSRTTime(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	totalMs := int(sec * 1000)
	h := totalMs / 3600000
	m := (totalMs % 3600000) / 60000
	se := (totalMs % 60000) / 1000
	ms := totalMs % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, se, ms)
}

// ---------- 进度推送 ----------

func (s *ProjectService) pushProject(p *models.Project) {
	// 项目状态变化由前端在轮询/刷新时获取，这里广播轻量通知
	if s.hub != nil {
		s.hub.Broadcast("project_update", map[string]any{"t": time.Now().UnixMilli()})
	}
}

// PushProject 供其他组件触发项目状态广播
func (s *ProjectService) PushProject(p *models.Project) {
	s.pushProject(p)
}

func (s *ProjectService) StartIndexTTS() error {
	if s.indexTTS == nil || s.indexTTSExecutionMode() != "native_local" {
		return nil
	}
	return s.indexTTS.Start()
}

func (s *ProjectService) Stop() {
	if s.indexTTS != nil {
		_ = s.indexTTS.Close()
	}
	close(s.stopped)
}

// detectImageExt 根据魔数判断图片扩展名
func detectImageExt(data []byte) string {
	switch {
	case len(data) >= 8 && data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47:
		return ".png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return ".jpg"
	case len(data) >= 12 && data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F' && data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P':
		return ".webp"
	default:
		return ".png"
	}
}
