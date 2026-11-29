import * as THREE from 'three';
import { expect, it, vi } from 'vitest';
import { probeScreenVisibility } from './previsScreenVisibility';
import type { ScriptShot } from './scriptShotPlan';
import type { CoverageCandidate } from './previsCoverage';
const shot = { start: 0, end: 2, execution: { actors: [{ targetId: 'back', beats: [] }, { targetId: 'front', beats: [] }] } } as unknown as ScriptShot;
const candidate = (position: [number, number, number] = [0, 0, 10]) => ({ subjects: ['back', 'front'], camera: { position, target: [0, 0, 0], fov: 50 } }) as unknown as CoverageCandidate;
function fixture() {
  const back = new THREE.Mesh(new THREE.BoxGeometry(2, 2, 1)), front = new THREE.Mesh(new THREE.BoxGeometry(1, 1, 1));
  front.position.set(0, 0, 2);
  const entries = [{ id: 'back', name: 'back', object: back }, { id: 'front', name: 'front', object: front }];
  const sampleAt = vi.fn(), stop = vi.fn();
  return { back, front, entries, sampleAt, stop, make: () => ({ sampleAt, stop }) };
}
it('reports a sampled visible share per subject through a real NDC grid, not pixels', () => {
  const f = fixture(), result = probeScreenVisibility(shot, candidate(), f.entries, f.make, { grid: 16 });
  expect(f.sampleAt.mock.calls.map(call => call[0])).toEqual([0, 1, 2 - 1 / 24]);
  expect(f.stop).toHaveBeenCalledTimes(1);
  expect(result).toMatchObject({ policy: 'screen-grid-aabb-v1', visuallyApproved: false, grid: 16, caveat: 'square-ndc-sampling-not-pixels' });
  expect(result.frames).toHaveLength(3);
  const [back, front] = result.frames[0].subjects;
  expect(back.subjectId).toBe('back'); expect(front.subjectId).toBe('front');
  // The small front box sits inside the back box's screen footprint: every front hit is nearest.
  expect(front.hits).toBeGreaterThan(0); expect(front.blocked).toBe(0); expect(front.visibleRatio).toBe(1);
  // The back box is mostly blocked by the front box except at its rim.
  expect(back.blocked).toBeGreaterThan(0); expect(back.visible).toBeGreaterThan(0);
  expect(back.visibleRatio).toBe(.75); expect(back.hits).toBe(16);
  expect(back.visible + back.blocked).toBe(back.hits);
});
it('reports zero hits honestly when a subject is outside the sampled frustum', () => {
  const f = fixture(); f.front.position.set(40, 0, 2);
  const result = probeScreenVisibility(shot, candidate(), f.entries, f.make, { grid: 16 });
  const front = result.frames[0].subjects[1];
  expect(front).toEqual({ subjectId: 'front', samples: 0, hits: 0, visible: 0, blocked: 0, visibleRatio: 0 });
  expect(result.frames[0].subjects[0].hits).toBeGreaterThan(0);
});
it('is deterministic, keeps the aspect in the result and honours the sampler restore', () => {
  const f = fixture();
  const first = probeScreenVisibility(shot, candidate(), f.entries, f.make, { grid: 6, aspect: 16 / 9 });
  f.sampleAt.mockClear();
  const second = probeScreenVisibility(shot, candidate(), f.entries, f.make, { grid: 6, aspect: 16 / 9 });
  expect(second).toEqual(first); expect(first.aspect).toBeCloseTo(16 / 9);
  expect(f.stop).toHaveBeenCalledTimes(2);
});
it.each([['too small', { grid: 1 }], ['fractional', { grid: 4.5 }], ['too large', { grid: 33 }], ['bad aspect', { aspect: 9 }]])(
  'rejects %s grid options without sampling', (_, options) => {
    const f = fixture();
    expect(() => probeScreenVisibility(shot, candidate(), f.entries, f.make, options as any)).toThrow();
    expect(f.sampleAt).not.toHaveBeenCalled();
  });
it('rejects a candidate whose subjects do not match the shot actors', () => {
  const f = fixture(), wrong = { ...candidate(), subjects: ['back'] } as unknown as CoverageCandidate;
  expect(() => probeScreenVisibility(shot, wrong, f.entries, f.make)).toThrow('候选主体与镜头执行角色不一致');
  expect(f.sampleAt).not.toHaveBeenCalled();
});