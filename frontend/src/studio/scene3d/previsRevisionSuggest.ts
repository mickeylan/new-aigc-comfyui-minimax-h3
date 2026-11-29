/** Controlled revision suggestions from the already approved prompt (ADR-0047).
 * This module only asks for suggestions about an observation report that already exists.
 * It never re-observes, never edits a plan, never marks anything visually approved, and
 * every proposal must carry requiresHumanConfirmation:true before the panel shows it. */
export type RevisionSummary = { shotId: string; seconds: number; finding: '取景' | '时间' | '证据缺口' | '不可判断'; detail: string; evidenceFile: string };
export type RevisionProposal = { shotId: string; seconds: number; targetId: string; kind: 'camera-pan' | 'shot-duration' | 'missing-evidence'; rationale: string; requiresHumanConfirmation: true };
export type RevisionSuggestions = { summaries: RevisionSummary[]; proposals: RevisionProposal[]; unanswerable: string[];
  promptVersion: number; validation: string; applied: false; persisted: false };
const FINDINGS = ['取景', '时间', '证据缺口', '不可判断'] as const;
const KINDS = ['camera-pan', 'shot-duration', 'missing-evidence'] as const;
const MAX = { summaries: 24, proposals: 16, unanswerable: 8 };
export const REVISION_TIMEOUT_MS = 90_000;

function text(value: unknown, limit: number, label: string): string {
  if (typeof value !== 'string' || !value.trim() || [...value].length > limit) throw Error(`修订建议的${label}无效（须非空且≤${limit}字）`);
  return value;
}
function seconds(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0 || value > 86400) throw Error('修订建议的秒数无效');
  return value;
}
function list(value: unknown, limit: number, label: string): unknown[] {
  if (!Array.isArray(value)) throw Error(`修订建议缺少${label}数组（无内容也须为空数组）`);
  if (value.length > limit) throw Error(`修订建议的${label}超过${limit}条上限`);
  return value;
}

/** Server-side schema is already enforced; this second pass protects the UI from a
 * compromised or stale server and refuses anything that looks auto-applied. */
export function parseRevisionSuggestions(raw: unknown): RevisionSuggestions {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) throw Error('修订建议响应不是对象');
  const body = raw as Record<string, unknown>;
  if (body.applied === true || body.persisted === true) throw Error('修订建议响应声称已应用/已写入，拒绝接受');
  const summaries = list(body.summaries, MAX.summaries, 'summaries').map((value, index) => {
    const item = (value ?? {}) as Record<string, unknown>;
    const finding = item.finding;
    if (!FINDINGS.includes(finding as typeof FINDINGS[number])) throw Error(`第${index + 1}条修订摘要的类别不在允许范围内`);
    return { shotId: text(item.shotId, 120, '镜号'), seconds: seconds(item.seconds), finding: finding as RevisionSummary['finding'],
      detail: text(item.detail, 120, '摘要说明'), evidenceFile: typeof item.evidenceFile === 'string' ? item.evidenceFile : '' };
  });
  const proposals = list(body.proposals, MAX.proposals, 'proposals').map((value, index) => {
    const item = (value ?? {}) as Record<string, unknown>;
    if (item.requiresHumanConfirmation !== true) throw Error(`第${index + 1}条修订建议未要求人工确认，拒绝接受`);
    if (!KINDS.includes(item.kind as typeof KINDS[number])) throw Error(`第${index + 1}条修订建议的类型不在允许范围内`);
    return { shotId: text(item.shotId, 120, '镜号'), seconds: seconds(item.seconds), targetId: typeof item.targetId === 'string' ? item.targetId : '',
      kind: item.kind as RevisionProposal['kind'], rationale: text(item.rationale, 120, '建议理由'), requiresHumanConfirmation: true as const };
  });
  const unanswerable = list(body.unanswerable, MAX.unanswerable, 'unanswerable').map((value, index) => text(value, 80, `第${index + 1}条不可判断项`));
  if (body.validation !== undefined && body.validation !== 'schema_and_limits_only') throw Error('修订建议响应的校验标记无效');
  return { summaries, proposals, unanswerable, promptVersion: typeof body.prompt_version === 'number' ? body.prompt_version : 1,
    validation: 'schema_and_limits_only', applied: false, persisted: false };
}

/** One request, one timeout, one guarded response. `isCurrent` is re-checked after the
 * await so a scene/plan change during the call cannot deliver stale suggestions. */
export async function requestRevisionSuggestions(report: unknown, options: { isCurrent?: () => boolean; timeoutMs?: number;
  fetchImpl?: typeof fetch } = {}): Promise<RevisionSuggestions> {
  if (!report || typeof report !== 'object' || Array.isArray(report)) throw Error('观察报告必须是对象');
  if (options.isCurrent && !options.isCurrent()) throw Error('场景或镜头表已变化，请重新采集观察报告');
  const controller = new AbortController(), timeoutMs = options.timeoutMs ?? REVISION_TIMEOUT_MS;
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const call = options.fetchImpl ?? fetch;
  try {
    const response = await call('/api/studio/previs-revision/suggest', { method: 'POST', signal: controller.signal,
      headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ report }) });
    const value = await response.json().catch(() => null);
    if (!response.ok) throw Error(value?.error || `修订建议请求失败 HTTP ${response.status}`);
    if (value?.applied === true || value?.persisted === true) throw Error('修订建议响应声称已应用/已写入，拒绝接受');
    if (value?.validation !== undefined && value.validation !== 'schema_and_limits_only') throw Error('修订建议响应的校验标记无效');
    if (value?.requires_human_confirmation === false) throw Error('修订建议响应未要求人工确认，拒绝接受');
    if (options.isCurrent && !options.isCurrent()) throw Error('建议返回期间场景或镜头表已变化，请重新采集观察报告');
    return parseRevisionSuggestions(value?.suggestions);
  } catch (cause) {
    if (controller.signal.aborted) throw Error(`修订建议请求超时（${Math.round(timeoutMs / 1000)}秒），未产生任何修改`);
    throw cause instanceof Error ? cause : Error(String(cause));
  } finally { clearTimeout(timer); }
}