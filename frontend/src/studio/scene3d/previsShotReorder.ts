import { validateScriptShotPlan, type ScriptShotPlan } from './scriptShotPlan';

/** Whole-plan shot reordering (C follow-up). It repacks the running order by preserving every
 * shot's duration, shifts that shot's dialogue with it, and refuses anything that would renumber
 * authored dialogue. Beats and motion are shot-relative and therefore untouched. */
export type ShotReorder = { shotId: string; toOrder: number; reason: string };
export const SHOT_REORDER_KIND = 'previs-shot-reorder';
const TOLERANCE = 1e-6;
const round = (value: number) => Math.round(value * 1e6) / 1e6;

export function reorderShots(plan: ScriptShotPlan, move: ShotReorder): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  const from = base.shots.findIndex(shot => shot.id === move.shotId);
  if (from < 0) throw Error('所选镜头已变化，请重新选择');
  const to = move.toOrder;
  if (!Number.isSafeInteger(to) || to < 1 || to > base.shots.length) throw Error(`目标顺序须是 1–${base.shots.length} 的整数`);
  if (to === from + 1) throw Error('该镜已在目标顺序上');
  const reason = typeof move.reason === 'string' ? move.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工重排理由，不得当作原文事实');
  const order = base.shots.map(shot => shot.id);
  order.splice(from, 1);
  order.splice(to - 1, 0, move.shotId);
  const byId = new Map(base.shots.map(shot => [shot.id, shot]));
  const next = order.map(id => byId.get(id)!);
  // Dialogue indices are authored order: reordering shots must not make them non-monotonic.
  let previousIndex = -1;
  next.forEach((shot, index) => {
    const label = `第 ${index + 1} 镜`;
    shot.dialogue.forEach(line => { if (line.index <= previousIndex) throw Error(`${label}（${shot.id}）的台词序号会前移；本工具不重编号，请先人工调整台词顺序`); previousIndex = line.index; });
  });
  // Repack the timeline: each shot keeps its duration, dialogue shifts with its own shot.
  let cursor = 0;
  next.forEach((shot, index) => {
    const duration = round(shot.end - shot.start);
    const offset = round(cursor - shot.start);
    if (Math.abs(offset) > TOLERANCE) shot.dialogue.forEach(line => { line.start = round(line.start + offset); line.end = round(line.end + offset); });
    shot.start = round(cursor);
    shot.end = round(cursor + duration);
    shot.order = index + 1;
    cursor = shot.end;
  });
  const record = { kind: SHOT_REORDER_KIND, version: 1, operation: 'reorder-shots', shotId: move.shotId, fromOrder: from + 1, toOrder: to,
    reason, order, durations: next.map(shot => ({ id: shot.id, start: shot.start, end: shot.end })),
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint };
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === SHOT_REORDER_KIND; } catch { return false; } }).length;
  if (count >= 64) throw Error('镜头重排记录已达64项，请另存并拆分场次');
  base.shots.splice(0, base.shots.length, ...next);
  base.diagnostics.push(JSON.stringify(record));
  return validateScriptShotPlan(base);
}