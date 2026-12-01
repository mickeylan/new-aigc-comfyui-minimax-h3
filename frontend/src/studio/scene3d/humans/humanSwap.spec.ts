// @vitest-environment node
import { describe, it, expect } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { primarySkinnedMesh, resolveHumanRig } from './humanRig';
import { humanAttachmentIds, wearHumanAttachment } from './humanAttachments';
import { bakeBodyProfile } from './humanBody';
import { applySinglePreset } from './humanPose';
import { loadStandardHuman } from './standardHumans';
import { prepareHumanSwap } from './humanSwap';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js';

const loadFromDisk = async (url: string) => {
  const file = readFileSync(fileURLToPath(url));
  return new GLTFLoader().parseAsync(file.buffer.slice(file.byteOffset, file.byteOffset + file.byteLength) as ArrayBuffer, '');
};
const at = (root: THREE.Object3D, name: string) => resolveHumanRig(root)!.bones.get(name as never)!.getWorldPosition(new THREE.Vector3());
const height = (root: THREE.Object3D) => { root.updateMatrixWorld(true); return new THREE.Box3().setFromObject(root).getSize(new THREE.Vector3()).y; };

describe('换成标准人体', () => {
  it('沿用位置朝向、角色与体型身高，原对象不变', async () => {
    const original = createRiggedPerson('#fff');
    original.position.set(2, 0, -1); original.rotation.y = Math.PI / 2;
    original.updateMatrixWorld(true);
    bakeBodyProfile(original, { height: 1.62, build: 'slim' });
    original.userData.bodyProfile.character = '林黛玉';
    const before = original.userData.bodyProfile;
    const replacement = await loadStandardHuman('female', loadFromDisk);
    const result = prepareHumanSwap(original, replacement);
    expect(result).toMatchObject({ character: '林黛玉', baked: true });
    expect(replacement.userData.bodyProfile).toMatchObject({ character: '林黛玉', height: 1.62, build: 'slim' });
    expect(height(replacement)).toBeCloseTo(1.62, 2);
    expect(replacement.position.toArray()).toEqual([2, 0, -1]);
    // 朝向一致：两者左手都在世界 -Z 侧（转了 90°）。
    expect(at(replacement, 'leftHand').z).toBeLessThan(-1);
    expect(at(original, 'leftHand').z).toBeLessThan(-1);
    expect(original.userData.bodyProfile).toBe(before);
  });

  it('未套体型时不烘焙；坐姿迁移后髋部同样下沉、膝盖同样前伸', async () => {
    const original = createRiggedPerson('#fff');
    applySinglePreset(resolveHumanRig(original)!, 'sit');
    original.updateMatrixWorld(true);
    const replacement = await loadStandardHuman('male', loadFromDisk);
    const standingHips = (replacement.updateMatrixWorld(true), at(replacement, 'hips').y);
    const result = prepareHumanSwap(original, replacement);
    expect(result.baked).toBe(false);
    expect(replacement.userData.bodyProfile).toBeUndefined();
    expect(result.bones).toBeGreaterThanOrEqual(20);
    replacement.updateMatrixWorld(true);
    expect(at(replacement, 'hips').y).toBeLessThan(standingHips - 0.2);
    expect(at(replacement, 'leftShin').z - at(replacement, 'hips').z).toBeGreaterThan(0.25);
  });

  it('换人体时服装/道具剪影一并换上，按新身体重新量体', async () => {
    const original = createRiggedPerson('#fff');
    wearHumanAttachment(original, 'robe'); wearHumanAttachment(original, 'sword');
    const replacement = await loadStandardHuman('male', loadFromDisk);
    expect(prepareHumanSwap(original, replacement).attachments).toBe(2);
    expect(humanAttachmentIds(replacement).sort()).toEqual(['robe', 'sword']);
    const robe = replacement.getObjectByName('humanAttachment:robe') as THREE.SkinnedMesh;
    expect(robe.skeleton).toBe(primarySkinnedMesh(replacement)!.skeleton);
    expect(humanAttachmentIds(original).sort()).toEqual(['robe', 'sword']);
  });

  it('不是人体时明确报错', async () => {
    const replacement = await loadStandardHuman('male', loadFromDisk);
    expect(() => prepareHumanSwap(new THREE.Group(), replacement)).toThrow(/不是可识别的人体/);
  });
});
