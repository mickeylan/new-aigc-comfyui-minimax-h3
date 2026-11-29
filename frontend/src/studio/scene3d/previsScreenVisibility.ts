import * as THREE from 'three';
import type { ScriptShot } from './scriptShotPlan';
import type { ShotSceneEntry } from './shotNavigation';
import type { CoverageCandidate } from './previsCoverage';
export type ScreenSubjectVisibility = { subjectId: string; samples: number; hits: number; visible: number; blocked: number; visibleRatio: number };
export type ScreenVisibilityFrame = { seconds: number; subjects: ScreenSubjectVisibility[] };
/** Screen-space grid sampling of subject AABBs. This is ray sampling through a square
 * NDC grid, NOT rendered pixels: no rasterisation, no materials, no texture alpha. */
export type ScreenVisibility = { policy: 'screen-grid-aabb-v1'; visuallyApproved: false; grid: number; aspect: number;
  frames: ScreenVisibilityFrame[]; caveat: 'square-ndc-sampling-not-pixels' };
const MAX_GRID = 32, MAX_SAMPLES = 4096, MAX_SUBJECTS = 32;

function subjectsOf(shot: ScriptShot, candidate: CoverageCandidate, entries: readonly ShotSceneEntry[]) {
  const ids = shot.execution?.actors?.map(actor => actor.targetId) ?? (shot.motion ? [shot.motion.targetId] : []);
  if (!ids.length || ids.length > MAX_SUBJECTS || new Set(ids).size !== ids.length) throw Error('主体数量或身份无效');
  if (JSON.stringify(candidate.subjects) !== JSON.stringify(ids)) throw Error('候选主体与镜头执行角色不一致');
  return ids.map(id => ({ id, root: (() => {
    const entry = entries.find(item => item.id === id);
    if (!entry || entry.splat) throw Error('主体缺失或为不支持的泼溅');
    for (let node: THREE.Object3D | null = entry.object; node; node = node.parent) if (!node.visible) throw Error('主体或祖先隐藏');
    return entry.object;
  })() }));
}

function boxOf(root: THREE.Object3D) {
  root.updateWorldMatrix(true, true);
  const box = new THREE.Box3(), vertex = new THREE.Vector3();
  let meshes = 0;
  root.traverse(node => {
    const mesh = node as THREE.Mesh;
    if (!mesh.isMesh || (mesh as THREE.InstancedMesh).isInstancedMesh) return;
    meshes++;
    const count = mesh.geometry.attributes.position?.count ?? 0;
    if (!count) return;
    for (let i = 0; i < count; i++) { mesh.getVertexPosition(i, vertex).applyMatrix4(mesh.matrixWorld); if (vertex.toArray().every(Number.isFinite)) box.expandByPoint(vertex); }
  });
  if (!meshes) throw Error('主体无可测网格');
  if (box.isEmpty()) throw Error('主体采样包围体为空');
  return box;
}

/** Per-instant screen-grid visibility share. Reports a sampled ratio, never an optical
 * or pixel-accurate result; a clean ratio is not proof of no occlusion. */
export function probeScreenVisibility(shot: ScriptShot, candidate: CoverageCandidate, entries: readonly ShotSceneEntry[],
  makeSampler: () => { sampleAt(seconds: number): unknown; stop(): void }, options: { grid?: number; aspect?: number } = {}): ScreenVisibility {
  const grid = options.grid ?? 8, aspect = options.aspect ?? 1;
  if (!Number.isSafeInteger(grid) || grid < 2 || grid > MAX_GRID) throw Error(`屏幕栅格须为2–${MAX_GRID}的整数`);
  if (!Number.isFinite(aspect) || aspect < .2 || aspect > 5) throw Error('画幅比例无效');
  if (grid * grid > MAX_SAMPLES) throw Error('屏幕采样超过4096预算');
  const length = shot.end - shot.start;
  if (!Number.isFinite(shot.start) || shot.start < 0 || !Number.isFinite(length) || length <= 0) throw Error('镜头区间无效');
  const subjects = subjectsOf(shot, candidate, entries), ids = subjects.map(subject => subject.id), roots = subjects.map(subject => subject.root);
  const times = [...new Set([shot.start, shot.start + length / 2, shot.end - Math.min(1 / 24, length / 2)])];
  const camera = new THREE.PerspectiveCamera(candidate.camera.fov, aspect, .1, 5000);
  camera.position.set(...candidate.camera.position);
  camera.lookAt(new THREE.Vector3(...candidate.camera.target));
  camera.updateMatrixWorld(true);
  const ray = new THREE.Raycaster(), ndc = new THREE.Vector2(), hit = new THREE.Vector3();
  const frames: ScreenVisibilityFrame[] = [];
  const sampler = makeSampler();
  try {
    for (const seconds of times) {
      sampler.sampleAt(seconds);
      const boxes = roots.map(boxOf);
      const per = ids.map(id => ({ subjectId: id, samples: 0, hits: 0, visible: 0, blocked: 0, visibleRatio: 0 }));
      for (let iy = 0; iy < grid; iy++) for (let ix = 0; ix < grid; ix++) {
        ndc.set((ix + .5) / grid * 2 - 1, (iy + .5) / grid * 2 - 1);
        ray.setFromCamera(ndc, camera);
        let nearest = -1, nearestDistance = Infinity;
        boxes.forEach((box, index) => {
          if (!ray.ray.intersectBox(box, hit)) return;
          const distance = hit.distanceTo(ray.ray.origin);
          if (distance < nearestDistance) { nearestDistance = distance; nearest = index; }
        });
        boxes.forEach((box, index) => {
          if (!ray.ray.intersectBox(box, hit)) return;
          per[index].samples++; per[index].hits++;
          if (index === nearest) per[index].visible++; else per[index].blocked++;
        });
      }
      for (const subject of per) subject.visibleRatio = subject.hits ? Math.round(subject.visible / subject.hits * 1000) / 1000 : 0;
      frames.push({ seconds, subjects: per });
    }
    return { policy: 'screen-grid-aabb-v1', visuallyApproved: false, grid, aspect, frames, caveat: 'square-ndc-sampling-not-pixels' };
  } finally { sampler.stop(); }
}