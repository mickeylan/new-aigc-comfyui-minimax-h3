import { useEffect, useRef, useState } from 'react';
import type { ScriptShotMotionAnimation, ScriptShotMotionTarget, ScriptShotPlan } from './scriptShotPlan';
import { beatsInRect, MAX_BEAT_RANGES, type ExecutionBeatGroupMove, type ExecutionBeatMove, type ExecutionBeatRangeMove, type ExecutionBeatRelocate, type ExecutionClipCorrection, type ExecutionClipRetime } from './performanceCorrection';

/** Only chooses an existing actor/beat and an actually attached clip. No model call,
 * auto choreography, clip retiming, contact editing or viewport mutation. */
export default function PerformanceCorrectionPanel({ plan, targets, disabled: busy, stale = false, onDirty, onStage, onRetime, onMove, onGroup, onRanges, onRelocate }: {
  plan: ScriptShotPlan; targets: ScriptShotMotionTarget[]; disabled: boolean; stale?: boolean;
  onDirty: (dirty: boolean) => void; onStage: (correction: ExecutionClipCorrection) => void; onRetime?: (correction: ExecutionClipRetime) => void; onMove?: (correction: ExecutionBeatMove) => void;
  onGroup?: (correction: ExecutionBeatGroupMove) => void;
  onRanges?: (move: ExecutionBeatRangeMove) => void;
  onRelocate?: (move: ExecutionBeatRelocate) => void;
}) {
  const disabled = busy || stale;
  const [shotId, setShotId] = useState(''), [targetId, setTargetId] = useState(''), [beatIndex, setBeatIndex] = useState('');
  const [zoom, setZoom] = useState(1), [cursor, setCursor] = useState(0);
  const [snap, setSnap] = useState('none');
  useEffect(() => { setZoom(1); setCursor(0); }, [plan, shotId]);
  const [animation, setAnimation] = useState<ScriptShotMotionAnimation | null>(null);
  const [reason, setReason] = useState(''), [error, setError] = useState('');
  const [split, setSplit] = useState(false), [splitAt, setSplitAt] = useState('');
  const [afterAnimation, setAfterAnimation] = useState<ScriptShotMotionAnimation | null>(null);
  const [boundary, setBoundary] = useState(false), [boundaryAt, setBoundaryAt] = useState('');
  const [retime, setRetime] = useState(false), [sourceIn, setSourceIn] = useState('0'), [rate, setRate] = useState('1');
  const [move, setMove] = useState(false), [moveStart, setMoveStart] = useState('0');
  const [ranges, setRanges] = useState(false), [rangeLines, setRangeLines] = useState(''), [picked, setPicked] = useState<string[]>([]);
  const [relocate, setRelocate] = useState(false), [relocateShot, setRelocateShot] = useState(''), [relocateStart, setRelocateStart] = useState(''), [relocateFrom, setRelocateFrom] = useState({ x: '', z: '' }), [relocateTo, setRelocateTo] = useState({ x: '', z: '' });
  const [group, setGroup] = useState(false), [groupFrom, setGroupFrom] = useState('0'), [groupTo, setGroupTo] = useState('0'), [groupDelta, setGroupDelta] = useState('0');
  const drag = useRef<{ x: number; start: number } | null>(null);
  const band = useRef<{ startX: number; startY: number; rect: DOMRect; rows: { id: string; rect: DOMRect }[] } | null>(null);
  const tracksRef = useRef<HTMLDivElement | null>(null);
  const [bandView, setBandView] = useState<{ left: number; width: number; top: number; height: number } | null>(null);
  const dirty = animation !== null || reason !== '' || split || boundary || retime || move || group || ranges || relocate;
  const reset = () => { setAnimation(null); setReason(''); setError(''); setSplit(false); setSplitAt(''); setAfterAnimation(null); setBoundary(false); setBoundaryAt(''); setRetime(false); setSourceIn('0'); setRate('1'); setMove(false); setMoveStart('0'); setGroup(false); setGroupFrom('0'); setGroupTo('0'); setGroupDelta('0'); setPicked([]); setRelocate(false); setRelocateShot(''); setRelocateStart(''); setRelocateFrom({ x: '', z: '' }); setRelocateTo({ x: '', z: '' }); onDirty(false); };
  useEffect(() => { setShotId(''); setTargetId(''); setBeatIndex(''); reset(); }, [plan]);
  const shots = plan.shots.filter(s => s.execution?.actors?.length);
  const shot = shots.find(s => s.id === shotId), actors = shot?.execution?.actors ?? [];
  const duration = shot ? shot.end - shot.start : 0;
  const validDuration = Number.isFinite(duration) && duration > 0;
  const actor = actors.find(a => a.targetId === targetId), beat = beatIndex === '' ? undefined : actor?.beats[Number(beatIndex)];
  const nextBeat = actor?.beats[Number(beatIndex) + 1];
  const boundaryUsable = !!beat && !!nextBeat && beat.end === nextBeat.start && beat.from.x === beat.to.x && beat.from.z === beat.to.z && nextBeat.from.x === nextBeat.to.x && nextBeat.from.z === nextBeat.to.z && beat.to.x === nextBeat.from.x && beat.to.z === nextBeat.from.z && beat.yaw === nextBeat.yaw;
  const boundaryValid = boundaryUsable && boundaryAt.trim() !== '' && Number.isFinite(Number(boundaryAt)) && Number(boundaryAt) - beat!.start > 1e-6 && nextBeat!.end - Number(boundaryAt) > 1e-6 && Math.abs(Number(boundaryAt) - beat!.end) > 1e-6;
  const target = targets.find(t => t.id === targetId);
  const clips = target?.animations ?? [];
  const usable = !!target && target.visible !== false && !target.locked;
  const retimeValid = !!beat && reason.trim() !== '' && sourceIn.trim() !== '' && rate.trim() !== '' && Number.isFinite(Number(sourceIn)) && Number.isFinite(Number(rate)) && Number(sourceIn) >= 0 && Number(sourceIn) < beat.animation.duration && Number(rate) >= .25 && Number(rate) <= 4 && Number(sourceIn) + (beat.end - beat.start) * Number(rate) <= beat.animation.duration + 1e-6;
  const beatSpan = beat ? beat.end - beat.start : 0;
  const snapSecond = (value: number) => {
    let next = value;
    if (snap === 'tenth') next = Math.round(next * 10) / 10;
    if (snap === 'beat') { const edges = [0, duration, ...actors.flatMap(a => a.beats.flatMap(b => [b.start, b.end]))].filter(edge => edge >= 0 && edge <= duration); next = edges.reduce((best, edge) => Math.abs(edge - value) < Math.abs(best - value) ? edge : best, edges[0] ?? 0); }
    return Math.max(0, Math.min(duration - beatSpan, Math.round(next * 1000) / 1000));
  };
  const moveStartNumber = Number(moveStart);
  const moveValid = move && !!beat && reason.trim() !== '' && moveStart.trim() !== '' && Number.isFinite(moveStartNumber) && Math.abs(moveStartNumber - beat.start) > 1e-6
    && moveStartNumber >= 0 && moveStartNumber + beatSpan <= duration + 1e-6 && !!onMove
    && (!actor?.beats[Number(beatIndex) - 1] || moveStartNumber >= actor!.beats[Number(beatIndex) - 1].end - 1e-6)
    && (!actor?.beats[Number(beatIndex) + 1] || moveStartNumber + beatSpan <= actor!.beats[Number(beatIndex) + 1].start + 1e-6);
  const stageMove = () => {
    if (disabled || !usable || !beat || !moveValid || !onMove) return;
    try { onMove({ shotId, targetId, beatIndex: Number(beatIndex), start: moveStartNumber, reason }); setError(''); }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  const groupFromIndex = Number(groupFrom), groupToIndex = Number(groupTo), groupDeltaNumber = Number(groupDelta);
  const groupRun = !!actor && Number.isSafeInteger(groupFromIndex) && Number.isSafeInteger(groupToIndex) && groupFromIndex >= 0 && groupToIndex >= groupFromIndex ? actor.beats.slice(groupFromIndex, groupToIndex + 1) : [];
  const groupValid = group && !!actor && groupRun.length > 0 && groupDelta.trim() !== '' && Number.isFinite(groupDeltaNumber) && Math.abs(groupDeltaNumber) > 1e-6
    && reason.trim() !== '' && !!onGroup
    && groupRun[0].start + groupDeltaNumber >= -1e-6 && groupRun[groupRun.length - 1].end + groupDeltaNumber <= duration + 1e-6
    && (!actor.beats[groupFromIndex - 1] || groupRun[0].start + groupDeltaNumber >= actor.beats[groupFromIndex - 1].end - 1e-6)
    && (!actor.beats[groupToIndex + 1] || groupRun[groupRun.length - 1].end + groupDeltaNumber <= actor.beats[groupToIndex + 1].start + 1e-6);
  const parsedRanges = rangeLines.split('\n').map(line => line.trim()).filter(Boolean).map(line => {
    const [who, from, to, delta] = line.split(/[\s,，]+/);
    const found = shot?.execution?.actors?.find(item => item.targetId === who || item.targetName === who);
    const fromIndex = Number(from) - 1, toIndex = Number(to) - 1, value = Number(delta);
    if (!found || !Number.isSafeInteger(fromIndex) || !Number.isSafeInteger(toIndex) || fromIndex < 0 || toIndex < fromIndex || toIndex >= found.beats.length || !Number.isFinite(value)) return null;
    return { targetId: found.targetId, fromIndex, toIndex, delta: value };
  });
  const rangesValid = ranges && !!onRanges && !!shot && parsedRanges.length > 0 && parsedRanges.length <= MAX_BEAT_RANGES
    && parsedRanges.every(range => range !== null) && parsedRanges.some(range => range!.delta !== 0) && reason.trim() !== '';
  const relocateTarget = plan.shots.find(item => item.id === relocateShot);
  const relocateSpan = beat ? beat.end - beat.start : 0;
  const relocateStartNumber = Number(relocateStart);
  const relocateValid = relocate && !!onRelocate && !!actor && !!beat && !!relocateTarget && relocateShot !== shotId
    && relocateStart.trim() !== '' && Number.isFinite(relocateStartNumber) && relocateStartNumber >= 0
    && relocateStartNumber + relocateSpan <= relocateTarget.end - relocateTarget.start + 1e-6
    && [relocateFrom, relocateTo].every(point => point.x.trim() !== '' && point.z.trim() !== '' && Number.isFinite(Number(point.x)) && Number.isFinite(Number(point.z)))
    && reason.trim() !== '';
  const startRelocate = () => {
    if (disabled || !usable || !beat) return;
    setRelocate(true); setRelocateShot(plan.shots.find(item => item.id !== shotId)?.id ?? '');
    setRelocateStart(String(beat.start));
    setRelocateFrom({ x: String(beat.from.x), z: String(beat.from.z) }); setRelocateTo({ x: String(beat.to.x), z: String(beat.to.z) });
    setError('');
  };
  const stageRelocate = () => {
    if (disabled || !usable || !relocateValid || !onRelocate) return;
    try {
      onRelocate({ fromShotId: shotId, toShotId: relocateShot, targetId, beatIndex: Number(beatIndex), start: relocateStartNumber, reason,
        from: { x: Number(relocateFrom.x), z: Number(relocateFrom.z) }, to: { x: Number(relocateTo.x), z: Number(relocateTo.z) } });
      setError('');
    } catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  const fillRangesFromPicked = () => {
    if (!shot) return;
    const byActor = new Map<string, number[]>();
    for (const key of picked) {
      const [actorId, index] = key.split(':'), list = byActor.get(actorId) ?? [];
      list.push(Number(index)); byActor.set(actorId, list);
    }
    const lines: string[] = [];
    for (const [actorId, indexes] of byActor) {
      const name = shot.execution?.actors?.find(item => item.targetId === actorId)?.targetName ?? actorId;
      const sorted = [...indexes].sort((a, b) => a - b);
      let from = sorted[0], to = sorted[0];
      for (const index of [...sorted.slice(1), Number.NaN]) {
        if (index === to + 1) { to = index; continue; }
        lines.push(`${name} ${from + 1} ${to + 1} 0`); from = index; to = index;
      }
    }
    setRanges(true); setRangeLines(lines.join('\n')); setError('');
  };
  const stageRanges = () => {
    if (disabled || !usable || !rangesValid || !onRanges) return;
    try { onRanges({ shotId, ranges: parsedRanges.map(range => range!), reason }); setError(''); }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  const stageGroup = () => {
    if (disabled || !usable || !groupValid || !onGroup) return;
    try { onGroup({ shotId, targetId, fromIndex: groupFromIndex, toIndex: groupToIndex, delta: groupDeltaNumber, reason }); setError(''); }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  const stageRetime = () => {
    if (disabled || !usable || !beat || !retime || !retimeValid || !onRetime) return;
    try { onRetime({ shotId, targetId, beatIndex: Number(beatIndex), timing: { sourceIn: Number(sourceIn), rate: Number(rate) }, reason }); setError(''); }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  const stage = () => {
    if (disabled || !usable || !beat || !reason.trim() || (boundary ? !boundaryValid : !animation || (split && (!afterAnimation || !splitAt.trim())))) return;
    try { onStage({ shotId, targetId, beatIndex: Number(beatIndex), animation: boundary ? beat.animation : animation!, reason,
      ...(boundary ? { boundary: { at: Number(boundaryAt) } } : split ? { split: { at: Number(splitAt), afterAnimation: afterAnimation! } } : {}) }); setError(''); }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
  };
  return <section aria-label="逐段骨骼动作纠正" className="space-y-1 rounded border border-zinc-700 p-2 [&_label]:block">
    <h4>逐段骨骼动作纠正（人工）</h4>
    <p>替换已有角色、已有动作段的骨骼片段，也可人工拆成两段；保留原总区间、来源索引、线性位置轨迹、朝向、机位与接触约束。不按名称猜剧情；通用片段不是抓紧、扑胸或剧情已完成的证据。</p>
    <p>接触目前仅整镜腕表面贴合，不支持接近/释放或闭合握指；更换动作后仍须通过蒙皮、角色间距及环境预检。动作短于区间时停在末帧，不自动拉伸或循环。</p>
    {!shots.length ? <p>没有可纠正的逐段骨骼执行；不会把静止机位或旧走位伪装成表演。</p> : <>
      <label>镜头<select aria-label="纠正镜头" className="w-full bg-zinc-800" value={shotId} disabled={disabled || dirty} onChange={e => { setShotId(e.target.value); setTargetId(''); setBeatIndex(''); setError(''); }}><option value="">请选择镜头</option>{shots.map(s => <option key={s.id} value={s.id}>第{s.order}镜 · {s.id}</option>)}</select></label>
      <label>角色<select aria-label="纠正角色" className="w-full bg-zinc-800" value={targetId} disabled={disabled || dirty || !shot} onChange={e => { setTargetId(e.target.value); setBeatIndex(''); setError(''); }}><option value="">请选择已有执行角色</option>{actors.map(a => <option key={a.targetId} value={a.targetId}>{a.targetName} · {a.targetId}</option>)}</select></label>
      <label>动作段（镜内秒）<select aria-label="纠正动作段" className="w-full bg-zinc-800" value={beatIndex} disabled={disabled || dirty || !actor} onChange={e => { setBeatIndex(e.target.value); setError(''); }}><option value="">请选择动作段</option>{actor?.beats.map((b, i) => <option key={i} value={String(i)}>段{i + 1} · {b.start}–{b.end}秒 · {b.animation.name}{b.sourceIndex === undefined ? ' · 无原时间轴索引' : ` · 原段${b.sourceIndex + 1}`}</option>)}</select></label>
      {shot && validDuration && <section aria-label="镜内动作时间轴" className="space-y-2 overflow-x-auto rounded border border-zinc-600 p-2">
        <p>镜内 0–{shot.end - shot.start} 秒（全片 {shot.start}–{shot.end} 秒）。点选片段后在下方替换或拆分；条块不改变时长、不播放。</p>
        <label>时间轴缩放<select aria-label="时间轴缩放" className="w-full bg-zinc-800" disabled={disabled || dirty} value={zoom} onChange={e => setZoom(Number(e.target.value))}>{[1, 2, 4, 8].map(n => <option key={n} value={n}>{n}倍</option>)}</select></label>
        <label>游标吸附<select aria-label="时间游标吸附" className="w-full bg-zinc-800" disabled={disabled || dirty} value={snap} onChange={e => setSnap(e.target.value)}><option value="none">无</option><option value="tenth">0.1秒</option><option value="beat">动作边界</option></select></label>
        <label>审阅时间游标（不播放）<input type="range" aria-label="审阅时间游标" min={0} max={duration} step="0.001" disabled={disabled || dirty} value={cursor} onChange={e => {
          let value = Number(e.target.value);
          if (snap === 'tenth') value = Math.round(value * 10) / 10;
          if (snap === 'beat') { const edges = [0, duration, ...actors.flatMap(a => a.beats.flatMap(b => [b.start, b.end]))]; value = edges.reduce((best, edge) => Math.abs(edge - value) < Math.abs(best - value) ? edge : best, edges[0]); }
          setCursor(Math.max(0, Math.min(duration, value)));
        }} /></label>
        <p role="status">审阅游标：镜内{cursor.toFixed(3)}秒 · 全片{(shot.start + cursor).toFixed(3)}秒；只读标尺，不改变视口。</p>
        <p aria-label="游标活动动作">{actors.map(row => `${row.targetName}：${row.beats.filter(b => cursor >= b.start && cursor < b.end).map(b => b.animation.name).join('、') || '无活动段'}`).join('；')}</p>
        <div className="overflow-x-auto"><div ref={tracksRef} style={{ width: `${zoom * 100}%` }}
          onPointerDown={onRanges && !move && !disabled ? event => {
            const element = event.target as HTMLElement;
            if (element.closest('button')) return;
            const track = element.closest('[data-track-row]');
            const box = tracksRef.current?.getBoundingClientRect();
            if (!track || !box || !box.width) return;
            const rows = [...(tracksRef.current?.querySelectorAll('[data-track-row]') ?? [])].map(row => ({ id: row.getAttribute('data-track-row')!,
              rect: row.getBoundingClientRect() }));
            (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
            band.current = { startX: event.clientX, startY: event.clientY, rect: box, rows };
            setBandView({ left: 0, width: 0, top: 0, height: 0 });
            setError('');
          } : undefined}
          onPointerMove={band.current ? event => {
            const { startX, startY, rect } = band.current!;
            setBandView({ left: Math.max(0, Math.min(startX, event.clientX) - rect.left), width: Math.min(rect.width, Math.abs(event.clientX - startX)),
              top: Math.max(0, Math.min(startY, event.clientY) - rect.top), height: Math.max(0, Math.abs(event.clientY - startY)) });
          } : undefined}
          onPointerUp={event => {
            const current = band.current;
            if (!current) return;
            band.current = null; setBandView(null);
            const { startX, startY, rect, rows } = current;
            if (!rows.length || !rect.width) return;
            const top = Math.min(startY, event.clientY);
            // A zero-height drag still selects the track under the pointer, so give the band 1px.
            const bottom = Math.max(top + 1, Math.max(startY, event.clientY));
            const hit = rows.map((row, index) => ({ index, row })).filter(({ row }) => row.rect.bottom > top && row.rect.top < bottom).map(({ index }) => index);
            if (!hit.length) return;
            const seconds = (x: number) => Math.max(0, Math.min(duration, (x - rect.left) / rect.width * duration));
            const from = seconds(Math.min(startX, event.clientX)), to = seconds(Math.max(startX, event.clientX));
            if (to - from <= 1e-6) return;
            const keys = beatsInRect(shot, { startSec: from, endSec: to, trackFrom: hit[0], trackTo: hit[hit.length - 1] })
              .map(selection => `${selection.targetId}:${selection.beatIndex}`);
            const covered = hit.map(index => `${rows[index].id}:`);
            setPicked(currentPicked => [...currentPicked.filter(key => !covered.some(prefix => key.startsWith(prefix))), ...keys]);
            setError('');
          }}>
        {actors.map(row => {
          const live = targets.find(t => t.id === row.targetId);
          const unavailable = !live || live.visible === false || live.locked;
          return <div key={row.targetId} aria-label={`动作轨道 ${row.targetName}`}>
            <p>{row.targetName}{unavailable ? ' · 不可编辑' : ''}</p>
            <div data-track-row={row.targetId} className="relative h-12 min-w-80 bg-zinc-900">
              <span aria-hidden="true" className="pointer-events-none absolute top-0 z-10 h-12 border-l-2 border-amber-300" style={{ left: `${cursor / duration * 100}%` }} />
              {row.beats.map((item, index) => <button key={index} type="button"
                aria-label={`选择 ${row.targetName} 段${index + 1} ${item.start}–${item.end}秒`}
                aria-pressed={targetId === row.targetId && beatIndex === String(index)}
                disabled={disabled || (dirty && !ranges && !(move && targetId === row.targetId && beatIndex === String(index))) || unavailable}
                title={`${item.start}–${item.end}秒 · ${item.animation.name}${item.sourceIndex === undefined ? ' · 无原时间轴索引' : ` · 原段${item.sourceIndex + 1}`}`}
                onPointerDown={move && targetId === row.targetId && beatIndex === String(index) && !disabled && !unavailable ? e => {
                  (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
                  drag.current = { x: e.clientX, start: Number(moveStart) };
                } : undefined}
                onPointerMove={move && targetId === row.targetId && beatIndex === String(index) && drag.current ? e => {
                  const width = (e.currentTarget.parentElement?.getBoundingClientRect().width ?? 0) || 1;
                  setMoveStart(String(snapSecond(drag.current!.start + (e.clientX - drag.current!.x) / width * duration)));
                } : undefined}
                onPointerUp={() => { drag.current = null; }}
                style={{ left: `${(move && targetId === row.targetId && beatIndex === String(index) && Number.isFinite(Number(moveStart)) ? Math.max(0, Math.min(duration - (item.end - item.start), Number(moveStart))) : item.start) / duration * 100}%`, width: `${(item.end - item.start) / duration * 100}%` }}
                className={`absolute top-0 h-12 overflow-hidden border px-1 text-left text-xs disabled:opacity-40 ${targetId === row.targetId && beatIndex === String(index) ? 'border-amber-300 bg-amber-900' : 'border-zinc-500 bg-zinc-700'}`}
                onClick={event => {
                  if (disabled || unavailable) return;
                  if (onRanges && event.shiftKey || onRanges && (event.ctrlKey || event.metaKey)) {
                    const key = `${row.targetId}:${index}`;
                    setPicked(current => current.includes(key) ? current.filter(item => item !== key) : [...current, key]);
                    setError(''); return;
                  }
                  if (dirty) return;
                  setTargetId(row.targetId); setBeatIndex(String(index)); setError('');
                }}>
                {item.start}–{item.end}s · {item.animation.name}
              </button>)}
            </div>
          </div>;
        })}
        </div></div>
        {bandView && <span aria-label="框选范围" aria-hidden="true" className="pointer-events-none absolute z-20 border border-cyan-300 bg-cyan-500/20" style={{ left: `${bandView.left}px`, top: `${bandView.top}px`, width: `${bandView.width}px`, height: `${bandView.height}px` }} />}
      </section>}
      {beat && <p>当前动作：{beat.animation.name} · {beat.animation.duration}秒；区间{beat.start}–{beat.end}秒（当前计划）。可单独暂存相接静止段分界修改，人工选择不构成原文事实。</p>}
      {actor && !usable && <p role="alert">执行角色缺失、隐藏或锁定，请先恢复可用状态。</p>}
      <label><input type="checkbox" aria-label="调整静止动作分界" checked={boundary} disabled={disabled || !usable || !boundaryUsable || split || animation !== null || move || retime} onChange={e => { setBoundary(e.target.checked); setBoundaryAt(beat ? String(beat.end) : ''); setError(''); onDirty(e.target.checked || reason !== '' || split || animation !== null); }} />调整所选段与下一段的静止动作分界（保留片段）</label>
      {boundary && beat && nextBeat && <div className="space-y-1">
        <p>原分界{beat.end}秒；仅同位置同朝向静止相邻段。两段并集{beat.start}–{nextBeat.end}秒不变，片段各自从零播放，不拉伸、不循环、不改对白；切换可能跳姿，需重新审阅。</p>
        <label>新分界镜内秒<input type="number" step="any" aria-label="静止动作新分界秒" className="w-full bg-zinc-800" value={boundaryAt} disabled={disabled || !usable || !boundaryUsable} onChange={e => { setBoundaryAt(e.target.value); setError(''); }} /></label>
        <input type="range" aria-label="拖动静止动作分界" min={beat.start} max={nextBeat.end} step="0.001" value={boundaryAt === '' || !Number.isFinite(Number(boundaryAt)) ? beat.end : Number(boundaryAt)} disabled={disabled || !usable || !boundaryUsable} onChange={e => { setBoundaryAt(e.target.value); setError(''); }} />
        <p role="status">待暂存：段{Number(beatIndex) + 1} {beat.start}–{boundaryAt}秒；段{Number(beatIndex) + 2} {boundaryAt}–{nextBeat.end}秒。尚未修改计划或视口。</p>
        {!boundaryValid && <p>分界须改变且严格在两段并集内部，两侧须超过0.000001秒。</p>}
      </div>}
      <label><input type="checkbox" aria-label="拆分动作段" checked={split} disabled={disabled || !beat || !usable || boundary || move || retime} onChange={e => {
        setSplit(e.target.checked); setSplitAt(''); setAfterAnimation(null); setError(''); onDirty(e.target.checked || animation !== null || reason !== '');
      }} />将所选动作段拆成两段</label>
      <label><input type="checkbox" aria-label="调整片段源区间与速率" checked={retime} disabled={disabled || !beat || !usable || boundary || split || animation !== null || move} onChange={e => {
        setRetime(e.target.checked); setSourceIn(String(beat?.timing?.sourceIn ?? 0)); setRate(String(beat?.timing?.rate ?? 1)); setError(''); onDirty(e.target.checked || reason !== '' || animation !== null || split || boundary);
      }} />调整所选段的片段入点与播放速率（不改位置轨迹）</label>
      {onMove && <label><input type="checkbox" aria-label="移动所选动作段" checked={move} disabled={disabled || !beat || !usable || boundary || split || retime || animation !== null} onChange={e => {
        setMove(e.target.checked); setMoveStart(beat ? String(beat.start) : '0'); setError(''); onDirty(e.target.checked);
      }} />移动所选动作段（拖动条块，时长与片段不变）</label>}
      {move && beat && <div className="space-y-1">
        <p>只改该段在镜内的起止时间；时长{beatSpan}秒、片段、根轨迹端点、机位与接触约束不变。不得越过相邻段；拖动或移动可能改变接触与观感，必须重新审阅。</p>
        <input type="range" aria-label="拖动移动动作段" min={0} max={Math.max(0, duration - beatSpan)} step="0.001" value={Number.isFinite(moveStartNumber) ? Math.max(0, Math.min(duration - beatSpan, moveStartNumber)) : beat.start} disabled={disabled || !usable} onChange={e => { setMoveStart(e.target.value); setError(''); }} />
        <label>移动起点镜内秒<input type="number" step="any" aria-label="移动起点秒" className="w-full bg-zinc-800" value={moveStart} disabled={disabled || !usable} onChange={e => { setMoveStart(e.target.value); setError(''); }} /></label>
        <p role="status">待暂存：段{Number(beatIndex) + 1} {moveStart || '?'}–{Number.isFinite(moveStartNumber) ? (moveStartNumber + beatSpan).toFixed(3) : '?'}秒（原{beat.start}–{beat.end}秒）；尚未修改计划或视口。</p>
        {!moveValid && <p>移动须填写理由、改变起点、完整落在镜内且不越过前后段。</p>}
        <button type="button" disabled={disabled || !moveValid} onClick={stageMove}>暂存动作段移动</button>
      </div>}
      {onGroup && <label><input type="checkbox" aria-label="整组平移连续段" checked={group} disabled={disabled || !actor || !usable || boundary || split || retime || move || animation !== null} onChange={e => {
        setGroup(e.target.checked); setGroupFrom('0'); setGroupTo('0'); setGroupDelta('0'); setError(''); onDirty(e.target.checked);
      }} />整组平移同一角色的连续段（相对时序不变）</label>}
      {group && actor && <div className="space-y-1">
        <p>把所选范围内的连续段整体平移同一秒数；各段时长、片段、源区间、根轨迹端点、机位与接触定义不变。整组不得越出镜头，也不得与范围外的相邻段重叠。平移会改变接触与观感，必须重新审阅。</p>
        <label>起段<select aria-label="整组起段" className="w-full bg-zinc-800" value={groupFrom} disabled={disabled || !usable} onChange={e => { setGroupFrom(e.target.value); setError(''); }}>{actor.beats.map((b, i) => <option key={i} value={String(i)}>段{i + 1} · {b.start}–{b.end}秒</option>)}</select></label>
        <label>止段<select aria-label="整组止段" className="w-full bg-zinc-800" value={groupTo} disabled={disabled || !usable} onChange={e => { setGroupTo(e.target.value); setError(''); }}>{actor.beats.map((b, i) => <option key={i} value={String(i)}>段{i + 1} · {b.start}–{b.end}秒</option>)}</select></label>
        <label>整组平移量（秒，可负）<input type="number" step="any" aria-label="整组平移量秒" className="w-full bg-zinc-800" value={groupDelta} disabled={disabled || !usable} onChange={e => { setGroupDelta(e.target.value); setError(''); }} /></label>
        <p role="status">{groupRun.length ? `待暂存：段${groupFromIndex + 1}–段${groupToIndex + 1}（${groupRun.length}段）整体平移${groupDelta || '0'}秒；尚未修改计划或视口。` : '请选择起段不晚于止段的范围。'}</p>
        {!groupValid && <p>整组平移须填写理由、平移量非零，且整组完整落在镜内、不与范围外相邻段重叠。</p>}
        <button type="button" disabled={disabled || !groupValid} onClick={stageGroup}>暂存整组平移</button>
      </div>}
      {onRanges && <label><input type="checkbox" aria-label="多条整组平移" checked={ranges} disabled={disabled || !usable || boundary || split || retime || move || group || animation !== null} onChange={e => {
        setRanges(e.target.checked); setError(''); onDirty(e.target.checked || reason !== '' || animation !== null);
      }} />多条整组平移（可跨角色、可不相邻）</label>}
      {onRelocate && <div className="space-y-1">
        <button type="button" aria-label="跨镜移动所选段" disabled={disabled || !usable || !beat} onClick={() => { if (relocate) { setRelocate(false); return; } startRelocate(); }}>{relocate ? '取消跨镜移动' : '跨镜移动所选段（需显式姿态衔接，不重建姿态）'}</button>
        {relocate && beat && <div className="space-y-1">
          <p>跨镜移动只搬运整段，不重算根轨迹、不重建姿态：目标镜同角色的相邻段必须与给出的起点/终点完全相等，否则拒绝并指出是哪一侧不衔接；源镜若因此在删段后断裂也会拒绝。不越界、不与目标镜已有段重叠。</p>
          <label>目标镜头<select aria-label="跨镜目标镜头" className="w-full bg-zinc-800" value={relocateShot} disabled={disabled || !usable} onChange={e => { setRelocateShot(e.target.value); setError(''); }}>{plan.shots.filter(item => item.id !== shotId).map(item => <option key={item.id} value={item.id}>第{item.order}镜 · {item.id} · {item.start}–{item.end}秒</option>)}</select></label>
          <label>目标镜内新起点（秒）<input type="number" step="any" aria-label="跨镜新起点秒" className="w-full bg-zinc-800" value={relocateStart} disabled={disabled || !usable} onChange={e => { setRelocateStart(e.target.value); setError(''); }} /></label>
          <label>起点 X<input type="number" step="any" aria-label="跨镜起点X" className="w-full bg-zinc-800" value={relocateFrom.x} disabled={disabled || !usable} onChange={e => { setRelocateFrom({ ...relocateFrom, x: e.target.value }); setError(''); }} /></label>
          <label>起点 Z<input type="number" step="any" aria-label="跨镜起点Z" className="w-full bg-zinc-800" value={relocateFrom.z} disabled={disabled || !usable} onChange={e => { setRelocateFrom({ ...relocateFrom, z: e.target.value }); setError(''); }} /></label>
          <label>终点 X<input type="number" step="any" aria-label="跨镜终点X" className="w-full bg-zinc-800" value={relocateTo.x} disabled={disabled || !usable} onChange={e => { setRelocateTo({ ...relocateTo, x: e.target.value }); setError(''); }} /></label>
          <label>终点 Z<input type="number" step="any" aria-label="跨镜终点Z" className="w-full bg-zinc-800" value={relocateTo.z} disabled={disabled || !usable} onChange={e => { setRelocateTo({ ...relocateTo, z: e.target.value }); setError(''); }} /></label>
          <p role="status">{relocateTarget ? `待暂存：段${Number(beatIndex) + 1}（${relocateSpan}秒）移到第${relocateTarget.order}镜 ${relocateStartNumber}秒起，起点(${relocateFrom.x}, ${relocateFrom.z})→终点(${relocateTo.x}, ${relocateTo.z})；尚未修改计划。` : '请选择目标镜头。'}</p>
          {!relocateValid && <p>跨镜移动须填写理由、合法的目标镜头与新起点（不越界），并给出起点/终点坐标。</p>}
          <button type="button" disabled={disabled || !relocateValid} onClick={stageRelocate}>暂存跨镜移动</button>
        </div>}
      </div>}
      {onRanges && <div className="space-y-1">
        <p role="status">{picked.length ? `已选 ${picked.length} 段（Shift/Ctrl+点时间轴上的段可增删；相邻段合并为一条范围）。` : '可在时间轴上 Shift 或 Ctrl 点段多选，再把选中段填成范围清单。'}</p>
        <button type="button" disabled={disabled || !usable || !picked.length} onClick={fillRangesFromPicked}>用已选段填入范围清单</button>
        <button type="button" disabled={disabled || !picked.length} onClick={() => setPicked([])}>清空多选</button>
      </div>}
      {ranges && <div className="space-y-1">
        <p>每行一条范围：角色名 起段 止段 平移秒（段号从1起，可写负秒）。每条范围先各自校验，任一条越界或冲突则整批不写入；各段时长、片段、源区间、根轨迹端点、机位与接触定义不变，仍需重新审阅接触与观感。</p>
        <label>范围清单<textarea aria-label="多条范围清单" className="w-full bg-zinc-800" rows={3} value={rangeLines} placeholder={`${shot?.execution?.actors?.[0]?.targetName ?? '角色'} 1 2 0.5`} disabled={disabled || !usable} onChange={e => { setRangeLines(e.target.value); setError(''); }} /></label>
        <p role="status">{parsedRanges.length ? `待暂存：${parsedRanges.length}条范围${parsedRanges.some(range => !range) ? '（含无法解析的行）' : ''}；${parsedRanges.filter(Boolean).map(range => `段${range!.fromIndex + 1}–段${range!.toIndex + 1}${range!.delta >= 0 ? '+' : ''}${range!.delta}秒`).join(' / ')}；尚未修改计划或视口。` : '请按“角色名 起段 止段 平移秒”每行填写一条范围。'}</p>
        {!rangesValid && <p>多条平移须填写理由，且每条范围角色/段号有效、至少一条平移量非零，最多{MAX_BEAT_RANGES}条。</p>}
        <button type="button" disabled={disabled || !rangesValid} onClick={stageRanges}>暂存多条整组平移</button>
      </div>}
      {retime && beat && <div className="space-y-1">
        <p>片段{beat.animation.name}共{beat.animation.duration}秒；本段区间{beat.start}–{beat.end}秒（{beat.end - beat.start}秒）。入点{sourceIn || '0'}秒起、按{rate || '1'}倍播放，采样停在片段末帧但不循环；人物位置仍按区间进度线性移动，不会因此走得更快。带该设置的片段暂不支持替换、拆分或移动分界。</p>
        <label>片段入点（秒）<input type="number" step="any" min={0} aria-label="片段入点秒" className="w-full bg-zinc-800" value={sourceIn} disabled={disabled || !usable} onChange={e => { setSourceIn(e.target.value); setError(''); }} /></label>
        <label>播放速率（0.25–4）<input type="number" step="any" min={.25} max={4} aria-label="片段播放速率" className="w-full bg-zinc-800" value={rate} disabled={disabled || !usable} onChange={e => { setRate(e.target.value); setError(''); }} /></label>
        {!retimeValid && <p>入点须≥0且小于片段时长，速率0.25–4，且入点+区间×速率不超过片段时长。</p>}
        <p role="status">待暂存：段{Number(beatIndex) + 1} 入点{sourceIn || '0'}秒 · {rate || '1'}倍；尚未修改计划或视口。</p>
        <button type="button" disabled={disabled || !retimeValid} onClick={stageRetime}>暂存源区间与速率</button>
      </div>}
      {split && <>
        <label>分界（镜内秒）<input type="number" step="any" aria-label="拆分分界秒" className="w-full bg-zinc-800" value={splitAt} disabled={disabled || !beat} onChange={e => { setSplitAt(e.target.value); setError(''); }} /></label>
        <p>请显式选择前后两段片段，均各自从零秒播放；不自动续接原片段、拉伸、循环或混合，分界可能跳姿，必须审阅。线性根轨迹在分界插值，整镜接触不会释放。</p>
      </>}
      <label>{split ? '前段实际挂载片段' : '实际挂载片段'}<select aria-label="纠正骨骼片段" className="w-full bg-zinc-800" value={animation ? String(animation.index) : ''} disabled={disabled || !beat || !usable || boundary || move || retime} onChange={e => {
        const clip = e.target.value === '' ? undefined : clips.find(c => c.index === Number(e.target.value));
        setAnimation(clip ? { index: clip.index, name: clip.name, duration: clip.duration } : null); setError(''); onDirty(!!clip || reason !== '' || split);
      }}><option value="">请选择替换片段</option>{clips.map(c => <option key={`${c.index}:${c.name}:${c.duration}`} value={String(c.index)}>{c.index} · {c.name} · {c.duration.toFixed(2)}秒</option>)}</select></label>
      {split && <label>后段实际挂载片段<select aria-label="后段骨骼片段" className="w-full bg-zinc-800" value={afterAnimation ? String(afterAnimation.index) : ''} disabled={disabled || !beat || !usable} onChange={e => {
        const clip = e.target.value === '' ? undefined : clips.find(c => c.index === Number(e.target.value));
        setAfterAnimation(clip ? { index: clip.index, name: clip.name, duration: clip.duration } : null); setError('');
      }}><option value="">请选择后段片段</option>{clips.map(c => <option key={`${c.index}:${c.name}:${c.duration}`} value={String(c.index)}>{c.index} · {c.name} · {c.duration.toFixed(2)}秒</option>)}</select></label>}
      <label>人工纠正理由<textarea aria-label="人工动作纠正理由" className="w-full bg-zinc-800" rows={2} maxLength={1000} value={reason} disabled={disabled || !beat} onChange={e => { setReason(e.target.value); setError(''); onDirty(animation !== null || e.target.value !== '' || split || boundary); }} /></label>
      {dirty && <p role="status">存在未暂存动作修改；先暂存或放弃，再重新确认镜头表。不会自动应用、播放、保存或导出。</p>}
      <button type="button" disabled={disabled || !beat || !usable || retime || !reason.trim() || (boundary ? !boundaryValid : !animation || (split && (!afterAnimation || !splitAt.trim())))} onClick={stage}>暂存动作纠正</button>
      <button type="button" disabled={busy || !dirty} onClick={reset}>放弃本次动作修改</button>
    </>}
    {error && <p role="alert">{error}</p>}
  </section>;
}
