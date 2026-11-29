/** Decode requested WebM frames; brightness is evidence, never perceptual or audio approval. */
export type WebmFrameSample = { seconds: number; width: number; height: number; meanLuma: number; nonBlackRatio: number; error?: string };
export type WebmFrameReport = { samples: WebmFrameSample[]; duration: number | null; decoded: boolean; detail?: string };
type VideoLike = { videoWidth: number; videoHeight: number; duration: number; currentTime: number; readyState?: number;
  addEventListener: (type: string, listener: () => void) => void; removeEventListener: (type: string, listener: () => void) => void;
  pause?: () => void; src?: string; load?: () => void; removeAttribute?: (name: string) => void };
export type FrameDeps = { createVideo: () => VideoLike; createCanvas: (width: number, height: number) => { width: number; height: number;
  getContext: (id: '2d') => { drawImage: (source: unknown, x: number, y: number, w: number, h: number) => void;
    getImageData: (x: number, y: number, w: number, h: number) => { data: Uint8ClampedArray } } | null } | null;
  createUrl?: (blob: Blob) => string; revokeUrl?: (url: string) => void; timeoutMs?: number };

/** Subscribe before starting the operation, including synchronous load errors in adapters. */
function waitFor(video: VideoLike, type: string, timeoutMs: number, start?: () => void) {
  return new Promise<void>((resolve, reject) => {
    const cleanup = () => { clearTimeout(timer); video.removeEventListener(type, done); video.removeEventListener('error', fail); };
    const done = () => { cleanup(); resolve(); };
    const fail = () => { cleanup(); reject(Error('视频解码失败（媒体错误）')); };
    const timer = setTimeout(() => { cleanup(); reject(Error(`等待视频${type === 'loadedmetadata' ? '元数据' : '帧数据'}超时`)); }, timeoutMs);
    video.addEventListener(type, done); video.addEventListener('error', fail);
    try { start?.(); } catch (cause) { cleanup(); reject(cause); }
  });
}

/** 1–8 distinct finite timestamps, <=64MiB input, <=160×160 readback pixels per frame. */
export async function decodeWebmFrames(blob: Blob, seconds: readonly number[], deps: FrameDeps): Promise<WebmFrameReport> {
  const times = [...new Set(seconds)].sort((a, b) => a - b);
  if (!times.length || times.length > 8 || times.some(value => !Number.isFinite(value) || value < 0)) {
    return { samples: [], duration: null, decoded: false, detail: '需要1–8个有效的非负采样时刻' };
  }
  if (blob.size > 64 * 1024 * 1024) return { samples: [], duration: null, decoded: false, detail: '视频超过64MiB上限' };
  const timeoutMs = deps.timeoutMs ?? 4000;
  const samples: WebmFrameSample[] = [];
  let video: VideoLike | undefined, url: string | undefined, duration: number | null = null;
  try {
    video = deps.createVideo();
    url = (deps.createUrl ?? URL.createObjectURL)(blob);
    const media = video;
    await waitFor(media, 'loadedmetadata', timeoutMs, () => { media.src = url!; media.load?.(); });
    duration = Number.isFinite(media.duration) && media.duration > 0 ? media.duration : null;
    if (!Number.isFinite(media.videoWidth) || !Number.isFinite(media.videoHeight) || media.videoWidth <= 0 || media.videoHeight <= 0) throw Error('视频尺寸无效，未解码视频帧');
    for (const seconds of times) {
      if (duration !== null && seconds >= duration) {
        samples.push({ seconds, width: 0, height: 0, meanLuma: 0, nonBlackRatio: 0, error: '采样时刻超出视频时长' }); continue;
      }
      // Seeking to the existing time (especially 0) need not emit seeked in a browser.
      if (Math.abs(media.currentTime - seconds) > 1e-7) {
        await waitFor(media, 'seeked', timeoutMs, () => { media.currentTime = seconds; });
      }
      if (media.readyState !== undefined && media.readyState < 2) await waitFor(media, 'loadeddata', timeoutMs);
      const scale = Math.min(1, 160 / media.videoWidth, 160 / media.videoHeight);
      const width = Math.max(1, Math.round(media.videoWidth * scale)), height = Math.max(1, Math.round(media.videoHeight * scale));
      const canvas = deps.createCanvas(width, height), context = canvas?.getContext('2d');
      if (!canvas || !context) throw Error('无法创建画布，未解码视频帧');
      context.drawImage(media, 0, 0, width, height);
      const data = context.getImageData(0, 0, width, height).data;
      if (data.length !== width * height * 4) throw Error('视频帧像素数据长度不符');
      let luma = 0, nonBlack = 0;
      for (let index = 0; index < data.length; index += 4) {
        const value = data[index]! * 0.2126 + data[index + 1]! * 0.7152 + data[index + 2]! * 0.0722;
        luma += value; if (value > 16) nonBlack++;
      }
      const pixels = width * height;
      samples.push({ seconds, width, height, meanLuma: Math.round(luma / pixels * 100) / 100, nonBlackRatio: Math.round(nonBlack / pixels * 1e4) / 1e4 });
    }
    const decoded = samples.length === times.length && samples.every(sample => !sample.error);
    return { samples, duration, decoded, ...(!decoded ? { detail: '部分采样时刻未解码，不能视为全部通过' } : {}) };
  } catch (cause) {
    return { samples, duration, decoded: false, detail: cause instanceof Error ? cause.message : String(cause) };
  } finally {
    try { video?.pause?.(); video?.removeAttribute?.('src'); video?.load?.(); }
    finally { if (url !== undefined) (deps.revokeUrl ?? URL.revokeObjectURL)(url); }
  }
}
