import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { snapshotDirectorSource } from './directorSource';
import { decodeExecutionDraft, encodeExecutionDraft, restoreExecutionDraft, EXECUTION_DRAFT_FILE_LIMIT } from './executionDraftFile';
beforeEach(() => vi.stubGlobal('crypto', webcrypto));
afterEach(() => vi.unstubAllGlobals());
async function fixture() {
  const scene = { id: 2, project_id: 1, title: '待审', content: '甲走向树。', location: '林地', director_source_stale: false, updated_at: 'a' };
  const shots = [{ id: 9, scene_id: 2, order: 1, duration: 2 }];
  const source = await snapshotDirectorSource(1, scene, shots);
  const plan = { source_hash: 'hash', context_revision: 'resources', blockers: ['待绑定动作'], objects: [], shots: [{ shot_id: 9 }] };
  const text = encodeExecutionDraft(plan, source, '');
  const port = { readSource: vi.fn(async () => structuredClone({ source_hash: 'hash', source: { scene, shots } })), captureContext: vi.fn(async () => ({ revision: 'resources', assets: [], objects: [] })), isCurrent: () => true };
  return { scene, shots, source, plan, text, port };
}
it('round-trips pending declarations with blockers, no confirmation or resource binary; restore reads twice and never commits', async () => {
  const f = await fixture(); const d = await restoreExecutionDraft(f.text, f.source, f.port);
  expect(d.plan).toEqual(f.plan); expect(Object.keys(d).sort()).toEqual(['kind','plan','project_id','requirements','scene_id','source_revision','version']);
  expect(f.port.readSource).toHaveBeenCalledTimes(2); expect(f.port.captureContext).toHaveBeenCalledTimes(2);
  d.plan.blockers.push('local'); expect(f.plan.blockers).toEqual(['待绑定动作']);
});
it.each(['applied','acknowledged','__proto__'])('rejects unknown envelope field %s rather than restoring approval', async key => {
  const f = await fixture(); expect(() => decodeExecutionDraft(f.text.replace('"version": 1', `"version": 1, "${key}": true`))).toThrow(/信封/);
});
it('rejects wrong kind/version, absent fields, invalid identity, and UTF8 byte overflow', async () => {
  const f=await fixture(), d=JSON.parse(f.text);
  for(const patch of [{kind:'archive'},{version:2},{project_id:0},{scene_id:'2'},{source_revision:''},{plan:[]},{requirements:null}]) expect(()=>decodeExecutionDraft(JSON.stringify({...d,...patch}))).toThrow();
  delete d.requirements;expect(()=>decodeExecutionDraft(JSON.stringify(d))).toThrow();
  expect(()=>decodeExecutionDraft('你'.repeat(EXECUTION_DRAFT_FILE_LIMIT/3+1))).toThrow(/2MiB/);
});
it('rejects foreign source and imported source revision before any IO', async () => {
  const f=await fixture();for(const p of [{scene_id:3},{project_id:2},{source_revision:'changed'}])await expect(restoreExecutionDraft(JSON.stringify({...JSON.parse(f.text),...p}),f.source,f.port)).rejects.toThrow(/修订不符/);
  expect(f.port.readSource).not.toHaveBeenCalled();
});
it.each(['hash','content','updated','shot','stale','archived'])('rejects fresh authoritative %s change on second read', async kind => {
  const f=await fixture(), fresh=await f.port.readSource();f.port.readSource.mockClear();f.port.readSource.mockResolvedValueOnce(fresh);
  const changed=structuredClone(fresh);if(kind==='hash')changed.source_hash='other';if(kind==='content')changed.source.scene.content='改写';if(kind==='updated')changed.source.scene.updated_at='b';if(kind==='shot')changed.source.shots[0].duration=3;if(kind==='stale')changed.source.scene.director_source_stale=true;if(kind==='archived')(changed.source.scene as any).archived=true;
  f.port.readSource.mockResolvedValue(changed);await expect(restoreExecutionDraft(f.text,f.source,f.port)).rejects.toThrow();expect(f.port.captureContext).toHaveBeenCalledTimes(1);
});
it('rejects changed resources on either capture without rewriting hashes', async () => {
  const f=await fixture();f.port.captureContext.mockResolvedValueOnce({revision:'resources',assets:[],objects:[]}).mockResolvedValue({revision:'other',assets:[],objects:[]});
  await expect(restoreExecutionDraft(f.text,f.source,f.port)).rejects.toThrow(/资源身份/);expect(JSON.parse(f.text).plan.context_revision).toBe('resources');
});
it('checks stale selection immediately after each awaited source/context read', async () => {
  for(const point of ['source','context']) {const f=await fixture();let current=true;f.port.isCurrent=()=>current;
    if(point==='source')f.port.readSource.mockImplementation(async()=>{current=false;return {source_hash:'hash',source:{scene:f.scene,shots:f.shots}};});
    else f.port.captureContext.mockImplementation(async()=>{current=false;return {revision:'resources',assets:[],objects:[]};});
    await expect(restoreExecutionDraft(f.text,f.source,f.port)).rejects.toThrow(/面板状态/);expect(f.port.readSource).toHaveBeenCalledTimes(1);
    if(point==='source')expect(f.port.captureContext).not.toHaveBeenCalled();
  }
});
it('rejects malformed requirements rather than silently dropping them',async()=>{const f=await fixture();expect(()=>encodeExecutionDraft(f.plan,f.source,'{"version":1}')).toThrow();});
it('round-trips exact unresolved requirements and refuses their foreign revision/content before IO',async()=>{
  const f=await fixture();const review={version:1,sourceRevision:f.source.revision,sourceContent:f.scene.content,entities:[{id:'tree',label:'树',count:1,objectIds:['pending-tree'],basis:{kind:'assumption',reason:'待人工核对'}}],relations:[],unresolved:['树种与位置待审']};
  const requirements=JSON.stringify(review,null,2),text=encodeExecutionDraft(f.plan,f.source,requirements);
  expect((await restoreExecutionDraft(text,f.source,f.port)).requirements).toBe(requirements);
  f.port.readSource.mockClear();for(const patch of [{sourceRevision:'foreign'},{sourceContent:'另一场'}])await expect(restoreExecutionDraft(encodeExecutionDraft(f.plan,f.source,JSON.stringify({...review,...patch})),f.source,f.port)).rejects.toThrow(/建景要求来源/);expect(f.port.readSource).not.toHaveBeenCalled();
});
