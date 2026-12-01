import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { resolveHumanRig } from './humanRig';
import { dragIKHandle, ikHandleWorld } from './ikHandles';

function placed() {
  const scene = new THREE.Scene(), root = createRiggedPerson('#fff');
  root.position.set(1, 0, -2); root.rotation.y = 0.7; scene.add(root);
  return resolveHumanRig(root)!;
}

describe('ikHandles 人体 IK 拖拽', () => {
  it('拖手到可达位置：手到位，手掌世界朝向不变', () => {
    const rig = placed();
    const hand = rig.bones.get('rightHand')!;
    const before = hand.getWorldQuaternion(new THREE.Quaternion());
    const target = ikHandleWorld(rig, 'rightHand').add(new THREE.Vector3(0.1, 0.3, 0.15));
    expect(dragIKHandle(rig, 'rightHand', target)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'rightHand').distanceTo(target)).toBeLessThan(1e-3);
    expect(hand.getWorldQuaternion(new THREE.Quaternion()).angleTo(before)).toBeLessThan(1e-4);
  });

  it('钉住双脚后拖髋下蹲：双脚留在原地，膝盖弯曲', () => {
    const rig = placed();
    const left = ikHandleWorld(rig, 'leftFoot'), right = ikHandleWorld(rig, 'rightFoot');
    const hips = ikHandleWorld(rig, 'hips');
    dragIKHandle(rig, 'hips', hips.clone().add(new THREE.Vector3(0, -0.3, 0)), { leftFoot: left, rightFoot: right });
    expect(ikHandleWorld(rig, 'hips').y).toBeCloseTo(hips.y - 0.3, 4);
    expect(ikHandleWorld(rig, 'leftFoot').distanceTo(left)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'rightFoot').distanceTo(right)).toBeLessThan(1e-3);
  });

  it('不钉脚拖髋：整条腿跟着髋走', () => {
    const rig = placed();
    const foot = ikHandleWorld(rig, 'leftFoot');
    dragIKHandle(rig, 'hips', ikHandleWorld(rig, 'hips').add(new THREE.Vector3(0, -0.3, 0)));
    expect(ikHandleWorld(rig, 'leftFoot').y).toBeCloseTo(foot.y - 0.3, 3);
  });
});
