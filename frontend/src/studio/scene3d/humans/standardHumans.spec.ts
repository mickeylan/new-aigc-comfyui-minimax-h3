// @vitest-environment node
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import * as THREE from 'three';
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { resolveHumanRig, primarySkinnedMesh } from './humanRig';
import { bakeBodyProfile } from './humanBody';
import { applyHandPreset, applySinglePreset, hasFingers } from './humanPose';
import { loadStandardHuman, standardHumans, type StandardHumanId } from './standardHumans';

// 直接读仓库里的 GLB，验证导出物本身（骨架、朝向、尺寸）而不是模拟数据。
const fromDisk = async (url: string) => {
  const bytes = readFileSync(fileURLToPath(url));
  return new GLTFLoader().parseAsync(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer, '');
};
const load = (id: StandardHumanId) => loadStandardHuman(id, fromDisk);
const at = (root: THREE.Object3D, name: string) => resolveHumanRig(root)!.bones.get(name as never)!.getWorldPosition(new THREE.Vector3());
const height = (root: THREE.Object3D) => {
  const mesh = primarySkinnedMesh(root)!; mesh.geometry.computeBoundingBox();
  root.updateMatrixWorld(true);
  return new THREE.Box3().setFromObject(root).getSize(new THREE.Vector3()).y;
};

describe('标准人体（MPFB CC0）', () => {
  it.each(Object.keys(standardHumans) as StandardHumanId[])('%s：识别为 MPFB 骨架，脚踩地、面朝 +Z、左手在 +X，带手指', async id => {
    const root = await load(id);
    root.updateMatrixWorld(true);
    const rig = resolveHumanRig(root)!;
    expect(rig.kind).toBe('mpfb');
    expect(hasFingers(rig)).toBe(true);
    expect(root.userData.standardHuman).toMatchObject({ id });
    expect(new THREE.Box3().setFromObject(root).min.y).toBeCloseTo(0, 2);
    expect(at(root, 'leftToe').z).toBeGreaterThan(at(root, 'leftFoot').z);
    expect(at(root, 'leftHand').x).toBeGreaterThan(0);
    // 髋高约为身高一半：骨架关节确实贴合网格，而不是挤在原点。
    expect(at(root, 'hips').y / height(root)).toBeGreaterThan(0.45);
    expect(at(root, 'head').y / height(root)).toBeGreaterThan(0.85);
  });

  it('套体型后身高按档案改变，单人预设可用', async () => {
    const root = await load('female');
    expect(height(root)).toBeCloseTo(1.59, 1);
    bakeBodyProfile(root, { height: 1.85, build: 'strong', proportion: 'anime' });
    expect(height(root)).toBeCloseTo(1.85, 2);
    const rig = resolveHumanRig(root)!;
    applySinglePreset(rig, 'sit');
    expect(at(root, 'hips').y).toBeLessThan(0.75);
  });
});

describe('手型预设', () => {
  it('握拳把手指弯向掌心，张开恢复伸直；只动手指', async () => {
    const root = await load('male');
    const rig = resolveHumanRig(root)!;
    const palmSide = () => {
      const along = at(root, 'leftMiddle1').sub(at(root, 'leftHand')).normalize();
      const palm = at(root, 'leftPinky1').sub(at(root, 'leftIndex1')).normalize().cross(along).normalize();
      return { along: at(root, 'leftIndex3').sub(at(root, 'leftIndex1')).dot(along), palm: at(root, 'leftIndex2').sub(at(root, 'leftIndex1')).dot(palm) };
    };
    const wrist = at(root, 'leftHand');
    const open = palmSide();
    applyHandPreset(rig, 'left', 'fist');
    const fist = palmSide();
    expect(fist.palm).toBeGreaterThan(open.palm + 0.015);
    expect(fist.along).toBeLessThan(0); // 指尖卷回到指根后方
    expect(at(root, 'leftHand').distanceTo(wrist)).toBeLessThan(1e-6);
    applyHandPreset(rig, 'left', 'open');
    expect(palmSide().along).toBeGreaterThan(open.along * 0.95);
  });

  it('左右对称：双手握剑后两侧指节镜像', async () => {
    const root = await load('male');
    applyHandPreset(resolveHumanRig(root)!, 'both', 'swordHold');
    const l = at(root, 'leftIndex3'), r = at(root, 'rightIndex3');
    expect(l.x).toBeCloseTo(-r.x, 3);
    expect(l.y).toBeCloseTo(r.y, 3);
    expect(l.z).toBeCloseTo(r.z, 3);
  });

  it('没有手指骨的内置人物明确报错', () => {
    expect(() => applyHandPreset(resolveHumanRig(createRiggedPerson('#fff'))!, 'both', 'fist')).toThrow(/手指/);
  });
});
