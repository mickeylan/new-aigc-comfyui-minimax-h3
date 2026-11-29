import { expect, it, vi } from 'vitest';
import { roundTripSceneArchive } from './sceneArchiveRoundTrip';
import { sceneArchiveFormBody } from './scene-archive';
const response = (body: unknown) => ({ ok: true, json: async () => body, text: async () => JSON.stringify(body) });
it('compares the immutable submitted snapshot, not a caller object changed while waiting', async () => {
  const archive = { version: 7, camera: { fov: 45 } };
  const original = structuredClone(archive);
  const fetchImpl = vi.fn(async (url: string) => {
    if (url === '/api/scene-archives') { archive.camera.fov = 60; return response({ id: 1 }); }
    return response(original);
  });
  expect((await roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never })).equal).toBe(true);
});
it('uses the existing multipart contract and confirms source metadata before reading back', async () => {
  const archive = { version: 7 };
  const fetchImpl = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/scene-archives') {
      expect(init?.headers).toBeUndefined();
      const form = init?.body as FormData;
      expect(form.get('project_id')).toBe('3'); expect(form.get('scene_id')).toBe('5');
      expect(form.get('name')).toBe('校验.json');
      expect(await (form.get('file') as File).text()).toBe(JSON.stringify(archive));
      return response({ id: 2, project_id: 3, scene_id: 5 });
    }
    return response(archive);
  });
  const verifyCreated = vi.fn(saved => { expect(saved.scene_id).toBe(5); });
  const result = await roundTripSceneArchive(archive, { fetchImpl: fetchImpl as never, uploadBody: json => sceneArchiveFormBody(json, '校验.json', 3, 5), verifyCreated });
  expect(result.equal).toBe(true); expect(verifyCreated).toHaveBeenCalledOnce();
});
it('never proceeds to readback if the server does not confirm the source association', async () => {
  const fetchImpl = vi.fn(async () => response({ id: 8 }));
  await expect(roundTripSceneArchive({ version: 7 }, { fetchImpl: fetchImpl as never, verifyCreated: () => { throw Error('关联未确认，不要重复提交'); } })).rejects.toThrow('不要重复提交');
  expect(fetchImpl).toHaveBeenCalledOnce();
});
it('reports the already-written archive id when the scene changes during saving', async () => {
  let current = true;
  const fetchImpl = vi.fn(async () => { current = false; return response({ id: 9 }); });
  await expect(roundTripSceneArchive({ version: 7 }, { fetchImpl: fetchImpl as never, isCurrent: () => current })).rejects.toThrow('存档 #9 已保存');
  expect(fetchImpl).toHaveBeenCalledOnce();
});
