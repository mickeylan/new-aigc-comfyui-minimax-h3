import axios from 'axios'
import { generateWithEpisodeRecovery } from '../utils/episodeGenerationRecovery.js'
import { createScreenTextRequests } from '../utils/screenTextRequests.js'

const http = axios.create({
  baseURL: '/api',
  timeout: 120000
})

const screenTextRequests = createScreenTextRequests({
  fetch: (id, episodeN) => http.get(`/projects/${id}/screen-text-cues`, { params: episodeN ? { episode_n: episodeN } : {} })
})
async function mutateScreenText(id, request) {
  const response = await request()
  screenTextRequests.invalidate(id)
  return response
}

export const api = {
  faceDesignOptions: (id, cid) => http.get(`/projects/${id}/characters/${cid}/face-design`),
  uploadFaceDesignReference: (id, cid, data) => http.post(`/projects/${id}/characters/${cid}/face-design/references`, data),
  previewFaceDesign: (id, cid, data) => http.post(`/projects/${id}/characters/${cid}/face-design/preview`, data),
  generateFaceDesign: (id, cid, data) => http.post(`/projects/${id}/characters/${cid}/face-design/generate`, data),
  locationDesignOptions: (id, aid) => http.get(`/projects/${id}/assets/location/${aid}/location-design`),
  uploadLocationDesignReference: (id, aid, data) => http.post(`/projects/${id}/assets/location/${aid}/location-design/references`, data),
  previewLocationDesign: (id, aid, data) => http.post(`/projects/${id}/assets/location/${aid}/location-design/preview`, data),
  generateLocationDesign: (id, aid, data) => http.post(`/projects/${id}/assets/location/${aid}/location-design/generate`, data),
  listShotPrevisFrames: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/previsualization/frames`),
  bindShotPrevisFrame: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/previsualization/frames`, data),
  previewShotPrevisFramePrompt: (id, sid, fid) => http.post(`/projects/${id}/scenes/${sid}/previsualization/frames/${fid}/prompt/preview`),
  applyShotPrevisFramePrompt: (id, sid, fid, data) => http.post(`/projects/${id}/scenes/${sid}/previsualization/frames/${fid}/prompt/apply`, data),
  planScenePrevisualization: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/previsualization/plan`, data),
  getScenePrevisualization: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/previsualization`),
  saveScenePrevisualization: (id, sid, data) => http.put(`/projects/${id}/scenes/${sid}/previsualization`, data),
  scenePreparationStages: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/preparation-stages`),
  editingDraft: (id, episode) => http.get(`/projects/${id}/episodes/${episode}/editing-draft`),
  saveEditingDraft: (id, episode, revision, edit_sequence, visual_tracks = []) => http.put(`/projects/${id}/episodes/${episode}/editing-draft`, {revision, edit_sequence, visual_tracks}),
  sceneMediaInfo: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/media-info`),
  createSceneProxy: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/proxy`, null, { timeout: 1800000 }),
  preflightAudioMerge: (id, data) => http.post(`/projects/${id}/audio-merge/preflight`, data, { timeout: 300000 }),
  instances: () => http.get('/instances'),
  registerInstance: (host, port) => http.post('/instances', { host, port }),
  deleteInstance: (id) => http.delete(`/instances/${id}`),
  startInstance: (id) => http.post(`/instances/${id}/start`),
  stopInstance: (id) => http.post(`/instances/${id}/stop`),
  restartInstance: (id) => http.post(`/instances/${id}/restart`),
  startAll: () => http.post('/instances/start-all'),
  stopAll: () => http.post('/instances/stop-all'),
  restartAll: () => http.post('/instances/restart-all'),
  gpus: () => http.get('/gpus'),
  templates: () => http.get('/templates'),
  modelCatalog: () => http.get('/model-catalog'),
  modelCapabilities: () => http.get('/model-capabilities'),
  qwenImagePromptPrograms: () => http.get('/qwen-image-2.1/prompt-programs'),
  generateQwenImagePrompt: (code, data) => http.post(`/qwen-image-2.1/prompt-programs/${code}/generate`, data, { timeout: 300000 }),
  playgroundRuns: (params = {}) => http.get('/playground/runs', { params }),
  playgroundRun: (id) => http.get(`/playground/runs/${id}`),
  createPlaygroundRun: (data) => http.post('/playground/runs', data),
  starPlaygroundRun: (id, starred) => http.patch(`/playground/runs/${id}/star`, { starred }),
  promotePlaygroundRun: (id, resultIndex = 0) => http.post(`/playground/runs/${id}/promote`, { result_index: resultIndex }),
  tasks: (params) => http.get('/tasks', { params }),
  clearTasks: () => http.delete('/tasks'),
  task: (id) => http.get(`/tasks/${id}`),
  createTask: (data) => http.post('/tasks', data),
  cancelTask: (id) => http.post(`/tasks/${id}/cancel`),
  taskDiagnostics: (id) => http.get(`/tasks/${id}/diagnostics`),
  reconcileTask: (id) => http.post(`/tasks/${id}/reconcile`),
  requeueTask: (id) => http.post(`/tasks/${id}/requeue`),
  cancelAllTasks: () => http.post('/tasks/cancel-all'),
  rerunTask: (id) => http.post(`/tasks/${id}/rerun`),
  upload: (file, type, taskId) => {
    const fd = new FormData()
    fd.append('file', file)
    fd.append('type', type)
    fd.append('task_id', taskId)
    return http.post('/upload', fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 300000
    })
  },
  outputUrl: (gpu, path, instanceId = null) => instanceId ? `/api/instances/${instanceId}/output/${path}` : `/api/output/${gpu}/${path}`,
  mediaInfo: (gpu, path) => http.get(`/media/${gpu}/${path}`),
  task: (taskId) => http.get(`/tasks/${taskId}`),

  // 平台设置（火山引擎）
  settings: () => http.get('/settings'),
  saveSettings: (data) => http.put('/settings', data),
  testText: () => http.post('/settings/test-text'),
  testImage: () => http.post('/settings/test-image'),
  testTTS: () => http.post('/settings/test-tts'),

  // 漫剧项目
  projects: () => http.get('/projects'),
  createProject: (data) => http.post('/projects', data),
  project: (id) => http.get(`/projects/${id}`),
  projectEpisodes: (id) => http.get(`/projects/${id}/episodes`),
  createProjectEpisode: (id, data) => http.post(`/projects/${id}/episodes`, data),
  updateProjectEpisode: (id, number, data) => http.patch(`/projects/${id}/episodes/${number}`, data),
  deleteProjectEpisode: (id, number) => http.delete(`/projects/${id}/episodes/${number}`),
  syncEpisodeStoryDialogues: (id, number) => http.post(`/projects/${id}/episodes/${number}/story-dialogues/sync`),
  episodeScreenplay: (id, number) => http.get(`/projects/${id}/episodes/${number}/screenplay`),
  previewScreenplayImport: (id, number, file, format = '') => {
    const fd = new FormData()
    fd.append('file', file)
    if (format) fd.append('format', format)
    return http.post(`/projects/${id}/episodes/${number}/screenplay/preview`, fd, { headers: { 'Content-Type': 'multipart/form-data' } })
  },
  adaptScreenplayImport: (id, number, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/episodes/${number}/screenplay/adapt`, fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 600000 })
  },
  applyScreenplayImport: (id, number, preview) => http.post(`/projects/${id}/episodes/${number}/screenplay/apply`, preview),
  screenplayExportUrl: (id, number, format) => `/api/projects/${id}/episodes/${number}/screenplay/export/${format}`,
  episodeContinuity: (id, number) => http.get(`/projects/${id}/episodes/${number}/continuity`),
  episodeContinuityChain: (id, number) => http.get(`/projects/${id}/episodes/${number}/continuity/chain`),
  regenerateEpisodeContinuity: (id, number) => http.post(`/projects/${id}/episodes/${number}/continuity/regenerate`, {}, { timeout: 300000 }),
  reassignSceneEpisode: (id, sid, episodeN) => http.post(`/projects/${id}/scenes/${sid}/reassign-episode`, { episode_n: episodeN }),
  sceneDirectorDraft: (id, sid, data = {}) => http.post(`/projects/${id}/scenes/${sid}/shots/director-draft`, data, { timeout: 600000 }),
  createShotSplitBatch: (id, number) => http.post(`/projects/${id}/episodes/${number}/shot-split`),
  listShotSplitBatches: (id, number) => http.get(`/projects/${id}/episodes/${number}/shot-split`),
  getShotSplitBatch: (id, number, bid) => http.get(`/projects/${id}/episodes/${number}/shot-split/${bid}`),
  controlShotSplitBatch: (id, number, bid, action) => http.post(`/projects/${id}/episodes/${number}/shot-split/${bid}/${action}`),
  combatReferenceSearch: (id, scope, query) => http.get(`/projects/${id}/combat-references/search`, { params: { scope, query } }),
  combatReference: (id, scope, rid) => http.get(`/projects/${id}/combat-references/${scope}/${rid}`),
  combatShowcaseUrl: (id, scope, rid) => `/api/projects/${id}/combat-references/${scope}/${rid}/showcase`,
  visualBeatDraft: (id, sid, data = {}) => http.post(`/projects/${id}/scenes/${sid}/skills/visual-beats`, data, { timeout: 300000 }),
  faithfulPolishDraft: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/skills/faithful-polish`, data, { timeout: 300000 }),
  assetContinuityReviewDraft: (id, sid, data = {}) => http.post(`/projects/${id}/scenes/${sid}/skills/asset-continuity-review`, data, { timeout: 300000 }),
  coverageReviewDraft: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/skills/coverage-review`, {}, { timeout: 300000 }),
  creativeIntent: (id, data) => http.post(`/projects/${id}/skills/creative-intent`, data, { timeout: 300000 }),
  promptPolicyOverrides: (id, policyKey = '') => http.get(`/projects/${id}/prompt-policy-overrides`, { params: policyKey ? { policy_key: policyKey } : {} }),
  effectivePromptPolicy: (id, params) => http.get(`/projects/${id}/prompt-policy-effective`, { params }),
  createPromptPolicyOverride: (id, data) => http.post(`/projects/${id}/prompt-policy-overrides`, data),
  updatePromptPolicyOverride: (id, overrideId, content) => http.put(`/projects/${id}/prompt-policy-overrides/${overrideId}`, { content }),
  deletePromptPolicyOverride: (id, overrideId) => http.delete(`/projects/${id}/prompt-policy-overrides/${overrideId}`),
  reconcileAssetsPreview: (id, data) => http.post(`/projects/${id}/assets/reconciliation/preview`, data),
  applyAssetReconciliation: (id, decisions) => http.post(`/projects/${id}/assets/reconciliation/apply`, { decisions }),
  assetVariants: (id, entityType, entityId) => http.get(`/projects/${id}/asset-variants`, { params: { entity_type: entityType, entity_id: entityId } }),
  selectAssetVariant: (id, variantId) => http.post(`/projects/${id}/asset-variants/${variantId}/select`),
  favoriteAssetVariant: (id, variantId, favorite) => http.patch(`/projects/${id}/asset-variants/${variantId}/favorite`, { favorite }),
  deleteAssetVariant: (id, variantId) => http.delete(`/projects/${id}/asset-variants/${variantId}`),
  generatedMedia: (id, params = {}) => http.get(`/projects/${id}/generated-media`, { params }),
  selectGeneratedMedia: (id, family, mediaId) => http.post(`/projects/${id}/generated-media/${family}/${mediaId}/select`),
  favoriteGeneratedMedia: (id, family, mediaId, favorite) => http.patch(`/projects/${id}/generated-media/${family}/${mediaId}/favorite`, { favorite }),
  deleteGeneratedMedia: (id, family, mediaId) => http.delete(`/projects/${id}/generated-media/${family}/${mediaId}`),
  bulkDeleteGeneratedMedia: (id, items) => http.post(`/projects/${id}/generated-media/bulk-delete`, { items }),
  updateProject: (id, data) => http.put(`/projects/${id}`, data),
  getProjectCombatLoras: id => http.get(`/projects/${id}/combat-loras`),
  getSceneCombatLoras: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/combat-loras`),
  updateProjectCombatLoras: (id, data) => http.patch(`/projects/${id}/combat-loras`, data),
  updateSceneCombatLoras: (id, sid, data) => http.patch(`/projects/${id}/scenes/${sid}/combat-loras`, data),
  deleteProject: (id) => http.delete(`/projects/${id}`),
  generateScript: (id, episodeN) => generateWithEpisodeRecovery({
    episode: episodeN, confirm: message => window.confirm(message),
    reflow: data => http.post(`/projects/${id}/adaptations/reflow`, data),
    generate: () => http.post(`/projects/${id}/script?episode_n=${encodeURIComponent(episodeN)}`, { episode_n: Number(episodeN) }, { timeout: 300000 })
  }),
  renderScriptFromText: (id, episodeN, script) => http.post(`/projects/${id}/script/render`, { episode_n: episodeN, script }, { timeout: 300000 }),
  expandScript: (id, episodeN, script) => http.post(`/projects/${id}/script/expand`, { episode_n: episodeN, script }, { timeout: 300000 }),
  createScriptRevision: (id, episodeN, reason = 'manual') => http.post(`/projects/${id}/script-revisions`, { episode_n: episodeN, reason }),
  scriptRevisions: (id, episodeN) => http.get(`/projects/${id}/script-revisions`, { params: { episode_n: episodeN } }),
  scriptRevision: (id, revisionId) => http.get(`/projects/${id}/script-revisions/${revisionId}`),
  restoreScriptRevision: (id, revisionId) => http.post(`/projects/${id}/script-revisions/${revisionId}/restore`),
  resetProjectGeneration: (id) => http.post(`/projects/${id}/generation/reset`),
  syncProjectProductionEntities: (id) => http.post(`/projects/${id}/production-entities/sync`),
  generatePlan: (id) => http.post(`/projects/${id}/plan`, null, { timeout: 300000 }),
  updatePlanEpisodes: (id, episodes) => http.put(`/projects/${id}/plan/episodes`, { episodes }),
  generateProject: (id, episodeN = 1, autoOnly = false) => {
    const query = new URLSearchParams({ episode_n: String(episodeN || 1) })
    if (autoOnly) query.set('auto', '1')
    return http.post(`/projects/${id}/generate?${query}`)
  },
  generateAllImages: (id, episodeN) => http.post(`/projects/${id}/images${episodeN ? `?episode_n=${episodeN}` : ''}`),
  generateAllVideos: (id, episodeN) => http.post(`/projects/${id}/videos${episodeN ? `?episode_n=${episodeN}` : ''}`),
  updateScene: (id, sid, data) => http.patch(`/projects/${id}/scenes/${sid}`, data),
  previewSceneMerge: (id, sceneIds) => http.post(`/projects/${id}/scenes/merge/preview`, { scene_ids: sceneIds }),
  applySceneMerge: (id, sceneIds, sourceHash) => http.post(`/projects/${id}/scenes/merge/apply`, { scene_ids: sceneIds, source_hash: sourceHash }),
  storyboardSheetAnchors: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/storyboard-sheet/anchors`, null, { timeout: 300000 }),
  generateStoryboardSheet: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/storyboard-sheet`, data),
  listStoryboardSheets: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/storyboard-sheets`),
  startSceneOrbit: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/orbit`),
  listSceneOrbits: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/orbits`),
  adoptSceneOrbitFrame: (id, sid, oid, frameIndex) => http.post(`/projects/${id}/scenes/${sid}/orbits/${oid}/adopt`, { frame_index: frameIndex }),
  sceneSupplementDraft: (id, sid, brief) => http.post(`/projects/${id}/scenes/${sid}/supplement/draft`, { brief }, { timeout: 300000 }),
  applySceneSupplement: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/supplement/apply`, data),
  updateSceneStoryboardVideoRole: (id, sid, data) => http.patch(`/projects/${id}/scenes/${sid}/storyboard-video-role`, data),
  expandSceneContent: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/content/expand`, data, { timeout: 300000 }),
  previewSceneStory: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/story/preview`, data, { timeout: 300000 }),
  applySceneStory: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/story/apply`, data),
  analyzeSceneDialogue: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/dialogue/analyze`, null, { timeout: 300000 }),
  applySceneDialogue: (id, sid, analysis) => http.post(`/projects/${id}/scenes/${sid}/dialogue/apply`, analysis),
  analyzeSceneBlocking: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/blocking/analyze`, null, { timeout: 300000 }),
  inheritSceneBlocking: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/blocking/inherit`),
  saveSceneBlocking: (id, sid, blocking) => http.put(`/projects/${id}/scenes/${sid}/blocking`, blocking),
  draftTopviewDispatch: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/topview/dispatch`, null, { timeout: 300000 }),
  applyTopviewDispatch: (id, sid, dispatch) => http.put(`/projects/${id}/scenes/${sid}/topview/dispatch`, dispatch),
  getSceneEndState: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/end-state`),
  saveSceneEndState: (id, sid, state) => http.put(`/projects/${id}/scenes/${sid}/end-state`, state),
  extractSceneEndState: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/end-state/extract`, null, { timeout: 300000 }),
  sceneGenerationSnapshots: (id, sid, kind = '') => http.get(`/projects/${id}/scenes/${sid}/generation-snapshots`, { params: kind ? { kind } : {} }),
  previewSceneBlockingPrompt: (id, sid, kind, draft = null) => http.post(`/projects/${id}/scenes/${sid}/blocking/prompts/${kind}/preview`, draft, { timeout: 300000 }),
  applySceneBlockingPrompt: (id, sid, kind, data) => http.post(`/projects/${id}/scenes/${sid}/blocking/prompts/${kind}/apply`, data),
  updateSceneLocks: (id, sid, data) => http.patch(`/projects/${id}/scenes/${sid}/locks`, data),
  redesignScenePrompt: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/prompt/redesign`, typeof data === 'string' ? { brief: data } : data, { timeout: 300000 }),
  generateSceneImage: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/image`),
  sceneCandidates: (id, sid, mediaType = '') => http.get(`/projects/${id}/scenes/${sid}/candidates`, { params: mediaType ? { media_type: mediaType } : {} }),
  reviewCandidate: (id, cid, status, reason = '') => http.patch(`/projects/${id}/candidates/${cid}/review`, { status, reason }),
  selectCandidate: (id, cid) => http.post(`/projects/${id}/candidates/${cid}/select`),
  branchCandidate: (id, cid) => http.post(`/projects/${id}/candidates/${cid}/branch`),
  retryCandidate: (id, cid) => http.post(`/projects/${id}/candidates/${cid}/retry`),
  deleteCandidate: (id, cid) => http.delete(`/projects/${id}/candidates/${cid}`),
  uploadSceneImage: (id, sid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/scenes/${sid}/image/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' }, timeout: 60000
    })
  },
  uploadSceneVideo: (id, sid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/scenes/${sid}/video/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' }, timeout: 300000
    })
  },
  replaceSceneVideoFromMaterial: (id, sid, materialId) => http.post(`/projects/${id}/scenes/${sid}/video/material`, { material_id: materialId }),
  generateSceneVideo: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/video`),
  sceneVideoPrompt: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/video/prompt`),
  regenerateSceneVideoPrompt: (id, sid, payload = {}) => http.post(`/projects/${id}/scenes/${sid}/video/prompt/regenerate`, payload, { timeout: 300000 }),
  translateSceneVideoPrompt: (id, sid, payload) => http.post(`/projects/${id}/scenes/${sid}/video/prompt/translate`, payload, { timeout: 300000 }),
  updateSceneVideoPromptMaster: (id, sid, payload) => http.put(`/projects/${id}/scenes/${sid}/video/prompt/master`, payload),
  confirmSceneVideoPrompt: (id, sid, payload) => http.post(`/projects/${id}/scenes/${sid}/video/prompt/confirm`, payload),
  updateSceneVideoPrompt: (id, sid, payload) => http.put(`/projects/${id}/scenes/${sid}/video/prompt`, payload),
  uploadSceneVideoFrame: (id, sid, kind, file) => { const form = new FormData(); form.append('file', file); return http.post(`/projects/${id}/scenes/${sid}/video/frame-upload?kind=${kind}`, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120000 }) },
  cancelSceneVideo: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/video/cancel`),
  mergeScenes: (id, payload) => http.post(`/projects/${id}/merge`, payload),
  mergeAudioScenes: (id, payload) => http.post(`/projects/${id}/audio-merge`, payload),
  mergeAllScenes: (id, payload = {}) => http.post(`/projects/${id}/merge-all`, payload),
  merges: (id) => http.get(`/projects/${id}/merges`),
  retryMerge: (id, mergeId) => http.post(`/projects/${id}/merges/${mergeId}/retry`),
  deleteMerge: (id, mergeId) => http.delete(`/projects/${id}/merges/${mergeId}`),
  audioLayers: (id, episodeN) => http.get(`/projects/${id}/audio-layers`, { params: episodeN ? { episode_n: episodeN } : {} }),
  audioLayersPreflight: (id, episodeN) => http.get(`/projects/${id}/audio-layers/preflight`, { params: { episode_n: episodeN } }),
  createAudioLayer: (id, data) => http.post(`/projects/${id}/audio-layers`, data),
  updateAudioLayer: (id, aid, data) => http.put(`/projects/${id}/audio-layers/${aid}`, data),
  deleteAudioLayer: (id, aid) => http.delete(`/projects/${id}/audio-layers/${aid}`),
  musicCues: (id, episodeN) => http.get(`/projects/${id}/music-cue-sheets`, { params: { episode_n: episodeN } }),
  musicLibrary: (id) => http.get(`/projects/${id}/music-library`),
  draftMusicLibrary: (id, requirements) => http.post(`/projects/${id}/music-library/draft`, { requirements }, { timeout: 300000 }),
  placeMusicLibraryTrack: (id, cid, data) => http.post(`/projects/${id}/music-library/${cid}/place`, data),
  draftMusicCues: (id, episodeN, requirements) => http.post(`/projects/${id}/music-cue-sheets/draft`, { episode_n: episodeN, requirements }, { timeout: 300000 }),
  createMusicCue: (id, data) => http.post(`/projects/${id}/music-cue-sheets`, data),
  updateMusicCue: (id, cid, data) => http.put(`/projects/${id}/music-cue-sheets/${cid}`, data),
  rewriteMusicCue: (id, cid, requirements, captionJSON) => http.post(`/projects/${id}/music-cue-sheets/${cid}/rewrite`, { requirements, caption_json: captionJSON }, { timeout: 300000 }),
  reviewMusicCue: (id, cid, action, reason = '') => http.post(`/projects/${id}/music-cue-sheets/${cid}/review`, { action, reason }),
  deleteMusicCue: (id, cid) => http.delete(`/projects/${id}/music-cue-sheets/${cid}`),
  generateMusicCandidate: (id, cid, seed = -1) => http.post(`/projects/${id}/music-cue-sheets/${cid}/generate`, { seed }),
  musicCandidates: (id, cid) => http.get(`/projects/${id}/music-cue-sheets/${cid}/candidates`),
  reviewMusicCandidate: (id, cid, mid, data) => http.post(`/projects/${id}/music-cue-sheets/${cid}/candidates/${mid}/review`, data),
  selectMusicCandidate: (id, cid, mid, data) => http.post(`/projects/${id}/music-cue-sheets/${cid}/candidates/${mid}/select`, data),
  unselectMusicCandidate: (id, cid, mid) => http.post(`/projects/${id}/music-cue-sheets/${cid}/candidates/${mid}/unselect`),
  batchApproveMusicCues: (id, episodeN, reviewReason = '') => http.post(`/projects/${id}/music-cue-sheets/batch-approve`, { episode_n: episodeN, review_reason: reviewReason }),
  deleteMusicCandidate: (id, cid, mid) => http.delete(`/projects/${id}/music-cue-sheets/${cid}/candidates/${mid}`),
  screenTextCues: (id, episodeN) => screenTextRequests.list(id, episodeN),
  screenTextPreflight: (id, episodeN, width = 1920, height = 1080) => http.get(`/projects/${id}/screen-text-cues/preflight`, { params: { episode_n: episodeN, width, height } }),
  createScreenTextCue: (id, data) => mutateScreenText(id, () => http.post(`/projects/${id}/screen-text-cues`, data)),
  updateScreenTextCue: (id, cid, data) => mutateScreenText(id, () => http.put(`/projects/${id}/screen-text-cues/${cid}`, data)),
  deleteScreenTextCue: (id, cid) => mutateScreenText(id, () => http.delete(`/projects/${id}/screen-text-cues/${cid}`)),
  approvedFonts: () => http.get('/fonts'),
  // 角色资产
  characters: (id) => http.get(`/projects/${id}/characters`),
  characterHistory: (id, characterId) => http.get(`/projects/${id}/characters/history`, { params: characterId ? { character_id: characterId } : {} }),
  createCharacter: (id, data) => http.post(`/projects/${id}/characters`, data),
  updateCharacter: (id, cid, data) => http.put(`/projects/${id}/characters/${cid}`, data),
  renameCharacter: (id, cid, name) => http.patch(`/projects/${id}/characters/${cid}/name`, { name }),
  // 3D 白模体型档案（身高/体型/年龄段/比例），不使标准像或四视图失效
  updateCharacterBodyProfile: (id, cid, data) => http.put(`/projects/${id}/characters/${cid}/body-profile`, data),
  updateProjectBodyProportion: (id, bodyProportion) => http.put(`/projects/${id}/body-proportion`, { body_proportion: bodyProportion }),
  deleteCharacter: (id, cid) => http.delete(`/projects/${id}/characters/${cid}`),
  generateCharacterPortrait: (id, cid) => http.post(`/projects/${id}/characters/${cid}/portrait`),
  recoverCharacterPortrait: (id, cid) => http.post(`/projects/${id}/characters/${cid}/portrait/recover`),
  resetCharacterPortrait: (id, cid) => http.post(`/projects/${id}/characters/${cid}/portrait/reset`),
  generateCharacterSheet: (id, cid, fromPortrait = false) => http.post(`/projects/${id}/characters/${cid}/sheet${fromPortrait ? '?source=portrait' : ''}`),
  generateCharacterRegistrationPhoto: (id, cid) => http.post(`/projects/${id}/characters/${cid}/registration-photo`),
  uploadCharacterPortrait: (id, cid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/characters/${cid}/portrait/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000
    })
  },
  uploadCharacterSheet: (id, cid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/characters/${cid}/sheet/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000
    })
  },
  generateAllPortraits: (id) => http.post(`/projects/${id}/characters/portraits`),

  // 角色档案（LumxAI 风格结构化角色提示词 + 审核工作流）
  previewCharacterProfile: (id, cid, data) => http.post(`/projects/${id}/characters/${cid}/profile/preview`, data, { timeout: 300000 }),
  generateCharacterProfile: (id, cid) => http.post(`/projects/${id}/characters/${cid}/profile`, null, { timeout: 300000 }),
  generateReferencePrompt: (id, cid) => http.post(`/projects/${id}/characters/${cid}/profile/generate-prompt`, null, { timeout: 300000 }),
  generateSheetPrompt: (id, cid) => http.post(`/projects/${id}/characters/${cid}/profile/sheet-prompt`, null, { timeout: 300000 }),
  saveSheetPrompt: (id, cid, sheetPrompt) => http.put(`/projects/${id}/characters/${cid}/profile/sheet-prompt`, { sheet_prompt: sheetPrompt }),
  updateCharacterProfile: (id, cid, data) => http.put(`/projects/${id}/characters/${cid}/profile`, data),
  approveCharacterProfile: (id, cid, note) => http.post(`/projects/${id}/characters/${cid}/profile/approve`, { note }),
  rejectCharacterProfile: (id, cid, reason) => http.post(`/projects/${id}/characters/${cid}/profile/reject`, { reason }),
  resetCharacterProfile: (id, cid) => http.post(`/projects/${id}/characters/${cid}/profile/reset`),

  // 角色语音（预设音色 / 参考语音复刻）
  voicePresets: id => http.get(`/projects/${id}/voice-presets`),
  voicePresetAudioUrl: (id, file) => `/api/projects/${id}/voice-presets/audio?file=${encodeURIComponent(file)}`,
  customVoiceLibrary: id => http.get(`/projects/${id}/voice-library/custom`),
  selectCharacterCustomVoice: (id, cid, file) => http.post(`/projects/${id}/characters/${cid}/voice/custom`, { file }),
  selectNarratorCustomVoice: (id, file) => http.post(`/projects/${id}/narrator/voice/custom`, { file }),
  selectCharacterVoicePreset: (id, cid, file) => http.post(`/projects/${id}/characters/${cid}/voice/preset`, { file }),
  selectNarratorVoicePreset: (id, file) => http.post(`/projects/${id}/narrator/voice/preset`, { file }),
  uploadNarratorVoice: (id, file) => { const fd = new FormData(); fd.append('file', file); return http.post(`/projects/${id}/narrator/voice/upload`, fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120000 }) },
  uploadCharacterVoice: (id, cid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/characters/${cid}/voice/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000
    })
  },
  cloneCharacterVoice: (id, cid) => http.post(`/projects/${id}/characters/${cid}/voice/clone`, null, { timeout: 120000 }),
  clearCharacterVoice: (id, cid) => http.post(`/projects/${id}/characters/${cid}/voice/clear`),
  characterVoiceExtractions: (id, cid) => http.get(`/projects/${id}/characters/${cid}/voice/extractions`),
  startCharacterVoiceExtraction: (id, cid, data) => http.post(`/projects/${id}/characters/${cid}/voice/extractions`, data, { timeout: 180000 }),
  confirmCharacterVoiceExtraction: (id, cid, eid) => http.post(`/projects/${id}/characters/${cid}/voice/extractions/${eid}/confirm`),
  sceneReferences: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/references`),
  updateSceneReferences: (id, sid, references) => http.put(`/projects/${id}/scenes/${sid}/references`, { references }),
  sceneSubtitleCheck: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/subtitle-check`),
  runSceneSubtitleCheck: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/subtitle-check`, null, { timeout: 240000 }),
  decideSceneSubtitleCheck: (id, sid, decision) => http.put(`/projects/${id}/scenes/${sid}/subtitle-check/decision`, { decision }),
  sceneReferenceFaceCover: (id, sid, key) => http.get(`/projects/${id}/scenes/${sid}/references/face-cover`, { params: { key } }),
  saveSceneReferenceFaceCover: (id, sid, data) => http.put(`/projects/${id}/scenes/${sid}/references/face-cover`, data),
  restoreSceneReferenceFaceCover: (id, sid, key) => http.delete(`/projects/${id}/scenes/${sid}/references/face-cover`, { params: { key } }),
  sceneOutfits: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/outfits`),
  updateSceneOutfits: (id, sid, outfits) => http.put(`/projects/${id}/scenes/${sid}/outfits`, { outfits }),
  characterLooks: (id, cid) => http.get(`/projects/${id}/characters/${cid}/looks`),
  characterOutfits: (id, cid) => http.get(`/projects/${id}/characters/${cid}/outfits`),
  characterMotionReferences: (id, cid) => http.get(`/projects/${id}/characters/${cid}/motion-references`),
  uploadCharacterMotionReference: (id, cid, file, audio, name) => { const fd = new FormData(); fd.append('video', file); if (audio) fd.append('audio', audio); if (name) fd.append('name', name); return http.post(`/projects/${id}/characters/${cid}/motion-references`, fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 300000 }) },
  selectCharacterMotionReference: (id, cid, rid) => http.post(`/projects/${id}/characters/${cid}/motion-references/${rid}/select`),
  deleteCharacterMotionReference: (id, cid, rid) => http.delete(`/projects/${id}/characters/${cid}/motion-references/${rid}`),
  shotLooks: (id, shotId) => http.get(`/projects/${id}/shots/${shotId}/looks`),
  updateShotLooks: (id, shotId, looks) => http.put(`/projects/${id}/shots/${shotId}/looks`, { looks }),
  shotOutfits: (id, shotId) => http.get(`/projects/${id}/shots/${shotId}/outfits`),
  updateShotOutfits: (id, shotId, outfits) => http.put(`/projects/${id}/shots/${shotId}/outfits`, { outfits }),
  // 视觉资产（kind: prop=道具 / location=场景）
  assets: (id, kind) => http.get(`/projects/${id}/assets/${kind}`),
  redesignAssetDescription: (id, kind, data) => http.post(`/projects/${id}/assets/${kind}/redesign`, data, { timeout: 300000 }),
  assetDesign: (id, kind, step, data) => http.post(`/projects/${id}/assets/${kind}/design/${step}`, data, { timeout: 300000 }),
  polishDescription: (id, data) => http.post(`/projects/${id}/description-polish`, data, { timeout: 300000 }),
  createAsset: (id, kind, data) => http.post(`/projects/${id}/assets/${kind}`, data),
  updateAsset: (id, kind, aid, data) => http.put(`/projects/${id}/assets/${kind}/${aid}`, data),
  renameAsset: (id, kind, aid, name) => http.patch(`/projects/${id}/assets/${kind}/${aid}/name`, { name }),
  deleteAsset: (id, kind, aid) => http.delete(`/projects/${id}/assets/${kind}/${aid}`),
  generateAssetImage: (id, kind, aid) => http.post(`/projects/${id}/assets/${kind}/${aid}/image`),
  generatePropSheet: (id, aid) => http.post(`/projects/${id}/assets/prop/${aid}/sheet`),
  generateTopviewStructure: (id, aid, force = false) => http.post(`/projects/${id}/assets/location/${aid}/topview`, { force }),
  uploadPropSheet: (id, aid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/assets/prop/${aid}/sheet/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000
    })
  },
  uploadAssetImage: (id, kind, aid, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/assets/${kind}/${aid}/image/upload`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000
    })
  },
  generateLocationPanorama: (id, aid) => http.post(`/projects/${id}/assets/location/${aid}/panorama/generate`),
  splitLocationPanorama: (id, aid, file, viewCount = 6) => {
    const fd = new FormData()
    fd.append('view_count', String(viewCount))
    fd.append('file', file)
    return http.post(`/projects/${id}/assets/location/${aid}/panorama`, fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 180000
    })
  },
  generateAllAssetImages: (id, kind) => http.post(`/projects/${id}/assets/${kind}/images`),
  // 对白配音与字幕
  sceneDialogues: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/dialogues`),
  generateSceneDub: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/dub`),
  generateProjectDub: (id) => http.post(`/projects/${id}/dub`),
  generateEpisodeDub: (id, ep, staleOnly = true) => http.post(`/projects/${id}/episodes/${ep}/dub`, null, { params: { stale_only: staleOnly } }),
  episodeDubPreview: (id, ep) => http.get(`/projects/${id}/episodes/${ep}/dub/preview`),
  episodeDubBatches: (id, ep) => http.get(`/projects/${id}/episodes/${ep}/dub/batches`),
  retryEpisodeDubBatch: (id, ep, batchId) => http.post(`/projects/${id}/episodes/${ep}/dub/batches/${batchId}/retry`),
  exportEpisodeDialogue: (id, ep) => http.post(`/projects/${id}/episodes/${ep}/dub/export`),
  exportEpisodeDialogueStems: (id, ep) => http.post(`/projects/${id}/episodes/${ep}/dub/stems/export`),
  episodeVoiceStudio: (id, ep) => http.get(`/projects/${id}/episodes/${ep}/voice-studio`),
  previewEpisodeSRT: (id, ep, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/episodes/${ep}/dub/srt/preview`, fd, { headers: { 'Content-Type': 'multipart/form-data' } })
  },
  applyEpisodeSRT: (id, ep, previewToken) => http.post(`/projects/${id}/episodes/${ep}/dub/srt/apply`, { preview_token: previewToken }),
  applyDialoguePreview: (id, did) => http.post(`/projects/${id}/dialogues/${did}/preview/apply`),
  revertDialogueAudio: (id, did) => http.post(`/projects/${id}/dialogues/${did}/audio/revert`),
  dialogueAudioCandidates: (id, did) => http.get(`/projects/${id}/dialogues/${did}/audio-candidates`),
  reviewDialogueAudioCandidate: (id, did, cid, data) => http.patch(`/projects/${id}/dialogues/${did}/audio-candidates/${cid}/review`, data),
  selectDialogueAudioCandidate: (id, did, cid, data) => http.post(`/projects/${id}/dialogues/${did}/audio-candidates/${cid}/select`, data),
  sceneAudioCandidates: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/audio-candidates`),
  createSceneAudioCandidate: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/audio-candidates`),
  reviewSceneAudioCandidate: (id, sid, cid, data) => http.patch(`/projects/${id}/scenes/${sid}/audio-candidates/${cid}/review`, data),
  srtUrl: (id, ep) => `/api/projects/${id}/srt?episode_n=${ep || 1}`,
  dubAudioUrl: (pid, file) => `/api/input/${pid}/${file}`,
  inputUrl: (taskId, path) => `/api/input/${taskId}/${path}`,
  // 剪辑台
  editorData: (id, ep) => http.get(`/projects/${id}/editor?episode_n=${ep || 1}`),
  updateDialogue: (id, did, data) => http.put(`/projects/${id}/dialogues/${did}`, data),
  redubDialogue: (id, did) => http.post(`/projects/${id}/dialogues/${did}/dub`),
  reorderScenes: (id, data) => http.put(`/projects/${id}/editor/order`, data),
  updateSceneDuration: (id, sid, data) => http.patch(`/projects/${id}/scenes/${sid}/duration`, data),

  // 素材库
  materials: (params) => http.get('/materials', { params }),
  uploadMaterial: (file, type, projectId) => {
    const fd = new FormData()
    fd.append('file', file)
    fd.append('type', type)
    if (projectId) fd.append('project_id', projectId)
    return http.post('/materials', fd, {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 300000
    })
  },
  // 3D 编辑器写入素材库走原始 fetch（React 岛内不引 axios 实例），这里不额外包一层。
  deleteMaterial: (id) => http.delete(`/materials/${id}`),
  sharedAssetReferences: (id) => http.get(`/projects/${id}/shared-asset-references`),
  effectiveSharedAssets: (id, params = {}) => http.get(`/projects/${id}/shared-assets/effective`, { params }),
  createSharedAssetReference: (id, data) => http.post(`/projects/${id}/shared-asset-references`, data),
  updateSharedAssetReference: (id, rid, data) => http.put(`/projects/${id}/shared-asset-references/${rid}`, data),
  deleteSharedAssetReference: (id, rid) => http.delete(`/projects/${id}/shared-asset-references/${rid}`),
  materialUrl: (path) => {
    const i = path.indexOf('/')
    return i > 0 ? `/api/input/${path.slice(0, i)}/${path.slice(i + 1)}` : `/api/input/${path}`
  },

  // 创作技能管理
  listSkills: (params) => http.get('/skills', { params }),
  getSkill: (id) => http.get(`/skills/${id}`),
  createSkill: (data) => http.post('/skills', data),
  updateSkill: (id, data) => http.put(`/skills/${id}`, data),
  deleteSkill: (id) => http.delete(`/skills/${id}`),
  upgradeSkill: (id, data) => http.post(`/skills/${id}/upgrade`, data),
  skillVersionHistory: (code) => http.get(`/skills/history/${code}`),
  skillStats: () => http.get('/skills/stats'),
  previewSkillPrompt: (id, params) => http.post(`/skills/${id}/preview`, { params }),
  skillStages: () => http.get('/skills/stages'),
  // 项目级技能配置
  projectSkills: (id) => http.get(`/projects/${id}/skills`),
  setProjectSkill: (id, data) => http.post(`/projects/${id}/skills`, data),
  resetProjectSkill: (id, stage, operation) => http.delete(`/projects/${id}/skills/${stage}`, { params: { operation } }),
  effectiveSkill: (id, stage, operation) => http.get(`/projects/${id}/skills/effective`, { params: { stage, operation } }),
  skillAuditLogs: (id, params) => http.get(`/projects/${id}/skills/audit`, { params }),

  // 导演镜头与提示词工作台
  sceneShots: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/shots`),
  previewShotRetime: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/shots/retime-preview`),
  applyShotRetime: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/shots/retime`),
  replaceSceneShots: (id, sid, shots, dialogueSnapshot = '', provenance = {}) => http.post(`/projects/${id}/scenes/${sid}/shots`, { shots, dialogue_snapshot: dialogueSnapshot, ...provenance }),
  previewShotMaterialization: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/shots/materialization-preview`),
  materializeShots: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/shots/materialize`, { confirm: true }),
  previewNativeRegroup: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/native-regroup-preview`),
  regroupNativeScenes: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/native-regroup`, { confirm: true }),
  shotRefinePatchDraft: (id, sid, instruction) => http.post(`/projects/${id}/scenes/${sid}/shots/refine-patch`, { instruction }, { timeout: 300000 }),
  applyShotRefinePatch: (id, sid, data) => http.post(`/projects/${id}/scenes/${sid}/shots/refine-patch/apply`, data),
  shotRefinePatches: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/shots/refine-patches`),
  rollbackShotRefinePatch: (id, sid, versionId) => http.post(`/projects/${id}/scenes/${sid}/shots/refine-patches/${versionId}/rollback`),
  updateShot: (id, shotId, data) => http.put(`/projects/${id}/shots/${shotId}`, data),
  expandShotDirectorPrompt: (id, shotId, data) => http.post(`/projects/${id}/shots/${shotId}/director-expand`, data, { timeout: 300000 }),
  shotStatePromptDraft: (id, shotId, data) => http.post(`/projects/${id}/shots/${shotId}/skills/state-prompt`, data, { timeout: 300000 }),
  shotStyleRecommendations: (id, shotId, limit = 3) => http.get(`/projects/${id}/shots/${shotId}/style-recommendations`, { params: { limit } }),
  applyShotStylePreset: (id, shotId, presetId, preview = false) => http.post(`/projects/${id}/shots/${shotId}/style-preset`, { preset_id: Number(presetId), preview }),
  deleteShot: (id, shotId) => http.delete(`/projects/${id}/shots/${shotId}`),
  buildPrompt: (data) => http.post('/prompts/build', data),
  optimizePrompt: (data) => http.post('/prompts/optimize', data, { timeout: 300000 }),
  textProviderCapabilities: () => http.get('/text-provider/capabilities'),
  firstFramePolish: (data) => http.post('/prompt-workshop/first-frame-polish', data, { timeout: 300000 }),
  translatePrompt: (data) => http.post('/prompts/translate', data, { timeout: 300000 }),
  promptHistory: (params) => http.get('/prompts/history', { params }),
  rollbackPrompt: (data) => http.post('/prompts/rollback', data),
  presets: (params) => http.get('/presets', { params }),
  presetRecommendations: (params) => http.get('/presets/recommend', { params }),
  applyPreset: (presetId, basePrompt) => http.post(`/presets/${presetId}/apply`, { base_prompt: basePrompt }),
  createPreset: (preset) => http.post('/presets', preset),
  stylePresetFromScreenshots: (projectId, files) => {
    const fd = new FormData()
    for (const file of files) fd.append('files', file)
    fd.append('project_id', projectId)
    return http.post('/presets/from-screenshots', fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 600000 })
  },

  // 长篇小说导入与章节管理
  createNovelProject: (data) => http.post('/projects/novel', data),
  uploadNovel: (id, file) => {
    const fd = new FormData()
    fd.append('file', file)
    return http.post(`/projects/${id}/novel/upload`, fd, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 300000 })
  },
  novelImportStatus: (id) => http.get(`/projects/${id}/novel/import-status`),
  novelChapters: (id) => http.get(`/projects/${id}/novel/chapters`),
  novelChapter: (id, cid) => http.get(`/projects/${id}/novel/chapters/${cid}`),
  updateNovelChapter: (id, cid, data) => http.put(`/projects/${id}/novel/chapters/${cid}`, data),
  reorderNovelChapters: (id, orders) => http.put(`/projects/${id}/novel/chapters/reorder`, { orders }),
  splitNovelChapter: (id, cid, splitPoints) => http.post(`/projects/${id}/novel/chapters/${cid}/split`, { split_points: splitPoints }),
  mergeNovelChapters: (id, chapterIds, newTitle) => http.post(`/projects/${id}/novel/chapters/merge`, { chapter_ids: chapterIds, new_title: newTitle }),
  analyzeNovelChapters: (id, chapterIds = []) => http.post(`/projects/${id}/novel/chapters/analyze`, { chapter_ids: chapterIds }, { timeout: 300000 }),
  retryNovelChapter: (id, cid) => http.post(`/projects/${id}/novel/chapters/${cid}/retry`, {}, { timeout: 300000 }),
  novelArcs: (id) => http.get(`/projects/${id}/novel/arcs`),
  generateNovelArcs: (id, groupSize = 8, chapterStart = 0, chapterEnd = 0) => http.post(`/projects/${id}/novel/arcs/generate`, { group_size: groupSize, chapter_start: chapterStart, chapter_end: chapterEnd }, { timeout: 300000 }),
  analysisWindows: (id) => http.get(`/projects/${id}/analysis-windows`),
  analysisWindowSuggestion: (id, windowSize = 10) => http.get(`/projects/${id}/analysis-windows/suggestion`, { params: { window_size: windowSize } }),
  createAnalysisWindow: (id, data) => http.post(`/projects/${id}/analysis-windows`, data),
  extendAnalysisWindow: (id, wid, chapterEnd) => http.patch(`/projects/${id}/analysis-windows/${wid}/extend`, { chapter_end: chapterEnd }),
  analyzeAnalysisWindow: (id, wid) => http.post(`/projects/${id}/analysis-windows/${wid}/analyze`),
  analysisWindowProgress: (id, wid) => http.get(`/projects/${id}/analysis-windows/${wid}/progress`),
  approveAnalysisWindow: (id, wid) => http.post(`/projects/${id}/analysis-windows/${wid}/approve`),
  bindAnalysisWindowBatch: (id, wid, batchId) => http.post(`/projects/${id}/analysis-windows/${wid}/production-batch`, { batch_id: batchId }),
  commitAnalysisWindow: (id, wid) => http.post(`/projects/${id}/analysis-windows/${wid}/commit`),
  advanceAnalysisWindow: (id, wid, windowSize = 10) => http.post(`/projects/${id}/analysis-windows/${wid}/advance`, { window_size: windowSize }),
  reviewNovelArc: (id, aid, status, notes = '') => http.patch(`/projects/${id}/novel/arcs/${aid}/review`, { status, notes }),
  createNovelArc: (id, data) => http.post(`/projects/${id}/novel/arcs`, data),
  updateNovelArc: (id, aid, data) => http.patch(`/projects/${id}/novel/arcs/${aid}`, data),
  deleteNovelArc: (id, aid) => http.delete(`/projects/${id}/novel/arcs/${aid}`),
  splitNovelArc: (id, aid, data) => http.post(`/projects/${id}/novel/arcs/${aid}/split`, data),
  mergeNovelArcs: (id, data) => http.post(`/projects/${id}/novel/arcs/merge`, data),
  reorderNovelArcs: (id, arcIds) => http.put(`/projects/${id}/novel/arcs/reorder`, { arc_ids: arcIds }),
  novelAliases: (id) => http.get(`/projects/${id}/novel/aliases`),
  updateNovelAlias: (id, aid, status) => http.put(`/projects/${id}/novel/aliases/${aid}`, { status }),
  storyBible: (id) => http.get(`/projects/${id}/story-bible`),
  generateStoryBible: (id) => http.post(`/projects/${id}/story-bible/generate`, {}, { timeout: 300000 }),
  updateStoryBible: (id, data) => http.put(`/projects/${id}/story-bible`, data),
  approveStoryBible: (id) => http.post(`/projects/${id}/story-bible/approve`),
  storyBibleChanges: (id) => http.get(`/projects/${id}/story-bible/changes`),
  proposeStoryBibleChange: (id, wid) => http.post(`/projects/${id}/analysis-windows/${wid}/story-bible-change`, {}, { timeout: 300000 }),
  reviewStoryBibleChange: (id, cid, approve, note = '') => http.post(`/projects/${id}/story-bible/changes/${cid}/review`, { approve, note }),
  novelJobs: (id) => http.get(`/projects/${id}/novel/jobs`),
  adaptationStrategy: (id) => http.get(`/projects/${id}/adaptation-strategy`),
  saveAdaptationStrategy: (id, data) => http.put(`/projects/${id}/adaptation-strategy`, data),
  adaptations: (id) => http.get(`/projects/${id}/adaptations`),
  reflowAdaptations: (id, data) => http.post(`/projects/${id}/adaptations/reflow`, data),
  generateAdaptations: (id) => http.post(`/projects/${id}/adaptations/generate`, {}, { timeout: 300000 }),
  planningBatches: (id) => http.get(`/projects/${id}/planning-batches`),
  updatePlanningTarget: (id, totalEpisodes) => http.patch(`/projects/${id}/planning-target`, { total_episodes: totalEpisodes }),
  planningBatch: (id, bid) => http.get(`/projects/${id}/planning-batches/${bid}`),
  createPlanningBatch: (id, data) => http.post(`/projects/${id}/planning-batches`, data),
  generatePlanningBatch: (id, bid) => http.post(`/projects/${id}/planning-batches/${bid}/generate`, {}, { timeout: 300000 }),
  reviewPlanningBatch: (id, bid, action, notes = '') => http.post(`/projects/${id}/planning-batches/${bid}/review`, { action, notes }),
  batchSnapshot: (id, bid) => http.get(`/projects/${id}/planning-batches/${bid}/snapshot`),
  generateBatchSnapshot: (id, bid) => http.post(`/projects/${id}/planning-batches/${bid}/snapshot/generate`, {}, { timeout: 300000 }),
  saveBatchSnapshot: (id, bid, data) => http.put(`/projects/${id}/planning-batches/${bid}/snapshot`, data),
  reviewBatchSnapshot: (id, bid, approve, overrideReason = '') => http.post(`/projects/${id}/planning-batches/${bid}/snapshot/review`, { approve, override_reason: overrideReason }),
  storyClues: (id) => http.get(`/projects/${id}/story-clues`),
  transitionStoryClue: (id, cid, data) => http.post(`/projects/${id}/story-clues/${cid}/transition`, data),
  updateAdaptation: (id, episode, data) => http.put(`/projects/${id}/adaptations/${episode}`, data),
  approveAdaptation: (id, episode) => http.post(`/projects/${id}/adaptations/${episode}/approve`),
  generateAdaptationScript: (id, episode) => generateWithEpisodeRecovery({
    episode, confirm: message => window.confirm(message),
    reflow: data => http.post(`/projects/${id}/adaptations/reflow`, data),
    generate: () => http.post(`/projects/${id}/adaptations/${episode}/script`, {}, { timeout: 300000 })
  }),
  syncAdaptationAssets: (id, episode) => http.post(`/projects/${id}/adaptations/${episode}/assets/sync`),
  // 后端逐项补全当前集引用的角色与资产，允许较慢的本地模型完成。
  generateAdaptationAssets: (id, episode) => http.post(`/projects/${id}/adaptations/${episode}/assets/generate`, {}, { timeout: 1200000 }),
  reviewAdaptation: (id, episode, overrideReason = '') => http.post(`/projects/${id}/adaptations/${episode}/review`, { override_reason: overrideReason }, { timeout: 300000 }),
  adaptationContext: (id, episode) => http.get(`/projects/${id}/adaptations/${episode}/context`),
  novelUsage: (id) => http.get(`/projects/${id}/novel/usage`),

  // 当前分镜视频逐帧审核
  extractAllSceneFrames: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/frames/extract-all`, {}, { timeout: 360000 }),
  saveExtractedSceneFrame: (id, sid, extractionId, frameIndex, setAsSceneImage = false) => http.post(`/projects/${id}/scenes/${sid}/frames/save`, { extraction_id: extractionId, frame_index: frameIndex, set_as_scene_image: setAsSceneImage }),

  // 视频分镜连续性
  extractFrameCandidates: (id, sid) => http.post(`/projects/${id}/scenes/${sid}/continuity/frames/extract`, {}, { timeout: 180000 }),
  getFrameCandidates: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/continuity/frames`),
  selectFrame: (id, sid, frameId) => http.put(`/projects/${id}/scenes/${sid}/continuity/frames/select`, { frame_id: frameId }),
  replaceSelectedFrame: (id, sid, form) => http.post(`/projects/${id}/scenes/${sid}/continuity/frames/replace`, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 180000 }),
  convertFrameCandidate: (id, sid, frameId, kind) => http.post(`/projects/${id}/scenes/${sid}/continuity/frames/${frameId}/convert`, { kind }),
  getContinuity: (id, sid) => http.get(`/projects/${id}/scenes/${sid}/continuity`),
  configureContinuity: (id, sid, data) => http.put(`/projects/${id}/scenes/${sid}/continuity`, data),
}

export function wsUrl() {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  return `${proto}://${location.host}/api/ws`
}
