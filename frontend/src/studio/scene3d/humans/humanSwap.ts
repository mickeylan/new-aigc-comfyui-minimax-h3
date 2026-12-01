// 把场景里的人物换成标准人体（或其它可识别人体）：沿用位置朝向、角色绑定与体型，姿势按规范骨名迁移。
// 只处理传入的两个对象，不碰场景列表与撤销历史（由 Scene3DStage 负责）。
import * as THREE from "three";
import { bakeBodyProfile, type BodyProfile } from "./humanBody";
import { bindWorldMatrices, primarySkinnedMesh, resolveHumanRig, type CanonicalBone, type HumanRig } from "./humanRig";
import { humanAttachmentIds, wearHumanAttachment } from "./humanAttachments";

function depth(node: THREE.Object3D) { let d = 0; for (let p = node.parent; p; p = p.parent) d++; return d; }

function bindQuats(rig: HumanRig) {
  const mesh = primarySkinnedMesh(rig.root)!;
  const result = new Map<THREE.Bone, THREE.Quaternion>();
  bindWorldMatrices(mesh).forEach((m, i) => { const q = new THREE.Quaternion(); m.decompose(new THREE.Vector3(), q, new THREE.Vector3()); result.set(mesh.skeleton.bones[i]!, q); });
  return result;
}

/**
 * 姿势迁移：两边都有的规范骨，世界旋转相对各自绑定姿势的变化量相同；髋部位移按髋高比例缩放。
 * 不同骨架的绑定姿势（T/A 姿势）不同，故迁移的是“相对绑定的转动”，不是骨的绝对朝向。返回迁移的骨数。
 */
export function transferPose(from: HumanRig, to: HumanRig): number {
  from.root.updateMatrixWorld(true); to.root.updateMatrixWorld(true);
  const fromBind = bindQuats(from), toBind = bindQuats(to);
  const hipsBind = (rig: HumanRig) => { const mesh = primarySkinnedMesh(rig.root)!; return new THREE.Vector3().setFromMatrixPosition(bindWorldMatrices(mesh)[mesh.skeleton.bones.indexOf(rig.bones.get("hips")!)]!); };
  const fromHipsBind = hipsBind(from), toHipsBind = hipsBind(to);
  // 髋部离人物原点的绑定高度之比 = 身高比；蹲坐等位移按它缩放。
  const fromHeight = fromHipsBind.y - from.root.getWorldPosition(new THREE.Vector3()).y;
  const toHeight = toHipsBind.y - to.root.getWorldPosition(new THREE.Vector3()).y;
  const ratio = fromHeight > 0.05 && toHeight > 0.05 ? toHeight / fromHeight : 1;
  const pairs = [...to.bones].filter(([name]) => from.bones.has(name)).sort((a, b) => depth(a[1]) - depth(b[1]));
  let count = 0;
  for (const [name, bone] of pairs) {
    const source = from.bones.get(name as CanonicalBone)!;
    const sb = fromBind.get(source), tb = toBind.get(bone);
    if (!sb || !tb) continue;
    const world = source.getWorldQuaternion(new THREE.Quaternion()).multiply(sb.clone().invert()).multiply(tb);
    bone.quaternion.copy(bone.parent ? bone.parent.getWorldQuaternion(new THREE.Quaternion()).invert().multiply(world) : world).normalize();
    if (name === "hips") {
      const offset = source.getWorldPosition(new THREE.Vector3()).sub(fromHipsBind);
      const target = toHipsBind.clone().addScaledVector(offset, ratio);
      if (bone.parent) bone.position.copy(bone.parent.worldToLocal(target));
    }
    bone.updateMatrixWorld(true);
    count++;
  }
  return count;
}

export interface HumanSwapResult { character: string | null; bones: number; baked: boolean; attachments: number }

/**
 * 用 replacement 接替 original：复制变换；original 套过角色体型则在 replacement 上按同一档案烘焙；
 * 再按新身体穿上同样的服装/道具剪影，最后迁移姿势。original 不被修改。replacement 必须是尚未烘焙、未进场景的新对象。
 */
export function prepareHumanSwap(original: THREE.Object3D, replacement: THREE.Object3D): HumanSwapResult {
  const from = resolveHumanRig(original);
  if (!from) throw new Error("当前对象不是可识别的人体骨架，不能替换");
  replacement.position.copy(original.position); replacement.quaternion.copy(original.quaternion); replacement.scale.set(1, 1, 1);
  replacement.updateMatrixWorld(true);
  const body = original.userData.bodyProfile as (BodyProfile & { character?: string; bakedHeight?: number }) | undefined;
  let baked = false;
  if (body) {
    const { character, bakedHeight, ...profile } = body;
    // 体型档案没填身高时，沿用原人物烘焙后的身高，换人体后高矮不变。
    bakeBodyProfile(replacement, { ...profile, height: profile.height || bakedHeight });
    if (character) replacement.userData.bodyProfile.character = character;
    baked = true;
  }
  const to = resolveHumanRig(replacement);
  if (!to) throw new Error("标准人体骨架无法识别");
  const attachments = humanAttachmentIds(original);
  attachments.forEach(id => wearHumanAttachment(replacement, id));
  const bones = transferPose(from, to);
  return { character: body?.character ?? null, bones, baked, attachments: attachments.length };
}
