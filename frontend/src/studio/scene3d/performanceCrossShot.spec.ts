import { expect, it } from 'vitest';
import { moveExecutionBeatAcrossShots } from './performanceCorrection';
import { validateScriptShotPlan, type ScriptShotMotionTarget, type ScriptShotPlan } from './scriptShotPlan';
const clip = { index: 0, name: 'walk', duration: 6 };
const targets: ScriptShotMotionTarget[] = [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }];
const beat = (start: number, end: number, from: [number, number], to: [number, number]) =>
  ({ start, end, from: { x: from[0], z: from[1] }, to: { x: to[0], z: to[1] }, yaw: 0, animation: clip });
function plan(): ScriptShotPlan {
  return validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', action: [], diagnostics: [],
    shots: [
      { id: 's1', order: 1, start: 0, end: 4, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: null,
        execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [beat(0, 1, [0, 0], [1, 0]), beat(1, 2, [1, 0], [2, 0])] }] } },
      { id: 's2', order: 2, start: 4, end: 8, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: null,
        execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [beat(0, 1, [9, 9], [9, 9])] }] } }] });
}
const asks = (over: Record<string, unknown> = {}) => ({ fromShotId: 's1', toShotId: 's2', targetId: 'a', beatIndex: 1, start: 1, reason: '把第二段挪到下一镜前置', ...over }) as any;
const spans = (source: ScriptShotPlan, id = 's1') => source.shots.find(shot => shot.id === id)!.execution!.actors![0].beats.map(item => [item.start, item.end]);
const audit = (source: ScriptShotPlan) => source.diagnostics.map(text => JSON.parse(text)).at(-1);
it('relocates a beat when the author supplies poses that join both sides', () => {
  const source = plan(), result = moveExecutionBeatAcrossShots(source, asks({ from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets);
  expect(spans(result, 's1')).toEqual([[0, 1]]);
  expect(spans(result, 's2')).toEqual([[0, 1], [1, 2]]);
  const moved = result.shots[1].execution!.actors![0].beats[1];
  expect(moved).toMatchObject({ start: 1, end: 2, from: { x: 9, z: 9 }, to: { x: 9, z: 9 }, animation: clip });
  expect(audit(result)).toMatchObject({ operation: 'move-beat-cross-shot', fromShotId: 's1', toShotId: 's2', targetId: 'a', beatIndex: 1,
    reason: '把第二段挪到下一镜前置', sourceBeatsLeft: 1, destinationBeats: 2 });
  expect(source).toEqual(plan());
});
it('refuses to invent staging when the poses do not join, naming the side', () => {
  const source = plan(), before = structuredClone(source);
  expect(() => moveExecutionBeatAcrossShots(source, asks(), targets)).toThrow('目标镜姿态不连续');
  const joined = plan();
  joined.shots[1].execution!.actors![0].beats[0] = beat(0, .5, [9, 9], [9, 9]);
  expect(() => moveExecutionBeatAcrossShots(joined, asks({ start: .5 }), targets)).toThrow('上一段终点(9, 9)与下一段起点(1, 0)不衔接');
  expect(source).toEqual(before);
});
it('rejects a target shot that cannot hold the span or already overlaps it', () => {
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ start: 7.5, from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets)).toThrow('目标镜放不下该段');
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ start: -1, from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets)).toThrow('目标镜放不下该段');
  const crowded = plan();
  crowded.shots[1].execution!.actors![0].beats.push(beat(1.5, 2.5, [9, 9], [9, 9]));
  expect(() => moveExecutionBeatAcrossShots(crowded, asks({ from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets)).toThrow('目标镜同角色已有重叠段');
});
it('rejects same-shot, missing actor, a one-beat source track and bad input', () => {
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ toShotId: 's1' }), targets)).toThrow('两个不同的现有镜头');
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ targetId: 'z' }), targets)).toThrow('都须已有该角色的执行轨道');
  const single = plan();
  single.shots[0].execution!.actors![0].beats.splice(0, 1);
  expect(() => moveExecutionBeatAcrossShots(single, asks({ beatIndex: 0, from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets)).toThrow('跨镜移动会清空轨道');
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ start: Number.NaN }), targets)).toThrow('目标镜内的新起点秒');
  expect(() => moveExecutionBeatAcrossShots(plan(), asks({ reason: ' ' }), targets)).toThrow('1–1000字人工跨镜移动理由');
});
it('rejects when removing the beat leaves the source track disjoint', () => {
  const three = validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', action: [], diagnostics: [],
    shots: [
      { id: 's1', order: 1, start: 0, end: 4, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: null,
        execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [beat(0, 1, [0, 0], [1, 0]), beat(1, 2, [1, 0], [2, 0]), beat(2, 3, [2, 0], [3, 0])] }] } },
      { id: 's2', order: 2, start: 4, end: 8, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: null,
        execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [beat(0, 1, [9, 9], [9, 9])] }] } }] });
  expect(() => moveExecutionBeatAcrossShots(three, asks({ from: { x: 9, z: 9 }, to: { x: 9, z: 9 } }), targets)).toThrow('源镜删段后姿态不连续');
});
