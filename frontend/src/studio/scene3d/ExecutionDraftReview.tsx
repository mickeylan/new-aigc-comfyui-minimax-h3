// Presentation only: the existing application adapter remains the validation boundary.
const record = (value: unknown): Record<string, unknown> => value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
const label = (value: unknown) => typeof value === 'string' || (typeof value === 'number' && Number.isFinite(value)) ? String(value).slice(0, 8000) : '缺失或格式异常';
const isRecord = (value: unknown) => !!value && typeof value === 'object' && !Array.isArray(value);
const numeric = (value: unknown) => typeof value === 'number' && Number.isFinite(value) ? String(value) : '缺失或格式异常';
const vector = (value: unknown) => Array.isArray(value) && value.length === 3 ? `(${value.map(numeric).join(', ')})` : '缺失或格式异常';
function CameraDeclaration({ value }: { value: unknown }) {
  const camera = record(value);
  return <p>位置 XYZ：{vector(camera.position)}；目标 XYZ：{vector(camera.target)}；视场角：{numeric(camera.fov)} 度（未验证）</p>;
}
function Notes({ title, value }: { title: string; value: unknown }) {
  return <div><h5>{title}</h5>{Array.isArray(value) ? <>
    {!value.length && <p>未声明（不代表已检查通过）</p>}
    <ul>{value.slice(0, 64).map((note, i) => <li key={i} className="whitespace-pre-wrap break-all">{label(note)}</li>)}</ul>
    {value.length > 64 && <p>摘要仅显示前64项，请核对完整JSON。</p>}
  </> : <p>缺失或格式异常，请核对完整JSON。</p>}</div>;
}
export default function ExecutionDraftReview({ plan }: { plan: unknown }) {
  const draft = record(plan);
  return <section aria-label="执行草稿声明摘要" className="space-y-2 break-all">
    <h4>执行草稿声明摘要 · 未验证</h4>
    <p>仅整理草稿声明；不证明身份、骨骼兼容、剧情动作、机位或几何通过。未声明阻塞不等于可执行，确认应用仍须经过现有校验。摘要每段文字最多8000字符，完整内容见下方JSON。</p>
    <Notes title="全局阻塞声明" value={draft.blockers} />
    <Notes title="全局推定声明" value={draft.assumptions} />
    <details>
      <summary>展开布景对象与变换声明（未验证）</summary>
      <p>仅列本草稿请求的对象与变换，不是当前场景全量清单；不能由名称确认身份，或由坐标证明落地、无碰撞、数量正确。新增/复用及素材有效性仍由既有应用流程复核。</p>
      {Array.isArray(draft.objects) ? <>
        <p>草稿请求对象 {draft.objects.length} 项。</p>
        {!draft.objects.length && <p>未请求对象变更，不代表当前场景为空或布景已齐备。</p>}
        <ul>{draft.objects.slice(0, 128).map((value, index) => {
          const object = record(value);
          return <li key={index} className="border-t border-zinc-700 pt-2">
            <p>对象ID：{label(object.id)} · 名称：{label(object.name)} · 素材引用：{label(object.asset_id)}</p>
            <p>位置 XYZ（米）：{vector(object.position)}；旋转 XYZ（弧度）：{vector(object.rotation)}；缩放 XYZ（倍率）：{vector(object.scale)}</p>
          </li>;
        })}</ul>
        {draft.objects.length > 128 && <p>摘要仅显示前128个对象，请核对完整JSON。</p>}
      </> : <p>对象列表缺失或格式异常。</p>}
    </details>
    <h5>角色 → 对象ID（草稿声明，不确认身份）</h5>
    {Array.isArray(draft.bindings) ? <>
      {!draft.bindings.length && <p>未声明角色绑定。</p>}
      <ul>{draft.bindings.slice(0, 128).map((value, i) => { const b = record(value); return <li key={i}>{label(b.character)} → {label(b.object_id)}</li>; })}</ul>
      {draft.bindings.length > 128 && <p>摘要仅显示前128项绑定，请核对完整JSON。</p>}
    </> : <p>绑定列表缺失或格式异常。</p>}
    <h5>逐镜执行声明</h5>
    {Array.isArray(draft.shots) ? <>
      {!draft.shots.length && <p>未声明镜头。</p>}
      <ol>{draft.shots.slice(0, 64).map((value, i) => { const shot = record(value), execution = record(shot.execution); return <li key={i} className="border-t border-zinc-700 pt-2">
        <h6>镜 {label(shot.shot_id)} · {label(shot.duration)} 秒</h6>
        <p>静态机位：{shot.camera == null ? '未声明' : '已声明（未验证）'}；机位轨道：{execution.camera == null ? '未声明' : '已声明（未验证）'}</p>
        {(shot.camera != null || execution.camera != null) && <details>
          <summary>展开机位声明（世界坐标，未验证）</summary>
          {shot.camera != null && <div><h6>静态机位声明</h6><CameraDeclaration value={shot.camera} /></div>}
          {execution.camera != null && <div><h6>机位轨道声明 · 镜内秒</h6>
            {Array.isArray(record(execution.camera).keys) ? (() => {
              const keys = record(execution.camera).keys as unknown[];
              return <>
                {!keys.length && <p>未声明机位关键帧，不能据此视为有效轨道。</p>}
                <ol>{keys.slice(0, 64).map((key, index) => <li key={index}>镜内 {numeric(record(key).at)} 秒<CameraDeclaration value={key} /></li>)}</ol>
                {keys.length > 64 && <p>摘要仅显示前64个机位关键帧，请核对完整JSON。</p>}
              </>;
            })() : <p>机位关键帧列表缺失或格式异常。</p>}
          </div>}
        </details>}
        <p>旧式动作：{shot.motion == null ? '未声明' : `${label(record(shot.motion).object_id)} / ${label(record(shot.motion).clip_id)}（未验证）`}；多角色动作：{Array.isArray(execution.actors) ? `${execution.actors.length} 项声明（未验证）` : '未声明或格式异常'}</p>
        {Array.isArray(execution.actors) && <details>
          <summary>展开逐角色动作声明（镜内秒，未验证）</summary>
          <p>区间是相对本镜的秒数，不是全片时间。片段索引从0开始；未填sourceIn/rate时按既有播放器默认0秒/1倍，仍须校验实际片段。</p>
          <ul>{execution.actors.slice(0, 32).map((value, actorIndex) => {
            const actor = record(value);
            return <li key={actorIndex}>
              <p>对象 {label(actor.targetId)} · {label(actor.targetName)}</p>
              {Array.isArray(actor.beats) ? <>
                {!actor.beats.length && <p>未声明动作段，不能据此视为已完成表演。</p>}
                <ol>{actor.beats.slice(0, 128).map((value, beatIndex) => {
                  const beat = record(value), animation = record(beat.animation), timing = record(beat.timing);
                  return <li key={beatIndex}>
                    <p>镜内 [{label(beat.start)}, {label(beat.end)}) 秒 · 片段索引 {label(animation.index)} · {label(animation.name)} · 片段时长 {label(animation.duration)} 秒</p>
                    {beat.timing !== undefined && !isRecord(beat.timing) ? <p>动作时间参数格式异常，不能按默认入点或速率解释。</p> : <p>片段入点：{timing.sourceIn === undefined ? '默认0秒（未验证）' : `${numeric(timing.sourceIn)} 秒`}；速率：{timing.rate === undefined ? '默认1倍（未验证）' : `${numeric(timing.rate)} 倍`}</p>}
                    <p>根位移 X/Z：({label(record(beat.from).x)}, {label(record(beat.from).z)}) → ({label(record(beat.to).x)}, {label(record(beat.to).z)})；朝向 yaw：{label(beat.yaw)} 弧度</p>
                  </li>;
                })}</ol>
                {actor.beats.length > 128 && <p>每角色摘要仅显示前128段，请核对完整JSON。</p>}
              </> : <p>动作段列表缺失或格式异常。</p>}
            </li>;
          })}</ul>
          {execution.actors.length > 32 && <p>摘要仅显示前32个执行角色，请核对完整JSON。</p>}
        </details>}
        <Notes title="本镜依据声明" value={shot.evidence} />
        <Notes title="本镜推定声明" value={shot.assumptions} />
        <Notes title="本镜阻塞声明" value={shot.blockers} />
      </li>; })}</ol>
      {draft.shots.length > 64 && <p>摘要仅显示前64镜，请核对完整JSON。</p>}
    </> : <p>镜头列表缺失或格式异常。</p>}
  </section>;
}
