import ExecutionTimingEditor from './ExecutionTimingEditor';
import ExecutionIntervalEditor from './ExecutionIntervalEditor';
import type { DirectorSourceSnapshot } from './directorSource';
import ExecutionPathEditor from './ExecutionPathEditor';

type Clip = { id: string; name: string; duration: number };
type Resources = { revision: string; rows: { id: string; name: string; assetId: string; clips: Clip[] }[] };
const record = (value: any): value is Record<string, any> => !!value && typeof value === 'object' && !Array.isArray(value);

/** Edits only existing beat clip declarations; never mounts, retargets or infers action semantics. */
export default function ExecutionActionEditor({ value, resources, disabled, onChange, source = null }: {
  value: string; resources: Resources | null; disabled: boolean; onChange: (value: string) => void; source?: DirectorSourceSnapshot | null;
}) {
  let plan: Record<string, any> = {};
  const rows: { shot: number; actor: number; beat: number; label: string; clips: Clip[]; selected: string }[] = [];
  let error = '';
  try {
    if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
    const parsed = JSON.parse(value);
    if (!record(parsed) || !Array.isArray(parsed.shots) || parsed.shots.length > 64 || !Array.isArray(parsed.bindings)) throw Error('请先修正JSON、shots与bindings格式');
    plan = parsed;
    if (!resources || resources.revision !== plan.context_revision) throw Error('请检查与草稿修订一致的3D执行资源；不会改写资源修订');
    plan.shots.forEach((shot: any, si: number) => {
      if (!record(shot)) throw Error('镜头格式异常');
      if (shot.execution === undefined) return;
      if (!record(shot.execution)) throw Error('逐角色执行格式异常');
      if (shot.execution.actors === undefined) return;
      if (!Array.isArray(shot.execution.actors) || shot.execution.actors.length > 32) throw Error('执行角色格式异常');
      shot.execution.actors.forEach((actor: any, ai: number) => {
        if (!record(actor) || !Array.isArray(actor.beats) || actor.beats.length > 128) throw Error('动作段格式异常');
        const object = resources.rows.find(row => row.id === actor.targetId);
        if (!object || object.assetId !== `object:${actor.targetId}` || object.name !== actor.targetName || plan.bindings.filter((b: any) => record(b) && b.object_id === actor.targetId).length !== 1) throw Error('动作角色与当前对象或绑定不一致，请先修正JSON；不自动迁移动作');
        if (object.clips.some((clip, index) => !clip || !clip.id.startsWith(`${index}:`) || typeof clip.name !== 'string' || !Number.isFinite(clip.duration) || clip.duration <= 0)) throw Error('当前对象动作元数据无效');
        actor.beats.forEach((beat: any, bi: number) => {
          if (!record(beat)) throw Error('动作段格式异常');
          const animation = beat.animation;
          if (animation !== undefined && (!record(animation) || Object.keys(animation).some(key => !['index', 'name', 'duration'].includes(key)))) throw Error('原片段声明格式异常，请先在JSON中修正；不静默删除字段');
          const selected = record(animation) && object.clips[animation.index]?.name === animation.name && object.clips[animation.index]?.duration === animation.duration && Number.isInteger(animation.index) && animation.index >= 0 ? String(animation.index) : '';
          rows.push({ shot: si, actor: ai, beat: bi, label: `镜${shot.shot_id} 对象${actor.targetId} 动作段${bi + 1}`, clips: object.clips, selected });
        });
      });
    });
  } catch (cause) { error = cause instanceof Error ? cause.message : String(cause); }
  return <section aria-label="执行动作片段修订">
    <p>仅替换已有动作段的片段声明，写入JSON编辑框后须另行暂存。不改区间、走位、片段入点或速率；不自动清阻塞，也不证明动作语义或骨骼兼容。</p>
    {error ? <p role="note">{error}</p> : !rows.length ? <p>没有已有逐角色动作段；此入口不自动编造动作。</p> : rows.map(row => <div key={`${row.shot}:${row.actor}:${row.beat}`}><label>{row.label}
      <select aria-label={`${row.label} 片段`} value={row.selected} disabled={disabled || !row.clips.length} onChange={event => {
        const index = Number(event.target.value), clip = row.clips[index];
        if (event.target.value === '' || !Number.isInteger(index) || !clip) return;
        const next = structuredClone(plan);
        next.shots[row.shot].execution.actors[row.actor].beats[row.beat].animation = { index, name: clip.name, duration: clip.duration };
        onChange(JSON.stringify(next, null, 2));
      }}>
        <option value="" disabled>{row.clips.length ? '原片段缺失或不匹配，请明确选择' : '对象未挂载动作，请使用现有动作资源入口'}</option>
        {row.clips.map((clip, index) => <option key={clip.id} value={index}>索引{index} · {clip.name} · {clip.duration}秒</option>)}
      </select>
    </label>
      <ExecutionPathEditor execution={plan.shots[row.shot].execution} duration={plan.shots[row.shot].duration}
        actorIndex={row.actor} beatIndex={row.beat} label={row.label} disabled={disabled || row.selected === ''}
        onChange={(path, proposed) => {
          const next = structuredClone(plan);
          if (proposed) next.shots[row.shot].execution = proposed;
          else Object.assign(next.shots[row.shot].execution.actors[row.actor].beats[row.beat], path);
          onChange(JSON.stringify(next, null, 2));
        }} />
      <ExecutionIntervalEditor execution={plan.shots[row.shot].execution} duration={plan.shots[row.shot].duration}
        shotId={plan.shots[row.shot].shot_id} source={source} actorIndex={row.actor} beatIndex={row.beat} label={row.label} disabled={disabled || row.selected === ''}
        onChange={execution => {
          const next = structuredClone(plan);
          next.shots[row.shot].execution = execution;
          onChange(JSON.stringify(next, null, 2));
        }} />
      <ExecutionTimingEditor execution={plan.shots[row.shot].execution} duration={plan.shots[row.shot].duration}
        actorIndex={row.actor} beatIndex={row.beat} label={row.label} disabled={disabled || row.selected === ''}
        onChange={timing => {
          const next = structuredClone(plan);
          next.shots[row.shot].execution.actors[row.actor].beats[row.beat].timing = timing;
          onChange(JSON.stringify(next, null, 2));
        }} />
    </div>)}
  </section>;
}
