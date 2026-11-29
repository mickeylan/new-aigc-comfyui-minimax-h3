import { describe, expect, it } from 'vitest';
import { moveExecutionBeatRanges, type ExecutionBeatRangeMove } from './performanceCorrection';
import { validateScriptShotPlan, type ScriptShotMotionTarget, type ScriptShotPlan } from './scriptShotPlan';
const clip = (index: number, name: string) => ({ index, name, duration: 6 });
const targets: ScriptShotMotionTarget[] = [
  { id: 'a', name: 'a', visible: true, locked: false, animations: [clip(0, 'walk'), clip(1, 'run')] },
  { id: 'b', name: 'b', visible: true, locked: false, animations: [clip(0, 'wave')] }];
function plan(): ScriptShotPlan {
  const beat = (start: number, end: number, animation: { index: number; name: string; duration: number }, x = 0) =>
    ({ start, end, from: { x, z: 0 }, to: { x, z: 0 }, yaw: 0, animation });
  return validateScriptShotPlan({ version: 1, sceneId: 'scene', heading: '多段平移', location: '平地', sourceFingerprint: 'src', sceneFingerprint: 'rev', action: [], diagnostics: [],
    shots: [{ id: 'shot', order: 1, start: 0, end: 10, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: null,
      execution: { version: 1, actors: [
        { targetId: 'a', targetName: 'a', beats: [beat(0, 1, clip(0, 'walk')), beat(2, 3, clip(1, 'run')), beat(4, 5, clip(0, 'walk')), beat(6, 7, clip(1, 'run'))] },
        { targetId: 'b', targetName: 'b', beats: [beat(1, 2, clip(0, 'wave'), 4), beat(5, 6, clip(0, 'wave'), 4)] }] } }] });
}
const spans = (source: ScriptShotPlan, targetId = 'a') => source.shots[0].execution!.actors.find(actor => actor.targetId === targetId)!.beats.map(beat => [beat.start, beat.end]);
const audit = (source: ScriptShotPlan) => source.diagnostics.map(text => JSON.parse(text)).filter(entry => entry.operation === 'move-beat-ranges');
const move = (ranges: ExecutionBeatRangeMove['ranges'], reason = '两处一起提前，重看接触'): ExecutionBeatRangeMove => ({ shotId: 'shot', ranges, reason });
describe('multi-range beat shift', () => {
  it('shifts a non-contiguous pair on one role and keeps the untouched gap beats', () => {
    const next = moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }, { targetId: 'a', fromIndex: 2, toIndex: 2, delta: .5 }]), targets);
    expect(spans(next)).toEqual([[.5, 1.5], [2, 3], [4.5, 5.5], [6, 7]]);
    expect(spans(next, 'b')).toEqual([[1, 2], [5, 6]]);
    expect(next.shots[0].camera).toEqual(plan().shots[0].camera);
    const [record] = audit(next);
    expect(record).toMatchObject({ operation: 'move-beat-ranges', shotId: 'shot', reason: '两处一起提前，重看接触' });
    expect(record.ranges.map((range: any) => [range.targetId, range.fromIndex, range.toIndex, range.delta]))
      .toEqual([['a', 0, 0, .5], ['a', 2, 2, .5]]);
    expect(record.ranges[0].previousBeats).toEqual([{ start: 0, end: 1 }]);
    expect(record.ranges[0].replacementBeats).toEqual([{ start: .5, end: 1.5 }]);
  });
  it('moves different roles in one atomic step with opposite deltas', () => {
    const next = moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 3, toIndex: 3, delta: -1 }, { targetId: 'b', fromIndex: 0, toIndex: 1, delta: .5 }]), targets);
    expect(spans(next)).toEqual([[0, 1], [2, 3], [4, 5], [5, 6]]);
    expect(spans(next, 'b')).toEqual([[1.5, 2.5], [5.5, 6.5]]);
  });
  it('is atomic: a rejected second range leaves the plan byte-identical', () => {
    const source = plan(), before = structuredClone(source);
    expect(() => moveExecutionBeatRanges(source, move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }, { targetId: 'b', fromIndex: 1, toIndex: 1, delta: 5 }]), targets))
      .toThrow('整组平移后超出镜头终点');
    expect(source).toEqual(before);
  });
  it('rejects overlapping selections of the same beat and out-of-range indexes', () => {
    const errors = [
      [[{ targetId: 'a', fromIndex: 0, toIndex: 1, delta: .5 }, { targetId: 'a', fromIndex: 1, toIndex: 2, delta: .5 }], '同一动作段被重复选择'],
      [[{ targetId: 'a', fromIndex: 3, toIndex: 4, delta: .5 }], '整组平移须选择同一角色的连续段范围'],
      [[{ targetId: 'a', fromIndex: -1, toIndex: 0, delta: .5 }], '整组平移须选择同一角色的连续段范围'],
      [[{ targetId: 'z', fromIndex: 0, toIndex: 0, delta: .5 }], '所选执行角色已变化，请重新选择'],
    ] as const;
    for (const [ranges, message] of errors) expect(() => moveExecutionBeatRanges(plan(), move(ranges as any), targets)).toThrow(message);
  });
  it('rejects an empty list, too many ranges, zero net change, bad delta and bad reason', () => {
    expect(() => moveExecutionBeatRanges(plan(), move([]), targets)).toThrow('整组平移须包含1–8段范围');
    expect(() => moveExecutionBeatRanges(plan(), move(Array.from({ length: 9 }, () => ({ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }))), targets)).toThrow('整组平移须包含1–8段范围');
    expect(() => moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: 0 }, { targetId: 'b', fromIndex: 0, toIndex: 0, delta: 0 }]), targets)).toThrow('所有范围的平移量都未改变');
    expect(() => moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: Number.NaN }]), targets)).toThrow('整组平移量须为有限数');
    expect(() => moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }], '   '), targets)).toThrow('请填写1–1000字人工整组平移理由');
  });
  it('still works when only one of the ranges changes nothing', () => {
    const next = moveExecutionBeatRanges(plan(), move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }, { targetId: 'b', fromIndex: 0, toIndex: 0, delta: 0 }]), targets);
    expect(spans(next)).toEqual([[.5, 1.5], [2, 3], [4, 5], [6, 7]]);
    expect(spans(next, 'b')).toEqual([[1, 2], [5, 6]]);
  });
  it('does not mutate the input plan and appends the audit to existing diagnostics', () => {
    const source = plan();
    source.diagnostics.push('{"kind":"manual-performance-correction","operation":"move-beat","targetId":"a"}');
    const before = structuredClone(source);
    const next = moveExecutionBeatRanges(source, move([{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }]), targets);
    expect(source).toEqual(before); expect(next.diagnostics).toHaveLength(2);
    expect(next.diagnostics[0]).toBe(source.diagnostics[0]);
  });
});