import { afterEach, expect, it, vi } from 'vitest';
import { parseRevisionSuggestions, requestRevisionSuggestions } from './previsRevisionSuggest';
const report = { plan: { shots: [] }, observations: [], limitations: ['未覆盖第3镜'] };
const reply = (body: unknown) => ({ ok: true, status: 200, json: async () => body });
const good = { suggestions: {
  summaries: [{ shotId: 's1', seconds: 1.5, finding: '取景', detail: '角色越出画面右侧', evidenceFile: 'observation-001.png' }],
  proposals: [{ shotId: 's1', seconds: 1.5, targetId: 'a', kind: 'camera-pan', rationale: '水平对准即可', requiresHumanConfirmation: true }],
  unanswerable: ['仅凭本报告无法判断握持是否闭合'] }, persisted: false, applied: false, prompt_version: 1, validation: 'schema_and_limits_only' };
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });
it('requests suggestions once and returns them as suggestions only', async () => {
  const fetchImpl = vi.fn(async () => reply(good));
  const result = await requestRevisionSuggestions(report, { fetchImpl: fetchImpl as any });
  expect(fetchImpl).toHaveBeenCalledTimes(1);
  const [url, init] = fetchImpl.mock.calls[0] as any;
  expect(url).toBe('/api/studio/previs-revision/suggest'); expect(init.method).toBe('POST');
  expect(JSON.parse(init.body)).toEqual({ report });
  expect(result.proposals[0]).toMatchObject({ kind: 'camera-pan', requiresHumanConfirmation: true });
  expect(result.applied).toBe(false); expect(result.persisted).toBe(false); expect(result.promptVersion).toBe(1);
  expect(result.unanswerable).toEqual(['仅凭本报告无法判断握持是否闭合']);
});
it('surfaces the server error text without retrying or touching the plan', async () => {
  const fetchImpl = vi.fn(async () => ({ ok: false, status: 503, json: async () => ({ error: '请先配置已有文本模型服务' }) }));
  await expect(requestRevisionSuggestions(report, { fetchImpl: fetchImpl as any })).rejects.toThrow('请先配置已有文本模型服务');
  expect(fetchImpl).toHaveBeenCalledTimes(1);
});
it('aborts on timeout and reports it as a timeout, not a silent failure', async () => {
  vi.useFakeTimers();
  const fetchImpl = vi.fn((_url: string, init: any) => new Promise((_resolve, reject) => {
    init.signal.addEventListener('abort', () => reject(Object.assign(Error('aborted'), { name: 'AbortError' })));
  }));
  const pending = requestRevisionSuggestions(report, { fetchImpl: fetchImpl as any, timeoutMs: 1000 });
  vi.advanceTimersByTime(1000);
  await expect(pending).rejects.toThrow('修订建议请求超时（1秒），未产生任何修改');
});
it('refuses stale results when the scene or plan changed during the call', async () => {
  let current = true;
  const fetchImpl = vi.fn(async () => { current = false; return reply(good); });
  await expect(requestRevisionSuggestions(report, { fetchImpl: fetchImpl as any, isCurrent: () => current }))
    .rejects.toThrow('建议返回期间场景或镜头表已变化');
  const before = vi.fn(async () => reply(good));
  await expect(requestRevisionSuggestions(report, { fetchImpl: before as any, isCurrent: () => false }))
    .rejects.toThrow('场景或镜头表已变化，请重新采集观察报告');
  expect(before).not.toHaveBeenCalled();
});
it.each([
  ['auto apply', { ...good, applied: true }, '声称已应用'],
  ['missing arrays', { suggestions: { summaries: [], proposals: [] } }, '缺少unanswerable数组'],
  ['unknown kind', { suggestions: { ...good.suggestions, proposals: [{ ...good.suggestions.proposals[0], kind: 'auto-apply' }] } }, '类型不在允许范围内'],
  ['no confirmation', { suggestions: { ...good.suggestions, proposals: [{ ...good.suggestions.proposals[0], requiresHumanConfirmation: false }] } }, '未要求人工确认'],
  ['unknown finding', { suggestions: { ...good.suggestions, summaries: [{ ...good.suggestions.summaries[0], finding: '已通过' }] } }, '类别不在允许范围内'],
  ['long detail', { suggestions: { ...good.suggestions, summaries: [{ ...good.suggestions.summaries[0], detail: '字'.repeat(121) }] } }, '≤120字'],
  ['bad validation', { ...good, validation: 'trusted' }, '校验标记无效'],
])('rejects %s instead of showing it', async (_name, body, message) => {
  const fetchImpl = vi.fn(async () => reply(body));
  await expect(requestRevisionSuggestions(report, { fetchImpl: fetchImpl as any })).rejects.toThrow(message);
});
it('parses directly without a request and keeps empty arrays valid', () => {
  const parsed = parseRevisionSuggestions({ summaries: [], proposals: [], unanswerable: [] });
  expect(parsed).toMatchObject({ summaries: [], proposals: [], unanswerable: [], applied: false, persisted: false });
  expect(() => parseRevisionSuggestions([])).toThrow('不是对象');
});