import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import PerformanceCorrectionPanel from './PerformanceCorrectionPanel';
import { validateScriptShotPlan } from './scriptShotPlan';
vi.mock('./toonflowSets', () => ({ listSetTemplates: () => [] }));
const clip = { index: 0, name: 'walk', duration: 6 };
let host: HTMLDivElement; let root: Root | undefined;
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; host?.remove(); });
const plan = () => validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [],
  shots: [{ id: 'one', order: 1, start: 0, end: 4, camera: null, dialogue: [], execution: { version: 1, actors: [
    { targetId: 'a', targetName: 'a', beats: [{ start: 0, end: 1, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: clip },
      { start: 2, end: 3, from: { x: 1, z: 0 }, to: { x: 2, z: 0 }, yaw: 0, animation: clip }] },
    { targetId: 'b', targetName: 'b', beats: [{ start: 0.5, end: 1.5, from: { x: 5, z: 0 }, to: { x: 6, z: 0 }, yaw: 0, animation: clip },
      { start: 3, end: 4, from: { x: 6, z: 0 }, to: { x: 7, z: 0 }, yaw: 0, animation: clip }] }] } }] });
const box = (left: number, top: number, width: number, height: number) => ({ left, top, right: left + width, bottom: top + height, width, height, x: left, y: top, toJSON: () => ({}) });
async function mount() {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: plan(), targets: [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }, { id: 'b', name: 'b', visible: true, locked: false, animations: [clip] }] as never,
    disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn(), onRanges: vi.fn() };
  await act(async () => root!.render(<PerformanceCorrectionPanel {...props} />));
  await act(async () => { const e = host.querySelector('[aria-label="纠正镜头"]') as HTMLSelectElement;
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(e, 'one'); e.dispatchEvent(new Event('change', { bubbles: true })); });
  await act(async () => (host.querySelector('[aria-label^="选择 a 段1"]') as HTMLButtonElement).click());
  const rowA = host.querySelector('[aria-label="动作轨道 a"] [data-track-row]') as HTMLElement;
  const rowB = host.querySelector('[aria-label="动作轨道 b"] [data-track-row]') as HTMLElement;
  const wrapper = rowA.parentElement!.parentElement as HTMLElement;
  Object.defineProperty(wrapper, 'getBoundingClientRect', { value: () => box(0, 0, 600, 96) });
  Object.defineProperty(rowA, 'getBoundingClientRect', { value: () => box(0, 0, 600, 48) });
  Object.defineProperty(rowB, 'getBoundingClientRect', { value: () => box(0, 48, 600, 48) });
  return { rowA, rowB, wrapper };
}
it('selects beats across two tracks with one drag and replaces picks in both', async () => {
  const { rowA, wrapper } = await mount();
  await act(async () => rowA.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 10, clientY: 10 })));
  expect(host.querySelector('[aria-label="框选范围"]')).not.toBeNull();
  await act(async () => wrapper.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX: 560, clientY: 70 })));
  await act(async () => wrapper.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 560, clientY: 70 })));
  // 0–3.73s over both tracks: a#0, a#1, b#0, b#1
  expect(host.textContent).toContain('已选 4 段');
  expect(host.querySelector('[aria-label="框选范围"]')).toBeNull();
  await act(async () => [...host.querySelectorAll('button')].find(b => b.textContent === '用已选段填入范围清单')!.click());
  expect((host.querySelector('[aria-label="多条范围清单"]') as HTMLTextAreaElement).value).toBe('a 1 2 0\nb 1 2 0');
});
it('keeps a vertical-zero drag on the row under the pointer and ignores clicks on beats', async () => {
  const { rowA, rowB } = await mount();
  await act(async () => rowB.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 150, clientY: 60 })));
  await act(async () => rowB.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 150, clientY: 60 })));
  // A click (zero width) selects nothing, and the panel stays quiet.
  expect(host.querySelector('[aria-label="框选范围"]')).toBeNull();
  const beat = host.querySelector('[aria-label^="选择 a 段1"]') as HTMLElement;
  await act(async () => beat.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 20, clientY: 10 })));
  expect(host.querySelector('[aria-label="框选范围"]')).toBeNull();
  await act(async () => rowA.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 10, clientY: 10 })));
  await act(async () => rowA.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 300, clientY: 10 })));
  expect(host.textContent).toContain('已选 1 段');
});