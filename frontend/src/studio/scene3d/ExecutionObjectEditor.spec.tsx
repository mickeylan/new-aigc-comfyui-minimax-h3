// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionObjectEditor, { editExecutionObject } from './ExecutionObjectEditor';
const object = { id:'set',name:'技术布景',asset_id:'catalog:test',position:[0,0,0],rotation:[0,0,0],scale:[1,1,1] };
const plan = {source_hash:'hash',context_revision:'r',objects:[object,{...object,id:'other'}],bindings:[],shots:[{shot_id:9,execution:{version:1,camera:{keys:[]},actors:[]}}],blockers:['待审语义']};
const values=['4','1','-2','0','.5','0','1','2','3'];
let root:Root|undefined,host:HTMLDivElement|undefined;
beforeEach(()=>vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT',true));
afterEach(async()=>{if(root)await act(async()=>root!.unmount());root=undefined;host?.remove();vi.unstubAllGlobals();});
it('changes exactly the selected declaration transform, preserving identities, unrelated objects and execution declarations',()=>{
  const value=JSON.stringify(plan);const result=JSON.parse(editExecutionObject(value,'set',values));
  const expected=structuredClone(plan);expected.objects[0].position=[4,1,-2];expected.objects[0].rotation=[0,.5,0];expected.objects[0].scale=[1,2,3];
  expect(result).toEqual(expected);expect(JSON.stringify(plan)).toBe(value);
});
it.each([{i:0,v:''},{i:0,v:'NaN'},{i:0,v:'1001'},{i:4,v:'7'},{i:6,v:'0'},{i:7,v:'-1'},{i:8,v:'1001'}])('rejects invalid numeric transform %j',({i,v})=>{const ns=[...values];ns[i]=v;expect(()=>editExecutionObject(JSON.stringify(plan),'set',ns)).toThrow();});
it('rejects unknown object fields, duplicate IDs, missing IDs, invalid arrays and oversized JSON',()=>{
  const p:any=structuredClone(plan);p.objects[0].extra=true;expect(()=>editExecutionObject(JSON.stringify(p),'set',values)).toThrow();
  delete p.objects[0].extra;p.objects.push(p.objects[0]);expect(()=>editExecutionObject(JSON.stringify(p),'set',values)).toThrow('重复');
  expect(()=>editExecutionObject(JSON.stringify(plan),'absent',values)).toThrow('已有');
  expect(()=>editExecutionObject('[]','set',values)).toThrow();expect(()=>editExecutionObject(' '.repeat(2*1024*1024+1),'set',values)).toThrow('2MiB');
});
it('requires explicit write and resets local edits on parent change; transaction disables controls',async()=>{
  host=document.createElement('div');document.body.append(host);root=createRoot(host);const changed=vi.fn();
  const render=async(value:string,disabled=false)=>act(async()=>root!.render(<ExecutionObjectEditor value={value} disabled={disabled} onChange={changed}/>));
  const value=JSON.stringify(plan);await render(value);
  await act(async()=>{const select=host!.querySelector('select')!;select.value='set';select.dispatchEvent(new Event('change',{bubbles:true}));});
  await act(async()=>{const input=host!.querySelector('[aria-label="布景修订 位置X"]')!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(input,'4');input.dispatchEvent(new Event('input',{bubbles:true}));});
  expect(changed).not.toHaveBeenCalled();await act(async()=>host!.querySelector('button')!.click());expect(changed).toHaveBeenCalledTimes(1);expect(JSON.parse(changed.mock.calls[0][0]).objects[0].position).toEqual([4,0,0]);
  await render(changed.mock.calls[0][0]);expect(host.querySelector('select')!.value).toBe('');await render(value,true);expect(host.querySelector('fieldset')!.disabled).toBe(true);
});
it('does not invent objects for an empty draft',async()=>{
  host=document.createElement('div');document.body.append(host);root=createRoot(host);await act(async()=>root!.render(<ExecutionObjectEditor value='{"objects":[]}' disabled={false} onChange={vi.fn()}/>));expect(host.textContent).toContain('不自动创建对象');expect(host.querySelector('button')).toBeNull();
});
