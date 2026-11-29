/** Bounded measurement of the static proxy against the same camera. Reads real pixels
 * through the caller-supplied GL context; never guesses a benefit from proxy counts alone. */
export type ProxyMeasure = {
  frames: number;
  before: { drawCalls: number; cpuMs: number };
  after: { drawCalls: number; cpuMs: number };
  batchedMeshes: number; proxyCount: number;
  pixels: { width: number; height: number; differingComponents: number; maxChannelDelta: number; equal: boolean };
  gpuTimer: 'unavailable' | 'extension-present-unread';
};
type RendererLike = { render(scene: unknown, camera: unknown): void; info: { render: { calls: number } };
  getContext(): { finish?(): void; drawingBufferWidth: number; drawingBufferHeight: number; readPixels(x: number, y: number, w: number, h: number, format: number, type: number, pixels: Uint8Array): void; getExtension?(name: string): unknown } };
const RGBA = 0x1908, UNSIGNED_BYTE = 0x1401, MAX_PIXELS = 4_000_000;
function compare(a: Uint8Array, b: Uint8Array) {
  let differing = 0, max = 0;
  for (let i = 0; i < a.length; i++) { const delta = Math.abs(a[i] - b[i]); if (delta) differing++; if (delta > max) max = delta; }
  return { differingComponents: differing, maxChannelDelta: max, equal: differing === 0 };
}
function median(times: number[]) { const sorted = [...times].sort((a, b) => a - b); return sorted[Math.floor(sorted.length / 2)]; }
/** Renders `frames` frames directly and through the proxy, compares draw calls, a
 * finish-synchronised CPU median and the final RGBA pixels. Throws instead of
 * reporting a half measurement when the canvas is missing or too large. */
export function measureProxyBenefit({ renderer, scene, camera, entries, excluded, proxy, frames = 3 }: {
  renderer: RendererLike; scene: unknown; camera: unknown;
  entries: readonly { id: string; object: { visible: boolean } }[]; excluded: ReadonlySet<string>;
  proxy: { render(scene: any, entries: any, excluded: ReadonlySet<string>, draw: () => void): { batchedMeshes: number; proxyCount: number } };
  frames?: number;
}): ProxyMeasure {
  if (!Number.isSafeInteger(frames) || frames < 1 || frames > 10) throw Error('帧数须为1–10');
  const gl = renderer.getContext(), width = gl.drawingBufferWidth, height = gl.drawingBufferHeight;
  if (!width || !height) throw Error('视口尺寸无效');
  if (width * height > MAX_PIXELS) throw Error('视口像素超过400万，拒绝整屏回读；请缩小窗口');
  const before = new Uint8Array(width * height * 4), after = new Uint8Array(width * height * 4);
  const run = (draw: () => void) => { const times: number[] = []; let calls = 0;
    for (let i = 0; i < frames; i++) { const t = performance.now(); draw(); gl.finish?.(); times.push(performance.now() - t); calls = renderer.info.render.calls; }
    return { drawCalls: calls, cpuMs: Math.round(median(times) * 100) / 100 };
  };
  const direct = run(() => renderer.render(scene, camera));
  gl.readPixels(0, 0, width, height, RGBA, UNSIGNED_BYTE, before);
  let built = { batchedMeshes: 0, proxyCount: 0 };
  const proxied = run(() => { built = proxy.render(scene, entries, excluded, () => renderer.render(scene, camera)); });
  gl.readPixels(0, 0, width, height, RGBA, UNSIGNED_BYTE, after);
  return { frames, before: direct, after: proxied, batchedMeshes: built.batchedMeshes, proxyCount: built.proxyCount,
    pixels: { width, height, ...compare(before, after) },
    gpuTimer: gl.getExtension?.('EXT_disjoint_timer_query_webgl2') ? 'extension-present-unread' : 'unavailable' };
}