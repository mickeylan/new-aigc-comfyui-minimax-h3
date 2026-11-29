import { expect, it, vi } from 'vitest';
import { scanDeliveryDirectory } from './deliveryDirectoryScan';
import { createStoreZip } from './zip';

const bytes = (text: string) => new TextEncoder().encode(text);
const child = createStoreZip([{ name: 'readme.txt', data: bytes('test') }]);
const entry = (name: string, data: Uint8Array) => ({ kind: 'file' as const, name, getFile: async () => new File([data], name) });
const scan = (manifest = '{}', reference = child, video = child) => scanDeliveryDirectory(async () => ({
  name: 'isolated', values: async function* () {
    yield entry('reference-pack.zip', reference); yield entry('video-delivery.zip', video);
    yield entry('delivery.json', bytes(manifest));
  },
}));
it('accepts the unpacked three-member directory without requiring a total ZIP inside a child', async () => {
  const result = await scan();
  expect(result.failures).toEqual([]);
  expect(result.verified?.names).toEqual(['reference-pack.zip', 'video-delivery.zip', 'delivery.json']);
  expect(result.verified?.manifest).toEqual({});
});
it.each(['not-json', '[]', 'null'])('never returns verified for invalid directory manifest %s', async manifest => {
  const result = await scan(manifest);
  expect(result.verified).toBeNull(); expect(result.failures.length).toBeGreaterThan(0);
});
it('checks both child ZIP bodies and CRCs', async () => {
  const damaged = child.slice(); damaged[40] ^= 1;
  for (const result of [await scan('{}', damaged), await scan('{}', child, damaged)]) {
    expect(result.verified).toBeNull(); expect(result.failures.join()).toContain('ZIP校验失败');
  }
});
it('counts unrelated entries toward the scan budget without opening them', async () => {
  const getFile = vi.fn();
  await expect(scanDeliveryDirectory(async () => ({ values: async function* () {
    for (let i = 0; i < 65; i++) yield { kind: 'file' as const, name: `${i}.txt`, getFile };
  } }))).rejects.toThrow('64 项上限');
  expect(getFile).not.toHaveBeenCalled();
});
it('rejects an oversized member before allocating its bytes', async () => {
  const arrayBuffer = vi.fn();
  await expect(scanDeliveryDirectory(async () => ({ values: async function* () {
    yield { kind: 'file' as const, name: 'reference-pack.zip', getFile: async () => ({ size: 257 * 1024 * 1024, arrayBuffer }) as unknown as File };
  } }))).rejects.toThrow('上限');
  expect(arrayBuffer).not.toHaveBeenCalled();
});
