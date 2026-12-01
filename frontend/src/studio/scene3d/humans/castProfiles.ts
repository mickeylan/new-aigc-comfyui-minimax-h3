// 从项目读取角色体型档案，并在放置人物时烘焙进白模。
// 只读 GET /api/projects/:id；角色名按原文精确匹配，不做模糊猜测。
import type { Object3D } from "three";
import { bakeBodyProfile, bodyProfileFromCharacter, type BodyProfile } from "./humanBody";
import { resolveHumanRig } from "./humanRig";

export interface CastProfile { name: string; profile: BodyProfile; /** 角色本身是否填写过体型（否则只有项目默认比例）。 */ hasProfile: boolean }

type ProjectReply = { project?: { body_proportion?: string }; characters?: { name?: string; body_height?: number; body_build?: string; body_age_group?: string; body_proportion?: string }[] };

export function castProfilesFromProject(reply: ProjectReply): CastProfile[] {
  const projectProportion = reply.project?.body_proportion || "";
  return (reply.characters ?? []).filter(ch => typeof ch.name === "string" && ch.name.trim()).map(ch => ({
    name: ch.name!.trim(),
    profile: bodyProfileFromCharacter(ch, projectProportion),
    hasProfile: Number(ch.body_height) > 0 || !!ch.body_build || !!ch.body_age_group || !!ch.body_proportion,
  }));
}

const buildLabels: Record<string, string> = { slim: "瘦", average: "匀称", strong: "壮", heavy: "胖" };
const ageLabels: Record<string, string> = { child: "儿童", teen: "少年", adult: "成年", elder: "老年" };
/** 面板里显示的一行体型摘要；未填写的项不显示，全空时说明会用默认体型。 */
export function castSummary(item: CastProfile) {
  const p = item.profile;
  const parts = [p.height ? `${p.height}米` : "", buildLabels[p.build || ""] ?? "", ageLabels[p.ageGroup || ""] ?? "", p.proportion === "anime" ? "动漫比例" : ""].filter(Boolean);
  return item.hasProfile && parts.length ? parts.join("·") : `未填体型${p.proportion === "anime" ? "·动漫比例" : ""}`;
}

export async function fetchCastProfiles(projectId: string | number, init?: RequestInit): Promise<CastProfile[]> {
  const response = await fetch(`/api/projects/${projectId}`, init);
  if (!response.ok) throw new Error(`读取角色体型失败（HTTP ${response.status}）`);
  return castProfilesFromProject(await response.json());
}

export interface CastBakeReport { applied: string[]; skipped: string[] }

/**
 * 给导演新增的人物按绑定角色烘焙体型。非人体对象、找不到角色、已烘焙过的对象跳过并记入报告；
 * 只改传入的对象，不发请求。
 */
export function bakeCastAdditions(additions: readonly { id: string; object: Object3D }[], bindings: readonly { character: string; object_id: string }[], cast: readonly CastProfile[]): CastBakeReport {
  const report: CastBakeReport = { applied: [], skipped: [] };
  const byName = new Map(cast.map(item => [item.name, item]));
  for (const binding of bindings) {
    const entry = additions.find(item => item.id === binding.object_id);
    if (!entry) continue;
    const profile = byName.get(binding.character.trim());
    if (!profile) { report.skipped.push(`${binding.character}（项目里没有同名角色）`); continue; }
    if (!resolveHumanRig(entry.object)) { report.skipped.push(`${binding.character}（不是可识别的人体骨架）`); continue; }
    if (entry.object.userData.bodyProfile) { report.skipped.push(`${binding.character}（已应用过体型）`); continue; }
    try { bakeBodyProfile(entry.object, profile.profile); } catch (cause) {
      report.skipped.push(`${binding.character}（${cause instanceof Error ? cause.message : String(cause)}）`); continue;
    }
    entry.object.userData.bodyProfile.character = profile.name;
    report.applied.push(profile.name);
  }
  return report;
}
