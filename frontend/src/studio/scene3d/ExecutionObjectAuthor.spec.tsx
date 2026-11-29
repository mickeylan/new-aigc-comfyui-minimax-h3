// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionObjectAuthor, { appendExecutionObject, type ObjectChoice } from './ExecutionObjectAuthor';
import { editExecutionObject } from './ExecutionObjectEditor';
import { snapshotDirectorSource } from './directorSource';
import { applyStudioExecution, preflightStudioExecution } from './studioExecutionApply';
import { catalogAssets } from './toonflow/assetCatalog';
import { disposeObject } from './toonflow/sceneResources';
const existing={id:'old',name:'实际布景',asset_id:'object:old',position:[10,0,10],rotation:[0,.3,0],scale:[1,2,1]};
const context={revision:'r',objects:[existing],assets:[{id:'object:old',name:'实际布景',clips:[]},{id:`catalog:${catalogAssets[0].id}`,name:'技术目录素材',clips:[]}]};
const plan={source_hash:'hash',context_revision:'r',objects:[],bindings:[],shots:[],blockers:['待审']};
const value=JSON.stringify(plan);
const choice:ObjectChoice={mode:'catalog',selected:context.assets[1].id,id:'new-set',name:'人工命名布景'};
let root:Root|undefined,host:HTMLDivElement|undefined;
beforeEach(()=>{vi.stubGlobal('crypto',webcrypto);vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT',true);});
afterEach(async()=>{if(root)await act(async()=>root!.unmount());root=undefined;host?.remove();vi.unstubAllGlobals();});
it('explicitly appends a catalog declaration with visible neutral transform without changing any other declaration or inputs',()=>{
  const before=JSON.stringify(context), next=JSON.parse(appendExecutionObject(value,context,choice));
  expect(next).toEqual({...plan,objects:[{id:'new-set',name:'人工命名布景',asset_id:choice.selected,position:[0,0,0],rotation:[0,0,0],scale:[1,1,1]}]});
  expect(JSON.stringify(context)).toBe(before);expect(JSON.stringify(plan)).toBe(value);
});
it('reuses exact actual object identity, name and transform, ignoring catalog-only new name inputs',()=>{
  const next=JSON.parse(appendExecutionObject(value,context,{...choice,mode:'existing',selected:'old'}));expect(next.objects).toEqual([existing]);
});
it.each([{mode:'catalog',selected:'object:old'},{id:'old'},{id:''},{name:' '},{id:' padded '},{selected:'catalog:missing'},{mode:''}])('rejects unsupported source or identity %j',change=>{
  expect(()=>appendExecutionObject(value,context,{...choice,...change})).toThrow();
});
it('refuses stale/unavailable resources, duplicate IDs and malformed declarations without deleting them',()=>{
  expect(()=>appendExecutionObject(value,null,choice)).toThrow('资源');expect(()=>appendExecutionObject(value,{...context,revision:'stale'},choice)).toThrow('资源');
  expect(()=>appendExecutionObject(value,{...context,assets:[...context.assets,context.assets[0]]},choice)).toThrow('重复');
  expect(()=>appendExecutionObject(value,{...context,objects:[existing,existing]},choice)).toThrow('重复');
  const added=appendExecutionObject(value,context,choice);expect(()=>appendExecutionObject(added,context,choice)).toThrow('占用');
  const p=JSON.parse(added);p.objects[0].typo=true;expect(()=>appendExecutionObject(JSON.stringify(p),context,{...choice,id:'other'})).toThrow();
  expect(()=>appendExecutionObject(' '.repeat(2*1024*1024+1),context,choice)).toThrow('2MiB');
});
it('refuses 4096 declared objects, repeated reuse and unknown fields in actual objects without dropping original data',()=>{
  const p={...plan,objects:Array.from({length:4096},(_,i)=>({...existing,id:`declared-${i}`}))};
  expect(()=>appendExecutionObject(JSON.stringify(p),context,choice)).toThrow('4096');
  const reuse={...choice,mode:'existing',selected:'old'};const added=appendExecutionObject(value,context,reuse);
  expect(()=>appendExecutionObject(added,context,reuse)).toThrow('尚未声明');
  const bad:any=structuredClone(context);bad.objects[0].extra=true;expect(()=>appendExecutionObject(value,bad,reuse)).toThrow();
});
it('from empty objects, adds and positions a real catalog set then preflights and applies exactly once with real geometry',async()=>{
  const scene={id:2,project_id:1,title:'技术空场',location:'平地',content:'空场布景。',director_source_stale:false};
  const shots=[{id:9,scene_id:2,order:1,duration:2,camera_movement:'固定',action_timeline:[]}];
  const source=await snapshotDirectorSource(1,scene,shots);
  const p={...plan,blockers:[],shots:[{shot_id:9,duration:2,camera:{position:[4,3,6],target:[0,1,0],fov:45},motion:null,evidence:['空场布景。'],assumptions:[],blockers:[]}],assumptions:[]};
  const appended=appendExecutionObject(appendExecutionObject(JSON.stringify(p),context,choice),context,{...choice,mode:'existing',selected:'old'});
  const next=JSON.parse(editExecutionObject(appended,'new-set',['30','1','30','0','.5','0','1','2','1']));
  const commit=vi.fn();const port={readSource:async()=>({source_hash:'hash',source:{scene,shots}}),captureContext:async()=>structuredClone(context),fingerprint:()=> 'baseline',isCurrent:()=>true,commit};
  await preflightStudioExecution(next,source,port);expect(commit).not.toHaveBeenCalled();
  await applyStudioExecution(next,source,port);expect(commit).toHaveBeenCalledTimes(1);
  const batch=commit.mock.calls[0][0];try{expect(batch.additions).toHaveLength(1);expect(batch.additions[0].object.position.toArray()).toEqual([30,1,30]);expect(batch.additions[0].object.rotation.y).toBe(.5);expect(batch.additions[0].object.scale.toArray()).toEqual([1,2,1]);expect(batch.updates).toEqual([existing]);}finally{batch.additions.forEach((e:any)=>disposeObject(e.object));}
});
it('form does not append until explicit click and resets on parent edit; transaction disables and only catalog assets appear for new objects',async()=>{
  host=document.createElement('div');document.body.append(host);root=createRoot(host);const changed=vi.fn();
  const render=async(v:string,disabled=false)=>act(async()=>root!.render(<ExecutionObjectAuthor value={v} context={context} disabled={disabled} onChange={changed}/>));
  await render(value);
  const set=async(label:string,v:string,select=false)=>act(async()=>{const el=host!.querySelector(`[aria-label="加入布景 ${label}"]`)!;Object.getOwnPropertyDescriptor(select?HTMLSelectElement.prototype:HTMLInputElement.prototype,'value')!.set!.call(el,v);el.dispatchEvent(new Event(select?'change':'input',{bubbles:true}));});
  await set('来源','catalog',true);expect(host.querySelector('[aria-label="加入布景 资源"]')!.textContent).not.toContain('object:old');
  await set('资源',choice.selected,true);await set('新ID',choice.id);await set('新名称',choice.name);
  expect(changed).not.toHaveBeenCalled();await act(async()=>host!.querySelector('button')!.click());expect(changed).toHaveBeenCalledTimes(1);expect(JSON.parse(changed.mock.calls[0][0])).toEqual(JSON.parse(appendExecutionObject(value,context,choice)));
  await render(changed.mock.calls[0][0]);expect((host.querySelector('[aria-label="加入布景 来源"]') as HTMLSelectElement).value).toBe('');await render(value,true);expect(host.querySelector('fieldset')!.disabled).toBe(true);
});
