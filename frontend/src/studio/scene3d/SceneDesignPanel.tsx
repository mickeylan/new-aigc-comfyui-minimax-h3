import { useEffect, useRef, useState } from 'react';
import { requestSceneDesign, readSceneDesignStory, listSceneDesignLocations, storySourceLabel, type SceneDesignBinding, type SceneDesignHost, type SceneDesignLocations, type SceneDesignMessage, type SceneDesignPlan, type SceneDesignSnapshot, type SceneDesignSource } from './sceneDesign';
import { projectChoices, type ProjectChoice } from './motion-prompt';
import type { SceneStudioContext } from './scene-archive';

type Proposal = { plan: SceneDesignPlan; snapshot: SceneDesignSnapshot };
export type SceneDesignStoryApi = {
  read: typeof readSceneDesignStory; locations: typeof listSceneDesignLocations;
  projects: (signal: AbortSignal) => Promise<ProjectChoice[]>;
};
const defaultStoryApi: SceneDesignStoryApi = {
  read: readSceneDesignStory, locations: listSceneDesignLocations,
  projects: async signal => { const response = await fetch('/api/projects', { signal }); if (!response.ok) throw Error(`读取项目列表失败 HTTP ${response.status}`); return projectChoices(await response.json()); },
};
export type SceneDesignNextStep = 'director' | 'location';
const message = (cause: unknown) => cause instanceof Error ? cause.message : String(cause);

/** Intent first. No template picker, coordinate form or mandatory manual editing in this flow.
 * A storyboard-card entry binds its scene: the backend reads that story, the user never pastes it. */
export default function SceneDesignPanel({ disabled, sceneKey, host, request = requestSceneDesign, source, storyApi = defaultStoryApi, onNextStep }: {
  disabled: boolean; sceneKey: string; host: SceneDesignHost; request?: typeof requestSceneDesign;
  source?: SceneStudioContext; storyApi?: SceneDesignStoryApi; onNextStep?: (step: SceneDesignNextStep, source: SceneStudioContext) => void;
}) {
  const [open, setOpen] = useState(true);
  const [input, setInput] = useState('');
  const [history, setHistory] = useState<SceneDesignMessage[]>([]);
  const [proposal, setProposal] = useState<Proposal | null>(null);
  const [pending, setPending] = useState(false);
  const [status, setStatus] = useState('');
  const [error, setError] = useState('');
  const [binding, setBinding] = useState<SceneDesignBinding | null>(null);
  const [storyLoading, setStoryLoading] = useState(false);
  const [storyError, setStoryError] = useState('');
  const [pickerOpen, setPickerOpen] = useState(false);
  const [projects, setProjects] = useState<ProjectChoice[]>([]);
  const [pickProject, setPickProject] = useState('');
  const [locations, setLocations] = useState<SceneDesignLocations | null>(null);
  const [applied, setApplied] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const storyLoad = useRef<AbortController | null>(null);
  const ticket = useRef(0);
  const unavailable = useRef(disabled); unavailable.current = disabled;
  const cancel = () => { ticket.current++; controller.current?.abort(); controller.current = null; setPending(false); setStatus('已停止等待，尚未应用的草稿不会写入场景；模型端请求可能仍在运行'); };
  const resetConversation = () => { ticket.current++; controller.current?.abort(); controller.current = null; setPending(false); setProposal(null); setHistory([]); setStatus(''); setError(''); setApplied(false); };
  useEffect(() => () => { ticket.current++; controller.current?.abort(); storyLoad.current?.abort(); }, []);
  useEffect(() => { resetConversation(); setInput(''); }, [sceneKey]);
  useEffect(() => { if (disabled) { ticket.current++; controller.current?.abort(); setPending(false); } }, [disabled]);
  // A conversation is tied to one story revision; earlier turns may quote text that no longer exists.
  const bindingKey = binding ? `${JSON.stringify(binding.source)}@${binding.story.revision}` : '';
  useEffect(() => { resetConversation(); }, [bindingKey]);

  async function bindStory(next: SceneDesignSource) {
    storyLoad.current?.abort(); const load = new AbortController(); storyLoad.current = load;
    setStoryError(''); setStoryLoading(true);
    try {
      const story = await storyApi.read(next, load.signal);
      if (!load.signal.aborted) setBinding({ source: next, story });
    } catch (cause) { if (!load.signal.aborted) { setBinding(null); setStoryError(message(cause)); } }
    finally { if (!load.signal.aborted) setStoryLoading(false); }
  }
  useEffect(() => {
    if (source) void bindStory({ project_id: source.projectId, scene_id: source.sceneId });
    else { storyLoad.current?.abort(); setBinding(null); setStoryLoading(false); }
  }, [source?.projectId, source?.sceneId]);

  async function openPicker(value: boolean) {
    setPickerOpen(value);
    if (!value || projects.length) return;
    try { setProjects(await storyApi.projects(new AbortController().signal)); } catch (cause) { setStoryError(message(cause)); }
  }
  async function choosePickProject(id: string) {
    setPickProject(id); setLocations(null); setStoryError('');
    if (!id) return;
    try { setLocations(await storyApi.locations(Number(id), new AbortController().signal)); } catch (cause) { setStoryError(message(cause)); }
  }
  function choosePickSource(value: string) {
    const project_id = Number(pickProject);
    const [kind, first, ...rest] = value.split(':');
    if (kind === 'scene') void bindStory({ project_id, scene_id: Number(first) });
    else if (kind === 'loc') void bindStory({ project_id, episode_n: Number(first), location: rest.join(':') });
  }

  async function send() {
    const command = input.trim();
    if (!command || pending || unavailable.current) return;
    if (storyLoading) { setError('剧情来源仍在读取，请稍候'); return; }
    if (new TextEncoder().encode(command).byteLength > 12000) { setError('本轮需求超过12000字节，请分轮描述'); return; }
    if (history.length > 20 || new TextEncoder().encode(history.map(message => message.content).join('')).byteLength > 32000) { setError('本会话已达到上下文预算，请新建会话；场景会保留'); return; }
    const id = ++ticket.current; const operation = new AbortController(); controller.current = operation;
    const current = () => id === ticket.current && !operation.signal.aborted && !unavailable.current;
    setPending(true); setError(''); setProposal(null); setApplied(false); setStatus('正在读取当前场景…');
    const nextHistory: SceneDesignMessage[] = [...history, { role: 'user', content: command }];
    setHistory(nextHistory); setInput('');
    const timeout = window.setTimeout(() => { if (current()) { setError('AI建景等待超时，未应用场景'); cancel(); } }, 390000);
    try {
      const snapshot = await host.capture(); if (!current()) return;
      const result = await request(command, history, snapshot, operation.signal, text => { if (current()) setStatus(text); }, undefined, binding ?? undefined);
      if (!current()) return;
      const latest = await host.capture(); if (!current()) return;
      if (latest.sceneKey !== snapshot.sceneKey) throw Error('原场景已切换，本轮提案已丢弃');
      const plan = result.plan;
      const question = plan.questions.length ? `需要确认：${plan.questions.join('；')}` : `未应用草稿：${plan.summary}\n${JSON.stringify(plan)}`;
      // Retain bounded context honestly: never describe an unapplied proposal as accepted state.
      setHistory([...nextHistory, { role: 'assistant', content: new TextEncoder().encode(question).byteLength <= 12000 ? question : `未应用草稿摘要节选：${plan.summary.slice(0, 1000)}（详细对象以当前场景为准，尚未应用）` }]);
      if (plan.questions.length) setStatus(`只需回答关键问题，AI会继续设计${binding ? '' : '；如需按剧情设计，请在「选择剧情来源」中选择，无需粘贴原文'}`);
      else { setProposal(result); setStatus('AI已给出静态建景草稿；确认整体应用即可，无需逐项配置'); }
    } catch (cause) { if (current()) { setError(message(cause)); setStatus('本轮未应用；可直接补充要求重试'); } }
    finally { window.clearTimeout(timeout); if (current()) { setPending(false); controller.current = null; } }
  }
  async function apply() {
    if (!proposal || pending || unavailable.current) return;
    const id = ++ticket.current;
    const current = () => id === ticket.current && !unavailable.current;
    setPending(true); setError(''); setStatus('正在校验并构建静态布景…');
    try {
      const result = await host.apply(proposal.plan, proposal.snapshot, current);
      if (!current()) return;
      const message = `实际应用：新增${result.added}、更新${result.updated}、删除${result.removed}；保留人工改动${result.preserved}项。未生成图片或视频，请保存场景。`;
      setStatus(message); setHistory(value => [...value, { role: 'assistant', content: message }]); setProposal(null); setApplied(true);
    } catch (cause) { if (current()) { setError(message(cause)); setStatus('应用未完成，请核对错误后重试；不要重复已成功的操作'); } }
    finally { if (current()) setPending(false); }
  }
  function newSession() { cancel(); setHistory([]); setProposal(null); setApplied(false); setStatus('已新建会话，当前场景保留'); setError(''); setInput(''); }
  const story = binding?.story;
  const sceneSource = binding?.source.scene_id && story ? { projectId: story.project_id, sceneId: binding.source.scene_id } : null;
  return <aside aria-label="AI对话建景" className="fixed bottom-4 right-4 sm:right-[17.5rem] z-40 w-80 max-h-[calc(100vh-6rem)] max-w-[calc(100vw-2rem)] overflow-y-auto rounded-lg border border-white/20 bg-[#15151b]/95 p-3 text-xs text-white/90 shadow-xl backdrop-blur">
    <div className="flex items-center justify-between gap-2">
      <button type="button" aria-expanded={open} onClick={() => setOpen(value => !value)}>AI设计场景 {open ? '收起' : '展开'}</button>
      {open && <button type="button" disabled={pending} onClick={newSession}>新建会话</button>}
    </div>
    {open && <div className="mt-2 space-y-2">
      {storyLoading && <p role="status">正在读取剧情来源…</p>}
      {storyError && <p role="alert" className="text-amber-300">剧情来源：{storyError}{source ? '；本轮将只按你的描述设计' : ''}</p>}
      {story && <section aria-label="剧情来源" className="space-y-1 rounded border border-emerald-400/30 p-2">
        <p>已关联：{story.project_title || `项目#${story.project_id}`} · 第{story.episode_n}集 · {story.location || '未标地点'}</p>
        <p className="text-white/60">{story.primary ? `本场：第${story.primary.order}场《${story.primary.title || '未命名'}》` : '按地点读取'}{story.related.length ? ` · 同地点另${story.related.length}场` : ''}{story.chapters.length ? ` · 小说原文${story.chapters.reduce((sum, chapter) => sum + chapter.paragraphs.length, 0)}段` : ''}</p>
        <details><summary>AI将读取的剧情（后端从项目库读取，无需粘贴）</summary>
          {[story.primary, ...story.related].filter(Boolean).map(scene => <p key={scene!.id} className="whitespace-pre-wrap"><strong>{storySourceLabel(story, `scene:${scene!.id}`)}</strong>{scene!.visible_characters ? ` · 可见角色${scene!.characters_confirmed ? '' : '（待确认）'}：${scene!.visible_characters}` : ''}{scene!.props ? ` · 道具：${scene!.props}` : ''}{'\n'}{scene!.content}{scene!.truncated ? '……（已截断）' : ''}</p>)}
          {story.chapters.map(chapter => <p key={chapter.id} className="whitespace-pre-wrap"><strong>{storySourceLabel(story, `chapter:${chapter.id}`)}</strong>{'\n'}{chapter.paragraphs.join('\n')}</p>)}
          {story.episode_summary && <p className="text-white/50">集梗概（仅作背景，不作为原文依据）：{story.episode_summary}</p>}
        </details>
        {story.omitted.length > 0 && <p className="text-amber-200">读取截断：{story.omitted.join('；')}</p>}
        <div className="flex gap-3"><button type="button" disabled={pending || storyLoading} onClick={() => binding && void bindStory(binding.source)}>重新读取剧情</button>{!source && <button type="button" disabled={pending} onClick={() => setBinding(null)}>解除关联</button>}</div>
      </section>}
      {!story && !storyLoading && <details open={pickerOpen} onToggle={event => void openPicker(event.currentTarget.open)}>
        <summary className="cursor-pointer text-white/70">选择剧情来源（可选）：项目 → 集 → 地点</summary>
        {pickerOpen && <div className="mt-1 space-y-1">
          <select aria-label="剧情来源项目" value={pickProject} disabled={pending} onChange={event => void choosePickProject(event.target.value)} className="w-full bg-white/10">
            <option value="">请选择项目</option>{projects.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
          </select>
          {locations && <select aria-label="剧情来源地点" value="" disabled={pending} onChange={event => choosePickSource(event.target.value)} className="w-full bg-white/10">
            <option value="">{locations.episodes.length ? '请选择集与地点' : '该项目暂无有效场次'}</option>
            {locations.episodes.map(episode => <optgroup key={episode.episode_n} label={`第${episode.episode_n}集${episode.title ? ` ${episode.title}` : ''}`}>
              {episode.locations.map(location => <option key={location.name} value={`loc:${episode.episode_n}:${location.name}`}>{location.name}（第{location.scenes.map(scene => scene.order).join('、')}场）</option>)}
              {episode.unlocated.map(scene => <option key={scene.id} value={`scene:${scene.id}`}>未标地点 · 第{scene.order}场{scene.title ? ` ${scene.title}` : ''}</option>)}
            </optgroup>)}
          </select>}
          <p className="text-white/40">一个3D场景只搭一处地点；同地点的多场会一并参考。</p>
        </div>}
      </details>}
      <p className="text-white/60">{story ? '已关联剧情：直接说「根据本场内容搭景」即可；原文依据与AI补充分开标注。' : '描述你想要的场景，AI负责选景、检索素材和布局。优先对话修改，手工编辑仅作保底。'}</p>
      <div role="log" aria-label="建景对话记录" className="max-h-48 space-y-2 overflow-y-auto whitespace-pre-wrap break-words">
        {history.map((message, index) => <p key={index}><strong>{message.role === 'user' ? '你：' : 'AI：'}</strong>{message.role === 'assistant' && message.content.includes('\n{') ? message.content.split('\n{')[0] : message.content}</p>)}
      </div>
      {proposal && <section aria-label="AI建景草稿" className="space-y-1 rounded border border-white/15 p-2">
        <p>{proposal.plan.summary}</p>
        <p>整套景：{proposal.plan.template?.id || '不新增'} · 对象变换/新增 {proposal.plan.objects.length} · 删除 {proposal.plan.remove_ids.length}</p>
        {story && <p aria-label="草稿剧情依据" className="text-white/60">依据：{story.primary ? storySourceLabel(story, `scene:${story.primary.id}`) : `第${story.episode_n}集 · ${story.location}`} · 剧情修订 {story.revision.slice(0, 8)}</p>}
        {proposal.plan.template && <p className="text-white/60">AI整套景只带建筑与陈设，不带模板演示群演；新增人物以本轮提案为准，已有人工人物不会因此删除。</p>}
        <details><summary>原文依据、用户原话与AI设计补充</summary>
          {story && <p>原文依据：{proposal.plan.source_facts?.length ? proposal.plan.source_facts.map(fact => `「${fact.quote}」（${storySourceLabel(story, fact.source)}）`).join('；') : '无摘录'}</p>}
          <p>用户原话：{proposal.plan.facts.join('；') || '无摘录'}</p><p>AI设计补充：{proposal.plan.assumptions.join('；') || '无'}</p>
        </details>
        <p className="text-amber-200">{proposal.plan.limitations.join('；')}</p>
        <p className="text-white/50">仅结构和目录引用校验，尚无AI视口视觉自检；静态白模不代表剧情表演完成。</p>
        <button type="button" disabled={disabled || pending} onClick={() => void apply()}>应用AI设计</button>
        <button type="button" disabled={pending} onClick={() => { setProposal(null); setStatus('草稿已丢弃，场景未修改'); }}>丢弃草稿</button>
      </section>}
      {applied && sceneSource && onNextStep && <section aria-label="建景后的下一步" className="space-y-1 rounded border border-violet-400/30 p-2">
        <p>布景不等于剧情表演：表演、走位与逐镜参考请走导演流程。</p>
        <div className="flex flex-wrap gap-3">
          <button type="button" disabled={disabled || pending} onClick={() => onNextStep('director', sceneSource)}>读取本场导演结果做表演</button>
          <button type="button" disabled={disabled || pending} onClick={() => onNextStep('location', sceneSource)}>按导演镜头机位出图</button>
        </div>
      </section>}
      <textarea aria-label="描述想要的场景" placeholder={story ? '例如：根据本场内容搭景；或：把柜台移到后墙，其他不动' : '例如：古镇渡口，两个人在岸边交谈；或：把柜台移到后墙，其他不动'} value={input} disabled={disabled || pending} onChange={event => setInput(event.target.value)} onKeyDown={event => { if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); } }} className="min-h-20 w-full rounded bg-white/10 p-2" />
      <div className="flex gap-3"><button type="button" disabled={disabled || pending || !input.trim()} onClick={() => void send()}>让AI设计</button>{pending && <button type="button" onClick={cancel}>停止本轮</button>}</div>
      {proposal && <p className="text-white/50">继续描述会重新设计；尚未应用的草稿不叠加到当前场景。</p>}
      {status && <p role="status">{status}</p>}{error && <p role="alert" className="text-red-300">{error}</p>}
      <p className="text-white/40">发送会调用已配置的文本模型，不触发图像/视频生成。会话仅本次页面有效。</p>
    </div>}
  </aside>;
}
