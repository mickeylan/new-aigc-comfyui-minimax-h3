/**
 * 设定图三视角投影（ADR-0054）：把角色设定图的正/侧/背全身格对齐到 TRELLIS.2 网格的正交剪影上，
 * 交给 ComfyUI 的 BakeTextureFromViews 投影进 UV 贴图。这里全是纯函数：相机约定、剪影光栅化、
 * 设定图分格与剪影 IoU 拟合，便于单测；画布合成与上传在面板里做。
 *
 * 相机约定与 ComfyUI mesh_postprocess 的正交相机一致：ortho_half = |target - eye| · tan(fov/2) / zoom，
 * 像素中心 gx = (i + 0.5) / N · 2 - 1，第 0 行在 +up。
 */

import * as THREE from "three";

export type ViewName = "front" | "side" | "back";
export const VIEW_NAMES: readonly ViewName[] = ["front", "side", "back"];
export const VIEW_LABELS: Record<ViewName, string> = { front: "正面", side: "侧面", back: "背面" };

/** 模板里 CreateCameraInfo 写死的 fov；距离按它反推，使正交半高等于 orthoHalf。 */
export const PROJECTION_FOV = 35;
/** 上传给 ComfyUI 的视图边长；相机像素映射与分辨率无关，只要是正方形。 */
export const VIEW_SIZE = 1024;

type Vec3 = [number, number, number];

export interface ProjectionCamera {
  view: ViewName;
  eye: Vec3;
  target: Vec3;
  right: Vec3;
  up: Vec3;
  orthoHalf: number;
}

export interface MeshBox { min: Vec3; max: Vec3 }

/** 三台正交相机：正面在 +Z、侧面在 -X（角色朝画面右）、背面在 -Z，都看向包围盒中心。 */
export function projectionCameras(box: MeshBox): ProjectionCamera[] {
  const c: Vec3 = [0, 1, 2].map(i => (box.min[i] + box.max[i]) / 2) as Vec3;
  const extent = Math.max(...[0, 1, 2].map(i => box.max[i] - box.min[i]), 1e-6);
  const orthoHalf = extent * 0.55;
  const d = orthoHalf / Math.tan((PROJECTION_FOV / 2) * Math.PI / 180);
  const up: Vec3 = [0, 1, 0];
  return [
    { view: "front", eye: [c[0], c[1], c[2] + d], target: c, right: [1, 0, 0], up, orthoHalf },
    { view: "side", eye: [c[0] - d, c[1], c[2]], target: c, right: [0, 0, 1], up, orthoHalf },
    { view: "back", eye: [c[0], c[1], c[2] - d], target: c, right: [-1, 0, 0], up, orthoHalf },
  ];
}

/** 烘焙模板的相机参数：位置与目标逐分量传入，模板里不做算术。 */
export function cameraParams(cameras: ProjectionCamera[]): Record<string, number> {
  const params: Record<string, number> = {};
  const [cx, cy, cz] = cameras[0].target;
  Object.assign(params, { target_x: cx, target_y: cy, target_z: cz });
  for (const camera of cameras) {
    params[`${camera.view}_x`] = camera.eye[0];
    params[`${camera.view}_y`] = camera.eye[1];
    params[`${camera.view}_z`] = camera.eye[2];
  }
  return params;
}

/**
 * 镜像侧面：侧面相机关于包围盒中心的 X 镜像（+X），模板用它投影水平翻转后的侧面视图。
 * 角色朝 +Z、左右沿 X，只有左右对称的服饰才成立；mirror_side=0 时模板把这一视图的掩膜清零。
 */
export function mirrorCameraParams(cameras: ProjectionCamera[], enabled: boolean): Record<string, number> {
  const side = cameras.find(camera => camera.view === "side")!;
  return { mirror_x: 2 * side.target[0] - side.eye[0], mirror_y: side.eye[1], mirror_z: side.eye[2], mirror_side: enabled ? 1 : 0 };
}

export interface Mask { width: number; height: number; data: Uint8Array }

/**
 * 把三角网格按正交相机光栅化成 size×size 剪影。positions 为原始 GLB 坐标（xyz 交错），
 * indices 为空时按非索引网格每 3 个顶点一个三角形。
 */
export function rasterizeSilhouette(positions: ArrayLike<number>, indices: ArrayLike<number> | null, camera: ProjectionCamera, size: number): Mask {
  const data = new Uint8Array(size * size);
  const vertexCount = Math.floor(positions.length / 3);
  const px = new Float32Array(vertexCount);
  const py = new Float32Array(vertexCount);
  const [tx, ty, tz] = camera.target;
  const [rx, ry, rz] = camera.right;
  const [ux, uy, uz] = camera.up;
  const k = size / (2 * camera.orthoHalf);
  for (let v = 0; v < vertexCount; v++) {
    const x = positions[v * 3] - tx, y = positions[v * 3 + 1] - ty, z = positions[v * 3 + 2] - tz;
    px[v] = (x * rx + y * ry + z * rz) * k + size / 2;
    py[v] = size / 2 - (x * ux + y * uy + z * uz) * k;
  }
  const triangleCount = indices ? Math.floor(indices.length / 3) : Math.floor(vertexCount / 3);
  for (let t = 0; t < triangleCount; t++) {
    const a = indices ? indices[t * 3] : t * 3;
    const b = indices ? indices[t * 3 + 1] : t * 3 + 1;
    const c = indices ? indices[t * 3 + 2] : t * 3 + 2;
    fillTriangle(data, size, px[a], py[a], px[b], py[b], px[c], py[c]);
  }
  return { width: size, height: size, data };
}

function fillTriangle(data: Uint8Array, size: number, ax: number, ay: number, bx: number, by: number, cx: number, cy: number) {
  const area = (bx - ax) * (cy - ay) - (by - ay) * (cx - ax);
  if (area === 0) return;
  const x0 = Math.max(0, Math.floor(Math.min(ax, bx, cx))), x1 = Math.min(size - 1, Math.ceil(Math.max(ax, bx, cx)));
  const y0 = Math.max(0, Math.floor(Math.min(ay, by, cy))), y1 = Math.min(size - 1, Math.ceil(Math.max(ay, by, cy)));
  const sign = area > 0 ? 1 : -1;
  for (let y = y0; y <= y1; y++) {
    const sy = y + 0.5;
    for (let x = x0; x <= x1; x++) {
      const sx = x + 0.5;
      const w0 = ((bx - ax) * (sy - ay) - (by - ay) * (sx - ax)) * sign;
      const w1 = ((cx - bx) * (sy - by) - (cy - by) * (sx - bx)) * sign;
      const w2 = ((ax - cx) * (sy - cy) - (ay - cy) * (sx - cx)) * sign;
      if (w0 >= 0 && w1 >= 0 && w2 >= 0) data[y * size + x] = 1;
    }
  }
  // 比像素还小的三角形没有覆盖任何像素中心，至少点亮重心所在像素，避免高面数网格出现针孔。
  const gx = Math.floor((ax + bx + cx) / 3), gy = Math.floor((ay + by + cy) / 3);
  if (gx >= 0 && gx < size && gy >= 0 && gy < size) data[gy * size + gx] = 1;
}

export interface RgbaImage { width: number; height: number; data: Uint8ClampedArray | Uint8Array }

/** 设定图背景色：四条边像素各通道取中位数（生成的设定图是纯白或近白底）。 */
export function borderColor(image: RgbaImage): [number, number, number] {
  const channels: number[][] = [[], [], []];
  const push = (x: number, y: number) => { const i = (y * image.width + x) * 4; for (let c = 0; c < 3; c++) channels[c].push(image.data[i + c]); };
  for (let x = 0; x < image.width; x++) { push(x, 0); push(x, image.height - 1); }
  for (let y = 0; y < image.height; y++) { push(0, y); push(image.width - 1, y); }
  return channels.map(values => values.sort((a, b) => a - b)[values.length >> 1]) as [number, number, number];
}

/** 与背景色任一通道差超过 threshold 即前景。只用于对齐，真正的投影掩膜在 ComfyUI 里用 BiRefNet 算。 */
export function foregroundMask(image: RgbaImage, region: CropRect, background = borderColor(image), threshold = 24): Mask {
  const { x, y, width, height } = region;
  const data = new Uint8Array(width * height);
  for (let row = 0; row < height; row++) {
    for (let col = 0; col < width; col++) {
      const i = ((y + row) * image.width + x + col) * 4;
      const diff = Math.max(Math.abs(image.data[i] - background[0]), Math.abs(image.data[i + 1] - background[1]), Math.abs(image.data[i + 2] - background[2]));
      if (image.data[i + 3] > 127 && diff > threshold) data[row * width + col] = 1;
    }
  }
  return { width, height, data };
}

export interface CropRect { x: number; y: number; width: number; height: number }

/**
 * 按列占用把设定图切成格，取最后三格作为正/侧/背。本项目的设定图从左到右是
 * 面部特写、正面全身、侧面全身、背面全身；特写常和正面贴在一起，最宽的那格从中段占用最低处切开。
 * 切不出三格时返回 null，由用户手填。
 */
export function detectSheetViews(image: RgbaImage): Record<ViewName, CropRect> | null {
  const background = borderColor(image);
  const mask = foregroundMask(image, { x: 0, y: 0, width: image.width, height: image.height }, background);
  const occupancy = new Array<number>(image.width).fill(0);
  for (let y = 0; y < image.height; y++) for (let x = 0; x < image.width; x++) occupancy[x] += mask.data[y * image.width + x];
  const minOccupied = Math.max(2, image.height * 0.005);
  let runs: [number, number][] = [];
  let start = -1;
  for (let x = 0; x <= image.width; x++) {
    const on = x < image.width && occupancy[x] > minOccupied;
    if (on && start < 0) start = x;
    if (!on && start >= 0) { runs.push([start, x - 1]); start = -1; }
  }
  const minGap = Math.max(2, Math.round(image.width * 0.01));
  runs = runs.reduce<[number, number][]>((merged, run) => {
    const last = merged[merged.length - 1];
    if (last && run[0] - last[1] <= minGap) last[1] = run[1]; else merged.push([...run]);
    return merged;
  }, []).filter(([a, b]) => b - a + 1 >= image.width * 0.03);
  if (runs.length === 3) {
    const widths = runs.map(([a, b]) => b - a + 1);
    const widest = widths.indexOf(Math.max(...widths));
    const others = widths.filter((_, i) => i !== widest);
    if (widest === 0 && widths[0] > 1.8 * Math.max(...others)) {
      const [a, b] = runs[0];
      const lo = a + Math.floor((b - a) * 0.3), hi = a + Math.ceil((b - a) * 0.7);
      let cut = lo;
      for (let x = lo; x <= hi; x++) if (occupancy[x] < occupancy[cut]) cut = x;
      runs = [[a, cut - 1], [cut, b], runs[1], runs[2]];
    }
  }
  if (runs.length < 3) return null;
  const [front, side, back] = runs.slice(-3).map(([a, b]) => ({ x: a, y: 0, width: b - a + 1, height: image.height }));
  return { front, side, back };
}

/** 视图在 VIEW_SIZE 画布上的摆放：target = source · scale + offset；mirror 时先水平翻转源图。 */
export interface ViewPlacement { scale: number; dx: number; dy: number; mirror: boolean; iou: number }

function maskBounds(mask: Mask) {
  let x0 = mask.width, y0 = mask.height, x1 = -1, y1 = -1;
  for (let y = 0; y < mask.height; y++) for (let x = 0; x < mask.width; x++) {
    if (!mask.data[y * mask.width + x]) continue;
    if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; if (y > y1) y1 = y;
  }
  return x1 < 0 ? null : { x0, y0, x1, y1 };
}

/** silhouette 为 N×N 剪影（代表 VIEW_SIZE 画布缩到 N），source 为设定图该格的前景掩膜；rows 限定只算剪影的这几行（含两端）。 */
export function placementIoU(silhouette: Mask, source: Mask, placement: Omit<ViewPlacement, "iou">, rows?: [number, number]): number {
  const n = silhouette.width;
  const k = n / VIEW_SIZE;
  let inter = 0, union = 0;
  for (let y = rows ? Math.max(0, rows[0]) : 0; y <= (rows ? Math.min(n - 1, rows[1]) : n - 1); y++) {
    const sy = Math.floor(((y + 0.5) / k - placement.dy) / placement.scale);
    for (let x = 0; x < n; x++) {
      let sx = Math.floor(((x + 0.5) / k - placement.dx) / placement.scale);
      if (placement.mirror) sx = source.width - 1 - sx;
      const s = sx >= 0 && sx < source.width && sy >= 0 && sy < source.height ? source.data[sy * source.width + sx] : 0;
      const r = silhouette.data[y * n + x];
      if (s && r) inter++;
      if (s || r) union++;
    }
  }
  return union ? inter / union : 0;
}

/**
 * 均匀缩放 + 平移拟合，使设定图前景与网格剪影 IoU 最大：先按包围盒高度与中心初值，
 * 粗搜 ±8% 缩放与 ±24px 平移，再在最优点附近细搜；allowMirror 时翻转再试一遍取更好者。
 */
export function fitView(silhouette: Mask, source: Mask, allowMirror = false): ViewPlacement | null {
  const r = maskBounds(silhouette), s = maskBounds(source);
  if (!r || !s) return null;
  const k = silhouette.width / VIEW_SIZE;
  const rBox = { x0: r.x0 / k, y0: r.y0 / k, x1: (r.x1 + 1) / k, y1: (r.y1 + 1) / k };
  const s0 = (rBox.y1 - rBox.y0) / (s.y1 - s.y0 + 1);
  let best: ViewPlacement | null = null;
  for (const mirror of allowMirror ? [false, true] : [false]) {
    const sx0 = mirror ? source.width - 1 - s.x1 : s.x0, sx1 = mirror ? source.width - 1 - s.x0 : s.x1;
    const base = (scale: number, ox: number, oy: number) => ({
      scale, mirror,
      dx: (rBox.x0 + rBox.x1) / 2 - ((sx0 + sx1 + 1) / 2) * scale + ox,
      dy: (rBox.y0 + rBox.y1) / 2 - ((s.y0 + s.y1 + 1) / 2) * scale + oy,
    });
    let local: ViewPlacement = { ...base(s0, 0, 0), iou: placementIoU(silhouette, source, base(s0, 0, 0)) };
    const step = 1 / k;
    for (let i = -8; i <= 8; i++) for (let ox = -6; ox <= 6; ox++) for (let oy = -6; oy <= 6; oy++) {
      const candidate = base(s0 * (1 + i * 0.01), ox * 4, oy * 4);
      const iou = placementIoU(silhouette, source, candidate);
      if (iou > local.iou) local = { ...candidate, iou };
    }
    const coarse = local;
    for (let i = -2; i <= 2; i++) for (let ox = -2; ox <= 2; ox++) for (let oy = -2; oy <= 2; oy++) {
      const candidate = { scale: coarse.scale * (1 + i * 0.003), mirror, dx: coarse.dx + ox * step, dy: coarse.dy + oy * step };
      const iou = placementIoU(silhouette, source, candidate);
      if (iou > local.iou) local = { ...candidate, iou };
    }
    if (!best || local.iou > best.iou) best = local;
  }
  return best;
}

/** 低于这个 IoU 的视图多半裁错格或朝向不对，确认前要提示。 */
export const LOW_IOU = 0.7;

/** 头部带：剪影顶端往下这一比例的高度单独对齐。设定图的头身比和 TRELLIS 网格常不一致，全身拟合被袍子带偏后，侧脸会投到面颊上形成重影。 */
export const HEAD_BAND = 0.16;
/** 头部单独对齐的 IoU 至少高出全身摆放这么多才采用，免得无谓地在颈部多一道过渡。 */
export const HEAD_MIN_GAIN = 0.05;
/** 头部摆放往下过渡到全身摆放的羽化高度（VIEW_SIZE 画布像素）。 */
export const HEAD_FEATHER = 40;

/** 头部单独的摆放：画布 endY 及以上用它，往下 HEAD_FEATHER 内渐变回全身摆放。iou 只算头部带，bodyIoU 为全身摆放在同一带内的值。 */
export interface HeadPlacement extends ViewPlacement { endY: number; bodyIoU: number }

/** 以画布点 (cx, cy) 为中心把摆放再缩放 ds 并平移 (ox, oy)。 */
function scaleAbout(p: Omit<ViewPlacement, "iou">, cx: number, cy: number, ds: number, ox: number, oy: number): Omit<ViewPlacement, "iou"> {
  return { scale: p.scale * ds, mirror: p.mirror, dx: cx - (cx - p.dx) * ds + ox, dy: cy - (cy - p.dy) * ds + oy };
}

/**
 * 在全身摆放附近只按头部带重新拟合（缩放 ±15%、平移 ±60px，再细搜），镜像沿用全身结果。
 * 提升不足 HEAD_MIN_GAIN 时返回 null，表示头部沿用全身摆放。
 */
export function fitHead(silhouette: Mask, source: Mask, body: ViewPlacement): HeadPlacement | null {
  const r = maskBounds(silhouette);
  if (!r) return null;
  const n = silhouette.width, k = n / VIEW_SIZE;
  const rows: [number, number] = [r.y0, Math.round(r.y0 + (r.y1 - r.y0) * HEAD_BAND)];
  let x0 = n, x1 = -1;
  for (let y = rows[0]; y <= rows[1]; y++) for (let x = 0; x < n; x++) if (silhouette.data[y * n + x]) { if (x < x0) x0 = x; if (x > x1) x1 = x; }
  const cx = (x0 + x1 + 1) / 2 / k, cy = (rows[0] + rows[1] + 1) / 2 / k;
  const bodyIoU = placementIoU(silhouette, source, body, rows);
  let best: ViewPlacement = { ...body, iou: bodyIoU };
  for (let i = -6; i <= 6; i++) for (let ox = -10; ox <= 10; ox++) for (let oy = -10; oy <= 10; oy++) {
    const candidate = scaleAbout(body, cx, cy, 1 + i * 0.025, ox * 6, oy * 6);
    const iou = placementIoU(silhouette, source, candidate, rows);
    if (iou > best.iou) best = { ...candidate, iou };
  }
  const coarse = best;
  for (let i = -2; i <= 2; i++) for (let ox = -3; ox <= 3; ox++) for (let oy = -3; oy <= 3; oy++) {
    const candidate = scaleAbout(coarse, cx, cy, 1 + i * 0.006, ox * 2, oy * 2);
    const iou = placementIoU(silhouette, source, candidate, rows);
    if (iou > best.iou) best = { ...candidate, iou };
  }
  if (best.iou - bodyIoU < HEAD_MIN_GAIN) return null;
  return { ...best, endY: (rows[1] + 1) / k, bodyIoU };
}

/**
 * 「脸部只用正面投影」：侧面剪影头部带（HEAD_BAND）的前半，即画面右侧 +Z 朝脸的一半。剪影与相机像素一一对应，
 * 所以这块就是网格上的侧脸、耳侧与耳坠；侧面视图在这里不参与烘焙，交给正面（掠射处回落到 TRELLIS 原贴图），
 * 避免侧脸与正脸在面颊上接缝、发丝投成暗纹。
 */
export function sideFaceExclusion(silhouette: Mask): Mask {
  const n = silhouette.width;
  const data = new Uint8Array(n * silhouette.height);
  const r = maskBounds(silhouette);
  if (!r) return { width: n, height: silhouette.height, data };
  const y1 = Math.round(r.y0 + (r.y1 - r.y0) * HEAD_BAND);
  let x0 = n, x1 = -1;
  for (let y = r.y0; y <= y1; y++) for (let x = 0; x < n; x++) if (silhouette.data[y * n + x]) { if (x < x0) x0 = x; if (x > x1) x1 = x; }
  const mid = Math.floor((x0 + x1 + 1) / 2);
  for (let y = r.y0; y <= y1; y++) data.fill(1, y * n + mid, (y + 1) * n);
  return { width: n, height: silhouette.height, data };
}

/** 手动排除笔刷：在 mask 上以 (cx, cy) 为圆心、radius 为半径涂 1，返回新掩膜（不改原对象）。 */
export function paintMask(mask: Mask, cx: number, cy: number, radius: number): Mask {
  const data = mask.data.slice();
  for (let y = Math.max(0, Math.floor(cy - radius)); y <= Math.min(mask.height - 1, Math.ceil(cy + radius)); y++) {
    for (let x = Math.max(0, Math.floor(cx - radius)); x <= Math.min(mask.width - 1, Math.ceil(cx + radius)); x++) {
      if ((x + 0.5 - cx) ** 2 + (y + 0.5 - cy) ** 2 <= radius * radius) data[y * mask.width + x] = 1;
    }
  }
  return { width: mask.width, height: mask.height, data };
}

/** 同尺寸掩膜取并集；全为空时返回 null，表示该视图不排除任何像素。 */
export function unionMasks(...masks: (Mask | null | undefined)[]): Mask | null {
  const present = masks.filter((m): m is Mask => !!m);
  if (!present.length) return null;
  const data = new Uint8Array(present[0].data.length);
  for (const m of present) for (let i = 0; i < data.length; i++) data[i] |= m.data[i];
  return data.some(v => v) ? { width: present[0].width, height: present[0].height, data } : null;
}

/**
 * 画布第 y 行（像素中心）该用哪个摆放：endY 及以上用头部摆放，往下 HEAD_FEATHER 内把缩放、平移逐行插值到全身摆放，
 * 合成与叠加预览都按它。不能两层半透明叠加：两种缩放下的嘴和下巴会错开成重影（ADR-0054）。
 */
export function placementAtRow(body: ViewPlacement, head: HeadPlacement | null, y: number): ViewPlacement {
  if (!head || y + 0.5 <= head.endY) return head ?? body;
  const t = (y + 0.5 - head.endY) / HEAD_FEATHER;
  if (t >= 1) return body;
  const mix = (a: number, b: number) => a + (b - a) * t;
  return { ...body, scale: mix(head.scale, body.scale), dx: mix(head.dx, body.dx), dy: mix(head.dy, body.dy) };
}

export interface ProjectionMesh { positions: Float32Array; indices: Uint32Array; box: MeshBox }

/**
 * 取模型在 GLB 自身坐标系里的三角网格：场景里的对象被 addObject 归一化过（缩放、平移），
 * 而 ComfyUI 读的是原始 GLB，相机必须按原始坐标摆。root 为 GLTFLoader 返回的 gltf.scene。
 */
export function projectionMeshOf(root: THREE.Object3D): ProjectionMesh | null {
  root.updateWorldMatrix(true, true);
  const toRoot = root.matrixWorld.clone().invert();
  const positions: number[] = [];
  const indices: number[] = [];
  const v = new THREE.Vector3();
  root.traverse((child) => {
    const mesh = child as THREE.Mesh;
    const position = mesh.isMesh ? mesh.geometry?.getAttribute("position") : null;
    if (!position) return;
    const matrix = toRoot.clone().multiply(mesh.matrixWorld);
    const base = positions.length / 3;
    for (let i = 0; i < position.count; i++) {
      v.fromBufferAttribute(position, i).applyMatrix4(matrix);
      positions.push(v.x, v.y, v.z);
    }
    const index = mesh.geometry.getIndex();
    if (index) for (let i = 0; i < index.count; i++) indices.push(base + index.getX(i));
    else for (let i = 0; i < position.count; i++) indices.push(base + i);
  });
  if (!indices.length) return null;
  const min: Vec3 = [Infinity, Infinity, Infinity], max: Vec3 = [-Infinity, -Infinity, -Infinity];
  for (let i = 0; i < positions.length; i++) {
    const axis = i % 3;
    if (positions[i] < min[axis]) min[axis] = positions[i];
    if (positions[i] > max[axis]) max[axis] = positions[i];
  }
  return { positions: new Float32Array(positions), indices: new Uint32Array(indices), box: { min, max } };
}

/** ComfyUI 输出里的 GLB 换成 Load3DAdvanced 能读的带标注路径（validate_inputs 接受 [output] 标注）。 */
export function annotatedOutputPath(file: { filename?: string; subfolder?: string }): string | null {
  if (!file.filename || !/\.glb$/i.test(file.filename)) return null;
  const rel = file.subfolder ? `${file.subfolder}/${file.filename}` : file.filename;
  if (rel.split("/").some(part => part === ".." || part === "")) return null;
  return `${rel} [output]`;
}
