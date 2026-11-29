import { assertScriptShotMotionTargets, validateScriptShotPlan, type ScriptShotMotionAnimation, type ScriptShotMotionTarget, type ScriptShotPlan } from './scriptShotPlan';
import type { ExecutionClipTiming } from './shotExecution';

export type ExecutionClipRetime = { shotId: string; targetId: string; beatIndex: number; timing: ExecutionClipTiming; reason: string };

export type ExecutionClipCorrection = { shotId: string; targetId: string; beatIndex: number; animation: ScriptShotMotionAnimation; reason: string;
  /** Explicit phase edit: both clips restart at local zero, no blending or retiming. */
  split?: { at: number; afterAnimation: ScriptShotMotionAnimation };
  /** Shared boundary of two contiguous stationary beats. Clips remain unchanged. */
  boundary?: { at: number };
};
const RECORD_KIND = 'manual-performance-correction';

/** Data-only correction of an EXISTING beat, optionally split into two phases.
 * Overall source interval, linear root trajectory, camera and contacts stay intact.
 * Clip restarts are intentional edits, not continuity or contact-release proofs. Geometric approval
 * still belongs to the production application/sampling preflight, never this helper. */
export function correctExecutionBeatClip(plan: ScriptShotPlan, correction: ExecutionClipCorrection, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const shot = base.shots.find(s => s.id === correction.shotId);
  const actor = shot?.execution?.actors?.find(a => a.targetId === correction.targetId);
  const beat = Number.isSafeInteger(correction.beatIndex) && correction.beatIndex >= 0 ? actor?.beats[correction.beatIndex] : undefined;
  if (!shot || !actor || !beat) throw Error('所选镜头、执行角色或动作段已变化，请重新选择');
  // A retimed beat no longer means "clip from zero"; replacing, splitting or moving its boundary
  // would silently invalidate the authored window, so those edits are rejected instead.
  if (beat.timing) throw Error('带源区间或速率的片段暂不支持替换片段、拆分或移动分界');
  const reason = typeof correction.reason === 'string' ? correction.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工纠正理由，不得当作原文事实');
  const target = targets.find(t => t.id === actor.targetId);
  const resolve = (wanted: ScriptShotMotionAnimation) => {
    const clip = Number.isSafeInteger(wanted?.index) && wanted.index >= 0 ? target?.animations[wanted.index] : undefined;
    if (!clip || clip.index !== wanted.index || clip.name !== wanted.name || clip.duration !== wanted.duration) throw Error('所选骨骼动作资源已变化，请重新读取并选择');
    return { index: clip.index, name: clip.name, duration: clip.duration };
  };
  const replacement = resolve(correction.animation);
  if (!correction.split && !correction.boundary && beat.animation.index === replacement.index && beat.animation.name === replacement.name && beat.animation.duration === replacement.duration) throw Error('请选择与当前动作不同的骨骼片段');
  // Append-only, bounded audit trail; never discard old corrections to make room.
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  const record = { kind: RECORD_KIND, version: 1, shotId: shot.id, targetId: actor.targetId, beatIndex: correction.beatIndex,
    start: beat.start, end: beat.end, ...(beat.sourceIndex === undefined ? {} : { sourceIndex: beat.sourceIndex }), previous: beat.animation, replacement, reason,
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint };
  if (correction.boundary) {
    if (correction.split || JSON.stringify(beat.animation) !== JSON.stringify(replacement)) throw Error('调整分界不能同时拆段或替换片段');
    const next = actor.beats[correction.beatIndex + 1], at = correction.boundary.at;
    if (next?.timing) throw Error('下一段带源区间或速率，暂不支持移动分界');
    if (!next || beat.end !== next.start || beat.from.x !== beat.to.x || beat.from.z !== beat.to.z || next.from.x !== next.to.x || next.from.z !== next.to.z || beat.to.x !== next.from.x || beat.to.z !== next.from.z || beat.yaw !== next.yaw) throw Error('仅支持同位置同朝向且严格相接的两段静止动作分界');
    if (!Number.isFinite(at) || at - beat.start <= 1e-6 || next.end - at <= 1e-6 || Math.abs(at - beat.end) <= 1e-6) throw Error('新分界须不同于原分界且位于两段并集内部，两侧均须超过0.000001秒');
    const previousBeats = structuredClone([beat, next]);
    beat.end = at; next.start = at;
    base.diagnostics.push(JSON.stringify({ ...record, operation: 'move-stationary-boundary', boundaryAt: at, previousBeats, replacementBeats: [beat, next] }));
  } else if (correction.split) {
    const { at, afterAnimation } = correction.split;
    if (!Number.isFinite(at) || at - beat.start <= 1e-6 || beat.end - at <= 1e-6) throw Error('拆分分界须位于原动作段内部，两侧均须超过0.000001秒');
    const after = resolve(afterAnimation);
    const t = (at - beat.start) / (beat.end - beat.start);
    const middle = { x: beat.from.x + (beat.to.x - beat.from.x) * t, z: beat.from.z + (beat.to.z - beat.from.z) * t };
    const replacementBeats = [{ ...beat, end: at, to: middle, animation: replacement }, { ...beat, start: at, from: { ...middle }, animation: after }];
    base.diagnostics.push(JSON.stringify({ ...record, operation: 'split-beat', splitAt: at, previousBeat: beat, replacementBeats }));
    actor.beats.splice(correction.beatIndex, 1, ...replacementBeats);
  } else {
    base.diagnostics.push(JSON.stringify(record));
    beat.animation = replacement;
  }
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

/** Authored source window / rate for ONE existing beat. Never re-splits the beat, never moves the
 * root trajectory, camera or contacts, and never guesses a clip from its name. */
export function retimeExecutionBeat(plan: ScriptShotPlan, correction: ExecutionClipRetime, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const shot = base.shots.find(s => s.id === correction.shotId);
  const actor = shot?.execution?.actors?.find(a => a.targetId === correction.targetId);
  const beat = Number.isSafeInteger(correction.beatIndex) && correction.beatIndex >= 0 ? actor?.beats[correction.beatIndex] : undefined;
  if (!shot || !actor || !beat) throw Error('所选镜头、执行角色或动作段已变化，请重新选择');
  const reason = typeof correction.reason === 'string' ? correction.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工纠正理由，不得当作原文事实');
  const wanted = correction.timing as Record<string, unknown> | null | undefined;
  if (!wanted || typeof wanted !== 'object' || Array.isArray(wanted) || Object.keys(wanted).some(key => !['sourceIn', 'rate'].includes(key))) throw Error('源区间与速率格式无效');
  const sourceIn = wanted.sourceIn === undefined ? 0 : wanted.sourceIn, rate = wanted.rate === undefined ? 1 : wanted.rate;
  if (typeof sourceIn !== 'number' || !Number.isFinite(sourceIn) || sourceIn < 0 || sourceIn >= 86400) throw Error('片段入点须为 0–86400 秒内的有限数');
  if (typeof rate !== 'number' || !Number.isFinite(rate) || rate < .25 || rate > 4) throw Error('播放速率须在 0.25–4 之间');
  const clip = beat.animation, target = targets.find(t => t.id === actor.targetId);
  const resource = Number.isSafeInteger(clip.index) && clip.index >= 0 ? target?.animations[clip.index] : undefined;
  if (!resource || resource.index !== clip.index || resource.name !== clip.name || resource.duration !== clip.duration) throw Error('所选骨骼动作资源已变化，请重新读取并选择');
  const span = beat.end - beat.start;
  if (sourceIn >= clip.duration) throw Error('片段入点须小于片段时长');
  if (sourceIn + span * rate > clip.duration + 1e-6) throw Error(`源区间与速率会让片段超出 ${clip.duration} 秒；本段 ${span} 秒，最多可放慢到 ${Math.floor((clip.duration - sourceIn) / span * 1000) / 1000} 倍或把入点提前`);
  const timing: ExecutionClipTiming = { ...(wanted.sourceIn === undefined ? {} : { sourceIn }), ...(wanted.rate === undefined ? {} : { rate }) };
  const current = { sourceIn: beat.timing?.sourceIn ?? 0, rate: beat.timing?.rate ?? 1 };
  if (current.sourceIn === sourceIn && current.rate === rate) throw Error('请调整片段入点或速率');
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'retime-beat', shotId: shot.id, targetId: actor.targetId,
    beatIndex: correction.beatIndex, start: beat.start, end: beat.end, ...(beat.sourceIndex === undefined ? {} : { sourceIndex: beat.sourceIndex }),
    animation: clip, previousTiming: beat.timing ?? null, timing, reason, sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  if (Object.keys(timing).length) beat.timing = timing; else delete beat.timing;
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

export type ExecutionBeatMove = { shotId: string; targetId: string; beatIndex: number; start: number; reason: string };

/** Drag/move ONE existing beat on the in-shot timeline without changing its duration,
 * clip, source window, root from/to or camera. Neighbouring beats must stay before/after
 * (no reordering, no overlap); contacts are re-evaluated only by the production sampler. */
export function moveExecutionBeat(plan: ScriptShotPlan, correction: ExecutionBeatMove, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const shot = base.shots.find(s => s.id === correction.shotId);
  const actor = shot?.execution?.actors?.find(a => a.targetId === correction.targetId);
  const beat = Number.isSafeInteger(correction.beatIndex) && correction.beatIndex >= 0 ? actor?.beats[correction.beatIndex] : undefined;
  if (!shot || !actor || !beat) throw Error('所选镜头、执行角色或动作段已变化，请重新选择');
  const reason = typeof correction.reason === 'string' ? correction.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工移动理由，不得当作原文事实');
  const span = beat.end - beat.start, start = correction.start;
  if (typeof start !== 'number' || !Number.isFinite(start)) throw Error('新起点须为有限数');
  if (Math.abs(start - beat.start) <= 1e-6) throw Error('请移动动作段；起点未改变');
  const duration = shot.end - shot.start;
  if (start < 0 || start + span > duration + 1e-6) throw Error(`动作段须完整位于镜内 0–${duration} 秒；本段 ${span} 秒`);
  const previous = actor.beats[correction.beatIndex - 1], next = actor.beats[correction.beatIndex + 1];
  if (previous && start < previous.end - 1e-6) throw Error('不能与前一段重叠或越过前一段');
  if (next && start + span > next.start + 1e-6) throw Error('不能与后一段重叠或越过下一段');
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'move-beat', shotId: shot.id, targetId: actor.targetId,
    beatIndex: correction.beatIndex, previousStart: beat.start, previousEnd: beat.end, start, end: start + span,
    animation: beat.animation, ...(beat.timing ? { timing: beat.timing } : {}), ...(beat.sourceIndex === undefined ? {} : { sourceIndex: beat.sourceIndex }),
    reason, sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  beat.start = start; beat.end = start + span;
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

export type ExecutionBeatGroupMove = { shotId: string; targetId: string; fromIndex: number; toIndex: number; delta: number; reason: string };

/** Several ranges in one author decision: a role can appear twice with a gap between the
 * ranges (non-contiguous multi-select), and different roles can move together. All ranges are
 * validated before anything changes, so a partial edit is never written. */
export type ExecutionBeatRangeMove = { shotId: string; ranges: { targetId: string; fromIndex: number; toIndex: number; delta: number }[]; reason: string };
export const MAX_BEAT_RANGES = 8;

export function moveExecutionBeatRanges(plan: ScriptShotPlan, move: ExecutionBeatRangeMove, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const shot = base.shots.find(s => s.id === move.shotId);
  if (!shot) throw Error('所选镜头已变化，请重新选择');
  const reason = typeof move.reason === 'string' ? move.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工整组平移理由，不得当作原文事实');
  const ranges = Array.isArray(move.ranges) ? move.ranges : [];
  if (!ranges.length || ranges.length > MAX_BEAT_RANGES) throw Error(`整组平移须包含1–${MAX_BEAT_RANGES}段范围`);
  const duration = shot.end - shot.start;
  const used = new Map<string, number[]>(), record: object[] = [];
  let changed = 0;
  for (const range of ranges) {
    const actor = shot.execution?.actors?.find(item => item.targetId === range?.targetId);
    if (!actor) throw Error('所选执行角色已变化，请重新选择');
    const { fromIndex, toIndex, delta } = range;
    if (!Number.isSafeInteger(fromIndex) || !Number.isSafeInteger(toIndex) || fromIndex < 0 || toIndex < fromIndex || toIndex >= actor.beats.length) throw Error('整组平移须选择同一角色的连续段范围');
    if (typeof delta !== 'number' || !Number.isFinite(delta)) throw Error('整组平移量须为有限数');
    const taken = used.get(actor.targetId) ?? [];
    if (taken.some(index => index >= fromIndex && index <= toIndex)) throw Error('同一动作段被重复选择');
    for (let index = fromIndex; index <= toIndex; index++) taken.push(index);
    used.set(actor.targetId, taken);
    const run = actor.beats.slice(fromIndex, toIndex + 1), previous = actor.beats[fromIndex - 1], next = actor.beats[toIndex + 1];
    const firstStart = run[0].start + delta, lastEnd = run[run.length - 1].end + delta;
    if (firstStart < -1e-6) throw Error('整组平移后超出镜头起点');
    if (lastEnd > duration + 1e-6) throw Error(`整组平移后超出镜头终点（0–${duration}秒）`);
    if (previous && firstStart < previous.end - 1e-6) throw Error('整组平移后与前一段重叠');
    if (next && lastEnd > next.start + 1e-6) throw Error('整组平移后与后一段重叠');
    if (Math.abs(delta) > 1e-6) changed++;
    const previousBeats = run.map(beat => ({ start: beat.start, end: beat.end }));
    run.forEach(beat => { beat.start = Math.round((beat.start + delta) * 1e6) / 1e6; beat.end = Math.round((beat.end + delta) * 1e6) / 1e6; });
    record.push({ targetId: actor.targetId, fromIndex, toIndex, delta, previousBeats, replacementBeats: run.map(beat => ({ start: beat.start, end: beat.end })),
      ...(run.some(beat => beat.timing) ? { timing: run.map(beat => beat.timing ?? null) } : {}) });
  }
  if (!changed) throw Error('请整组平移；所有范围的平移量都未改变');
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'move-beat-ranges', shotId: shot.id, ranges: record, reason,
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

/** Shift ONE contiguous run of beats by the same delta, keeping their relative timing,
 * durations, clips, source windows, root endpoints and camera. The run as a whole must
 * stay inside the shot and must not collide with the beat before/after the run. */
export function moveExecutionBeatGroup(plan: ScriptShotPlan, correction: ExecutionBeatGroupMove, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const shot = base.shots.find(s => s.id === correction.shotId);
  const actor = shot?.execution?.actors?.find(a => a.targetId === correction.targetId);
  if (!shot || !actor) throw Error('所选镜头或执行角色已变化，请重新选择');
  const { fromIndex, toIndex, delta } = correction;
  if (!Number.isSafeInteger(fromIndex) || !Number.isSafeInteger(toIndex) || fromIndex < 0 || toIndex < fromIndex || toIndex >= actor.beats.length) throw Error('整组平移须选择同一角色的连续段范围');
  if (typeof delta !== 'number' || !Number.isFinite(delta)) throw Error('整组平移量须为有限数');
  if (Math.abs(delta) <= 1e-6) throw Error('请整组平移；平移量未改变');
  const reason = typeof correction.reason === 'string' ? correction.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工整组平移理由，不得当作原文事实');
  const run = actor.beats.slice(fromIndex, toIndex + 1), previous = actor.beats[fromIndex - 1], next = actor.beats[toIndex + 1];
  const firstStart = run[0].start + delta, lastEnd = run[run.length - 1].end + delta, duration = shot.end - shot.start;
  if (firstStart < -1e-6) throw Error('整组平移后超出镜头起点');
  if (lastEnd > duration + 1e-6) throw Error(`整组平移后超出镜头终点（0–${duration}秒）`);
  if (previous && firstStart < previous.end - 1e-6) throw Error('整组平移后与前一段重叠');
  if (next && lastEnd > next.start + 1e-6) throw Error('整组平移后与后一段重叠');
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  const previousBeats = run.map(beat => ({ start: beat.start, end: beat.end }));
  run.forEach(beat => { beat.start = Math.round((beat.start + delta) * 1e6) / 1e6; beat.end = Math.round((beat.end + delta) * 1e6) / 1e6; });
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'move-beat-group', shotId: shot.id, targetId: actor.targetId,
    fromIndex, toIndex, delta, reason, previousBeats, replacementBeats: run.map(beat => ({ start: beat.start, end: beat.end })),
    ...(run.some(beat => beat.timing) ? { timing: run.map(beat => beat.timing ?? null) } : {}),
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

/** Cross-shot relocation of one beat. Shots carry their own local pose continuity
 * (previous.to === beat.from, beat.to === next.from), so this never re-derives staging:
 * the author must give positions that actually join both sides, otherwise it is rejected
 * with the side that does not join. Nothing is written when any check fails. */
export type ExecutionBeatRelocate = { fromShotId: string; toShotId: string; targetId: string; beatIndex: number; start: number; reason: string;
  from?: { x: number; z: number }; to?: { x: number; z: number } };

export function moveExecutionBeatAcrossShots(plan: ScriptShotPlan, move: ExecutionBeatRelocate, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const from = base.shots.find(shot => shot.id === move.fromShotId), to = base.shots.find(shot => shot.id === move.toShotId);
  if (!from || !to || from.id === to.id) throw Error('跨镜移动须选择两个不同的现有镜头');
  const source = from.execution?.actors?.find(actor => actor.targetId === move.targetId);
  const destination = to.execution?.actors?.find(actor => actor.targetId === move.targetId);
  if (!source || !destination) throw Error('两个镜头都须已有该角色的执行轨道；不会自动新建或猜配');
  if (source.beats.length < 2) throw Error('源镜头该角色只剩这一段，跨镜移动会清空轨道；请先补段');
  const beat = Number.isSafeInteger(move.beatIndex) && move.beatIndex >= 0 ? source.beats[move.beatIndex] : undefined;
  if (!beat) throw Error('所选动作段已变化，请重新选择');
  const reason = typeof move.reason === 'string' ? move.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工跨镜移动理由，不得当作原文事实');
  const span = beat.end - beat.start;
  const start = typeof move.start === 'number' && Number.isFinite(move.start) ? Math.round(move.start * 1e6) / 1e6 : Number.NaN;
  if (!Number.isFinite(start)) throw Error('跨镜移动须给出目标镜内的新起点秒');
  const duration = to.end - to.start;
  if (start < -1e-6 || start + span > duration + 1e-6) throw Error(`目标镜放不下该段（0–${Math.round(duration * 1e6) / 1e6}秒，段长${Math.round(span * 1e6) / 1e6}秒）`);
  if (destination.beats.some(item => item.start < start + span - 1e-6 && item.end > start + 1e-6)) throw Error('目标镜同角色已有重叠段');
  const moved = structuredClone(beat);
  moved.start = start; moved.end = Math.round((start + span) * 1e6) / 1e6;
  if (move.from) moved.from = { x: move.from.x, z: move.from.z };
  if (move.to) moved.to = { x: move.to.x, z: move.to.z };
  const ordered = [...destination.beats, moved].sort((a, b) => a.start - b.start);
  for (let index = 1; index < ordered.length; index++) {
    const previous = ordered[index - 1], next = ordered[index];
    if (next.start < previous.end - 1e-6) throw Error('目标镜同角色动作段重叠');
    if (previous.to.x !== next.from.x || previous.to.z !== next.from.z) throw Error(`目标镜姿态不连续：上一段终点(${previous.to.x}, ${previous.to.z})与下一段起点(${next.from.x}, ${next.from.z})不衔接；本工具不重建姿态，请显式给出衔接的起点/终点`);
  }
  const previousSource = source.beats.splice(move.beatIndex, 1)[0];
  destination.beats.splice(0, destination.beats.length, ...ordered);
  for (let index = 1; index < source.beats.length; index++) {
    const item = source.beats[index - 1], next = source.beats[index];
    if (item.to.x !== next.from.x || item.to.z !== next.from.z) throw Error('源镜删段后姿态不连续；请先修正源镜相邻段');
  }
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'move-beat-cross-shot', fromShotId: from.id, toShotId: to.id,
    targetId: destination.targetId, beatIndex: move.beatIndex, reason,
    previousBeat: { start: previousSource.start, end: previousSource.end, from: previousSource.from, to: previousSource.to },
    replacementBeat: { start: moved.start, end: moved.end, from: moved.from, to: moved.to },
    sourceBeatsLeft: source.beats.length, destinationBeats: destination.beats.length,
    ...(moved.timing ? { timing: moved.timing } : {}), ...(moved.sourceIndex === undefined ? {} : { sourceIndex: moved.sourceIndex }),
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

export type ExecutionBeatGroupRelocate = { fromShotId: string; toShotId: string; targetId: string; fromIndex: number; toIndex: number; start: number; reason: string;
  from?: { x: number; z: number }; to?: { x: number; z: number } };

/** Moves a contiguous beat group to another shot as one block, keeping internal offsets.
 * Both boundary poses must already line up on the destination track: the tool never rebuilds
 * poses, never re-times the rest of the group, and never leaves the source track empty. */
export function moveExecutionBeatGroupAcrossShots(plan: ScriptShotPlan, move: ExecutionBeatGroupRelocate, targets: readonly ScriptShotMotionTarget[]): ScriptShotPlan {
  const base = structuredClone(validateScriptShotPlan(plan));
  if (new Set(targets.map(t => t.id)).size !== targets.length) throw Error('真实对象目录身份重复，请重新读取');
  assertScriptShotMotionTargets(base, targets);
  const from = base.shots.find(shot => shot.id === move.fromShotId), to = base.shots.find(shot => shot.id === move.toShotId);
  if (!from || !to || from.id === to.id) throw Error('跨镜整组搬运须选择两个不同的现有镜头');
  const source = from.execution?.actors?.find(actor => actor.targetId === move.targetId);
  const destination = to.execution?.actors?.find(actor => actor.targetId === move.targetId);
  if (!source || !destination) throw Error('两个镜头都须已有该角色的执行轨道；不会自动新建或猜配');
  const { fromIndex, toIndex } = move;
  if (!Number.isSafeInteger(fromIndex) || !Number.isSafeInteger(toIndex) || fromIndex < 0 || toIndex < fromIndex || toIndex >= source.beats.length) {
    throw Error('整组搬运的起止段索引无效，请重新选择');
  }
  const group = source.beats.slice(fromIndex, toIndex + 1);
  if (source.beats.length - group.length < 1) throw Error('源镜头该角色只剩这一段，整组搬运会清空轨道；请先补段');
  const reason = typeof move.reason === 'string' ? move.reason.trim() : '';
  if (!reason || reason.length > 1000) throw Error('请填写1–1000字人工整组搬运理由，不得当作原文事实');
  const span = Math.round((group.at(-1)!.end - group[0].start) * 1e6) / 1e6;
  const start = typeof move.start === 'number' && Number.isFinite(move.start) ? Math.round(move.start * 1e6) / 1e6 : Number.NaN;
  if (!Number.isFinite(start)) throw Error('整组搬运须给出目标镜内的新起点秒');
  const duration = to.end - to.start;
  if (start < -1e-6 || start + span > duration + 1e-6) throw Error(`目标镜放不下该组（0–${Math.round(duration * 1e6) / 1e6}秒，组跨度${span}秒）`);
  if (destination.beats.some(item => item.start < start + span - 1e-6 && item.end > start + 1e-6)) throw Error('目标镜同角色已有重叠段');
  const offset = start - group[0].start;
  const moved = group.map(beat => { const copy = structuredClone(beat);
    copy.start = Math.round((beat.start + offset) * 1e6) / 1e6; copy.end = Math.round((beat.end + offset) * 1e6) / 1e6;
    return copy; });
  if (move.from) moved[0].from = { x: move.from.x, z: move.from.z };
  if (move.to) moved.at(-1)!.to = { x: move.to.x, z: move.to.z };
  for (let index = 1; index < moved.length; index++) {
    if (moved[index].start < moved[index - 1].end - 1e-6) throw Error('搬运后组内动作段重叠');
    if (moved[index - 1].to.x !== moved[index].from.x || moved[index - 1].to.z !== moved[index].from.z) throw Error('组内姿态不连续；本工具不重建姿态');
  }
  const ordered = [...destination.beats, ...moved].sort((a, b) => a.start - b.start);
  for (let index = 1; index < ordered.length; index++) {
    const previous = ordered[index - 1], next = ordered[index];
    if (next.start < previous.end - 1e-6) throw Error('目标镜同角色动作段重叠');
    if (previous.to.x !== next.from.x || previous.to.z !== next.from.z) throw Error(`目标镜姿态不连续：上一段终点(${previous.to.x}, ${previous.to.z})与下一段起点(${next.from.x}, ${next.from.z})不衔接；请显式给出衔接的起点/终点`);
  }
  source.beats.splice(fromIndex, group.length);
  destination.beats.splice(0, destination.beats.length, ...ordered);
  for (let index = 1; index < source.beats.length; index++) {
    const item = source.beats[index - 1], next = source.beats[index];
    if (item.to.x !== next.from.x || item.to.z !== next.from.z) throw Error('源镜删段后姿态不连续；请先修正源镜相邻段');
  }
  const count = base.diagnostics.filter(text => { try { return JSON.parse(text)?.kind === RECORD_KIND; } catch { return false; } }).length;
  if (count >= 128) throw Error('人工动作纠正记录已达128项，请另存并拆分场次');
  base.diagnostics.push(JSON.stringify({ kind: RECORD_KIND, version: 1, operation: 'move-beat-group-cross-shot', fromShotId: from.id, toShotId: to.id,
    targetId: destination.targetId, fromIndex, toIndex, groupSize: moved.length, reason,
    previousGroup: group.map(beat => ({ start: beat.start, end: beat.end, from: beat.from, to: beat.to })),
    replacementGroup: moved.map(beat => ({ start: beat.start, end: beat.end, from: beat.from, to: beat.to })),
    sourceBeatsLeft: source.beats.length, destinationBeats: destination.beats.length,
    sourceFingerprint: base.sourceFingerprint, sceneFingerprint: base.sceneFingerprint }));
  return assertScriptShotMotionTargets(validateScriptShotPlan(base), targets);
}

export type BeatRectSelection = { targetId: string; beatIndex: number };

/** Rectangular selection over every execution track of one shot (cross-track marquee).
 * Coordinates are shot-local seconds on X and track index on Y; it only selects, never edits. */
export function beatsInRect(shot: ScriptShot, rect: { startSec: number; endSec: number; trackFrom: number; trackTo: number }): BeatRectSelection[] {
  const actors = shot.execution?.actors ?? [];
  const startSec = Math.min(rect.startSec, rect.endSec), endSec = Math.max(rect.startSec, rect.endSec);
  const trackFrom = Math.max(0, Math.min(rect.trackFrom, rect.trackTo)), trackTo = Math.min(actors.length - 1, Math.max(rect.trackFrom, rect.trackTo));
  if (!Number.isFinite(startSec) || !Number.isFinite(endSec) || endSec < 0 || startSec > shot.end - shot.start) return [];
  const out: BeatRectSelection[] = [];
  actors.forEach((actor, track) => {
    if (track < trackFrom || track > trackTo) return;
    actor.beats.forEach((beat, beatIndex) => { if (beat.start < endSec - 1e-6 && beat.end > startSec + 1e-6) out.push({ targetId: actor.targetId, beatIndex }); });
  });
  return out;
}
