import { expect, it } from 'vitest';
import { moveExecutionBeatGroup } from './performanceCorrection';
import { validateScriptShotPlan, type ScriptShotPlan, type ScriptShotMotionTarget } from './scriptShotPlan';
const clip = { index: 0, name: 'rest', duration: 6 };
const targets = (): ScriptShotMotionTarget[] => [{ id: 'a', name: 'a', visible: true, locked: false, animations: [structuredClone(clip)] },
  { id: 'b', name: 'b', visible: true, locked: false, animations: [structuredClone(clip)] }];
function plan(): ScriptShotPlan {
  return validateScriptShotPlan({ version: 1, sceneId: 'scene', heading: '整组平移', location: '平地', sourceFingerprint: 'source', sceneFingerprint: 'review', action: [], diagnostics: [],
    shots: [{ id: 's0', order: 1, start: 0, end: 10, camera: { position: [0, 3, 8], target: [0, 1, 0], fov: 45 }, motion: null, dialogue: [],
      execution: { version: 1, actors: [
        { targetId: 'a', targetName: 'a', beats: [[0, 1], [2, 3], [4, 5], [5.5, 6.5]].map(([start, end]) => ({ start, end, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: structuredClone(clip) })) },
        { targetId: 'b', targetName: 'b', beats: [{ start: 0, end: 10, from: { x: 3, z: 0 }, to: { x: 3, z: 0 }, yaw: 0, animation: structuredClone(clip) }] }] } }] });
}
const group = (over: Record<string, unknown> = {}) => ({ shotId: 's0', targetId: 'a', fromIndex: 1, toIndex: 2, delta: .4, reason: '整组延后半秒，需重看接触', ...over }) as any;
it('shifts one contiguous run by the same delta and keeps clips, durations, root endpoints and the other actor', () => {
  const original = plan(), before = structuredClone(original), result = moveExecutionBeatGroup(original, group(), targets());
  expect(original).toEqual(before);
  const beats = result.shots[0].execution!.actors![0].beats;
  expect(beats.map(b => [b.start, b.end])).toEqual([[0, 1], [2.4, 3.4], [4.4, 5.4], [5.5, 6.5]]);
  expect(beats.map(b => b.from)).toEqual(before.shots[0].execution!.actors![0].beats.map(b => b.from));
  expect(result.shots[0].execution!.actors![1]).toEqual(before.shots[0].execution!.actors![1]);
  expect(JSON.parse(result.diagnostics.at(-1)!)).toMatchObject({ operation: 'move-beat-group', fromIndex: 1, toIndex: 2, delta: .4,
    previousBeats: [{ start: 2, end: 3 }, { start: 4, end: 5 }], replacementBeats: [{ start: 2.4, end: 3.4 }, { start: 4.4, end: 5.4 }], reason: '整组延后半秒，需重看接触' });
});
it('rejects a group that would leave the shot or collide with the beats outside the run', () => {
  const original = plan(), before = structuredClone(original);
  expect(() => moveExecutionBeatGroup(original, group({ delta: -1.2 }), targets())).toThrow('与前一段重叠');
  expect(() => moveExecutionBeatGroup(original, group({ delta: 1.2 }), targets())).toThrow('与后一段重叠');
  expect(() => moveExecutionBeatGroup(original, group({ fromIndex: 0, toIndex: 3, delta: 4 }), targets())).toThrow('超出镜头终点');
  expect(() => moveExecutionBeatGroup(original, group({ fromIndex: 0, toIndex: 0, delta: -.5 }), targets())).toThrow('超出镜头起点');
  expect(original).toEqual(before);
});
it('moves a whole actor run to either shot edge exactly', () => {
  const full = moveExecutionBeatGroup(plan(), group({ fromIndex: 0, toIndex: 3, delta: 3.5 }), targets());
  expect(full.shots[0].execution!.actors![0].beats.map(b => b.end)).toEqual([4.5, 6.5, 8.5, 10]);
  expect(() => moveExecutionBeatGroup(plan(), group({ fromIndex: 0, toIndex: 3, delta: 3.6 }), targets())).toThrow('超出镜头终点');
});
it.each([['fractional', { fromIndex: .5 }], ['reversed range', { fromIndex: 2, toIndex: 1 }], ['past last', { toIndex: 4 }],
  ['negative index', { fromIndex: -1 }], ['zero delta', { delta: 0 }], ['nan delta', { delta: Number.NaN }], ['blank reason', { reason: ' ' }], ['long reason', { reason: 'x'.repeat(1001) }]])(
  'rejects %s without touching the plan', (_, over) => {
    const original = plan(), before = structuredClone(original);
    expect(() => moveExecutionBeatGroup(original, group(over), targets())).toThrow();
    expect(original).toEqual(before);
  });
it('keeps each moved beat source window and records it once in the audit', () => {
  const original = plan();
  original.shots[0].execution!.actors![0].beats[1].timing = { sourceIn: .5, rate: 1 };
  const result = moveExecutionBeatGroup(original, group(), targets());
  const beats = result.shots[0].execution!.actors![0].beats;
  expect(beats[1].timing).toEqual({ sourceIn: .5, rate: 1 }); expect(beats[2].timing).toBeUndefined();
  expect(JSON.parse(result.diagnostics.at(-1)!).timing).toEqual([{ sourceIn: .5, rate: 1 }, null]);
});