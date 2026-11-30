import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import SceneDesignPanel from './SceneDesignPanel';
import type { SceneDesignHost, SceneDesignPlan, SceneDesignSnapshot } from './sceneDesign';

let element: HTMLDivElement, root: Root | undefined;
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; element?.remove(); vi.unstubAllGlobals(); });
const plan = (): SceneDesignPlan => ({ context_revision: 'r', summary: '设计古镇渡口，中央留出通道', questions: [], asset_queries: [], template: { id: 'dock', position: [0, 0, 0], yaw: 0 }, objects: [], remove_ids: [], facts: ['古镇渡口'], assumptions: ['中央留出通道'], limitations: ['仅静态白模'] });
const snapshot = (): SceneDesignSnapshot => ({ sceneKey: 'one', context: { revision: 'r', assets: [], objects: [] } });
const button = (text: string) => [...element.querySelectorAll('button')].find(button => button.textContent === text)!;
async function click(text: string) { expect(button(text)).toBeTruthy(); await act(async () => button(text).click()); }
async function input(value: string) { await act(async () => { const target = element.querySelector('textarea')!; Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(target, value); target.dispatchEvent(new Event('input', { bubbles: true })); }); }
async function mount(request = vi.fn().mockResolvedValue({ plan: plan(), snapshot: snapshot() })) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('no network in panel tests'); }));
  const host: SceneDesignHost = { capture: vi.fn().mockResolvedValue(snapshot()), apply: vi.fn().mockResolvedValue({ added: 30, updated: 0, removed: 0, preserved: 0 }) };
  const props = { disabled: false, sceneKey: 'one', host, request };
  element = document.createElement('div'); document.body.append(element); root = createRoot(element);
  await act(async () => root!.render(<SceneDesignPanel {...props} />));
  return { host, request, props };
}
it('one intent produces proposal with no manual coordinates/templates; one confirmation applies whole design', async () => {
  const { host, request } = await mount();
  expect(element.querySelectorAll('select,input[type=number]')).toHaveLength(0);
  await input('古镇渡口，两人交谈'); await click('让AI设计');
  expect(request).toHaveBeenCalledTimes(1); expect(host.apply).not.toHaveBeenCalled();
  expect(element.textContent).toContain('用户原话：古镇渡口'); expect(element.textContent).toContain('AI设计补充：中央留出通道');
  expect(element.textContent).toContain('尚无AI视口视觉自检');
  expect(element.textContent).toContain('不带模板演示群演');
  expect(element.textContent).toContain('已有人工人物不会因此删除');
  await click('应用AI设计'); expect(host.apply).toHaveBeenCalledTimes(1); expect(element.textContent).toContain('实际应用：新增30');
});
it('continuous dialogue carries history and current scene instead of forcing manual edits', async () => {
  const { host, request } = await mount(); await input('古镇渡口'); await click('让AI设计'); await click('应用AI设计');
  await input('柜台往后移，其他不动'); await click('让AI设计');
  expect(request).toHaveBeenCalledTimes(2);
  const history = request.mock.calls[1][1]; expect(history.some((m: any) => m.content.includes('古镇渡口'))).toBe(true); expect(history.some((m: any) => m.content.includes('实际应用'))).toBe(true);
  expect(host.apply).toHaveBeenCalledTimes(1);
});
it('asks only model-returned clarification; does not offer apply for questions', async () => {
  const p = plan(); p.template = null; p.questions = ['保留哪一位角色？'];
  await mount(vi.fn().mockResolvedValue({ plan: p, snapshot: snapshot() })); await input('换掉这个人'); await click('让AI设计');
  expect(element.textContent).toContain('保留哪一位角色'); expect(button('应用AI设计')).toBeUndefined();
});
it('cancelled late model output cannot produce proposal or write scene', async () => {
  let resolve!: (value: any) => void; const waiting = new Promise(resolveValue => { resolve = resolveValue; });
  const { host, request } = await mount(vi.fn().mockReturnValue(waiting)); await input('古镇渡口'); await click('让AI设计'); await click('停止本轮');
  await act(async () => { resolve({ plan: plan(), snapshot: snapshot() }); await waiting; });
  expect(request.mock.calls[0][3].aborted).toBe(true); expect(host.apply).not.toHaveBeenCalled(); expect(button('应用AI设计')).toBeUndefined(); expect(element.textContent).toContain('已停止');
});
it('new scene invalidates conversation/proposal, collapsing does not lose work, new conversation retains scene', async () => {
  const { props, host } = await mount(); await input('古镇渡口'); await click('让AI设计');
  await click('AI设计场景 收起'); expect(button('应用AI设计')).toBeUndefined(); await click('AI设计场景 展开'); expect(button('应用AI设计')).toBeTruthy();
  await act(async () => root!.render(<SceneDesignPanel {...props} sceneKey="two" />)); expect(element.textContent).not.toContain('设计古镇渡口');
  await click('新建会话'); expect(host.apply).not.toHaveBeenCalled(); expect(element.textContent).toContain('当前场景保留');
});
it('errors preserve user dialogue and never claim application success', async () => {
  const { host } = await mount(vi.fn().mockRejectedValue(Error('服务未配置'))); await input('古镇渡口'); await click('让AI设计');
  expect(element.querySelector('[role=alert]')?.textContent).toContain('服务未配置'); expect(element.textContent).toContain('古镇渡口'); expect(host.apply).not.toHaveBeenCalled(); expect(button('应用AI设计')).toBeUndefined();
});
const story = (revision = 'story-rev') => ({ revision, project_id: 7, project_title: '雨夜', episode_n: 1, location: '客栈',
  primary: { id: 12, episode_n: 1, order: 1, title: '入店', location: '客栈', props: '油灯', visible_characters: '韩立,掌柜', characters_confirmed: true, content: '韩立推开客栈木门，柜台后掌柜抬头。', truncated: false },
  related: [{ id: 13, episode_n: 1, order: 3, title: '上楼', location: '客栈', props: '', visible_characters: '', characters_confirmed: false, content: '掌柜引他上楼梯。', truncated: false }],
  episode_summary: '韩立夜宿客栈。', chapters: [], omitted: ['本场#12正文超过16000字节，仅读取前段'] });
async function mountBound(api: any, extra: Record<string, unknown> = {}, request = vi.fn().mockResolvedValue({ plan: { ...plan(), facts: [], source_facts: [{ quote: '柜台后掌柜抬头', source: 'scene:12' }] }, snapshot: snapshot() })) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true); vi.stubGlobal('fetch', vi.fn(() => { throw Error('no network in panel tests'); }));
  const host: SceneDesignHost = { capture: vi.fn().mockResolvedValue(snapshot()), apply: vi.fn().mockResolvedValue({ added: 3, updated: 0, removed: 0, preserved: 0 }) };
  const props = { disabled: false, sceneKey: 'one', host, request, storyApi: api, ...extra };
  element = document.createElement('div'); document.body.append(element); root = createRoot(element);
  await act(async () => root!.render(<SceneDesignPanel {...props} />));
  return { host, request, props };
}
const storyApi = (read = vi.fn().mockResolvedValue(story())) => ({ read, locations: vi.fn(), projects: vi.fn().mockResolvedValue([]) });
it('storyboard-card entry binds its scene automatically; user never pastes the script', async () => {
  const api = storyApi(); const onNextStep = vi.fn();
  const { request, host } = await mountBound(api, { source: { projectId: 7, sceneId: 12 }, onNextStep });
  expect(api.read).toHaveBeenCalledWith({ project_id: 7, scene_id: 12 }, expect.anything());
  const panel = element.querySelector('[aria-label="剧情来源"]')!;
  expect(panel.textContent).toContain('已关联：雨夜 · 第1集 · 客栈'); expect(panel.textContent).toContain('同地点另1场');
  expect(panel.textContent).toContain('柜台后掌柜抬头'); expect(panel.textContent).toContain('不作为原文依据'); expect(panel.textContent).toContain('读取截断');
  expect(element.textContent).not.toContain('选择剧情来源（可选）'); expect(element.textContent).not.toContain('解除关联');
  await input('根据第一集的内容生成场景'); await click('让AI设计');
  const binding = request.mock.calls[0][6]; expect(binding.source).toEqual({ project_id: 7, scene_id: 12 }); expect(binding.story.revision).toBe('story-rev');
  expect(element.textContent).toContain('原文依据：「柜台后掌柜抬头」（第1集第1场《入店》）'); expect(element.querySelector('[aria-label="草稿剧情依据"]')!.textContent).toContain('剧情修订 story-re');
  expect(element.querySelector('[aria-label="建景后的下一步"]')).toBeNull();
  await click('应用AI设计'); expect(host.apply).toHaveBeenCalledTimes(1);
  expect(element.textContent).toContain('布景不等于剧情表演');
  await click('读取本场导演结果做表演'); expect(onNextStep).toHaveBeenCalledWith('director', { projectId: 7, sceneId: 12 });
  await click('按导演镜头机位出图'); expect(onNextStep).toHaveBeenLastCalledWith('location', { projectId: 7, sceneId: 12 });
});
it('changed story revision or switched source clears the conversation; read failure falls back without pretending', async () => {
  const read = vi.fn().mockResolvedValueOnce(story('a')).mockResolvedValueOnce(story('b')).mockRejectedValue(Error('场次已归档或正文为空'));
  const { request, props } = await mountBound(storyApi(read), { source: { projectId: 7, sceneId: 12 } });
  await input('根据本场搭景'); await click('让AI设计'); expect(button('应用AI设计')).toBeTruthy();
  await click('重新读取剧情'); expect(button('应用AI设计')).toBeUndefined(); expect(element.textContent).not.toContain('根据本场搭景');
  await act(async () => root!.render(<SceneDesignPanel {...props} source={{ projectId: 7, sceneId: 99 }} />));
  expect(element.querySelector('[role=alert]')!.textContent).toContain('场次已归档或正文为空'); expect(element.querySelector('[aria-label="剧情来源"]')).toBeNull();
  await input('客栈'); await click('让AI设计'); expect(request.mock.calls[1][6]).toBeUndefined();
});
it('unbound entry offers an optional project → episode → location picker instead of asking to paste', async () => {
  const locations = { project_id: 7, project_title: '雨夜', episodes: [{ episode_n: 1, title: '初到', locations: [{ name: '客栈', scenes: [{ id: 12, order: 1, title: '入店' }, { id: 13, order: 3, title: '上楼' }] }], unlocated: [{ id: 20, order: 5, title: '梦' }] }] };
  const api = { read: vi.fn().mockResolvedValue({ ...story(), primary: null, related: [story().primary, ...story().related], omitted: [] }), locations: vi.fn().mockResolvedValue(locations), projects: vi.fn().mockResolvedValue([{ id: '7', label: '雨夜' }]) };
  await mountBound(api);
  expect(api.read).not.toHaveBeenCalled(); expect(api.projects).not.toHaveBeenCalled();
  const details = element.querySelector('details')!;
  await act(async () => { details.open = true; details.dispatchEvent(new Event('toggle')); });
  expect(api.projects).toHaveBeenCalledTimes(1);
  const select = (label: string, value: string) => act(async () => { const target = element.querySelector(`[aria-label="${label}"]`) as HTMLSelectElement; target.value = value; target.dispatchEvent(new Event('change', { bubbles: true })); });
  await select('剧情来源项目', '7'); expect(api.locations).toHaveBeenCalledWith(7, expect.anything());
  expect(element.textContent).toContain('客栈（第1、3场）'); expect(element.textContent).toContain('未标地点 · 第5场');
  await select('剧情来源地点', 'loc:1:客栈');
  expect(api.read).toHaveBeenCalledWith({ project_id: 7, episode_n: 1, location: '客栈' }, expect.anything());
  expect(element.querySelector('[aria-label="剧情来源"]')!.textContent).toContain('按地点读取');
  await click('解除关联'); expect(element.querySelector('[aria-label="剧情来源"]')).toBeNull();
});
it('apply failure retains proposal, does not clear safety errors or claim completed design', async () => {
  const { host } = await mount(); (host.apply as any).mockRejectedValue(Error('场景已切换，未应用'));
  await input('古镇渡口'); await click('让AI设计'); await click('应用AI设计');
  expect(element.textContent).toContain('场景已切换'); expect(element.textContent).not.toContain('实际应用：'); expect(button('应用AI设计')).toBeTruthy();
});
