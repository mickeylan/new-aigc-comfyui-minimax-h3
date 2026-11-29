import { useEffect, useState } from 'react';
import { validateShotExecution } from './shotExecution';

/** Local inputs become a JSON edit only after explicit validation. Resets local inputs when the parent execution buffer changes. */
export default function ExecutionTimingEditor({ execution, duration, actorIndex, beatIndex, label, disabled, onChange }: {
  execution: any; duration: number; actorIndex: number; beatIndex: number; label: string; disabled: boolean;
  onChange: (timing: { sourceIn: number; rate: number }) => void;
}) {
  const timing = execution.actors[actorIndex].beats[beatIndex].timing;
  const malformed = timing !== undefined && (!timing || typeof timing !== 'object' || Array.isArray(timing) || Object.keys(timing).some(key => !['sourceIn', 'rate'].includes(key)));
  const [sourceIn, setSourceIn] = useState(String(timing?.sourceIn ?? 0));
  const [rate, setRate] = useState(String(timing?.rate ?? 1));
  const [error, setError] = useState('');
  useEffect(() => { setSourceIn(String(timing?.sourceIn ?? 0)); setRate(String(timing?.rate ?? 1)); setError(''); }, [execution, actorIndex, beatIndex]);
  return <fieldset disabled={disabled || malformed} aria-label={`${label} 时间适配`}>
    <p>{timing === undefined ? '原段未声明有限片段窗口；填写数值不会立即修改，明确写入后不再隐式循环。' : '有限片段窗口：入点 + 动作区间时长 × 速率不得超过片段时长。'}</p>
    {malformed && <p role="note">时间参数格式异常，请先在JSON中修正；不自动丢弃未知字段。</p>}
    <label>片段入点（秒）<input aria-label={`${label} 入点`} type="number" min={0} max={86400} step="any" value={sourceIn} onChange={e => { setSourceIn(e.target.value); setError(''); }} /></label>
    <label>播放速率<input aria-label={`${label} 速率`} type="number" min={.25} max={4} step="any" value={rate} onChange={e => { setRate(e.target.value); setError(''); }} /></label>
    <button type="button" onClick={() => {
      try {
        if (!sourceIn.trim() || !rate.trim()) throw Error('入点和速率不能为空');
        const next = { sourceIn: Number(sourceIn), rate: Number(rate) };
        const proposed = structuredClone(execution);
        proposed.actors[actorIndex].beats[beatIndex].timing = next;
        validateShotExecution(proposed, duration);
        onChange(next); setError('');
      } catch (cause) { setError(`未写入：${cause instanceof Error ? cause.message : String(cause)}；请检查片段窗口及本镜执行结构`); }
    }}>写入本段时间参数（仍须暂存）</button>
    {error && <p role="alert">{error}</p>}
  </fieldset>;
}
