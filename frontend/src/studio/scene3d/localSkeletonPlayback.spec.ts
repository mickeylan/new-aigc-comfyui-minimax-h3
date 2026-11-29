import { expect, it } from 'vitest';
import * as THREE from 'three';
import { clone } from 'three/examples/jsm/utils/SkeletonUtils.js';
import { createRiggedPerson } from './toonflow/riggedPerson';
import { createCharacterAnimationClipFor } from './toonflow/characterAnimations';
import { saveAnimationClips, restoreAnimationClips, saveMoveAnimation } from './animationPreview';
import { createScriptShotSampler } from './scriptShotSampler';
import type { ScriptShotPlan } from './scriptShotPlan';

it('samples the real local 24-bone clip after resource restoration, across cuts and out-of-order seeks, then restores every bone', () => {
  // Technical resource fixture only; not a named story character or semantic action acceptance.
  const source = new THREE.Group(); source.add(createRiggedPerson('#6688bb'));
  source.animations = [createCharacterAnimationClipFor(source, 'cc0Walk')];
  const saved = JSON.parse(JSON.stringify(saveAnimationClips(source)));
  const root = clone(source); root.animations = restoreAnimationClips(root, saved);
  const ref = saveMoveAnimation(root.animations, 0)!;
  const pose = () => {
    const result: number[][] = [];
    root.traverse(n => { if ((n as THREE.Bone).isBone) result.push([...n.position, ...n.quaternion, ...n.scale]); });
    return result;
  };
  const baseline = pose();
  const camera = new THREE.PerspectiveCamera(); camera.position.set(8, 7, 9);
  const cameraBaseline = camera.position.toArray();
  const controls = { target: new THREE.Vector3(), enabled: true, enableDamping: true, update() {} };
  const entries = [{ id: 'rig', name: 'technical rig', object: root }];
  const shot = (id: string, start: number, x: number) => ({
    id, order: start / 2 + 1, start, end: start + 2,
    camera: { position: [4, 3, 6], target: [0, 1, 0], fov: 45 }, dialogue: [],
    execution: { version: 1, actors: [{ targetId: 'rig', targetName: 'technical rig', beats: [{
      start: 0, end: 2, from: { x, z: 0 }, to: { x: x + 1, z: 0 }, yaw: 0, animation: ref,
    }] }] },
  });
  const plan = { version: 1, sceneId: 'technical', heading: 'technical', location: 'flat', sourceFingerprint: 'technical', sceneFingerprint: 'technical', diagnostics: [], action: [], shots: [shot('s1', 0, 0), shot('s2', 2, 1)] } as ScriptShotPlan;
  const sampler = createScriptShotSampler(plan, { camera, controls, entries: () => entries, environment: null });
  const samples: number[][][] = [];
  try {
    [0, .5, 1, 3, .5].forEach((seconds, i) => {
      sampler.sampleAt(seconds);
      expect(root.position.x).toBeCloseTo([0, .25, .5, 1.5, .25][i], 9);
      samples.push(pose());
    });
    expect(samples[0]).toHaveLength(24);
    expect(root.animations[0].tracks).toHaveLength(24);
    expect(Math.max(...samples[0].flatMap((a, i) => a.map((v, j) => Math.abs(v - samples[1][i][j]))))).toBeGreaterThan(1e-4);
    expect(samples[4]).toEqual(samples[1]);
  } finally { sampler.stop(); }
  expect(pose()).toEqual(baseline);
  expect(root.position.toArray()).toEqual([0, 0, 0]);
  expect(camera.position.toArray()).toEqual(cameraBaseline);
  expect(controls.enabled).toBe(true);
  expect(saveAnimationClips(root)).toEqual(saved);
});
