// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import ExecutionBeatAuthor, { appendExecutionBeat, type BeatInput } from './ExecutionBeatAuthor';
import { snapshotDirectorSource } from './directorSource';
import { prepareStudioExecution } from './studioExecutionAdapter';
let root: Root | undefined; let host: HTMLDivElement | undefined;
beforeEach(() => { vi.stubGlobal('crypto', webcrypto); vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); });
afterEach(async () => { if(root) await act(async () => root!.unmount()); root = undefined; host?.remove(); vi.unstubAllGlobals(); });
async function fixture(timeline = false) {
  const scene = { id: 2, project_id: 1, title: '技术场次', location: '平地', content: '甲向前走。', characters: '甲', director_source_stale: false };
  const shots = [{ id: 9, scene_id: 2, order: 1, duration: 2, performance: '向前走', camera_movement: '固定', action_timeline: timeline ? [{ start: 0, end: 2, subject: '甲', action: '向前走', state: '', camera: '' }] : [] }];
  const source = await snapshotDirectorSource(1, scene, shots);
  const object = { id: 'actor', name: '技术演员', asset_id: 'object:actor', position: [0,0,0], rotation: [0,0,0], scale: [1,1,1] };
  const asset = { id: 'object:actor', name: '演员', clips: [{ id: '0:a', name: 'walk', duration: 1 }] };
  const resources = { revision: 'r', rows: [{ id: object.id, name: object.name, assetId: object.asset_id, clips: asset.clips }] };
  const context = { revision: 'r', objects: [object], assets: [asset] };
  const plan = { source_hash: 'hash', context_revision: 'r', objects: [], bindings: [{ character: '甲', object_id: 'actor' }], blockers: [], assumptions: [], shots: [{ shot_id: 9, duration: 2, camera: { position: [4,3,6], target: [0,1,0], fov: 45 }, motion: null, evidence: ['甲向前走。'], assumptions: [], blockers: [] }] };
  const input: BeatInput = { shotId: '9', objectId: 'actor', clipIndex: '0', sourceIndex: timeline ? '0' : '', start: '0', end: '2', fromX: '0', fromZ: '0', toX: '1', toZ: '0', yaw: '0' };
  const value = JSON.stringify(plan);
  return { source, context, resources, input, plan, value, run: (i: BeatInput = input) => appendExecutionBeat(value, source, resources, i) };
}
it.each([false, true])('fills a previously unexecutable draft with an explicit beat and passes production adaptation: timeline=%s', async timeline => {
  const f = await fixture(timeline); const before = JSON.stringify(f);
  const blocked = await prepareStudioExecution(f.plan, f.source, 'hash', f.context);
  expect(blocked.shotPlan).toBeNull();
  const p = JSON.parse(f.run()); const actor = p.shots[0].execution.actors[0];
  expect(actor.targetName).toBe('技术演员'); expect(actor.beats[0].sourceIndex).toBe(timeline ? 0 : undefined);
  expect(actor.beats[0].animation).toEqual({ index: 0, name: 'walk', duration: 1 });
  const result = await prepareStudioExecution(p, f.source, 'hash', f.context);
  expect(result.blockers).toEqual([]); expect(result.shotPlan).not.toBeNull(); expect(JSON.stringify(f)).toBe(before);
});
it('preserves existing camera tracks, blockers and old actors without sorting or replacing', async () => {
  const f = await fixture(); const p = JSON.parse(f.run({ ...f.input, end: '1', toX: '.5' }));
  p.blockers = ['仍待人工语义审阅']; p.shots[0].execution.camera = { keys: [{ at: 0, position: [4,3,6], target: [0,1,0], fov: 45 }, { at: 2, position: [4,3,5], target: [0,1,0], fov: 45 }] };
  const next = JSON.parse(appendExecutionBeat(JSON.stringify(p), f.source, f.resources, { ...f.input, start: '1', fromX: '.5' }));
  expect(next.shots[0].execution.actors[0].beats).toHaveLength(2);
  expect(next.shots[0].execution.actors[0].beats[0]).toEqual(p.shots[0].execution.actors[0].beats[0]);
  expect(next.shots[0].execution.camera).toEqual(p.shots[0].execution.camera); expect(next.blockers).toEqual(p.blockers);
});
it.each([{ start: '' }, { end: '3' }, { yaw: '7' }, { clipIndex: '' }, { clipIndex: '1' }, { objectId: 'missing' }, { sourceIndex: '0' }])('refuses incomplete or unsupported manual input: %j', async change => {
  const f = await fixture(); expect(() => f.run({ ...f.input, ...change })).toThrow();
});
it('requires an explicit source index for a source timeline and refuses unrelated subjects', async () => {
  const f = await fixture(true); expect(() => f.run({ ...f.input, sourceIndex: '' })).toThrow('有限数值');
  const source = structuredClone(f.source); (source.shots[0].action_timeline as any[])[0].subject = '乙';
  expect(() => appendExecutionBeat(f.value, source, f.resources, f.input)).toThrow('属于该角色');
});
it('rejects stale resources, legacy motion and malformed or discontinuous existing execution without replacing it', async () => {
  const f = await fixture(); expect(() => appendExecutionBeat(f.value, f.source, { ...f.resources, revision: 'stale' }, f.input)).toThrow('资源');
  for(const change of [(p:any) => p.shots[0].motion = {}, (p:any) => p.shots[0].execution = { version: 1, typo: true }, (p:any) => p.bindings.push({ character: '甲', object_id: 'actor' })]) {
    const p = JSON.parse(f.value); change(p); expect(() => appendExecutionBeat(JSON.stringify(p), f.source, f.resources, f.input)).toThrow();
  }
  const p = f.run({ ...f.input, end: '1' });
  expect(() => appendExecutionBeat(p, f.source, f.resources, { ...f.input, start: '1', fromX: '5' })).toThrow();
});
it('form does not write anything until explicit click, then sends a validated JSON edit only', async () => {
  const f = await fixture(); const changed = vi.fn(); host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  await act(async () => root!.render(<ExecutionBeatAuthor value={f.value} source={f.source} resources={f.resources} disabled={false} onChange={changed} />));
  const set = async (label: string, value: string, kind: 'select' | 'input') => act(async () => { const el=host!.querySelector(`[aria-label="新增动作 ${label}"]`)!; Object.getOwnPropertyDescriptor(kind === 'select' ? HTMLSelectElement.prototype : HTMLInputElement.prototype,'value')!.set!.call(el,value); el.dispatchEvent(new Event(kind === 'select' ? 'change' : 'input',{bubbles:true})); });
  await set('镜头','9','select'); await set('角色对象','actor','select'); await set('实际片段','0','select');
  for(const [label,value] of [['开始秒','0'],['结束秒','2'],['起点X','0'],['起点Z','0'],['终点X','1'],['终点Z','0'],['朝向弧度','0']]) await set(label,value,'input');
  expect(changed).not.toHaveBeenCalled(); await act(async () => (host!.querySelector('button') as HTMLButtonElement).click());
  expect(changed).toHaveBeenCalledTimes(1); expect(JSON.parse(changed.mock.calls[0][0])).toEqual(JSON.parse(f.run()));
});
