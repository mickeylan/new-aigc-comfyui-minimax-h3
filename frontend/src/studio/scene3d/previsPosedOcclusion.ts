import * as THREE from 'three';
import type { ScriptShot } from './scriptShotPlan';
import type { ShotSceneEntry } from './shotNavigation';
import type { CoverageCandidate } from './previsCoverage';
export type PosedOcclusionFrame = { seconds: number; rays: number; blockedRays: number; blockers: string[] };
export type PosedOcclusion = { policy: 'posed-subject-aabb-v1'; visuallyApproved: false; frames: PosedOcclusionFrame[] };
export type PosedSweep = { policy: 'posed-subject-aabb-sweep-v1'; visuallyApproved: false; intervalSeconds: number; sampledFrames: number;
  blockedFrames: number; firstBlockedSecond: number | null; frames: PosedOcclusionFrame[];
  /** Sampling is discrete: a gap between two clean samples is NOT proof of no occlusion. */
  continuity: 'discrete-sweep-between-samples-unknown' };
const SWEEP_MAX_FRAMES = 60, SWEEP_VERTEX_BUDGET = 300000;
type Probe = { subjectIds: string[]; sampleBoxes(): THREE.Box3[]; vertices: number };

function assertInputs(shot: ScriptShot, candidates: readonly CoverageCandidate[], entries: readonly ShotSceneEntry[]) {
  const ids = shot.execution?.actors?.map(a => a.targetId) ?? (shot.motion ? [shot.motion.targetId] : []);
  if (!ids.length || ids.length > 32 || new Set(ids).size !== ids.length || entries.length > 128 || new Set(entries.map(e => e.id)).size !== entries.length) throw Error('主体或条目预算/身份无效');
  if (!candidates.length || candidates.length > 3 || candidates.some(c => JSON.stringify(c.subjects) !== JSON.stringify(ids) || !c.camera.position.every(Number.isFinite))) throw Error('候选主体或机位无效');
  const length = shot.end - shot.start;
  if (!Number.isFinite(shot.start) || shot.start < 0 || !Number.isFinite(length) || length <= 0) throw Error('镜头区间无效');
  return { ids, length };
}

function prepareProbe(ids: readonly string[], entries: readonly ShotSceneEntry[], frameBudget: number): Probe {
  let nodes = 0, vertices = 0;
  const subjects = ids.map(id => {
    const entry = entries.find(e => e.id === id);
    if (!entry || entry.splat) throw Error('主体缺失或为不支持的泼溅');
    for (let node: THREE.Object3D | null = entry.object; node; node = node.parent) if (!node.visible) throw Error('主体或祖先隐藏');
    const meshes: THREE.Mesh[] = [];
    entry.object.traverse(node => {
      if (++nodes > 2048) throw Error('主体节点超过2048预算');
      for (let parent: THREE.Object3D | null = node; parent; parent = parent.parent) if (!parent.visible) return;
      if ((node as THREE.InstancedMesh).isInstancedMesh) throw Error('不支持实例主体');
      if (!(node as THREE.Mesh).isMesh) { if (!['Group', 'Object3D', 'Bone'].includes(node.type)) throw Error('主体含不支持节点'); return; }
      const mesh = node as THREE.Mesh;
      if (mesh.getVertexPosition !== ((mesh as THREE.SkinnedMesh).isSkinnedMesh ? THREE.SkinnedMesh.prototype.getVertexPosition : THREE.Mesh.prototype.getVertexPosition)) throw Error('不支持自定义顶点方法');
      const count = mesh.geometry.attributes.position?.count ?? 0;
      vertices += count;
      if (!count || vertices > 100000 || vertices * frameBudget > SWEEP_VERTEX_BUDGET) throw Error('主体顶点预算超限或为空');
      meshes.push(mesh);
    });
    if (!meshes.length) throw Error('主体无可测网格');
    return { id, root: entry.object, meshes };
  });
  return { subjectIds: ids, vertices, sampleBoxes: () => subjects.map(subject => {
    subject.root.updateWorldMatrix(true, true);
    const box = new THREE.Box3(), vertex = new THREE.Vector3();
    for (const mesh of subject.meshes) for (let i = 0; i < mesh.geometry.attributes.position.count; i++) {
      mesh.getVertexPosition(i, vertex).applyMatrix4(mesh.matrixWorld);
      if (!vertex.toArray().every(Number.isFinite)) throw Error('主体采样顶点非有限');
      box.expandByPoint(vertex);
    }
    if (box.isEmpty()) throw Error('主体采样包围体为空');
    return box;
  }) };
}

function raysFor(candidate: CoverageCandidate, boxes: readonly THREE.Box3[], subjectIds: readonly string[], seconds: number): PosedOcclusionFrame {
  const origin = new THREE.Vector3(...candidate.camera.position), ray = new THREE.Ray(), hit = new THREE.Vector3();
  const frame: PosedOcclusionFrame = { seconds, rays: 0, blockedRays: 0, blockers: [] }, blockers = new Set<string>();
  boxes.forEach((box, target) => {
    const points = [box.getCenter(new THREE.Vector3())];
    for (const x of [box.min.x, box.max.x]) for (const y of [box.min.y, box.max.y]) for (const z of [box.min.z, box.max.z]) points.push(new THREE.Vector3(x, y, z));
    for (const point of points) {
      const direction = point.clone().sub(origin), distance = direction.length();
      if (distance <= 2e-5) throw Error('机位与采样点重合');
      ray.set(origin, direction.normalize()); let blocked = false;
      boxes.forEach((other, index) => {
        if (index === target) return;
        if (other.containsPoint(origin) || ray.intersectBox(other, hit) && hit.distanceTo(origin) < distance - 1e-5) { blocked = true; blockers.add(subjectIds[index]); }
      });
      frame.rays++; if (blocked) frame.blockedRays++;
    }
  });
  frame.blockers = [...blockers].sort();
  return frame;
}

/** Exact current CPU skin/morph vertices, conservative boxes, NOT optical visibility. */
export function diagnosePosedSubjects(shot: ScriptShot, candidates: readonly CoverageCandidate[], entries: readonly ShotSceneEntry[], makeSampler: () => { sampleAt(seconds: number): unknown; stop(): void }): PosedOcclusion[] {
  const { ids, length } = assertInputs(shot, candidates, entries);
  const times = [...new Set([shot.start, shot.start + length / 2, shot.end - Math.min(1 / 24, length / 2)])];
  const probe = prepareProbe(ids, entries, times.length);
  const output: PosedOcclusion[] = candidates.map(() => ({ policy: 'posed-subject-aabb-v1', visuallyApproved: false, frames: [] }));
  const sampler = makeSampler();
  try {
    for (const seconds of times) {
      sampler.sampleAt(seconds);
      const boxes = probe.sampleBoxes();
      candidates.forEach((candidate, c) => output[c].frames.push(raysFor(candidate, boxes, probe.subjectIds, seconds)));
    }
    return output;
  } finally { sampler.stop(); }
}

/** Even-interval sweep over the shot plus every beat boundary. Still discrete samples. */
export function sweepPosedSubjects(shot: ScriptShot, candidates: readonly CoverageCandidate[], entries: readonly ShotSceneEntry[],
  makeSampler: () => { sampleAt(seconds: number): unknown; stop(): void }, intervalSeconds = .25): PosedSweep[] {
  const { ids, length } = assertInputs(shot, candidates, entries);
  if (typeof intervalSeconds !== 'number' || !Number.isFinite(intervalSeconds) || intervalSeconds < .05 || intervalSeconds > 2) throw Error('扫掠间隔须在0.05–2秒');
  const times = new Set<number>();
  for (let seconds = shot.start; seconds < shot.end; seconds += intervalSeconds) times.add(Math.round(seconds * 1e6) / 1e6);
  times.add(shot.start);
  for (const actor of shot.execution?.actors ?? []) for (const beat of actor.beats) {
    if (shot.start + beat.start < shot.end) times.add(shot.start + beat.start);
    if (shot.start + beat.end < shot.end) times.add(shot.start + beat.end);
  }
  const sorted = [...times].sort((a, b) => a - b);
  if (!sorted.length || sorted.length > SWEEP_MAX_FRAMES) throw Error(`扫掠采样超过${SWEEP_MAX_FRAMES}帧预算，请放大间隔或拆分镜头；不会截断`);
  const probe = prepareProbe(ids, entries, sorted.length);
  const output: PosedSweep[] = candidates.map(() => ({ policy: 'posed-subject-aabb-sweep-v1', visuallyApproved: false, intervalSeconds,
    sampledFrames: 0, blockedFrames: 0, firstBlockedSecond: null, frames: [], continuity: 'discrete-sweep-between-samples-unknown' }));
  const sampler = makeSampler();
  try {
    for (const seconds of sorted) {
      sampler.sampleAt(seconds);
      const boxes = probe.sampleBoxes();
      candidates.forEach((candidate, c) => {
        const frame = raysFor(candidate, boxes, probe.subjectIds, seconds), result = output[c];
        result.frames.push(frame); result.sampledFrames++;
        if (frame.blockedRays > 0) { result.blockedFrames++; if (result.firstBlockedSecond === null) result.firstBlockedSecond = seconds; }
      });
    }
    return output;
  } finally { sampler.stop(); }
}