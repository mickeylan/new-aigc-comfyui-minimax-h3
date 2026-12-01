import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { bakeBodyProfile } from './humanBody';
import { resolveHumanRig } from './humanRig';
import { applyPairPreset, applySinglePreset, lookAt, mirrorPose, pairPosePresets, singlePosePresets, solveLimbIK } from './humanPose';

const pos = (rig: ReturnType<typeof resolveHumanRig> & object, name: string) => { rig.root.updateMatrixWorld(true); return rig.bones.get(name as never)!.getWorldPosition(new THREE.Vector3()); };
function person(height = 1.75) { const root = createRiggedPerson('#fff'); bakeBodyProfile(root, { height }); return resolveHumanRig(root)!; }

describe('humanPose 摆姿工具', () => {
  it('两段骨 IK 把手放到可达目标，骨长不变', () => {
    const rig = person();
    const lengthBefore = pos(rig, 'leftUpperArm').distanceTo(pos(rig, 'leftForeArm'));
    const target = pos(rig, 'leftUpperArm').add(new THREE.Vector3(0.1, -0.2, 0.3));
    expect(solveLimbIK(rig, 'leftArm', target)).toBeLessThan(1e-3);
    expect(pos(rig, 'leftUpperArm').distanceTo(pos(rig, 'leftForeArm'))).toBeCloseTo(lengthBefore, 5);
  });

  it('够不着时伸直不拉伸，并报告剩余距离', () => {
    const rig = person();
    expect(solveLimbIK(rig, 'rightLeg', new THREE.Vector3(0, -5, 0))).toBeGreaterThan(3);
  });

  it('所有单人预设可套用且结果有限；坐/蹲/跪降低髋部', () => {
    const rig = person();
    const standing = pos(rig, 'hips').y;
    for (const id of Object.keys(singlePosePresets) as (keyof typeof singlePosePresets)[]) {
      applySinglePreset(rig, id);
      rig.bones.forEach(b => expect(b.quaternion.toArray().every(Number.isFinite)).toBe(true));
      if (id === 'sit' || id === 'squat' || id === 'kneel') expect(pos(rig, 'hips').y).toBeLessThan(standing - 0.3);
    }
    applySinglePreset(rig, 'point');
    expect(pos(rig, 'rightHand').z).toBeGreaterThan(pos(rig, 'rightUpperArm').z + 0.4);
  });

  it('镜像把右手指向换成左手指向', () => {
    const rig = person();
    applySinglePreset(rig, 'point');
    mirrorPose(rig);
    expect(pos(rig, 'leftHand').z).toBeGreaterThan(pos(rig, 'leftUpperArm').z + 0.4);
    expect(pos(rig, 'rightHand').z).toBeLessThan(pos(rig, 'rightUpperArm').z + 0.2);
  });

  it('注视让头转向侧面目标', () => {
    const rig = person();
    const head = pos(rig, 'head');
    lookAt(rig, head.clone().add(new THREE.Vector3(2, 0, 0.2)));
    const tip = rig.root.getObjectByName('headTip')!;
    rig.root.updateMatrixWorld(true);
    expect(tip.getWorldPosition(new THREE.Vector3()).x).toBeGreaterThanOrEqual(head.x - 1e-6);
    const face = new THREE.Vector3(0, 0, 1).applyQuaternion(rig.bones.get('head')!.getWorldQuaternion(new THREE.Quaternion()));
    expect(face.x).toBeGreaterThan(0.3);
  });

  it('双人预设：B 站到 A 旁边，接触点贴合（不同身高）', () => {
    const scene = new THREE.Scene();
    for (const id of Object.keys(pairPosePresets) as (keyof typeof pairPosePresets)[]) {
      const a = person(1.8), b = person(1.55);
      scene.add(a.root, b.root);
      a.root.position.set(1, 0, -2); a.root.rotation.y = 0.7;
      const errors = applyPairPreset(a, b, id);
      expect(errors.length).toBeGreaterThan(0);
      for (const e of errors) expect(e, `${id} 接触残差`).toBeLessThan(0.03);
      expect(b.root.position.distanceTo(a.root.position)).toBeLessThan(1);
      scene.remove(a.root, b.root);
    }
  });
});
