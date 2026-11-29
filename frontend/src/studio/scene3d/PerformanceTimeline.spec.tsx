import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import Panel from './PerformanceCorrectionPanel';
import { validateScriptShotPlan } from './scriptShotPlan';
let host: HTMLDivElement, root: Root;
afterEach(async () => { await act(async () => root?.unmount()); host?.remove(); vi.unstubAllGlobals(); });
const clip = { index: 0, name: 'rest', duration: 2 };
function plan() { return validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [], shots: [{ id: 'intro', order: 1, start: 0, end: 10, camera: null, dialogue: [] }, { id: 'one', order: 2, start: 10, end: 14, camera: null, dialogue: [], execution: { version: 1, actors: ['a', 'b'].map(id => ({ targetId: id, targetName: id, beats: [0, 1].map(i => ({ start: i * 2, end: i * 2 + 2, from: { x: id === 'a' ? -3 : 3, z: 0 }, to: { x: id === 'a' ? -3 : 3, z: 0 }, yaw: 0, animation: clip, sourceIndex: i })) })) } }] }); }
async function select(label: string, value: string) { await act(async () => { const e = host.querySelector(`[aria-label="${label}"]`) as HTMLSelectElement; Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(e, value); e.dispatchEvent(new Event('change', { bubbles: true })); }); }
const segment = () => host.querySelector('[aria-label="选择 b 段2 2–4秒"]') as HTMLButtonElement;
async function mount() {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: plan(), targets: ['a', 'b'].map(id => ({ id, name: id, visible: true, locked: false, animations: [clip, { index: 1, name: 'raise', duration: 2 }] })), disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn() };
  await act(async () => root.render(<Panel {...props} />)); await select('纠正镜头', 'one'); return props;
}
it('selects a real actor beat on a proportional local-time track without changing source or publishing', async () => {
  const props = await mount(), before = structuredClone(props.plan);
  expect(host.textContent).toContain('全片 10–14 秒'); expect(host.querySelectorAll('[aria-label^="动作轨道 "]')).toHaveLength(2);
  const b = segment(); expect(b.style.left).toBe('50%'); expect(b.style.width).toBe('50%'); expect(b.title).toContain('原段2');
  await act(async () => b.click());
  expect((host.querySelector('[aria-label="纠正角色"]') as HTMLSelectElement).value).toBe('b');
  expect((host.querySelector('[aria-label="纠正动作段"]') as HTMLSelectElement).value).toBe('1'); expect(b.getAttribute('aria-pressed')).toBe('true');
  expect(props.plan).toEqual(before); expect(props.onStage).not.toHaveBeenCalled(); expect(fetch).not.toHaveBeenCalled();
  await select('纠正骨骼片段', '1'); expect(segment().disabled).toBe(true);
});
it.each(['busy', 'stale', 'locked', 'hidden', 'missing'])('blocks %s timeline selections', async mode => {
  const props = await mount();
  if (mode === 'busy') props.disabled = true;
  if (mode === 'stale') props.stale = true;
  if (mode === 'locked') props.targets[1].locked = true;
  if (mode === 'hidden') props.targets[1].visible = false;
  if (mode === 'missing') props.targets.pop();
  await act(async () => root.render(<Panel {...props} />)); expect(segment().disabled).toBe(true);
  await act(async () => segment().click()); expect((host.querySelector('[aria-label="纠正角色"]') as HTMLSelectElement).value).toBe(''); expect(props.onStage).not.toHaveBeenCalled();
});
it.each([0, Number.NaN])('does not render percentage bars for invalid duration %s', async duration => {
  const props = await mount();
  const changed = structuredClone(props.plan); changed.shots[1].end = changed.shots[1].start + duration;
  await act(async () => root.render(<Panel {...props} plan={changed} />)); await select('纠正镜头', 'one');
  expect(host.querySelector('[aria-label="镜内动作时间轴"]')).toBeNull();
});
async function moveCursor(value: string) { await act(async () => {
  const e = host.querySelector('[aria-label="审阅时间游标"]') as HTMLInputElement;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(e, value); e.dispatchEvent(new Event('input', { bubbles: true }));
}); }
it('zooms shared tracks and snaps a local review cursor without applying or playing', async () => {
  const props = await mount(), before = structuredClone(props.plan);
  await select('时间轴缩放', '4'); expect(segment().parentElement!.parentElement!.parentElement!.style.width).toBe('400%');
  await select('时间游标吸附', 'tenth'); await moveCursor('1.26'); expect(host.textContent).toContain('镜内1.300秒 · 全片11.300秒');
  await select('时间游标吸附', 'beat'); await moveCursor('1.7'); expect(host.textContent).toContain('镜内2.000秒 · 全片12.000秒');
  await moveCursor('4'); expect(host.querySelector('[aria-label="游标活动动作"]')!.textContent).toContain('无活动段');
  expect(props.plan).toEqual(before); expect(props.onStage).not.toHaveBeenCalled(); expect(props.onDirty).not.toHaveBeenCalledWith(true); expect(fetch).not.toHaveBeenCalled();
  await act(async () => segment().click()); await select('纠正骨骼片段', '1');
  expect((host.querySelector('[aria-label="审阅时间游标"]') as HTMLInputElement).disabled).toBe(true);
});
it('resets review cursor and zoom when switching plans', async () => {
  const props = await mount(); await select('时间轴缩放', '8'); await moveCursor('3');
  await act(async () => root.render(<Panel {...props} plan={structuredClone(props.plan)} />)); await select('纠正镜头', 'one');
  expect((host.querySelector('[aria-label="时间轴缩放"]') as HTMLSelectElement).value).toBe('1'); expect(host.textContent).toContain('镜内0.000秒');
});
const element = (label: string) => host.querySelector(`[aria-label="${label}"]`) as HTMLInputElement;
async function fillValue(label: string, value: string) { await act(async () => {
  const node = element(label), prototype = node.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(prototype, 'value')!.set!.call(node, value); node.dispatchEvent(new Event('input', { bubbles: true }));
}); }
const stageButton = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存动作纠正')!;
async function chooseBoundary() {
  await select('纠正角色', 'b'); await select('纠正动作段', '0'); await act(async () => element('调整静止动作分界').click());
}
it('edits a shared stationary boundary only as an explicit staged draft with reason', async () => {
  const props = await mount(), before = structuredClone(props.plan); await chooseBoundary();
  expect(element('纠正骨骼片段').disabled).toBe(true); expect(element('拆分动作段').disabled).toBe(true);
  await fillValue('拖动静止动作分界', '3'); expect(props.onStage).not.toHaveBeenCalled(); expect(stageButton().disabled).toBe(true);
  await fillValue('人工动作纠正理由', '人工调整抬手切换时刻，保留对白');
  expect(stageButton().disabled).toBe(false); await act(async () => stageButton().click());
  expect(props.onStage).toHaveBeenCalledExactlyOnceWith({ shotId: 'one', targetId: 'b', beatIndex: 0, animation: clip, boundary: { at: 3 }, reason: '人工调整抬手切换时刻，保留对白' });
  expect(props.plan).toEqual(before); expect(fetch).not.toHaveBeenCalled(); expect(element('纠正镜头').disabled).toBe(true);
});
it.each(['', '0', '4', '2', '-1'])('blocks invalid boundary value %s', async value => {
  await mount(); await chooseBoundary(); await fillValue('静止动作新分界秒', value); await fillValue('人工动作纠正理由', '明确理由'); expect(stageButton().disabled).toBe(true);
});
it.each(['busy', 'stale', 'hidden', 'locked', 'missing'])('blocks %s boundary drafts without publishing', async mode => {
  const props = await mount(); await chooseBoundary(); await fillValue('静止动作新分界秒', '3'); await fillValue('人工动作纠正理由', '明确理由');
  if (mode === 'busy') props.disabled = true; if (mode === 'stale') props.stale = true; if (mode === 'hidden') props.targets[1].visible = false; if (mode === 'locked') props.targets[1].locked = true; if (mode === 'missing') props.targets.pop();
  await act(async () => root.render(<Panel {...props} />)); expect(stageButton().disabled).toBe(true); await act(async () => stageButton().click()); expect(props.onStage).not.toHaveBeenCalled();
});
it('does not offer boundary retiming for last beats, moving or turning pairs', async () => {
  const props = await mount(); await select('纠正角色', 'b'); await select('纠正动作段', '1'); expect(element('调整静止动作分界').disabled).toBe(true);
  const changed = structuredClone(props.plan); changed.shots[1].execution!.actors![1].beats[1].yaw = .5;
  await act(async () => root.render(<Panel {...props} plan={changed} />)); await select('纠正镜头', 'one'); await select('纠正角色', 'b'); await select('纠正动作段', '0'); expect(element('调整静止动作分界').disabled).toBe(true);
});
it('clears the track and selected beat on plan replacement', async () => {
  const props = await mount(); await act(async () => segment().click());
  await act(async () => root.render(<Panel {...props} plan={structuredClone(props.plan)} />));
  expect(host.querySelector('[aria-label="镜内动作时间轴"]')).toBeNull(); expect((host.querySelector('[aria-label="纠正动作段"]') as HTMLSelectElement).value).toBe('');
});
function gapPlan() { return validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [],
  shots: [{ id: 'gap', order: 1, start: 0, end: 6, camera: null, dialogue: [], execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [
    { start: 0, end: 1, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: clip, sourceIndex: 0 },
    { start: 3, end: 5, from: { x: 0, z: 0 }, to: { x: 0, z: 0 }, yaw: 0, animation: clip, sourceIndex: 1 }] }] } }] }); }
function twoShotPlan() { return validateScriptShotPlan({ version: 1, sceneId: 's', heading: 'h', location: 'l', sourceFingerprint: 'src', sceneFingerprint: 'rev', diagnostics: [], action: [],
  shots: [{ id: 'one', order: 1, start: 0, end: 4, camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, dialogue: [], execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [
    { start: 0, end: 1, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: clip },
    { start: 1, end: 2, from: { x: 1, z: 0 }, to: { x: 2, z: 0 }, yaw: 0, animation: clip }] }] } },
    { id: 'two', order: 2, start: 4, end: 8, camera: { position: [0, 3, 8], target: [0, 0, 0], fov: 50 }, dialogue: [], execution: { version: 1, actors: [{ targetId: 'a', targetName: 'a', beats: [
      { start: 0, end: 1, from: { x: 9, z: 9 }, to: { x: 9, z: 9 }, yaw: 0, animation: clip }] }] } }] }); }
async function setValue(label: string, value: string, kind: 'input' | 'textarea' = 'input') { await act(async () => {
  const e = host.querySelector(`[aria-label="${label}"]`) as HTMLInputElement | HTMLTextAreaElement;
  const proto = kind === 'textarea' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(e, value); e.dispatchEvent(new Event('input', { bubbles: true }));
}); }
async function mountGap(onMove = vi.fn()) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: gapPlan(), targets: [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }], disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn(), onMove };
  await act(async () => root.render(<Panel {...props} />)); await select('纠正镜头', 'gap'); await act(async () => (host.querySelector('[aria-label="选择 a 段1 0–1秒"]') as HTMLButtonElement).click());
  return props;
}
it('stages a dragged beat start through onMove without editing the plan or painting the viewport', async () => {
  const props = await mountGap(), before = structuredClone(props.plan);
  expect(host.querySelector('[aria-label="移动所选动作段"]')).not.toBeNull();
  await act(async () => (host.querySelector('[aria-label="移动所选动作段"]') as HTMLInputElement).click());
  expect(host.textContent).toContain('不得越过相邻段'); expect(host.textContent).toContain('待暂存：段1 0–1.000秒（原0–1秒）');
  await setValue('移动起点秒', '1.5'); await setValue('人工动作纠正理由', '把起步提前，需重看接触', 'textarea');
  expect(host.textContent).toContain('段1 1.5–2.500秒（原0–1秒）');
  expect((host.querySelector('button') as HTMLButtonElement)).toBeTruthy();
  const stage = [...host.querySelectorAll('button')].find(b => b.textContent === '暂存动作段移动') as HTMLButtonElement;
  expect(stage.disabled).toBe(false);
  await act(async () => stage.click());
  expect(props.onMove).toHaveBeenCalledExactlyOnceWith({ shotId: 'gap', targetId: 'a', beatIndex: 0, start: 1.5, reason: '把起步提前，需重看接触' });
  expect(props.onStage).not.toHaveBeenCalled(); expect(props.plan).toEqual(before); expect(fetch).not.toHaveBeenCalled();
});
it('blocks staging without a reason or when the move would cross the next beat', async () => {
  const props = await mountGap(); await act(async () => (host.querySelector('[aria-label="移动所选动作段"]') as HTMLInputElement).click());
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存动作段移动') as HTMLButtonElement;
  await setValue('移动起点秒', '1.5'); expect(stage().disabled).toBe(true);
  await setValue('人工动作纠正理由', '理由', 'textarea'); expect(stage().disabled).toBe(false);
  await setValue('移动起点秒', '4.5'); expect(stage().disabled).toBe(true); expect(host.textContent).toContain('不越过前后段');
  await act(async () => stage().click()); expect(props.onMove).not.toHaveBeenCalled();
  await setValue('移动起点秒', '-1'); expect(stage().disabled).toBe(true);
  await act(async () => (host.querySelector('[aria-label="移动所选动作段"]') as HTMLInputElement).click());
  expect((host.querySelector('[aria-label="移动所选动作段"]') as HTMLInputElement).checked).toBe(false);
  expect(props.onDirty).toHaveBeenLastCalledWith(false);
});
it('exposes no move option when the host does not supply onMove, and disables it while busy', async () => {
  const props = await mountGap(); await act(async () => root.render(<Panel {...props} onMove={undefined} />)); await select('纠正镜头', 'gap');
  expect(host.querySelector('[aria-label="移动所选动作段"]')).toBeNull();
  const withMove = await mountGap(); await act(async () => root.render(<Panel {...withMove} disabled />)); await select('纠正镜头', 'gap');
  expect((host.querySelector('[aria-label="移动所选动作段"]') as HTMLInputElement).disabled).toBe(true);
});
async function mountGroup(onGroup = vi.fn()) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: gapPlan(), targets: [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }], disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn(), onGroup };
  await act(async () => root.render(<Panel {...props} />)); await select('纠正镜头', 'gap'); await act(async () => (host.querySelector('[aria-label="选择 a 段1 0–1秒"]') as HTMLButtonElement).click());
  return props;
}
it('stages a contiguous run shift through onGroup and refuses a colliding or empty run', async () => {
  const props = await mountGroup(), before = structuredClone(props.plan);
  await act(async () => (host.querySelector('[aria-label="整组平移连续段"]') as HTMLInputElement).click());
  expect(host.textContent).toContain('不与范围外相邻段重叠');
  expect(host.textContent).toContain('待暂存：段1–段1（1段）整体平移0秒');
  await select('整组止段', '1'); await setValue('整组平移量秒', '0.5'); await setValue('人工动作纠正理由', '两段一起提前，需重看接触', 'textarea');
  expect(host.textContent).toContain('段1–段2（2段）整体平移0.5秒');
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存整组平移') as HTMLButtonElement;
  expect(stage().disabled).toBe(false);
  await act(async () => stage().click());
  expect(props.onGroup).toHaveBeenCalledExactlyOnceWith({ shotId: 'gap', targetId: 'a', fromIndex: 0, toIndex: 1, delta: .5, reason: '两段一起提前，需重看接触' });
  expect(props.onStage).not.toHaveBeenCalled(); expect(props.plan).toEqual(before); expect(fetch).not.toHaveBeenCalled();
});
it('blocks a group shift that would cross the beat after the run, and hides the entry without onGroup', async () => {
  const props = await mountGroup();
  await act(async () => (host.querySelector('[aria-label="整组平移连续段"]') as HTMLInputElement).click());
  await setValue('人工动作纠正理由', '理由', 'textarea');
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存整组平移') as HTMLButtonElement;
  await setValue('整组平移量秒', '2.5'); expect(stage().disabled).toBe(true);
  await setValue('整组平移量秒', '-1'); expect(stage().disabled).toBe(true); expect(host.textContent).toContain('整组平移须填写理由');
  await act(async () => stage().click()); expect(props.onGroup).not.toHaveBeenCalled();
  await act(async () => root.render(<Panel {...props} onGroup={undefined} />)); await select('纠正镜头', 'gap');
  expect(host.querySelector('[aria-label="整组平移连续段"]')).toBeNull();
});
async function mountRanges(onRanges = vi.fn()) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: gapPlan(), targets: [{ id: 'a', name: '甲', visible: true, locked: false, animations: [clip] }], disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn(), onRanges };
  await act(async () => root.render(<Panel {...props} />)); await select('纠正镜头', 'gap'); await act(async () => (host.querySelector('[aria-label="选择 a 段1 0–1秒"]') as HTMLButtonElement).click());
  return props;
}
it('stages several ranges at once through onRanges and shows the parsed preview', async () => {
  const props = await mountRanges(), before = structuredClone(props.plan);
  await act(async () => (host.querySelector('[aria-label="多条整组平移"]') as HTMLInputElement).click());
  await setValue('多条范围清单', 'a 1 1 0.5\na 2 2 -0.5', 'textarea');
  await setValue('人工动作纠正理由', '两处一前一后，需重看接触', 'textarea');
  expect(host.textContent).toContain('待暂存：2条范围');
  expect(host.textContent).toContain('段1–段1+0.5秒 / 段2–段2-0.5秒');
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存多条整组平移') as HTMLButtonElement;
  expect(stage().disabled).toBe(false);
  await act(async () => stage().click());
  expect(props.onRanges).toHaveBeenCalledExactlyOnceWith({ shotId: 'gap', reason: '两处一前一后，需重看接触',
    ranges: [{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }, { targetId: 'a', fromIndex: 1, toIndex: 1, delta: -.5 }] });
  expect(props.onStage).not.toHaveBeenCalled(); expect(props.plan).toEqual(before); expect(fetch).not.toHaveBeenCalled();
});
it('refuses unparsable lines, unknown roles, zero deltas and a missing reason, and hides without onRanges', async () => {
  const props = await mountRanges();
  await act(async () => (host.querySelector('[aria-label="多条整组平移"]') as HTMLInputElement).click());
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存多条整组平移') as HTMLButtonElement;
  await setValue('多条范围清单', 'a 1', 'textarea'); await setValue('人工动作纠正理由', '理由', 'textarea');
  expect(stage().disabled).toBe(true); expect(host.textContent).toContain('含无法解析的行');
  await setValue('多条范围清单', 'b 1 1 0.5', 'textarea'); expect(stage().disabled).toBe(true);
  await setValue('多条范围清单', 'a 1 1 0', 'textarea'); expect(stage().disabled).toBe(true);
  await setValue('多条范围清单', 'a 1 1 0.5', 'textarea'); expect(stage().disabled).toBe(false);
  await act(async () => stage().click());
  expect(props.onRanges).toHaveBeenCalledWith({ shotId: 'gap', reason: '理由', ranges: [{ targetId: 'a', fromIndex: 0, toIndex: 0, delta: .5 }] });
  await act(async () => root.render(<Panel {...props} onRanges={undefined} />)); await select('纠正镜头', 'gap');
  expect(host.querySelector('[aria-label="多条整组平移"]')).toBeNull();
});
it('multi-picks timeline beats with Shift/Ctrl, merges contiguous runs and fills the range list', async () => {
  const props = await mountRanges();
  const beat = (index: number) => host.querySelector(`[aria-label="选择 a 段${index} "]`) as HTMLButtonElement | null;
  const list = (index: number) => [...host.querySelectorAll('button')].find(b => b.getAttribute('aria-label')?.startsWith(`选择 a 段${index} `)) as HTMLButtonElement;
  await act(async () => list(1).dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true })));
  await act(async () => list(2).dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true })));
  expect(host.textContent).toContain('已选 2 段');
  expect(props.onRanges).not.toHaveBeenCalled();
  await act(async () => [...host.querySelectorAll('button')].find(b => b.textContent === '用已选段填入范围清单')!.click());
  expect((host.querySelector('[aria-label="多条范围清单"]') as HTMLTextAreaElement).value).toBe('a 1 2 0');
  expect(host.textContent).toContain('待暂存：1条范围');
  await act(async () => list(2).dispatchEvent(new MouseEvent('click', { bubbles: true, ctrlKey: true })));
  expect(host.textContent).toContain('已选 1 段');
  await act(async () => [...host.querySelectorAll('button')].find(b => b.textContent === '清空多选')!.click());
  expect(host.textContent).toContain('可在时间轴上 Shift 或 Ctrl 点段多选');
  expect(beat(3)).toBeNull();
});
it('band-selects beats by dragging across a track and replaces that actor picks', async () => {
  const props = await mountRanges();
  const track = host.querySelector('[aria-label="动作轨道 a"] div.relative') as HTMLElement;
  Object.defineProperty(track, 'getBoundingClientRect', { value: () => ({ left: 0, top: 0, right: 600, bottom: 48, width: 600, height: 48, x: 0, y: 0, toJSON: () => ({}) }) });
  const box = track.parentElement!.parentElement as HTMLElement;
  Object.defineProperty(box, 'getBoundingClientRect', { value: () => ({ left: 0, top: 0, right: 600, bottom: 48, width: 600, height: 48, x: 0, y: 0, toJSON: () => ({}) }) });
  await act(async () => track.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 50 })));
  expect(host.querySelector('[aria-label="框选范围"]')).not.toBeNull();
  await act(async () => track.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX: 350 })));
  await act(async () => track.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 350 })));
  expect(host.textContent).toContain('已选 2 段');
  expect(host.querySelector('[aria-label="框选范围"]')).toBeNull();
  await act(async () => track.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 400 })));
  await act(async () => track.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 500 })));
  expect(host.textContent).toContain('已选 1 段');
  await act(async () => [...host.querySelectorAll('button')].find(b => b.textContent === '用已选段填入范围清单')!.click());
  expect((host.querySelector('[aria-label="多条范围清单"]') as HTMLTextAreaElement).value).toBe('a 2 2 0');
  expect(props.onRanges).not.toHaveBeenCalled();
});
async function mountRelocate(onRelocate = vi.fn()) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('offline only'); }));
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const props = { plan: twoShotPlan(), targets: [{ id: 'a', name: 'a', visible: true, locked: false, animations: [clip] }], disabled: false, stale: false, onDirty: vi.fn(), onStage: vi.fn(), onRelocate };
  await act(async () => root.render(<Panel {...props} />)); await select('纠正镜头', 'one'); await act(async () => (host.querySelector('[aria-label="选择 a 段2 1–2秒"]') as HTMLButtonElement).click());
  return props;
}
it('stages a cross-shot move only with explicit joining poses and never applies it', async () => {
  const props = await mountRelocate(), before = structuredClone(props.plan);
  await act(async () => (host.querySelector('[aria-label="跨镜移动所选段"]') as HTMLButtonElement).click());
  expect((host.querySelector('[aria-label="跨镜目标镜头"]') as HTMLSelectElement).value).toBe('two');
  await setValue('人工动作纠正理由', '把第二段挪到下一镜前置', 'textarea');
  const stage = () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存跨镜移动') as HTMLButtonElement;
  expect(stage().disabled).toBe(false);
  await setValue('跨镜起点X', '9'); await setValue('跨镜起点Z', '9');
  expect(stage().disabled).toBe(false);
  await setValue('跨镜终点X', '');
  expect(stage().disabled).toBe(true);
  await setValue('跨镜终点X', '9'); await setValue('跨镜终点Z', '9');
  await act(async () => stage().click());
  expect(props.onRelocate).toHaveBeenCalledExactlyOnceWith({ fromShotId: 'one', toShotId: 'two', targetId: 'a', beatIndex: 1, start: 1,
    reason: '把第二段挪到下一镜前置', from: { x: 9, z: 9 }, to: { x: 9, z: 9 } });
  expect(props.onStage).not.toHaveBeenCalled(); expect(props.plan).toEqual(before); expect(fetch).not.toHaveBeenCalled();
});
it('surfaces the join rejection from the host and hides the entry without onRelocate', async () => {
  const onRelocate = vi.fn(() => { throw Error('目标镜姿态不连续：上一段终点(9, 9)与下一段起点(1, 0)不衔接'); });
  const props = await mountRelocate(onRelocate);
  await act(async () => (host.querySelector('[aria-label="跨镜移动所选段"]') as HTMLButtonElement).click());
  await setValue('人工动作纠正理由', '理由', 'textarea');
  await act(async () => [...host.querySelectorAll('button')].find(b => b.textContent === '暂存跨镜移动')!.click());
  expect(host.textContent).toContain('目标镜姿态不连续');
  await act(async () => root.render(<Panel {...props} onRelocate={undefined} />)); await select('纠正镜头', 'one');
  expect(host.querySelector('[aria-label="跨镜移动所选段"]')).toBeNull();
});
