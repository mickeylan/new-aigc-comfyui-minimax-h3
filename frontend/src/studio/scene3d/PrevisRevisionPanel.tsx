import { useState } from 'react';
import { buildRevisionProposals, type ObservationPoint, type RevisionProposal } from './previsRevision';
import { requestRevisionSuggestions, REVISION_TIMEOUT_MS, type RevisionSuggestions } from './previsRevisionSuggest';
import type { ScriptShotPlan } from './scriptShotPlan';

/** Read-only list of deterministic framing proposals derived from an observation report.
 * Nothing is applied here: each row must be applied explicitly, and applying never re-observes
 * or marks the previs visually approved. */
export default function PrevisRevisionPanel({ report, plan, disabled, onApply, requestSuggestions }: {
  report: { observations: readonly ObservationPoint[] } | null; plan: ScriptShotPlan | null; disabled: boolean;
  onApply: (proposal: RevisionProposal) => void;
  requestSuggestions?: (report: unknown) => Promise<RevisionSuggestions>;
}) {
  const [dismissed, setDismissed] = useState<string[]>([]);
  const [error, setError] = useState('');
  const [asking, setAsking] = useState(false);
  const [suggestions, setSuggestions] = useState<RevisionSuggestions | null>(null);
  if (!report || !plan) return null;
  const proposals = buildRevisionProposals(plan, report).filter(proposal => !dismissed.includes(proposal.id));
  return <section aria-label="观察修订提案" className="space-y-1 rounded border border-zinc-700 p-2 text-xs">
    <h4>观察修订提案（只做水平对准，需逐条确认）</h4>
    <p>从本次观察报告的机位与角色位置计算；不读像素、不调用模型、不自动应用。应用只改该镜机位目标，应用后必须重新观察，仍不构成视觉通过。</p>
    {requestSuggestions && <div className="space-y-1">
      <p>模型建议只读：使用已获批的观察报告提示词，把上面这份报告发给已配置的文本模型，返回的只是建议（≤16条），不自动应用、不重新观察、不标记视觉通过；超时{Math.round(REVISION_TIMEOUT_MS / 1000)}秒即失败且不产生任何修改。</p>
      <button type="button" disabled={disabled || asking} aria-label="请求模型修订建议" onClick={async () => {
        setAsking(true); setError(''); setSuggestions(null);
        try { setSuggestions(await requestSuggestions({ plan, observations: report.observations })); }
        catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
        finally { setAsking(false); }
      }}>{asking ? '正在请求模型建议…' : '请求模型修订建议（不应用）'}</button>
      {suggestions && <div aria-label="模型修订建议" className="space-y-1">
        {suggestions.summaries.map((item, index) => <p key={`s${index}`}>{item.shotId} · {item.seconds}秒 · {item.finding}：{item.detail}{item.evidenceFile ? `（${item.evidenceFile}）` : ''}</p>)}
        {suggestions.proposals.map((item, index) => <p key={`p${index}`}>建议 · {item.shotId} · {item.seconds}秒 · {item.kind}：{item.rationale}（需人工确认）</p>)}
        {suggestions.unanswerable.length ? <p>不可判断：{suggestions.unanswerable.join('；')}</p> : null}
        {!suggestions.summaries.length && !suggestions.proposals.length ? <p role="status">模型没有给出摘要或建议；这不代表画面通过。</p> : null}
        <p>以上只是建议：本面板不会自行改计划；应用仍需逐条确认，且应用后必须重新观察。</p>
      </div>}
    </div>}
    {error && <p role="alert">{error}</p>}
    {!proposals.length ? <p role="status">本次报告没有可计算的取景越界提案。画面内不代表表演、遮挡或剧情已通过。</p> : proposals.map(proposal => <div key={proposal.id} className="space-y-1 border-t border-zinc-800 pt-1">
      <p>{proposal.shotId} · 全片{proposal.evidence.seconds.toFixed(3)}秒 · {proposal.evidence.targetId} · 越界NDC x={proposal.evidence.ndc[0]} y={proposal.evidence.ndc[1]} · 依据{proposal.frameFile}</p>
      <p>现目标 {proposal.previousTarget.join(',')} → 建议 {proposal.target.join(',')}；对准后预测NDC x={proposal.predictedNdc[0]} y={proposal.predictedNdc[1]}</p>
      <p>{proposal.note}</p>
      <div className="flex flex-wrap gap-2">
        <button type="button" disabled={disabled} aria-label={`应用修订提案 ${proposal.id}`} onClick={() => {
          try { onApply(proposal); setError(''); } catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
        }}>应用（改机位目标）</button>
        <button type="button" disabled={disabled} aria-label={`忽略修订提案 ${proposal.id}`} onClick={() => setDismissed(ids => [...ids, proposal.id])}>忽略</button>
      </div>
    </div>)}
  </section>;
}