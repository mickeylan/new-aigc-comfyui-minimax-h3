import { useEffect, useState } from 'react';
import type { DirectorSourceSnapshot } from './directorSource';
import { validateShotExecution } from './shotExecution';

type IntervalTarget = { execution: any; duration: number; shotId: number; source: DirectorSourceSnapshot | null; actorIndex: number; beatIndex: number };
function assertFreeInterval(target: IntervalTarget) {
  const { source, shotId, duration, execution, actorIndex, beatIndex } = target;
  const matches = source?.shots.filter(s => s.id === shotId);
  if (!matches || matches.length !== 1 || matches[0].duration !== duration) throw Error('须读取同ID和时长的原镜头，不能改写镜头时长');
  const timeline = matches[0].action_timeline;
  if (timeline !== undefined && timeline !== null && (!Array.isArray(timeline) || timeline.length !== 0)) throw Error('原镜已有动作时间轴，区间只读；请保留原区间与来源索引');
  if (!Number.isSafeInteger(actorIndex) || actorIndex < 0 || !Number.isSafeInteger(beatIndex) || beatIndex < 0) throw Error('请选择已有动作段');
  const beat = execution?.actors?.[actorIndex]?.beats?.[beatIndex];
  if (!beat) throw Error('动作段不存在');
  if (beat.sourceIndex !== undefined) throw Error('含来源索引的动作段不能自由改时');
  return beat;
}
/** Changes only a free-authored beat interval. Full validation before and after; no time-axis rewriting. */
export function reviseExecutionInterval(target: IntervalTarget, start: string, end: string) {
  assertFreeInterval(target);
  validateShotExecution(target.execution, target.duration);
  if (!start.trim() || !end.trim() || !Number.isFinite(Number(start)) || !Number.isFinite(Number(end)) || Number(start) < 0 || Number(end) > target.duration || Number(end) <= Number(start)) throw Error('起止秒须为镜内有限数值，结束必须晚于开始，空值不是0');
  const proposed = structuredClone(target.execution);
  Object.assign(proposed.actors[target.actorIndex].beats[target.beatIndex], { start: Number(start), end: Number(end) });
  validateShotExecution(proposed, target.duration);
  return proposed;
}
export default function ExecutionIntervalEditor(props: IntervalTarget & { label: string; disabled: boolean; onChange: (execution: any) => void }) {
  const beat = props.execution?.actors?.[props.actorIndex]?.beats?.[props.beatIndex];
  const [start, setStart] = useState(String(beat?.start ?? '')), [end, setEnd] = useState(String(beat?.end ?? '')), [error, setError] = useState('');
  useEffect(() => { setStart(String(beat?.start ?? '')); setEnd(String(beat?.end ?? '')); setError(''); }, [props.execution, props.source, props.shotId, props.actorIndex, props.beatIndex]);
  let unavailable = '';
  try { assertFreeInterval(props); } catch (e) { unavailable = e instanceof Error ? e.message : String(e); }
  return <details aria-label={`${props.label} 区间修订`}><summary>编辑自由动作起止秒（原时间轴区间只读）</summary>
    <p>仅修改本段镜内起止，不移动邻段、改镜长、调速或补空隙表演。前后空隙沿用既有根端点保持；与片段入点/速率不同，有限片段窗口仍须足够。写入后仍须暂存、预检和确认。</p>
    {unavailable && <p role="note">{unavailable}</p>}
    <fieldset disabled={props.disabled || !!unavailable}>
      <label>镜内开始秒<input type="number" step="any" aria-label={`${props.label} 区间开始秒`} value={start} onChange={e => { setStart(e.target.value); setError(''); }} /></label>
      <label>镜内结束秒<input type="number" step="any" aria-label={`${props.label} 区间结束秒`} value={end} onChange={e => { setEnd(e.target.value); setError(''); }} /></label>
      <button type="button" onClick={() => { try { props.onChange(reviseExecutionInterval(props, start, end)); setError(''); } catch (e) { setError(`未写入：${e instanceof Error ? e.message : String(e)}；请检查相邻段、片段窗口及多人间距`); } }}>写入本段起止秒（仍须暂存）</button>
    </fieldset>
    {error && <p role="alert">{error}</p>}
  </details>;
}
