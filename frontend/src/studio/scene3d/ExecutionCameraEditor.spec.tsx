// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionCameraEditor, { editExecutionCamera } from './ExecutionCameraEditor';
import { snapshotDirectorSource } from './directorSource';
import { prepareStudioExecution } from './studioExecutionAdapter';
let root: Root | undefined; let host: HTMLDivElement | undefined;
beforeEach(() => { vi.stubGlobal('crypto', webcrypto); vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); });
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; host?.remove(); vi.unstubAllGlobals(); });
const numbers = ['4','3','6','0','1','0','45'];
async function trackedFixture() {
  const f = await fixture(true), fixed = JSON.parse(f.run()), plan = JSON.parse(f.run('create', ['4','3','4','0','1','0','40'], fixed));
  const run = (mode: string, at = '', ns = numbers, p = plan) => JSON.parse(editExecutionCamera(JSON.stringify(p), f.source, '9', mode, ns, at));
  return { ...f, plan, change: run };
}
it('inserts a manually positioned interior key, retimes and deletes only that key without changing unrelated declarations', async () => {
  const f=await trackedFixture();f.plan.blockers=['待审'];f.plan.shots[0].assumptions=['机位人工'];
  const inserted=f.change('insert:0','0.75',['6','3','5','0','1','0','50']);const expected=structuredClone(f.plan);
  expected.shots[0].execution.camera.keys.splice(1,0,{at:.75,position:[6,3,5],target:[0,1,0],fov:50});expect(inserted).toEqual(expected);
  const retimed=f.change('retime:1','1',[],inserted);expected.shots[0].execution.camera.keys[1].at=1;expect(retimed).toEqual(expected);
  expect(f.change('delete:1','',[],retimed)).toEqual(f.plan);
});
it('protects endpoints and requires explicit strictly interior finite times without sorting',async()=>{
  const f=await trackedFixture(),p=f.change('insert:0','1');
  for(const mode of ['delete:0','delete:2','retime:0','retime:2'])expect(()=>f.change(mode,'1',[],p)).toThrow(/首尾/);
  for(const at of ['','NaN','0','2','-1','3']){expect(()=>f.change('insert:0',at)).toThrow(/时刻/);expect(()=>f.change('retime:1',at,[],p)).toThrow(/时刻/);}
  expect(()=>f.change('insert:2','1',numbers,p)).toThrow(/相邻区间/);expect(()=>f.change('delete:99')).toThrow();
  expect(f.plan.shots[0].execution.camera.keys).toHaveLength(2);
});
it('rejects malformed original tracks, unknown fields, invalid actors and max-key overflow before mutation',async()=>{
  const f=await trackedFixture();
  for(const mutate of [(p:any)=>p.shots[0].execution.camera.keys[0].extra=true,(p:any)=>p.shots[0].execution.camera.extra=true,(p:any)=>p.shots[0].execution.camera.keys[1].at=0,(p:any)=>p.shots[0].execution.actors=[]]){const p=structuredClone(f.plan);mutate(p);const original=JSON.stringify(p);expect(()=>f.change('insert:0','1',numbers,p)).toThrow();expect(JSON.stringify(p)).toBe(original);}
  const p=structuredClone(f.plan),k=p.shots[0].execution.camera.keys[0];p.shots[0].execution.camera.keys=Array.from({length:64},(_,i)=>({...structuredClone(k),at:2*i/63}));expect(()=>f.change('insert:0','.01',numbers,p)).toThrow(/64/);
});
it('rejects deleting a safe detour if the newly connected segment crosses the focus',async()=>{
  const f=await trackedFixture(),p=structuredClone(f.plan);p.shots[0].execution.camera.keys=[{at:0,position:[1,0,0],target:[0,0,0],fov:45},{at:1,position:[0,1,0],target:[0,0,0],fov:45},{at:2,position:[-1,0,0],target:[0,0,0],fov:45}];
  expect(()=>f.change('delete:1','',[],p)).toThrow();expect(p.shots[0].execution.camera.keys).toHaveLength(3);
});
it('form explicitly selects interval and time; no implicit write, hides posture for retiming/deletion and resets parent changes',async()=>{
  const f=await trackedFixture(),change=vi.fn();host=document.createElement('div');document.body.append(host);root=createRoot(host);
  const render=async(value:string,disabled=false)=>act(async()=>root!.render(<ExecutionCameraEditor value={value} source={f.source} disabled={disabled} onChange={change}/>));await render(JSON.stringify(f.plan));
  const set=async(label:string,value:string,select=false)=>act(async()=>{const e=host!.querySelector(`[aria-label="机位编辑 ${label}"]`)!;Object.getOwnPropertyDescriptor(select?HTMLSelectElement.prototype:HTMLInputElement.prototype,'value')!.set!.call(e,value);e.dispatchEvent(new Event(select?'change':'input',{bubbles:true}));});
  await set('镜头','9',true);await set('目标','insert:0',true);await set('时刻秒','1');
  for(const [i,label]of ['位置X','位置Y','位置Z','目标X','目标Y','目标Z','视角度'].entries())await set(label,numbers[i]);
  expect(change).not.toHaveBeenCalled();await act(async()=>host!.querySelector('button')!.click());expect(change).toHaveBeenCalledTimes(1);
  await render(change.mock.calls[0][0]);await set('镜头','9',true);await set('目标','retime:1',true);expect(host.querySelector('[aria-label="机位编辑 位置X"]')).toBeNull();expect((host.querySelector('[aria-label="机位编辑 时刻秒"]')as HTMLInputElement).value).toBe('1');
  await set('目标','delete:1',true);expect(host.querySelector('[aria-label="机位编辑 时刻秒"]')).toBeNull();expect(host.textContent).toContain('仅删除选中的中间帧');
  await render(JSON.stringify(f.plan),true);expect(host.querySelector('fieldset')!.disabled).toBe(true);expect((host.querySelector('[aria-label="机位编辑 目标"]')as HTMLSelectElement)?.value??'').toBe('');
});
async function fixture(moving = false) {
  const scene = { id: 2, project_id: 1, title: '机位技术场次', location: '平地', content: '空场观察。', characters: '', director_source_stale: false };
  const shots = [{ id: 9, scene_id: 2, order: 1, duration: 2, camera_movement: moving ? '缓慢推进' : '固定' }];
  const source = await snapshotDirectorSource(1, scene, shots);
  const p: any = { source_hash: 'hash', context_revision: 'r', objects: [], bindings: [], blockers: [], assumptions: ['人工机位'], shots: [{ shot_id: 9, duration: 2, camera: null, motion: null, evidence: ['空场观察。'], assumptions: [], blockers: [] }] };
  return { p, source, run: (mode = 'static', ns = numbers, plan = p) => editExecutionCamera(JSON.stringify(plan), source, '9', mode, ns) };
}
it('adds a fixed camera to a missing-camera draft and passes real adaptation without clearing blockers', async () => {
  const f = await fixture(), context = { revision: 'r', objects: [], assets: [] };
  expect((await prepareStudioExecution(f.p, f.source, 'hash', context)).shotPlan).toBeNull();
  const next = JSON.parse(f.run());
  expect(next.shots[0].camera).toEqual({ position: [4,3,6], target: [0,1,0], fov: 45 });
  expect((await prepareStudioExecution(next, f.source, 'hash', context)).blockers).toEqual([]);
  expect((await prepareStudioExecution(next, f.source, 'hash', context)).shotPlan).not.toBeNull();
  expect(f.p.shots[0].camera).toBeNull();
  f.p.blockers = ['仍待审阅']; f.p.shots[0].blockers = ['原声明'];
  const kept = JSON.parse(f.run()); expect(kept.blockers).toEqual(f.p.blockers); expect(kept.shots[0].blockers).toEqual(f.p.shots[0].blockers);
  delete kept.shots[0].camera; const original = structuredClone(f.p); delete original.shots[0].camera; expect(kept).toEqual(original);
});
it('does not fake original camera motion with a static shot; explicit two-point track passes adaptation', async () => {
  const f = await fixture(true), context = { revision: 'r', objects: [], assets: [] };
  const fixed = JSON.parse(f.run());
  expect((await prepareStudioExecution(fixed, f.source, 'hash', context)).blockers.join()).toContain('原运镜未绑定');
  const next = JSON.parse(f.run('create', ['4','3','4','0','1','0','40'], fixed));
  expect(next.shots[0].camera).toEqual(fixed.shots[0].camera);
  expect(next.shots[0].execution.camera.keys.map((k:any) => k.at)).toEqual([0,2]);
  const result = await prepareStudioExecution(next, f.source, 'hash', context); expect(result.blockers).toEqual([]); expect(result.shotPlan).not.toBeNull();
});
it('updates exactly one existing key, preserving times, static camera, actors and all unrelated declarations', async () => {
  const f = await fixture(); const p = JSON.parse(f.run());
  p.shots[0].execution = { version: 1, actors: [{ targetId: 'a', targetName: '演员', beats: [{ start:0,end:2,from:{x:0,z:0},to:{x:1,z:0},yaw:0,animation:{index:0,name:'walk',duration:3} }] }] };
  const tracked = JSON.parse(f.run('create', ['4','3','4','0','1','0','40'], p));
  const next = JSON.parse(f.run('key:1', ['5','3','4','0','1','0','35'], tracked));
  const expected = structuredClone(tracked); expected.shots[0].execution.camera.keys[1] = { at:2,position:[5,3,4],target:[0,1,0],fov:35 };
  expect(next).toEqual(expected);
  expect(() => f.run('static', numbers, tracked)).toThrow('覆盖'); expect(() => f.run('create', numbers, tracked)).toThrow('覆盖');
});
it.each([
  ['', '3','6','0','1','0','45'], ['NaN','3','6','0','1','0','45'], ['1001','3','6','0','1','0','45'],
  ['4','3','6','0','1','0','14'], ['4','3','6','0','1','0','91'], ['0','1','0','0','1','0','45'], ['0.0001','1','0','0','1','0','45']
].map(ns => ({ ns })))('rejects incomplete, out-of-bounds or degenerate camera values %j', async ({ ns }) => { const f = await fixture(); expect(() => f.run('static', ns)).toThrow(); });
it('rejects crossing the focus during interpolation, missing start camera and unknown fields without discarding them', async () => {
  const f = await fixture(); expect(() => f.run('create')).toThrow();
  const p = JSON.parse(f.run());
  expect(() => f.run('create', ['-4','-1','-6','0','1','0','45'], p)).toThrow();
  p.shots[0].camera.extra = true; expect(() => f.run('static', numbers, p)).toThrow('未知字段');
  delete p.shots[0].camera.extra; p.shots[0].execution = {version:1, typo:true}; expect(() => f.run('create', numbers, p)).toThrow('未知字段');
});
it('rejects wrong identity/duration, duplicate shots, malformed track and unsupported key selections', async () => {
  const f = await fixture();
  for (const mutate of [(p:any)=>p.shots[0].duration=3, (p:any)=>p.shots.push(p.shots[0]), (p:any)=>p.shots[0].shot_id=10]) { const p=structuredClone(f.p); mutate(p); expect(() => f.run('static',numbers,p)).toThrow('来源'); }
  expect(() => f.run('key:0')).toThrow(); expect(() => f.run('key:')).toThrow();
  const p = JSON.parse(f.run()); p.shots[0].execution = {version:1,camera:{keys:[]}}; expect(() => f.run('key:0',numbers,p)).toThrow();
  expect(() => editExecutionCamera('[]', f.source, '9','static',numbers)).toThrow();
  expect(() => editExecutionCamera(' '.repeat(2*1024*1024+1), f.source,'9','static',numbers)).toThrow('2MiB');
});
it('form requires explicit write, resets on parent change and is disabled during a transaction', async () => {
  const f = await fixture(); const changed = vi.fn(); host=document.createElement('div'); document.body.append(host); root=createRoot(host);
  const render = async(value:string, disabled=false) => act(async()=>root!.render(<ExecutionCameraEditor value={value} source={f.source} disabled={disabled} onChange={changed}/>));
  const value=JSON.stringify(f.p); await render(value);
  const set = async(label:string, v:string, kind='input') => act(async()=>{ const el=host!.querySelector(`[aria-label="机位编辑 ${label}"]`)!; Object.getOwnPropertyDescriptor(kind==='select'?HTMLSelectElement.prototype:HTMLInputElement.prototype,'value')!.set!.call(el,v); el.dispatchEvent(new Event(kind==='select'?'change':'input',{bubbles:true})); });
  await set('镜头','9','select'); await set('目标','static','select');
  for(const [i,label] of ['位置X','位置Y','位置Z','目标X','目标Y','目标Z','视角度'].entries()) await set(label,numbers[i]);
  expect(changed).not.toHaveBeenCalled(); await act(async()=>host!.querySelector('button')!.click()); expect(changed).toHaveBeenCalledTimes(1); expect(JSON.parse(changed.mock.calls[0][0])).toEqual(JSON.parse(f.run()));
  await render(changed.mock.calls[0][0]); expect((host.querySelector('[aria-label="机位编辑 镜头"]') as HTMLSelectElement).value).toBe('');
  await render(value,true); expect(host.querySelector('fieldset')!.disabled).toBe(true); await act(async()=>host!.querySelector('button')!.click()); expect(changed).toHaveBeenCalledTimes(1);
});
