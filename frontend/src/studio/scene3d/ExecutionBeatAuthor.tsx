import { useEffect, useState } from 'react';
import type { DirectorSourceSnapshot } from './directorSource';
import { validateShotExecution } from './shotExecution';

type Resources = { revision: string; rows: { id: string; name: string; assetId: string; clips: { id: string; name: string; duration: number }[] }[] };
export type BeatInput = { shotId: string; objectId: string; clipIndex: string; sourceIndex: string; start: string; end: string; fromX: string; fromZ: string; toX: string; toZ: string; yaw: string };
const blank: BeatInput = { shotId: '', objectId: '', clipIndex: '', sourceIndex: '', start: '', end: '', fromX: '', fromZ: '', toX: '', toZ: '', yaw: '' };
const record = (v: any): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);
const names = (v: unknown) => typeof v === 'string' ? v.split(/[,，、;；\n]/).map(s => s.trim()).filter(Boolean) : [];
function parse(value: string) {
  if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
  const p = JSON.parse(value);
  if (!record(p) || !Array.isArray(p.shots) || p.shots.length > 64 || !Array.isArray(p.bindings)) throw Error('请先修正草稿shots和bindings格式');
  return p;
}
/** Add one explicitly authored beat, preserving blockers and all unrelated declarations. */
export function appendExecutionBeat(value: string, source: DirectorSourceSnapshot, resources: Resources | null, input: BeatInput): string {
  const p = parse(value);
  if (!resources || resources.revision !== p.context_revision) throw Error('请检查与草稿修订一致的实际资源');
  const numeric = (s: string) => { if (!s.trim() || !Number.isFinite(Number(s))) throw Error('请完整填写有限数值，不以空值代替0'); return Number(s); };
  const shotId = numeric(input.shotId);
  const shots = p.shots.filter((s: any) => record(s) && s.shot_id === shotId);
  const original = source.shots.find(s => s.id === shotId);
  if (shots.length !== 1 || !original || shots[0].duration !== original.duration) throw Error('镜头身份或时长与来源不符');
  const shot = shots[0];
  if (shot.motion != null) throw Error('已有旧走位，不自动转换或混用逐角色执行');
  const bindings = p.bindings.filter((b: any) => record(b) && b.object_id === input.objectId);
  const visible = names(source.scene.character_roles_set === true ? source.scene.visible_characters : source.scene.characters);
  const binding = bindings[0];
  if (bindings.length !== 1 || !visible.includes(binding.character) || p.bindings.filter((b: any) => record(b) && b.character === binding.character).length !== 1) throw Error('请选择唯一绑定的可见角色对象');
  const objects = resources.rows.filter(o => o.id === input.objectId);
  const object = objects[0];
  if (objects.length !== 1 || object.assetId !== `object:${object.id}`) throw Error('只能使用当前对象实际挂载的动作');
  const index = numeric(input.clipIndex), clip = object.clips[index];
  if (!Number.isSafeInteger(index) || index < 0 || !clip || !clip.id.startsWith(`${index}:`) || typeof clip.name !== 'string' || !clip.name.trim() || !Number.isFinite(clip.duration) || clip.duration <= 0) throw Error('实际片段索引或元数据无效');
  let start: number, end: number, sourceIndex: number | undefined;
  const timeline = Array.isArray(original.action_timeline) ? original.action_timeline : [];
  if (timeline.length) {
    sourceIndex = numeric(input.sourceIndex);
    const step = timeline[sourceIndex];
    if (!Number.isSafeInteger(sourceIndex) || sourceIndex < 0 || !record(step) || !names(step.subject).includes(binding.character)) throw Error('请选择属于该角色的原动作段，不虚构来源');
    start = step.start; end = step.end;
  } else {
    if (input.sourceIndex !== '') throw Error('来源没有动作段，不得添加虚构来源索引');
    start = numeric(input.start); end = numeric(input.end);
  }
  const beat = { start, end, from: { x: numeric(input.fromX), z: numeric(input.fromZ) }, to: { x: numeric(input.toX), z: numeric(input.toZ) }, yaw: numeric(input.yaw), animation: { index, name: clip.name, duration: clip.duration }, ...(sourceIndex === undefined ? {} : { sourceIndex }) };
  if (shot.execution !== undefined && !record(shot.execution)) throw Error('原执行声明格式异常，请在JSON中修正');
  const execution = shot.execution ?? { version: 1 };
  if (execution.actors !== undefined && !Array.isArray(execution.actors)) throw Error('原执行角色格式异常');
  const actors = execution.actors ?? [];
  const existing = actors.filter((a: any) => record(a) && a.targetId === object.id);
  if (existing.length > 1) throw Error('原执行角色重复');
  if (existing.length) {
    if (existing[0].targetName !== object.name || !Array.isArray(existing[0].beats)) throw Error('原执行角色与实际对象不一致');
    existing[0].beats.push(beat);
  } else actors.push({ targetId: object.id, targetName: object.name, beats: [beat] });
  execution.actors = actors;
  validateShotExecution(execution, original.duration);
  shot.execution = execution;
  const result = JSON.stringify(p, null, 2);
  if (new TextEncoder().encode(result).byteLength > 2 * 1024 * 1024) throw Error('新增后草稿超过2MiB');
  return result;
}

export default function ExecutionBeatAuthor({ value, source, resources, disabled, onChange }: { value: string; source: DirectorSourceSnapshot; resources: Resources | null; disabled: boolean; onChange: (value: string) => void }) {
  const [input, setInput] = useState<BeatInput>({ ...blank });
  const [error, setError] = useState('');
  useEffect(() => { setInput({ ...blank }); setError(''); }, [value, source]);
  let p: Record<string, any> | null = null; let unavailable = '';
  try { p = parse(value); if (!resources || p.context_revision !== resources.revision) throw Error('请先检查与草稿修订一致的3D执行资源'); } catch (e) { unavailable = e instanceof Error ? e.message : String(e); }
  const selectedShot = source.shots.find(s => String(s.id) === input.shotId);
  const timeline = Array.isArray(selectedShot?.action_timeline) ? selectedShot.action_timeline : [];
  const object = resources?.rows.find(o => o.id === input.objectId);
  const field = (key: keyof BeatInput, text: string) => <label>{text}<input aria-label={`新增动作 ${text}`} type="number" step="any" value={input[key]} onChange={e => { setInput({ ...input, [key]: e.target.value }); setError(''); }} /></label>;
  return <details aria-label="人工新增执行动作段"><summary>人工新增动作段（仅写入编辑草稿）</summary>
    <p>明确选择角色和实际片段，并填写世界XZ及朝向（弧度）；不会猜表演、自动避障或清除阻塞。没有timing的新段沿用循环片段，有限窗口须另行填写入点/速率。写入后仍须暂存、预检和确认。</p>
    {unavailable ? <p role="note">{unavailable}</p> : <fieldset disabled={disabled}>
      <label>镜头<select aria-label="新增动作 镜头" value={input.shotId} onChange={e => { setInput({ ...blank, shotId: e.target.value }); setError(''); }}><option value="">请选择原镜头</option>{source.shots.map(s => <option key={s.id} value={s.id}>镜{s.id} · {s.duration}秒</option>)}</select></label>
      <label>角色对象<select aria-label="新增动作 角色对象" value={input.objectId} onChange={e => { setInput({ ...input, objectId: e.target.value, clipIndex: '', sourceIndex: '' }); setError(''); }}><option value="">请选择已绑定实际对象</option>{resources?.rows.filter(o => p!.bindings.some((b: any) => record(b) && b.object_id === o.id)).map(o => <option key={o.id} value={o.id}>{o.name} · {o.id}</option>)}</select></label>
      <label>实际片段<select aria-label="新增动作 实际片段" value={input.clipIndex} onChange={e => setInput({ ...input, clipIndex: e.target.value })}><option value="">请选择已挂载片段</option>{object?.clips.map((c, i) => <option key={c.id} value={i}>{i} · {c.name} · {c.duration}秒</option>)}</select></label>
      {timeline.length ? <label>原动作段<select aria-label="新增动作 原动作段" value={input.sourceIndex} onChange={e => setInput({ ...input, sourceIndex: e.target.value })}><option value="">请选择原区间（不会改写）</option>{timeline.map((step: any, i: number) => <option key={i} value={i}>{i} · {step.subject} · [{step.start}, {step.end}) · {step.action}</option>)}</select></label> : <>{field('start', '开始秒')}{field('end', '结束秒')}</>}
      {field('fromX', '起点X')}{field('fromZ', '起点Z')}{field('toX', '终点X')}{field('toZ', '终点Z')}{field('yaw', '朝向弧度')}
      <button type="button" onClick={() => { try { onChange(appendExecutionBeat(value, source, resources, input)); setError(''); } catch (e) { setError(`未新增：${e instanceof Error ? e.message : String(e)}`); } }}>写入新增动作段（仍须暂存）</button>
      {error && <p role="alert">{error}</p>}
    </fieldset>}
  </details>;
}
