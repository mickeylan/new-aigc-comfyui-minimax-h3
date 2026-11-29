import { snapshotDirectorSource, type DirectorSourceSnapshot } from './directorSource';
import type { StudioExecutionContext } from './studioExecutionContext';
import { validateSceneRequirements } from './sceneRequirements';

export const EXECUTION_DRAFT_FILE_LIMIT = 2 * 1024 * 1024;
const keys = ['kind', 'version', 'project_id', 'scene_id', 'source_revision', 'plan', 'requirements'];
const record = (v: any): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);
export function decodeExecutionDraft(text: string) {
  if (new TextEncoder().encode(text).byteLength > EXECUTION_DRAFT_FILE_LIMIT) throw Error('草稿旁档超过2MiB');
  const v = JSON.parse(text);
  if (!record(v) || Object.keys(v).some(k => !keys.includes(k)) || keys.some(k => !(k in v)) || v.kind !== 'scene3d-execution-draft' || v.version !== 1 || !Number.isSafeInteger(v.project_id) || v.project_id <= 0 || !Number.isSafeInteger(v.scene_id) || v.scene_id <= 0 || typeof v.source_revision !== 'string' || !v.source_revision || v.source_revision.length > 200 || !record(v.plan) || typeof v.plan.source_hash !== 'string' || !v.plan.source_hash || v.plan.source_hash.length > 200 || typeof v.plan.context_revision !== 'string' || !v.plan.context_revision || v.plan.context_revision.length > 200 || typeof v.requirements !== 'string') throw Error('草稿旁档版本、信封或来源资源身份无效');
  if (v.requirements.trim()) validateSceneRequirements(JSON.parse(v.requirements));
  return v as { kind: 'scene3d-execution-draft'; version: 1; project_id: number; scene_id: number; source_revision: string; plan: Record<string, any>; requirements: string };
}
export function encodeExecutionDraft(plan: unknown, source: DirectorSourceSnapshot, requirements: string): string {
  const text = JSON.stringify({ kind: 'scene3d-execution-draft', version: 1, project_id: source.scene.project_id, scene_id: source.scene.id, source_revision: source.revision, plan, requirements }, null, 2);
  decodeExecutionDraft(text);
  return text;
}
export type DraftRestorePort = {
  readSource: () => Promise<{ source_hash: string; source: { scene: any; shots: unknown } }>;
  captureContext: () => Promise<StudioExecutionContext>;
  isCurrent: () => boolean;
};
/** Read-only freshness gate. Restores declarations, never confirmation, geometry or playback. */
export async function restoreExecutionDraft(text: string, reviewed: DirectorSourceSnapshot, port: DraftRestorePort) {
  const draft = decodeExecutionDraft(text), source = structuredClone(reviewed);
  const check = () => { if (!port.isCurrent()) throw Error('来源选择或面板状态已变化，未恢复'); };
  check();
  if (draft.project_id !== source.scene.project_id || draft.scene_id !== source.scene.id || draft.source_revision !== source.revision) throw Error('旁档与已审阅项目、场次或来源修订不符');
  if (draft.requirements.trim()) {
    const requirements = validateSceneRequirements(JSON.parse(draft.requirements));
    if (requirements.sourceRevision !== source.revision || requirements.sourceContent !== source.scene.content) throw Error('旁档建景要求来源不符');
  }
  for (let i = 0; i < 2; i++) {
    check(); const authoritative = structuredClone(await port.readSource()); check();
    if (!record(authoritative.source?.scene)) throw Error('权威来源结构无效');
    const actual = await snapshotDirectorSource(source.scene.project_id, authoritative.source.scene, authoritative.source.shots); check();
    const projected = await snapshotDirectorSource(source.scene.project_id, source.scene, actual.shots); check();
    if (actual.scene.id !== source.scene.id || actual.scene.content !== source.scene.content || actual.scene.updated_at !== source.scene.updated_at || projected.revision !== source.revision || authoritative.source_hash !== draft.plan.source_hash) throw Error('导演来源已变化，未恢复；请重新读取审阅，不改写旁档来源');
    const context = await port.captureContext(); check();
    if (!context || context.revision !== draft.plan.context_revision) throw Error('当前场景或资源身份已变化，未恢复；旁档不含资源，不自动重绑定');
  }
  check(); return draft;
}
