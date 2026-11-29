type Resource = { revision: string; rows: { id: string; name: string; clips: readonly unknown[] }[] };
type Binding = { character: string; object_id: string };

/** Only edits the existing JSON buffer. Does not certify identity or touch scene objects. */
export default function ExecutionBindingEditor({ value, characters, resources, disabled, onChange }: {
  value: string; characters: string[]; resources: Resource | null; disabled: boolean; onChange: (value: string) => void;
}) {
  let plan: Record<string, any> | undefined;
  let bindings: Binding[] = [];
  let error = '';
  try {
    if (new TextEncoder().encode(value).byteLength > 2 * 1024 * 1024) throw Error('编辑草稿超过2MiB');
    plan = JSON.parse(value);
    if (!plan || typeof plan !== 'object' || Array.isArray(plan) || !Array.isArray(plan.bindings)) throw Error('请先修正JSON及bindings数组');
    bindings = plan.bindings;
    const seen = new Set<string>(), objects = new Set<string>();
    for (const binding of bindings) {
      if (!binding || typeof binding !== 'object' || Array.isArray(binding) || Object.keys(binding).some(key => !['character', 'object_id'].includes(key)) ||
        typeof binding.character !== 'string' || typeof binding.object_id !== 'string' || !binding.object_id || !characters.includes(binding.character) || seen.has(binding.character) || objects.has(binding.object_id)) {
        throw Error('角色绑定格式、角色来源或唯一性无效，请在JSON中修正；未自动删除原声明');
      }
      seen.add(binding.character); objects.add(binding.object_id);
    }
    if (!resources) throw Error('请先检查当前3D执行资源，再选择绑定对象');
    if (resources.revision !== plan.context_revision) throw Error('资源检查与草稿修订不一致，请重新规划；不会改写资源修订');
  } catch (cause) { error = cause instanceof Error ? cause.message : String(cause); }
  return <section aria-label="执行角色绑定修订">
    <p>手动绑定只写入下方JSON编辑框，须另行暂存。不证明角色身份，不重命名、不挂动作，不迁移原动作声明或清除阻塞；最终预检及应用会重新校验资源。</p>
    {error ? <p role="note">{error}</p> : characters.length === 0 ? <p>来源未声明可见角色，不自动猜测。</p> : characters.map(character => {
      const selected = bindings.find(binding => binding.character === character)?.object_id ?? '';
      const missing = selected && !resources!.rows.some(row => row.id === selected);
      return <label key={character}>{character}<select aria-label={`执行角色 ${character} 对象`} value={selected} disabled={disabled} onChange={event => {
        const id = event.target.value;
        if (id && (!resources!.rows.some(row => row.id === id) || bindings.some(binding => binding.character !== character && binding.object_id === id))) return;
        const next = bindings.filter(binding => binding.character !== character);
        if (id) next.push({ character, object_id: id });
        onChange(JSON.stringify({ ...plan, bindings: next }, null, 2));
      }}>
        <option value="">未绑定（移除此角色的绑定声明）</option>
        {missing && <option value={selected}>失效或非当前对象：{selected}（请替换或取消）</option>}
        {resources!.rows.map(row => <option key={row.id} value={row.id} disabled={bindings.some(binding => binding.character !== character && binding.object_id === row.id)}>{row.name} · {row.id} · {row.clips.length}个已挂动作</option>)}
      </select></label>;
    })}
  </section>;
}
