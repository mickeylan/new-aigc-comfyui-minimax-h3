import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import MultiViewProjectionPanel, { type ProjectionSource, type SheetImage } from "./MultiViewProjectionPanel";
import { projectionMeshOf } from "./multiViewProjection";
import * as THREE from "three";

// 模型：宽 0.4 高 1.0 厚 0.2 的长方体；设定图：特写 + 正/侧/背三个与之比例相符的色块。
function source(): ProjectionSource {
  const root = new THREE.Group();
  root.add(new THREE.Mesh(new THREE.BoxGeometry(0.4, 1, 0.2)));
  return { name: "trellis2-t1.glb", modelFile: "3d/t1_00001_.glb [output]", port: 8188, mesh: projectionMeshOf(root)! };
}

function sheetImage(): SheetImage {
  const width = 600, height = 200;
  const data = new Uint8ClampedArray(width * height * 4).fill(255);
  const fill = (x0: number, w: number, y0: number, h: number) => {
    for (let y = y0; y < y0 + h; y++) for (let x = x0; x < x0 + w; x++) { const i = (y * width + x) * 4; data[i] = 160; data[i + 1] = 30; data[i + 2] = 40; }
  };
  fill(10, 160, 30, 100);
  fill(200, 72, 10, 180);
  fill(330, 36, 10, 180);
  fill(430, 72, 10, 180);
  return { width, height, data, source: {} as CanvasImageSource };
}

async function fixture(run: (host: HTMLDivElement, submit: ReturnType<typeof vi.fn>, compose: ReturnType<typeof vi.fn>) => Promise<void>) {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  const host = document.createElement("div"); document.body.append(host);
  const root = createRoot(host);
  const submit = vi.fn(async () => {});
  const compose = vi.fn(async () => new Blob(["png"], { type: "image/png" }));
  await act(async () => root.render(<MultiViewProjectionPanel source={source()} disabled={false} close={() => {}} submit={submit} decodeImage={async () => sheetImage()} composeView={compose} />));
  try { await run(host, submit, compose); } finally { await act(async () => root.unmount()); host.remove(); }
}

const button = (host: HTMLElement, text: string) => Array.from(host.querySelectorAll("button")).find(b => b.textContent === text)! as HTMLButtonElement;
const click = async (host: HTMLElement, text: string) => { await act(async () => button(host, text).click()); };
const settle = async () => { for (let i = 0; i < 5; i++) await act(async () => { await new Promise(r => setTimeout(r, 0)); }); };
async function chooseSheet(host: HTMLElement) {
  const input = host.querySelector('input[aria-label="选择设定图"]') as HTMLInputElement;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], "sheet.png", { type: "image/png" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await settle();
}
const numberInput = (host: HTMLElement, label: string) => host.querySelector(`input[aria-label="${label}"]`) as HTMLInputElement;

it("detects the three sheet panels, fits them, and gates baking behind explicit review", async () => {
  await fixture(async (host, submit, compose) => {
    expect(button(host, "对齐预览").disabled).toBe(true);
    await chooseSheet(host);
    expect(numberInput(host, "侧面起点").value).toBe("330");
    expect(numberInput(host, "背面起点").value).toBe("430");
    expect(Number(numberInput(host, "正面起点").value)).toBeGreaterThanOrEqual(170);
    expect(button(host, "投影烘焙并加入新模型").disabled).toBe(true);
    await click(host, "对齐预览"); await settle();
    const captions = Array.from(host.querySelectorAll("figcaption")).map(f => f.textContent);
    expect(captions).toHaveLength(3);
    for (const caption of captions) expect(Number(caption!.match(/IoU ([\d.]+)/)![1])).toBeGreaterThan(0.85);
    expect(button(host, "投影烘焙并加入新模型").disabled).toBe(true);
    await act(async () => (host.querySelector('input[aria-label="确认三视角对齐"]') as HTMLInputElement).click());
    expect(button(host, "投影烘焙并加入新模型").disabled).toBe(false);
    await click(host, "投影烘焙并加入新模型"); await settle();
    expect(compose).toHaveBeenCalledTimes(3);
    expect(submit).toHaveBeenCalledTimes(1);
    const payload = submit.mock.calls[0][0];
    expect(Object.keys(payload.views)).toEqual(["front", "side", "back"]);
    expect(payload.params.model_file).toBe("3d/t1_00001_.glb [output]");
    expect(payload.params._force_port).toBe(8188);
    expect(payload.params.front_z).toBeGreaterThan(0);
    expect(payload.params.side_x).toBeLessThan(0);
    expect(payload.params.back_z).toBeLessThan(0);
    expect(host.textContent).toContain("原模型未改动");
  });
});

it("invalidates the alignment and review when a crop is edited", async () => {
  await fixture(async (host, submit) => {
    await chooseSheet(host);
    await click(host, "对齐预览"); await settle();
    await act(async () => (host.querySelector('input[aria-label="确认三视角对齐"]') as HTMLInputElement).click());
    const input = numberInput(host, "背面宽度");
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => { setter.call(input, "60"); input.dispatchEvent(new Event("input", { bubbles: true })); });
    expect(host.querySelectorAll("figcaption")).toHaveLength(0);
    expect(host.querySelector('input[aria-label="确认三视角对齐"]')).toBeNull();
    expect(button(host, "投影烘焙并加入新模型").disabled).toBe(true);
    expect(submit).not.toHaveBeenCalled();
  });
});

it("warns about low-overlap views before confirmation", async () => {
  await fixture(async (host) => {
    await chooseSheet(host);
    // 把侧面裁到背面那格（宽 72 的块），比例和模型侧面（0.2 厚）不符
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    const x = numberInput(host, "侧面起点");
    await act(async () => { setter.call(x, "420"); x.dispatchEvent(new Event("input", { bubbles: true })); });
    const w = numberInput(host, "侧面宽度");
    await act(async () => { setter.call(w, "100"); w.dispatchEvent(new Event("input", { bubbles: true })); });
    await click(host, "对齐预览"); await settle();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("侧面吻合度低于");
  });
});
