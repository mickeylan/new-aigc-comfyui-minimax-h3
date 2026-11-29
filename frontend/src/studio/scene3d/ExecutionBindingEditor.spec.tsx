// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import ExecutionBindingEditor from './ExecutionBindingEditor';
let root: Root; let host: HTMLDivElement;
afterEach(async () => { if (root) await act(async () => root.unmount()); host?.remove(); vi.unstubAllGlobals(); });
const original = { source_hash: 'source', context_revision: 'resources', bindings: [{ character: '甲', object_id: 'a' }], blockers: ['动作未完成'], shots: [{ execution: { actors: [{ targetId: 'a' }] } }] };
const resources = { revision: 'resources', rows: [{ id: 'a', name: '技术演员A', clips: [] }, { id: 'b', name: '技术演员B', clips: [{}] }] };
async function mount(value = JSON.stringify(original), resource: typeof resources | null = resources, disabled = false) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const changed = vi.fn();
  await act(async () => root.render(<ExecutionBindingEditor value={value} characters={['甲', '乙']} resources={resource} disabled={disabled} onChange={changed} />));
  return changed;
}
async function select(character: string, value: string) {
  await act(async () => {
    const el = host.querySelector(`select[aria-label="执行角色 ${character} 对象"]`)!;
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(el, value);
    el.dispatchEvent(new Event('change', { bubbles: true }));
  });
}
it('writes only bindings into JSON, retaining revisions, blockers and old action targets', async () => {
  const changed = await mount(); await select('甲', 'b');
  expect(changed).toHaveBeenCalledTimes(1);
  expect(JSON.parse(changed.mock.calls[0][0])).toEqual({ ...original, bindings: [{ character: '甲', object_id: 'b' }] });
  expect(resources.rows[1].name).toBe('技术演员B');
});
it('prevents double binding and allows explicit removal without guessing replacement', async () => {
  const changed = await mount();
  expect((host.querySelector('select[aria-label="执行角色 乙 对象"] option[value="a"]') as HTMLOptionElement).disabled).toBe(true);
  await select('乙', 'a'); expect(changed).not.toHaveBeenCalled();
  await select('甲', ''); expect(JSON.parse(changed.mock.calls[0][0]).bindings).toEqual([]);
});
it('keeps unknown object declaration visible for explicit replacement', async () => {
  const changed = await mount(JSON.stringify({ ...original, bindings: [{ character: '甲', object_id: 'missing' }] }));
  expect(host.textContent).toContain('失效或非当前对象：missing');
  await select('甲', 'b'); expect(JSON.parse(changed.mock.calls[0][0]).bindings[0].object_id).toBe('b');
});
it.each(['{', JSON.stringify({ ...original, bindings: [{ character: '画外丙', object_id: 'a' }] }), JSON.stringify({ ...original, bindings: [{ character: '甲', object_id: 'a', extra: true }] }), JSON.stringify({ ...original, bindings: [{ character: '甲', object_id: 'a' }, { character: '乙', object_id: 'a' }] })])('does not silently rebuild malformed or unaudited bindings: %s', async value => {
  const changed = await mount(value); expect(host.querySelector('select')).toBeNull(); expect(changed).not.toHaveBeenCalled();
});
it.each([null, { ...resources, revision: 'stale' }])('requires a matching checked resource snapshot', async resource => {
  const changed = await mount(undefined, resource); expect(host.querySelector('select')).toBeNull(); expect(changed).not.toHaveBeenCalled();
});
it('disables selectors during host transactions', async () => {
  await mount(undefined, resources, true);
  expect([...host.querySelectorAll('select')].every(select => select.disabled)).toBe(true);
});
