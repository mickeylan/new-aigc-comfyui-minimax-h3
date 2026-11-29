import { useEffect, useState } from 'react';
import type { StudioExecutionContext } from './studioExecutionContext';
import { validateStudioExecutionObject } from './studioExecutionAdapter';

export type ObjectChoice = { mode: string; selected: string; id: string; name: string };
const blank: ObjectChoice = { mode: '', selected: '', id: '', name: '' };
function checked(value: string, context: StudioExecutionContext | null) {
  if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
  const p = JSON.parse(value);
  if (!p || typeof p !== 'object' || Array.isArray(p) || !Array.isArray(p.objects) || p.objects.length > 4096) throw Error('请先修正草稿objects格式');
  if (!context || !context.revision || context.revision !== p.context_revision) throw Error('请检查与草稿修订一致的当前3D执行资源');
  if (!Array.isArray(context.objects) || !Array.isArray(context.assets)) throw Error('实际资源结构无效');
  const assetIds = new Set<string>(), objectIds = new Set<string>(), declaredIds = new Set<string>();
  for (const a of context.assets) {
    if (!a || typeof a.id !== 'string' || !a.id || typeof a.name !== 'string' || !a.name || assetIds.has(a.id)) throw Error('实际资产身份无效或重复');
    assetIds.add(a.id);
  }
  for (const o of context.objects) {
    validateStudioExecutionObject(o);
    if (objectIds.has(o.id) || !assetIds.has(o.asset_id)) throw Error('实际对象身份重复或缺少资产');
    objectIds.add(o.id);
  }
  for (const o of p.objects) {
    validateStudioExecutionObject(o);
    if (declaredIds.has(o.id)) throw Error('草稿对象ID重复');
    declaredIds.add(o.id);
  }
  return { p, context, declaredIds, objectIds };
}
/** Append a real existing object or explicitly named catalog addition; no geometry or live mutation. */
export function appendExecutionObject(value: string, context: StudioExecutionContext | null, input: ObjectChoice): string {
  const { p, context: c, declaredIds, objectIds } = checked(value, context);
  if (p.objects.length >= 4096) throw Error('布景声明已达4096个上限');
  let object;
  if (input.mode === 'existing') {
    object = c.objects.find(o => o.id === input.selected);
    if (!object || declaredIds.has(object.id)) throw Error('请选择尚未声明的实际对象');
    object = validateStudioExecutionObject(object);
  } else if (input.mode === 'catalog') {
    const asset = c.assets.find(a => a.id === input.selected);
    if (!asset || !asset.id.startsWith('catalog:') || asset.id.length <= 8) throw Error('新增对象只能来自实际目录，不克隆场景对象');
    if (!input.id.trim() || input.id !== input.id.trim() || !input.name.trim() || input.name !== input.name.trim()) throw Error('请明确填写无首尾空白的新对象ID和名称');
    if (objectIds.has(input.id) || declaredIds.has(input.id)) throw Error('新对象ID已被场景或草稿占用');
    object = validateStudioExecutionObject({ id: input.id, name: input.name, asset_id: asset.id, position: [0,0,0], rotation: [0,0,0], scale: [1,1,1] });
  } else throw Error('请明确选择复用对象或新增目录素材');
  p.objects.push(object);
  const result = JSON.stringify(p, null, 2);
  if (new TextEncoder().encode(result).byteLength > 2 * 1024 * 1024) throw Error('加入后草稿超过2MiB');
  return result;
}
export default function ExecutionObjectAuthor({ value, context, disabled, onChange }: { value: string; context: StudioExecutionContext | null; disabled: boolean; onChange: (value: string) => void }) {
  const [input, setInput] = useState<ObjectChoice>({ ...blank }), [error, setError] = useState('');
  useEffect(() => { setInput({ ...blank }); setError(''); }, [value, context]);
  let available: ReturnType<typeof checked> | null = null, unavailable = '';
  try { available = checked(value, context); } catch (e) { unavailable = e instanceof Error ? e.message : String(e); }
  return <details aria-label="人工加入布景声明"><summary>从实际资源加入布景声明（不创建场景对象）</summary>
    <p>复用对象保留当前名称与变换；新增只列目录素材，必须人工给出新ID和名称，以位置/旋转0和缩放1作为明确初值，随后用变换表单摆放。不克隆角色动作、不猜身份、不清阻塞，仍须暂存、预检与人工确认。</p>
    {unavailable ? <p role="note">{unavailable}</p> : <fieldset disabled={disabled}>
      <label>来源<select aria-label="加入布景 来源" value={input.mode} onChange={e => { setInput({ ...blank, mode: e.target.value }); setError(''); }}><option value="">请选择来源</option><option value="existing">复用当前场景对象</option><option value="catalog">新增目录素材</option></select></label>
      {input.mode && <label>实际资源<select aria-label="加入布景 资源" value={input.selected} onChange={e => { setInput({ ...input, selected: e.target.value }); setError(''); }}><option value="">请选择实际资源</option>{(input.mode === 'existing' ? available!.context.objects.filter(o => !available!.declaredIds.has(o.id)) : available!.context.assets.filter(a => a.id.startsWith('catalog:'))).map(o => <option key={o.id} value={o.id}>{o.name} · {o.id}</option>)}</select></label>}
      {input.mode === 'catalog' && <>{(['id','name'] as const).map((k, i) => <label key={k}>{i ? '新名称' : '新ID'}<input aria-label={`加入布景 ${i ? '新名称' : '新ID'}`} value={input[k]} onChange={e => { setInput({ ...input, [k]: e.target.value }); setError(''); }} /></label>)}</>}
      <button type="button" disabled={!input.selected} onClick={() => { try { onChange(appendExecutionObject(value, context, input)); setError(''); } catch (e) { setError(`未加入：${e instanceof Error ? e.message : String(e)}`); } }}>加入布景声明（仍须暂存）</button>
      {error && <p role="alert">{error}</p>}
    </fieldset>}
  </details>;
}
