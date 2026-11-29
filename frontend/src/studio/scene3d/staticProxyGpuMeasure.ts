/** GPU elapsed queries only: not CPU timing, screen FPS or visual approval. */
export type ProxyGpuMeasure = { frames: number; beforeMs: number; afterMs: number; source: 'EXT_disjoint_timer_query_webgl2'; visuallyApproved: false };
type Options = {
  gl: WebGL2RenderingContext; direct(): void; proxied(): void;
  isCurrent(): boolean; frames?: number; timeoutMs?: number;
};
export async function measureProxyGpu({ gl, direct, proxied, isCurrent, frames = 3, timeoutMs = 1500 }: Options): Promise<ProxyGpuMeasure> {
  if (!Number.isSafeInteger(frames) || frames < 1 || frames > 5) throw Error('GPU采样帧数须为1–5');
  if (!Number.isFinite(timeoutMs) || timeoutMs < 1 || timeoutMs > 3000) throw Error('GPU查询超时须为1–3000毫秒');
  const ext = gl.getExtension('EXT_disjoint_timer_query_webgl2');
  if (!ext || typeof gl.createQuery !== 'function') throw Error('GPU计时扩展不可用');
  const check = () => {
    if (!isCurrent()) throw Error('场景已变化，GPU测量作废');
    if (gl.isContextLost()) throw Error('WebGL上下文已丢失，GPU测量作废');
    if (gl.getParameter(ext.GPU_DISJOINT_EXT)) throw Error('GPU计时不连续（disjoint），测量作废');
  };
  const sample = async (draw: () => void) => {
    check();
    if (gl.getQuery(ext.TIME_ELAPSED_EXT, gl.CURRENT_QUERY)) throw Error('已有GPU计时查询，拒绝干扰');
    const query = gl.createQuery();
    if (!query) throw Error('无法创建GPU计时查询');
    let active = false;
    try {
      gl.beginQuery(ext.TIME_ELAPSED_EXT, query); active = true;
      // Both callbacks must be synchronous; proxy.render restores originals before waiting.
      draw();
      gl.endQuery(ext.TIME_ELAPSED_EXT); active = false;
      gl.flush();
      const deadline = performance.now() + timeoutMs;
      for (;;) {
        check();
        if (gl.getQueryParameter(query, gl.QUERY_RESULT_AVAILABLE)) {
          const ns = gl.getQueryParameter(query, gl.QUERY_RESULT);
          if (typeof ns !== 'number' || !Number.isFinite(ns) || ns < 0) throw Error('GPU查询返回无效耗时');
          return ns / 1_000_000;
        }
        if (performance.now() >= deadline) throw Error('GPU查询超时，未取得毫秒结果');
        await new Promise(resolve => setTimeout(resolve, 16));
      }
    } finally {
      try { if (active) gl.endQuery(ext.TIME_ELAPSED_EXT); }
      finally { gl.deleteQuery(query); }
    }
  };
  const before: number[] = [], after: number[] = [];
  for (let i = 0; i < frames; i++) { before.push(await sample(direct)); after.push(await sample(proxied)); }
  check();
  const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
  return { frames, beforeMs: median(before), afterMs: median(after), source: 'EXT_disjoint_timer_query_webgl2', visuallyApproved: false };
}
