import { useState } from 'react';
import type { ExecutionBeatGroupRelocate } from './performanceCorrection';
import type { ShotReorder } from './previsShotReorder';
import type { ScriptShotPlan } from './scriptShotPlan';

/** Plan-structure edits that act on the shot table itself: whole-shot reordering and moving a
 * contiguous beat group to another shot. Both only stage a draft; nothing is applied, played or
 * saved here, and neither rebuilds poses or renumbers authored dialogue. */
export default function PrevisStructurePanel({ plan, disabled, onReorder, onGroupRelocate }: {
  plan: ScriptShotPlan; disabled: boolean;
  onReorder?: (move: ShotReorder) => void; onGroupRelocate?: (move: ExecutionBeatGroupRelocate) => void;
}) {
  const [shotId, setShotId] = useState(''), [toOrder, setToOrder] = useState(''), [reorderReason, setReorderReason] = useState('');
  const [fromShot, setFromShot] = useState(''), [toShot, setToShot] = useState(''), [targetId, setTargetId] = useState('');
  const [fromIndex, setFromIndex] = useState(''), [toIndex, setToIndex] = useState(''), [start, setStart] = useState(''), [moveReason, setMoveReason] = useState('');
  const [error, setError] = useState('');
  if (!onReorder && !onGroupRelocate) return null;
  const shots = plan.shots;
  const order = Number(toOrder), target = shots.find(shot => shot.id === fromShot)?.execution?.actors?.find(actor => actor.targetId === targetId);
  const destination = shots.find(shot => shot.id === toShot);
  const reorderReady = shotId !== '' && Number.isSafeInteger(order) && reorderReason.trim() !== '' && !disabled;
  const moveReady = Boolean(target && destination && fromIndex !== '' && toIndex !== '' && start !== '' && moveReason.trim()) && !disabled;
  return <section aria-label="镜头结构与跨镜整组" className="space-y-1 rounded border border-zinc-700 p-2 text-xs">
    <h4>镜头顺序与跨镜整组搬运（只暂存草稿）</h4>
    {onReorder && <div className="space-y-1 border-t border-zinc-800 pt-1">
      <p>重排保留每镜时长与该镜台词，按新顺序重排全片时间；含台词镜头跨越其他含台词镜头会被拒绝，本工具不重编号。</p>
      <label>整镜<select aria-label="重排镜头" disabled={disabled} value={shotId} onChange={event => { setShotId(event.target.value); setError(''); }}>
        <option value="">选择镜头</option>{shots.map(shot => <option key={shot.id} value={shot.id}>{`${shot.order}. ${shot.id}`}</option>)}
      </select></label>
      <label>目标顺序<input type="number" min={1} max={shots.length} step={1} aria-label="重排目标顺序" disabled={disabled} value={toOrder} onChange={event => { setToOrder(event.target.value); setError(''); }} className="w-16 bg-zinc-800" /></label>
      <label>理由<input aria-label="整镜重排理由" disabled={disabled} value={reorderReason} onChange={event => { setReorderReason(event.target.value); setError(''); }} className="w-full bg-zinc-800" /></label>
      <button type="button" aria-label="暂存整镜重排" disabled={!reorderReady} onClick={() => {
        try { onReorder!({ shotId, toOrder: order, reason: reorderReason }); setError(''); } catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      }}>暂存重排（不改视口）</button>
      <p>重排后全片秒会变化：已产出的观察报告与截图随之失效，必须重新观察。</p>
    </div>}
    {onGroupRelocate && <div className="space-y-1 border-t border-zinc-800 pt-1">
      <p>整组搬运要求两镜都已有该角色轨道；源镜至少留一段；目标镜放得下整组且姿态衔接成立，工具不重建姿态、不改组内相对时序。</p>
      <label>源镜<select aria-label="整组搬运源镜" disabled={disabled} value={fromShot} onChange={event => { setFromShot(event.target.value); setTargetId(''); setError(''); }}>
        <option value="">选择源镜</option>{shots.filter(shot => shot.execution?.actors?.length).map(shot => <option key={shot.id} value={shot.id}>{`${shot.order}. ${shot.id}`}</option>)}
      </select></label>
      <label>角色<select aria-label="整组搬运角色" disabled={disabled || !fromShot} value={targetId} onChange={event => { setTargetId(event.target.value); setError(''); }}>
        <option value="">选择角色</option>{(shots.find(shot => shot.id === fromShot)?.execution?.actors ?? []).map(actor => <option key={actor.targetId} value={actor.targetId}>{actor.targetName}</option>)}
      </select></label>
      <label>目标镜<select aria-label="整组搬运目标镜" disabled={disabled} value={toShot} onChange={event => { setToShot(event.target.value); setError(''); }}>
        <option value="">选择目标镜</option>{shots.filter(shot => shot.id !== fromShot && shot.execution?.actors?.some(actor => actor.targetId === targetId)).map(shot => <option key={shot.id} value={shot.id}>{`${shot.order}. ${shot.id}`}</option>)}
      </select></label>
      <label>起段<input type="number" min={1} step={1} aria-label="整组搬运起段" disabled={disabled} value={fromIndex} onChange={event => { setFromIndex(event.target.value); setError(''); }} className="w-16 bg-zinc-800" /></label>
      <label>止段<input type="number" min={1} step={1} aria-label="整组搬运止段" disabled={disabled} value={toIndex} onChange={event => { setToIndex(event.target.value); setError(''); }} className="w-16 bg-zinc-800" /></label>
      <label>目标镜起秒<input type="number" step="any" aria-label="整组搬运起点秒" disabled={disabled} value={start} onChange={event => { setStart(event.target.value); setError(''); }} className="w-20 bg-zinc-800" /></label>
      <label>理由<input aria-label="整组搬运理由" disabled={disabled} value={moveReason} onChange={event => { setMoveReason(event.target.value); setError(''); }} className="w-full bg-zinc-800" /></label>
      <button type="button" aria-label="暂存跨镜整组搬运" disabled={!moveReady} onClick={() => {
        try { onGroupRelocate!({ fromShotId: fromShot, toShotId: toShot, targetId, fromIndex: Number(fromIndex) - 1, toIndex: Number(toIndex) - 1, start: Number(start), reason: moveReason }); setError(''); }
        catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      }}>暂存整组搬运（不改视口）</button>
      {target && destination && <p role="status">待暂存：{fromShot} 段{Number(fromIndex) || '?'}–{Number(toIndex) || '?'}（该角色共{target.beats.length}段）→ {toShot} 从{start || '?'}秒起；尚未修改计划或视口。</p>}
    </div>}
    {error && <p role="alert">{error}</p>}
  </section>;
}