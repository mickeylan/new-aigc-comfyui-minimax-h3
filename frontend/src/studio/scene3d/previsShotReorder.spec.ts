import { expect, it } from 'vitest';
import { reorderShots, SHOT_REORDER_KIND } from './previsShotReorder';
import { validateScriptShotPlan, type ScriptShotPlan } from './scriptShotPlan';
const line = (index: number, start: number, end: number, speaker = 'A') => ({ index, speaker, line: `台词${index}`, start, end });
const shot = (id: string, order: number, start: number, end: number, dialogue: ReturnType<typeof line>[], withBeats = true) => ({ id, order, start, end,
  camera: { position: [0, 3, 10] as [number, number, number], target: [0, 1, 0] as [number, number, number], fov: 50 }, dialogue,
  ...(withBeats ? { execution: { version: 1, actors: [{ targetId: 'a', targetName: 'A',
    beats: [{ start: 0, end: end - start, from: { x: 1, z: 0 }, to: { x: 2, z: 0 }, yaw: 0, animation: { index: 0, name: 'idle', duration: 1 } }] }] } } : {}) });
const plan = (): ScriptShotPlan => validateScriptShotPlan({ version: 1, sceneId: 's', heading: '', location: '', sourceFingerprint: 'src', sceneFingerprint: 'rev',
  diagnostics: [], action: [], shots: [shot('s1', 1, 0, 2, [line(1, 0.2, 1)]), shot('s2', 2, 2, 4, []), shot('s3', 3, 4, 6, [line(2, 4.2, 5)])] });

it('repacks order while keeping durations and shifting that shot dialogue', () => {
  const result = reorderShots(plan(), { shotId: 's2', toOrder: 3, reason: '把空镜后移' });
  expect(result.shots.map(s => s.id)).toEqual(['s1', 's3', 's2']);
  expect(result.shots.map(s => [s.order, s.start, s.end])).toEqual([[1, 0, 2], [2, 2, 4], [3, 4, 6]]);
  expect(result.shots[1].dialogue[0]).toMatchObject({ index: 2, start: 2.2, end: 3 });
  expect(result.shots[2].dialogue).toEqual([]);
  const record = JSON.parse(result.diagnostics.at(-1)!);
  expect(record).toMatchObject({ kind: SHOT_REORDER_KIND, operation: 'reorder-shots', shotId: 's2', fromOrder: 2, toOrder: 3, reason: '把空镜后移' });
});
it('keeps dialogue within the moved shot and preserves beats untouched', () => {
  const result = reorderShots(plan(), { shotId: 's1', toOrder: 2, reason: '开场后移' });
  expect(result.shots.map(s => s.id)).toEqual(['s2', 's1', 's3']);
  expect(result.shots[1]).toMatchObject({ start: 2, end: 4 });
  expect(result.shots[1].dialogue[0]).toMatchObject({ index: 1, start: 2.2, end: 3 });
  expect(result.shots[1].execution!.actors[0].beats).toEqual(plan().shots[0].execution!.actors[0].beats);
});
it('refuses reorders that would renumber authored dialogue', () => {
  expect(() => reorderShots(plan(), { shotId: 's3', toOrder: 1, reason: '试试' })).toThrow('本工具不重编号');
  const withTwoTalkers = validateScriptShotPlan({ version: 1, sceneId: 's', heading: '', location: '', sourceFingerprint: 'src', sceneFingerprint: 'rev',
    diagnostics: [], action: [], shots: [shot('s1', 1, 0, 2, [line(1, 0.2, 1)]), shot('s2', 2, 2, 4, [line(2, 2.2, 3)])] });
  expect(() => reorderShots(withTwoTalkers, { shotId: 's2', toOrder: 1, reason: '换位' })).toThrow('本工具不重编号');
  // A shot without dialogue can move past talkers without renumbering anything.
  const three = validateScriptShotPlan({ version: 1, sceneId: 's', heading: '', location: '', sourceFingerprint: 'src', sceneFingerprint: 'rev',
    diagnostics: [], action: [], shots: [shot('s1', 1, 0, 2, [line(1, 0.2, 1)]), shot('s2', 2, 2, 4, []), shot('s3', 3, 4, 6, [line(2, 4.2, 5)])] });
  expect(reorderShots(three, { shotId: 's3', toOrder: 2, reason: 'x' }).shots.map(s => s.id)).toEqual(['s1', 's3', 's2']);
});
it.each([
  ['unknown shot', { shotId: 's9', toOrder: 1, reason: 'x' }, '所选镜头已变化'],
  ['bad order', { shotId: 's1', toOrder: 9, reason: 'x' }, '目标顺序须是'],
  ['same position', { shotId: 's1', toOrder: 1, reason: 'x' }, '该镜已在目标顺序上'],
  ['empty reason', { shotId: 's1', toOrder: 2, reason: '  ' }, '请填写1–1000字人工重排理由'],
])('rejects %s', (_name, move, message) => {
  expect(() => reorderShots(plan(), move as any)).toThrow(message);
});
it('is idempotent-safe: reordering back restores the original plan shape', () => {
  const once = reorderShots(plan(), { shotId: 's2', toOrder: 3, reason: '后移' });
  const twice = reorderShots(once, { shotId: 's2', toOrder: 2, reason: '复原' });
  expect(twice.shots.map(s => [s.id, s.order, s.start, s.end])).toEqual([['s1', 1, 0, 2], ['s2', 2, 2, 4], ['s3', 3, 4, 6]]);
  expect(twice.diagnostics).toHaveLength(2);
});