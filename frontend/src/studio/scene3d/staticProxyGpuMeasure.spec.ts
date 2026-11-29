import { describe, expect, it, vi } from 'vitest';
import { measureProxyGpu } from './staticProxyGpuMeasure';
function fixture() {
  let n = 0;
  const gl: any = { CURRENT_QUERY: 1, QUERY_RESULT_AVAILABLE: 2, QUERY_RESULT: 3,
    getExtension: () => ({ TIME_ELAPSED_EXT: 4, GPU_DISJOINT_EXT: 5 }),
    isContextLost: () => false, getParameter: () => false, getQuery: () => null,
    createQuery: vi.fn(() => ({ n: n++ })), beginQuery: vi.fn(), endQuery: vi.fn(), deleteQuery: vi.fn(), flush: vi.fn(),
    getQueryParameter: vi.fn((q: any, key: number) => key === 2 ? true : [3e6, 2e6, 1e6, 4e6, 5e6, 1e6][q.n]),
  };
  const direct = vi.fn(), proxied = vi.fn(), isCurrent = vi.fn(() => true);
  return { gl, direct, proxied, isCurrent };
}
describe('bounded GPU timer queries', () => {
  it('reads nanoseconds, takes separate medians and releases every query', async () => {
    const f = fixture(); const r = await measureProxyGpu(f);
    expect(r).toMatchObject({ beforeMs: 3, afterMs: 2, frames: 3, visuallyApproved: false });
    expect(f.direct).toHaveBeenCalledTimes(3); expect(f.proxied).toHaveBeenCalledTimes(3);
    expect(f.gl.endQuery).toHaveBeenCalledTimes(6); expect(f.gl.deleteQuery).toHaveBeenCalledTimes(6);
  });
  it('ends and deletes a query even when synchronous rendering fails', async () => {
    const f = fixture(); f.direct.mockImplementation(() => { throw Error('draw failed'); });
    await expect(measureProxyGpu(f)).rejects.toThrow('draw failed');
    expect(f.gl.endQuery).toHaveBeenCalledTimes(1); expect(f.gl.deleteQuery).toHaveBeenCalledTimes(1);
  });
  it.each(['unsupported', 'busy', 'disjoint', 'lost', 'stale'] as const)('rejects %s without allocating', async mode => {
    const f = fixture();
    if (mode === 'unsupported') f.gl.getExtension = () => null;
    if (mode === 'busy') f.gl.getQuery = () => ({});
    if (mode === 'disjoint') f.gl.getParameter = () => true;
    if (mode === 'lost') f.gl.isContextLost = () => true;
    if (mode === 'stale') f.isCurrent.mockReturnValue(false);
    await expect(measureProxyGpu(f)).rejects.toThrow(); expect(f.gl.createQuery).not.toHaveBeenCalled();
  });
  it('drops results if disjoint is raised after drawing and releases query', async () => {
    const f = fixture(); f.direct.mockImplementation(() => { f.gl.getParameter = () => true; });
    await expect(measureProxyGpu(f)).rejects.toThrow('disjoint'); expect(f.gl.deleteQuery).toHaveBeenCalledTimes(1);
  });
  it('bounds waiting and releases the query on timeout', async () => {
    const f = fixture(); f.gl.getQueryParameter.mockReturnValue(false);
    await expect(measureProxyGpu({ ...f, timeoutMs: 1 })).rejects.toThrow('超时');
    expect(f.gl.deleteQuery).toHaveBeenCalledTimes(1);
  });
  it('does not retain hidden proxy objects across the async wait', async () => {
    const f = fixture(); let hidden = false;
    f.proxied.mockImplementation(() => { hidden = true; try { /* render */ } finally { hidden = false; } });
    f.gl.getQueryParameter.mockImplementation((_q: any, key: number) => { expect(hidden).toBe(false); return key === 2 ? true : 1e6; });
    await expect(measureProxyGpu({ ...f, frames: 1 })).resolves.toMatchObject({ afterMs: 1 });
  });
  it('rejects invalid results and parameters', async () => {
    const f = fixture(); f.gl.getQueryParameter.mockImplementation((_q: any, k: number) => k === 2 ? true : NaN);
    await expect(measureProxyGpu(f)).rejects.toThrow('无效'); expect(f.gl.deleteQuery).toHaveBeenCalledTimes(1);
    await expect(measureProxyGpu({ ...fixture(), frames: 6 })).rejects.toThrow('帧数');
    await expect(measureProxyGpu({ ...fixture(), timeoutMs: 0 })).rejects.toThrow('超时');
  });
});
