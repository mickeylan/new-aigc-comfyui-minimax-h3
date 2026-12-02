// 人体全身 IK 拖拽：手脚（绿）、肘膝（蓝）、上身与头（橙）、髋（黄，可平移或旋转）各挂一个手柄。
// 拖手够不着时躯干与锁骨跟着前倾（全身跟随）；肘膝按当前弯曲方向弯，躺倒、弯腰后也按身体弯；
// 可钉住双脚 / 双手（拖髋坐下、转身、弯腰时钉住的手脚不离原位）。手柄是编辑器辅助物，不进参考图与导出。
import * as THREE from "three";
import { TransformControls } from "three/examples/jsm/controls/TransformControls.js";
import { boneSphereWorldRadius } from "../posing/bonePose.js";
import { resolveHumanRig, type HumanRig } from "./humanRig";
import { aimSegment, bindWorldQuats, characterToWorldDir, limbChain, setWorldQuat, solveLimbIKWithPole, type Limb } from "./humanPose";

export type EndHandle = "leftHand" | "rightHand" | "leftFoot" | "rightFoot";
export type MidHandle = "leftElbow" | "rightElbow" | "leftKnee" | "rightKnee";
export type IKHandle = "hips" | "chest" | "head" | EndHandle | MidHandle;
export type FootHandle = "leftFoot" | "rightFoot";
export type HandHandle = "leftHand" | "rightHand";
export type IKPins = Partial<Record<EndHandle, THREE.Vector3>>;
/** 旧名：钉脚是钉点的一种。 */
export type FootPins = IKPins;
export type HipsMode = "translate" | "rotate";
export interface IKDragOptions { /** 拖手够不着时躯干与锁骨跟着动（默认开）。 */ fullBody?: boolean }

export const IK_HANDLE_NAME = "__HumanIKHandle__";
export const ikHandleLabels: Record<IKHandle, string> = {
  hips: "髋部", chest: "上身", head: "头", leftHand: "左手", rightHand: "右手", leftFoot: "左脚", rightFoot: "右脚",
  leftElbow: "左肘", rightElbow: "右肘", leftKnee: "左膝", rightKnee: "右膝",
};
const handleLimb: Record<EndHandle | MidHandle, Limb> = {
  leftHand: "leftArm", rightHand: "rightArm", leftFoot: "leftLeg", rightFoot: "rightLeg",
  leftElbow: "leftArm", rightElbow: "rightArm", leftKnee: "leftLeg", rightKnee: "rightLeg",
};
const limbEnd: Record<Limb, EndHandle> = { leftArm: "leftHand", rightArm: "rightHand", leftLeg: "leftFoot", rightLeg: "rightFoot" };
const allHandles = Object.keys(ikHandleLabels) as IKHandle[];
const feet: FootHandle[] = ["leftFoot", "rightFoot"];
const hands: HandHandle[] = ["leftHand", "rightHand"];
const isMid = (handle: IKHandle): handle is MidHandle => handle.endsWith("Elbow") || handle.endsWith("Knee");
const isEnd = (handle: IKHandle): handle is EndHandle => handle.endsWith("Hand") || handle.endsWith("Foot");
const DEG = Math.PI / 180;
const v3 = (x = 0, y = 0, z = 0) => new THREE.Vector3(x, y, z);
const worldPos = (n: THREE.Object3D) => n.getWorldPosition(v3());
const worldQuat = (n: THREE.Object3D) => n.getWorldQuaternion(new THREE.Quaternion());

/** 骨相对绑定姿势的世界旋转增量；没有绑定信息时退回人物整体朝向。 */
function bodyDelta(rig: HumanRig, bone: THREE.Bone, bind: Map<THREE.Bone, THREE.Quaternion>) {
  const rest = bind.get(bone);
  return rest ? worldQuat(bone).multiply(rest.clone().invert()) : new THREE.Quaternion();
}
/** 角色坐标里的方向，按某根骨（髋/胸/头）当前相对绑定的转动换算到世界：人躺倒、弯腰后方向随身体走。 */
function bodyDir(rig: HumanRig, bone: THREE.Bone, local: THREE.Vector3, bind = bindWorldQuats(rig)) {
  return characterToWorldDir(rig, local).applyQuaternion(bodyDelta(rig, bone, bind)).normalize();
}

/** 肘/膝朝向：沿用当前弯曲平面；肢体几乎伸直时按身体朝向取默认（肘向后下、膝向前）。 */
function bendPole(rig: HumanRig, limb: Limb) {
  const [upper, lower, end] = limbChain(rig, limb);
  rig.root.updateMatrixWorld(true);
  const a = worldPos(upper), b = worldPos(lower), c = worldPos(end);
  const axis = c.clone().sub(a);
  if (axis.lengthSq() > 1e-10) axis.normalize();
  const offset = b.clone().sub(a);
  offset.addScaledVector(axis, -offset.dot(axis));
  if (offset.length() > 0.08 * a.distanceTo(b)) return offset.normalize();
  const arm = limb.endsWith("Arm");
  const frame = arm ? rig.bones.get("upperChest") ?? rig.bones.get("chest") ?? rig.bones.get("spine")! : rig.bones.get("hips")!;
  return bodyDir(rig, frame, arm ? v3(0, -0.3, -1) : v3(0, 0, 1));
}

function solveKeepingEnd(rig: HumanRig, limb: Limb, target: THREE.Vector3, pole = bendPole(rig, limb)) {
  // 末端（手掌/脚掌）保持世界朝向：拖手不扭腕，钉脚不翻脚。
  const end = limbChain(rig, limb)[2];
  const keep = worldQuat(end);
  const residual = solveLimbIKWithPole(rig, limb, target, pole);
  setWorldQuat(end, keep);
  return residual;
}

// ---------- 躯干 / 头：带限位的 CCD ----------
interface CcdLink { bone: THREE.Bone; weight: number; step: number; limit: number }
function bindLocal(bone: THREE.Bone, bind: Map<THREE.Bone, THREE.Quaternion>) {
  const own = bind.get(bone);
  if (!own) return null;
  const parent = bone.parent;
  const parentWorld = (parent && bind.get(parent as THREE.Bone)) ?? (parent ? worldQuat(parent) : new THREE.Quaternion());
  return parentWorld.clone().invert().multiply(own);
}
/**
 * 一轮 CCD：每节骨把末端往目标转一小步（权重 × 单步上限），并限制它离绑定姿势的角度不超过 limit；
 * 之前用 FK 摆得更弯的骨不会被拉回，只是不再继续变弯。
 */
function ccdStep(links: CcdLink[], effector: () => THREE.Vector3, target: THREE.Vector3, bind: Map<THREE.Bone, THREE.Quaternion>) {
  for (const { bone, weight, step, limit } of links) {
    const rest = bindLocal(bone, bind);
    const before = rest ? bone.quaternion.angleTo(rest) : 0;
    const pivot = worldPos(bone);
    const from = effector().sub(pivot), to = target.clone().sub(pivot);
    if (from.lengthSq() < 1e-10 || to.lengthSq() < 1e-10) continue;
    const turn = new THREE.Quaternion().setFromUnitVectors(from.normalize(), to.normalize());
    const angle = 2 * Math.acos(Math.min(1, Math.abs(turn.w)));
    if (angle < 1e-6) continue;
    setWorldQuat(bone, new THREE.Quaternion().slerp(turn, Math.min(weight, step / angle)).multiply(worldQuat(bone)));
    if (rest) {
      const after = bone.quaternion.angleTo(rest), allowed = Math.max(limit, before);
      if (after > allowed) { bone.quaternion.copy(rest.clone().slerp(bone.quaternion, allowed / after)); bone.updateWorldMatrix(false, true); }
    }
  }
}
function isAncestor(ancestor: THREE.Object3D, node: THREE.Object3D) {
  for (let p = node.parent; p; p = p.parent) if (p === ancestor) return true;
  return false;
}
/** 末端骨上方的脊柱节（靠近末端的在前），髋不在内。 */
function spineBones(rig: HumanRig, effector: THREE.Bone) {
  return (["upperChest", "chest", "spine"] as const).map(name => rig.bones.get(name)).filter((bone): bone is THREE.Bone => !!bone && isAncestor(bone, effector));
}

function chestTop(rig: HumanRig) { return rig.bones.get("neck") ?? rig.bones.get("head")!; }
/** 头顶点：头骨沿“头的上方”（随头转动）伸出约一个颈长。 */
function headTop(rig: HumanRig, bind = bindWorldQuats(rig)) {
  const head = rig.bones.get("head")!, neck = rig.bones.get("neck");
  const length = neck ? Math.max(worldPos(neck).distanceTo(worldPos(head)), 1e-3) : 0.1;
  return worldPos(head).addScaledVector(bodyDir(rig, head, v3(0, 1, 0), bind), length * 1.6);
}

/** 拖手：先两段骨 IK；够不着时锁骨与脊柱逐步前倾再解，直到够到或到限位。 */
function reachWithBody(rig: HumanRig, limb: Limb, target: THREE.Vector3) {
  let residual = solveKeepingEnd(rig, limb, target);
  if (residual < 1e-3) return residual;
  const side = limb.startsWith("left") ? "left" : "right";
  const hand = rig.bones.get(`${side}Hand`)!;
  const bind = bindWorldQuats(rig);
  const links: CcdLink[] = [];
  const clavicle = rig.bones.get(`${side}Clavicle`);
  if (clavicle && isAncestor(clavicle, hand)) links.push({ bone: clavicle, weight: 0.3, step: 6 * DEG, limit: 25 * DEG });
  for (const bone of spineBones(rig, hand)) links.push({ bone, weight: 0.35, step: 5 * DEG, limit: 30 * DEG });
  for (let i = 0; i < 12 && residual > 1e-3 && links.length; i++) {
    ccdStep(links, () => worldPos(hand), target, bind);
    residual = solveKeepingEnd(rig, limb, target);
  }
  return residual;
}

function bendChest(rig: HumanRig, target: THREE.Vector3) {
  const top = chestTop(rig), bind = bindWorldQuats(rig);
  const links = spineBones(rig, top).map(bone => ({ bone, weight: 0.5, step: 12 * DEG, limit: 75 * DEG }));
  for (let i = 0; i < 8; i++) ccdStep(links, () => worldPos(top), target, bind);
  return worldPos(top).distanceTo(target);
}

function turnHead(rig: HumanRig, target: THREE.Vector3) {
  const bind = bindWorldQuats(rig), head = rig.bones.get("head")!, neck = rig.bones.get("neck");
  const links: CcdLink[] = [{ bone: head, weight: 0.6, step: 15 * DEG, limit: 70 * DEG }];
  if (neck) links.push({ bone: neck, weight: 0.4, step: 10 * DEG, limit: 45 * DEG });
  for (let i = 0; i < 6; i++) ccdStep(links, () => headTop(rig, bind), target, bind);
  return headTop(rig, bind).distanceTo(target);
}

/**
 * 拖肘/膝：末端钉住时绕肩-腕（髋-踝）轴转肘膝，手脚不动；
 * 没钉住时上臂/大腿指向手柄，前臂/小腿保持世界朝向（抬大腿坐下、抬手肘都靠它）。
 */
function dragMid(rig: HumanRig, handle: MidHandle, world: THREE.Vector3, pins: IKPins) {
  const limb = handleLimb[handle];
  const [upper, lower, end] = limbChain(rig, limb);
  const pin = pins[limbEnd[limb]];
  if (pin) {
    const a = worldPos(upper), axis = pin.clone().sub(a).normalize();
    const pole = world.clone().sub(a);
    pole.addScaledVector(axis, -pole.dot(axis));
    if (pole.lengthSq() > 1e-10) solveKeepingEnd(rig, limb, pin, pole);
    return worldPos(end).distanceTo(pin);
  }
  const keep = worldQuat(lower);
  aimSegment(upper, lower, world.clone().sub(worldPos(upper)));
  setWorldQuat(lower, keep);
  return 0;
}

/** 钉住的手脚重新解回钉点（先脚后手：脊柱动过之后手还要跟上）。 */
function settlePins(rig: HumanRig, pins: IKPins, except?: IKHandle) {
  for (const end of [...feet, ...hands]) {
    const pin = pins[end];
    if (pin && end !== except) solveKeepingEnd(rig, handleLimb[end], pin);
  }
}

export function ikHandleWorld(rig: HumanRig, handle: IKHandle) {
  rig.root.updateMatrixWorld(true);
  if (handle === "chest") return worldPos(chestTop(rig));
  if (handle === "head") return headTop(rig);
  if (isMid(handle)) return worldPos(limbChain(rig, handleLimb[handle])[1]);
  return worldPos(rig.bones.get(handle)!);
}

/**
 * 把一个手柄移到世界坐标 world：手脚解 IK（手够不着时全身跟随），肘膝转向，上身/头弯向目标，髋部整体平移；
 * 钉住的手脚随后重新解 IK 回到钉点。返回被拖部位与目标的剩余距离（髋部恒为 0）。
 */
export function dragIKHandle(rig: HumanRig, handle: IKHandle, world: THREE.Vector3, pins: IKPins = {}, options: IKDragOptions = {}) {
  let residual = 0;
  if (handle === "hips") {
    const hips = rig.bones.get("hips")!;
    hips.parent!.updateWorldMatrix(true, false);
    hips.position.copy(hips.parent!.worldToLocal(world.clone()));
    rig.root.updateMatrixWorld(true);
  } else if (handle === "chest") residual = bendChest(rig, world);
  else if (handle === "head") residual = turnHead(rig, world);
  else if (isMid(handle)) residual = dragMid(rig, handle, world, pins);
  else {
    const limb = handleLimb[handle];
    residual = (options.fullBody ?? true) && limb.endsWith("Arm") ? reachWithBody(rig, limb, world) : solveKeepingEnd(rig, limb, world);
  }
  settlePins(rig, pins, handle);
  return residual;
}

/** 髋部绕自身转动 delta（世界旋转增量）：整个上身与双腿跟着转，钉住的手脚随后解回钉点。 */
export function rotateHipsBy(rig: HumanRig, delta: THREE.Quaternion, pins: IKPins = {}) {
  const hips = rig.bones.get("hips")!;
  setWorldQuat(hips, delta.clone().multiply(worldQuat(hips)));
  rig.root.updateMatrixWorld(true);
  settlePins(rig, pins);
}

export interface HumanIKHelperOptions {
  camera: THREE.Camera;
  domElement: HTMLElement;
  scene: THREE.Scene;
  /** 拖动开始/结束：外部暂停轨道控制并记录历史。 */
  onDragChange: (dragging: boolean) => void;
  /** 拖动中姿势变化（用于刷新 FK 红球等）。 */
  onChange?: () => void;
}

const handleColor = (handle: IKHandle) => handle === "hips" ? 0xf5c542 : handle === "chest" || handle === "head" ? 0xfb923c : isMid(handle) ? 0x38bdf8 : 0x34d399;

export class HumanIKHelper {
  private readonly scene: THREE.Scene;
  private readonly controls: TransformControls;
  private readonly raycaster = new THREE.Raycaster();
  private readonly markers = new Map<IKHandle, THREE.Mesh>();
  private readonly lastHipsQuat = new THREE.Quaternion();
  private rig: HumanRig | null = null;
  private active: IKHandle | null = null;
  private pins: IKPins = {};
  private hipsMode: HipsMode = "translate";
  private fullBodyOn = true;
  private helperAdded = false;

  constructor({ camera, domElement, scene, onDragChange, onChange }: HumanIKHelperOptions) {
    this.scene = scene;
    this.controls = new TransformControls(camera, domElement);
    this.controls.setMode("translate");
    this.controls.setSpace("world");
    this.controls.setSize(0.6);
    this.controls.getHelper().userData.poseEditorHelper = true;
    this.controls.addEventListener("dragging-changed", event => {
      const dragging = Boolean((event as { value?: boolean }).value);
      onDragChange(dragging);
      if (!dragging) this.refresh();
    });
    this.controls.addEventListener("objectChange", () => {
      const rig = this.rig, handle = this.active, marker = handle && this.markers.get(handle);
      if (!rig || !handle || !marker) return;
      if (handle === "hips" && this.hipsMode === "rotate") {
        const delta = marker.quaternion.clone().multiply(this.lastHipsQuat.clone().invert());
        this.lastHipsQuat.copy(marker.quaternion);
        rotateHipsBy(rig, delta, this.pins);
      } else {
        const world = marker.getWorldPosition(new THREE.Vector3());
        dragIKHandle(rig, handle, world, this.pins, { fullBody: this.fullBodyOn });
        if (isEnd(handle) && this.pins[handle]) this.pins[handle] = world.clone();
      }
      this.placeMarkers(handle);
      onChange?.();
    });
  }

  /** 切换到某个人物；不是可识别的人体骨架时返回 false。 */
  setTarget(root: THREE.Object3D) {
    this.clear();
    const rig = resolveHumanRig(root);
    if (!rig) return false;
    this.rig = rig;
    const geometry = new THREE.SphereGeometry(1, 16, 12);
    for (const handle of allHandles) {
      const marker = new THREE.Mesh(geometry, new THREE.MeshBasicMaterial({ color: handleColor(handle), depthTest: false, transparent: true }));
      marker.name = IK_HANDLE_NAME;
      marker.userData.poseEditorHelper = true;
      marker.userData.ikHandle = handle;
      marker.renderOrder = 1000;
      this.scene.add(marker);
      this.markers.set(handle, marker);
    }
    this.placeMarkers();
    this.updateCameraScale();
    return true;
  }

  /** 点中手柄则吸上 gizmo（髋部旋转模式下是旋转 gizmo）并返回手柄名；没点中收起 gizmo 返回 null。 */
  handleClick(ndc: THREE.Vector2): IKHandle | null {
    if (!this.markers.size) return null;
    this.raycaster.setFromCamera(ndc, this.controls.camera as THREE.Camera);
    const hit = this.raycaster.intersectObjects([...this.markers.values()], false)[0];
    const handle = hit?.object.userData.ikHandle as IKHandle | undefined;
    if (!handle) { this.detach(); return null; }
    this.active = handle;
    this.applyGizmoMode();
    this.controls.attach(this.markers.get(handle)!);
    if (!this.helperAdded) { this.scene.add(this.controls.getHelper()); this.helperAdded = true; }
    this.markers.forEach((marker, key) => { (marker.material as THREE.MeshBasicMaterial).opacity = key === handle ? 1 : 0.45; });
    return handle;
  }

  /** 钉住/松开双脚：钉住时记录当前脚的世界位置；双手的钉点不受影响。 */
  setFeetPinned(pinned: boolean) { this.setPinned(feet, pinned); }
  /** 钉住/松开双手（扶桌、撑地、搭膝）。 */
  setHandsPinned(pinned: boolean) { this.setPinned(hands, pinned); }
  get feetPinned() { return Boolean(this.pins.leftFoot || this.pins.rightFoot); }
  get handsPinned() { return Boolean(this.pins.leftHand || this.pins.rightHand); }
  /** 拖手够不着时躯干是否跟着动。 */
  setFullBody(on: boolean) { this.fullBodyOn = on; }
  get fullBody() { return this.fullBodyOn; }
  /** 黄球（髋部）平移还是旋转。 */
  setHipsMode(mode: HipsMode) { this.hipsMode = mode; if (this.active === "hips") this.applyGizmoMode(); }
  get activeHandle() { return this.active; }

  /** 姿势被别处改动（预设、撤销、FK）后，让手柄回到骨骼上。 */
  refresh() { this.placeMarkers(); if (this.active === "hips" && this.hipsMode === "rotate") this.applyGizmoMode(); }

  updateCameraScale() {
    const camera = this.controls.camera as THREE.PerspectiveCamera | undefined;
    if (!camera) return;
    this.markers.forEach((marker, handle) => marker.scale.setScalar(boneSphereWorldRadius(camera.position.distanceTo(marker.position)) * (isMid(handle) ? 1.05 : 1.3)));
  }

  private setPinned(ends: EndHandle[], pinned: boolean) {
    for (const end of ends) {
      if (pinned && this.rig) this.pins[end] = ikHandleWorld(this.rig, end);
      else delete this.pins[end];
    }
  }

  private applyGizmoMode() {
    const marker = this.active && this.markers.get(this.active);
    if (!marker || !this.rig) return;
    if (this.active === "hips" && this.hipsMode === "rotate") {
      this.controls.setMode("rotate");
      this.controls.setSpace("local");
      marker.quaternion.copy(worldQuat(this.rig.bones.get("hips")!));
      this.lastHipsQuat.copy(marker.quaternion);
    } else {
      this.controls.setMode("translate");
      this.controls.setSpace("world");
      marker.quaternion.identity();
    }
    marker.updateMatrixWorld(true);
  }

  private placeMarkers(except?: IKHandle) {
    const rig = this.rig;
    if (!rig) return;
    this.markers.forEach((marker, handle) => { if (handle !== except) marker.position.copy(ikHandleWorld(rig, handle)); marker.updateMatrixWorld(true); });
  }

  private detach() {
    this.controls.detach();
    this.active = null;
    if (this.helperAdded) { this.scene.remove(this.controls.getHelper()); this.helperAdded = false; }
    this.markers.forEach(marker => { (marker.material as THREE.MeshBasicMaterial).opacity = 1; });
  }

  clear() {
    this.detach();
    const geometries = new Set<THREE.BufferGeometry>();
    this.markers.forEach(marker => { geometries.add(marker.geometry); (marker.material as THREE.Material).dispose(); marker.removeFromParent(); });
    geometries.forEach(geometry => geometry.dispose());
    this.markers.clear();
    this.rig = null;
    this.pins = {};
  }

  dispose() {
    this.clear();
    this.controls.dispose();
  }
}
