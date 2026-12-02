// 人体摆姿面板：单人预设、镜像、注视、钉脚、双人预设与跨角色接触。
// 只发出意图，实际改骨骼由 Scene3DStage 负责（含撤销检查点）。
import { useState } from "react";
import { handPosePresets, pairPosePresets, singlePosePresets, type BodyPart, type HandPoseId, type Limb, type PairPoseId, type SinglePoseId } from "./humanPose";
import { humanAttachments, type HumanAttachmentId } from "./humanAttachments";

export const bodyPartLabels: Record<BodyPart, string> = {
  head: "头", chest: "胸口", chestBack: "后背正中", backL: "左后背", backR: "右后背",
  shoulderL: "左肩", shoulderR: "右肩", upperArmL: "左上臂", upperArmR: "右上臂",
  waist: "腰前", waistBack: "后腰", waistBackL: "左后腰", waistBackR: "右后腰", handL: "左手", handR: "右手",
};
export const limbLabels: Record<Limb, string> = { leftArm: "左手", rightArm: "右手", leftLeg: "左脚", rightLeg: "右脚" };

export interface HumanPosePanelProps {
  /** 场景里其它可识别人体（可作搭档）。 */
  partners: { id: string; name: string }[];
  /** 项目角色体型；null 表示尚未读取。 */
  cast?: { name: string; summary: string }[] | null;
  /** 当前人物已套用的角色名（套过就不能再套）。 */
  bakedCharacter?: string | null;
  onLoadCast?: () => void;
  onApplyCast?: (name: string) => void;
  /** 当前人物不是标准人体时才给：换成标准人体（保留位置、角色与体型）。 */
  onReplaceStandard?: (id: "male" | "female") => void;
  /** 当前人物身上的服装/道具剪影；配合 onAttachment 切换。 */
  attachments?: HumanAttachmentId[];
  onAttachment?: (id: HumanAttachmentId) => void;
  feetPinned: boolean;
  disabled?: boolean;
  onSingle: (id: SinglePoseId) => void;
  /** 人物有手指骨时才给；缺省则不显示手型。 */
  onHand?: (side: "left" | "right" | "both", id: HandPoseId) => void;
  onMirror: () => void;
  onLookAt: (target: "camera" | { partnerId: string }) => void;
  onPinFeet: (pinned: boolean) => void;
  /** 钉住双手、全身跟随、髋部旋转：给了回调才显示。 */
  handsPinned?: boolean;
  onPinHands?: (pinned: boolean) => void;
  fullBody?: boolean;
  onFullBody?: (on: boolean) => void;
  hipsRotate?: boolean;
  onHipsRotate?: (on: boolean) => void;
  onPair: (partnerId: string, id: PairPoseId) => void;
  onContact: (partnerId: string, limb: Limb, part: BodyPart) => void;
}

const button = "rounded-md bg-white/5 px-2 py-1 text-[11px] text-white/70 hover:bg-white/10 disabled:opacity-40";
const select = "w-full rounded-md border border-white/10 bg-black/30 px-1.5 py-1 text-[11px] text-white/80";

export default function HumanPosePanel({ partners, cast = null, bakedCharacter = null, onLoadCast, onApplyCast, onReplaceStandard, attachments = [], onAttachment, feetPinned, disabled, onSingle, onHand, onMirror, onLookAt, onPinFeet, handsPinned = false, onPinHands, fullBody = true, onFullBody, hipsRotate = false, onHipsRotate, onPair, onContact }: HumanPosePanelProps) {
  const [partnerId, setPartnerId] = useState("");
  const [castName, setCastName] = useState("");
  const chosenCast = cast?.some(item => item.name === castName) ? castName : cast?.[0]?.name ?? "";
  const [handSide, setHandSide] = useState<"left" | "right" | "both">("both");
  const [limb, setLimb] = useState<Limb>("rightArm");
  const [part, setPart] = useState<BodyPart>("shoulderL");
  const partner = partners.some(item => item.id === partnerId) ? partnerId : partners[0]?.id ?? "";
  return (
    <div className="space-y-2 rounded-md border border-white/10 p-2" data-testid="human-pose-panel">
      <p className="text-[11px] leading-4 text-white/45">人体工具：绿球拖手脚，蓝球拖肘/膝（钉脚时只转膝盖朝向，不钉时抬大腿），橙球弯上身/转头，黄球拖髋部。坐凳子：先「钉住双脚」，再把黄球往下往后拖，然后用蓝球调膝盖。预设只是起点，请再手动修正。</p>
      {onApplyCast && (
        <div className="space-y-1" data-testid="human-cast">
          {bakedCharacter ? (
            <p className="text-[11px] text-emerald-200/80">已套用体型：{bakedCharacter}（要换体型请重新放置人物）</p>
          ) : cast === null ? (
            <button type="button" disabled={disabled} className={`w-full ${button}`} onClick={onLoadCast}>读取项目角色体型</button>
          ) : cast.length === 0 ? (
            <p className="text-[11px] text-white/35">项目里没有角色</p>
          ) : (
            <div className="flex gap-1">
              <select aria-label="套用角色体型" className={select} value={chosenCast} onChange={event => setCastName(event.target.value)}>
                {cast.map(item => <option key={item.name} value={item.name}>{item.name}（{item.summary}）</option>)}
              </select>
              <button type="button" disabled={disabled || !chosenCast} className={`shrink-0 ${button}`} onClick={() => onApplyCast(chosenCast)}>套用体型</button>
            </div>
          )}
        </div>
      )}
      {onReplaceStandard && (
        <div className="flex gap-1" data-testid="human-replace-standard">
          <button type="button" disabled={disabled} className={`flex-1 ${button}`} onClick={() => onReplaceStandard("male")}>换成标准男性</button>
          <button type="button" disabled={disabled} className={`flex-1 ${button}`} onClick={() => onReplaceStandard("female")}>换成标准女性</button>
        </div>
      )}
      {onAttachment && (
        <div className="space-y-1" data-testid="human-attachments">
          <div className="text-[11px] text-white/50">服装/道具剪影（只表达轮廓；道具拿在右手，一次一件）</div>
          <div className="grid grid-cols-4 gap-1">
            {(Object.keys(humanAttachments) as HumanAttachmentId[]).map(id => {
              const worn = attachments.includes(id);
              return <button key={id} type="button" disabled={disabled} aria-pressed={worn} className={`${button} ${worn ? "bg-emerald-500/25 text-emerald-100" : ""}`} onClick={() => onAttachment(id)}>{humanAttachments[id].label}</button>;
            })}
          </div>
        </div>
      )}
      <div className="grid grid-cols-4 gap-1">
        {(Object.keys(singlePosePresets) as SinglePoseId[]).map(id => (
          <button key={id} type="button" disabled={disabled} className={button} onClick={() => onSingle(id)}>{singlePosePresets[id].label}</button>
        ))}
      </div>
      {onHand && (
        <div className="flex items-center gap-1" data-testid="human-hands">
          <select aria-label="手型左右" className={`w-14 shrink-0 ${select}`} value={handSide} onChange={event => setHandSide(event.target.value as typeof handSide)}>
            <option value="both">双手</option>
            <option value="left">左手</option>
            <option value="right">右手</option>
          </select>
          {(Object.keys(handPosePresets) as HandPoseId[]).map(id => (
            <button key={id} type="button" disabled={disabled} className={`flex-1 ${button}`} onClick={() => onHand(handSide, id)}>{handPosePresets[id].label}</button>
          ))}
        </div>
      )}
      <div className="flex gap-1">
        <button type="button" disabled={disabled} className={`flex-1 ${button}`} onClick={onMirror}>左右镜像</button>
        <button type="button" disabled={disabled} className={`flex-1 ${button}`} onClick={() => onLookAt("camera")}>看镜头</button>
        <button type="button" disabled={disabled} aria-pressed={feetPinned} className={`flex-1 ${button} ${feetPinned ? "bg-emerald-500/25 text-emerald-100" : ""}`} onClick={() => onPinFeet(!feetPinned)}>{feetPinned ? "已钉脚" : "钉住双脚"}</button>
      </div>
      {(onPinHands || onFullBody || onHipsRotate) && (
        <div className="flex gap-1" data-testid="human-ik-options">
          {onPinHands && <button type="button" disabled={disabled} aria-pressed={handsPinned} className={`flex-1 ${button} ${handsPinned ? "bg-emerald-500/25 text-emerald-100" : ""}`} onClick={() => onPinHands(!handsPinned)}>{handsPinned ? "已钉手" : "钉住双手"}</button>}
          {onFullBody && <button type="button" disabled={disabled} aria-pressed={fullBody} title="拖手够不着时，锁骨和脊柱跟着前倾" className={`flex-1 ${button} ${fullBody ? "bg-emerald-500/25 text-emerald-100" : ""}`} onClick={() => onFullBody(!fullBody)}>{fullBody ? "全身跟随" : "只动手臂"}</button>}
          {onHipsRotate && <button type="button" disabled={disabled} aria-pressed={hipsRotate} title="黄球：平移整个身体，或绕髋部旋转（转胯、侧身、躺倒）" className={`flex-1 ${button} ${hipsRotate ? "bg-emerald-500/25 text-emerald-100" : ""}`} onClick={() => onHipsRotate(!hipsRotate)}>{hipsRotate ? "髋：旋转" : "髋：平移"}</button>}
        </div>
      )}
      <div className="space-y-1 border-t border-white/10 pt-2">
        <div className="text-[11px] text-white/50">双人（当前人物为 A，不动；搭档 B 会被移到相应站位）</div>
        {partners.length === 0 ? (
          <p className="text-[11px] text-white/35">场景里还没有第二个可识别的人体</p>
        ) : (
          <>
            <select aria-label="搭档" className={select} value={partner} onChange={event => setPartnerId(event.target.value)}>
              {partners.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
            </select>
            <div className="grid grid-cols-3 gap-1">
              {(Object.keys(pairPosePresets) as PairPoseId[]).map(id => (
                <button key={id} type="button" disabled={disabled || !partner} className={button} onClick={() => onPair(partner, id)}>{pairPosePresets[id].label}</button>
              ))}
            </div>
            <button type="button" disabled={disabled || !partner} className={`w-full ${button}`} onClick={() => onLookAt({ partnerId: partner })}>看向搭档</button>
            <div className="flex items-center gap-1">
              <select aria-label="接触肢体" className={select} value={limb} onChange={event => setLimb(event.target.value as Limb)}>
                {(Object.keys(limbLabels) as Limb[]).map(key => <option key={key} value={key}>{limbLabels[key]}</option>)}
              </select>
              <span className="text-[11px] text-white/40">贴到</span>
              <select aria-label="搭档部位" className={select} value={part} onChange={event => setPart(event.target.value as BodyPart)}>
                {(Object.keys(bodyPartLabels) as BodyPart[]).map(key => <option key={key} value={key}>{bodyPartLabels[key]}</option>)}
              </select>
            </div>
            <button type="button" disabled={disabled || !partner} className={`w-full ${button}`} onClick={() => onContact(partner, limb, part)}>贴上接触</button>
          </>
        )}
      </div>
    </div>
  );
}
