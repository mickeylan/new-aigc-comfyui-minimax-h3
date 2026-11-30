// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { webcrypto } from 'node:crypto';
import { afterEach, expect, it, vi } from 'vitest';
import DirectorSourcePanel from './DirectorSourcePanel';
import { snapshotDirectorSource } from './directorSource';
import { encodeExecutionDraft } from './executionDraftFile';

let root: Root | undefined; let host: HTMLDivElement | undefined;
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; host?.remove(); vi.unstubAllGlobals(); });
const flush = () => act(async () => { await new Promise(resolve => setTimeout(resolve, 15)); });
const sourceScene = { id: 2, project_id: 1, title: '门口', content: '他推门，停步。', location: '客栈', director_source_stale: false };
const sourceShot = { id: 9, scene_id: 2, order: 1, duration: 3, performance: '推门后停步', dialogue: '', action_timeline: [] };
async function mount(fetcher: typeof fetch, props: Partial<React.ComponentProps<typeof DirectorSourcePanel>> = {}) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('crypto', webcrypto); vi.stubGlobal('fetch', fetcher);
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  await act(async () => root!.render(<DirectorSourcePanel disabled={false} {...props} />)); await flush();
}
async function choose(label: string, value: string) {
  await act(async () => { const element = host!.querySelector(`[aria-label="${label}"]`)!; Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(element, value); element.dispatchEvent(new Event('change', { bubbles: true })); }); await flush();
}
async function read() { await act(async () => host!.querySelector('button')!.click()); await flush(); }
const response = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });

it('AI建景下一步只预选来源场次，读取导演结果仍需人工点击', async () => {
  const fetcher = vi.fn(async (url: any) => url === '/api/projects' ? response([{ id: 1, title: '项目' }]) : response({ scenes: [sourceScene] }));
  await mount(fetcher, { initialSource: { projectId: 1, sceneId: 2 } });
  await vi.waitFor(() => expect((host!.querySelector('[aria-label="导演来源场次"]') as HTMLSelectElement).value).toBe('2'));
  expect((host!.querySelector('[aria-label="导演来源项目"]') as HTMLSelectElement).value).toBe('1');
  expect(fetcher.mock.calls.some(([url]) => String(url).includes('/studio-execution/'))).toBe(false);
});

it.each(['none', 'description', 'dialogue_fragments', 'continues_to_next'])('checks the full reviewed dialogue projection before planning: %s', async changed => {
  const reviewedShot = { ...sourceShot, description: '若琳转身', continues_from_previous: false, continues_to_next: true,
    dialogue_fragments: [{ dialogue_id: 3, group_key: 'speech:3', start_rune: 0, end_rune: 2, text: '姐姐', character: '若彤', speech_type: 'dialogue', speaker_label: '若彤' }] };
  const authoritativeShot = structuredClone(reviewedShot);
  if (changed === 'description') authoritativeShot.description = '若琳站定';
  if (changed === 'dialogue_fragments') authoritativeShot.dialogue_fragments[0].text = '妹妹';
  if (changed === 'continues_to_next') authoritativeShot.continues_to_next = false;
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response({ shots: [reviewedShot] });
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene: sourceScene, shots: [authoritativeShot] } });
    if (url.endsWith('/studio-execution/plan')) return response({ plan: { source_hash: 'hash', context_revision: 'resources', objects: [] }, persisted: false, applied: false });
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher, { captureExecutionContext: async () => ({ revision: 'resources', assets: [], objects: [] }) });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await vi.waitFor(() => expect(host!.textContent).toContain('已读取 1 镜'));
  await clickText('生成待审3D执行草稿（文本模型）');
  if (changed === 'none') await vi.waitFor(() => expect(fetcher.mock.calls.filter(([url]) => url.endsWith('/plan'))).toHaveLength(1));
  else {
    await vi.waitFor(() => expect(host!.textContent).toContain('导演来源已变化'));
    expect(fetcher.mock.calls.filter(([url]) => url.endsWith('/plan'))).toHaveLength(0);
  }
});

it.each(['scene', 'disabled', 'unmount'])('stops a late planning source response before reading editor resources: %s', async invalidation => {
  let resolveSource!: (value: Response) => void;
  const capture = vi.fn(async () => ({ revision: 'resources', assets: [], objects: [] }));
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response([sourceShot]);
    if (url.endsWith('/studio-execution/source')) return new Promise<Response>(resolve => { resolveSource = resolve; });
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher, { captureExecutionContext: capture });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await vi.waitFor(() => expect(host!.textContent).toContain('已读取 1 镜'));
  await clickText('生成待审3D执行草稿（文本模型）');
  await vi.waitFor(() => expect(resolveSource).toBeTypeOf('function'));
  if (invalidation === 'scene') await choose('导演来源场次', '');
  else if (invalidation === 'disabled') await act(async () => root!.render(<DirectorSourcePanel disabled captureExecutionContext={capture} />));
  else { await act(async () => root!.unmount()); root = undefined; }
  await act(async () => resolveSource(response({ source_hash: 'hash', source: { scene: sourceScene, shots: [sourceShot] } })));
  await flush();
  expect(capture).not.toHaveBeenCalled();
  expect(fetcher.mock.calls.filter(([url]) => url.endsWith('/plan'))).toHaveLength(0);
  expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();
});

it.each(['source', 'plan'])('cancels local planning at %s, preserves source and discards late results even during a new request', async phase => {
  const deferred: ((value: Response) => void)[] = [];
  const signals: AbortSignal[] = [];
  const capture = vi.fn(async () => ({ revision: 'resources', assets: [], objects: [] }));
  const fetcher = vi.fn(async (url: any, options: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response([sourceShot]);
    if (url.endsWith(`/studio-execution/${phase}`)) {
      signals.push(options.signal);
      return new Promise<Response>(resolve => deferred.push(resolve));
    }
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene: sourceScene, shots: [sourceShot] } });
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher, { captureExecutionContext: capture });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await vi.waitFor(() => expect(host!.textContent).toContain('已读取 1 镜'));
  await clickText('生成待审3D执行草稿（文本模型）');
  await vi.waitFor(() => expect(deferred).toHaveLength(1));
  await clickText('取消本地规划等待');
  expect(signals[0].aborted).toBe(true);
  expect(host!.textContent).toContain('不代表已撤销或退费');
  expect(host!.textContent).toContain('已读取 1 镜');
  expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();
  await clickText('生成待审3D执行草稿（文本模型）');
  await vi.waitFor(() => expect(deferred).toHaveLength(2));
  const late = phase === 'source' ? { source_hash: 'hash', source: { scene: sourceScene, shots: [sourceShot] } } : { plan: { source_hash: 'hash', context_revision: 'resources' }, persisted: false, applied: false };
  const capturesBefore = capture.mock.calls.length;
  await act(async () => deferred[0](response(late))); await flush();
  expect(capture).toHaveBeenCalledTimes(capturesBefore);
  expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();
  expect([...host!.querySelectorAll('button')].some(b => b.textContent === '取消本地规划等待')).toBe(true);
  expect(signals[1].aborted).toBe(false);
  await clickText('取消本地规划等待');
  await act(async () => deferred[1](response(late))); await flush();
  expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();
});

it('requires explicit selection and reads original director data only through GET, never a model or generation endpoint', async () => {
  const calls: Array<{ url: string; method: string }> = [];
  await mount(vi.fn(async (url: any, options: any) => {
    calls.push({ url, method: options.method });
    if (url === '/api/projects') return response([{ id: 1, title: '已有小说项目' }]);
    if (url === '/api/projects/1') return response({ scenes: [sourceScene] });
    if (url === '/api/projects/1/scenes/2/shots') return response([sourceShot]);
    throw Error('unexpected endpoint');
  }));
  expect(host!.querySelector('button')!.disabled).toBe(true);
  await choose('导演来源项目', '1'); expect(host!.querySelector('button')!.disabled).toBe(true);
  await choose('导演来源场次', '2'); await read();
  expect(host!.textContent).toContain('已读取 1 镜');
  expect(host!.textContent).toContain('推门后停步');
  expect(host!.textContent).toContain('尚未绑定');
  expect(calls.every(call => call.method === 'GET')).toBe(true);
  expect(calls.filter(call => call.url.endsWith('/shots'))).toHaveLength(1);
  await choose('导演来源场次', ''); expect(host!.querySelector('[aria-label="导演来源快照"]')).toBeNull();
});

it('ignores late reads after changing source even if a server ignores AbortSignal', async () => {
  let resolveShots!: (value: Response) => void;
  await mount(vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return new Promise<Response>(resolve => { resolveShots = resolve; });
    return response({ scenes: [sourceScene] });
  }));
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await choose('导演来源项目', '');
  await act(async () => resolveShots(response([sourceShot]))); await flush();
  expect(host!.querySelector('[aria-label="导演来源快照"]')).toBeNull();
  expect(host!.querySelector('[role="alert"]')).toBeNull();
});

it('surfaces backend errors and stale director sources, never reports success', async () => {
  let mode = 'error';
  await mount(vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return mode === 'error' ? response({ error: '镜头读取失败' }, 503) : response([sourceShot]);
    return response({ scenes: [{ ...sourceScene, director_source_stale: mode === 'stale' }] });
  }));
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  expect(host!.textContent).toContain('镜头读取失败'); expect(host!.textContent).not.toContain('已读取 1 镜');
  mode = 'stale'; await read();
  expect(host!.textContent).toContain('导演来源已过期'); expect(host!.querySelector('[aria-label="导演来源快照"]')).toBeNull();
});

async function clickText(text: string) {
  await act(async () => [...host!.querySelectorAll('button')].find(b => b.textContent === text)!.click()); await flush();
}
async function editReview(value: string) {
  await act(async () => {
    const element = host!.querySelector('[aria-label="人工建景要求 JSON"]')!;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
async function executionFixture() {
  const apply = vi.fn(async () => {});
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene: sourceScene, shots: [sourceShot] } });
    if (url.endsWith('/studio-execution/plan')) return response({ plan: { source_hash: 'hash', context_revision: 'resources', objects: [{ id: 'door', name: '门' }] }, persisted: false, applied: false });
    if (url.endsWith('/shots')) return response([sourceShot]);
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher, { captureExecutionContext: async () => ({ revision: 'resources' } as any), onApplyExecution: apply });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await clickText('生成待审3D执行草稿（文本模型）');
  const snapshot = await snapshotDirectorSource(1, sourceScene, [sourceShot]);
  const review = { version: 1, sourceRevision: snapshot.revision, sourceContent: sourceScene.content,
    entities: [{ id: 'door', label: '门', count: 1, objectIds: ['door'], basis: { kind: 'fact', start: 2, end: 3, quote: '门' } }], relations: [], unresolved: [] };
  return { apply, review, fetcher };
}
it('stages explicit source-role bindings through checked resources and existing undo without scene or model calls', async () => {
  const scene = { ...sourceScene, character_roles_set: true, visible_characters: '甲', characters: '甲，画外乙' };
  const plan = { source_hash: 'hash', context_revision: 'resources', bindings: [], blockers: ['原动作仍待修'] };
  const apply = vi.fn();
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene, shots: [sourceShot] } });
    if (url.endsWith('/studio-execution/plan')) return response({ plan, persisted: false, applied: false });
    if (url.endsWith('/shots')) return response([sourceShot]);
    return response({ scenes: [scene] });
  });
  await mount(fetcher, { onApplyExecution: apply, captureExecutionContext: async () => ({ revision: 'resources', assets: [{ id: 'object:actor', name: '演员', clips: [] }], objects: [{ id: 'actor', name: '技术演员', asset_id: 'object:actor', position: [0, 0, 0], rotation: [0, 0, 0], scale: [1, 1, 1] }] }) });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await clickText('生成待审3D执行草稿（文本模型）');
  await clickText('检查当前3D执行资源（不调用模型）');
  await clickText('修订执行草稿（本地，不调用模型）');
  expect(host!.querySelector('[aria-label="执行角色 画外乙 对象"]')).toBeNull();
  const calls = fetcher.mock.calls.length;
  await choose('执行角色 甲 对象', 'actor');
  expect(currentPlan()).toEqual(plan); // Only the editing buffer has changed.
  await clickText('暂存修订并重新审阅（不应用）');
  expect(currentPlan()).toEqual({ ...plan, bindings: [{ character: '甲', object_id: 'actor' }] });
  expect(applicationButton().disabled).toBe(true); expect(apply).not.toHaveBeenCalled();
  expect(fetcher).toHaveBeenCalledTimes(calls);
  await clickText(undoLabel); expect(currentPlan()).toEqual(plan);
});

it('stages an attached action clip selection through the real JSON buffer and undo without applying', async () => {
  const scene = { ...sourceScene, characters: '甲' };
  const plan = { source_hash: 'hash', context_revision: 'resources', bindings: [{ character: '甲', object_id: 'actor' }], blockers: ['语义未验收'], shots: [{ shot_id: 9, execution: { version: 1, actors: [{ targetId: 'actor', targetName: '技术演员', beats: [{ start: 0, end: 3, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: { index: 0, name: 'old', duration: 1 } }] }] } }] };
  const apply = vi.fn();
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene, shots: [sourceShot] } });
    if (url.endsWith('/studio-execution/plan')) return response({ plan, persisted: false, applied: false });
    if (url.endsWith('/shots')) return response([sourceShot]);
    return response({ scenes: [scene] });
  });
  await mount(fetcher, { onApplyExecution: apply, captureExecutionContext: async () => ({ revision: 'resources', assets: [{ id: 'object:actor', name: '演员', clips: [{ id: '0:clip', name: 'selected', duration: 1.25 }] }], objects: [{ id: 'actor', name: '技术演员', asset_id: 'object:actor', position: [0, 0, 0], rotation: [0, 0, 0], scale: [1, 1, 1] }] }) });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await clickText('生成待审3D执行草稿（文本模型）'); await clickText('检查当前3D执行资源（不调用模型）');
  await clickText('修订执行草稿（本地，不调用模型）');
  const calls = fetcher.mock.calls.length;
  await choose('镜9 对象actor 动作段1 片段', '0'); expect(currentPlan()).toEqual(plan);
  await clickText('暂存修订并重新审阅（不应用）');
  const expected = structuredClone(plan); expected.shots[0].execution.actors[0].beats[0].animation = { index: 0, name: 'selected', duration: 1.25 };
  expect(currentPlan()).toEqual(expected); expect(applicationButton().disabled).toBe(true);
  expect(fetcher).toHaveBeenCalledTimes(calls); expect(apply).not.toHaveBeenCalled();
  await clickText(undoLabel); expect(currentPlan()).toEqual(plan);
});

it('stages an explicit root path edit through the panel, preserving source, time and blockers then undoes it without application', async () => {
  const scene = { ...sourceScene, characters: '甲' };
  const beat = { start: 0, end: 3, sourceIndex: 0, from: { x: 0, z: 0 }, to: { x: 1, z: 0 }, yaw: 0, animation: { index: 0, name: 'walk', duration: 4 }, timing: { sourceIn: .1, rate: .5 } };
  const plan = { source_hash: 'hash', context_revision: 'resources', bindings: [{ character: '甲', object_id: 'actor' }], blockers: ['语义未验收'], shots: [{ shot_id: 9, duration: 3, execution: { version: 1, actors: [{ targetId: 'actor', targetName: '技术演员', beats: [beat] }] } }] };
  const apply = vi.fn();
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/studio-execution/source')) return response({ source_hash: 'hash', source: { scene, shots: [sourceShot] } });
    if (url.endsWith('/studio-execution/plan')) return response({ plan, persisted: false, applied: false });
    if (url.endsWith('/shots')) return response([sourceShot]);
    return response({ scenes: [scene] });
  });
  await mount(fetcher, { onApplyExecution: apply, captureExecutionContext: async () => ({ revision: 'resources', assets: [{ id: 'object:actor', name: '演员', clips: [{ id: '0:clip', name: 'walk', duration: 4 }] }], objects: [{ id: 'actor', name: '技术演员', asset_id: 'object:actor', position: [0,0,0], rotation: [0,0,0], scale: [1,1,1] }] }) });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await clickText('生成待审3D执行草稿（文本模型）'); await clickText('检查当前3D执行资源（不调用模型）');
  await clickText('修订执行草稿（本地，不调用模型）'); const calls = fetcher.mock.calls.length;
  await act(async () => { const el = host!.querySelector('[aria-label="镜9 对象actor 动作段1 终点X"]')!; Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(el,'2'); el.dispatchEvent(new Event('input',{bubbles:true})); });
  expect(currentPlan()).toEqual(plan); await clickText('写入本段走位（仍须暂存）'); expect(currentPlan()).toEqual(plan);
  await clickText('暂存修订并重新审阅（不应用）'); const expected = structuredClone(plan); expected.shots[0].execution.actors[0].beats[0].to.x = 2;
  expect(currentPlan()).toEqual(expected); expect(applicationButton().disabled).toBe(true); expect(fetcher).toHaveBeenCalledTimes(calls); expect(apply).not.toHaveBeenCalled();
  await clickText(undoLabel); expect(currentPlan()).toEqual(plan); expect(applicationButton().disabled).toBe(true);
});
it.each([false,true])('free interval editing preserves original source timeline lock=%s, and stages/undoes only explicit edits without calls',async locked=>{
  const scene={...sourceScene,characters:'甲'},shot={...sourceShot,action_timeline:locked?[{start:0,end:3,subject:'甲',action:'行走',state:'',camera:''}]:[]};
  const beat={start:0,end:3,from:{x:0,z:0},to:{x:1,z:0},yaw:0,animation:{index:0,name:'walk',duration:4},timing:{sourceIn:.1,rate:.5}};
  const plan={source_hash:'hash',context_revision:'resources',bindings:[{character:'甲',object_id:'actor'}],blockers:['语义未验收'],shots:[{shot_id:9,duration:3,execution:{version:1,actors:[{targetId:'actor',targetName:'技术演员',beats:[beat]}]}}]};
  const apply=vi.fn(),fetcher=vi.fn(async(url:any)=>{if(url==='/api/projects')return response([{id:1,title:'项目'}]);if(url.endsWith('/source'))return response({source_hash:'hash',source:{scene,shots:[shot]}});if(url.endsWith('/plan'))return response({plan,persisted:false,applied:false});if(url.endsWith('/shots'))return response([shot]);return response({scenes:[scene]});});
  await mount(fetcher,{onApplyExecution:apply,captureExecutionContext:async()=>({revision:'resources',assets:[{id:'object:actor',name:'演员',clips:[{id:'0:clip',name:'walk',duration:4}]}],objects:[{id:'actor',name:'技术演员',asset_id:'object:actor',position:[0,0,0],rotation:[0,0,0],scale:[1,1,1]}]})});
  await choose('导演来源项目','1');await choose('导演来源场次','2');await read();await clickText('生成待审3D执行草稿（文本模型）');await clickText('检查当前3D执行资源（不调用模型）');await clickText('修订执行草稿（本地，不调用模型）');const calls=fetcher.mock.calls.length;
  const fieldset=host!.querySelector('[aria-label="镜9 对象actor 动作段1 区间修订"] fieldset')as HTMLFieldSetElement;expect(fieldset.disabled).toBe(locked);
  if(locked){expect(host!.textContent).toContain('区间只读');await act(async()=>fieldset.querySelector('button')!.click());expect(currentPlan()).toEqual(plan);}
  else {
    for(const [label,value]of [['开始','.5'],['结束','2.5']])await act(async()=>{const e=host!.querySelector(`[aria-label="镜9 对象actor 动作段1 区间${label}秒"]`)!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(e,value);e.dispatchEvent(new Event('input',{bubbles:true}));});
    expect(currentPlan()).toEqual(plan);await clickText('写入本段起止秒（仍须暂存）');expect(currentPlan()).toEqual(plan);await clickText('暂存修订并重新审阅（不应用）');const expected=structuredClone(plan);Object.assign(expected.shots[0].execution.actors[0].beats[0],{start:.5,end:2.5});expect(currentPlan()).toEqual(expected);expect(applicationButton().disabled).toBe(true);await clickText(undoLabel);expect(currentPlan()).toEqual(plan);
  }
  expect(fetcher).toHaveBeenCalledTimes(calls);expect(apply).not.toHaveBeenCalled();
});
async function preflightFixture() {
  const shot = { id: 9, scene_id: 2, order: 1, duration: 3, camera_movement: '固定', action_timeline: [] };
  const plan = { source_hash: 'hash', context_revision: 'resources', objects: [], bindings: [], assumptions: [], blockers: [], shots: [{ shot_id: 9, duration: 3, camera: { position: [1, 2, 5], target: [0, 1, 0], fov: 45 }, motion: null, evidence: [sourceScene.content], assumptions: [], blockers: [] }] };
  const apply = vi.fn(), capture = vi.fn(async () => ({ revision: 'resources', assets: [], objects: [] }));
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url === '/api/projects/1') return response({ scenes: [sourceScene] });
    if (url === '/api/projects/1/scenes/2/shots') return response([shot]);
    if (url === '/api/projects/1/scenes/2/studio-execution/source') return response({ source_hash: 'hash', source: { scene: sourceScene, shots: [shot] } });
    if (url === '/api/projects/1/scenes/2/studio-execution/plan') return response({ plan, persisted: false, applied: false });
    throw Error('unexpected preflight endpoint: ' + url);
  });
  await mount(fetcher, { captureExecutionContext: capture, onApplyExecution: apply });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await clickText('生成待审3D执行草稿（文本模型）');
  return { fetcher, capture, apply };
}
it('adds catalog and existing declarations from a deep-copied resource snapshot, stages once and undoes without requests or application', async () => {
  const original = { source_hash:'hash',context_revision:'r',objects:[],bindings:[],shots:[],blockers:['语义未审阅'] };
  const object = {id:'old',name:'实际旧布景',asset_id:'object:old',position:[10,0,10],rotation:[0,.3,0],scale:[1,1,1]};
  const context = {revision:'r',objects:[object],assets:[{id:'object:old',name:'实际旧布景',clips:[]},{id:'catalog:test',name:'目录素材',clips:[]}]};
  const capture=vi.fn(async()=>context), apply=vi.fn();
  const fetcher=vi.fn(async(url:any)=>{
    if(url==='/api/projects')return response([{id:1,title:'项目'}]);
    if(url.endsWith('/studio-execution/source'))return response({source_hash:'hash',source:{scene:sourceScene,shots:[sourceShot]}});
    if(url.endsWith('/studio-execution/plan'))return response({plan:original,persisted:false,applied:false});
    if(url.endsWith('/shots'))return response([sourceShot]);return response({scenes:[sourceScene]});
  });
  await mount(fetcher,{captureExecutionContext:capture,onApplyExecution:apply});
  await choose('导演来源项目','1');await choose('导演来源场次','2');await read();await clickText('生成待审3D执行草稿（文本模型）');
  await clickText('检查当前3D执行资源（不调用模型）');object.position[0]=999;object.name='后来原位变化';
  await clickText('修订执行草稿（本地，不调用模型）');const calls=fetcher.mock.calls.length, captures=capture.mock.calls.length;
  await choose('加入布景 来源','existing');await choose('加入布景 资源','old');await clickText('加入布景声明（仍须暂存）');expect(currentPlan()).toEqual(original);
  await choose('加入布景 来源','catalog');await choose('加入布景 资源','catalog:test');
  for(const [label,v] of [['新ID','new'],['新名称','人工布景']])await act(async()=>{const el=host!.querySelector(`[aria-label="加入布景 ${label}"]`)!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(el,v);el.dispatchEvent(new Event('input',{bubbles:true}));});
  await clickText('加入布景声明（仍须暂存）');await clickText('暂存修订并重新审阅（不应用）');
  const p:any=currentPlan();expect(p.objects).toEqual([{...object,name:'实际旧布景',position:[10,0,10]},{id:'new',name:'人工布景',asset_id:'catalog:test',position:[0,0,0],rotation:[0,0,0],scale:[1,1,1]}]);
  expect(p.blockers).toEqual(original.blockers);expect(applicationButton().disabled).toBe(true);expect(fetcher).toHaveBeenCalledTimes(calls);expect(capture).toHaveBeenCalledTimes(captures);expect(apply).not.toHaveBeenCalled();
  await clickText(undoLabel);expect(currentPlan()).toEqual(original);
});
it('stages object transforms in the real buffer without changing assets or confirming application, and undoes exactly', async () => {
  const f = await preflightFixture(); await clickText('修订执行草稿（本地，不调用模型）');
  const original: any = structuredClone(currentPlan()); original.objects = [{ id:'set',name:'布景',asset_id:'catalog:test',position:[30,0,30],rotation:[0,0,0],scale:[1,1,1] }];
  await editExecutionJSON(JSON.stringify(original)); await clickText('暂存修订并重新审阅（不应用）');
  await clickText('修订执行草稿（本地，不调用模型）'); const calls=f.fetcher.mock.calls.length;
  await choose('布景修订 对象','set');
  await act(async()=>{const el=host!.querySelector('[aria-label="布景修订 位置X"]')!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(el,'35');el.dispatchEvent(new Event('input',{bubbles:true}));});
  expect(currentPlan()).toEqual(original); await clickText('写入布景变换（仍须暂存）'); expect(currentPlan()).toEqual(original);
  await clickText('暂存修订并重新审阅（不应用）'); const expected=structuredClone(original);expected.objects[0].position[0]=35;
  expect(currentPlan()).toEqual(expected);expect(applicationButton().disabled).toBe(true);expect(f.fetcher).toHaveBeenCalledTimes(calls);expect(f.apply).not.toHaveBeenCalled();
  await clickText(undoLabel);expect(currentPlan()).toEqual(original);expect(applicationButton().disabled).toBe(true);
});
it('stages fixed camera and new motion track through the real editor buffer and restores the original plan with undo', async () => {
  const f = await preflightFixture(); const original = structuredClone(currentPlan());
  await clickText('修订执行草稿（本地，不调用模型）'); const calls = f.fetcher.mock.calls.length;
  await choose('机位编辑 镜头', '9'); await choose('机位编辑 目标', 'static');
  const input = async (label: string, value: string) => act(async () => {
    const el = host!.querySelector(`[aria-label="机位编辑 ${label}"]`)!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(el, value);
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await input('视角度', '50'); expect(currentPlan()).toEqual(original);
  await clickText('写入机位声明（仍须暂存）'); expect(currentPlan()).toEqual(original);
  await choose('机位编辑 镜头', '9'); await choose('机位编辑 目标', 'create');
  await input('位置Z', '3'); await clickText('写入机位声明（仍须暂存）');
  await clickText('暂存修订并重新审阅（不应用）');
  const edited: any = currentPlan(); expect(edited.shots[0].camera.fov).toBe(50);
  expect(edited.shots[0].execution.camera.keys).toEqual([
    { at: 0, position: [1,2,5], target: [0,1,0], fov: 50 },
    { at: 3, position: [1,2,3], target: [0,1,0], fov: 50 },
  ]);
  expect(f.fetcher).toHaveBeenCalledTimes(calls); expect(f.apply).not.toHaveBeenCalled(); expect(applicationButton().disabled).toBe(true);
  await clickText(undoLabel); expect(currentPlan()).toEqual(original); expect(applicationButton().disabled).toBe(true);
});
it('inserts, retimes and deletes camera middle keys in the real buffer, stages once and undoes exact original without network or apply',async()=>{
  const f=await preflightFixture(),original=structuredClone(currentPlan());await clickText('修订执行草稿（本地，不调用模型）');const calls=f.fetcher.mock.calls.length;
  const input=async(label:string,value:string)=>act(async()=>{const e=host!.querySelector(`[aria-label="机位编辑 ${label}"]`)!;Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value')!.set!.call(e,value);e.dispatchEvent(new Event('input',{bubbles:true}));});
  const target=async(mode:string)=>{await choose('机位编辑 镜头','9');await choose('机位编辑 目标',mode);};
  await target('create');await input('位置Z','3');await clickText('写入机位声明（仍须暂存）');
  await target('insert:0');await input('时刻秒','1');for(const [label,value]of [['位置X','5'],['位置Y','3'],['位置Z','4'],['目标X','0'],['目标Y','1'],['目标Z','0'],['视角度','50']])await input(label,value);await clickText('写入机位声明（仍须暂存）');
  await target('retime:1');await input('时刻秒','1.5');await clickText('写入机位声明（仍须暂存）');
  expect(JSON.parse(host!.querySelector<HTMLTextAreaElement>('[aria-label="人工执行草稿 JSON"]')!.value).shots[0].execution.camera.keys[1]).toEqual({at:1.5,position:[5,3,4],target:[0,1,0],fov:50});
  await target('delete:1');await clickText('写入机位声明（仍须暂存）');expect(currentPlan()).toEqual(original);
  await clickText('暂存修订并重新审阅（不应用）');expect((currentPlan()as any).shots[0].execution.camera.keys.map((k:any)=>k.at)).toEqual([0,3]);expect(f.fetcher).toHaveBeenCalledTimes(calls);expect(f.apply).not.toHaveBeenCalled();expect(applicationButton().disabled).toBe(true);
  await clickText(undoLabel);expect(currentPlan()).toEqual(original);
});
it('preflights real adaptation without applying, re-reading GET only and clearing report on editing', async () => {
  const f = await preflightFixture(); const calls = f.fetcher.mock.calls.length;
  await acknowledge(); await clickText('预检执行草稿（不应用）');
  await vi.waitFor(async () => {
    await flush();
    expect(host!.querySelector('[aria-label="执行草稿预检结果"]')).not.toBeNull();
  }, { timeout: 3000 });
  expect(host!.querySelector('[aria-label="执行草稿预检结果"]')!.textContent).toContain('未检查实际几何或动作语义');
  expect(f.fetcher.mock.calls.slice(calls).map(c => c[0])).toEqual(Array(2).fill('/api/projects/1/scenes/2/studio-execution/source'));
  expect(f.apply).not.toHaveBeenCalled(); expect(applicationButton().disabled).toBe(true);
  await clickText('修订执行草稿（本地，不调用模型）');
  expect(host!.querySelector('[aria-label="执行草稿预检结果"]')).toBeNull();
});
it('discards late preflight source response after switching selection', async () => {
  const f = await preflightFixture(); let release!: (value: Response) => void;
  f.fetcher.mockImplementationOnce(async () => new Promise<Response>(resolve => { release = resolve; }));
  await clickText('预检执行草稿（不应用）'); await flush();
  await choose('导演来源场次', '');
  await act(async () => release(response({}))); await flush();
  expect(host!.querySelector('[aria-label="执行草稿预检结果"]')).toBeNull();
  expect(host!.querySelector('[role="alert"]')).toBeNull(); expect(f.apply).not.toHaveBeenCalled();
});

async function editExecutionJSON(value: string) {
  await act(async () => {
    const element = host!.querySelector('[aria-label="人工执行草稿 JSON"]')!;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
const undoLabel = '撤销最近一次暂存修订（不应用）';
function undoButton() { return [...host!.querySelectorAll('button')].find(button => button.textContent === undoLabel); }
function currentPlan() { return JSON.parse(host!.querySelector('[aria-label="待审3D执行草稿"] pre')!.textContent!).plan; }
async function stageRevision(plan: unknown) {
  await clickText('修订执行草稿（本地，不调用模型）');
  await editExecutionJSON(JSON.stringify(plan));
  await clickText('暂存修订并重新审阅（不应用）');
}
it('undoes only the last successful staging, preserves its exact plan and requires new confirmation without requests', async () => {
  const f = await executionFixture(); const original = currentPlan();
  expect(undoButton()).toBeUndefined();
  const first = { ...original, assumptions: ['first revision'] };
  await stageRevision(first); await stageRevision({ ...original, assumptions: ['second revision'] });
  await clickText('修订执行草稿（本地，不调用模型）');
  expect(undoButton()!.disabled).toBe(true);
  await editExecutionJSON('{'); await clickText('暂存修订并重新审阅（不应用）');
  await clickText('放弃本次修订'); await acknowledge();
  const calls = f.fetcher.mock.calls.length;
  await clickText(undoLabel);
  expect(currentPlan()).toEqual(first); expect(undoButton()).toBeUndefined();
  expect(applicationButton().disabled).toBe(true); expect(f.fetcher).toHaveBeenCalledTimes(calls);
  expect(f.apply).not.toHaveBeenCalled();
  await acknowledge(); await clickText('确认应用到3D编辑场景');
  expect(f.apply).toHaveBeenCalledWith(first, expect.anything(), expect.any(Function));
  expect(undoButton()).toBeUndefined();
});
it('clears preflight when undoing and clears undo on replan or source invalidation', async () => {
  await preflightFixture(); const original = currentPlan();
  await stageRevision({ ...original, assumptions: ['manual revision'] });
  await clickText('预检执行草稿（不应用）');
  await vi.waitFor(async () => { await flush(); expect(host!.querySelector('[aria-label="执行草稿预检结果"]')).not.toBeNull(); }, { timeout: 3000 });
  await clickText(undoLabel);
  expect(host!.querySelector('[aria-label="执行草稿预检结果"]')).toBeNull();
  await stageRevision({ ...original, assumptions: ['revised again'] });
  await clickText('生成待审3D执行草稿（文本模型）');
  expect(undoButton()).toBeUndefined();
  await stageRevision({ ...original, assumptions: ['source change clears undo'] });
  await choose('导演来源场次', ''); expect(undoButton()).toBeUndefined();
});

it('stages a manual plan revision without model calls or application and requires fresh confirmation', async () => {
  const f = await executionFixture();
  await acknowledge(); expect(applicationButton().disabled).toBe(false);
  await clickText('修订执行草稿（本地，不调用模型）');
  expect(applicationButton().disabled).toBe(true);
  const original = JSON.parse((host!.querySelector('[aria-label="人工执行草稿 JSON"]') as HTMLTextAreaElement).value);
  const revised = { ...original, blockers: ['人工待修动作'], assumptions: ['人工修订证据'] };
  await editExecutionJSON(JSON.stringify(revised));
  const calls = f.fetcher.mock.calls.length;
  await clickText('暂存修订并重新审阅（不应用）');
  expect(f.fetcher).toHaveBeenCalledTimes(calls); expect(f.apply).not.toHaveBeenCalled();
  expect(host!.querySelector('[aria-label="执行草稿修订区"]')).toBeNull();
  expect(host!.querySelector('[aria-label="执行草稿声明摘要"]')!.textContent).toContain('人工待修动作');
  expect(applicationButton().disabled).toBe(true);
  await acknowledge(); await clickText('确认应用到3D编辑场景');
  expect(f.apply).toHaveBeenCalledWith(revised, expect.anything(), expect.any(Function));
});
it('rejects malformed, oversized and revision-forging edits; discard and source change clear local editing', async () => {
  await executionFixture(); await clickText('修订执行草稿（本地，不调用模型）');
  const original = JSON.parse((host!.querySelector('[aria-label="人工执行草稿 JSON"]') as HTMLTextAreaElement).value);
  for (const value of ['{', '[]', JSON.stringify({ ...original, source_hash: 'forged' }), JSON.stringify({ ...original, context_revision: 'forged' }), JSON.stringify({ ...original, note: '中'.repeat(710000) })]) {
    await editExecutionJSON(value); await clickText('暂存修订并重新审阅（不应用）');
    expect(host!.querySelector('[role="alert"]')).not.toBeNull(); expect(applicationButton().disabled).toBe(true);
    expect(host!.querySelector('[aria-label="执行草稿修订区"]')).not.toBeNull();
  }
  await clickText('放弃本次修订'); expect(applicationButton().disabled).toBe(true);
  expect(host!.querySelector('[aria-label="执行草稿修订区"]')).toBeNull();
  await clickText('修订执行草稿（本地，不调用模型）'); await choose('导演来源场次', '');
  expect(host!.querySelector('[aria-label="执行草稿修订区"]')).toBeNull();
});
it('mounts the read-only draft summary while retaining raw JSON and explicit confirmation', async () => {
  const f = await executionFixture();
  const summary = host!.querySelector('[aria-label="执行草稿声明摘要"]');
  expect(summary).not.toBeNull();
  expect(summary!.textContent).toContain('镜头列表缺失或格式异常');
  expect(host!.textContent).toContain('完整执行草稿 JSON（原始声明）');
  expect(host!.querySelector('[aria-label="待审3D执行草稿"] pre')!.textContent).toContain('"context_revision": "resources"');
  expect(applicationButton().disabled).toBe(true);
  expect(f.apply).not.toHaveBeenCalled();
  await choose('导演来源场次', '');
  expect(host!.querySelector('[aria-label="执行草稿声明摘要"]')).toBeNull();
});
const applicationButton = () => [...host!.querySelectorAll('button')].find(b => b.textContent === '确认应用到3D编辑场景')!;
const acknowledge = async () => act(async () => { (host!.querySelector('[aria-label="确认应用导演执行草稿"]') as HTMLInputElement).click(); });
it('lets a human attach exact source requirements, resets confirmation after edits and passes them to the application boundary', async () => {
  const f = await executionFixture();
  expect(host!.textContent).toContain('场景忠实度未核验');
  await acknowledge(); expect(applicationButton().disabled).toBe(false);
  await editReview(JSON.stringify(f.review)); expect(applicationButton().disabled).toBe(true);
  expect(host!.textContent).toContain('1 项物件'); expect(host!.textContent).toContain('不代表全文完整还原');
  await acknowledge(); await clickText('确认应用到3D编辑场景');
  expect(f.apply).toHaveBeenCalledTimes(1);
  expect(f.apply.mock.calls[0]).toEqual([expect.anything(), expect.objectContaining({ revision: f.review.sourceRevision }), expect.any(Function), f.review]);
  expect(f.fetcher.mock.calls.filter(([url]) => String(url).endsWith('/plan'))).toHaveLength(1);
});
it('blocks malformed, stale, forged or unresolved human reviews and clears them when changing source', async () => {
  const f = await executionFixture();
  for (const text of ['{', JSON.stringify({ ...f.review, sourceRevision: 'old' }), JSON.stringify({ ...f.review, sourceContent: '另一版' }), JSON.stringify({ ...f.review, unresolved: ['缺道路'] }), JSON.stringify({ ...f.review, entities: [{ ...f.review.entities[0], basis: { kind: 'fact', start: 0, end: 1, quote: '门' } }] })]) {
    await editReview(text); await acknowledge(); expect(applicationButton().disabled).toBe(true);
    expect(host!.querySelector('[role="alert"]')).not.toBeNull(); expect(f.apply).not.toHaveBeenCalled();
  }
  await choose('导演来源场次', ''); expect(host!.querySelector('[aria-label="人工建景要求 JSON"]')).toBeNull();
});
it('explains manual route evidence and passes reviewed world coordinates without auto-adding or generating anything', async () => {
  const f = await executionFixture();
  expect(host!.textContent).toContain('连续中心线');
  expect(host!.textContent).toContain('不证明路宽');
  const example = JSON.parse(host!.querySelector('[aria-label="道路连通关系格式示例"]')!.textContent!);
  expect(example).toMatchObject({ kind: 'path-connected', subject: 'road', reference: 'camp', other: 'bank' });
  const review = { ...f.review, entities: ['road', 'camp', 'bank'].map(id => ({ id, label: id, count: 1, objectIds: [id], basis: { kind: 'assumption', reason: '测试人工布景，不宣称原文写了道路' } })), relations: [example] };
  await editReview(JSON.stringify(review)); await acknowledge(); await clickText('确认应用到3D编辑场景');
  expect(f.apply).toHaveBeenCalledTimes(1); expect(f.apply.mock.calls[0][3]).toEqual(review);
  expect(f.fetcher.mock.calls.filter(([url]) => String(url).endsWith('/plan'))).toHaveLength(1);
});
it('shows offline source-only candidates before planning or viewport capture, with exact selectable evidence and no extra requests', async () => {
  const content = '😀\r\n两块  黑石在水潭附近。小路通向军营。';
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response([{ ...sourceShot, performance: '500棵树' }]);
    return response({ scenes: [{ ...sourceScene, content, location: '100座寺庙' }] });
  });
  await mount(fetcher); await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  const panel = host!.querySelector('[aria-label="离线原文建景候选"]');
  expect(panel).not.toBeNull(); expect(panel!.textContent).toContain('未完成审校');
  expect(panel!.textContent).toContain('4 次提及 · 2 条关系候选');
  expect(panel!.textContent).toContain('字面数量：2 块');
  expect(panel!.querySelectorAll('[data-scenery-mention]')).toHaveLength(4);
  expect(panel!.querySelector('[data-scenery-mention]')!.textContent).toContain('两块  黑石');
  expect([...panel!.querySelectorAll('[data-scenery-mention]')].map(e => e.getAttribute('data-scenery-mention'))).toEqual(['黑石', '水潭', '小路', '军营']);
  const before = fetcher.mock.calls.length;
  await clickText('定位提及 1');
  const original = panel!.querySelector('[aria-label="候选原文定位"]')!;
  // Textareas normalize CRLF and would invalidate raw UTF-16 offsets. Use raw
  // text nodes and a mark; both the original and highlighted quote stay exact.
  expect(original.textContent).toBe(content);
  expect(original.querySelector('mark')!.textContent).toBe('两块  黑石');
  expect(original.querySelector('mark')!.getAttribute('data-source-start')).toBe('4');
  expect(original.closest('details')!.open).toBe(true); expect(document.activeElement).toBe(original);
  expect(fetcher.mock.calls).toHaveLength(before);
  expect(fetcher.mock.calls.every(([, options]: any) => options.method === 'GET')).toBe(true);
  expect(fetcher.mock.calls).toHaveLength(5);
  expect(host!.querySelector('[aria-label="人工建景要求 JSON"]')).toBeNull();
});
it.each(['project', 'scene', 'disabled'])('removes source candidates when invalidated by %s', async mode => {
  const fetcher = vi.fn(async (url: any) => url === '/api/projects' ? response([{ id: 1, title: '项目' }]) : url.endsWith('/shots') ? response([sourceShot]) : response({ scenes: [sourceScene] }));
  await mount(fetcher); await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  expect(host!.querySelector('[aria-label="离线原文建景候选"]')).not.toBeNull();
  if (mode === 'disabled') await act(async () => root!.render(<DirectorSourcePanel disabled />));
  else await choose(mode === 'project' ? '导演来源项目' : '导演来源场次', '');
  expect(host!.querySelector('[aria-label="离线原文建景候选"]')).toBeNull();
});
it('does not repopulate candidates from a late response after disabling the panel', async () => {
  let resolveShots!: (value: Response) => void;
  await mount(vi.fn(async (url: any) => url === '/api/projects' ? response([{ id: 1, title: '项目' }]) : url.endsWith('/shots') ? new Promise<Response>(resolve => { resolveShots = resolve; }) : response({ scenes: [sourceScene] })));
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await act(async () => root!.render(<DirectorSourcePanel disabled />));
  await act(async () => resolveShots(response([sourceShot]))); await flush();
  expect(host!.querySelector('[aria-label="离线原文建景候选"]')).toBeNull();
});
it('keeps candidates across planning without modifying manual JSON, unresolved items or confirmation when navigating evidence', async () => {
  const f = await executionFixture();
  expect(host!.querySelector('[aria-label="离线原文建景候选"]')).not.toBeNull();
  const review = JSON.stringify({ ...f.review, unresolved: ['人工仍须核对门的位置'] });
  await editReview(review); await acknowledge();
  const requests = f.fetcher.mock.calls.length;
  await clickText('定位提及 1');
  expect((host!.querySelector('[aria-label="人工建景要求 JSON"]') as HTMLTextAreaElement).value).toBe(review);
  expect((host!.querySelector('[aria-label="确认应用导演执行草稿"]') as HTMLInputElement).checked).toBe(true);
  expect(applicationButton().disabled).toBe(true); expect(f.apply).not.toHaveBeenCalled();
  expect(f.fetcher.mock.calls).toHaveLength(requests);
  await editReview(JSON.stringify(f.review)); await acknowledge();
  await clickText('定位提及 1'); expect(applicationButton().disabled).toBe(false);
  await clickText('确认应用到3D编辑场景'); expect(f.apply.mock.calls[0][3]).toEqual(f.review);
});
it.each([
  ['他握住她的手，转身离开。', '零命中不代表原文没有布景要求'],
  ['黑石'.repeat(200) + 'x'.repeat(64000), '输出证据超过262144'],
])('shows an honest empty or unavailable review without extra model calls', async (content, expected) => {
  const fetcher = vi.fn(async (url: any) => url === '/api/projects' ? response([{ id: 1, title: '项目' }]) : url.endsWith('/shots') ? response([sourceShot]) : response({ scenes: [{ ...sourceScene, content }] }));
  await mount(fetcher); await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  // Source SHA-256 is genuinely asynchronous, especially for a 64k fixture
  // during the full suite. Wait for the observable snapshot, not a 15ms guess.
  await vi.waitFor(async () => { await flush(); expect(host!.querySelector('[aria-label="导演来源快照"]')).not.toBeNull(); });
  const panel = host!.querySelector('[aria-label="离线原文建景候选"]')!;
  expect(panel.textContent).toContain(expected); expect(panel.textContent).toContain('未完成审校');
  expect(panel.querySelectorAll('[data-scenery-mention]')).toHaveLength(0);
  expect(fetcher.mock.calls).toHaveLength(5);
  expect(fetcher.mock.calls.every(([, options]: any) => options.method === 'GET')).toBe(true);
});
it('reads the production shots envelope without calling a model or mutating data', async () => {
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ project: { id: 1, name: '已有项目' }, scene_total: 1 }]);
    if (url.endsWith('/shots')) return response({ shots: [sourceShot], dialogue_snapshot: '原始对白', usage: {} });
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher); await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await vi.waitFor(async () => { await flush(); expect(host!.textContent).toContain('已读取 1 镜'); });
  expect(host!.textContent).toContain('推门后停步');
  expect(fetcher.mock.calls.every(([, options]: any) => options.method === 'GET')).toBe(true);
});

async function resourceFixture(capture: () => Promise<any>, props: Partial<React.ComponentProps<typeof DirectorSourcePanel>> = {}) {
  const fetcher = vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response({ shots: [sourceShot] });
    return response({ scenes: [sourceScene] });
  });
  await mount(fetcher, { captureExecutionContext: capture, ...props });
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  await vi.waitFor(async () => { await flush(); expect(host!.textContent).toContain('已读取 1 镜'); });
  return fetcher;
}
it('inspects real attached resource metadata independently of model calls and does not count unattached catalog clips', async () => {
  const context = { revision: 'r', assets: [
    { id: 'catalog:1', name: '未绑定目录', clips: [{ id: 'c', name: 'not attached', duration: 8 }] },
    { id: 'object:a', name: '甲', clips: [{ id: 'c1', name: 'turn', duration: 2 }] },
    { id: 'object:b', name: '乙', clips: [] },
  ], objects: [{ id: 'a', asset_id: 'object:a' }, { id: 'b', asset_id: 'object:b' }] };
  const before = JSON.stringify(context), capture = vi.fn(async () => context);
  const fetcher = await resourceFixture(capture), requests = fetcher.mock.calls.length;
  await clickText('检查当前3D执行资源（不调用模型）');
  const report = host!.querySelector('[aria-label="3D执行资源读取快照"]')!;
  expect(report.textContent).toContain('可复用对象 2 个'); expect(report.textContent).toContain('已挂载有效片段 1 项');
  expect(report.textContent).toContain('无片段对象 1 个'); expect(report.textContent).toContain('快照');
  expect(capture).toHaveBeenCalledTimes(1); expect(fetcher.mock.calls).toHaveLength(requests); expect(JSON.stringify(context)).toBe(before);
  await choose('导演来源场次', ''); expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).toBeNull();
});
it('lists per-object clip evidence without inferring identity or counting catalog-only clips', async () => {
  const context = { revision: 'r', assets: [
    { id: 'catalog:x', name: '目录动作', clips: [{ id: 'unused', name: 'catalog-only', duration: 9 }] },
    { id: 'object:a', name: '候选', clips: [] },
    { id: 'object:b', name: '演员', clips: [{ id: 'turn-1', name: '转身候选', duration: 1.25 }] },
  ], objects: [{ id: 'a', asset_id: 'object:a', name: '静态若琳候选' }, { id: 'b', asset_id: 'object:b', name: '动作对象' }] };
  const before = JSON.stringify(context);
  const fetcher = await resourceFixture(async () => context), requests = fetcher.mock.calls.length;
  await clickText('检查当前3D执行资源（不调用模型）');
  const list = host!.querySelector('[aria-label="逐对象执行资源"]')!;
  expect(list.children).toHaveLength(2);
  expect(list.children[0].textContent).toContain('静态若琳候选');
  expect(list.children[0].textContent).toContain('动作资源缺口：未挂载片段');
  expect(list.children[1].textContent).toContain('资产引用：object:b');
  expect(list.children[1].textContent).toContain('转身候选 · 1.25 秒 · 片段ID：turn-1');
  expect(list.children[1].textContent).toContain('剧情语义未在本检查中核验');
  expect(list.textContent).not.toContain('catalog-only');
  expect(fetcher.mock.calls).toHaveLength(requests); expect(JSON.stringify(context)).toBe(before);
});

it('selects only the explicit resource object and passes snapshot revision without new requests', async () => {
  const select = vi.fn(async () => {});
  const fetcher = await resourceFixture(async () => ({ revision: 'resource-r1', assets: [{ id: 'a', clips: [] }], objects: [{ id: 'object-7', name: '候选', asset_id: 'a' }] }), { onSelectExecutionObject: select });
  await clickText('检查当前3D执行资源（不调用模型）');
  const requests = fetcher.mock.calls.length;
  await act(async () => (host!.querySelector('[aria-label="选中执行对象 object-7"]') as HTMLButtonElement).click());
  expect(select).toHaveBeenCalledWith('object-7', 'resource-r1', expect.any(Function));
  expect(fetcher.mock.calls).toHaveLength(requests);
});

it('invalidates a pending object selection after changing source and suppresses its stale error', async () => {
  let reject!: (cause: Error) => void;
  const select = vi.fn((_id: string, _revision: string, _current: () => boolean) => new Promise<void>((_, r) => { reject = r; }));
  await resourceFixture(async () => ({ revision: 'r', assets: [{ id: 'a', clips: [] }], objects: [{ id: 'o', name: '候选', asset_id: 'a' }] }), { onSelectExecutionObject: select });
  await clickText('检查当前3D执行资源（不调用模型）');
  await act(async () => (host!.querySelector('[aria-label="选中执行对象 o"]') as HTMLButtonElement).click());
  const current = select.mock.calls[0][2]; expect(current()).toBe(true);
  await choose('导演来源场次', ''); expect(current()).toBe(false);
  await act(async () => reject(Error('迟到选择错误')));
  expect(host!.textContent).not.toContain('迟到选择错误');
  expect(host!.querySelector('[aria-label="逐对象执行资源"]')).toBeNull();
});

it('rejects duplicate object IDs instead of presenting a partial resource list', async () => {
  await resourceFixture(async () => ({ revision: 'r', assets: [{ id: 'object:a', clips: [] }], objects: [
    { id: 'a', name: '甲', asset_id: 'object:a' }, { id: 'a', name: '乙', asset_id: 'object:a' },
  ] }));
  await clickText('检查当前3D执行资源（不调用模型）');
  expect(host!.textContent).toContain('资源快照对象ID无效或重复');
  expect(host!.querySelector('[aria-label="逐对象执行资源"]')).toBeNull();
  expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).toBeNull();
});

it('shows empty-resource limitations without blocking static planning or sending extra requests', async () => {
  await resourceFixture(async () => ({ revision: 'r', assets: [], objects: [] }));
  await clickText('检查当前3D执行资源（不调用模型）');
  expect(host!.textContent).toContain('当前没有可复用对象'); expect(host!.textContent).toContain('静态目录资产不能代替骨骼表演');
  expect([...host!.querySelectorAll('button')].find(b => b.textContent === '生成待审3D执行草稿（文本模型）')!.disabled).toBe(false);
});
it('discards a resource read completed after source selection changed', async () => {
  let resolve!: (value: any) => void;
  await resourceFixture(() => new Promise(r => { resolve = r; }));
  await clickText('检查当前3D执行资源（不调用模型）'); await choose('导演来源项目', '');
  await act(async () => resolve({ revision: 'r', assets: [], objects: [] }));
  expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).toBeNull();
});
it('rejects malformed resources rather than claiming a valid empty-resource report', async () => {
  await resourceFixture(async () => ({ revision: 'r', assets: [], objects: [{ id: 'a', asset_id: 'missing' }] }));
  await clickText('检查当前3D执行资源（不调用模型）');
  expect(host!.textContent).toContain('对象缺少有效资产');
  expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).toBeNull();
});

it('rejects a scene changed during the separate API reads', async () => {
  let reads = 0;
  await mount(vi.fn(async (url: any) => {
    if (url === '/api/projects') return response([{ id: 1, title: '项目' }]);
    if (url.endsWith('/shots')) return response([sourceShot]);
    reads++; return response({ scenes: [{ ...sourceScene, content: reads >= 3 ? '读取期间被修改的正文' : sourceScene.content }] });
  }));
  await choose('导演来源项目', '1'); await choose('导演来源场次', '2'); await read();
  expect(host!.textContent).toContain('读取期间场次已变化'); expect(host!.querySelector('[aria-label="导演来源快照"]')).toBeNull();
});

const restoreLabel = '核对来源资源并恢复待审草稿（不应用）';
async function pasteDraft(text: string) {
  await act(async () => { const e=host!.querySelector('[aria-label="待恢复执行草稿旁档 JSON"]')!;Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value')!.set!.call(e,text);e.dispatchEvent(new Event('input',{bubbles:true})); });
}
async function portableText(plan: unknown) {
  const shot={id:9,scene_id:2,order:1,duration:3,camera_movement:'固定',action_timeline:[]};
  return encodeExecutionDraft(plan,await snapshotDirectorSource(1,sourceScene,[shot]),'');
}
it('exports exactly the staged draft, restores without another model request after source reread, clears approval, and reuses real preflight',async()=>{
  const f=await preflightFixture(),original=structuredClone(currentPlan());
  let blob!:Blob;const create=vi.spyOn(URL,'createObjectURL').mockImplementation(b=>{blob=b as Blob;return 'blob:pending-draft';});const revoke=vi.spyOn(URL,'revokeObjectURL').mockImplementation(()=>{}),click=vi.spyOn(HTMLAnchorElement.prototype,'click').mockImplementation(()=>{});
  try {
    await clickText('修订执行草稿（本地，不调用模型）');expect([...host!.querySelectorAll('button')].find(b=>b.textContent==='导出待审草稿旁档')!.disabled).toBe(true);
    await clickText('放弃本次修订');await clickText('导出待审草稿旁档');expect(click).toHaveBeenCalledTimes(1);expect(create).toHaveBeenCalledTimes(1);
    const text=await new Promise<string>((resolve,reject)=>{const r=new FileReader();r.onload=()=>resolve(String(r.result));r.onerror=()=>reject(r.error);r.readAsText(blob);});expect(JSON.parse(text).plan).toEqual(original);
    await read();expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();await pasteDraft(text);await clickText(restoreLabel);
    await vi.waitFor(()=>expect(host!.textContent).toContain('已恢复待审声明'));expect(currentPlan()).toEqual(original);expect(applicationButton().disabled).toBe(true);expect(f.apply).not.toHaveBeenCalled();
    expect(f.fetcher.mock.calls.filter(([u])=>u.endsWith('/plan'))).toHaveLength(1);
    await clickText('预检执行草稿（不应用）');await vi.waitFor(()=>expect(host!.textContent).toContain('预检通过'));expect(f.apply).not.toHaveBeenCalled();
    await act(async()=>host!.querySelector<HTMLInputElement>('[aria-label="确认应用导演执行草稿"]')!.click());await clickText(restoreLabel);await vi.waitFor(()=>expect(applicationButton().disabled).toBe(true));expect(f.apply).not.toHaveBeenCalled();
    await act(async()=>host!.querySelector<HTMLInputElement>('[aria-label="确认应用导演执行草稿"]')!.click());await clickText('确认应用到3D编辑场景');expect(f.apply).toHaveBeenCalledTimes(1);expect(f.apply.mock.calls[0][0]).toEqual(original);
  } finally {create.mockRestore();revoke.mockRestore();click.mockRestore();}
});
it('failed restoration preserves the existing draft, rejects changed resources and clears prior confirmation',async()=>{
  const f=await preflightFixture(), original=structuredClone(currentPlan());await act(async()=>host!.querySelector<HTMLInputElement>('[aria-label="确认应用导演执行草稿"]')!.click());
  await pasteDraft(await portableText({...original,blockers:['不应替换']}));f.capture.mockResolvedValue({revision:'changed',assets:[],objects:[]});await clickText(restoreLabel);
  await vi.waitFor(()=>expect(host!.textContent).toContain('资源身份已变化'));expect(currentPlan()).toEqual(original);expect(applicationButton().disabled).toBe(true);expect(f.apply).not.toHaveBeenCalled();
});
it.each(['scene','disabled','unmount'])('discards restoration completed after %s invalidation without a model call',async kind=>{
  const f=await preflightFixture(), text=await portableText(currentPlan());let resolve!:(v:Response)=>void;
  const previous=f.fetcher.getMockImplementation()!;f.fetcher.mockImplementation(async(u:any,...a:any[])=>u.endsWith('/source')?new Promise<Response>(r=>{resolve=r;}):previous(u,...a));
  await pasteDraft(text);await clickText(restoreLabel);await vi.waitFor(()=>expect(resolve).toBeTypeOf('function'));const calls=f.capture.mock.calls.length;
  if(kind==='scene')await choose('导演来源场次','');else if(kind==='disabled')await act(async()=>root!.render(<DirectorSourcePanel disabled captureExecutionContext={f.capture} onApplyExecution={f.apply}/>));else {await act(async()=>root!.unmount());root=undefined;}
  await act(async()=>resolve(response({source_hash:'hash',source:{scene:sourceScene,shots:[]}})));await flush();expect(f.capture).toHaveBeenCalledTimes(calls);expect(f.apply).not.toHaveBeenCalled();expect(f.fetcher.mock.calls.filter(([u])=>u.endsWith('/plan'))).toHaveLength(1);expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();
});
it('file selection is only a bounded local buffer read, with no source/model/apply side effects until explicit restore',async()=>{
  const f=await preflightFixture(),original=structuredClone(currentPlan()),calls=f.fetcher.mock.calls.length,text=await portableText({...original,blockers:['从文件待审']});
  const input=host!.querySelector<HTMLInputElement>('[aria-label="待审草稿旁档文件"]')!;
  const select=async(file:any)=>act(async()=>{Object.defineProperty(input,'files',{configurable:true,value:[file]});input.dispatchEvent(new Event('change',{bubbles:true}));});
  await select({size:text.length,text:async()=>text});await vi.waitFor(()=>expect(host!.textContent).toContain('文件已读入本地缓冲'));expect(currentPlan()).toEqual(original);expect(f.fetcher).toHaveBeenCalledTimes(calls);expect(f.apply).not.toHaveBeenCalled();
  const tooLarge=vi.fn();await select({size:2*1024*1024+1,text:tooLarge});expect(tooLarge).not.toHaveBeenCalled();expect(host!.textContent).toContain('旁档超过2MiB');expect(currentPlan()).toEqual(original);
});
it('restoration clears old undo and resource inspection rather than carrying them into a different reviewed draft',async()=>{
  const f=await preflightFixture(),original=structuredClone(currentPlan()),text=await portableText(original);
  await clickText('检查当前3D执行资源（不调用模型）');expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).not.toBeNull();
  await clickText('修订执行草稿（本地，不调用模型）');await editExecutionJSON(JSON.stringify({...original,assumptions:['本次编辑']}));await clickText('暂存修订并重新审阅（不应用）');expect([...host!.querySelectorAll('button')].some(b=>b.textContent===undoLabel)).toBe(true);
  await pasteDraft(text);await clickText(restoreLabel);await vi.waitFor(()=>expect(host!.textContent).toContain('已恢复待审声明'));
  expect(currentPlan()).toEqual(original);expect(host!.querySelector('[aria-label="3D执行资源读取快照"]')).toBeNull();expect([...host!.querySelectorAll('button')].some(b=>b.textContent===undoLabel)).toBe(false);expect(f.apply).not.toHaveBeenCalled();
});
it('discards a late local file read after selecting another source',async()=>{
  const f=await preflightFixture(),text=await portableText(currentPlan());let resolve!:(v:string)=>void;const input=host!.querySelector<HTMLInputElement>('[aria-label="待审草稿旁档文件"]')!;
  await act(async()=>{Object.defineProperty(input,'files',{configurable:true,value:[{size:text.length,text:()=>new Promise<string>(r=>{resolve=r;})}]});input.dispatchEvent(new Event('change',{bubbles:true}));});
  await choose('导演来源场次','');await act(async()=>resolve(text));expect(host!.querySelector('[aria-label="待审3D执行草稿"]')).toBeNull();expect(host!.textContent).not.toContain('文件已读入本地缓冲');expect(f.apply).not.toHaveBeenCalled();
});
