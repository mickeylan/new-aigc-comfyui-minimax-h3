import { expect, it } from 'vitest';
import { moveExecutionBeat } from './performanceCorrection';
import { validateScriptShotPlan, type ScriptShotPlan, type ScriptShotMotionTarget } from './scriptShotPlan';
const clip = { index: 0, name: 'rest', duration: 4 };
const targets = (): ScriptShotMotionTarget[] => [{ id: 'a', name: 'a', visible: true, locked: false, animations: [structuredClone(clip)] },
  { id: 'b', name: 'b', visible: true, locked: false, animations: [structuredClone(clip)] }];
function plan(): ScriptShotPlan {
  return validateScriptShotPlan({ version: 1, sceneId: 'scene', heading: '人工移动稿', location: '平地', sourceFingerprint: 'source', sceneFingerprint: 'review', action: [], diagnostics: [],
    shots: [{ id: 's0', order: 1, start: 0, end: 4, camera: { position: [0, 3, 8], target: [0, 1, 0], fov: 45 }, motion: null, dialogue: [],
      execution: { version: 1, actors: [
        { targetId: 'a', targetName: 'a', beats: [{ start: 0, end: 1, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: structuredClone(clip) }, { start: 2, end: 3, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: structuredClone(clip) }] },
        { targetId: 'b', targetName: 'b', beats: [{ start: 1, end: 2, from: { x: 3, z: 0 }, to: { x: 3, z: 0 }, yaw: 0, animation: structuredClone(clip) }] }] } }] });
}
const move = (over: Record<string, unknown> = {}) => ({ shotId: 's0', targetId: 'a', beatIndex: 0, start: .5, reason: '把抬手提前，尚需重看接触', ...over }) as any;
it('moves one beat, keeps its duration/clip/root endpoints, and records provenance', () => {
  const original = plan(), before = structuredClone(original), result = moveExecutionBeat(original, move(), targets());
  expect(original).toEqual(before);
  const beat = result.shots[0].execution!.actors![0].beats[0];
  expect(beat).toMatchObject({ start: .5, end: 1.5, animation: clip, from: { x: 0, z: 0 }, to: { x: 0, z: 0 } });
  expect(result.shots[0].execution!.actors![0].beats[1]).toEqual(before.shots[0].execution!.actors![0].beats[1]);
  expect(result.shots[0].execution!.actors![1]).toEqual(before.shots[0].execution!.actors![1]);
  expect(JSON.parse(result.diagnostics.at(-1)!)).toMatchObject({ kind: 'manual-performance-correction', operation: 'move-beat', beatIndex: 0, previousStart: 0, previousEnd: 1, start: .5, end: 1.5, reason: '把抬手提前，尚需重看接触', sourceFingerprint: 'source' });
});
it('allows touching a neighbour but never overlapping or reordering', () => {
  const touching = moveExecutionBeat(plan(), move({ start: 1 }), targets());
  expect(touching.shots[0].execution!.actors![0].beats[0].end).toBe(2);
  expect(() => moveExecutionBeat(plan(), move({ start: 1.2 }), targets())).toThrow('不能与后一段重叠');
  const second = moveExecutionBeat(plan(), move({ beatIndex: 1, start: 2.5 }), targets());
  expect(second.shots[0].execution!.actors![0].beats[1]).toMatchObject({ start: 2.5, end: 3.5 });
  expect(() => moveExecutionBeat(plan(), move({ beatIndex: 1, start: .5 }), targets())).toThrow('不能与前一段重叠');
});
it.each([['outside-shot', -0.5], ['past-end', 3.5], ['unchanged', 0], ['nan', Number.NaN]])('rejects %s without touching the plan or audit', (_, start) => {
  const original = plan(), before = structuredClone(original);
  expect(() => moveExecutionBeat(original, move({ start }), targets())).toThrow();
  expect(original).toEqual(before);
});
it.each([['missing-shot', move({ shotId: 'nope' })], ['missing-actor', move({ targetId: 'nope' })], ['fractional-index', move({ beatIndex: 1.5 })],
  ['blank-reason', move({ reason: '   ' })], ['long-reason', move({ reason: 'x'.repeat(1001) })]])('rejects %s without editing input', (_, input) => {
  const original = plan(), before = structuredClone(original);
  expect(() => moveExecutionBeat(original, input, targets())).toThrow();
  expect(original).toEqual(before);
});
it('keeps an authored source window through the move rather than silently dropping it', () => {
  const original = plan();
  original.shots[0].execution!.actors![0].beats[0].timing = { sourceIn: .25, rate: 1.5 };
  const result = moveExecutionBeat(original, move({ start: .75 }), targets());
  const beat = result.shots[0].execution!.actors![0].beats[0];
  expect(beat).toMatchObject({ start: .75, end: 1.75, timing: { sourceIn: .25, rate: 1.5 } });
  expect(JSON.parse(result.diagnostics.at(-1)!).timing).toEqual({ sourceIn: .25, rate: 1.5 });
});