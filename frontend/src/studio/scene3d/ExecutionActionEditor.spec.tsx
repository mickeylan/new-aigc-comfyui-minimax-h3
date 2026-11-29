// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import ExecutionActionEditor from './ExecutionActionEditor';
let root: Root; let host: HTMLDivElement;
afterEach(async () => { if(root) await act(async () => root.unmount()); host?.remove(); vi.unstubAllGlobals(); });
const resources = { revision: 'r', rows: [{ id: 'actor', name: '技术人物', assetId: 'object:actor', clips: [{ id: '0:a', name: 'walk', duration: 2 }, { id: '1:b', name: 'turn', duration: .8 }] }] };
const beat = { start: 1, end: 2, sourceIndex: 1, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: .4, timing: { sourceIn: .2, rate: 2 }, animation: { index: 0, name: 'walk', duration: 2 } };
const plan = { source_hash: 'hash', context_revision: 'r', blockers: ['未语义验收'], bindings: [{ character: '甲', object_id: 'actor' }], shots: [{ shot_id: 9, execution: { version: 1, actors: [{ targetId: 'actor', targetName: '技术人物', beats: [beat] }] } }] };
async function mount(value = JSON.stringify(plan), r: typeof resources | null = resources, disabled = false) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const changed = vi.fn(); await act(async () => root.render(<ExecutionActionEditor value={value} resources={r} disabled={disabled} onChange={changed} />)); return changed;
}
async function timingInput(suffix: string, value: string) { await act(async () => {
  const el = host.querySelector(`input[aria-label$=" ${suffix}"]`)!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(el, value);
  el.dispatchEvent(new Event('input', { bubbles: true }));
}); }
async function writeTiming() { await act(async () => host.querySelector('[aria-label$=" 时间适配"] button')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))); }
it('writes validated timing only after explicit click, preserving all other declarations', async () => {
  const p = { ...structuredClone(plan), shots: [{ ...structuredClone(plan.shots[0]), duration: 3 }] };
  const changed = await mount(JSON.stringify(p));
  await timingInput('入点', '.25'); await timingInput('速率', '1.5'); expect(changed).not.toHaveBeenCalled();
  await writeTiming(); const expected = structuredClone(p); expected.shots[0].execution.actors[0].beats[0].timing = { sourceIn: .25, rate: 1.5 };
  expect(JSON.parse(changed.mock.calls[0][0])).toEqual(expected);
});
it.each([['', '1'], ['0', '.1'], ['0', '5'], ['2', '1'], ['1.5', '1']])('rejects invalid or overflowing finite clip window %s/%s without changing JSON', async (sourceIn, rate) => {
  const p = { ...structuredClone(plan), shots: [{ ...structuredClone(plan.shots[0]), duration: 3 }] };
  const changed = await mount(JSON.stringify(p)); await timingInput('入点', sourceIn); await timingInput('速率', rate); await writeTiming();
  expect(changed).not.toHaveBeenCalled(); expect(host.querySelector('[role="alert"]')!.textContent).toContain('未写入');
});
it('resets local timing inputs after parent JSON changes', async () => {
  const changed = await mount(); await timingInput('入点', '.9');
  await act(async () => root.render(<ExecutionActionEditor value={JSON.stringify({ ...plan, blockers: ['changed'] })} resources={resources} disabled={false} onChange={changed} />));
  expect((host.querySelector('input[aria-label$=" 入点"]') as HTMLInputElement).value).toBe('0.2');
  expect(changed).not.toHaveBeenCalled();
});
async function select(value: string) { await act(async () => { const el = host.querySelector('select')!; Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype,'value')!.set!.call(el,value); el.dispatchEvent(new Event('change',{bubbles:true})); }); }
it('edits exact clip index/name/duration only, even when new clip is shorter, without changing timing or clearing blockers', async () => {
  const changed = await mount(); await select('1');
  const expected = structuredClone(plan); expected.shots[0].execution.actors[0].beats[0].animation = { index: 1, name: 'turn', duration: .8 };
  expect(JSON.parse(changed.mock.calls[0][0])).toEqual(expected); expect(plan.shots[0].execution.actors[0].beats[0]).toEqual(beat);
});
it('publishes a synchronized shared waypoint as one JSON buffer edit, retaining blockers, source, clips and timing', async () => {
  const p = { ...structuredClone(plan), shots: [{ ...structuredClone(plan.shots[0]), duration: 3 }] };
  p.shots[0].execution.actors[0].beats = [
    {...structuredClone(beat),start:0,end:1,sourceIndex:0,timing:{sourceIn:.1,rate:.5}},
    {...structuredClone(beat),start:1,end:3,from:{x:1,z:0},to:{x:2,z:0},timing:{sourceIn:.1,rate:.5}},
  ];
  const changed = await mount(JSON.stringify(p));
  await act(async()=>{const input=host.querySelector('[aria-label="镜9 对象actor 动作段1 终点Z"]')!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(input,'1');input.dispatchEvent(new Event('input',{bubbles:true}));});
  const section=host.querySelector('[aria-label="镜9 对象actor 动作段1 走位修订"]')!;
  await act(async()=>section.querySelector('button')!.dispatchEvent(new MouseEvent('click',{bubbles:true})));expect(changed).not.toHaveBeenCalled();
  await act(async()=>(section.querySelector('input[type="checkbox"]') as HTMLInputElement).click());
  await act(async()=>section.querySelector('button')!.dispatchEvent(new MouseEvent('click',{bubbles:true})));expect(changed).toHaveBeenCalledTimes(1);
  const expected=structuredClone(p);expected.shots[0].execution.actors[0].beats[0].to.z=1;expected.shots[0].execution.actors[0].beats[1].from.z=1;
  expect(JSON.parse(changed.mock.calls[0][0])).toEqual(expected);
});
it('shows mismatched clip as unresolved and requires explicit selection', async () => {
  const p = structuredClone(plan); p.shots[0].execution.actors[0].beats[0].animation.name = 'missing';
  const changed = await mount(JSON.stringify(p)); expect((host.querySelector('select') as HTMLSelectElement).value).toBe(''); expect(changed).not.toHaveBeenCalled();
  await select('0'); expect(JSON.parse(changed.mock.calls[0][0]).shots[0].execution.actors[0].beats[0].animation).toEqual(beat.animation);
});
it.each([null, { ...resources, revision: 'old' }, { ...resources, rows: [] }, { ...resources, rows: [{ ...resources.rows[0], assetId: 'catalog:actor' }] }, { ...resources, rows: [{ ...resources.rows[0], clips: [{ id: '2:wrong', name: 'bad', duration: 1 }] }] }])('refuses unavailable, stale or non-object attached resources', async r => {
  const changed = await mount(undefined, r); expect(host.querySelector('select')).toBeNull(); expect(changed).not.toHaveBeenCalled();
});
it('does not invent beats when absent', async () => { await mount(JSON.stringify({ ...plan, shots: [{ shot_id: 9 }] })); expect(host.textContent).toContain('不自动编造动作'); expect(host.querySelector('select')).toBeNull(); });
it('disables clip selection when object has no clips', async () => { await mount(undefined, { ...resources, rows: [{ ...resources.rows[0], clips: [] }] }); expect((host.querySelector('select') as HTMLSelectElement).disabled).toBe(true); });
it('does not automatically migrate action after rebinding', async () => { await mount(JSON.stringify({ ...plan, bindings: [{ character: '甲', object_id: 'other' }] })); expect(host.querySelector('select')).toBeNull(); expect(host.textContent).toContain('不自动迁移动作'); });
it('disables selection during transactions', async () => { await mount(undefined, resources, true); expect((host.querySelector('select') as HTMLSelectElement).disabled).toBe(true); });
it('preserves malformed JSON for manual correction', async () => { const changed = await mount('{'); expect(host.querySelector('select')).toBeNull(); expect(changed).not.toHaveBeenCalled(); });
