import { useEffect, useState } from 'react';
import type { DirectorSourceSnapshot } from './directorSource';
import { validateScriptShotCamera } from './scriptShotPlan';
import { validateShotExecution } from './shotExecution';

const fields = ['位置X', '位置Y', '位置Z', '目标X', '目标Y', '目标Z', '视角度'] as const;
const record = (v: any): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);
function strict(v: any, keys: string[]) { if (!record(v) || Object.keys(v).some(k => !keys.includes(k))) throw Error('机位或执行声明含异常/未知字段，请先在JSON中修正'); }
function parse(value: string) {
  if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
  const p = JSON.parse(value);
  if (!record(p) || !Array.isArray(p.shots) || p.shots.length > 64) throw Error('请先修正草稿shots格式');
  return p;
}
function camera(v: any) {
  strict(v, ['position', 'target', 'fov']);
  const c = validateScriptShotCamera(v);
  if (Math.hypot(...c.position.map((n, i) => n - c.target[i])) < .001) throw Error('机位与焦点过近');
  if ([...c.position, ...c.target].some(n => Math.abs(n) > 1000)) throw Error('机位坐标须在-1000至1000米');
  return c;
}
function selected(p: any, source: DirectorSourceSnapshot, shotId: string) {
  if (!shotId.trim() || !Number.isSafeInteger(Number(shotId))) throw Error('请选择原镜头');
  const matches = p.shots.filter((s: any) => record(s) && s.shot_id === Number(shotId));
  const original = source.shots.find(s => s.id === Number(shotId));
  if (matches.length !== 1 || !original || matches[0].duration !== original.duration) throw Error('镜头身份或时长与来源不符');
  return matches[0];
}
/** Writes only the selected camera declaration. Never clears blockers or changes source/revision. */
export function editExecutionCamera(value: string, source: DirectorSourceSnapshot, shotId: string, mode: string, numbers: string[], at = ''): string {
  const p = parse(value), shot = selected(p, source, shotId);
  const operation = /^(insert|retime|delete):(\d+)$/.exec(mode);
  if (operation) {
    // Never use structural editing to repair or discard malformed existing data.
    validateShotExecution(shot.execution, shot.duration);
    const keys = shot.execution.camera?.keys, index = Number(operation[2]), action = operation[1];
    if (!keys || !keys[index]) throw Error('请选择既有轨道中的关键帧或相邻区间');
    if (action === 'insert') {
      if (keys.length >= 64 || !keys[index + 1]) throw Error('插帧需要相邻区间且总数不能超过64');
    } else if (index === 0 || index === keys.length - 1) throw Error('首尾关键帧不能改时或删除');
    if (action === 'delete') keys.splice(index, 1);
    else {
      const left = action === 'insert' ? keys[index].at : keys[index - 1].at, right = keys[index + 1].at;
      if (!at.trim() || !Number.isFinite(Number(at)) || Number(at) <= left || Number(at) >= right) throw Error('时刻必须严格位于所选相邻帧之间，不自动排序');
      if (action === 'retime') keys[index].at = Number(at);
      else {
        if (numbers.length !== 7 || numbers.some(s => !s.trim() || !Number.isFinite(Number(s)))) throw Error('请完整填写七个有限数值，空值不代表0');
        const n = numbers.map(Number), next = camera({ position: n.slice(0, 3), target: n.slice(3, 6), fov: n[6] });
        keys.splice(index + 1, 0, { at: Number(at), ...next });
      }
    }
    validateShotExecution(shot.execution, shot.duration);
    const result = JSON.stringify(p, null, 2);
    if (new TextEncoder().encode(result).byteLength > 2 * 1024 * 1024) throw Error('写入后草稿超过2MiB');
    return result;
  }
  if (numbers.length !== 7 || numbers.some(s => !s.trim() || !Number.isFinite(Number(s)))) throw Error('请完整填写七个有限数值，空值不代表0');
  const n = numbers.map(Number), next = camera({ position: n.slice(0, 3), target: n.slice(3, 6), fov: n[6] });
  if (shot.execution !== undefined) strict(shot.execution, ['version', 'camera', 'actors', 'contacts']);
  const track = shot.execution?.camera;
  if (mode === 'static') {
    if (track !== undefined) throw Error('已有机位轨道，不得用固定机位覆盖运镜');
    if (shot.camera != null) strict(shot.camera, ['position', 'target', 'fov']);
    shot.camera = next;
  } else {
    if (mode === 'create') {
      if (track !== undefined) throw Error('已有轨道，不覆盖或重建');
      const start = camera(shot.camera);
      shot.execution = { ...(shot.execution ?? { version: 1 }), camera: { keys: [{ at: 0, ...start }, { at: shot.duration, ...next }] } };
    } else {
      if (!mode.startsWith('key:') || !/^\d+$/.test(mode.slice(4))) throw Error('请明确选择既有关键帧');
      const i = Number(mode.slice(4));
      strict(track, ['keys']);
      if (!Array.isArray(track.keys) || !track.keys[i]) throw Error('机位关键帧不存在');
      strict(track.keys[i], ['at', 'position', 'target', 'fov']);
      track.keys[i] = { at: track.keys[i].at, ...next };
    }
    validateShotExecution(shot.execution, shot.duration);
  }
  const result = JSON.stringify(p, null, 2);
  if (new TextEncoder().encode(result).byteLength > 2 * 1024 * 1024) throw Error('写入后草稿超过2MiB');
  return result;
}

export default function ExecutionCameraEditor({ value, source, disabled, onChange }: { value: string; source: DirectorSourceSnapshot; disabled: boolean; onChange: (value: string) => void }) {
  const [shotId, setShotId] = useState(''), [mode, setMode] = useState('');
  const [numbers, setNumbers] = useState<string[]>(fields.map(() => '')), [error, setError] = useState('');
  const [at, setAt] = useState('');
  useEffect(() => { setShotId(''); setMode(''); setAt(''); setNumbers(fields.map(() => '')); setError(''); }, [value, source]);
  let shot: any = null, unavailable = '';
  try { const p = parse(value); if (shotId) shot = selected(p, source, shotId); } catch (e) { unavailable = e instanceof Error ? e.message : String(e); }
  const track = shot?.execution?.camera;
  const keys = Array.isArray(track?.keys) ? track.keys.slice(0, 64) : [];
  function choose(nextMode: string) {
    setMode(nextMode); setError('');
    setAt(nextMode.startsWith('retime:') ? String(keys[Number(nextMode.split(':')[1])]?.at ?? '') : '');
    const c = nextMode.startsWith('insert:') ? null : nextMode.startsWith('key:') ? keys[Number(nextMode.slice(4))] : shot?.camera;
    setNumbers(Array.isArray(c?.position) && Array.isArray(c?.target) && c.position.length === 3 && c.target.length === 3
      ? [...c.position, ...c.target, c.fov].map(v => typeof v === 'number' ? String(v) : '') : fields.map(() => ''));
  }
  return <details aria-label="执行草稿机位编辑"><summary>人工编辑固定机位与运镜轨道（仅写入编辑草稿）</summary>
    <p>世界坐标米，FOV为15–90度。新增轨道以已有固定机位为起点，终点需人工填写；既有帧姿态编辑保留时刻；可另选相邻区间插入人工中间帧，或对中间帧改时/删除，首尾受保护。不自动填中间姿态、不排序修复旧轨道。不会清除阻塞、猜运镜或检查遮挡，写入后仍须暂存、预检和确认。</p>
    <fieldset disabled={disabled}>
      <label>镜头<select aria-label="机位编辑 镜头" value={shotId} onChange={e => { setShotId(e.target.value); setMode(''); setAt(''); setNumbers(fields.map(() => '')); setError(''); }}><option value="">请选择原镜头</option>{source.shots.map(s => <option key={s.id} value={s.id}>镜{s.id} · {s.duration}秒</option>)}</select></label>
      {shot && <label>修改目标<select aria-label="机位编辑 目标" value={mode} onChange={e => choose(e.target.value)}><option value="">请选择修改目标</option>{track === undefined ? <><option value="static">固定机位</option><option value="create">以固定机位为起点创建两点轨道（填写终点）</option></> : <>{keys.map((k: any, i: number) => <option key={i} value={`key:${i}`}>关键帧{i} · {String(k?.at)}秒</option>)}{keys.slice(0, -1).map((k: any, i: number) => <option key={`insert:${i}`} value={`insert:${i}`}>在帧{i}–{i+1}之间插帧 · {String(k?.at)}–{String(keys[i+1]?.at)}秒</option>)}{keys.slice(1, -1).map((k: any, i: number) => <optgroup key={i} label={`中间帧${i+1} · ${String(k?.at)}秒`}><option value={`retime:${i+1}`}>仅调整帧{i+1}时刻</option><option value={`delete:${i+1}`}>删除帧{i+1}（保留首尾）</option></optgroup>)}</>}</select></label>}
      {(mode.startsWith('insert:') || mode.startsWith('retime:')) && <label>镜内时刻秒<input type="number" step="any" aria-label="机位编辑 时刻秒" value={at} onChange={e => { setAt(e.target.value); setError(''); }} /></label>}
      {mode.startsWith('delete:') && <p role="note">将仅删除选中的中间帧，重新验证连接后轨迹；不改首尾和其他声明。</p>}
      {mode && !mode.startsWith('retime:') && !mode.startsWith('delete:') && fields.map((label, i) => <label key={label}>{label}<input type="number" step="any" aria-label={`机位编辑 ${label}`} value={numbers[i]} onChange={e => { setNumbers(numbers.map((n, j) => i === j ? e.target.value : n)); setError(''); }} /></label>)}
      <button type="button" disabled={!shot || !mode || !!unavailable} onClick={() => { try { onChange(editExecutionCamera(value, source, shotId, mode, numbers, at)); setError(''); } catch (e) { setError(`未写入：${e instanceof Error ? e.message : String(e)}`); } }}>写入机位声明（仍须暂存）</button>
      {(error || unavailable) && <p role="alert">{error || unavailable}</p>}
    </fieldset>
  </details>;
}
