// 白模按角色分色：只给已明确绑定角色（userData.bodyProfile.character）的人物上色，
// 没绑定的仍是中性白，不按对象名猜角色。颜色只用来在参考图里区分人物。
import * as THREE from "three";

export interface ClayCast { character: string; color: string; colorName: string }

export const clayCastPalette = [
  { color: "#e53935", colorName: "红色" }, { color: "#1e63d6", colorName: "蓝色" },
  { color: "#2e9d4a", colorName: "绿色" }, { color: "#f2c522", colorName: "黄色" },
  { color: "#8e44c8", colorName: "紫色" }, { color: "#f07f13", colorName: "橙色" },
  { color: "#19b3c4", colorName: "青色" }, { color: "#ec6fb0", colorName: "粉色" },
] as const;

/** 对象里绑定的角色名（导演应用或手动套用体型时写入）；没有则返回 null。 */
export function boundCharacter(object: THREE.Object3D): string | null {
  let found: string | null = null;
  object.traverse(node => {
    const name = node.userData?.bodyProfile?.character;
    if (!found && typeof name === "string" && name.trim()) found = name.trim();
  });
  return found;
}

/**
 * 按场景顺序给可见、已绑定角色的人物分配颜色；同名角色同色。
 * 超出调色板的角色保持白色并写进 overflow，调用方要如实提示。
 */
export function clayCastMaterials(entries: { id: string; object: THREE.Object3D }[], base: THREE.MeshStandardMaterial) {
  const byCharacter = new Map<string, { cast: ClayCast; material: THREE.MeshStandardMaterial }>();
  const materials = new Map<string, THREE.Material>();
  const byObject = new Map<THREE.Object3D, THREE.Material>();
  const overflow: string[] = [];
  for (const entry of entries) {
    if (!entry.object.visible) continue;
    const character = boundCharacter(entry.object);
    if (!character) continue;
    let slot = byCharacter.get(character);
    if (!slot) {
      const tone = clayCastPalette[byCharacter.size];
      if (!tone) { if (!overflow.includes(character)) overflow.push(character); continue; }
      const material = base.clone();
      material.color.set(tone.color);
      slot = { cast: { character, ...tone }, material };
      byCharacter.set(character, slot);
    }
    materials.set(entry.id, slot.material);
    byObject.set(entry.object, slot.material);
  }
  return {
    materials,
    byObject,
    cast: [...byCharacter.values()].map(slot => slot.cast),
    overflow,
    dispose: () => byCharacter.forEach(slot => slot.material.dispose()),
  };
}

/**
 * 生成给人工提示词追加的颜色对照说明。syntax 为模板引用语法（如 <imageN> / <Picture N>），
 * 编号 1 固定是白模取景图；references 为人工指定的「角色 → 参考图编号」，未指定就不写外貌来源。
 */
export function clayCastPrompt(cast: ClayCast[], syntax: string, references: Record<string, number | undefined> = {}) {
  const pic = (n: number) => syntax.replace("N", String(n));
  const people = cast.map(item => {
    const ref = references[item.character];
    return `${item.colorName}人物是「${item.character}」${ref ? `（外貌参照${pic(ref)}）` : ""}`;
  });
  return `${pic(1)}是白模结构图，人物用颜色区分：${people.join("；")}。白模颜色只用于区分人物，不代表服装、肤色或画面色调。`;
}
