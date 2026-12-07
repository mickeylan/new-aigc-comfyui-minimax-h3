import { describe, it, expect, vi, afterEach } from 'vitest';
import { requestSceneDesign, sceneDesignPreSearchTerms, SCENE_DESIGN_CALL_TIMEOUT_MS, type SceneDesignPlan, type SceneDesignStory } from './sceneDesign';
import type { StudioExecutionContext } from './studioExecutionContext';

await import('./toonflowSets');
await import('./toonflow/assetLibrary');

const context = (): StudioExecutionContext => ({ revision: 'rev', assets: [{ id: 'primitive:person', name: '胶囊人', clips: [] }], objects: [] });
const plan = (): SceneDesignPlan => ({ context_revision: 'rev', summary: '布景', questions: [], asset_queries: [], template: null, objects: [], remove_ids: [], facts: [], assumptions: [], limitations: [] });
const reply = () => ({ plan: plan(), persisted: false, applied: false, validation: 'structure_and_catalog_references_only' });
const snapshot = () => ({ sceneKey: 'k', context: context() });

afterEach(() => { vi.useRealTimers(); });

describe('AI建景提速：本地预检索与逐次超时', () => {
  it('pre-searches catalog from the command and bound scene props before the first model call', async () => {
    const story = { location: '客栈', primary: { props: '油灯、柜台', location: '客栈' }, related: [] } as unknown as SceneDesignStory;
    const terms = sceneDesignPreSearchTerms('客栈里放两把椅子', story);
    expect(terms).toEqual(expect.arrayContaining(['油灯', '柜台', '客栈', '椅子']));
    const post = vi.fn().mockResolvedValue(reply());
    await requestSceneDesign('客栈里放两把椅子', [], snapshot(), new AbortController().signal, vi.fn(), post);
    expect(post).toHaveBeenCalledTimes(1);
    const first = post.mock.calls[0][0];
    expect(first.context.assets.some((asset: { id: string }) => asset.id.startsWith('catalog:'))).toBe(true);
    expect(first.history.at(-1).content).toContain('预检索');
  });
  it('shows which call is running and how long it has waited', async () => {
    const status = vi.fn();
    await requestSceneDesign('两人交谈', [], snapshot(), new AbortController().signal, status, vi.fn().mockResolvedValue(reply()));
    expect(status).toHaveBeenCalledWith(expect.stringMatching(/第1次调用，已等待0秒/));
  });
  it('times out each call separately and aborts that request so the backend stops the model', async () => {
    vi.useFakeTimers();
    let callSignal: AbortSignal | undefined;
    const pending = requestSceneDesign('两人交谈', [], snapshot(), new AbortController().signal, vi.fn(), (_body: unknown, signal?: AbortSignal) => { callSignal = signal; return new Promise(() => {}); });
    const outcome = expect(pending).rejects.toThrow(`第1次调用等待超过${SCENE_DESIGN_CALL_TIMEOUT_MS / 1000}秒`);
    await vi.advanceTimersByTimeAsync(SCENE_DESIGN_CALL_TIMEOUT_MS);
    await outcome;
    expect(callSignal?.aborted).toBe(true);
  });
  it('user cancel aborts the in-flight request signal', async () => {
    const user = new AbortController();
    let callSignal: AbortSignal | undefined;
    const pending = requestSceneDesign('两人交谈', [], snapshot(), user.signal, vi.fn(), (_body: unknown, signal?: AbortSignal) => {
      callSignal = signal; return new Promise((_, reject) => signal!.addEventListener('abort', () => reject(signal!.reason)));
    });
    await vi.waitFor(() => expect(callSignal).toBeDefined());
    user.abort();
    await expect(pending).rejects.toBeDefined();
    expect(callSignal!.aborted).toBe(true);
  });
});
