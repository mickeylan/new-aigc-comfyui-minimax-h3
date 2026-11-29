import * as THREE from 'three';
import type { ScriptShot } from './scriptShotPlan';
import type { ShotSceneEntry } from './shotNavigation';
import type { CoverageCandidate } from './previsCoverage';

/** Pixel-level subject visibility (D follow-up): every measurement is a real render into an
 * offscreen target followed by a mask readback. It answers "how many rasterised pixels of this
 * subject survive the depth test against the other objects in this frame", which is neither a
 * perceptual approval nor a claim about frames that were not rendered. */
export type PixelSubjectVisibility = { subjectId: string; visiblePixels: number; blockedPixels: number; silhouettePixels: number; visibleRatio: number };
export type PixelVisibility = { policy: 'pixel-mask-occlusion-v1'; width: number; height: number; seconds: number;
  subjects: PixelSubjectVisibility[]; visuallyApproved: false; caveat: 'single-sample-depth-mask-not-perceptual-approval' };
export const MAX_PIXEL_SAMPLES = 640 * 360;
export const MAX_PIXEL_SUBJECTS = 32;

type Renderer = { setRenderTarget: (target: THREE.WebGLRenderTarget | null) => void; render: (scene: THREE.Scene, camera: THREE.Camera) => void;
  clear: (color?: boolean, depth?: boolean, stencil?: boolean) => void;
  readRenderTargetPixels: (target: THREE.WebGLRenderTarget, x: number, y: number, width: number, height: number, buffer: Uint8Array) => void;
  getRenderTarget: () => THREE.WebGLRenderTarget | null; setClearColor: (color: THREE.ColorRepresentation, alpha?: number) => void;
  getClearColor?: (target: THREE.Color) => THREE.Color; getClearAlpha?: () => number; autoClear: boolean };
export type PixelDeps = { renderer: Renderer; scene: THREE.Scene };

function subjectsOf(shot: ScriptShot, candidate: CoverageCandidate, entries: readonly ShotSceneEntry[]) {
  const ids = shot.execution?.actors?.map(actor => actor.targetId) ?? (shot.motion ? [shot.motion.targetId] : []);
  if (!ids.length || ids.length > MAX_PIXEL_SUBJECTS || new Set(ids).size !== ids.length) throw Error('主体数量或身份无效');
  if (JSON.stringify(candidate.subjects) !== JSON.stringify(ids)) throw Error('候选主体与镜头执行角色不一致');
  return ids.map(id => ({ subjectId: id, root: (() => {
    const entry = entries.find(item => item.id === id);
    if (!entry || entry.splat) throw Error('主体缺失或为不支持的泼溅');
    for (let node: THREE.Object3D | null = entry.object; node; node = node.parent) if (!node.visible) throw Error('主体或祖先隐藏');
    return entry.object;
  })() }));
}

/** Mask passes paint pure channel colours, so a channel threshold stays independent of tone mapping. */
function countChannel(data: Uint8Array, channel: 0 | 1, threshold = 96): number {
  let count = 0;
  for (let index = 0; index + channel < data.length; index += 4) if (data[index + channel] > threshold) count++;
  return count;
}

/** Per subject: isolated silhouette, other-object depth, then isolated visible mask preserving
 * that depth. Caller supplies the shared sampler pose; this module never animates. */
export function probePixelVisibility(shot: ScriptShot, candidate: CoverageCandidate, entries: readonly ShotSceneEntry[],
  pose: (seconds: number) => void, deps: PixelDeps, options: { width?: number; height?: number; seconds?: number } = {}): PixelVisibility {
  const width = Math.round(options.width ?? 320), height = Math.round(options.height ?? 180);
  if (!Number.isFinite(width) || !Number.isFinite(height) || width < 1 || height < 1) throw Error('像素采样尺寸无效');
  if (width * height > MAX_PIXEL_SAMPLES) throw Error(`像素采样超过 ${MAX_PIXEL_SAMPLES} 像素上限，请降低分辨率`);
  const seconds = options.seconds ?? shot.start;
  if (!(seconds >= shot.start - 1e-6 && seconds <= shot.end + 1e-6)) throw Error('像素采样时刻不在本镜区间内');
  const subjects = subjectsOf(shot, candidate, entries);
  pose(seconds);
  const camera = new THREE.PerspectiveCamera(candidate.camera.fov, width / height, 0.1, 5000);
  camera.position.set(...candidate.camera.position);
  camera.lookAt(new THREE.Vector3(...candidate.camera.target));
  camera.updateMatrixWorld(true);
  const { renderer, scene } = deps;
  const previousTarget = renderer.getRenderTarget();
  const target = new THREE.WebGLRenderTarget(width, height, { depthBuffer: true, stencilBuffer: false });
  const buffer = new Uint8Array(width * height * 4);
  const red = new THREE.MeshBasicMaterial({ color: 0xff0000, side: THREE.DoubleSide, depthTest: true, depthFunc: THREE.LessEqualDepth, depthWrite: true, toneMapped: false, fog: false });
  const black = new THREE.MeshBasicMaterial({ color: 0x000000, side: THREE.DoubleSide, depthWrite: true, toneMapped: false, fog: false });
  const previousOverride = scene.overrideMaterial, previousAutoClear = renderer.autoClear;
  const background = scene.background, fog = scene.fog;
  const clearColor = renderer.getClearColor?.(new THREE.Color()).clone(), clearAlpha = renderer.getClearAlpha?.();
  const visibility = new Map<THREE.Object3D, boolean>();
  scene.traverse(node => visibility.set(node, node.visible));
  for (const subject of subjects) subject.root.traverse(node => visibility.set(node, node.visible));
  const restoreVisibility = () => visibility.forEach((visible, node) => { node.visible = visible; });
  const isolate = (root: THREE.Object3D) => {
    restoreVisibility();
    const subtree = new Set<THREE.Object3D>(); root.traverse(node => subtree.add(node));
    for (const [node] of visibility) {
      const drawable = node as THREE.Mesh & { isLine?: boolean; isPoints?: boolean; isSprite?: boolean };
      if (!subtree.has(node) && (drawable.isMesh || drawable.isLine || drawable.isPoints || drawable.isSprite)) node.visible = false;
    }
    subjects.forEach(subject => { if (subject.root !== root) subject.root.visible = false; });
  };
  try {
    renderer.autoClear = false; scene.background = null; scene.fog = null;
    renderer.setClearColor(0x000000, 1);
    renderer.setRenderTarget(target);
    const result: PixelSubjectVisibility[] = [];
    for (const subject of subjects) {
      isolate(subject.root);
      scene.overrideMaterial = red;
      renderer.clear(true, true, false);
      renderer.render(scene, camera);
      renderer.readRenderTargetPixels(target, 0, 0, width, height, buffer);
      const silhouettePixels = countChannel(buffer, 0);
      restoreVisibility(); subject.root.visible = false;
      scene.overrideMaterial = black;
      renderer.clear(true, true, false);
      renderer.render(scene, camera);
      isolate(subject.root);
      scene.overrideMaterial = red;
      renderer.clear(true, false, false); // Colour only: retain the other-object depth.
      renderer.render(scene, camera);
      renderer.readRenderTargetPixels(target, 0, 0, width, height, buffer);
      const visiblePixels = Math.min(silhouettePixels, countChannel(buffer, 0));
      const blockedPixels = silhouettePixels - visiblePixels;
      result.push({ subjectId: subject.subjectId, visiblePixels, blockedPixels, silhouettePixels,
        visibleRatio: silhouettePixels ? Math.round(visiblePixels / silhouettePixels * 1e4) / 1e4 : 0 });
    }
    return { policy: 'pixel-mask-occlusion-v1', width, height, seconds, subjects: result, visuallyApproved: false, caveat: 'single-sample-depth-mask-not-perceptual-approval' };
  } finally {
    restoreVisibility(); scene.background = background; scene.fog = fog;
    scene.overrideMaterial = previousOverride;
    renderer.autoClear = previousAutoClear;
    if (clearColor) renderer.setClearColor(clearColor, clearAlpha);
    renderer.setRenderTarget(previousTarget);
    red.dispose(); black.dispose(); target.dispose();
  }
}