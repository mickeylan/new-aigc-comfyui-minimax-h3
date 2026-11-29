import { expect, it, vi } from 'vitest';
import { measureProxyBenefit } from './staticProxyMeasure';
const pixels = (values: number[]) => new Uint8Array(values);
function fixture(over: { width?: number; height?: number; direct?: Uint8Array; proxied?: Uint8Array; timer?: boolean; frames?: number } = {}) {
  const width = over.width ?? 2, height = over.height ?? 1;
  let pass = 'direct', calls = 0;
  const gl = { drawingBufferWidth: width, drawingBufferHeight: height, finish: vi.fn(), readPixels: vi.fn((_x, _y, _w, _h, _f, _t, target: Uint8Array) => {
    target.set(pass === 'direct' ? (over.direct ?? pixels([1, 2, 3, 255, 9, 9, 9, 255])) : (over.proxied ?? pixels([1, 2, 3, 255, 9, 9, 9, 255])));
  }), getExtension: vi.fn(() => over.timer ? {} : null) };
  const renderer = { render: vi.fn(() => { calls += 1; }), info: { render: { get calls() { return calls; } } }, getContext: () => gl };
  const draw = () => renderer.render({}, {});
  const proxy = { render: vi.fn((_scene: unknown, _entries: unknown, _excluded: unknown, callback: () => void) => { pass = 'proxied'; callback(); return { batchedMeshes: 2, proxyCount: 1 }; }) };
  return { width, height, renderer, gl, proxy, run: (frames = 3) => measureProxyBenefit({ renderer, scene: {}, camera: {}, entries: [{ id: 'a', object: { visible: true } }, { id: 'b', object: { visible: true } }], excluded: new Set<string>(), proxy, frames }) };
}
it('measures draw calls, median-synchronised CPU time and identical pixels without hiding the finish sync', () => {
  const f = fixture(), result = f.run(4);
  expect(f.renderer.render).toHaveBeenCalledTimes(8);
  expect(f.proxy.render).toHaveBeenCalledTimes(4);
  expect(f.gl.finish).toHaveBeenCalledTimes(8);
  expect(result).toMatchObject({ frames: 4, before: { drawCalls: 4, cpuMs: expect.any(Number) }, after: { drawCalls: 8, cpuMs: expect.any(Number) }, batchedMeshes: 2, proxyCount: 1 });
  expect(result.pixels).toEqual({ width: 2, height: 1, differingComponents: 0, maxChannelDelta: 0, equal: true });
  expect(result.gpuTimer).toBe('unavailable');
});
it('reports real channel differences instead of calling them equal', () => {
  const f = fixture({ direct: pixels([0, 0, 0, 255, 10, 10, 10, 255]), proxied: pixels([0, 0, 7, 255, 10, 4, 10, 255]), timer: true });
  const result = f.run(1);
  expect(result.pixels).toMatchObject({ differingComponents: 2, maxChannelDelta: 7, equal: false });
  expect(result.gpuTimer).toBe('extension-present-unread');
});
it('rejects an invalid frame count, empty or oversized viewport without reading a half frame', () => {
  const small = fixture({ width: 0, height: 0 });
  expect(() => small.run()).toThrow('视口尺寸无效');
  const huge = fixture({ width: 4000, height: 1001 });
  expect(() => huge.run()).toThrow('400万');
  const normal = fixture();
  expect(() => normal.run(0)).toThrow('1–10');
  expect(() => normal.run(11)).toThrow('1–10');
  expect(normal.gl.readPixels).not.toHaveBeenCalled();
});