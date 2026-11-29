import * as THREE from 'three';
import { expect, it, vi } from 'vitest';
import { MAX_PIXEL_SAMPLES, probePixelVisibility } from './previsPixelVisibility';
import { validateScriptShotPlan } from './scriptShotPlan';
import type { ShotSceneEntry } from './shotNavigation';
const shot = () => validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [],
  shots: [{ id: 'one', order: 1, start: 0, end: 2, camera: { position: [0, 2, 5], target: [0, 1, 0], fov: 40 }, dialogue: [], execution: { version: 1, actors: [
    { targetId: 'a', targetName: '甲', beats: [{ start: 0, end: 2, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: { index: 0, name: 'idle', duration: 2 } }] },
    { targetId: 'b', targetName: '乙', beats: [{ start: 0, end: 2, from: { x: 1, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: { index: 0, name: 'idle', duration: 2 } }] }] } }] }).shots[0];
const candidate = { camera: { position: [0, 2, 5], target: [0, 1, 0], fov: 40 } as NonNullable<ReturnType<typeof shot>['camera']>, axisRisk: 'on-axis' as const, frustumContainsBounds: true, occlusionTested: false as const, subjects: ['a', 'b'] };
const entries = (): ShotSceneEntry[] => [
  { id: 'a', name: '甲', object: new THREE.Group() },
  { id: 'b', name: '乙', object: new THREE.Group() },
  { id: 'wall', name: '墙', object: new THREE.Group() },
];
/** Fake renderer: first readback is the isolated red silhouette, second the depth-tested red visibility. */
function fakeRenderer(frames: Record<string, [{ green: number; red: number }, { green: number; red: number }]>) {
  const calls = { order: [] as string[], targets: [] as unknown[] };
  let subject = -1, pass = 0;
  const renderer = {
    autoClear: true,
    setRenderTarget: vi.fn((target: unknown) => { calls.order.push('setRenderTarget'); calls.targets.push(target); }),
    getRenderTarget: vi.fn(() => null),
    setClearColor: vi.fn(),
    clear: vi.fn(() => { calls.order.push('clear'); }),
    render: vi.fn(() => {
      const mesh = (renderer as any).sceneOverrideColor;
      if (mesh === undefined) return;
    }),
    readRenderTargetPixels: vi.fn((_target: unknown, _x: number, _y: number, _w: number, _h: number, buffer: Uint8Array) => {
      const ids = Object.keys(frames);
      buffer.fill(0);
      const spec = frames[ids[subject]]![pass]!;
      for (let index = 0; index < spec.green; index++) buffer[index * 4 + 1] = 255;
      for (let index = 0; index < spec.red; index++) buffer[(spec.green + index) * 4] = 255;
      pass++;
      if (pass === 2) { pass = 0; subject++; }
    }),
  };
  return { renderer, calls, reset: () => { subject = 0; pass = 0; } };
}
it('measures per-subject visible and blocked pixels from real render passes', () => {
  const { renderer, reset } = fakeRenderer({ a: [{ green: 0, red: 120 }, { green: 0, red: 90 }], b: [{ green: 0, red: 10 }, { green: 0, red: 10 }] });
  reset();
  const scene = new THREE.Scene();
  const result = probePixelVisibility(shot(), candidate, entries(), () => {}, { renderer: renderer as never, scene }, { width: 20, height: 10 });
  expect(result.policy).toBe('pixel-mask-occlusion-v1');
  expect(result.visuallyApproved).toBe(false);
  expect(result.caveat).toBe('single-sample-depth-mask-not-perceptual-approval');
  expect(result.subjects).toEqual([
    { subjectId: 'a', visiblePixels: 90, blockedPixels: 30, silhouettePixels: 120, visibleRatio: 0.75 },
    { subjectId: 'b', visiblePixels: 10, blockedPixels: 0, silhouettePixels: 10, visibleRatio: 1 }]);
  // silhouette + other-object depth + visible mask per subject; caller target restored
  expect(renderer.render).toHaveBeenCalledTimes(6);
  expect(renderer.readRenderTargetPixels).toHaveBeenCalledTimes(4);
  expect(renderer.getRenderTarget).toHaveBeenCalled();
  expect(renderer.setRenderTarget).toHaveBeenLastCalledWith(null);
  expect(scene.overrideMaterial).toBeNull();
  expect(result.subjects.every(subject => subject.visiblePixels + subject.blockedPixels === subject.silhouettePixels)).toBe(true);
});
it('hides only the measured subject for its depth pass so other subjects can occlude it, then restores visibility', () => {
  const entriesList = entries();
  const seen: boolean[][] = [];
  const { renderer, reset } = fakeRenderer({ a: [{ green: 0, red: 1 }, { green: 0, red: 1 }], b: [{ green: 0, red: 1 }, { green: 0, red: 1 }] });
  reset();
  renderer.render = vi.fn(() => { seen.push(entriesList.map(entry => entry.object.visible)); }) as never;
  probePixelVisibility(shot(), candidate, entriesList, seconds => { expect(seconds).toBe(0); }, { renderer: renderer as never, scene: new THREE.Scene() }, { width: 8, height: 8 });
  expect(seen[1]).toEqual([false, true, true]);
  expect(seen[4]).toEqual([true, false, true]);
  expect(entriesList.map(entry => entry.object.visible)).toEqual([true, true, true]);
});
it.each([
  ['too many pixels', { width: 1920, height: 1080 }, '像素采样超过'],
  ['bad size', { width: 0, height: 10 }, '像素采样尺寸无效'],
  ['time outside the shot', { seconds: 9 }, '像素采样时刻不在本镜区间内'],
])('rejects %s', (_name, options, message) => {
  const { renderer, reset } = fakeRenderer({ a: [{ green: 0, red: 0 }, { green: 0, red: 0 }], b: [{ green: 0, red: 0 }, { green: 0, red: 0 }] });
  reset();
  expect(() => probePixelVisibility(shot(), candidate, entries(), () => {}, { renderer: renderer as never, scene: new THREE.Scene() }, options as never)).toThrow(message);
  expect(MAX_PIXEL_SAMPLES).toBe(230400);
});
it('refuses a candidate whose subjects do not match the shot actors', () => {
  const { renderer } = fakeRenderer({ a: [{ green: 0, red: 0 }, { green: 0, red: 0 }] });
  expect(() => probePixelVisibility(shot(), { ...candidate, subjects: ['a'] }, entries(), () => {}, { renderer: renderer as never, scene: new THREE.Scene() })).toThrow('候选主体与镜头执行角色不一致');
  const hidden = entries(); hidden[0]!.object.visible = false;
  expect(() => probePixelVisibility(shot(), candidate, hidden, () => {}, { renderer: renderer as never, scene: new THREE.Scene() })).toThrow('隐藏');
  expect(() => probePixelVisibility(shot(), candidate, [], () => {}, { renderer: renderer as never, scene: new THREE.Scene() })).toThrow('主体缺失');
});