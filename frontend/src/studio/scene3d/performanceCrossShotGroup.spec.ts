import { expect, it } from 'vitest';
import { beatsInRect, moveExecutionBeatGroupAcrossShots } from './performanceCorrection';
import { validateScriptShotPlan, type ScriptShotMotionTarget, type ScriptShotPlan } from './scriptShotPlan';
const clip = { index: 0, name: 'walk', duration: 6 };
const beat = (start: number, end: number, from: [number, number], to: [number, number]) => ({ start, end, from: { x: from[0], z: from[1] }, to: { x: to[0], z: to[1] }, yaw: 0,
  animation: clip });
const plan = (): ScriptShotPlan => validateScriptShotPlan({ version: 1, sceneId: 's', heading: '', location: '', sourceFingerprint: 'src', sceneFingerprint: 'rev',
  diagnostics: [], action: [], shots: [
    { id: 's1', order: 1, start: 0, end: 4, camera: null, dialogue: [], execution: { version: 1, actors: [
      { targetId: 'a', targetName: 'A', beats: [beat(0, 1, [0, 0], [1, 0]), beat(1, 2, [1, 0], [2, 0]), beat(2, 4, [2, 0], [3, 0])] },
      { targetId: 'b', targetName: 'B', beats: [beat(0, 2, [5, 5], [5, 6]), beat(2, 4, [5, 6], [5, 7])] }] } },
    { id: 's2', order: 2, start: 4, end: 8, camera: null, dialogue: [], execution: { version: 1, actors: [
      { targetId: 'a', targetName: 'A', beats: [beat(0, 1, [3, 0], [3, 1])] },
      { targetId: 'b', targetName: 'B', beats: [beat(0, 4, [5, 7], [5, 8])] }] } }] });
const targets: ScriptShotMotionTarget[] = [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }, { id: 'b', name: 'b', visible: true, locked: false, animations: [clip] }];
it('moves a contiguous group across shots keeping internal offsets', () => {
  const source = plan();
  const result = moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 1, toIndex: 2, start: 1, reason: '整组后移',
    from: { x: 3, z: 1 }, to: { x: 3, z: 2 } }, targets);
  const s1 = result.shots[0].execution!.actors[0], s2 = result.shots[1].execution!.actors[0];
  expect(s1.beats.map(b => [b.start, b.end])).toEqual([[0, 1]]);
  expect(s2.beats.map(b => [b.start, b.end])).toEqual([[0, 1], [1, 2], [2, 4]]);
  expect(s2.beats[1].from).toEqual({ x: 3, z: 1 });
  expect(s2.beats[2].to).toEqual({ x: 3, z: 2 });
  expect(s2.beats[1].to).toEqual({ x: 2, z: 0 });
  const record = JSON.parse(result.diagnostics.at(-1)!);
  expect(record).toMatchObject({ operation: 'move-beat-group-cross-shot', fromIndex: 1, toIndex: 2, groupSize: 2, reason: '整组后移', sourceBeatsLeft: 1 });
  expect(source.shots[0].execution!.actors[0].beats).toHaveLength(3);
});
it('refuses a group that does not fit, overlaps, or empties the source track', () => {
  const source = plan();
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 0, toIndex: 2, start: 0, reason: 'x' }, targets))
    .toThrow('整组搬运会清空轨道');
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 0, toIndex: 1, start: 3, reason: 'x', from: { x: 3, z: 0 }, to: { x: 4, z: 0 } }, targets))
    .toThrow('目标镜放不下该组');
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 0, toIndex: 1, start: 0.5, reason: 'x', from: { x: 3, z: 0 }, to: { x: 4, z: 0 } }, targets))
    .toThrow('目标镜同角色已有重叠段');
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 1, toIndex: 1, start: 2, reason: 'x' }, targets))
    .toThrow('目标镜姿态不连续');
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's2', targetId: 'a', fromIndex: 1, toIndex: 2, start: 2, reason: ' ' }, targets))
    .toThrow('请填写1–1000字人工整组搬运理由');
  expect(() => moveExecutionBeatGroupAcrossShots(source, { fromShotId: 's1', toShotId: 's1', targetId: 'a', fromIndex: 1, toIndex: 1, start: 0, reason: 'x' }, targets))
    .toThrow('须选择两个不同的现有镜头');
});
it('selects beats across every track inside a rectangle and never edits', () => {
  const source = plan(), shot = source.shots[0];
  expect(beatsInRect(shot, { startSec: 0.5, endSec: 1.5, trackFrom: 0, trackTo: 1 })).toEqual([{ targetId: 'a', beatIndex: 0 }, { targetId: 'a', beatIndex: 1 }, { targetId: 'b', beatIndex: 0 }]);
  expect(beatsInRect(shot, { startSec: 2.5, endSec: 3, trackFrom: 0, trackTo: 1 })).toEqual([{ targetId: 'a', beatIndex: 2 }, { targetId: 'b', beatIndex: 1 }]);
  expect(beatsInRect(shot, { startSec: 0.5, endSec: 1.5, trackFrom: 1, trackTo: 1 })).toEqual([{ targetId: 'b', beatIndex: 0 }]);
  expect(beatsInRect(shot, { startSec: 9, endSec: 10, trackFrom: 0, trackTo: 1 })).toEqual([]);
  expect(source.shots[0].execution!.actors[0].beats).toHaveLength(3);
});