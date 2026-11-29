import * as THREE from 'three';
import { expect, it, vi } from 'vitest';
import { diagnosePosedSubjects, sweepPosedSubjects } from './previsPosedOcclusion';
import type { ScriptShot } from './scriptShotPlan';
import type { CoverageCandidate } from './previsCoverage';
const shot = { start: 0, end: 2, execution: { actors: [{ targetId: 'back', beats: [] }, { targetId: 'front', beats: [] }] } } as unknown as ScriptShot;
const candidate = { subjects: ['back', 'front'], camera: { position: [0, 1, 10], target: [0, 1, 0], fov: 50 } } as unknown as CoverageCandidate;
function rig() {
  const geometry = new THREE.BoxGeometry(1, 2, 1), count = geometry.attributes.position.count;
  geometry.setAttribute('skinIndex', new THREE.Uint16BufferAttribute(new Uint16Array(count * 4), 4));
  const weights = new Float32Array(count * 4); for (let i = 0; i < count; i++) weights[i * 4] = 1;
  geometry.setAttribute('skinWeight', new THREE.Float32BufferAttribute(weights, 4));
  const mesh = new THREE.SkinnedMesh(geometry, new THREE.MeshBasicMaterial()), bone = new THREE.Bone();
  mesh.add(bone); mesh.bind(new THREE.Skeleton([bone])); return { mesh, bone };
}
function fixture() {
  const back = new THREE.Mesh(new THREE.BoxGeometry(1, 2, 1)); back.position.set(0, 1, 0);
  const { mesh: front, bone } = rig();
  front.position.set(0, 1, 4); bone.position.set(8, 0, 0);
  // Only a short middle window puts the front subject on the camera-to-back rays.
  const sampleAt = vi.fn((seconds: number) => { bone.position.x = seconds >= .45 && seconds <= .6 ? 0 : 8; front.updateMatrixWorld(true); });
  const stop = vi.fn();
  const entries = [{ id: 'back', name: 'back', object: back }, { id: 'front', name: 'front', object: front }];
  return { back, front, bone, entries, sampleAt, stop, make: () => ({ sampleAt, stop }) };
}
it('finds a brief obstruction that the three-instant diagnosis steps over', () => {
  const f = fixture();
  const instants = diagnosePosedSubjects(shot, [candidate], f.entries, f.make)[0];
  expect(instants.frames.every(frame => frame.blockedRays === 0)).toBe(true);
  const sweep = sweepPosedSubjects(shot, [candidate], f.entries, f.make, .25)[0];
  expect(sweep.policy).toBe('posed-subject-aabb-sweep-v1'); expect(sweep.continuity).toBe('discrete-sweep-between-samples-unknown');
  expect(sweep.sampledFrames).toBe(sweep.frames.length);
  expect(sweep.blockedFrames).toBeGreaterThan(0);
  expect(sweep.firstBlockedSecond).not.toBeNull();
  expect(sweep.frames.filter(frame => frame.blockedRays > 0).map(frame => frame.blockers.join())).toContain('front');
  expect(sweep.frames.filter(frame => frame.blockedRays === 0).length).toBeGreaterThan(0);
});
it('keeps the authored beat boundaries and is deterministic across runs', () => {
  const f = fixture(), times = () => f.sampleAt.mock.calls.map(call => call[0]);
  const first = sweepPosedSubjects(shot, [candidate], f.entries, f.make, .5)[0];
  const sampled = times();
  expect(sampled).toEqual([...new Set(sampled)].sort((a, b) => a - b));
  expect(Math.max(...sampled)).toBeLessThan(2);
  f.sampleAt.mockClear();
  const second = sweepPosedSubjects(shot, [candidate], f.entries, f.make, .5)[0];
  expect(second).toEqual(first);
});
it('rejects an over-budget or out-of-range interval and always stops the sampler', () => {
  const f = fixture();
  const long = { ...shot, end: 20 } as ScriptShot;
  expect(() => sweepPosedSubjects(long, [candidate], f.entries, f.make, .05)).toThrow('60帧');
  expect(() => sweepPosedSubjects(shot, [candidate], f.entries, f.make, .01)).toThrow('0.05–2秒');
  expect(() => sweepPosedSubjects(shot, [candidate], f.entries, f.make, 3)).toThrow('0.05–2秒');
  sweepPosedSubjects(shot, [candidate], f.entries, f.make, .5);
  expect(f.stop).toHaveBeenCalled();
});
it('reports no blocked frame honestly when nothing is between camera and subject', () => {
  const f = fixture(); f.front.position.x = 9;
  const sweep = sweepPosedSubjects(shot, [candidate], f.entries, f.make, .5)[0];
  expect(sweep.blockedFrames).toBe(0); expect(sweep.firstBlockedSecond).toBeNull();
  expect(sweep.frames.every(frame => frame.blockedRays === 0)).toBe(true);
});