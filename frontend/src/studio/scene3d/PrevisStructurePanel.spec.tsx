import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import PrevisStructurePanel from './PrevisStructurePanel';
import { validateScriptShotPlan, type ScriptShotPlan } from './scriptShotPlan';
const clip = { index: 0, name: 'walk', duration: 6 };
let host: HTMLDivElement; let root: Root | undefined;
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; host?.remove(); });
const plan = (): ScriptShotPlan => validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [],
  shots: [
    { id: 'one', order: 1, start: 0, end: 2, camera: null, dialogue: [{ index: 1, speaker: 'A', line: '甲', start: 0.2, end: 1 }], execution: { version: 1, actors: [
      { targetId: 'a', targetName: '甲', beats: [{ start: 0, end: 1, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: clip },
        { start: 1, end: 2, from: { x: 1, z: 0 }, to: { x: 2, z: 0 }, yaw: 0, animation: clip }] }] } },
    { id: 'two', order: 2, start: 2, end: 4, camera: null, dialogue: [], execution: { version: 1, actors: [
      { targetId: 'a', targetName: '甲', beats: [{ start: 0, end: 1, from: { x: 2, z: 0 }, to: { x: 3, z: 0 }, yaw: 0, animation: clip }] }] } }] });
async function mount(props: Partial<React.ComponentProps<typeof PrevisStructurePanel>> = {}) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const all = { plan: plan(), disabled: false, onReorder: vi.fn(), onGroupRelocate: vi.fn(), ...props };
  await act(async () => root!.render(<PrevisStructurePanel {...all} />));
  return all;
}
const select = async (label: string, value: string) => act(async () => {
  const element = host.querySelector(`[aria-label="${label}"]`) as HTMLSelectElement;
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(element, value);
  element.dispatchEvent(new Event('change', { bubbles: true }));
});
const input = async (label: string, value: string) => act(async () => {
  const element = host.querySelector(`[aria-label="${label}"]`) as HTMLInputElement;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(element, value);
  element.dispatchEvent(new Event('input', { bubbles: true }));
});
const button = (label: string) => host.querySelector(`[aria-label="${label}"]`) as HTMLButtonElement;
it('stages a whole-shot reorder with the chosen order and reason, without touching the plan', async () => {
  const props = await mount(), before = structuredClone(props.plan);
  expect(button('暂存整镜重排').disabled).toBe(true);
  await select('重排镜头', 'one'); await input('重排目标顺序', '2'); await input('整镜重排理由', '把带台词的开场后移');
  expect(host.textContent).toContain('重排后全片秒会变化');
  await act(async () => button('暂存整镜重排').click());
  expect(props.onReorder).toHaveBeenCalledWith({ shotId: 'one', toOrder: 2, reason: '把带台词的开场后移' });
  expect(props.plan).toEqual(before);
});
it('converts one-based beat inputs to zero-based indexes for the group move', async () => {
  const props = await mount();
  expect(button('暂存跨镜整组搬运').disabled).toBe(true);
  await select('整组搬运源镜', 'one'); await select('整组搬运角色', 'a');
  expect([...host.querySelectorAll('[aria-label="整组搬运目标镜"] option')].map(option => (option as HTMLOptionElement).value)).toEqual(['', 'two']);
  await select('整组搬运目标镜', 'two');
  await input('整组搬运起段', '1'); await input('整组搬运止段', '2'); await input('整组搬运起点秒', '0'); await input('整组搬运理由', '两段整体后移');
  expect(host.textContent).toContain('待暂存：one 段1–2（该角色共2段）→ two 从0秒起');
  await act(async () => button('暂存跨镜整组搬运').click());
  expect(props.onGroupRelocate).toHaveBeenCalledWith({ fromShotId: 'one', toShotId: 'two', targetId: 'a', fromIndex: 0, toIndex: 1, start: 0, reason: '两段整体后移' });
});
it('shows the refusal text and stays disabled while busy', async () => {
  const onReorder = vi.fn(() => { throw Error('该镜已在目标顺序上'); });
  await mount({ onReorder });
  await select('重排镜头', 'two'); await input('重排目标顺序', '2'); await input('整镜重排理由', 'x');
  await act(async () => button('暂存整镜重排').click());
  expect(host.textContent).toContain('该镜已在目标顺序上');
  await act(async () => root!.unmount()); root = undefined;
  await mount({ disabled: true });
  expect(button('暂存整镜重排').disabled).toBe(true);
  expect(button('暂存跨镜整组搬运').disabled).toBe(true);
});
it('renders nothing when the host offers no structure callbacks', async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  await act(async () => root!.render(<PrevisStructurePanel plan={plan()} disabled={false} />));
  expect(host.textContent).toBe('');
});