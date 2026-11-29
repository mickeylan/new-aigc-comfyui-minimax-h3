import { useEffect, useRef, useState } from 'react';
import type { PosedOcclusion, PosedSweep } from './previsPosedOcclusion';
import type { ScreenVisibility } from './previsScreenVisibility';
import type { PixelVisibility } from './previsPixelVisibility';
import { coverageCandidates, type CoverageCandidate } from './previsCoverage';
import { diagnoseCoverageOcclusion, type CoverageOcclusion } from './previsOcclusion';
import type { ShotSceneEntry } from './shotNavigation';
import type { ScriptShotPlan, ScriptShotCamera } from './scriptShotPlan';
export default function CoveragePanel({ disabled, plan, capture, apply, diagnosePosed, sweepPosed, sampleScreen, samplePixels }: {
  disabled: boolean; plan: ScriptShotPlan | null;
  capture(): { revision: string; entries: readonly ShotSceneEntry[]; aspect: number };
  apply(shotId: string, camera: ScriptShotCamera, revision: string, plan: ScriptShotPlan): void;
  diagnosePosed?(shotId: string, candidates: CoverageCandidate[], revision: string, plan: ScriptShotPlan): Promise<PosedOcclusion[]>;
  sweepPosed?(shotId: string, candidates: CoverageCandidate[], revision: string, plan: ScriptShotPlan): Promise<PosedSweep[]>;
  sampleScreen?(shotId: string, candidates: CoverageCandidate[], revision: string, plan: ScriptShotPlan): Promise<ScreenVisibility[]>;
  samplePixels?(shotId: string, candidates: CoverageCandidate[], revision: string, plan: ScriptShotPlan): Promise<PixelVisibility[]>;
}) {
  const [shotId, setShotId] = useState(''), [error, setError] = useState('');
  const [posed, setPosed] = useState<PosedOcclusion[] | null>(null), [pending, setPending] = useState(false);
  const [sweep, setSweep] = useState<PosedSweep[] | null>(null);
  const [screen, setScreen] = useState<ScreenVisibility[] | null>(null);
  const [pixels, setPixels] = useState<PixelVisibility[] | null>(null);
  const generation = useRef(0);
  useEffect(() => { generation.current++; setPosed(null); setSweep(null); setScreen(null); setPending(false); return () => { generation.current++; }; }, [plan, disabled, shotId]);
  const off = disabled || pending;
  const [occlusion, setOcclusion] = useState<CoverageOcclusion[] | null>(null);
  useEffect(() => { setOcclusion(null); }, [plan, disabled, shotId]);
  const [draft, setDraft] = useState<{ revision: string; plan: ScriptShotPlan; candidates: CoverageCandidate[] } | null>(null);
  useEffect(() => { setShotId(''); setDraft(null); setError(''); }, [plan]);
  useEffect(() => { if (disabled) setDraft(null); }, [disabled]);
  return <section aria-label="多主体候选机位" className="space-y-1 rounded border border-zinc-700 p-2">
    <h4>多主体候选机位与越轴提示</h4>
    <p>仅框住已绑定主体的编辑包围体与根位移端点；生成候选时未计算动态骨姿与地形机位安全。可另行检查离散实际骨姿主体包围体和静态网格有限射线，命中0不代表无遮挡。候选不代表视觉通过；不会改镜序或对白。</p>
    <select aria-label="候选镜头" className="w-full bg-zinc-800 text-white disabled:opacity-50" disabled={off || !plan} value={shotId} onChange={e => { setShotId(e.target.value); setDraft(null); setOcclusion(null); }}><option value="">选择已有镜头</option>{plan?.shots.map(s => <option key={s.id} value={s.id}>{s.order} · {s.id}</option>)}</select>
    <button disabled={off || !shotId} onClick={() => { try { const shot = plan?.shots.find(s => s.id === shotId); if (!shot) throw Error('镜头已变化'); const source = capture(); setOcclusion(null); setPosed(null); setDraft({ revision: source.revision, plan: plan!, candidates: coverageCandidates(shot, source.entries, source.aspect) }); setError(''); } catch (e) { setDraft(null); setError(String(e)); } }}>生成三个机位候选（不应用）</button>
    {draft && <>
      <p>静态遮挡诊断仅测非主体静态网格的双面三角形与主体编辑包围体中心/8角根端点；不测主体互挡、动态骨姿、中间轨迹、环境地形/天气/事件，不是可见像素比例。</p>
      <button disabled={off} onClick={() => {
        try {
          if (!plan || draft.plan !== plan) throw Error('计划已变化，请重新生成候选');
          const source = capture(), shot = plan.shots.find(s => s.id === shotId);
          if (!shot || source.revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选');
          const results = draft.candidates.map(c => diagnoseCoverageOcclusion(shot, c, source.entries));
          if (capture().revision !== draft.revision) throw Error('诊断期间场景已变化，请重新生成候选');
          setOcclusion(results); setError('');
        } catch (cause) { setDraft(null); setOcclusion(null); setError(String(cause)); }
      }}>检查候选静态遮挡射线（不应用）</button>
      {diagnosePosed && <><p>实际骨姿主体互挡只测起中尾三个时刻的CPU顶点包围体；不测透明度/像素或连续轨迹，0命中不是无遮挡通过。采样后还原，不采用机位。</p>
      <button disabled={off} onClick={async () => {
        const token = generation.current; setPending(true); setPosed(null);
        try {
          if (!plan || draft.plan !== plan || capture().revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选');
          const results = await diagnosePosed(shotId, draft.candidates, draft.revision, draft.plan);
          if (token !== generation.current) return;
          if (capture().revision !== draft.revision) throw Error('诊断期间场景已变化，请重新生成候选');
          setPosed(results); setError('');
        } catch (cause) { if (token === generation.current) { setDraft(null); setPosed(null); setError(String(cause)); } }
        finally { if (token === generation.current) setPending(false); }
      }}>检查候选实际骨姿主体互挡（不应用）</button></>}
      {sweepPosed && <><p>连续扫掠按固定间隔加动作段边界采样CPU顶点包围体，仍是离散采样：两个干净采样之间是否存在遮挡未知，0命中不是连续无遮挡。采样后还原，不采用机位。</p>
      <button disabled={off} onClick={async () => {
        const token = generation.current; setPending(true); setSweep(null);
        try {
          if (!plan || draft.plan !== plan || capture().revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选');
          const results = await sweepPosed(shotId, draft.candidates, draft.revision, draft.plan);
          if (token !== generation.current) return;
          if (capture().revision !== draft.revision) throw Error('扫掠期间场景已变化，请重新生成候选');
          setSweep(results); setError('');
        } catch (cause) { if (token === generation.current) { setDraft(null); setSweep(null); setError(String(cause)); } }
        finally { if (token === generation.current) setPending(false); }
      }}>检查候选连续骨姿扫掠（不应用）</button></>}
      {sampleScreen && <><p>屏幕栅格可见率在起中尾三时刻按固定 NDC 栅格对主体包围体投射射线，输出“最近命中占比”；它不是渲染像素、不测材质透明度或真实遮挡边缘，比例 1 也不代表画面通过。</p>
      <button disabled={off} onClick={async () => {
        const token = generation.current; setPending(true); setScreen(null);
        try {
          if (!plan || draft.plan !== plan || capture().revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选');
          const results = await sampleScreen(shotId, draft.candidates, draft.revision, draft.plan);
          if (token !== generation.current) return;
          if (capture().revision !== draft.revision) throw Error('采样期间场景已变化，请重新生成候选');
          setScreen(results); setError('');
        } catch (cause) { if (token === generation.current) { setDraft(null); setScreen(null); setError(String(cause)); } }
        finally { if (token === generation.current) setPending(false); }
      }}>检查候选屏幕栅格可见率（不应用）</button></>}
      {samplePixels && <><p>像素级可见率把真实场景离屏渲染成深度缓冲，再对每个主体分别统计“深度测试通过（可见）”与“被已有深度挡住（遮挡）”的像素数；320像素宽单采样、不含抗锯齿与材质透明，比例1也不等于画面或剧情通过。</p>
      <button disabled={off} onClick={async () => {
        const token = generation.current; setPending(true); setPixels(null);
        try {
          if (!plan || draft.plan !== plan || capture().revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选');
          const results = await samplePixels(shotId, draft.candidates, draft.revision, draft.plan);
          if (token !== generation.current) return;
          if (capture().revision !== draft.revision) throw Error('采样期间场景已变化，请重新生成候选');
          setPixels(results); setError('');
        } catch (cause) { if (token === generation.current) { setDraft(null); setPixels(null); setError(String(cause)); } }
        finally { if (token === generation.current) setPending(false); }
      }}>检查候选像素级可见率（不应用）</button></>}
    </>}
    {draft?.candidates.map((c, i) => <div key={i}>候选{i + 1} · {({ crosses: '越轴风险', 'same-side': '同侧', 'on-axis': '轴上风险', undefined: '轴线未定义' })[c.axisRisk]} · 包围体视锥：{c.frustumContainsBounds ? '入画' : '未入画'} · 连续动态/像素遮挡未验证
      {occlusion?.[i] && <p aria-label={`候选${i + 1}静态遮挡诊断`}>{occlusion[i].status === 'completed' ? `静态几何射线：${occlusion[i].blockedRays}/${occlusion[i].rays}条命中；${occlusion[i].triangles}三角形；遮挡对象：${occlusion[i].blockers.join('、') || '无命中（非无遮挡通过）'}` : `静态遮挡诊断不可用：${occlusion[i].reason}（未输出无遮挡结论）`}</p>}
      {pixels?.[i] && <p aria-label={`候选${i + 1}像素级可见率`}>{pixels[i].width}×{pixels[i].height}单采样 · {pixels[i].seconds.toFixed(3)}秒 · {pixels[i].subjects.map(subject => `${subject.subjectId} 可见${subject.visiblePixels}/遮挡${subject.blockedPixels}（${subject.visibleRatio}）`).join(' / ') || '无主体'} · 像素遮挡非视觉通过</p>}
      {screen?.[i] && <p aria-label={`候选${i + 1}屏幕栅格可见率`}>栅格{screen[i].grid}×{screen[i].grid} · 画幅比{screen[i].aspect.toFixed(2)} · {screen[i].frames.map(frame => `${frame.seconds.toFixed(3)}秒 ${frame.subjects.map(subject => `${subject.subjectId} ${subject.visible}/${subject.hits}（${subject.visibleRatio}）`).join(' / ') || '无命中'}`).join(' · ')} · 采样非像素</p>}
      {sweep?.[i] && <p aria-label={`候选${i + 1}连续骨姿扫掠`}>{sweep[i].sampledFrames}帧 · 间隔{sweep[i].intervalSeconds}秒 · 命中{sweep[i].blockedFrames}帧 · 首次命中{sweep[i].firstBlockedSecond === null ? '无' : `${sweep[i].firstBlockedSecond.toFixed(3)}秒`} · 采样之间未知</p>}
      {posed?.[i] && <div aria-label={`候选${i + 1}实际骨姿主体互挡`}>{posed[i].frames.map(frame => <p key={frame.seconds}>全片{frame.seconds.toFixed(3)}秒 · 主体包围体射线：{frame.blockedRays}/{frame.rays}命中 · 阻挡主体：{frame.blockers.join('、') || '无命中（非无遮挡通过）'}</p>)}</div>}
      <button disabled={off || !c.frustumContainsBounds} onClick={() => { try { if (!plan || draft.plan !== plan || capture().revision !== draft.revision) throw Error('场景或计划已变化，请重新生成候选'); apply(shotId, c.camera, draft.revision, draft.plan); setDraft(null); setError(''); } catch (e) { setDraft(null); setError(String(e)); } }}>确认采用候选{i + 1}机位（保留动作和对白）</button>
    </div>)}
    {error && <p role="alert">{error}</p>}
  </section>;
}
