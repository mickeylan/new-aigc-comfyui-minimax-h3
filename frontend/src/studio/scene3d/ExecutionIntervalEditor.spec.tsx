// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionIntervalEditor, { reviseExecutionInterval } from './ExecutionIntervalEditor';
import { snapshotDirectorSource } from './directorSource';
import { sampleExecutionActors } from './shotExecution';
let root: Root | undefined, host: HTMLDivElement | undefined;
beforeEach(()=>{vi.stubGlobal('crypto',webcrypto);vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT',true);});
afterEach(async()=>{if(root)await act(async()=>root!.unmount());root=undefined;host?.remove();vi.unstubAllGlobals();});
async function fixture(timeline:any=[]) {
  const scene={id:2,project_id:1,title:'技术',location:'平地',content:'甲行走。',director_source_stale:false};
  const source=await snapshotDirectorSource(1,scene,[{id:9,scene_id:2,order:1,duration:3,action_timeline:timeline}]);
  const execution={version:1,camera:{keys:[{at:0,position:[4,3,6],target:[0,1,0],fov:45},{at:3,position:[4,3,4],target:[0,1,0],fov:40}]},actors:[{targetId:'actor',targetName:'技术演员',beats:[{start:0,end:2,from:{x:0,z:0},to:{x:2,z:0},yaw:.2,animation:{index:0,name:'walk',duration:4},timing:{sourceIn:.1,rate:.5}}]}]};
  return {execution,duration:3,shotId:9,source,actorIndex:0,beatIndex:0};
}
it('revises only selected interval and samples held roots before/after without changing timing, camera or endpoints',async()=>{
  const f=await fixture(),original=structuredClone(f.execution),next=reviseExecutionInterval(f,'.5','2.5'),expected=structuredClone(original);expected.actors[0].beats[0].start=.5;expected.actors[0].beats[0].end=2.5;expect(next).toEqual(expected);expect(f.execution).toEqual(original);
  for(const [t,x]of [[0,0],[.5,0],[1, .5],[2.5,2],[3,2]])expect(sampleExecutionActors(next,t)[0].position.x).toBeCloseTo(x,9);
});
it.each([undefined,null,[]])('allows only genuinely absent/empty source timeline %j',async timeline=>{const f=await fixture();if(timeline===undefined)delete f.source.shots[0].action_timeline;else f.source.shots[0].action_timeline=timeline;expect(reviseExecutionInterval(f,'1','2').actors[0].beats[0].start).toBe(1);});
it('keeps original source timeline read-only even when an erroneous beat lacks its sourceIndex',async()=>{
  const f=await fixture([{start:0,end:3,subject:'甲',action:'行走',state:'',camera:''}]);expect(()=>reviseExecutionInterval(f,'1','2')).toThrow(/区间只读/);
  f.source.shots[0].action_timeline=[];(f.execution.actors[0].beats[0]as any).sourceIndex=0;expect(()=>reviseExecutionInterval(f,'1','2')).toThrow(/来源索引/);
});
it('fails closed on missing/foreign/duplicate source and duration or selection identity',async()=>{
  const f=await fixture();for(const patch of [{source:null},{shotId:8},{duration:4},{actorIndex:1},{beatIndex:-1}])expect(()=>reviseExecutionInterval({...f,...patch},'1','2')).toThrow();
  f.source.shots.push(structuredClone(f.source.shots[0]));expect(()=>reviseExecutionInterval(f,'1','2')).toThrow();
});
it('rejects empty/nonfinite/reversed/outside intervals and insufficient finite clip windows without mutating original',async()=>{
  const f=await fixture();for(const [s,e]of [['','2'],['NaN','2'],['0',''],['2','2'],['2','1'],['-1','2'],['0','3.01']])expect(()=>reviseExecutionInterval(f,s,e)).toThrow();
  f.execution.actors[0].beats[0].animation.duration=1.2;expect(()=>reviseExecutionInterval(f,'0','3')).toThrow();expect(f.execution.actors[0].beats[0].end).toBe(2);
});
it('rejects neighbor overlap and does not shift the neighbor or repair malformed original data',async()=>{
  const f=await fixture();const first=f.execution.actors[0].beats[0];f.execution.actors[0].beats.push({...structuredClone(first),start:2,end:3,from:{x:2,z:0},to:{x:3,z:0}});
  expect(()=>reviseExecutionInterval(f,'0','2.1')).toThrow();expect(f.execution.actors[0].beats[1].start).toBe(2);
  (first as any).unknown=true;expect(()=>reviseExecutionInterval(f,'.5','1.5')).toThrow();expect((first as any).unknown).toBe(true);
});
it('rechecks continuous multi-actor separation after changing timing',async()=>{
  const f=await fixture();f.execution.actors[0].beats[0]={...f.execution.actors[0].beats[0],start:0,end:1,from:{x:-2,z:0},to:{x:2,z:0}};
  f.execution.actors.push({targetId:'other',targetName:'乙',beats:[{...structuredClone(f.execution.actors[0].beats[0]),start:2,end:3,from:{x:0,z:-2},to:{x:0,z:2}}]});
  expect(()=>reviseExecutionInterval(f,'2','3')).toThrow(/间距/);expect(f.execution.actors[0].beats[0].start).toBe(0);
});
it('form writes explicitly, resets on parent/source changes, exposes provenance lock and respects disabled',async()=>{
  const f=await fixture(),change=vi.fn();host=document.createElement('div');document.body.append(host);root=createRoot(host);
  const render=async(p=f,disabled=false)=>act(async()=>root!.render(<ExecutionIntervalEditor {...p} disabled={disabled} label="技术段" onChange={change}/>));await render();
  const set=async(label:string,v:string)=>act(async()=>{const e=host!.querySelector(`[aria-label="技术段 区间${label}秒"]`)!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(e,v);e.dispatchEvent(new Event('input',{bubbles:true}));});
  await set('开始','.5');await set('结束','2.5');expect(change).not.toHaveBeenCalled();await act(async()=>host!.querySelector('button')!.click());expect(change).toHaveBeenCalledTimes(1);
  await render({...f,execution:change.mock.calls[0][0]});expect((host.querySelector('[aria-label="技术段 区间开始秒"]')as HTMLInputElement).value).toBe('0.5');
  await render(f,true);await act(async()=>host!.querySelector('button')!.click());expect(change).toHaveBeenCalledTimes(1);
  const locked=await fixture([{start:0,end:3,subject:'甲',action:'行走',state:'',camera:''}]);await render(locked);expect(host.querySelector('fieldset')!.disabled).toBe(true);expect(host.textContent).toContain('区间只读');
});
