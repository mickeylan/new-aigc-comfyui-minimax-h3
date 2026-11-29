import { useEffect, useState } from 'react';
import { validateStudioExecutionObject } from './studioExecutionAdapter';

const labels = ['位置X', '位置Y', '位置Z', '旋转X', '旋转Y', '旋转Z', '缩放X', '缩放Y', '缩放Z'];
function declarations(value: string) {
  if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
  const p = JSON.parse(value);
  if (!p || typeof p !== 'object' || Array.isArray(p) || !Array.isArray(p.objects) || p.objects.length > 4096) throw Error('请先修正草稿objects格式');
  const seen = new Set<string>();
  for (const o of p.objects) {
    validateStudioExecutionObject(o);
    if (seen.has(o.id)) throw Error('布景对象ID重复，不选择或改写重复声明');
    seen.add(o.id);
  }
  return p;
}
/** Strictly changes an existing declaration's transform; never replaces identity, asset or live objects. */
export function editExecutionObject(value: string, id: string, numbers: string[]): string {
  const p = declarations(value), object = p.objects.find((o: any) => o.id === id);
  if (!object) throw Error('请选择已有布景对象声明');
  if (numbers.length !== 9 || numbers.some(s => !s.trim() || !Number.isFinite(Number(s)))) throw Error('请完整填写九个有限数值，空值不代表0');
  const n = numbers.map(Number);
  Object.assign(object, validateStudioExecutionObject({ ...object, position: n.slice(0, 3), rotation: n.slice(3, 6), scale: n.slice(6, 9) }));
  const result = JSON.stringify(p, null, 2);
  if (new TextEncoder().encode(result).byteLength > 2 * 1024 * 1024) throw Error('写入后草稿超过2MiB');
  return result;
}
export default function ExecutionObjectEditor({ value, disabled, onChange }: { value: string; disabled: boolean; onChange: (value: string) => void }) {
  const [id, setId] = useState(''), [numbers, setNumbers] = useState<string[]>([]), [error, setError] = useState('');
  useEffect(() => { setId(''); setNumbers([]); setError(''); }, [value]);
  let objects: any[] = [], unavailable = '';
  try { objects = declarations(value).objects; } catch (e) { unavailable = e instanceof Error ? e.message : String(e); }
  return <details aria-label="执行布景对象修订"><summary>人工编辑布景对象变换（仅写入编辑草稿）</summary>
    <p>仅编辑草稿已声明对象；位置米、旋转弧度、缩放倍率。不新增或替换资产，不移动动作轨迹，不检查遮挡/碰撞；写入后仍须暂存、预检和人工确认。</p>
    {unavailable ? <p role="note">{unavailable}</p> : !objects.length ? <p>草稿没有布景对象变换声明；已有场景对象请使用原场景编辑入口，此处不自动创建对象。</p> : <fieldset disabled={disabled}>
      <label>对象<select aria-label="布景修订 对象" value={id} onChange={e => { const o = objects.find(o => o.id === e.target.value); setId(e.target.value); setNumbers(o ? [...o.position, ...o.rotation, ...o.scale].map(String) : []); setError(''); }}><option value="">请选择已有对象声明</option>{objects.map(o => <option key={o.id} value={o.id}>{o.name} · {o.id} · {o.asset_id}</option>)}</select></label>
      {id && labels.map((label, i) => <label key={label}>{label}<input type="number" step="any" aria-label={`布景修订 ${label}`} value={numbers[i] ?? ''} onChange={e => { setNumbers(numbers.map((n, j) => i === j ? e.target.value : n)); setError(''); }} /></label>)}
      <button type="button" disabled={!id} onClick={() => { try { onChange(editExecutionObject(value, id, numbers)); setError(''); } catch (e) { setError(`未写入：${e instanceof Error ? e.message : String(e)}`); } }}>写入布景变换（仍须暂存）</button>
      {error && <p role="alert">{error}</p>}
    </fieldset>}
  </details>;
}
