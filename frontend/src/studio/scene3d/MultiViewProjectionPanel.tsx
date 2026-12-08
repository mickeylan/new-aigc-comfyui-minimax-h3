import { useEffect, useMemo, useRef, useState } from "react";
import {
  HEAD_FEATHER,
  LOW_IOU,
  VIEW_LABELS,
  VIEW_NAMES,
  VIEW_SIZE,
  cameraParams,
  detectSheetViews,
  fitHead,
  fitView,
  foregroundMask,
  mirrorCameraParams,
  paintMask,
  placementAtRow,
  projectionCameras,
  rasterizeSilhouette,
  sideFaceExclusion,
  unionMasks,
  type CropRect,
  type HeadPlacement,
  type Mask,
  type ProjectionMesh,
  type RgbaImage,
  type ViewName,
  type ViewPlacement,
} from "./multiViewProjection";

/** 拟合用的剪影边长：IoU 搜索是 O(N²×候选数)，256 足够对齐到 4px（1024 画布）以内。 */
const FIT_SIZE = 256;
/** 手动排除笔刷半径（FIT_SIZE 像素，即画布 24px）。 */
const BRUSH_RADIUS = 6;

export interface ProjectionSource {
  name: string;
  /** Load3DAdvanced 的 output 标注路径，只在源 GLB 所在实例上有效。 */
  modelFile: string;
  port: number;
  mesh: ProjectionMesh;
}

export interface ProjectionSubmission {
  views: Record<ViewName, Blob>;
  params: Record<string, number | string>;
}

export interface SheetImage extends RgbaImage { source: CanvasImageSource }

type Props = {
  source: ProjectionSource;
  disabled: boolean;
  close: () => void;
  submit: (payload: ProjectionSubmission) => Promise<void>;
  decodeImage?: (file: File) => Promise<SheetImage>;
  composeView?: (image: SheetImage, crop: CropRect, placement: ViewPlacement, head: HeadPlacement | null, exclusion: Mask | null) => Promise<Blob>;
};

async function decodeWithCanvas(file: File): Promise<SheetImage> {
  const bitmap = await createImageBitmap(file);
  const canvas = document.createElement("canvas");
  canvas.width = bitmap.width;
  canvas.height = bitmap.height;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("浏览器无法读取图片像素");
  ctx.drawImage(bitmap, 0, 0);
  const { data } = ctx.getImageData(0, 0, bitmap.width, bitmap.height);
  return { width: bitmap.width, height: bitmap.height, data, source: bitmap };
}

/** 在画布的 [y0, y1) 行内按 placement 画设定图该格（先涂黑）。 */
function drawPlacedRows(ctx: CanvasRenderingContext2D, image: SheetImage, crop: CropRect, placement: ViewPlacement, y0: number, y1: number) {
  ctx.save();
  ctx.beginPath();
  ctx.rect(0, y0, VIEW_SIZE, y1 - y0);
  ctx.clip();
  ctx.fillStyle = "#000";
  ctx.fillRect(0, y0, VIEW_SIZE, y1 - y0);
  ctx.translate(placement.dx, placement.dy);
  ctx.scale(placement.scale, placement.scale);
  if (placement.mirror) { ctx.translate(crop.width, 0); ctx.scale(-1, 1); }
  ctx.drawImage(image.source, crop.x, crop.y, crop.width, crop.height, 0, 0, crop.width, crop.height);
  ctx.restore();
}

/**
 * 按拟合结果把设定图该格画到 1024 黑底画布上：与 ComfyUI 相机像素一一对应。
 * 有头部单独摆放时，head.endY 以上用头部摆放，往下 HEAD_FEATHER 内按 placementAtRow 逐行插值回全身摆放（不做两层半透明叠加，免得嘴和下巴重影）。
 * exclusion（剪影尺寸）标出的像素写成透明：模板把 LoadImage 的 alpha 当作该视图的可用区，透明处不参与烘焙。
 */
async function composeWithCanvas(image: SheetImage, crop: CropRect, placement: ViewPlacement, head: HeadPlacement | null, exclusion: Mask | null): Promise<Blob> {
  const canvas = document.createElement("canvas");
  canvas.width = VIEW_SIZE;
  canvas.height = VIEW_SIZE;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("浏览器无法合成视图");
  ctx.imageSmoothingQuality = "high";
  drawPlacedRows(ctx, image, crop, placement, 0, VIEW_SIZE);
  if (head) {
    const top = Math.max(0, Math.min(VIEW_SIZE, Math.floor(head.endY)));
    drawPlacedRows(ctx, image, crop, head, 0, top);
    for (let y = top; y < Math.min(VIEW_SIZE, head.endY + HEAD_FEATHER); y++) drawPlacedRows(ctx, image, crop, placementAtRow(placement, head, y), y, y + 1);
  }
  if (exclusion) {
    const pixels = ctx.getImageData(0, 0, VIEW_SIZE, VIEW_SIZE);
    const k = exclusion.width / VIEW_SIZE;
    for (let y = 0; y < VIEW_SIZE; y++) {
      const row = Math.floor((y + 0.5) * k) * exclusion.width;
      for (let x = 0; x < VIEW_SIZE; x++) if (exclusion.data[row + Math.floor((x + 0.5) * k)]) pixels.data[(y * VIEW_SIZE + x) * 4 + 3] = 0;
    }
    ctx.putImageData(pixels, 0, 0);
  }
  return await new Promise((resolve, reject) => canvas.toBlob(blob => blob ? resolve(blob) : reject(new Error("视图编码失败")), "image/png"));
}

/** 叠加预览：网格剪影灰色、设定图前景按拟合摆放后青色，重叠处白色；头部带按头部摆放画；排除区叠红色。jsdom 没有 2D 上下文时跳过。 */
function drawOverlay(canvas: HTMLCanvasElement | null, silhouette: Mask, source: Mask, body: ViewPlacement, head: HeadPlacement | null, exclusion: Mask | null) {
  const ctx = canvas?.getContext("2d");
  if (!canvas || !ctx) return;
  const n = silhouette.width, k = n / VIEW_SIZE;
  canvas.width = n; canvas.height = n;
  const out = ctx.createImageData(n, n);
  for (let y = 0; y < n; y++) {
    const placement = placementAtRow(body, head, (y + 0.5) / k - 0.5);
    const sy = Math.floor(((y + 0.5) / k - placement.dy) / placement.scale);
    for (let x = 0; x < n; x++) {
      let sx = Math.floor(((x + 0.5) / k - placement.dx) / placement.scale);
      if (placement.mirror) sx = source.width - 1 - sx;
      const s = sx >= 0 && sx < source.width && sy >= 0 && sy < source.height && source.data[sy * source.width + sx];
      const r = silhouette.data[y * n + x];
      const i = (y * n + x) * 4;
      let [cr, cg, cb] = s && r ? [255, 255, 255] : s ? [40, 200, 220] : r ? [110, 110, 110] : [0, 0, 0];
      if (exclusion?.data[y * n + x]) { cr = Math.round(cr * 0.4 + 150); cg = Math.round(cg * 0.4); cb = Math.round(cb * 0.4); }
      out.data[i] = cr; out.data[i + 1] = cg; out.data[i + 2] = cb; out.data[i + 3] = 255;
    }
  }
  ctx.putImageData(out, 0, 0);
}

interface FitResult { placement: ViewPlacement; head: HeadPlacement | null; silhouette: Mask; source: Mask }

export default function MultiViewProjectionPanel({ source, disabled, close, submit, decodeImage = decodeWithCanvas, composeView = composeWithCanvas }: Props) {
  const [sheet, setSheet] = useState<{ file: File; image: SheetImage } | null>(null);
  const [crops, setCrops] = useState<Record<ViewName, CropRect> | null>(null);
  const [fits, setFits] = useState<Partial<Record<ViewName, FitResult>>>({});
  const [reviewed, setReviewed] = useState("");
  // 镜像侧面默认关：不对称的佩饰（单侧发饰、佩剑）会被复制到另一侧。
  const [mirrorSide, setMirrorSide] = useState(false);
  // 脸部只用正面默认关：实测侧脸对正面是掠射角，排除侧面后回退到 TRELLIS 原贴图，色差比接缝更显眼（ADR-0054）。
  const [faceFrontOnly, setFaceFrontOnly] = useState(false);
  // 手动涂掉的区域（如耳坠），按视图存在剪影坐标里。
  const [brush, setBrush] = useState<Partial<Record<ViewName, Mask>>>({});
  const [painting, setPainting] = useState(false);
  const stroke = useRef<ViewName | null>(null);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const canvases = useRef<Partial<Record<ViewName, HTMLCanvasElement | null>>>({});
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);

  const cameras = useMemo(() => projectionCameras(source.mesh.box), [source.mesh]);
  const fitted = VIEW_NAMES.every(view => fits[view]);
  // 设定图、分格或拟合任一变化都会改变投影结果，旧的人工确认随之作废。
  const exclusions = useMemo(() => {
    const out: Partial<Record<ViewName, Mask | null>> = {};
    for (const view of VIEW_NAMES) {
      const fit = fits[view];
      if (fit) out[view] = unionMasks(brush[view], view === "side" && faceFrontOnly ? sideFaceExclusion(fit.silhouette) : null);
    }
    return out;
  }, [fits, brush, faceFrontOnly]);
  // 涂抹是大数组，只取像素数与校验和进 reviewKey。
  const brushKey = VIEW_NAMES.map(view => { const m = brush[view]; let sum = 0, count = 0; if (m) for (let i = 0; i < m.data.length; i++) if (m.data[i]) { count++; sum = (sum + i) % 1000003; } return [count, sum]; });
  const reviewKey = fitted && sheet && crops ? JSON.stringify({ file: [sheet.file.name, sheet.file.size, sheet.file.lastModified], crops, fits: VIEW_NAMES.map(view => [fits[view]!.placement, fits[view]!.head]), mirrorSide, faceFrontOnly, brushKey, model: source.modelFile }) : "";
  const lowViews = VIEW_NAMES.filter(view => fits[view] && fits[view]!.placement.iou < LOW_IOU);

  useEffect(() => {
    for (const view of VIEW_NAMES) {
      const fit = fits[view];
      if (fit) drawOverlay(canvases.current[view] ?? null, fit.silhouette, fit.source, fit.placement, fit.head, exclusions[view] ?? null);
    }
  }, [fits, exclusions]);

  async function action(fn: () => Promise<void>) {
    if (working) return;
    setWorking(true); setError("");
    try { await fn(); } catch (err) { if (mounted.current) setError(err instanceof Error ? err.message : String(err)); }
    finally { if (mounted.current) setWorking(false); }
  }

  const chooseSheet = (file: File) => action(async () => {
    const image = await decodeImage(file);
    const detected = detectSheetViews(image);
    setSheet({ file, image }); setFits({}); setBrush({}); setReviewed(""); setMessage("");
    setCrops(detected ?? {
      front: { x: 0, y: 0, width: Math.floor(image.width / 3), height: image.height },
      side: { x: Math.floor(image.width / 3), y: 0, width: Math.floor(image.width / 3), height: image.height },
      back: { x: Math.floor(image.width * 2 / 3), y: 0, width: image.width - Math.floor(image.width * 2 / 3), height: image.height },
    });
    if (!detected) setMessage("没能自动切出正/侧/背三格，已按三等分预填，请手动调整横向范围。");
  });

  const fitAll = () => action(async () => {
    if (!sheet || !crops) throw new Error("请先选择角色设定图");
    const next: Partial<Record<ViewName, FitResult>> = {};
    for (const camera of cameras) {
      // 让出主线程：每格拟合要数百毫秒，界面要能先显示「对齐中」。
      await new Promise(resolve => setTimeout(resolve, 0));
      const silhouette = rasterizeSilhouette(source.mesh.positions, source.mesh.indices, camera, FIT_SIZE);
      const figure = foregroundMask(sheet.image, crops[camera.view]);
      const placement = fitView(silhouette, figure, camera.view === "side");
      if (!placement) throw new Error(`${VIEW_LABELS[camera.view]}格里没有找到人物，或模型剪影为空`);
      next[camera.view] = { placement, head: fitHead(silhouette, figure, placement), silhouette, source: figure };
    }
    if (!mounted.current) return;
    setFits(next); setBrush({}); setReviewed("");
    setMessage("已对齐。灰色是模型剪影，青色是设定图人物，白色为重合；请逐格核对后勾选确认。");
  });

  const run = () => action(async () => {
    if (!sheet || !crops || !fitted || reviewed !== reviewKey) throw new Error("请先完成对齐并人工确认");
    const views = {} as Record<ViewName, Blob>;
    for (const view of VIEW_NAMES) views[view] = await composeView(sheet.image, crops[view], fits[view]!.placement, fits[view]!.head, exclusions[view] ?? null);
    setMessage("视图已合成，正在提交投影烘焙…");
    await submit({ views, params: { ...cameraParams(cameras), ...mirrorCameraParams(cameras, mirrorSide), model_file: source.modelFile, _force_port: source.port } });
    if (mounted.current) { setReviewed(""); setMessage("投影完成，已作为新模型加入场景；原模型未改动。"); }
  });

  const editCrop = (view: ViewName, field: "x" | "width", value: number) => {
    if (!crops || !sheet || !Number.isFinite(value)) return;
    const crop = { ...crops[view], [field]: Math.round(value) };
    crop.x = Math.max(0, Math.min(sheet.image.width - 1, crop.x));
    crop.width = Math.max(1, Math.min(sheet.image.width - crop.x, crop.width));
    setCrops({ ...crops, [view]: crop }); setFits({}); setBrush({}); setReviewed("");
  };

  // 涂抹：指针位置换算到剪影坐标（画布按 CSS 缩放显示）。
  const paintAt = (view: ViewName, canvas: HTMLCanvasElement, clientX: number, clientY: number) => {
    const fit = fits[view];
    const rect = canvas.getBoundingClientRect();
    if (!fit || !rect.width || !rect.height) return;
    const n = fit.silhouette.width;
    const x = (clientX - rect.left) / rect.width * n, y = (clientY - rect.top) / rect.height * n;
    setBrush(prev => ({ ...prev, [view]: paintMask(prev[view] ?? { width: n, height: n, data: new Uint8Array(n * n) }, x, y, BRUSH_RADIUS) }));
    setReviewed("");
  };

  return <aside role="dialog" aria-label="三视角投影贴图" className="fixed inset-y-16 right-3 z-50 w-[440px] max-w-[95vw] overflow-y-auto rounded-lg border border-white/20 bg-neutral-900 p-4 text-sm text-white shadow-2xl">
    <h2 className="text-lg">三视角投影贴图</h2>
    <p className="my-2 text-xs text-white/60">把角色设定图的正/侧/背全身格按模型剪影对齐后，投影进「{source.name}」的 UV 贴图（借鉴 StableGen 多视角投影，ComfyUI 原生节点烘焙）。设定图看不到的部位保留 TRELLIS 原贴图。结果作为新模型加入，不覆盖原模型；对齐只是几何吻合，不代表身份或美术验收。</p>
    <button type="button" disabled={working} onClick={close}>关闭</button>
    <fieldset disabled={working || disabled} className="mt-3 space-y-3">
      <label className="block">角色设定图（面部特写、正、侧、背四格）
        <input aria-label="选择设定图" type="file" accept="image/*" className="block w-full" onChange={(event) => { const file = event.target.files?.[0]; if (file) void chooseSheet(file); event.target.value = ""; }} />
      </label>
      {crops && sheet && <div className="space-y-1">
        {VIEW_NAMES.map(view => <div key={view} className="flex items-center gap-2" aria-label={`${VIEW_LABELS[view]}裁切`}>
          <span className="w-10">{VIEW_LABELS[view]}</span>
          <label>起点<input aria-label={`${VIEW_LABELS[view]}起点`} type="number" className="ml-1 w-20 bg-neutral-800" value={crops[view].x} onChange={e => editCrop(view, "x", Number(e.target.value))} /></label>
          <label>宽<input aria-label={`${VIEW_LABELS[view]}宽度`} type="number" className="ml-1 w-20 bg-neutral-800" value={crops[view].width} onChange={e => editCrop(view, "width", Number(e.target.value))} /></label>
        </div>)}
        <p className="text-xs text-white/50">设定图 {sheet.image.width}×{sheet.image.height}，横向像素范围；纵向取整列。</p>
      </div>}
      <button type="button" disabled={!crops} onClick={() => void fitAll()}>对齐预览</button>
      {fitted && <div className="grid grid-cols-3 gap-2">
        {VIEW_NAMES.map(view => <figure key={view}>
          <canvas ref={el => { canvases.current[view] = el; }} aria-label={`${VIEW_LABELS[view]}对齐预览`} className={`w-full bg-black ${painting ? "cursor-crosshair" : ""}`}
            onPointerDown={e => { if (!painting) return; stroke.current = view; e.currentTarget.setPointerCapture?.(e.pointerId); paintAt(view, e.currentTarget, e.clientX, e.clientY); }}
            onPointerMove={e => { if (painting && stroke.current === view) paintAt(view, e.currentTarget, e.clientX, e.clientY); }}
            onPointerUp={() => { stroke.current = null; }} onPointerLeave={() => { stroke.current = null; }} />
          <figcaption className={fits[view]!.placement.iou < LOW_IOU ? "text-amber-300" : "text-white/70"}>{VIEW_LABELS[view]} IoU {fits[view]!.placement.iou.toFixed(3)}{fits[view]!.placement.mirror ? "（已镜像）" : ""}{fits[view]!.head ? ` · 头部单独对齐 ${fits[view]!.head!.bodyIoU.toFixed(2)}→${fits[view]!.head!.iou.toFixed(2)}` : ""}</figcaption>
        </figure>)}
      </div>}
      {fitted && <div className="space-y-1">
        <label className="flex items-center gap-2"><input type="checkbox" aria-label="涂抹排除" checked={painting} onChange={e => setPainting(e.target.checked)} />涂抹排除：在对齐预览上按住拖动，涂红处该视图不参与投影（如耳坠、穿帮的发丝）</label>
        {VIEW_NAMES.some(view => brush[view]) && <button type="button" onClick={() => { setBrush({}); setReviewed(""); }}>清除涂抹</button>}
      </div>}
      {lowViews.length > 0 && <p role="alert" className="text-amber-300">{lowViews.map(view => VIEW_LABELS[view]).join("、")}吻合度低于 {LOW_IOU}，可能裁错格或朝向不符；投影后该面容易错位。</p>}
      <label className="flex items-center gap-2"><input type="checkbox" aria-label="脸部只用正面" checked={faceFrontOnly} onChange={e => { setFaceFrontOnly(e.target.checked); setReviewed(""); }} />脸部只用正面：侧面视图不投头部朝脸的一半（侧脸会回退到原贴图，可能色差更大）</label>
      <label className="flex items-center gap-2"><input type="checkbox" aria-label="镜像侧面" checked={mirrorSide} onChange={e => { setMirrorSide(e.target.checked); setReviewed(""); }} />镜像侧面：把侧面视图水平翻转后投到另一侧</label>
      {mirrorSide && <p role="alert" className="text-amber-300">仅适合左右对称的服饰：单侧发饰、佩剑、斜襟等不对称细节会被复制到另一侧。</p>}
      {fitted && <label className="flex items-center gap-2"><input type="checkbox" aria-label="确认三视角对齐" checked={reviewed === reviewKey} onChange={e => setReviewed(e.target.checked ? reviewKey : "")} />我已逐格核对对齐结果</label>}
      <button type="button" disabled={!fitted || reviewed !== reviewKey} onClick={() => void run()}>投影烘焙并加入新模型</button>
    </fieldset>
    {working && <p className="mt-2 text-white/70">处理中…</p>}
    {message && <p className="mt-2 text-emerald-300">{message}</p>}
    {error && <p role="alert" className="mt-2 text-red-300">{error}</p>}
  </aside>;
}
