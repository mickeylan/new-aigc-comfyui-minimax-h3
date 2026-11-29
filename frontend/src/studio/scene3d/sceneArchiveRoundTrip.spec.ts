import { expect, it, vi } from 'vitest';
import { canonicalJson, roundTripSceneArchive } from './sceneArchiveRoundTrip';
const archive = { version: 7, type: 'scene3d', model: { data: { objects: [{ id: 'o1', name: '甲', position: [1, 0, 2] }], environment: {} } }, savedAt: '2026-11-28T00:00:00.000Z' };
const reply = (ok: boolean, body: unknown, status = ok ? 200 : 400) => ({ ok, status, json: async () => body, text: async () => typeof body === 'string' ? body : JSON.stringify(body) });
it('saves the exported JSON and reads it straight back, reporting equality', async () => {
  const fetchImpl = vi.fn(async (url: string) => url === '/api/scene-archives' ? reply(true, { id: 12 }) : reply(true, archive));
  const result = await roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never, name: '试试' });
  expect(fetchImpl.mock.calls.map(call => call[0])).toEqual(['/api/scene-archives', '/api/scene-archives/12']);
  expect((fetchImpl.mock.calls[0][1] as RequestInit).body).toBe(JSON.stringify(archive));
  expect(result).toMatchObject({ id: 12, equal: true, differences: [], version: 7 });
  expect(result.bytes).toBe(new TextEncoder().encode(JSON.stringify(archive)).length);
});
it('reports the first difference instead of claiming a pass', async () => {
  const changed = structuredClone(archive); changed.model.data.objects[0]!.position = [1, 0, 2.5];
  const fetchImpl = vi.fn(async (url: string) => url === '/api/scene-archives' ? reply(true, { id: 3 }) : reply(true, changed));
  const result = await roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never });
  expect(result.equal).toBe(false);
  expect(result.differences[0]).toContain('读回为');
});
it('treats key order as equal but content changes as different', () => {
  expect(canonicalJson({ b: 1, a: [2, { d: 3, c: 4 }] })).toBe(canonicalJson({ a: [2, { c: 4, d: 3 }], b: 1 }));
  expect(canonicalJson({ a: 1 })).not.toBe(canonicalJson({ a: 2 }));
});
it.each([
  ['save failure', async () => reply(false, { error: '登记场景存档失败：disk full' }, 500), '登记场景存档失败'],
  ['missing id', async () => reply(true, { ok: true }), '没有拿到有效 id'],
  ['read failure', async (url: string) => url === '/api/scene-archives' ? reply(true, { id: 5 }) : reply(false, { error: '存档文件读不到' }, 500), '存档文件读不到'],
  ['not json', async (url: string) => url === '/api/scene-archives' ? reply(true, { id: 5 }) : reply(true, 'not-json'), '读回内容不是JSON'],
])('rejects %s', async (_name, fetchImpl, message) => {
  await expect(roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never })).rejects.toThrow(message);
});
it('refuses a non-object archive and a stale scene', async () => {
  await expect(roundTripSceneArchive([] as never)).rejects.toThrow('场景存档必须是对象');
  const fetchImpl = vi.fn();
  await expect(roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never, isCurrent: () => false })).rejects.toThrow('场景已变化');
  expect(fetchImpl).not.toHaveBeenCalled();
});
it('drops a result whose scene changed while reading it back', async () => {
  let current = true;
  const fetchImpl = vi.fn(async (url: string) => { if (url !== '/api/scene-archives') { current = false; return reply(true, archive); } return reply(true, { id: 9 }); });
  await expect(roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never, isCurrent: () => current })).rejects.toThrow('往返结果作废');
});