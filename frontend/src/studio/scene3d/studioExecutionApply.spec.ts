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
import { editExecutionObject } from './ExecutionObjectEditor';
import { editExecutionCamera } from './ExecutionCameraEditor';
import { reviseExecutionPathGroup } from './ExecutionPathEditor';
import { reviseExecutionInterval } from './ExecutionIntervalEditor';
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

it('applies explicit free beat retiming with finite clip window and seeks around held gaps without altering shot length or source',async()=>{
  const actor=new Group();actor.add(createRiggedPerson('#6688bb'));actor.animations=[createCharacterAnimationClipFor(actor,'cc0Walk')];const clip=actor.animations[0];
  const entries=[{id:'actor',name:'技术演员',object:actor}],context=await captureStudioExecutionContext(entries);
  const scene={id:2,project_id:1,title:'自由动作节奏',location:'平地',content:'甲行走。',characters:'甲',director_source_stale:false};
  const shots=[{id:9,scene_id:2,order:1,duration:2,camera_movement:'固定',performance:'行走',action_timeline:[]}],source=await snapshotDirectorSource(1,scene,shots);
  const execution={version:1,actors:[{targetId:'actor',targetName:'技术演员',beats:[{start:0,end:2,from:{x:0,z:0},to:{x:1,z:0},yaw:0,animation:{index:0,name:clip.name,duration:clip.duration},timing:{sourceIn:.1,rate:.5}}]}]};
  const revised=reviseExecutionInterval({execution,duration:2,shotId:9,source,actorIndex:0,beatIndex:0},'.25','1.75');
  const plan={source_hash:'hash',context_revision:context.revision,objects:[],bindings:[{character:'甲',object_id:'actor'}],assumptions:[],blockers:[],shots:[{shot_id:9,duration:2,camera:{position:[4,3,6],target:[0,1,0],fov:45},motion:null,evidence:['甲行走。'],assumptions:[],blockers:[],execution:revised}]};
  const commit=vi.fn(),port={readSource:async()=>({source_hash:'hash',source:{scene,shots}}),captureContext:()=>captureStudioExecutionContext(entries),fingerprint:()=>context.revision,isCurrent:()=>true,commit};
  await preflightStudioExecution(plan,source,port);expect(commit).not.toHaveBeenCalled();const result=await applyStudioExecution(plan,source,port);expect(commit).toHaveBeenCalledTimes(1);expect(result.shots[0].end).toBe(2);expect(shots[0].action_timeline).toEqual([]);expect(result.shots[0].execution!.actors![0].beats[0].timing).toEqual({sourceIn:.1,rate:.5});
  const camera=new PerspectiveCamera(60),controls={target:new Vector3(),enabled:true,enableDamping:true,update(){}},pose=()=>{const q:number[]=[];actor.traverse(n=>{if((n as Bone).isBone)q.push(...n.quaternion);});return q;},baseline=pose(),sampler=createScriptShotSampler(result,{camera,controls,entries:()=>entries,environment:null});const poses:number[][]=[];
  try {for(const [t,x]of [[0,0],[.25,0],[.5,1/6],[1.75,1],[2,1],[.5,1/6]]){sampler.sampleAt(t);expect(actor.position.x).toBeCloseTo(x,9);expect(camera.fov).toBe(45);poses.push(pose());}expect(poses[2]).not.toEqual(baseline);expect(poses[5]).toEqual(poses[2]);}
  finally{sampler.stop();disposeObject(actor);}expect(actor.position.toArray()).toEqual([0,0,0]);expect(pose()).toEqual(baseline);expect(camera.fov).toBe(60);
});
it('applies an inserted and retimed camera turn through real preflight and sampler without altering duration, and restores camera on stop',async()=>{
  const f=await fixture();f.plan.objects=[];f.shots[0].camera_movement='环绕后推进';const source=await snapshotDirectorSource(1,f.scene,f.shots);
  const tracked=editExecutionCamera(JSON.stringify(f.plan),source,'9','create',['3','2','3','0','1','0','40']);
  const inserted=editExecutionCamera(tracked,source,'9','insert:0',['5','3','4','0','1','0','50'],'1');
  const edited=JSON.parse(editExecutionCamera(inserted,source,'9','retime:1',[],'1.5'));
  expect(edited.shots[0].duration).toBe(3);expect(edited.shots[0].execution.camera.keys.map((k:any)=>k.at)).toEqual([0,1.5,3]);
  expect(JSON.parse(editExecutionCamera(JSON.stringify(edited),source,'9','delete:1',[]))).toEqual(JSON.parse(tracked));
  await preflightStudioExecution(edited,source,f.port);expect(f.commit).not.toHaveBeenCalled();const result=await applyStudioExecution(edited,source,f.port);expect(f.commit).toHaveBeenCalledTimes(1);
  const camera=new PerspectiveCamera(60);camera.position.set(8,7,9);const controls={target:new Vector3(2,1,0),enabled:true,enableDamping:true,update(){}};
  const sampler=createScriptShotSampler(result,{camera,controls,entries:()=>[],environment:null});
  try { for(const [t,x,y,z,fov]of [[.75,3,2.5,4.5,47.5],[1.5,5,3,4,50],[2.25,4,2.5,3.5,45],[.75,3,2.5,4.5,47.5]]){sampler.sampleAt(t);expect(camera.position.toArray()).toEqual([x,y,z]);expect(camera.fov).toBe(fov);expect(controls.target.toArray()).toEqual([0,1,0]);} }
  finally {sampler.stop();}
  expect(camera.position.toArray()).toEqual([8,7,9]);expect(camera.fov).toBe(60);expect(controls.target.toArray()).toEqual([2,1,0]);
});
it('keeps source timeline intervals after explicit waypoint synchronization through real preflight, apply and repeated skeletal seeking', async () => {
  const actor=new Group();actor.add(createRiggedPerson('#6688bb'));actor.animations=[createCharacterAnimationClipFor(actor,'cc0Walk')];
  const entries=[{id:'actor',name:'技术演员',object:actor}], context=await captureStudioExecutionContext(entries),clip=actor.animations[0];
  const scene={id:2,project_id:1,title:'多段技术走位',location:'平地',content:'甲前进再转向。',characters:'甲',director_source_stale:false};
  const shots=[{id:9,scene_id:2,order:1,duration:2,camera_movement:'固定',performance:'前进再转向',action_timeline:[
    {start:0,end:1,subject:'甲',action:'前进',state:'',camera:''},{start:1,end:2,subject:'甲',action:'转向',state:'',camera:''},
  ]}];
  const source=await snapshotDirectorSource(1,scene,shots);
  const execution={version:1,actors:[{targetId:'actor',targetName:'技术演员',beats:[0,1].map(i=>({start:i,end:i+1,sourceIndex:i,from:{x:i*.5,z:0},to:{x:(i+1)*.5,z:0},yaw:0,animation:{index:0,name:clip.name,duration:clip.duration},timing:{sourceIn:.1,rate:.5}}))}]};
  const revised=reviseExecutionPathGroup(execution,2,0,0,['0','0','2','1','0'],true);
  const plan={source_hash:'hash',context_revision:context.revision,objects:[],bindings:[{character:'甲',object_id:'actor'}],assumptions:[],blockers:[],shots:[{shot_id:9,duration:2,camera:{position:[4,3,6],target:[0,1,0],fov:45},motion:null,evidence:['甲前进再转向。'],assumptions:[],blockers:[],execution:revised}]};
  const commit=vi.fn();const port={readSource:async()=>({source_hash:'hash',source:{scene,shots}}),captureContext:()=>captureStudioExecutionContext(entries),fingerprint:()=>context.revision,isCurrent:()=>true,commit};
  await preflightStudioExecution(plan,source,port);expect(commit).not.toHaveBeenCalled();
  const applied=await applyStudioExecution(plan,source,port);expect(commit).toHaveBeenCalledTimes(1);
  expect(applied.shots[0].execution!.actors![0].beats.map(b=>[b.start,b.end,b.sourceIndex,b.timing])).toEqual([[0,1,0,{sourceIn:.1,rate:.5}],[1,2,1,{sourceIn:.1,rate:.5}]]);
  const camera=new PerspectiveCamera(60),controls={target:new Vector3(),enabled:true,enableDamping:true,update(){}};
  const pose=()=>{const q:number[]=[];actor.traverse(n=>{if((n as Bone).isBone)q.push(...n.quaternion);});return q;},baseline=pose();
  const sampler=createScriptShotSampler(applied,{camera,controls,entries:()=>entries,environment:null});const poses:number[][]=[];
  try { for(const [t,x,z] of [[.5,1,.5],[1,2,1],[1.5,1.5,.5],[.5,1,.5]]) {sampler.sampleAt(t);expect(actor.position.x).toBeCloseTo(x,9);expect(actor.position.z).toBeCloseTo(z,9);expect(camera.fov).toBe(45);poses.push(pose());}expect(poses[0]).not.toEqual(baseline);expect(poses[3]).toEqual(poses[0]); }
  finally {sampler.stop();disposeObject(actor);}
  expect(actor.position.toArray()).toEqual([0,0,0]);expect(pose()).toEqual(baseline);expect(camera.fov).toBe(60);
});
it('applies manually edited set additions and reuse transforms together with camera and skeletal action without publishing at preflight', async () => {
  const actor = new Group(); actor.add(createRiggedPerson('#6688bb')); actor.animations = [createCharacterAnimationClipFor(actor, 'cc0Walk')];
  const prop = new Group(); prop.position.set(10,0,10);
  const entries = [{ id: 'actor', name: '技术演员', object: actor }, { id: 'prop', name: '技术旧布景', object: prop }];
  const context = await captureStudioExecutionContext(entries);
  const scene = { id: 2, project_id: 1, title: '组合技术验收', location: '平地', content: '技术演员走过布景。', characters: '技术演员', director_source_stale: false };
  const shots = [{ id: 9, scene_id: 2, order: 1, duration: 2, camera_movement: '推进', performance: '行走', action_timeline: [] }];
  const reviewed = await snapshotDirectorSource(1, scene, shots), clip = actor.animations[0];
  const declaration = context.objects.find(o => o.id === 'prop')!;
  const plan = { source_hash: 'hash', context_revision: context.revision, objects: [
    { id: 'new-set', name: '技术新布景', asset_id: `catalog:${catalogAssets[0].id}`, position: [30,0,30], rotation: [0,0,0], scale: [1,1,1] }, declaration,
  ], bindings: [{ character: '技术演员', object_id: 'actor' }], assumptions: [], blockers: [], shots: [{ shot_id: 9, duration: 2, camera: null, motion: null, evidence: ['技术演员走过布景。'], assumptions: [], blockers: [],
    execution: { version: 1, camera: { keys: [{ at:0,position:[4,3,6],target:[0,1,0],fov:45 },{ at:2,position:[4,3,4],target:[1,1,0],fov:40 }] }, actors: [{targetId:'actor',targetName:'技术演员',beats:[{start:0,end:2,from:{x:0,z:0},to:{x:1,z:0},yaw:0,animation:{index:0,name:clip.name,duration:clip.duration}}]}] },
  }] };
  const edited = JSON.parse(editExecutionObject(editExecutionObject(JSON.stringify(plan),'new-set',['35','1','30','0','.5','0','1','2','1']),'prop',['12','0','10','0','.4','0','2','1','1']));
  const commit = vi.fn<(batch: StudioExecutionCommit) => void>();
  const port = { readSource: async()=>({source_hash:'hash',source:{scene,shots}}),captureContext:()=>captureStudioExecutionContext(entries),fingerprint:()=>context.revision,isCurrent:()=>true,commit };
  await preflightStudioExecution(edited,reviewed,port);expect(commit).not.toHaveBeenCalled();expect(prop.position.toArray()).toEqual([10,0,10]);
  const result = await applyStudioExecution(edited,reviewed,port);expect(commit).toHaveBeenCalledTimes(1);
  const batch = commit.mock.calls[0][0];expect(batch.additions).toHaveLength(1);expect(batch.updates).toHaveLength(1);
  expect(batch.additions[0].object.position.toArray()).toEqual([35,1,30]);expect(batch.additions[0].object.rotation.y).toBe(.5);expect(batch.additions[0].object.scale.toArray()).toEqual([1,2,1]);
  expect(batch.updates[0]).toEqual({...declaration,position:[12,0,10],rotation:[0,.4,0],scale:[2,1,1]});
  // Port spy does not publish update; production Stage owns synchronous transaction application.
  expect(prop.position.toArray()).toEqual([10,0,10]);
  const camera = new PerspectiveCamera(60), controls = {target:new Vector3(),enabled:true,enableDamping:true,update(){}};
  const pose = () => { const q:number[]=[];actor.traverse(n=>{if((n as Bone).isBone)q.push(...n.quaternion);});return q; };const baseline=pose();
  const sampler=createScriptShotSampler(result,{camera,controls,entries:()=>[...entries,...batch.additions],environment:null});
  try { sampler.sampleAt(.5);expect(actor.position.x).toBeCloseTo(.25,9);expect(pose()).not.toEqual(baseline);expect(camera.fov).toBe(43.75);expect(camera.position.z).toBe(5.5);expect(batch.additions[0].object.position.toArray()).toEqual([35,1,30]); }
  finally {sampler.stop();batch.additions.forEach(e=>disposeObject(e.object));disposeObject(actor);disposeObject(prop);}
  expect(actor.position.x).toBe(0);expect(pose()).toEqual(baseline);expect(camera.fov).toBe(60);
});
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
