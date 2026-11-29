// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionPathEditor, { reviseExecutionPath, reviseExecutionPathGroup } from './ExecutionPathEditor';
import { sampleExecutionActors } from './shotExecution';
const beat = (start=0,end=2) => ({start,end,from:{x:0,z:0},to:{x:1,z:0},yaw:0,sourceIndex:0,animation:{index:0,name:'walk',duration:4},timing:{sourceIn:.1,rate:.5}});
const fixture = () => ({version:1,actors:[{targetId:'a',targetName:'技术演员',beats:[beat()]}],camera:{keys:[{at:0,position:[4,3,6],target:[0,1,0],fov:45},{at:2,position:[4,3,4],target:[0,1,0],fov:40}]}});
const values = ['0','0','2','1','1.5'];
let root: Root | undefined, host: HTMLDivElement | undefined;
beforeEach(()=>vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT',true));
afterEach(async()=>{if(root)await act(async()=>root!.unmount());root=undefined;host?.remove();vi.unstubAllGlobals();});
it('changes only from/to/yaw, preserving time, source, clip, timing and camera; shared sampler uses new trajectory',()=>{
  const e=fixture(), before=structuredClone(e);const path=reviseExecutionPath(e,2,0,0,values);expect(e).toEqual(before);
  const next=structuredClone(e);Object.assign(next.actors[0].beats[0],path);
  expect(next).toEqual({...before,actors:[{...before.actors[0],beats:[{...before.actors[0].beats[0],from:{x:0,z:0},to:{x:2,z:1},yaw:1.5}]}]});
  const sampled=sampleExecutionActors(next,1)[0];expect(sampled.position).toEqual({x:1,z:.5});expect(sampled.yaw).toBe(1.5);
});
it.each([['','0','2','1','0'],['NaN','0','2','1','0'],['0','0','1001','1','0'],['0','0','2','1','7']].map(v=>({v})))('refuses incomplete/out of range %j',({v})=>{expect(()=>reviseExecutionPath(fixture(),2,0,0,v)).toThrow();});
it('refuses breaking either neighbor without silently propagating changes',()=>{
  const e=fixture();e.actors[0].beats=[{...beat(0,1),to:{x:1,z:0}},{...beat(1,2),from:{x:1,z:0},to:{x:2,z:0}}];
  expect(()=>reviseExecutionPath(e,2,0,0,['0','0','3','0','0'])).toThrow();
  expect(()=>reviseExecutionPath(e,2,0,1,['3','0','4','0','0'])).toThrow();
  expect(reviseExecutionPath(e,2,0,1,['1','0','4','0','0']).to.x).toBe(4);
});
it('rejects a new root-path collision with another actor',()=>{
  const e=fixture();e.actors.push({targetId:'b',targetName:'乙',beats:[{...beat(),from:{x:2,z:0},to:{x:2,z:0}}]});
  expect(()=>reviseExecutionPath(e,2,0,0,['0','0','4','0','0'])).toThrow();
});
it('rejects malformed or unknown fields instead of silently removing them',()=>{
  const e:any=fixture();e.actors[0].beats[0].from.extra=true;expect(()=>reviseExecutionPath(e,2,0,0,values)).toThrow('未知字段');
  delete e.actors[0].beats[0].from.extra;e.actors[0].beats[0].typo=true;expect(()=>reviseExecutionPath(e,2,0,0,values)).toThrow();
  expect(()=>reviseExecutionPath(e,2,9,0,values)).toThrow();
});
function threeBeats() {
  const e=fixture();e.camera.keys[1].at=3;
  e.actors[0].beats=[0,1,2].map(i=>({...beat(i,i+1),sourceIndex:i,from:{x:i,z:0},to:{x:i+1,z:0}}));return e;
}
it('atomically moves both shared waypoints with explicit opt-in, preserving all other fields and input',()=>{
  const e=threeBeats(), before=structuredClone(e), ns=['1','1','2','1','.5'];
  expect(()=>reviseExecutionPathGroup(e,3,0,1,ns)).toThrow();
  const result=reviseExecutionPathGroup(e,3,0,1,ns,true), expected=structuredClone(e);
  expected.actors[0].beats[0].to={x:1,z:1};expected.actors[0].beats[1].from={x:1,z:1};expected.actors[0].beats[1].to={x:2,z:1};expected.actors[0].beats[1].yaw=.5;expected.actors[0].beats[2].from={x:2,z:1};
  expect(result).toEqual(expected);expect(e).toEqual(before);
  for(const [t,point] of [[.5,{x:.5,z:.5}],[1,{x:1,z:1}],[1.5,{x:1.5,z:1}],[2,{x:2,z:1}],[2.5,{x:2.5,z:.5}]] as const)expect(sampleExecutionActors(result,t)[0].position).toEqual(point);
});
it.each([0,2])('handles end beat %s without touching the far neighbor',index=>{
  const e=threeBeats(), ns=index===0?['0','0','1','1','0']:['2','1','3','0','0'];const result=reviseExecutionPathGroup(e,3,0,index,ns,true);
  expect(result.actors[0].beats[index===0?2:0]).toEqual(e.actors[0].beats[index===0?2:0]);
});
it('does not fix old discontinuity or erase unknown neighbor fields; rejects a newly colliding synchronized neighbor',()=>{
  const ns=['1','1','2','1','0'];const bad:any=threeBeats();bad.actors[0].beats[0].to.x=8;expect(()=>reviseExecutionPathGroup(bad,3,0,1,ns,true)).toThrow();
  const unknown:any=threeBeats();unknown.actors[0].beats[0].to.typo=true;expect(()=>reviseExecutionPathGroup(unknown,3,0,1,ns,true)).toThrow();
  const e=threeBeats();e.actors.push({targetId:'b',targetName:'乙',beats:[{...beat(0,3),from:{x:.5,z:2},to:{x:.5,z:2}}]});
  const before=structuredClone(e);expect(()=>reviseExecutionPathGroup(e,3,0,1,['1','4','2','4','0'],true)).toThrow();expect(e).toEqual(before);
});
it('requires explicit shared-endpoint choice and write; parent changes reset that choice',async()=>{
  const e=threeBeats(),changed=vi.fn();host=document.createElement('div');document.body.append(host);root=createRoot(host);
  const render=async(execution:any)=>act(async()=>root!.render(<ExecutionPathEditor execution={execution} duration={3} actorIndex={0} beatIndex={1} label="中段" disabled={false} onChange={changed}/>));
  await render(e);const checkbox=()=>host!.querySelector('input[type="checkbox"]') as HTMLInputElement;expect(checkbox().checked).toBe(false);
  await act(async()=>{const input=host!.querySelector('[aria-label="中段 起点Z"]')!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(input,'1');input.dispatchEvent(new Event('input',{bubbles:true}));});
  await act(async()=>host!.querySelector('button')!.click());expect(changed).not.toHaveBeenCalled();
  await act(async()=>checkbox().click());expect(host.textContent).toContain('第1段终点');expect(host.textContent).toContain('第3段起点');expect(changed).not.toHaveBeenCalled();
  await act(async()=>host!.querySelector('button')!.click());expect(changed).toHaveBeenCalledTimes(1);expect(changed.mock.calls[0][1].actors[0].beats[0].to).toEqual({x:1,z:1});
  await render(structuredClone(e));expect(checkbox().checked).toBe(false);
});
it('edits locally until explicit write, resets on parent JSON change and disables during transactions',async()=>{
  const e=fixture(), changed=vi.fn();host=document.createElement('div');document.body.append(host);root=createRoot(host);
  const render=async(execution:any,disabled=false)=>act(async()=>root!.render(<ExecutionPathEditor execution={execution} duration={2} actorIndex={0} beatIndex={0} label="动作" disabled={disabled} onChange={changed}/>));
  await render(e);const input=()=>host!.querySelector('[aria-label="动作 终点X"]') as HTMLInputElement;
  await act(async()=>{Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(input(),'3');input().dispatchEvent(new Event('input',{bubbles:true}));});
  expect(changed).not.toHaveBeenCalled();await act(async()=>host!.querySelector('button')!.click());expect(changed).toHaveBeenCalledWith({from:{x:0,z:0},to:{x:3,z:0},yaw:0});
  await render(structuredClone(e));expect(input().value).toBe('1');
  await render(e,true);expect(host.querySelector('fieldset')!.disabled).toBe(true);await act(async()=>host!.querySelector('button')!.click());expect(changed).toHaveBeenCalledTimes(1);
});
