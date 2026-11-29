import { expect, it, vi } from 'vitest';
import { decodeWebmFrames } from './webmFrameDecode';
import { scanDeliveryDirectory } from './deliveryDirectoryScan';
import { createStoreZip } from './zip';

/** Minimal <video> stand-in: dispatching 'loadedmetadata'/'seeked' asynchronously like a browser. */
function fakeVideo(duration = 2, size = [64, 36]) {
  const listeners = new Map<string, Set<() => void>>();
  const video = { videoWidth: size[0], videoHeight: size[1], duration, currentTime: -1, src: '', load: vi.fn(), pause: vi.fn(),
    addEventListener: (type: string, listener: () => void) => { const set = listeners.get(type) ?? new Set(); set.add(listener); listeners.set(type, set); },
    removeEventListener: (type: string, listener: () => void) => listeners.get(type)?.delete(listener) };
  const fire = (type: string) => { setTimeout(() => listeners.get(type)?.forEach(listener => listener()), 0); };
  // Setting currentTime must eventually fire 'seeked', exactly like a real seek.
  return { video, fire, set currentTime(value: number) { video.currentTime = value; fire('seeked'); } };
}
const canvasFactory = (luma: number) => (width: number, height: number) => ({ width, height, getContext: () => ({
  drawImage: () => {},
  getImageData: () => ({ data: new Uint8ClampedArray(width * height * 4).fill(luma) }) }) });
it('reports luminance statistics but refuses overall success when a requested timestamp is out of range', async () => {
  const handle = fakeVideo(4);
  const created: string[] = [];
  const promise = decodeWebmFrames(new Blob(['x']), [0.5, 0.5, 2, 9], {
    createVideo: () => {
      const proxied = Object.create(handle.video);
      Object.defineProperty(proxied, 'currentTime', { get: () => handle.video.currentTime, set: value => { handle.currentTime = value; } });
      setTimeout(() => handle.fire('loadedmetadata'), 0);
      return proxied;
    },
    createCanvas: canvasFactory(120) as never,
    createUrl: () => { created.push('blob:fake'); return 'blob:fake'; }, revokeUrl: url => created.push(`revoke:${url}`), timeoutMs: 1000,
  });
  const report = await promise;
  expect(report.decoded).toBe(false);
  expect(report.detail).toContain('部分采样时刻未解码');
  expect(report.duration).toBe(4);
  expect(report.samples.map(sample => sample.seconds)).toEqual([0.5, 2, 9]);
  expect(report.samples[0]).toMatchObject({ width: 64, height: 36, meanLuma: 120, nonBlackRatio: 1 });
  expect(report.samples[2]).toMatchObject({ width: 0, height: 0, meanLuma: 0 });
  expect(created).toEqual(['blob:fake', 'revoke:blob:fake']);
  expect(handle.video.pause).toHaveBeenCalled();
});
it('reports a timeout or missing canvas as undecoded instead of a pass', async () => {
  const dead = { videoWidth: 0, videoHeight: 0, duration: 0, currentTime: 0, addEventListener: () => {}, removeEventListener: () => {}, pause: vi.fn() };
  const timeout = await decodeWebmFrames(new Blob(['x']), [0], { createVideo: () => dead as never, createCanvas: canvasFactory(0) as never, createUrl: () => 'blob:x', revokeUrl: () => {}, timeoutMs: 30 });
  expect(timeout).toMatchObject({ decoded: false });
  expect(timeout.detail).toContain('超时');
  const handle = fakeVideo();
  const noCanvas = await decodeWebmFrames(new Blob(['x']), [0], { createVideo: () => {
    const proxied = Object.create(handle.video);
    Object.defineProperty(proxied, 'currentTime', { get: () => 0, set: value => { handle.currentTime = value; } });
    setTimeout(() => handle.fire('loadedmetadata'), 0);
    return proxied;
  }, createCanvas: () => null, createUrl: () => 'blob:y', revokeUrl: () => {}, timeoutMs: 500 });
  expect(noCanvas).toMatchObject({ decoded: false, detail: '无法创建画布，未解码视频帧' });
});
const fileHandle = (name: string, data: Uint8Array) => ({ kind: 'file' as const, name, getFile: async () => new File([data], name) });
it('scans a picked directory, verifies the ZIP by content and names what is missing', async () => {
  const zip = createStoreZip([{ name: 'reference-pack.zip', data: new Uint8Array([1, 2, 3]) }, { name: 'video-delivery.zip', data: new Uint8Array([4]) },
    { name: 'delivery.json', data: new TextEncoder().encode('{"version":1,"shots":2}') }]);
  const scan = await scanDeliveryDirectory(async () => ({ name: 'Downloads', values: async function* () {
    yield fileHandle('delivery.json', new TextEncoder().encode('{"version":1,"shots":2}'));
    yield fileHandle('reference-pack.zip', zip);
    yield fileHandle('unrelated.txt', new Uint8Array([9]));
    yield { kind: 'directory' as const, name: 'sub', getFile: async () => { throw Error('should not read a directory'); } };
  } }));
  expect(scan.directory).toBe('Downloads');
  expect(scan.files).toEqual(['delivery.json', 'reference-pack.zip']);
  expect(scan.missing).toEqual(['video-delivery.zip']);
  expect(scan.verified).toBeNull();
  expect(scan.failures.join(' ')).toContain('目录缺少 video-delivery.zip');
});
it('surfaces a tampered ZIP as a failure, not a pass', async () => {
  const zip = createStoreZip([{ name: 'delivery.json', data: new TextEncoder().encode('{}') }]);
  zip[zip.length - 1] = (zip[zip.length - 1]! + 1) % 255;
  const scan = await scanDeliveryDirectory(async () => ({ name: 'Downloads', values: async function* () {
    yield fileHandle('reference-pack.zip', zip);
    yield fileHandle('video-delivery.zip', zip);
    yield fileHandle('delivery.json', new TextEncoder().encode('{}'));
  } }));
  expect(scan.missing).toEqual([]);
  expect(scan.verified).toBeNull();
  expect(scan.failures.join(' ')).toMatch(/校验失败|ZIP/);
});