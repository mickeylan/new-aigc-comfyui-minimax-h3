// @vitest-environment jsdom
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';
import { expect, it, vi } from 'vitest';
import ExecutionDraftReview from './ExecutionDraftReview';
async function review(plan: unknown) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  const host = document.createElement('div'), root = createRoot(host);
  try { await act(async () => root.render(<ExecutionDraftReview plan={plan} />)); return host.innerHTML; }
  finally { await act(async () => root.unmount()); vi.unstubAllGlobals(); }
}
it('shows declared bindings, evidence, assumptions and blockers without controls or side effects', async () => {
  const plan = { bindings: [{ character: '若琳', object_id: 'candidate-1' }], blockers: ['缺少动作'], assumptions: ['人工布景推定'], shots: [{ shot_id: 39, duration: 4, camera: {}, motion: { object_id: 'candidate-1', clip_id: 'walk' }, evidence: ['转身'], assumptions: [], blockers: ['未绑定转身动作'] }] };
  const before = JSON.stringify(plan), html = await review(plan);
  for (const text of ['若琳 → candidate-1', '镜 39 · 4 秒', '缺少动作', '人工布景推定', '转身', '未绑定转身动作', 'candidate-1 / walk', '未声明阻塞不等于可执行']) expect(html).toContain(text);
  expect(html).not.toMatch(/<(button|input|textarea)\b/);
  expect(JSON.stringify(plan)).toBe(before);
});
it('does not present missing, malformed or empty declarations as validated', async () => {
  expect(await review(null)).toContain('镜头列表缺失或格式异常');
  const html = await review({ bindings: [], shots: [null], blockers: [] });
  expect(html).toContain('未声明角色绑定'); expect(html).toContain('未声明（不代表已检查通过）'); expect(html).toContain('缺失或格式异常');
});
it('shows actual per-actor clip declarations and shot-relative timing without changing the plan', async () => {
  const beat = { start: .5, end: 1.5, from: { x: 1, z: 2 }, to: { x: 3, z: 4 }, yaw: .25, animation: { index: 0, name: '技术动作', duration: 3 }, timing: { sourceIn: .2, rate: 2 } };
  const plan = { shots: [{ shot_id: 39, duration: 4, execution: { actors: [{ targetId: 'actor-a', targetName: '技术人物', beats: [beat, { ...beat, timing: undefined }] }] } }] };
  const before = JSON.stringify(plan), html = await review(plan);
  for (const text of ['对象 actor-a · 技术人物', '镜内 [0.5, 1.5) 秒', '片段索引 0 · 技术动作', '片段时长 3 秒', '0.2 秒', '2 倍', '默认0秒（未验证）', '默认1倍（未验证）', '(1, 2) → (3, 4)', '0.25 弧度', '不是全片时间']) expect(html).toContain(text);
  expect(JSON.stringify(plan)).toBe(before);
});
it('bounds actor and beat declarations and labels empty or malformed beats', async () => {
  const html = await review({ shots: [{ execution: { actors: [null, { beats: [] }, { beats: Array(129).fill(null) }, ...Array(30).fill(null)] } }] });
  expect(html).toContain('前32个执行角色'); expect(html).toContain('前128段');
  expect(html).toContain('动作段列表缺失或格式异常'); expect(html).toContain('未声明动作段，不能据此视为已完成表演');
});
it('shows static and shot-relative camera keys as declarations without changing them', async () => {
  const camera = { position: [1, 2, 3], target: [4, 5, 6], fov: 40 };
  const plan = { shots: [{ camera, execution: { camera: { keys: [{ ...camera, at: 0 }, { ...camera, at: 3, fov: 55 }] } } }] };
  const before = JSON.stringify(plan), html = await review(plan);
  for (const text of ['世界坐标，未验证', '位置 XYZ：(1, 2, 3)', '目标 XYZ：(4, 5, 6)', '视场角：40 度', '视场角：55 度', '镜内 0 秒', '镜内 3 秒']) expect(html).toContain(text);
  expect(JSON.stringify(plan)).toBe(before);
});
it('labels malformed camera fields and bounds keys without claiming a valid track', async () => {
  expect(await review({ shots: [{ execution: { camera: { keys: [] } } }] })).toContain('不能据此视为有效轨道');
  expect(await review({ shots: [{ execution: { camera: [] } }] })).toContain('机位关键帧列表缺失或格式异常');
  const html = await review({ shots: [{ camera: { position: [1, 2], target: [0, '1', 2], fov: '40' }, execution: { camera: { keys: Array(65).fill(null) } } }] });
  expect(html).toContain('前64个机位关键帧'); expect(html).toContain('视场角：缺失或格式异常');
  expect(html).toContain('目标 XYZ：(0, 缺失或格式异常, 2)');
});
it.each([null, [], 'bad', 2])('does not turn malformed timing %j into playback defaults', async timing => {
  const html = await review({ shots: [{ execution: { actors: [{ beats: [{ timing }] }] } }] });
  expect(html).toContain('动作时间参数格式异常');
  expect(html).not.toContain('默认0秒（未验证）'); expect(html).not.toContain('默认1倍（未验证）');
});
it('shows requested object assets and transforms without treating them as a scene inventory', async () => {
  const plan = { objects: [{ id: 'tree-1', name: '技术树', asset_id: 'catalog:tree', position: [-1, 0, 2], rotation: [0, .5, 0], scale: [1, 2, 1] }] };
  const before = JSON.stringify(plan), html = await review(plan);
  for (const text of ['草稿请求对象 1 项', '对象ID：tree-1', '名称：技术树', '素材引用：catalog:tree', '位置 XYZ（米）：(-1, 0, 2)', '旋转 XYZ（弧度）：(0, 0.5, 0)', '缩放 XYZ（倍率）：(1, 2, 1)', '不是当前场景全量清单']) expect(html).toContain(text);
  expect(JSON.stringify(plan)).toBe(before);
});
it('labels missing or empty object declarations and bounds malformed entries', async () => {
  expect(await review({})).toContain('对象列表缺失或格式异常');
  expect(await review({ objects: [] })).toContain('不代表当前场景为空或布景已齐备');
  const html = await review({ objects: [{ id: '<img src=x>', position: ['0', 1, 2] }, ...Array(128).fill(null)] });
  expect(html).toContain('前128个对象'); expect(html).toContain('位置 XYZ（米）：(缺失或格式异常, 1, 2)');
  expect(html).not.toContain('<img'); expect(html).toContain('&lt;img');
});
it('bounds lists and escapes model text rather than interpreting HTML', async () => {
  const html = await review({ blockers: Array(65).fill('<img src=x onerror=alert(1)>'), bindings: Array(129).fill(null), shots: Array(65).fill(null) });
  expect(html).toContain('前64项'); expect(html).toContain('前128项'); expect(html).toContain('前64镜');
  expect(html).not.toContain('<img'); expect(html).toContain('&lt;img');
});
