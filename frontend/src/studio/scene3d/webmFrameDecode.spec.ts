import { expect, it, vi } from 'vitest';
import { decodeWebmFrames } from './webmFrameDecode';

function fixture(options: { zeroSize?: boolean; error?: boolean; throwLoad?: boolean; noData?: boolean } = {}) {
  const listeners = new Map<string, Set<() => void>>();
  const emit = (type: string) => [...listeners.get(type) ?? []].forEach(fn => fn());
  let time = 0, src = '';
  const video = {
    videoWidth: options.zeroSize ? 0 : 100, videoHeight: options.zeroSize ? 0 : 1000,
    duration: 2, readyState: options.noData ? 1 : 2,
    get currentTime() { return time; },
    set currentTime(value: number) { if (time === value) throw Error('must not seek to unchanged time'); time = value; emit('seeked'); },
    get src() { return src; }, set src(value: string) { src = value; },
    load: vi.fn(() => { if (!src) return; if (options.throwLoad) throw Error('load failed'); emit(options.error ? 'error' : 'loadedmetadata'); }),
    pause: vi.fn(), removeAttribute: vi.fn(() => { src = ''; }),
    addEventListener: (type: string, fn: () => void) => { const set = listeners.get(type) ?? new Set(); set.add(fn); listeners.set(type, set); },
    removeEventListener: (type: string, fn: () => void) => { listeners.get(type)?.delete(fn); },
  };
  const sizes: number[][] = [], revokeUrl = vi.fn();
  const deps = { createVideo: () => video, createUrl: () => 'blob:test', revokeUrl, timeoutMs: 30,
    createCanvas: (w: number, h: number) => { sizes.push([w, h]); return { width: w, height: h, getContext: () => ({ drawImage: vi.fn(), getImageData: () => ({ data: new Uint8ClampedArray(w * h * 4).fill(120) }) }) }; },
  };
  return { video, sizes, revokeUrl, deps, remaining: () => [...listeners.values()].reduce((n, set) => n + set.size, 0) };
}
it('registers metadata listeners before synchronous load and decodes time zero without seeking', async () => {
  const f = fixture(); const report = await decodeWebmFrames(new Blob(['x']), [0, 0.5, 1], f.deps);
  expect(report.decoded).toBe(true); expect(report.samples).toHaveLength(3);
  expect(report.samples.every(sample => sample.meanLuma === 120 && sample.nonBlackRatio === 1)).toBe(true);
  expect(f.sizes).toEqual([[16, 160], [16, 160], [16, 160]]);
  expect(f.video.removeAttribute).toHaveBeenCalledWith('src'); expect(f.video.pause).toHaveBeenCalled();
  expect(f.revokeUrl).toHaveBeenCalledWith('blob:test'); expect(f.remaining()).toBe(0);
});
it.each([{ zeroSize: true }, { error: true }, { throwLoad: true }, { noData: true }])('fails closed and frees listeners/resources: %j', async options => {
  const f = fixture(options); const report = await decodeWebmFrames(new Blob(['x']), [0], f.deps);
  expect(report.decoded).toBe(false); expect(report.detail).toBeTruthy();
  expect(f.revokeUrl).toHaveBeenCalledOnce(); expect(f.remaining()).toBe(0);
});
it('retains decoded evidence but never treats out-of-range samples as a complete pass', async () => {
  const f = fixture(); const report = await decodeWebmFrames(new Blob(['x']), [0, 2], f.deps);
  expect(report.decoded).toBe(false); expect(report.samples[0].width).toBeGreaterThan(0);
  expect(report.samples[1].error).toContain('超出');
});
it.each([[], [-1], [NaN], [Infinity], [0, 1, 2, 3, 4, 5, 6, 7, 8]].map(times => ({ times })))('rejects invalid sample request $times before creating media', async ({ times }) => {
  const f = fixture(); const createVideo = vi.fn(f.deps.createVideo);
  const result = await decodeWebmFrames(new Blob(['x']), times, { ...f.deps, createVideo });
  expect(result.decoded).toBe(false); expect(createVideo).not.toHaveBeenCalled();
});
