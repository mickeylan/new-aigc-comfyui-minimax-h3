// @vitest-environment node
import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { clonePosedContent } from '../posing/poseExport';
import { resolveHumanRig, primarySkinnedMesh } from './humanRig';
import { bakeBodyProfile } from './humanBody';
import { loadStandardHuman } from './standardHumans';
import { applySinglePreset, characterToWorldPoint, solveLimbIK } from './humanPose';
import { humanAttachmentIds, refitHumanAttachments, toggleHumanAttachment, wearHumanAttachment } from './humanAttachments';

const loadFromDisk = async (url: string) => {
  const file = readFileSync(fileURLToPath(url));
  return new GLTFLoader().parseAsync(file.buffer.slice(file.byteOffset, file.byteOffset + file.byteLength) as ArrayBuffer, '');
};
const part = (root: THREE.Object3D, id: string) => root.getObjectByName(`humanAttachment:${id}`) as THREE.SkinnedMesh;
// 蒙皮后的世界包围盒（随当前姿势）。
const skinnedBox = (mesh: THREE.SkinnedMesh) => {
  let top: THREE.Object3D = mesh; while (top.parent) top = top.parent;
  top.updateMatrixWorld(true); mesh.skeleton.update();
  const box = new THREE.Box3(), v = new THREE.Vector3();
  const position = mesh.geometry.getAttribute('position');
  for (let i = 0; i < position.count; i++) box.expandByPoint(mesh.applyBoneTransform(i, v.fromBufferAttribute(position, i)).applyMatrix4(mesh.matrixWorld));
  return box;
};
const at = (root: THREE.Object3D, name: string) => resolveHumanRig(root)!.bones.get(name as never)!.getWorldPosition(new THREE.Vector3());

describe('服装/道具剪影', () => {
  it('长袍罩住躯干到脚踝，与人物共用骨架，抬腿时跟着动', async () => {
    const human = await loadStandardHuman('male', loadFromDisk);
    expect(wearHumanAttachment(human, 'robe')).toBe(true);
    const robe = part(human, 'robe');
    expect(robe.skeleton).toBe(primarySkinnedMesh(human)!.skeleton);
    expect(primarySkinnedMesh(human)).not.toBe(robe);
    const box = skinnedBox(robe);
    expect(box.min.y).toBeLessThan(0.12);
    expect(box.max.y).toBeGreaterThan(at(human, 'hips').y);
    expect(box.max.y).toBeLessThan(at(human, 'head').y);
    const bodyWidth = new THREE.Box3().setFromObject(primarySkinnedMesh(human)!, true);
    expect(box.max.z).toBeGreaterThan(0); expect(box.min.z).toBeLessThan(0);
    expect(box.max.x - box.min.x).toBeLessThan(bodyWidth.max.x - bodyWidth.min.x);
    // 坐下：大腿向前横放，袍子最前点跟着前移。
    const before = skinnedBox(robe).max.z;
    applySinglePreset(resolveHumanRig(human)!, 'sit');
    expect(skinnedBox(robe).max.z).toBeGreaterThan(before + 0.2);
    expect(resolveHumanRig(human)).not.toBeNull();
  });

  it('剑跟随右手；道具只拿一件，再点一次放下', async () => {
    const human = await loadStandardHuman('female', loadFromDisk);
    wearHumanAttachment(human, 'sword');
    const tip = () => { const box = skinnedBox(part(human, humanAttachmentIds(human)[0]!)); return box.getCenter(new THREE.Vector3()); };
    const resting = tip();
    expect(resting.x).toBeLessThan(0); // 右手在角色右侧（-X）
    const rig = resolveHumanRig(human)!;
    solveLimbIK(rig, 'rightArm', characterToWorldPoint(rig, new THREE.Vector3(-0.2, 1.3, 0.5)));
    expect(tip().distanceTo(resting)).toBeGreaterThan(0.2);
    wearHumanAttachment(human, 'spear');
    expect(humanAttachmentIds(human)).toEqual(['spear']);
    wearHumanAttachment(human, 'cape'); wearHumanAttachment(human, 'hat');
    expect(humanAttachmentIds(human).sort()).toEqual(['cape', 'hat', 'spear']);
    expect(wearHumanAttachment(human, 'hat')).toBe(false);
    expect(toggleHumanAttachment(human, 'spear')).toBe(false);
    expect(humanAttachmentIds(human).sort()).toEqual(['cape', 'hat']);
  });

  it('斗笠戴在头顶，披风挂在背后', async () => {
    const human = await loadStandardHuman('male', loadFromDisk);
    wearHumanAttachment(human, 'hat'); wearHumanAttachment(human, 'cape');
    const hat = skinnedBox(part(human, 'hat')), cape = skinnedBox(part(human, 'cape'));
    const head = new THREE.Box3().setFromObject(primarySkinnedMesh(human)!, true).max.y;
    expect(hat.max.y).toBeGreaterThan(head);
    expect(hat.min.y).toBeLessThan(head);
    expect(hat.max.x - hat.min.x).toBeGreaterThan(0.45);
    // 两侧会包到肩上，整体在身后。
    expect(cape.getCenter(new THREE.Vector3()).z).toBeLessThan(-0.05);
    expect(cape.max.y).toBeGreaterThan(at(human, 'hips').y + 0.3);
  });

  it('内置骨骼人物同样可穿；体型重新烘焙后剪影按新身高重做', () => {
    const person = createRiggedPerson('#fff');
    wearHumanAttachment(person, 'robe');
    const copy = clonePosedContent(person); // 克隆后剪影与身体各有一份骨架对象
    bakeBodyProfile(copy, { height: 2.1 }); // 烘焙内部会先摘下剪影、烘焙后重新量体
    expect(() => refitHumanAttachments(copy, () => bakeBodyProfile(copy, { height: 1.5 }))).toThrow(/已应用过/);
    expect(humanAttachmentIds(copy)).toEqual(['robe']);
    const robe = part(copy, 'robe');
    expect(robe.skeleton).toBe(primarySkinnedMesh(copy)!.skeleton);
    expect(skinnedBox(robe).max.y).toBeGreaterThan(at(copy, 'hips').y);
    expect(skinnedBox(robe).max.y).toBeGreaterThan(skinnedBox(part(person, 'robe')).max.y + 0.1);
  });

  it('不是人体时明确报错', () => {
    expect(() => wearHumanAttachment(new THREE.Group(), 'robe')).toThrow(/不是可识别的人体/);
  });
});
