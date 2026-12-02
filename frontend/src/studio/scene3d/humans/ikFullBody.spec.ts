import { describe, expect, it } from 'vitest';
import * as THREE from 'three';
import { createRiggedPerson } from '../toonflow/riggedPerson';
import { resolveHumanRig, type HumanRig } from './humanRig';
import { dragIKHandle, ikHandleWorld, rotateHipsBy } from './ikHandles';

function placed(tilt?: (root: THREE.Object3D) => void) {
  const scene = new THREE.Scene(), root = createRiggedPerson('#fff');
  root.position.set(1, 0, -2); root.rotation.y = 0.7; tilt?.(root); scene.add(root);
  root.updateMatrixWorld(true);
  return resolveHumanRig(root)!;
}
const pos = (rig: HumanRig, name: Parameters<HumanRig['bones']['get']>[0]) => rig.bones.get(name)!.getWorldPosition(new THREE.Vector3());
/** 世界点 → 角色坐标（X=左，Y=上，Z=前）。 */
const local = (rig: HumanRig, world: THREE.Vector3) => rig.root.worldToLocal(world.clone());
const quat = (rig: HumanRig, name: Parameters<HumanRig['bones']['get']>[0]) => rig.bones.get(name)!.getWorldQuaternion(new THREE.Quaternion());

describe('ikHandles 全身 IK：躯干跟随', () => {
  it('手拖到臂长之外：脊柱前倾去够，比只动手臂离目标更近，双脚不动', () => {
    const armOnly = placed(), body = placed();
    const target = (rig: HumanRig) => rig.root.localToWorld(new THREE.Vector3(-0.3, 0.6, 0.75));
    const feet = [ikHandleWorld(body, 'leftFoot'), ikHandleWorld(body, 'rightFoot')];
    const spineBefore = quat(body, 'spine');
    const stiff = dragIKHandle(armOnly, 'rightHand', target(armOnly), {}, { fullBody: false });
    const reach = dragIKHandle(body, 'rightHand', target(body));
    expect(stiff).toBeGreaterThan(0.1);
    expect(reach).toBeLessThan(stiff - 0.1);
    expect(quat(body, 'spine').angleTo(spineBefore)).toBeGreaterThan(0.05);
    expect(ikHandleWorld(body, 'leftFoot').distanceTo(feet[0]!)).toBeLessThan(1e-6);
    expect(ikHandleWorld(body, 'rightFoot').distanceTo(feet[1]!)).toBeLessThan(1e-6);
  });

  it('够得着时不动脊柱', () => {
    const rig = placed(), spine = quat(rig, 'spine');
    dragIKHandle(rig, 'rightHand', ikHandleWorld(rig, 'rightHand').add(new THREE.Vector3(0, 0.1, 0)));
    expect(quat(rig, 'spine').angleTo(spine)).toBeLessThan(1e-6);
  });

  it('钉住双手后拖上身弯腰：手留在原地，脊柱有弯曲', () => {
    const rig = placed();
    const left = ikHandleWorld(rig, 'leftHand'), right = ikHandleWorld(rig, 'rightHand');
    const top = ikHandleWorld(rig, 'chest');
    const target = top.clone().add(rig.root.localToWorld(new THREE.Vector3(0, -0.15, 0.25)).sub(rig.root.localToWorld(new THREE.Vector3())));
    const residual = dragIKHandle(rig, 'chest', target, { leftHand: left, rightHand: right });
    expect(residual).toBeLessThan(top.distanceTo(target));
    expect(ikHandleWorld(rig, 'leftHand').distanceTo(left)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'rightHand').distanceTo(right)).toBeLessThan(1e-3);
  });

  it('拖头手柄：头转向目标一侧', () => {
    const rig = placed();
    const top = ikHandleWorld(rig, 'head');
    const target = rig.root.localToWorld(local(rig, top).add(new THREE.Vector3(0.25, 0, 0.1)));
    dragIKHandle(rig, 'head', target);
    expect(local(rig, ikHandleWorld(rig, 'head')).x).toBeGreaterThan(local(rig, top).x + 0.05);
  });
});

describe('ikHandles 腿与膝', () => {
  it('不钉脚拖膝：大腿指向膝手柄，小腿保持世界朝向（抬腿）', () => {
    const rig = placed();
    const shin = quat(rig, 'leftShin');
    const hip = pos(rig, 'leftThigh');
    const knee = rig.root.localToWorld(local(rig, hip).add(new THREE.Vector3(0, -0.1, 0.4)));
    dragIKHandle(rig, 'leftKnee', knee);
    const dir = ikHandleWorld(rig, 'leftKnee').sub(hip).normalize();
    expect(dir.angleTo(knee.clone().sub(hip).normalize())).toBeLessThan(1e-3);
    expect(quat(rig, 'leftShin').angleTo(shin)).toBeLessThan(1e-4);
  });

  it('钉住脚拖膝：脚不动，膝盖转向手柄一侧（内扣/外翻）', () => {
    const rig = placed();
    const left = ikHandleWorld(rig, 'leftFoot'), right = ikHandleWorld(rig, 'rightFoot');
    dragIKHandle(rig, 'hips', ikHandleWorld(rig, 'hips').add(new THREE.Vector3(0, -0.3, 0)), { leftFoot: left, rightFoot: right });
    const before = local(rig, ikHandleWorld(rig, 'leftKnee'));
    const handle = rig.root.localToWorld(before.clone().add(new THREE.Vector3(0.3, 0, 0)));
    expect(dragIKHandle(rig, 'leftKnee', handle, { leftFoot: left, rightFoot: right })).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'leftFoot').distanceTo(left)).toBeLessThan(1e-3);
    expect(local(rig, ikHandleWorld(rig, 'leftKnee')).x).toBeGreaterThan(before.x + 0.05);
  });

  it('坐凳子：钉脚后把髋往下、往后拖，双脚不动，膝盖在髋前方弯起', () => {
    const rig = placed();
    const left = ikHandleWorld(rig, 'leftFoot'), right = ikHandleWorld(rig, 'rightFoot');
    const seat = rig.root.localToWorld(local(rig, ikHandleWorld(rig, 'hips')).add(new THREE.Vector3(0, -0.4, -0.25)));
    dragIKHandle(rig, 'hips', seat, { leftFoot: left, rightFoot: right });
    expect(ikHandleWorld(rig, 'leftFoot').distanceTo(left)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'rightFoot').distanceTo(right)).toBeLessThan(1e-3);
    const hips = local(rig, ikHandleWorld(rig, 'hips'));
    for (const knee of ['leftKnee', 'rightKnee'] as const) expect(local(rig, ikHandleWorld(rig, knee)).z).toBeGreaterThan(hips.z + 0.15);
  });

  it('人物整体躺倒（仰面）后拖脚：膝盖朝身体正面（世界上方）弯，而不是朝地面', () => {
    const rig = placed(root => { root.rotation.set(-Math.PI / 2, 0, 0); });
    const hip = pos(rig, 'leftThigh');
    const foot = ikHandleWorld(rig, 'leftFoot');
    // 往髋的方向收脚 → 膝必须弯；仰卧时身体正面是世界 +Y。
    dragIKHandle(rig, 'leftFoot', foot.clone().lerp(hip, 0.35));
    const knee = ikHandleWorld(rig, 'leftKnee');
    expect(knee.y).toBeGreaterThan(Math.max(hip.y, foot.y) + 0.1);
  });

  it('身体用 FK 前倾之后拖手：肘沿用当前弯曲平面，不翻到身前', () => {
    const rig = placed();
    const elbowBefore = local(rig, ikHandleWorld(rig, 'rightElbow'));
    dragIKHandle(rig, 'rightHand', ikHandleWorld(rig, 'rightHand').add(new THREE.Vector3(0, 0.15, 0)));
    expect(local(rig, ikHandleWorld(rig, 'rightElbow')).z).toBeLessThanOrEqual(elbowBefore.z + 1e-3);
  });

  it('旋转髋部：钉住的双脚不动，上身跟着转', () => {
    const rig = placed();
    const left = ikHandleWorld(rig, 'leftFoot'), right = ikHandleWorld(rig, 'rightFoot');
    const pins = { leftFoot: left, rightFoot: right };
    // 腿完全伸直时转胯，大腿根外移后够不着钉点；先微蹲留出余量（真实操作也是屈膝转胯）。
    dragIKHandle(rig, 'hips', ikHandleWorld(rig, 'hips').add(new THREE.Vector3(0, -0.12, 0)), pins);
    const chest = ikHandleWorld(rig, 'chest'), hipsBefore = quat(rig, 'hips');
    rotateHipsBy(rig, new THREE.Quaternion().setFromAxisAngle(new THREE.Vector3(0, 1, 0), 0.5), pins);
    expect(ikHandleWorld(rig, 'leftFoot').distanceTo(left)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'rightFoot').distanceTo(right)).toBeLessThan(1e-3);
    expect(ikHandleWorld(rig, 'chest').distanceTo(chest)).toBeLessThan(0.05); // 绕竖轴转，胸口基本不移
    expect(quat(rig, 'hips').angleTo(hipsBefore)).toBeCloseTo(0.5, 3);
  });
});
