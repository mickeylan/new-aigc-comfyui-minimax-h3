package api

import (
	"strings"

	"github.com/gin-gonic/gin"

	"comfyui-console/internal/config"
	"comfyui-console/internal/service"
	"comfyui-console/internal/static"
)

type Router struct {
	cfg *config.Config
	svc *service.Service
}

func NewRouter(cfg *config.Config, svc *service.Service) *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	r.GET("/api/health", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	r.GET("/api/release", svc.HandleGetRelease)

	// 实例管理
	r.GET("/api/instances", svc.HandleListInstances)
	r.POST("/api/instances", svc.HandleRegisterInstance)
	r.DELETE("/api/instances/:id", svc.HandleDeleteInstance)
	r.POST("/api/instances/:id/start", svc.HandleInstanceStart)
	r.POST("/api/instances/:id/stop", svc.HandleInstanceStop)
	r.POST("/api/instances/:id/restart", svc.HandleInstanceRestart)
	r.POST("/api/instances/start-all", svc.HandleStartAll)
	r.POST("/api/instances/stop-all", svc.HandleStopAll)
	r.POST("/api/instances/restart-all", svc.HandleRestartAll)

	// GPU 监控
	r.GET("/api/gpus", svc.HandleListGPUs)

	// 模板与只读模型能力目录
	r.GET("/api/templates", svc.HandleListTemplates)
	r.POST("/api/templates/reload", svc.HandleReloadTemplates)
	r.GET("/api/model-catalog", svc.HandleListModelCatalog)
	r.GET("/api/model-capabilities", svc.HandleModelCapabilities)

	// 项目无关的生产试验场
	r.GET("/api/playground/runs", svc.HandleListPlaygroundRuns)
	r.POST("/api/playground/runs", svc.HandleCreatePlaygroundRun)
	r.GET("/api/playground/runs/:id", svc.HandleGetPlaygroundRun)
	r.PATCH("/api/playground/runs/:id/star", svc.HandleStarPlaygroundRun)
	r.POST("/api/playground/runs/:id/star", svc.HandleStarPlaygroundRun)
	r.POST("/api/playground/runs/:id/promote", svc.HandlePromotePlaygroundRun)

	// 任务
	r.GET("/api/tasks", svc.HandleListTasks)
	r.DELETE("/api/tasks", svc.HandleClearTasks)
	r.GET("/api/tasks/:id", svc.HandleGetTask)
	r.GET("/api/tasks/:id/diagnostics", svc.HandleTaskDiagnostics)
	r.POST("/api/tasks/:id/reconcile", svc.HandleReconcileTask)
	r.POST("/api/tasks", svc.HandleCreateTask)
	r.POST("/api/tasks/:id/cancel", svc.HandleCancelTask)
	r.POST("/api/tasks/:id/requeue", svc.HandleRequeueTask)
	r.POST("/api/tasks/cancel-all", svc.HandleCancelAllTasks)
	r.POST("/api/tasks/:id/rerun", svc.HandleRerunTask)

	// 文件
	r.POST("/api/upload", svc.HandleUpload)
	r.GET("/api/output/:gpu/*path", svc.HandleOutputFile)
	r.GET("/api/instances/:id/output/*path", svc.HandleInstanceOutputFile)
	r.GET("/api/media/:gpu/*path", svc.HandleMediaInfo)

	// 实时推送
	r.GET("/api/ws", svc.HandleWS)

	// 平台设置（火山引擎）
	r.GET("/api/settings", svc.HandleGetSettings)
	r.PUT("/api/settings", svc.HandleUpdateSettings)
	r.POST("/api/settings/test-text", svc.HandleTestText)
	r.POST("/api/settings/test-image", svc.HandleTestImage)
	r.POST("/api/settings/test-tts", svc.HandleTestTTS)
	r.GET("/api/text-provider/capabilities", svc.HandleTextProviderCapabilities)
	r.POST("/api/prompt-workshop/first-frame-polish", svc.HandleFirstFramePromptPolish)
	r.GET("/api/qwen-image-2.1/prompt-programs", svc.HandleListQwenImagePromptPrograms)
	r.POST("/api/qwen-image-2.1/prompt-programs/:code/generate", svc.HandleGenerateQwenImagePrompt)

	// 漫剧项目
	r.GET("/api/projects", svc.HandleListProjects)
	r.POST("/api/projects", svc.HandleCreateProject)
	r.GET("/api/projects/:id", svc.HandleGetProject)
	r.GET("/api/projects/:id/combat-loras", svc.HandleGetCombatLoras)
	r.GET("/api/projects/:id/scenes/:sid/combat-loras", svc.HandleGetCombatLoras)
	r.PATCH("/api/projects/:id/combat-loras", svc.HandlePatchProjectCombatLoras)
	r.PATCH("/api/projects/:id/scenes/:sid/combat-loras", svc.HandlePatchSceneCombatLoras)
	r.GET("/api/projects/:id/episodes", svc.HandleGetProjectEpisodes)
	r.POST("/api/projects/:id/episodes", svc.HandleCreateProjectEpisode)
	r.PATCH("/api/projects/:id/episodes/:number", svc.HandleUpdateProjectEpisode)
	r.DELETE("/api/projects/:id/episodes/:number", svc.HandleDeleteProjectEpisode)
	r.POST("/api/projects/:id/episodes/:number/story-dialogues/sync", svc.HandleSyncEpisodeStoryDialogues)
	r.GET("/api/projects/:id/episodes/:number/screenplay", svc.HandleGetEpisodeScreenplay)
	r.POST("/api/projects/:id/episodes/:number/screenplay/preview", svc.HandlePreviewScreenplayImport)
	r.POST("/api/projects/:id/episodes/:number/screenplay/adapt", svc.HandleAdaptScreenplayImport)
	r.POST("/api/projects/:id/episodes/:number/screenplay/apply", svc.HandleApplyScreenplayImport)
	r.GET("/api/projects/:id/episodes/:number/screenplay/export/:format", svc.HandleExportScreenplay)
	r.GET("/api/projects/:id/episodes/:number/continuity", svc.HandleEpisodeContinuity)
	r.POST("/api/projects/:id/episodes/:number/continuity/regenerate", svc.HandleRegenerateEpisodeContinuity)
	r.GET("/api/projects/:id/episodes/:number/continuity/chain", svc.HandleEpisodeContinuityChain) // 只读链式预览：按显式连续性来源排出等待关系
	r.PUT("/api/projects/:id", svc.HandleUpdateProject)
	r.DELETE("/api/projects/:id", svc.HandleDeleteProject)
	r.POST("/api/projects/:id/script", svc.HandleGenerateScript)
	r.POST("/api/projects/:id/script/render", svc.HandleRenderScriptFromText)
	r.POST("/api/projects/:id/script/expand", svc.HandleExpandScript)
	r.POST("/api/projects/:id/script-revisions", svc.HandleCreateScriptRevision)
	r.GET("/api/projects/:id/script-revisions", svc.HandleListScriptRevisions)
	r.GET("/api/projects/:id/script-revisions/:rid", svc.HandleGetScriptRevision)
	r.POST("/api/projects/:id/script-revisions/:rid/restore", svc.HandleRestoreScriptRevision)
	r.POST("/api/projects/:id/generation/reset", svc.HandleResetProjectGeneration)
	r.POST("/api/projects/:id/production-entities/sync", svc.HandleSyncProjectProductionEntities)
	r.POST("/api/projects/:id/plan", svc.HandleGeneratePlan)
	r.PUT("/api/projects/:id/plan/episodes", svc.HandleUpdatePlanEpisodes)
	r.POST("/api/projects/:id/generate", svc.HandleGenerateProject)
	r.POST("/api/projects/:id/images", svc.HandleGenerateAllImages)
	r.POST("/api/projects/:id/videos", svc.HandleGenerateAllVideos)
	r.POST("/api/projects/:id/scenes/merge/preview", svc.HandlePreviewManualSceneMerge)
	r.POST("/api/projects/:id/scenes/merge/apply", svc.HandleApplyManualSceneMerge)
	r.PATCH("/api/projects/:id/scenes/:sid", svc.HandleUpdateScene)
	r.PATCH("/api/projects/:id/scenes/:sid/storyboard-video-role", svc.HandleUpdateSceneStoryboardVideoRole)
	r.POST("/api/projects/:id/scenes/:sid/content/expand", svc.HandleExpandSceneContent)
	r.POST("/api/projects/:id/scenes/:sid/story/preview", svc.HandlePreviewSceneStory)
	r.POST("/api/projects/:id/scenes/:sid/story/apply", svc.HandleApplySceneStory)
	r.POST("/api/projects/:id/scenes/:sid/dialogue/analyze", svc.HandleAnalyzeSceneDialogue)
	r.POST("/api/projects/:id/scenes/:sid/dialogue/apply", svc.HandleApplySceneDialogue)
	r.POST("/api/projects/:id/scenes/:sid/blocking/analyze", svc.HandleAnalyzeSceneBlocking)
	r.POST("/api/projects/:id/scenes/:sid/blocking/inherit", svc.HandleInheritSceneBlocking)
	r.PUT("/api/projects/:id/scenes/:sid/blocking", svc.HandleSaveSceneBlocking)
	r.POST("/api/projects/:id/scenes/:sid/blocking/prompts/:kind/preview", svc.HandlePreviewSceneBlockingPrompt)
	r.POST("/api/projects/:id/scenes/:sid/blocking/prompts/:kind/apply", svc.HandleApplySceneBlockingPrompt)
	r.POST("/api/projects/:id/scenes/:sid/topview/dispatch", svc.HandleTopviewDispatchDraft)
	r.PUT("/api/projects/:id/scenes/:sid/topview/dispatch", svc.HandleApplyTopviewDispatch)
	r.POST("/api/projects/:id/scenes/:sid/reassign-episode", svc.HandleReassignSceneEpisode)
	r.POST("/api/projects/:id/scenes/:sid/prompt/redesign", svc.HandleRedesignScenePrompt)
	r.POST("/api/projects/:id/scenes/:sid/shots/director-draft", svc.HandleGenerateSceneDirectorDraft)
	r.GET("/api/projects/:id/scenes/:sid/end-state", svc.HandleGetSceneEndState)
	r.PUT("/api/projects/:id/scenes/:sid/end-state", svc.HandleSaveSceneEndState)
	r.POST("/api/projects/:id/scenes/:sid/end-state/extract", svc.HandleExtractSceneEndState)
	r.GET("/api/projects/:id/scenes/:sid/generation-snapshots", svc.HandleListGenerationSnapshots)
	r.GET("/api/projects/:id/scenes/:sid/preparation-stages", svc.HandleListPreparationStages)
	r.GET("/api/projects/:id/scenes/:sid/previsualization", svc.HandleGetScenePrevisualization)
	r.PUT("/api/projects/:id/scenes/:sid/previsualization", svc.HandleSaveScenePrevisualization)
	r.POST("/api/projects/:id/scenes/:sid/previsualization/plan", svc.HandlePlanScenePrevisualization)
	r.GET("/api/projects/:id/scenes/:sid/studio-execution/source", svc.HandleGetStudioExecutionSource)
	r.POST("/api/projects/:id/scenes/:sid/studio-execution/plan", svc.HandlePlanStudioExecution)
	r.GET("/api/projects/:id/scenes/:sid/previsualization/frames", svc.HandleListShotPrevisFrames)
	r.POST("/api/projects/:id/scenes/:sid/previsualization/frames", svc.HandleBindShotPrevisFrame)
	r.POST("/api/projects/:id/scenes/:sid/previsualization/frames/:fid/prompt/preview", svc.HandlePreviewShotPrevisFramePrompt)
	r.POST("/api/projects/:id/scenes/:sid/previsualization/frames/:fid/prompt/apply", svc.HandleApplyShotPrevisFramePrompt)
	r.POST("/api/projects/:id/scenes/:sid/storyboard-sheet/anchors", svc.HandleStoryboardSheetAnchors)
	r.POST("/api/projects/:id/scenes/:sid/storyboard-sheet", svc.HandleGenerateStoryboardSheet)
	r.GET("/api/projects/:id/scenes/:sid/storyboard-sheets", svc.HandleListStoryboardSheets)
	r.POST("/api/projects/:id/scenes/:sid/supplement/draft", svc.HandleSceneSupplementDraft)
	r.POST("/api/projects/:id/scenes/:sid/supplement/apply", svc.HandleApplySceneSupplement)
	r.POST("/api/projects/:id/scenes/:sid/shots/refine-patch", svc.HandleShotRefinePatchDraft)
	r.POST("/api/projects/:id/scenes/:sid/shots/refine-patch/apply", svc.HandleApplyShotRefinePatch)
	r.GET("/api/projects/:id/scenes/:sid/shots/refine-patches", svc.HandleListShotRefinePatches)
	r.POST("/api/projects/:id/scenes/:sid/shots/refine-patches/:vid/rollback", svc.HandleRollbackShotRefinePatch)
	r.POST("/api/projects/:id/episodes/:number/shot-split", svc.HandleCreateShotSplitBatch)
	r.GET("/api/projects/:id/episodes/:number/shot-split", svc.HandleListShotSplitBatches)
	r.GET("/api/projects/:id/episodes/:number/shot-split/:bid", svc.HandleGetShotSplitBatch)
	r.POST("/api/projects/:id/episodes/:number/shot-split/:bid/:action", svc.HandleControlShotSplitBatch)
	r.GET("/api/projects/:id/combat-references/search", svc.HandleSearchCombatReferences)
	r.GET("/api/projects/:id/combat-references/:scope/:rid", svc.HandleGetCombatReference)
	r.GET("/api/projects/:id/combat-references/:scope/:rid/showcase", svc.HandleGetCombatShowcase)
	r.POST("/api/projects/:id/scenes/:sid/skills/visual-beats", svc.HandleVisualBeatDecomposition)
	r.POST("/api/projects/:id/scenes/:sid/skills/faithful-polish", svc.HandleFaithfulPromptPolish)
	r.POST("/api/projects/:id/scenes/:sid/skills/asset-continuity-review", svc.HandleAssetContinuityReviewDraft)
	r.POST("/api/projects/:id/scenes/:sid/skills/coverage-review", svc.HandleCoverageReviewDraft)
	r.POST("/api/projects/:id/skills/creative-intent", svc.HandleCreativeIntent)
	// 项目资产对账与生成/上传变体
	r.POST("/api/projects/:id/assets/reconciliation/preview", svc.HandleSuggestAssetReconciliation)
	r.POST("/api/projects/:id/assets/reconciliation/apply", svc.HandleApplyAssetReconciliation)
	r.GET("/api/projects/:id/asset-variants", svc.HandleListAssetVariants)
	r.POST("/api/projects/:id/asset-variants", svc.HandleRegisterAssetVariant)
	r.POST("/api/projects/:id/asset-variants/:vid/select", svc.HandleSelectAssetVariant)
	r.PATCH("/api/projects/:id/asset-variants/:vid/favorite", svc.HandleFavoriteAssetVariant)
	r.DELETE("/api/projects/:id/asset-variants/:vid", svc.HandleDeleteAssetVariant)
	r.GET("/api/projects/:id/prompt-policy-overrides", svc.HandleListPromptPolicyOverrides)
	r.GET("/api/projects/:id/prompt-policy-effective", svc.HandleResolvePromptPolicy)
	r.POST("/api/projects/:id/prompt-policy-overrides", svc.HandleCreatePromptPolicyOverride)
	r.PUT("/api/projects/:id/prompt-policy-overrides/:poid", svc.HandleUpdatePromptPolicyOverride)
	r.DELETE("/api/projects/:id/prompt-policy-overrides/:poid", svc.HandleDeletePromptPolicyOverride)
	r.GET("/api/projects/:id/episodes/:number/editing-draft", svc.HandleGetEditingDraft)
	r.PUT("/api/projects/:id/episodes/:number/editing-draft", svc.HandleSaveEditingDraft)
	r.GET("/api/projects/:id/scenes/:sid/references", svc.HandleGetSceneReferences)
	r.PUT("/api/projects/:id/scenes/:sid/references", svc.HandleUpdateSceneReferences)
	// 本地烧录字幕检测：只给时间提示，不修改视频；不确定需人工判断
	r.GET("/api/projects/:id/scenes/:sid/subtitle-check", svc.HandleGetSceneSubtitleCheck)
	r.POST("/api/projects/:id/scenes/:sid/subtitle-check", svc.HandleRunSceneSubtitleCheck)
	r.PUT("/api/projects/:id/scenes/:sid/subtitle-check/decision", svc.HandleDecideSceneSubtitleCheck)
	r.GET("/api/projects/:id/scenes/:sid/references/face-cover", svc.HandleGetSceneReferenceFaceCover)
	r.PUT("/api/projects/:id/scenes/:sid/references/face-cover", svc.HandleSaveSceneReferenceFaceCover)
	r.DELETE("/api/projects/:id/scenes/:sid/references/face-cover", svc.HandleRestoreSceneReferenceFaceCover)
	r.PATCH("/api/projects/:id/scenes/:sid/locks", svc.HandleUpdateSceneLocks)
	r.POST("/api/projects/:id/scenes/:sid/image", svc.HandleGenerateSceneImage)
	r.POST("/api/projects/:id/scenes/:sid/image/upload", svc.HandleUploadSceneImage)
	r.POST("/api/projects/:id/scenes/:sid/orbit", svc.HandleStartSceneOrbit)
	r.GET("/api/projects/:id/scenes/:sid/orbits", svc.HandleListSceneOrbits)
	r.POST("/api/projects/:id/scenes/:sid/orbits/:oid/adopt", svc.HandleAdoptSceneOrbitFrame)
	r.POST("/api/projects/:id/scenes/:sid/video/upload", svc.HandleUploadSceneVideo)
	r.POST("/api/projects/:id/scenes/:sid/video/material", svc.HandleReplaceSceneVideoFromMaterial)
	r.POST("/api/studio/scene-design/plan", svc.HandlePlanStudioSceneDesign)
	r.GET("/api/projects/:id/studio-design/story", svc.HandlePreviewStudioDesignStory)
	r.GET("/api/projects/:id/studio-design/locations", svc.HandleListStudioDesignLocations)
	r.POST("/api/studio/previs-revision/suggest", svc.HandlePrevisRevision)
	r.GET("/api/studio/location/templates", svc.HandleStudioLocationTemplates)
	r.POST("/api/projects/:id/scenes/:sid/location-generations", svc.HandleCreateStudioLocation)
	r.GET("/api/projects/:id/scenes/:sid/location-generations", svc.HandleGetStudioLocation)
	r.GET("/api/projects/:id/scenes/:sid/location-generations/:tid", svc.HandleGetStudioLocation)
	r.GET("/api/projects/:id/scenes/:sid/candidates", svc.HandleListSceneCandidates)
	r.PATCH("/api/projects/:id/candidates/:cid/review", svc.HandleReviewGenerationCandidate)
	r.POST("/api/projects/:id/candidates/:cid/select", svc.HandleSelectGenerationCandidate)
	r.POST("/api/projects/:id/candidates/:cid/branch", svc.HandleBranchGenerationCandidate)
	r.POST("/api/projects/:id/candidates/:cid/retry", svc.HandleRetryGenerationCandidate)
	r.DELETE("/api/projects/:id/candidates/:cid", svc.HandleDeleteGenerationCandidate)
	r.GET("/api/projects/:id/generated-media", svc.HandleListGeneratedMedia)
	r.POST("/api/projects/:id/generated-media/:family/:mid/select", svc.HandleSelectGeneratedMedia)
	r.PATCH("/api/projects/:id/generated-media/:family/:mid/favorite", svc.HandleFavoriteGeneratedMedia)
	r.DELETE("/api/projects/:id/generated-media/:family/:mid", svc.HandleDeleteGeneratedMedia)
	r.POST("/api/projects/:id/generated-media/bulk-delete", svc.HandleBulkDeleteGeneratedMedia)
	r.POST("/api/projects/:id/scenes/:sid/video", svc.HandleGenerateSceneVideo)
	r.GET("/api/projects/:id/scenes/:sid/video/prompt", svc.HandleGetSceneVideoPrompt)
	r.POST("/api/projects/:id/scenes/:sid/video/prompt/regenerate", svc.HandleRegenerateSceneVideoPrompt)
	r.POST("/api/projects/:id/scenes/:sid/video/prompt/translate", svc.HandleTranslateSceneVideoPrompt)
	r.PUT("/api/projects/:id/scenes/:sid/video/prompt/master", svc.HandlePutSceneVideoPromptMaster)
	r.POST("/api/projects/:id/scenes/:sid/video/prompt/confirm", svc.HandleConfirmSceneVideoPrompt)
	r.PUT("/api/projects/:id/scenes/:sid/video/prompt", svc.HandleUpdateSceneVideoPrompt)
	r.POST("/api/projects/:id/scenes/:sid/video/frame-upload", svc.HandleUploadSceneVideoFrame)
	// 3D 场景编辑器的存档：JSON 落在 data/scene-archives，表里只存元数据
	r.POST("/api/scene-archives", svc.HandleCreateSceneArchive)
	r.GET("/api/scene-archives", svc.HandleListSceneArchives)
	r.GET("/api/scene-archives/:id", svc.HandleGetSceneArchive)
	r.PATCH("/api/scene-archives/:id", svc.HandleRenameSceneArchive)
	r.DELETE("/api/scene-archives/:id", svc.HandleDeleteSceneArchive)
	// 预览代理与帧精确定位元数据（只读源视频，不改 Scene）
	r.GET("/api/projects/:id/scenes/:sid/media-info", svc.HandleSceneMediaInfo)
	r.GET("/api/projects/:id/scenes/:sid/proxy", svc.HandleGetSceneProxy)
	r.POST("/api/projects/:id/scenes/:sid/proxy", svc.HandleCreateSceneProxy)
	// 导出前一致性检查：走与正式导出相同的校验，但不创建任务
	r.POST("/api/projects/:id/audio-merge/preflight", svc.HandlePreflightAudioMerge)
	r.POST("/api/projects/:id/scenes/:sid/video/cancel", svc.HandleCancelSceneVideo)
	r.POST("/api/projects/:id/merge", svc.HandleCreateMerge)
	r.POST("/api/projects/:id/audio-merge", svc.HandleCreateAudioMerge)
	r.POST("/api/projects/:id/merge-all", svc.HandleCreateAllMerges)
	r.GET("/api/projects/:id/merges", svc.HandleListMerges)
	r.POST("/api/projects/:id/merges/:mid/retry", svc.HandleRetryMerge)
	r.DELETE("/api/projects/:id/merges/:mid", svc.HandleDeleteMerge)
	// 声景、音效与背景音乐层（仅管理已有音频，不调用生成供应商）
	r.GET("/api/projects/:id/audio-layers", svc.HandleListAudioLayers)
	r.GET("/api/projects/:id/audio-layers/preflight", svc.HandleAudioLayerPreflight)
	r.POST("/api/projects/:id/audio-layers", svc.HandleCreateAudioLayer)
	r.PUT("/api/projects/:id/audio-layers/:aid", svc.HandleUpdateAudioLayer)
	r.DELETE("/api/projects/:id/audio-layers/:aid", svc.HandleDeleteAudioLayer)
	// 非对白功能文字：人物出场、地点、时间、过场与结束卡
	r.GET("/api/projects/:id/screen-text-cues", svc.HandleListScreenTextCues)
	r.GET("/api/projects/:id/screen-text-cues/preflight", svc.HandleScreenTextPreflight)
	r.POST("/api/projects/:id/screen-text-cues", svc.HandleCreateScreenTextCue)
	r.PUT("/api/projects/:id/screen-text-cues/:cid", svc.HandleUpdateScreenTextCue)
	r.GET("/api/projects/:id/screen-text-cues/:cid/render-preview", svc.HandleRenderScreenTextPreview)
	r.DELETE("/api/projects/:id/screen-text-cues/:cid", svc.HandleDeleteScreenTextCue)
	// 配乐 Cue Sheet：先经 music-caption-rewriter 生成并人工审核；本阶段不创建 ComfyUI 音乐任务。
	r.GET("/api/projects/:id/music-cue-sheets", svc.HandleListMusicCueSheets)
	r.GET("/api/projects/:id/music-library", svc.HandleListMusicLibrary)
	r.POST("/api/projects/:id/music-library/draft", svc.HandleDraftMusicLibrary)
	r.POST("/api/projects/:id/music-library/:cid/place", svc.HandlePlaceMusicLibraryTrack)
	r.POST("/api/projects/:id/music-cue-sheets/draft", svc.HandleDraftMusicCueSheets)
	r.POST("/api/projects/:id/music-cue-sheets", svc.HandleCreateMusicCueSheet)
	r.PUT("/api/projects/:id/music-cue-sheets/:cid", svc.HandleUpdateMusicCueSheet)
	r.POST("/api/projects/:id/music-cue-sheets/:cid/rewrite", svc.HandleRewriteMusicCueSheet)
	r.POST("/api/projects/:id/music-cue-sheets/:cid/review", svc.HandleReviewMusicCueSheet)
	// Music 3候选由已审核Cue显式生成，完成后保留为待试听候选，不自动采用。
	r.POST("/api/projects/:id/music-cue-sheets/:cid/generate", svc.HandleGenerateMusicCandidate)
	r.GET("/api/projects/:id/music-cue-sheets/:cid/candidates", svc.HandleListMusicCandidates)
	r.POST("/api/projects/:id/music-cue-sheets/:cid/candidates/:mid/review", svc.HandleReviewMusicCandidate)
	r.POST("/api/projects/:id/music-cue-sheets/:cid/candidates/:mid/select", svc.HandleSelectMusicCandidate)
	r.POST("/api/projects/:id/music-cue-sheets/:cid/candidates/:mid/unselect", svc.HandleUnselectMusicCandidate)
	r.DELETE("/api/projects/:id/music-cue-sheets/:cid/candidates/:mid", svc.HandleDeleteMusicCandidate)
	r.DELETE("/api/projects/:id/music-cue-sheets/:cid", svc.HandleDeleteMusicCueSheet)
	r.POST("/api/projects/:id/music-cue-sheets/batch-approve", svc.HandleBatchApproveMusicCueSheets)
	r.GET("/api/fonts", svc.HandleListApprovedFonts)
	// 对白配音与字幕
	r.GET("/api/projects/:id/scenes/:sid/dialogues", svc.HandleListSceneDialogues)
	r.POST("/api/projects/:id/scenes/:sid/dub", svc.HandleGenerateSceneDub)
	r.POST("/api/projects/:id/dub", svc.HandleGenerateProjectDub)
	r.POST("/api/projects/:id/episodes/:number/dub", svc.HandleGenerateEpisodeDub)
	r.GET("/api/projects/:id/episodes/:number/dub/batches", svc.HandleListEpisodeDialogueSynthesisBatches)
	r.GET("/api/projects/:id/episodes/:number/dub/batches/:bid", svc.HandleGetEpisodeDialogueSynthesisBatch)
	r.POST("/api/projects/:id/episodes/:number/dub/batches/:bid/retry", svc.HandleRetryEpisodeDialogueSynthesisBatch)
	r.POST("/api/projects/:id/episodes/:number/dub/export", svc.HandleExportEpisodeDialogueWAV)
	r.POST("/api/projects/:id/episodes/:number/dub/stems/export", svc.HandleExportEpisodeDialogueStems)
	r.GET("/api/projects/:id/episodes/:number/dub/preview", svc.HandleEpisodeDubPreview)
	r.GET("/api/projects/:id/episodes/:number/voice-studio", svc.HandleEpisodeVoiceStudio)
	r.POST("/api/projects/:id/episodes/:number/dub/srt/preview", svc.HandlePreviewEpisodeSRT)
	r.POST("/api/projects/:id/episodes/:number/dub/srt/apply", svc.HandleApplyEpisodeSRT)
	r.GET("/api/projects/:id/srt", svc.HandleEpisodeSRT)
	// 剪辑台
	r.GET("/api/projects/:id/editor", svc.HandleEditorData)
	r.PUT("/api/projects/:id/dialogues/:did", svc.HandleUpdateDialogue)
	r.POST("/api/projects/:id/dialogues/:did/dub", svc.HandleRedubDialogue)
	r.POST("/api/projects/:id/dialogues/:did/preview/apply", svc.HandleApplyDialoguePreview)
	r.POST("/api/projects/:id/dialogues/:did/audio/revert", svc.HandleRevertDialogueAudio)
	r.GET("/api/projects/:id/dialogues/:did/audio-candidates", svc.HandleListDialogueAudioCandidates)
	r.PATCH("/api/projects/:id/dialogues/:did/audio-candidates/:cid/review", svc.HandleReviewDialogueAudioCandidate)
	r.POST("/api/projects/:id/dialogues/:did/audio-candidates/:cid/select", svc.HandleSelectDialogueAudioCandidate)
	r.GET("/api/projects/:id/scenes/:sid/audio-candidates", svc.HandleListSceneAudioCandidates)
	r.POST("/api/projects/:id/scenes/:sid/audio-candidates", svc.HandleCreateSceneAudioCandidate)
	r.PATCH("/api/projects/:id/scenes/:sid/audio-candidates/:cid/review", svc.HandleReviewSceneAudioCandidate)
	r.PUT("/api/projects/:id/editor/order", svc.HandleReorderScenes)
	r.PATCH("/api/projects/:id/scenes/:sid/duration", svc.HandleUpdateSceneDuration)
	// 角色资产
	r.GET("/api/projects/:id/characters", svc.HandleListCharacters)
	r.GET("/api/projects/:id/characters/history", svc.HandleGetCharacterHistory)
	r.POST("/api/projects/:id/characters", svc.HandleCreateCharacter)
	r.POST("/api/projects/:id/characters/portraits", svc.HandleGenerateAllPortraits)
	r.PUT("/api/projects/:id/characters/:cid", svc.HandleUpdateCharacter)
	r.PATCH("/api/projects/:id/characters/:cid/name", svc.HandleRenameCharacter)
	r.PUT("/api/projects/:id/characters/:cid/body-profile", svc.HandleUpdateCharacterBodyProfile) // 3D 白模体型档案（不使形象失效）
	r.PUT("/api/projects/:id/body-proportion", svc.HandleUpdateProjectBodyProportion)             // 项目默认白模比例
	r.DELETE("/api/projects/:id/characters/:cid", svc.HandleDeleteCharacter)
	r.POST("/api/projects/:id/characters/:cid/portrait", svc.HandleGenerateCharacterPortrait)
	r.GET("/api/projects/:id/characters/:cid/face-design", svc.HandleFaceDesignOptions)
	r.POST("/api/projects/:id/characters/:cid/face-design/references", svc.HandleUploadFaceDesignReference)
	r.POST("/api/projects/:id/characters/:cid/face-design/preview", svc.HandlePreviewFaceDesign)
	r.POST("/api/projects/:id/characters/:cid/face-design/generate", svc.HandleStartFaceDesign)
	r.POST("/api/projects/:id/characters/:cid/portrait/recover", svc.HandleRecoverCharacterPortrait)
	r.POST("/api/projects/:id/characters/:cid/portrait/reset", svc.HandleResetCharacterPortrait)
	r.POST("/api/projects/:id/characters/:cid/portrait/upload", svc.HandleUploadCharacterPortrait)
	r.POST("/api/projects/:id/characters/:cid/sheet", svc.HandleGenerateCharacterSheet)
	r.POST("/api/projects/:id/characters/:cid/sheet/upload", svc.HandleUploadCharacterSheet) // 上传画好的四视图
	r.POST("/api/projects/:id/characters/:cid/registration-photo", svc.HandleGenerateCharacterRegistrationPhoto)
	// Reusable uploaded motion references; deliberately not injected into static H3 references.
	r.GET("/api/projects/:id/characters/:cid/motion-references", svc.HandleListCharacterMotionReferences)
	r.POST("/api/projects/:id/characters/:cid/motion-references", svc.HandleUploadCharacterMotionReference)
	r.POST("/api/projects/:id/characters/:cid/motion-references/:rid/select", svc.HandleSelectCharacterMotionReference)
	r.DELETE("/api/projects/:id/characters/:cid/motion-references/:rid", svc.HandleDeleteCharacterMotionReference)

	// 角色档案（LumxAI 风格结构化角色提示词 + 审核工作流）
	r.POST("/api/projects/:id/characters/:cid/profile/preview", svc.HandlePreviewCharacterProfile)
	r.POST("/api/projects/:id/characters/:cid/profile", svc.HandleGenerateCharacterProfile)                // LLM 生成完整角色档案
	r.POST("/api/projects/:id/characters/:cid/profile/generate-prompt", svc.HandleGenerateReferencePrompt) // 单独生成参考像提示词
	r.POST("/api/projects/:id/characters/:cid/profile/sheet-prompt", svc.HandleGenerateSheetPrompt)        // 生成可编辑的四视图提示词
	r.PUT("/api/projects/:id/characters/:cid/profile/sheet-prompt", svc.HandleSaveSheetPrompt)             // 保存四视图提示词（不触发重审）
	r.PUT("/api/projects/:id/characters/:cid/profile", svc.HandleUpdateCharacterProfile)                   // 手动更新角色档案字段
	r.POST("/api/projects/:id/characters/:cid/profile/approve", svc.HandleApproveCharacterProfile)         // 审核通过
	r.POST("/api/projects/:id/characters/:cid/profile/reject", svc.HandleRejectCharacterProfile)           // 审核驳回
	r.POST("/api/projects/:id/characters/:cid/profile/reset", svc.HandleResetCharacterProfile)             // 重置为草稿
	// 角色语音（预设音色 / 参考语音复刻）
	r.GET("/api/projects/:id/voice-presets", svc.HandleListVoicePresets)
	r.GET("/api/projects/:id/voice-presets/audio", svc.HandleGetVoicePresetAudio)
	r.GET("/api/projects/:id/voice-library/custom", svc.HandleListCustomVoices)
	r.POST("/api/projects/:id/characters/:cid/voice/custom", svc.HandleSelectCharacterCustomVoice)
	r.POST("/api/projects/:id/narrator/voice/custom", svc.HandleSelectNarratorCustomVoice)
	r.POST("/api/projects/:id/characters/:cid/voice/preset", svc.HandleSelectCharacterVoicePreset)
	r.POST("/api/projects/:id/narrator/voice/preset", svc.HandleSelectNarratorVoicePreset)
	r.POST("/api/projects/:id/narrator/voice/upload", svc.HandleUploadNarratorVoice)
	r.POST("/api/projects/:id/characters/:cid/voice/upload", svc.HandleUploadCharacterVoice)
	r.POST("/api/projects/:id/characters/:cid/voice/clone", svc.HandleCloneCharacterVoice)
	r.POST("/api/projects/:id/characters/:cid/voice/clear", svc.HandleClearCharacterVoice)
	// 从 Scene 视频片段分离人声作为参考语音草稿；试听确认后才绑定，不是对白识别
	r.GET("/api/projects/:id/characters/:cid/voice/extractions", svc.HandleListCharacterVoiceExtractions)
	r.POST("/api/projects/:id/characters/:cid/voice/extractions", svc.HandleStartCharacterVoiceExtraction)
	r.POST("/api/projects/:id/characters/:cid/voice/extractions/:eid/confirm", svc.HandleConfirmCharacterVoiceExtraction)
	// 角色造型资产（CharacterLook：独立于角色档案的造型变体）
	r.GET("/api/projects/:id/characters/:cid/looks", svc.HandleListCharacterLooks)                            // 角色的所有造型
	r.POST("/api/projects/:id/characters/:cid/looks", svc.HandleCreateCharacterLook)                          // 创建造型
	r.POST("/api/projects/:id/characters/:cid/looks/expand-preview", svc.HandlePreviewCharacterLookExpansion) // 新建时 AI 扩写预览
	r.GET("/api/projects/:id/characters/:cid/looks/:lid", svc.HandleGetCharacterLook)                         // 获取单个造型
	r.PUT("/api/projects/:id/characters/:cid/looks/:lid", svc.HandleUpdateCharacterLook)                      // 更新造型
	r.DELETE("/api/projects/:id/characters/:cid/looks/:lid", svc.HandleDeleteCharacterLook)                   // 删除造型
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/expand", svc.HandleExpandCharacterLookDescription)   // AI 扩写描述
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/prompt", svc.HandleGenerateCharacterLookPrompt)      // 生成参考图提示词
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/image", svc.HandleGenerateCharacterLookImage)        // 生成参考图
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/image/upload", svc.HandleUploadCharacterLookImage)   // 上传参考图
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/approve", svc.HandleApproveCharacterLook)            // 审核通过
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/reject", svc.HandleRejectCharacterLook)              // 审核驳回
	r.POST("/api/projects/:id/characters/:cid/looks/:lid/publish", svc.HandlePublishCharacterLook)            // 发布造型
	// 角色年龄阶段（同一角色不同年龄的外貌锚点；其下可挂多套服装）
	r.GET("/api/projects/:id/characters/:cid/age-stages", svc.HandleListCharacterAgeStages)
	r.POST("/api/projects/:id/characters/:cid/age-stages", svc.HandleCreateCharacterAgeStage)
	r.POST("/api/projects/:id/characters/:cid/age-stages/expand-appearance", svc.HandleExpandCharacterAgeStageAppearance) // AI 扩写阶段形象描述（不保存）
	r.PUT("/api/projects/:id/characters/:cid/age-stages/:asid", svc.HandleUpdateCharacterAgeStage)
	r.DELETE("/api/projects/:id/characters/:cid/age-stages/:asid", svc.HandleDeleteCharacterAgeStage)
	r.POST("/api/projects/:id/characters/:cid/age-stages/:asid/approve", svc.HandleApproveCharacterAgeStage)
	r.GET("/api/projects/:id/characters/:cid/age-stages/:asid/portrait/prompt", svc.HandlePreviewCharacterAgeStagePortraitPrompt)
	r.PUT("/api/projects/:id/characters/:cid/age-stages/:asid/portrait/prompt", svc.HandleSaveCharacterAgeStagePortraitPrompt)
	r.POST("/api/projects/:id/characters/:cid/age-stages/:asid/portrait", svc.HandleGenerateCharacterAgeStagePortrait)
	r.POST("/api/projects/:id/characters/:cid/age-stages/:asid/portrait/upload", svc.HandleUploadCharacterAgeStagePortrait)
	r.POST("/api/projects/:id/characters/:cid/age-stages/:asid/portrait/restore", svc.HandleRestoreCharacterAgeStagePortrait)
	r.POST("/api/projects/:id/characters/:cid/age-stages/:asid/portrait/history/delete", svc.HandleDeleteCharacterAgeStagePortraitHistory)
	// 角色造型套装（由独立造型资产组合）
	r.GET("/api/projects/:id/characters/:cid/outfits", svc.HandleListCharacterOutfits)
	r.POST("/api/projects/:id/characters/:cid/outfits/design", svc.HandleDesignCharacterOutfit)
	r.POST("/api/projects/:id/characters/:cid/outfits", svc.HandleCreateCharacterOutfit)
	r.PUT("/api/projects/:id/characters/:cid/outfits/:oid", svc.HandleUpdateCharacterOutfit)
	r.DELETE("/api/projects/:id/characters/:cid/outfits/:oid", svc.HandleDeleteCharacterOutfit)
	r.POST("/api/projects/:id/characters/:cid/outfits/:oid/approve", svc.HandleApproveCharacterOutfit)
	r.POST("/api/projects/:id/characters/:cid/outfits/:oid/image", svc.HandleGenerateCharacterOutfitImage)
	r.POST("/api/projects/:id/characters/:cid/outfits/:oid/image/upload", svc.HandleUploadCharacterOutfitImage)
	r.POST("/api/projects/:id/characters/:cid/outfits/:oid/sheet", svc.HandleGenerateCharacterOutfitSheet)
	r.POST("/api/projects/:id/characters/:cid/outfits/:oid/assign-episodes", svc.HandleAssignCharacterOutfitEpisodes) // 按集数范围批量指定（preview=true 只预览）
	// 场景/镜头造型关联
	r.GET("/api/projects/:id/scenes/:sid/looks", svc.HandleGetSceneLooks)    // 获取场景造型关联
	r.PUT("/api/projects/:id/scenes/:sid/looks", svc.HandleAssignSceneLooks) // 设置场景造型关联
	r.GET("/api/projects/:id/scenes/:sid/outfits", svc.HandleGetSceneOutfits)
	r.PUT("/api/projects/:id/scenes/:sid/outfits", svc.HandleAssignSceneOutfits)
	r.GET("/api/projects/:id/shots/:shid/looks", svc.HandleGetShotLooks)    // 获取镜头造型关联
	r.PUT("/api/projects/:id/shots/:shid/looks", svc.HandleAssignShotLooks) // 设置镜头造型关联
	r.GET("/api/projects/:id/shots/:shid/outfits", svc.HandleGetShotOutfits)
	r.PUT("/api/projects/:id/shots/:shid/outfits", svc.HandleAssignShotOutfits)
	// 视觉资产（道具 / 场景，跨分镜一致性参考图）
	r.GET("/api/projects/:id/assets/:kind", svc.HandleListAssets)
	r.POST("/api/projects/:id/assets/:kind/redesign", svc.HandleRedesignAssetDescription)
	r.POST("/api/projects/:id/assets/:kind/design/:step", svc.HandleAssetDesign) // draft/revise/options，只返回草稿不写库
	r.POST("/api/projects/:id/description-polish", svc.HandlePolishDescription)
	r.POST("/api/projects/:id/assets/:kind", svc.HandleCreateAsset)
	r.POST("/api/projects/:id/assets/:kind/images", svc.HandleGenerateAllAssetImages)
	r.PUT("/api/projects/:id/assets/:kind/:aid", svc.HandleUpdateAsset)
	r.PATCH("/api/projects/:id/assets/:kind/:aid/name", svc.HandleRenameAsset)
	r.DELETE("/api/projects/:id/assets/:kind/:aid", svc.HandleDeleteAsset)
	r.POST("/api/projects/:id/assets/:kind/:aid/image", svc.HandleGenerateAssetImage)
	r.POST("/api/projects/:id/assets/:kind/:aid/image/upload", svc.HandleUploadAssetImage)
	r.POST("/api/projects/:id/assets/:kind/:aid/panorama", svc.HandleSplitLocationPanorama)             // ERP 全景图 → 多视角参考图版本（仅场景）
	r.POST("/api/projects/:id/assets/:kind/:aid/panorama/generate", svc.HandleGenerateLocationPanorama) // MiniMax H3-Image 生成全景图并自动拆视角
	r.POST("/api/projects/:id/assets/:kind/:aid/sheet", svc.HandleGeneratePropSheet)
	r.POST("/api/projects/:id/assets/:kind/:aid/topview", svc.HandleGenerateTopviewStructure)
	r.POST("/api/projects/:id/assets/:kind/:aid/sheet/upload", svc.HandleUploadPropSheet) // 上传画好的四视图（仅道具）
	// 场景参考设计：场景图 + 人物 + 道具 → 新的场景画面（结果进 asset_image 未选中变体，仅场景）
	r.GET("/api/projects/:id/assets/:kind/:aid/location-design", svc.HandleLocationDesignOptions)
	r.POST("/api/projects/:id/assets/:kind/:aid/location-design/references", svc.HandleUploadLocationDesignReference)
	r.POST("/api/projects/:id/assets/:kind/:aid/location-design/preview", svc.HandlePreviewLocationDesign)
	r.POST("/api/projects/:id/assets/:kind/:aid/location-design/generate", svc.HandleStartLocationDesign)
	r.GET("/api/input/:taskid/*path", svc.HandleInputFile)

	// 创作技能管理
	r.GET("/api/skills", svc.HandleListSkills)                        // 列出所有技能
	r.GET("/api/skills/stages", svc.HandleListSkillStages)            // 获取所有可用阶段
	r.GET("/api/skills/stats", svc.HandleSkillStats)                  // 技能统计
	r.GET("/api/skills/:id", svc.HandleGetSkill)                      // 获取单个技能
	r.POST("/api/skills", svc.HandleCreateSkill)                      // 创建自定义技能
	r.PUT("/api/skills/:id", svc.HandleUpdateSkill)                   // 更新技能
	r.DELETE("/api/skills/:id", svc.HandleDeleteSkill)                // 删除自定义技能
	r.POST("/api/skills/:id/upgrade", svc.HandleUpgradeSkill)         // 升级系统技能
	r.GET("/api/skills/history/:code", svc.HandleSkillVersionHistory) // 获取版本历史
	r.POST("/api/skills/:id/preview", svc.HandlePreviewSkillPrompt)   // 预览提示词装配

	// 项目级技能配置
	r.GET("/api/projects/:id/skills", svc.HandleGetProjectSkills)            // 获取项目技能配置
	r.POST("/api/projects/:id/skills", svc.HandleSetProjectSkill)            // 设置项目技能
	r.DELETE("/api/projects/:id/skills/:stage", svc.HandleResetProjectSkill) // 重置项目技能
	r.GET("/api/projects/:id/skills/effective", svc.HandleGetEffectiveSkill) // 获取有效技能
	r.GET("/api/projects/:id/skills/audit", svc.HandleGetSkillAuditLogs)     // 获取审计日志

	// 素材库
	r.GET("/api/materials", svc.HandleListMaterials)
	r.POST("/api/materials", svc.HandleUploadMaterial)
	r.POST("/api/materials/sequence-video", svc.HandleComposeSequenceVideo)
	r.DELETE("/api/materials/:id", svc.HandleDeleteMaterial)
	// 用户显式创建的共享素材引用，以及全局+项目引用的有效素材视图
	r.GET("/api/projects/:id/shared-asset-references", svc.HandleListSharedAssetReferences)
	r.POST("/api/projects/:id/shared-asset-references", svc.HandleCreateSharedAssetReference)
	r.PUT("/api/projects/:id/shared-asset-references/:rid", svc.HandleUpdateSharedAssetReference)
	r.DELETE("/api/projects/:id/shared-asset-references/:rid", svc.HandleDeleteSharedAssetReference)
	r.GET("/api/projects/:id/shared-assets/effective", svc.HandleListEffectiveSharedAssets)

	// 小说改编项目（source_type=novel）
	r.POST("/api/projects/novel", svc.HandleCreateNovelProject)                    // 创建小说改编项目
	r.POST("/api/projects/:id/novel/upload", svc.HandleUploadNovel)                // 上传小说文件（TXT/MD）
	r.GET("/api/projects/:id/novel/import-status", svc.HandleGetNovelImportStatus) // 获取导入状态
	r.GET("/api/projects/:id/novel/chapters", svc.HandleListChapters)              // 章节列表
	r.GET("/api/projects/:id/novel/chapters/:cid", svc.HandleGetChapter)           // 章节详情
	r.PUT("/api/projects/:id/novel/chapters/:cid", svc.HandleUpdateChapter)        // 更新章节（标题/顺序）
	r.PUT("/api/projects/:id/novel/chapters/reorder", svc.HandleReorderChapters)   // 批量更新章节顺序
	r.POST("/api/projects/:id/novel/chapters/:cid/split", svc.HandleSplitChapter)  // 拆分章节
	r.POST("/api/projects/:id/novel/chapters/merge", svc.HandleMergeChapters)      // 合并章节
	r.GET("/api/projects/:id/novel/tasks", svc.HandleListChapterTasks)             // 章节任务列表
	r.POST("/api/projects/:id/novel/chapters/analyze", svc.HandleAnalyzeNovelChapters)
	r.POST("/api/projects/:id/novel/chapters/:cid/retry", svc.HandleRetryNovelChapter)
	r.GET("/api/projects/:id/novel/arcs", svc.HandleListNovelArcs)
	r.POST("/api/projects/:id/novel/arcs/generate", svc.HandleGenerateNovelArcs)
	r.PATCH("/api/projects/:id/novel/arcs/:aid/review", svc.HandleReviewNovelArc)
	r.POST("/api/projects/:id/novel/arcs", svc.HandleCreateNovelArc)
	r.PATCH("/api/projects/:id/novel/arcs/:aid", svc.HandleUpdateNovelArc)
	r.DELETE("/api/projects/:id/novel/arcs/:aid", svc.HandleDeleteNovelArc)
	r.POST("/api/projects/:id/novel/arcs/:aid/split", svc.HandleSplitNovelArc)
	r.POST("/api/projects/:id/novel/arcs/merge", svc.HandleMergeNovelArcs)
	r.PUT("/api/projects/:id/novel/arcs/reorder", svc.HandleReorderNovelArcs)
	r.GET("/api/projects/:id/novel/aliases", svc.HandleListNovelAliases)
	r.PUT("/api/projects/:id/novel/aliases/:aid", svc.HandleUpdateNovelAlias)
	r.GET("/api/projects/:id/story-bible", svc.HandleGetStoryBible)
	r.POST("/api/projects/:id/story-bible/generate", svc.HandleGenerateStoryBible)
	r.PUT("/api/projects/:id/story-bible", svc.HandleUpdateStoryBible)
	r.POST("/api/projects/:id/story-bible/approve", svc.HandleApproveStoryBible)
	r.GET("/api/projects/:id/story-bible/changes", svc.HandleListStoryBibleChanges)
	r.POST("/api/projects/:id/analysis-windows/:wid/story-bible-change", svc.HandleProposeStoryBibleChange)
	r.POST("/api/projects/:id/story-bible/changes/:cid/review", svc.HandleReviewStoryBibleChange)

	// Analysis Window（滚动分析窗口）
	r.GET("/api/projects/:id/analysis-windows", svc.HandleListAnalysisWindows)            // 窗口列表
	r.POST("/api/projects/:id/analysis-windows", svc.HandleCreateAnalysisWindow)          // 创建窗口
	r.GET("/api/projects/:id/analysis-windows/suggestion", svc.HandleGetWindowSuggestion) // 窗口建议
	r.GET("/api/projects/:id/analysis-windows/:wid", svc.HandleGetAnalysisWindow)         // 窗口详情
	r.PATCH("/api/projects/:id/analysis-windows/:wid/extend", svc.HandleExtendAnalysisWindow)
	r.POST("/api/projects/:id/analysis-windows/:wid/analyze", svc.HandleAnalyzeAnalysisWindow) // 分析窗口内章节
	r.GET("/api/projects/:id/analysis-windows/:wid/progress", svc.HandleGetWindowProgress)     // 窗口进度
	r.GET("/api/projects/:id/analysis-windows/:wid/context", svc.HandleGetWindowContext)       // 窗口上下文章节
	r.POST("/api/projects/:id/analysis-windows/:wid/approve", svc.HandleApproveAnalysisWindow) // 审核通过窗口
	r.POST("/api/projects/:id/analysis-windows/:wid/production-batch", svc.HandleBindAnalysisWindowBatch)
	r.POST("/api/projects/:id/analysis-windows/:wid/commit", svc.HandleCommitAnalysisWindow) // 提交窗口（锁定）
	r.POST("/api/projects/:id/analysis-windows/:wid/advance", svc.HandleAdvanceToNextWindow) // 推进到下一窗口

	r.GET("/api/projects/:id/novel/jobs", svc.HandleListNovelJobs)
	r.POST("/api/projects/:id/novel/jobs/:jid/retry", svc.HandleRetryNovelJob)
	r.POST("/api/projects/:id/novel/jobs/:jid/cancel", svc.HandleCancelNovelJob)
	r.GET("/api/projects/:id/adaptation-strategy", svc.HandleGetAdaptationStrategy)
	r.PUT("/api/projects/:id/adaptation-strategy", svc.HandleSaveAdaptationStrategy)
	r.GET("/api/projects/:id/adaptations", svc.HandleListAdaptations)
	r.POST("/api/projects/:id/adaptations/reflow", svc.HandlePreviewAdaptationReflow)
	r.POST("/api/projects/:id/adaptations/generate", svc.HandleGenerateAdaptations)
	r.GET("/api/projects/:id/planning-batches", svc.HandleListPlanningBatches)
	r.PATCH("/api/projects/:id/planning-target", svc.HandleUpdatePlanningTarget)
	r.POST("/api/projects/:id/planning-batches", svc.HandleCreatePlanningBatch)
	r.GET("/api/projects/:id/planning-batches/:bid", svc.HandleGetPlanningBatch)
	r.POST("/api/projects/:id/planning-batches/:bid/generate", svc.HandleGeneratePlanningBatch)
	r.POST("/api/projects/:id/planning-batches/:bid/review", svc.HandleReviewPlanningBatch)
	r.GET("/api/projects/:id/planning-batches/:bid/snapshot", svc.HandleGetBatchSnapshot)
	r.POST("/api/projects/:id/planning-batches/:bid/snapshot/generate", svc.HandleGenerateBatchSnapshot)
	r.PUT("/api/projects/:id/planning-batches/:bid/snapshot", svc.HandleSaveBatchSnapshot)
	r.POST("/api/projects/:id/planning-batches/:bid/snapshot/review", svc.HandleReviewBatchSnapshot)
	r.GET("/api/projects/:id/story-clues", svc.HandleListStoryClues)
	r.POST("/api/projects/:id/story-clues/:cid/transition", svc.HandleTransitionStoryClue)
	r.PUT("/api/projects/:id/adaptations/:episode", svc.HandleUpdateAdaptation)
	r.POST("/api/projects/:id/adaptations/:episode/approve", svc.HandleApproveAdaptations)
	r.POST("/api/projects/:id/adaptations/approve", svc.HandleApproveAdaptations)
	r.GET("/api/projects/:id/adaptations/:episode/context", svc.HandleAdaptationContext)
	r.POST("/api/projects/:id/adaptations/:episode/script", svc.HandleGenerateAdaptationScript)
	r.POST("/api/projects/:id/adaptations/:episode/assets/sync", svc.HandleSyncAdaptationAssets)
	r.POST("/api/projects/:id/adaptations/:episode/assets/generate", svc.HandleGenerateAdaptationAssets)
	r.POST("/api/projects/:id/adaptations/scripts", svc.HandleBatchGenerateAdaptationScripts)
	r.POST("/api/projects/:id/adaptations/:episode/review", svc.HandleReviewAdaptation)
	r.POST("/api/projects/:id/adaptations/review", svc.HandleBatchReviewAdaptations)
	r.GET("/api/projects/:id/novel/usage", svc.HandleNovelUsage)
	r.PUT("/api/projects/:id/source-type", svc.HandleChangeProjectSourceType) // 转换项目来源类型

	// Scene 下的导演镜头层（手动结构化数据，不按字符比例切分）
	r.POST("/api/projects/:id/scenes/:sid/shots", svc.HandleCreateShots)
	r.GET("/api/projects/:id/scenes/:sid/shots", svc.HandleGetSceneShots)
	r.GET("/api/projects/:id/scenes/:sid/shots/retime-preview", svc.HandlePreviewShotRetime)
	r.POST("/api/projects/:id/scenes/:sid/shots/retime", svc.HandleApplyShotRetime)
	r.GET("/api/projects/:id/scenes/:sid/shots/materialization-preview", svc.HandlePreviewShotMaterialization)
	r.POST("/api/projects/:id/scenes/:sid/shots/materialize", svc.HandleMaterializeShots)
	r.GET("/api/projects/:id/scenes/:sid/native-regroup-preview", svc.HandlePreviewNativeSceneRegroup)
	r.POST("/api/projects/:id/scenes/:sid/native-regroup", svc.HandleNativeSceneRegroup)
	r.PUT("/api/projects/:id/shots/:shid", svc.HandleUpdateShot)
	r.POST("/api/projects/:id/shots/:shid/director-expand", svc.HandleExpandShotDirectorPrompt)
	r.POST("/api/projects/:id/shots/:shid/skills/state-prompt", svc.HandleShotStatePromptDraft)
	r.GET("/api/projects/:id/shots/:shid/style-recommendations", svc.HandleShotStyleRecommendations)
	r.POST("/api/projects/:id/shots/:shid/style-preset", svc.HandleApplyShotStylePreset)
	r.DELETE("/api/projects/:id/shots/:shid", svc.HandleDeleteShot)

	// 当前分镜视频逐帧审核：提取全部帧并将人工选中的帧持久保存到项目磁盘。
	r.POST("/api/projects/:id/scenes/:sid/frames/extract-all", svc.HandleExtractAllSceneFrames)
	r.POST("/api/projects/:id/scenes/:sid/frames/save", svc.HandleSaveExtractedSceneFrame)

	// 视频分镜连续性：来源视频末尾22帧、人工选帧、续接/首尾桥接配置
	r.POST("/api/projects/:id/scenes/:sid/continuity/frames/extract", svc.HandleExtractFrameCandidates)
	r.GET("/api/projects/:id/scenes/:sid/continuity/frames", svc.HandleGetFrameCandidates)
	r.PUT("/api/projects/:id/scenes/:sid/continuity/frames/select", svc.HandleSelectFrame)
	r.POST("/api/projects/:id/scenes/:sid/continuity/frames/replace", svc.HandleReplaceSelectedFrame)
	r.POST("/api/projects/:id/scenes/:sid/continuity/frames/:fid/convert", svc.HandleConvertFrameCandidate)
	r.GET("/api/projects/:id/scenes/:sid/continuity", svc.HandleGetContinuity)
	r.PUT("/api/projects/:id/scenes/:sid/continuity", svc.HandleConfigureContinuity)

	// 提示词工作台
	r.POST("/api/prompts/build", svc.HandleBuildPrompt)         // 构建提示词
	r.POST("/api/prompts/optimize", svc.HandleOptimizePrompt)   // 优化提示词
	r.POST("/api/prompts/translate", svc.HandleTranslatePrompt) // 翻译提示词
	r.GET("/api/prompts/history", svc.HandleGetPromptHistory)   // 提示词历史
	r.POST("/api/prompts/rollback", svc.HandleRollbackPrompt)   // 回滚提示词

	// 风格预设
	r.GET("/api/presets", svc.HandleListPresets)                                  // 列出预设
	r.GET("/api/presets/categories", svc.HandleGetPresetCategories)               // 获取分类
	r.GET("/api/presets/recommend", svc.HandleGetRecommendations)                 // 获取推荐（查询参数）
	r.GET("/api/presets/:id", svc.HandleGetPreset)                                // 获取单个预设
	r.POST("/api/presets/:id/apply", svc.HandleApplyPreset)                       // 应用预设
	r.POST("/api/presets", svc.HandleCreatePreset)                                // 创建自定义预设
	r.POST("/api/presets/from-screenshots", svc.HandleStylePresetFromScreenshots) // 截图提取风格草稿（不保存）
	r.PUT("/api/presets/:id", svc.HandleUpdatePreset)                             // 更新预设
	r.DELETE("/api/presets/:id", svc.HandleDeletePreset)                          // 删除预设

	// 前端静态资源 (SPA)
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(404, gin.H{"error": "not found"})
			return
		}
		static.Handler().ServeHTTP(c.Writer, c.Request)
	})

	return r
}
