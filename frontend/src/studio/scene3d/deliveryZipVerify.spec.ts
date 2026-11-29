import { afterEach, expect, it, vi } from 'vitest';
import { createStoreZip, readStoreZip } from './zip';
import { verifyDeliveryZip } from './deliveryZipVerify';
const encoder = new TextEncoder();
const png = (bytes = 4) => new Uint8Array(bytes).fill(7);
const pack = (names = ['reference-pack.zip', 'video-delivery.zip', 'delivery.json']) => createStoreZip(names.map(name => ({ name, data: encoder.encode(name === 'delivery.json' ? '{"version":1,"shots":2}' : 'PK') })));
const withInner = (inner: { name: string; data: Uint8Array }[]) => createStoreZip([
  { name: 'reference-pack.zip', data: createStoreZip(inner) },
  { name: 'video-delivery.zip', data: encoder.encode('PK') },
  { name: 'delivery.json', data: encoder.encode('{"version":1}') }]);
afterEach(() => { vi.unstubAllGlobals(); });
it('verifies a real downloaded delivery zip through its CRCs and manifest', async () => {
  const result = await verifyDeliveryZip(pack(), { decoder: null });
  expect(result.entries).toBe(3); expect(result.names).toEqual(['reference-pack.zip', 'video-delivery.zip', 'delivery.json']);
  expect(result.manifest).toEqual({ version: 1, shots: 2 }); expect(result.bytes).toBeGreaterThan(0);
  expect(result.audio).toBe('none');
});
it('rejects a zip missing a required member instead of claiming a delivery', async () => {
  await expect(verifyDeliveryZip(pack(['reference-pack.zip', 'delivery.json']), { decoder: null })).rejects.toThrow('缺少成员：video-delivery.zip');
});
it('rejects an invalid manifest while still enforcing CRCs', async () => {
  const bytes = createStoreZip([{ name: 'reference-pack.zip', data: encoder.encode('PK') }, { name: 'video-delivery.zip', data: encoder.encode('PK') }, { name: 'delivery.json', data: encoder.encode('{') }]);
  await expect(verifyDeliveryZip(bytes, { decoder: null })).rejects.toThrow('不是有效JSON');
  const corrupt = pack(); const view = new DataView(corrupt.buffer);
  const central = view.getUint32(corrupt.length - 6, true);
  corrupt[central + 46] ^= 1;
  await expect(verifyDeliveryZip(corrupt, { decoder: null })).rejects.toThrow();
});
it('lists inner reference-pack entries and decodes their PNGs with a real decoder', async () => {
  const decoder = vi.fn(async () => ({ width: 640, height: 360, close: vi.fn() }));
  const result = await verifyDeliveryZip(withInner([{ name: 'shot-01.png', data: png() }, { name: 'notes.txt', data: encoder.encode('x') }]), { decoder });
  expect(result.media).toEqual([{ name: 'reference-pack.zip/shot-01.png', kind: 'png', bytes: 4, decoded: true, width: 640, height: 360 }]);
  expect(result.mediaDecoded).toBe(1); expect(decoder).toHaveBeenCalledTimes(1);
  expect(decoder.mock.calls[0][0]).toBeInstanceOf(Blob);
  expect((decoder.mock.calls[0][0] as Blob).type).toBe('image/png');
});
it('never reports a corrupt PNG as decoded and keeps going', async () => {
  const decoder = vi.fn(async (blob: Blob) => (blob.size === 4 ? { width: 0, height: 0 } : { width: 2, height: 2 }));
  const result = await verifyDeliveryZip(withInner([{ name: 'bad.png', data: png(4) }, { name: 'good.png', data: png(9) }]), { decoder });
  expect(result.media.map(item => [item.name, item.decoded])).toEqual([['reference-pack.zip/bad.png', false], ['reference-pack.zip/good.png', true]]);
  expect(result.media[0].detail).toContain('解码尺寸无效');
  expect(result.mediaDecoded).toBe(1);
  const thrown = vi.fn(async () => { throw Error('libpng: broken'); });
  const failing = await verifyDeliveryZip(withInner([{ name: 'bad.png', data: png() }]), { decoder: thrown });
  expect(failing.media[0].decoded).toBe(false); expect(failing.media[0].detail).toContain('libpng: broken');
});
it('reports an unsupported runtime and an unparsable reference pack instead of claiming a pass', async () => {
  const unsupported = await verifyDeliveryZip(withInner([{ name: 'shot-01.png', data: png() }]), { decoder: null });
  expect(unsupported.media[0]).toMatchObject({ decoded: false }); expect(unsupported.media[0].detail).toContain('createImageBitmap');
  const broken = await verifyDeliveryZip(createStoreZip([
    { name: 'reference-pack.zip', data: encoder.encode('not a zip') },
    { name: 'video-delivery.zip', data: encoder.encode('PK') },
    { name: 'delivery.json', data: encoder.encode('{"version":1}') }]), { decoder: null });
  expect(broken.nested).toContain('未解码内层媒体'); expect(broken.media).toEqual([]);
  expect(readStoreZip(pack()).find(entry => entry.name === 'video-delivery.zip')!.data.length).toBe(2);
});
it('falls back to a global createImageBitmap when no decoder option is given', async () => {
  const bitmap = vi.fn(async () => ({ width: 100, height: 50 }));
  vi.stubGlobal('createImageBitmap', bitmap);
  const result = await verifyDeliveryZip(withInner([{ name: 'shot-01.png', data: png() }]));
  expect(result.media[0]).toMatchObject({ decoded: true, width: 100, height: 50 }); expect(bitmap).toHaveBeenCalledTimes(1);
});
it('reports video bytes without decoding frames or claiming audio', async () => {
  const result = await verifyDeliveryZip(withInner([{ name: 'clip.webm', data: new Uint8Array(2048) }]), { decoder: async () => ({ width: 1, height: 1 }) });
  expect(result.media).toEqual([{ name: 'reference-pack.zip/clip.webm', kind: 'webm', bytes: 2048, decoded: false, detail: '视频只核对字节长度，未解码帧；无音频通路' }]);
  expect(result.audio).toBe('none');
});