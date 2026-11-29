import { useEffect, useState } from 'react';
import { validateShotExecution } from './shotExecution';

export type BeatPath = { from: { x: number; z: number }; to: { x: number; z: number }; yaw: number };
const labels = ['起点X', '起点Z', '终点X', '终点Z', '朝向弧度'];
function pointAllowed(p: any) {
  return !!p && typeof p === 'object' && !Array.isArray(p) && Object.keys(p).every(k => k === 'x' || k === 'z');
}
export function reviseExecutionPathGroup(execution: any, duration: number, actorIndex: number, beatIndex: number, values: string[], syncNeighbors = false) {
  if (syncNeighbors) validateShotExecution(execution, duration); // Never silently repair pre-existing discontinuity or unknown fields.
  const beat = execution?.actors?.[actorIndex]?.beats?.[beatIndex];
  if (!beat || !pointAllowed(beat.from) || !pointAllowed(beat.to)) throw Error('原走位格式异常或含未知字段，请先修正JSON');
  if (values.length !== 5 || values.some(s => !s.trim() || !Number.isFinite(Number(s)))) throw Error('请完整填写五个有限数值，空值不代表0');
  const [fx, fz, tx, tz, yaw] = values.map(Number);
  const path = { from: { x: fx, z: fz }, to: { x: tx, z: tz }, yaw };
  const next = structuredClone(execution);
  const beats = next.actors[actorIndex].beats;
  Object.assign(beats[beatIndex], path);
  if (syncNeighbors) {
    if (beatIndex > 0) beats[beatIndex - 1].to = { ...path.from };
    if (beatIndex + 1 < beats.length) beats[beatIndex + 1].from = { ...path.to };
  }
  validateShotExecution(next, duration);
  return next;
}
export function reviseExecutionPath(execution: any, duration: number, actorIndex: number, beatIndex: number, values: string[]): BeatPath {
  const b = reviseExecutionPathGroup(execution, duration, actorIndex, beatIndex, values).actors[actorIndex].beats[beatIndex];
  return { from: b.from, to: b.to, yaw: b.yaw };
}
export default function ExecutionPathEditor({ execution, duration, actorIndex, beatIndex, label, disabled, onChange }: {
  execution: any; duration: number; actorIndex: number; beatIndex: number; label: string; disabled: boolean; onChange: (path: BeatPath, execution?: any) => void;
}) {
  const beat = execution.actors[actorIndex].beats[beatIndex];
  const initial = () => [beat.from?.x, beat.from?.z, beat.to?.x, beat.to?.z, beat.yaw].map(n => typeof n === 'number' ? String(n) : '');
  const [values, setValues] = useState(initial), [error, setError] = useState('');
  const [syncNeighbors, setSyncNeighbors] = useState(false);
  const beats = execution.actors[actorIndex].beats;
  const malformed = !pointAllowed(beat.from) || !pointAllowed(beat.to);
  useEffect(() => { setValues(initial()); setError(''); setSyncNeighbors(false); }, [execution, actorIndex, beatIndex]);
  return <details aria-label={`${label} 走位修订`}><summary>编辑本段根走位（保留来源区间）</summary>
    <p>世界XZ米，朝向弧度；只改本段，不自动移动相邻段。写入时核验衔接和多人根轨迹间距，不代表全身避碰或动作语义通过。</p>
    {malformed && <p role="note">原走位格式异常或含未知字段，请先修正JSON；不自动丢弃字段。</p>}
    <fieldset disabled={disabled || malformed}>
      {labels.map((name, i) => <label key={name}>{name}<input type="number" step="any" aria-label={`${label} ${name}`} value={values[i]} onChange={e => { setValues(values.map((v, j) => i === j ? e.target.value : v)); setError(''); }} /></label>)}
      {beats.length > 1 && <label><input type="checkbox" aria-label={`${label} 同步相邻共享端点`} checked={syncNeighbors} onChange={e => { setSyncNeighbors(e.target.checked); setError(''); }} />明确同步相邻段共享端点（非整段平移）</label>}
      {syncNeighbors && <p role="note">同时修订：{beatIndex > 0 ? `第${beatIndex}段终点 → 本段起点；` : ''}{beatIndex + 1 < beats.length ? `第${beatIndex + 2}段起点 → 本段终点；` : ''}相邻段的其余端点、朝向、来源、时间和片段保持不变。</p>}
      <button type="button" onClick={() => { try {
        if (syncNeighbors) {
          const proposed = reviseExecutionPathGroup(execution, duration, actorIndex, beatIndex, values, true);
          const b = proposed.actors[actorIndex].beats[beatIndex];
          onChange({ from: b.from, to: b.to, yaw: b.yaw }, proposed);
        } else onChange(reviseExecutionPath(execution, duration, actorIndex, beatIndex, values)); setError(''); } catch (e) { setError(`未写入：${e instanceof Error ? e.message : String(e)}；请检查本镜相邻段衔接和多人间距`); } }}>写入本段走位（仍须暂存）</button>
      {error && <p role="alert">{error}</p>}
    </fieldset>
  </details>;
}
