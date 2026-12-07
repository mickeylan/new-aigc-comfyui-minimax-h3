import * as THREE from "three";
import { describe, expect, it } from "vitest";
import {
  annotatedOutputPath,
  cameraParams,
  detectSheetViews,
  fitView,
  placementIoU,
  projectionCameras,
  projectionMeshOf,
  rasterizeSilhouette,
  type Mask,
  type RgbaImage,
} from "./multiViewProjection";

// 一个以原点为中心、宽 0.4 高 1.0 厚 0.2 的长方体（12 个三角形）。
function box(): { positions: number[]; indices: number[] } {
  const [x, y, z] = [0.2, 0.5, 0.1];
  const positions = [
    -x, -y, -z, x, -y, -z, x, y, -z, -x, y, -z,
    -x, -y, z, x, -y, z, x, y, z, -x, y, z,
  ];
  const indices = [0, 1, 2, 0, 2, 3, 4, 6, 5, 4, 7, 6, 0, 4, 5, 0, 5, 1, 3, 2, 6, 3, 6, 7, 0, 3, 7, 0, 7, 4, 1, 5, 6, 1, 6, 2];
  return { positions, indices };
}

function bounds(mask: Mask) {
  let x0 = Infinity, x1 = -1, y0 = Infinity, y1 = -1, count = 0;
  for (let y = 0; y < mask.height; y++) for (let x = 0; x < mask.width; x++) if (mask.data[y * mask.width + x]) {
    count++; x0 = Math.min(x0, x); x1 = Math.max(x1, x); y0 = Math.min(y0, y); y1 = Math.max(y1, y);
  }
  return { x0, x1, y0, y1, count };
}

function sheet(width: number, height: number, figures: { x: number; y: number; w: number; h: number }[]): RgbaImage {
  const data = new Uint8ClampedArray(width * height * 4).fill(255);
  for (const f of figures) for (let y = f.y; y < f.y + f.h; y++) for (let x = f.x; x < f.x + f.w; x++) {
    const i = (y * width + x) * 4;
    data[i] = 180; data[i + 1] = 20; data[i + 2] = 30;
  }
  return { width, height, data };
}

describe("multiViewProjection", () => {
  it("places three orthographic cameras with the ComfyUI basis and framing", () => {
    const cameras = projectionCameras({ min: [-0.2, -0.5, -0.1], max: [0.2, 0.5, 0.1] });
    expect(cameras.map(c => c.view)).toEqual(["front", "side", "back"]);
    const [front, side, back] = cameras;
    expect(front.orthoHalf).toBeCloseTo(0.55);
    // ortho_half = |target - eye| · tan(fov/2) 与 ComfyUI _mesh_view_camera 一致
    expect(front.eye[2] * Math.tan(17.5 * Math.PI / 180)).toBeCloseTo(front.orthoHalf);
    expect(side.eye[0]).toBeLessThan(0);
    expect(side.right).toEqual([0, 0, 1]);
    expect(back.eye[2]).toBeLessThan(0);
    expect(back.right).toEqual([-1, 0, 0]);
    const params = cameraParams(cameras);
    expect(Object.keys(params).sort()).toEqual(["back_x", "back_y", "back_z", "front_x", "front_y", "front_z", "side_x", "side_y", "side_z", "target_x", "target_y", "target_z"]);
  });

  it("rasterizes the front and side silhouettes at the projected size", () => {
    const { positions, indices } = box();
    const [front, side] = projectionCameras({ min: [-0.2, -0.5, -0.1], max: [0.2, 0.5, 0.1] });
    const f = bounds(rasterizeSilhouette(positions, indices, front, 110));
    // 110 px 覆盖 2·0.55 = 1.1 单位：宽 0.4 → 40 px，高 1.0 → 100 px
    expect(f.x1 - f.x0 + 1).toBeGreaterThanOrEqual(40);
    expect(f.x1 - f.x0 + 1).toBeLessThanOrEqual(42);
    expect(f.y1 - f.y0 + 1).toBeGreaterThanOrEqual(100);
    expect(f.y1 - f.y0 + 1).toBeLessThanOrEqual(102);
    const s = bounds(rasterizeSilhouette(positions, indices, side, 110));
    expect(s.x1 - s.x0 + 1).toBeLessThanOrEqual(22);
    expect(s.count).toBeLessThan(f.count);
  });

  it("splits a four-panel sheet into front, side and back, cutting the close-up off the front panel", () => {
    // 特写(0–219) 与正面(222–319) 中间只隔 2px，侧面与背面各自独立
    const image = sheet(600, 200, [
      { x: 10, y: 20, w: 210, h: 120 },
      { x: 222, y: 10, w: 98, h: 180 },
      { x: 360, y: 10, w: 60, h: 180 },
      { x: 470, y: 10, w: 100, h: 180 },
    ]);
    const views = detectSheetViews(image);
    expect(views).not.toBeNull();
    expect(views!.side).toMatchObject({ x: 360, width: 60 });
    expect(views!.back).toMatchObject({ x: 470, width: 100 });
    expect(views!.front.x).toBeGreaterThanOrEqual(200);
    expect(views!.front.x + views!.front.width).toBe(320);
  });

  it("returns null when fewer than three figures are found", () => {
    expect(detectSheetViews(sheet(300, 100, [{ x: 10, y: 10, w: 60, h: 80 }, { x: 150, y: 10, w: 60, h: 80 }]))).toBeNull();
  });

  it("fits a scaled and shifted figure onto the silhouette", () => {
    const { positions, indices } = box();
    const [front] = projectionCameras({ min: [-0.2, -0.5, -0.1], max: [0.2, 0.5, 0.1] });
    const silhouette = rasterizeSilhouette(positions, indices, front, 128);
    // 设定图里的人物：38×95 的块，偏在格子左上
    const source: Mask = { width: 80, height: 120, data: new Uint8Array(80 * 120) };
    for (let y = 5; y < 100; y++) for (let x = 6; x < 44; x++) source.data[y * 80 + x] = 1;
    const fit = fitView(silhouette, source)!;
    expect(fit.iou).toBeGreaterThan(0.9);
    expect(fit.mirror).toBe(false);
    const naive = placementIoU(silhouette, source, { scale: 1, dx: 0, dy: 0, mirror: false });
    expect(naive).toBeLessThan(fit.iou);
  });

  it("chooses the mirrored placement when the side figure faces the other way", () => {
    // 剪影：右半边更宽的 L 形；源图是它的水平镜像
    const n = 64;
    const silhouette: Mask = { width: n, height: n, data: new Uint8Array(n * n) };
    for (let y = 10; y < 54; y++) for (let x = 28; x < 36; x++) silhouette.data[y * n + x] = 1;
    for (let y = 40; y < 54; y++) for (let x = 36; x < 48; x++) silhouette.data[y * n + x] = 1;
    const source: Mask = { width: n, height: n, data: new Uint8Array(n * n) };
    for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) source.data[y * n + x] = silhouette.data[y * n + (n - 1 - x)];
    expect(fitView(silhouette, source, true)!.mirror).toBe(true);
    expect(fitView(silhouette, source, true)!.iou).toBeGreaterThan(fitView(silhouette, source, false)!.iou);
  });

  it("returns null for an empty silhouette or empty figure", () => {
    const empty: Mask = { width: 8, height: 8, data: new Uint8Array(64) };
    const full: Mask = { width: 8, height: 8, data: new Uint8Array(64).fill(1) };
    expect(fitView(empty, full)).toBeNull();
    expect(fitView(full, empty)).toBeNull();
  });

  it("reads mesh geometry in the GLB root frame, ignoring the normalizing parent transform", () => {
    const root = new THREE.Group();
    const child = new THREE.Mesh(new THREE.BoxGeometry(0.4, 1, 0.2));
    child.position.set(0, 0.5, 0);
    root.add(child);
    const parent = new THREE.Group();
    parent.scale.setScalar(2);
    parent.position.set(3, 0, 0);
    parent.add(root);
    const mesh = projectionMeshOf(root)!;
    expect(mesh.box.min[0]).toBeCloseTo(-0.2);
    expect(mesh.box.max[1]).toBeCloseTo(1);
    expect(mesh.box.min[1]).toBeCloseTo(0);
    expect(mesh.indices.length).toBe(36);
    expect(projectionMeshOf(new THREE.Group())).toBeNull();
  });

  it("annotates only safe GLB output paths for Load3DAdvanced", () => {
    expect(annotatedOutputPath({ filename: "abc_00001_.glb", subfolder: "3d" })).toBe("3d/abc_00001_.glb [output]");
    expect(annotatedOutputPath({ filename: "abc.glb" })).toBe("abc.glb [output]");
    expect(annotatedOutputPath({ filename: "preview.png", subfolder: "3d" })).toBeNull();
    expect(annotatedOutputPath({ filename: "x.glb", subfolder: "../secret" })).toBeNull();
    expect(annotatedOutputPath({})).toBeNull();
  });
});
