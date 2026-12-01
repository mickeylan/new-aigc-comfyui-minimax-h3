import * as THREE from "three";

// 放入人体时找一个不与已有人物重叠的落点：从中心起左右交替、每步 0.8 米，
// 与任何已有人物的水平距离都不小于 clearance 才算空位。
export function freeHumanSpot(occupied: readonly THREE.Vector3[], center = new THREE.Vector3(), step = 0.8, clearance = 0.6) {
  for (let index = 0; index < 64; index += 1) {
    const offset = index === 0 ? 0 : Math.ceil(index / 2) * step * (index % 2 ? 1 : -1);
    const spot = new THREE.Vector3(center.x + offset, center.y, center.z);
    if (occupied.every((point) => Math.hypot(point.x - spot.x, point.z - spot.z) >= clearance)) return spot;
  }
  return center.clone();
}
