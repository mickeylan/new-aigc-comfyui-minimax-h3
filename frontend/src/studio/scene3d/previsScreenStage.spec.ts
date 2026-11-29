import { readFileSync, existsSync } from 'node:fs';
import { resolve } from 'node:path';
import { execFileSync } from 'node:child_process';
import * as THREE from 'three';
import { expect, it, vi } from 'vitest';
import { validateScriptShotPlan } from './scriptShotPlan';
import { probeScreenVisibility } from './previsScreenVisibility';
import { createScriptShotSampler } from './scriptShotSampler';
import { sessionEvents } from './previsEvents';
import type { CoverageCandidate } from './previsCoverage';
const frontend = resolve(existsSync('src/studio/scene3d') ? '.' : 'frontend');
const stage = readFileSync(resolve(frontend, 'src/studio/scene3d/Scene3DStage.tsx'), 'utf8');
const marker = 'sampleScreen={', start = stage.indexOf(marker) + marker.length;
// 下一个 prop 可能是 capture/sampleScreen/apply 中任意一个；按最小位置截断，避免新增 prop 后切片失配。
const end = Math.min(...['} capture={', '} sampleScreen={', '} samplePixels={', '} apply={'].map(token => stage.indexOf(token, start)).filter(index => index > start));
if (end === Infinity) throw Error('Missing D5 callback end');
if (start < marker.length || end < start) throw Error('Missing production D5 callback');
const expression = stage.slice(start, end).replace("import('./previsScreenVisibility')", 'Promise.resolve(screenModule)').replace("import('./scriptShotSampler')", 'Promise.resolve(samplerModule)');
const code = execFileSync(process.execPath, ['-e', "process.stdout.write(require('esbuild').transformSync(require('fs').readFileSync(0,'utf8'),{loader:'ts'}).code)"], { cwd: frontend, input: `const callback=${expression};`, encoding: 'utf8' });
function fixture() {
  const object = new THREE.Mesh(new THREE.BoxGeometry(), new THREE.MeshBasicMaterial()), scene = new THREE.Scene(); scene.add(object);
  const entries = [{ id: 'p', name: 'p', object }], camera = new THREE.PerspectiveCamera(45, 1, .1, 100), controls = { target: new THREE.Vector3(), enabled: true, enableDamping: true, update: vi.fn() };
  camera.position.set(9, 3, 12);
  const plan = validateScriptShotPlan({ version: 1, sceneId: 's', heading: '', location: '', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [], shots: [{ id: 's', order: 1, start: 0, end: 2, dialogue: [], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, motion: { targetId: 'p', targetName: 'p', start: { x: 0, z: 0 }, end: { x: 1, z: 0 }, duration: 2 } }] });
  const make = vi.fn(createScriptShotSampler);
  const scope: any = { sessionEvents, sceneRef: { current: scene }, sceneEpochRef: { current: 0 }, executionUnavailableRef: { current: false }, designShotPlanRef: { current: plan }, fingerprintRef: { current: () => ({ full: () => 'rev' }) }, cameraRef: { current: camera }, controlsRef: { current: controls }, objectsRef: { current: entries }, environmentRef: { current: null }, motionBaselineRef: { current: new Map() }, frameRef: { current: '16:9' }, FRAME_VIDEO_SIZES: { '16:9': { width: 1920, height: 1080 } }, screenModule: { probeScreenVisibility }, samplerModule: { createScriptShotSampler: make } };
  const call = new Function('scope', `with(scope){${code};return callback;}`)(scope);
  const candidates = [{ subjects: ['p'], camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 } }] as CoverageCandidate[];
  return { scope, make, camera, plan, run: () => call('s', candidates, 'rev', plan) };
}
it('runs the production screen-grid callback with the real sampler, real aspect and restores the viewport', async () => {
  const f = fixture(), before = f.camera.position.toArray(), result = await f.run();
  expect(result).toHaveLength(1);
  expect(result[0]).toMatchObject({ policy: 'screen-grid-aabb-v1', grid: 8, caveat: 'square-ndc-sampling-not-pixels' });
  expect(result[0].aspect).toBeCloseTo(1920 / 1080);
  expect(result[0].frames).toHaveLength(3);
  expect(f.make).toHaveBeenCalledTimes(1); expect(f.camera.position.toArray()).toEqual(before);
});
it('rejects a busy viewport or epoch change across the lazy import before sampling', async () => {
  const busy = fixture(); busy.scope.executionUnavailableRef.current = true;
  await expect(busy.run()).rejects.toThrow('屏幕采样来源已失效'); expect(busy.make).not.toHaveBeenCalled();
  const stale = fixture(); const promise = stale.run(); stale.scope.sceneEpochRef.current++;
  await expect(promise).rejects.toThrow('屏幕采样来源已失效'); expect(stale.make).not.toHaveBeenCalled();
});