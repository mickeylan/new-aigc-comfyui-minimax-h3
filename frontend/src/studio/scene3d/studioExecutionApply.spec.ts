// @vitest-environment jsdom
import { webcrypto } from 'node:crypto';
import { AnimationClip, Bone, Box3, Group, Mesh, PerspectiveCamera, Vector3, VectorKeyframeTrack, type Object3D } from 'three';
import { createRiggedPerson } from './toonflow/riggedPerson';
import { createCharacterAnimationClipFor } from './toonflow/characterAnimations';
import { createScriptShotSampler } from './scriptShotSampler';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { snapshotDirectorSource } from './directorSource';
import { applyStudioExecution, preflightStudioExecution, type StudioExecutionApplyPort, type StudioExecutionCommit } from './studioExecutionApply';
import { catalogAssets } from './toonflow/assetCatalog';
import { disposeObject } from './toonflow/sceneResources';
import { createRecipeArchive, restoreRecipeObject } from './proceduralArchive';
import { captureStudioExecutionContext, type StudioExecutionContext } from './studioExecutionContext';
beforeEach(() => vi.stubGlobal('crypto', webcrypto));
afterEach(() => vi.unstubAllGlobals());
async function fixture() {
  const scene = { id: 2, project_id: 1, title: '空院', location: '院落', content: '院中一堵墙。', director_source_stale: false };
  const shots = [{ id: 9, scene_id: 2, order: 1, duration: 3, camera_movement: '固定', action_timeline: [] }];
  const reviewed = await snapshotDirectorSource(1, scene, shots);
  const asset = catalogAssets[0]!;
  const context: StudioExecutionContext = { revision: 'resources', assets: [{ id: `catalog:${asset.id}`, name: asset.name, clips: [] }], objects: [] };
  const plan = { source_hash: 'hash', context_revision: context.revision, objects: [{ id: 'planned-wall', name: '导演摆放素材', asset_id: context.assets[0].id, position: [3, 1, -2], rotation: [0, 0.73, 0], scale: [1, 1.2, 1] }], bindings: [], shots: [{ shot_id: 9, duration: 3, camera: { position: [1, 2, 5], target: [0, 1, 0], fov: 45 }, motion: null, evidence: ['院中一堵墙。'], assumptions: ['位置是导演补充'], blockers: [] }], assumptions: [], blockers: [] };
  const commit = vi.fn<(batch: StudioExecutionCommit) => void>();
  const port: StudioExecutionApplyPort = { readSource: vi.fn(async () => ({ source_hash: 'hash', source: { scene, shots } })), captureContext: vi.fn(async () => structuredClone(context)), fingerprint: () => 'editor-baseline', isCurrent: () => true, commit };
  return { scene, shots, reviewed, context, plan, port, commit, run: () => applyStudioExecution(plan, reviewed, port) };
}

it('preflights with fresh source and resource reads without publishing even catalog additions', async () => {
  const f = await fixture(); const before = JSON.stringify(f.plan);
  await preflightStudioExecution(f.plan, f.reviewed, f.port);
  expect(f.port.readSource).toHaveBeenCalledTimes(2);
  expect(f.port.captureContext).toHaveBeenCalledTimes(2);
  expect(f.commit).not.toHaveBeenCalled(); expect(JSON.stringify(f.plan)).toBe(before);
});
it('preflight rejects blockers, late resource/source changes and invalidated selection without commit', async () => {
  for (const mode of ['blocker', 'resource', 'source', 'selection']) {
    const f = await fixture();
    if (mode === 'blocker') f.plan.blockers = ['missing motion'];
    if (mode === 'resource') vi.mocked(f.port.captureContext).mockResolvedValueOnce(f.context).mockResolvedValueOnce({ ...f.context, revision: 'changed' });
    if (mode === 'source') vi.mocked(f.port.readSource).mockResolvedValueOnce({ source_hash: 'hash', source: { scene: f.scene, shots: f.shots } }).mockResolvedValueOnce({ source_hash: 'changed', source: { scene: f.scene, shots: f.shots } });
    if (mode === 'selection') f.port.isCurrent = () => false;
    await expect(preflightStudioExecution(f.plan, f.reviewed, f.port)).rejects.toThrow(mode === 'blocker' ? 'missing motion' : '已变化');
    expect(f.commit).not.toHaveBeenCalled();
  }
});

it('passes a mixed director draft through actual application into shared skeletal and camera playback across cuts', async () => {
  // Explicit technical character/action, not a story identity or semantic approval.
  const actor = new Group(); actor.add(createRiggedPerson('#6688bb'));
  actor.animations = [createCharacterAnimationClipFor(actor, 'cc0Walk')];
  const entries = [{ id: 'technical-actor', name: '技术演员（非剧情角色）', object: actor }];
  const context = await captureStudioExecutionContext(entries);
  const scene = { id: 2, project_id: 1, title: '技术执行闭环', location: '平地', content: '技术演员向前行走。', characters: '技术演员', director_source_stale: false };
  const shots = [0, 1].map(i => ({ id: 9 + i, scene_id: 2, order: i + 1, duration: 2, camera_movement: '推近', performance: '技术行走', action_timeline: [] }));
  const reviewed = await snapshotDirectorSource(1, scene, shots);
  const asset = catalogAssets[0]!;
  const clip = actor.animations[0];
  const plan = {
    source_hash: 'technical-source', context_revision: context.revision,
    objects: [{ id: 'technical-set', name: '远处技术布景', asset_id: `catalog:${asset.id}`, position: [30, 0, 30], rotation: [0, .3, 0], scale: [1, 1, 1] }],
    bindings: [{ character: '技术演员', object_id: entries[0].id }], assumptions: ['人工技术动作，不声明剧情语义'], blockers: [],
    shots: shots.map((shot, i) => ({ shot_id: shot.id, duration: 2, camera: null, motion: null, evidence: ['技术演员向前行走。'], assumptions: [], blockers: [],
      execution: { version: 1, camera: { keys: [{ at: 0, position: [4, 3, 6], target: [i, 1, 0], fov: 45 }, { at: 2, position: [4, 3, 4], target: [i + 1, 1, 0], fov: 40 }] },
        actors: [{ targetId: entries[0].id, targetName: entries[0].name, beats: [{ start: 0, end: 2, from: { x: i, z: 0 }, to: { x: i + 1, z: 0 }, yaw: 0, animation: { index: 0, name: clip.name, duration: clip.duration } }] }] },
    })),
  };
  const pose = () => { const result: number[][] = []; actor.traverse(node => { if ((node as Bone).isBone) result.push([...node.position, ...node.quaternion, ...node.scale]); }); return result; };
  const baseline = pose();
  const commit = vi.fn<(batch: StudioExecutionCommit) => void>();
  const result = await applyStudioExecution(plan, reviewed, {
    readSource: async () => ({ source_hash: 'technical-source', source: { scene, shots } }),
    captureContext: () => captureStudioExecutionContext(entries), fingerprint: () => 'technical-baseline', isCurrent: () => true, commit,
  });
  expect(commit).toHaveBeenCalledTimes(1);
  const batch = commit.mock.calls[0][0];
  expect(batch.updates).toEqual([]); expect(batch.additions).toHaveLength(1);
  expect(actor.position.toArray()).toEqual([0, 0, 0]); expect(pose()).toEqual(baseline);
  const camera = new PerspectiveCamera(60); camera.position.set(8, 7, 9);
  const controls = { target: new Vector3(0, 2, 0), enabled: true, enableDamping: true, update() {} };
  const sampler = createScriptShotSampler(result, { camera, controls, entries: () => [...entries, ...batch.additions], environment: null });
  const samples: number[][][] = [];
  try {
    [0, .5, 1, 3, .5].forEach((seconds, index) => {
      sampler.sampleAt(seconds);
      expect(actor.position.x).toBeCloseTo([0, .25, .5, 1.5, .25][index], 9);
      samples.push(pose());
    });
    expect(samples[0]).toHaveLength(24);
    expect(samples[1]).not.toEqual(samples[0]); expect(samples[4]).toEqual(samples[1]);
    expect(camera.position.z).toBeCloseTo(5.5, 9); expect(camera.fov).toBeCloseTo(43.75, 9);
    expect(controls.target.x).toBeCloseTo(.25, 9);
    expect(batch.additions[0].object.position.toArray()).toEqual([30, 0, 30]);
  } finally { sampler.stop(); batch.additions.forEach(entry => disposeObject(entry.object)); disposeObject(actor); }
  expect(actor.position.toArray()).toEqual([0, 0, 0]); expect(pose()).toEqual(baseline);
  expect(camera.position.toArray()).toEqual([8, 7, 9]); expect(camera.fov).toBe(60);
  expect(controls.target.toArray()).toEqual([0, 2, 0]);
});

it.each(['unchanged', 'after-review', 'during-staging'])('checks actual clip content at the application boundary: %s', async timing => {
  const f = await fixture();
  const root = new Group(), bone = new Bone(); bone.name = 'hips'; root.add(bone);
  const track = new VectorKeyframeTrack('hips.position', [0, 2], [0, 0, 0, 0, 1, 0]);
  const clip = new AnimationClip('authored', 2, [track]); root.animations = [clip];
  const entries = [{ id: 'actor', name: 'resource-only fixture', object: root }];
  const reviewedContext = await captureStudioExecutionContext(entries);
  f.plan.context_revision = reviewedContext.revision;
  // Force real content hashing at both production resource boundaries; no mocked revision.
  let captures = 0;
  f.port.captureContext = async () => {
    if (++captures === 2 && timing === 'during-staging') track.values[4] = 7;
    return captureStudioExecutionContext(entries);
  };
  if (timing === 'after-review') track.values[4] = 7;
  if (timing === 'unchanged') {
    await f.run();
    expect(f.commit).toHaveBeenCalledTimes(1); expect(captures).toBe(2);
    f.commit.mock.calls[0][0].additions.forEach(entry => disposeObject(entry.object));
  } else {
    await expect(f.run()).rejects.toThrow(/资源|变化/);
    expect(f.commit).not.toHaveBeenCalled();
    expect(captures).toBe(timing === 'after-review' ? 1 : 2);
  }
  expect(root.animations[0]).toBe(clip); expect(clip.name).toBe('authored'); expect(clip.duration).toBe(2);
  expect(root.position.toArray()).toEqual([0, 0, 0]); expect(bone.position.toArray()).toEqual([0, 0, 0]);
});

it('stages real editable geometry, publishes once with exact transforms, and rebuilds through unchanged recipe archive', async () => {
  const f = await fixture(); const result = await f.run();
  expect(f.commit).toHaveBeenCalledTimes(1); expect(f.port.readSource).toHaveBeenCalledTimes(2); expect(f.port.captureContext).toHaveBeenCalledTimes(2);
  const batch = f.commit.mock.calls[0][0]; expect(batch.updates).toEqual([]);
  const object = batch.additions[0].object; let restored: Object3D | undefined;
  try {
    expect(result.shots[0].id).toBe('director-shot:9'); expect(object.position.toArray()).toEqual([3, 1, -2]); expect(object.rotation.y).toBe(0.73);
    expect(object.scale.toArray()).toEqual([1, 1.2, 1]); expect(new Box3().setFromObject(object).isEmpty()).toBe(false);
    const { archive, references } = createRecipeArchive(batch.additions); expect(references.size).toBe(1);
    restored = restoreRecipeObject(JSON.parse(JSON.stringify(archive)), references.get('planned-wall')!);
    restored.position.copy(object.position); restored.quaternion.copy(object.quaternion); restored.scale.copy(object.scale);
    expect(new Box3().setFromObject(restored).min.distanceTo(new Box3().setFromObject(object).min)).toBeLessThan(1e-6);
    expect(JSON.parse(result.diagnostics[1]).executionPlan.assumptions).toEqual([]);
  } finally { disposeObject(object); if (restored) disposeObject(restored); }
});

it('does not publish if source or resources change during staging or selection is cancelled', async () => {
  for (const failure of ['source', 'resource', 'cancel', 'fingerprint']) {
    const f = await fixture(); let checks = 0;
    if (failure === 'source') f.port.readSource = vi.fn().mockResolvedValueOnce({ source_hash: 'hash', source: { scene: f.scene, shots: f.shots } }).mockResolvedValueOnce({ source_hash: 'changed', source: { scene: f.scene, shots: f.shots } });
    if (failure === 'resource') f.port.captureContext = vi.fn().mockResolvedValueOnce(f.context).mockResolvedValueOnce({ ...f.context, revision: 'changed' });
    if (failure === 'cancel') f.port.isCurrent = () => ++checks < 7;
    if (failure === 'fingerprint') f.port.fingerprint = () => ++checks < 7 ? 'editor-baseline' : 'new-editor';
    await expect(f.run()).rejects.toThrow('变化'); expect(f.commit).not.toHaveBeenCalled();
  }
});

it('refuses blocked drafts before materializing or publishing any geometry', async () => {
  const f = await fixture(); f.plan.blockers.push('缺少动作资源');
  await expect(f.run()).rejects.toThrow('缺少动作资源'); expect(f.commit).not.toHaveBeenCalled(); expect(f.port.readSource).toHaveBeenCalledTimes(1);
});

it('rejects a forged client-only asset even if its metadata appears in submitted context', async () => {
  const f = await fixture(); f.plan.objects[0].asset_id = 'catalog:not-real'; f.context.assets.push({ id: 'catalog:not-real', name: '伪造', clips: [] });
  await expect(f.run()).rejects.toThrow('真实目录'); expect(f.commit).not.toHaveBeenCalled();
});

it('cleans staged geometry if atomic editor commit refuses publication', async () => {
  const f = await fixture(); let disposed = 0; let meshes = 0;
  f.port.commit = batch => {
    batch.additions.forEach(entry => entry.object.traverse(node => { if ((node as Mesh).isMesh) { meshes++; (node as Mesh).geometry.addEventListener('dispose', () => disposed++); } }));
    throw Error('编辑器拒绝提交');
  };
  await expect(f.run()).rejects.toThrow('编辑器拒绝提交'); expect(meshes).toBeGreaterThan(0); expect(disposed).toBeGreaterThan(0);
});

function requirementReview(f: Awaited<ReturnType<typeof fixture>>) {
  return { version: 1, sourceRevision: f.reviewed.revision, sourceContent: f.scene.content,
    entities: [{ id: 'wall', label: '墙', count: 1, objectIds: ['planned-wall'], basis: { kind: 'fact', start: 0, end: f.scene.content.length, quote: f.scene.content } }], relations: [], unresolved: [] };
}
it('attaches human-reviewed original requirements to the published shot plan without changing model contracts', async () => {
  const f = await fixture(), review = requirementReview(f);
  const result = await applyStudioExecution(f.plan, f.reviewed, f.port, review);
  try {
    expect(result.sceneRequirements).toEqual(review);
    expect(f.commit.mock.calls[0][0].shotPlan.sceneRequirements).toEqual(review);
    const loaded = JSON.parse(JSON.stringify(result)); expect(loaded.sceneRequirements.entities[0].basis.quote).toBe(f.scene.content);
    result.sceneRequirements!.entities[0].label = 'edited'; expect(review.entities[0].label).toBe('墙');
  } finally { f.commit.mock.calls[0][0].additions.forEach(e => disposeObject(e.object)); }
});
it('rejects requirements from another source or unresolved mapping before geometry publication', async () => {
  for (const change of [
    (r: any) => r.sourceRevision = 'stale',
    (r: any) => r.sourceContent = '另一场次',
    (r: any) => r.entities[0].objectIds = ['not-in-context'],
    (r: any) => r.unresolved.push('小路尚未连通'),
  ]) {
    const f = await fixture(), review = requirementReview(f); change(review);
    await expect(applyStudioExecution(f.plan, f.reviewed, f.port, review)).rejects.toThrow(); expect(f.commit).not.toHaveBeenCalled();
  }
});
it('checks reviewed shots and content again instead of accepting a different current scene', async () => {
  const f = await fixture(); f.shots[0].duration = 4;
  await expect(f.run()).rejects.toThrow('来源已变化'); expect(f.commit).not.toHaveBeenCalled();
});
