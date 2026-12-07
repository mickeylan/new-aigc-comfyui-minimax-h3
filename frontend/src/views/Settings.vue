<template>
  <div class="page fade-up">
    <div class="settings-hero">
      <div class="settings-hero-icon">⚡</div>
      <div>
        <span class="hero-eyebrow">平台设置</span>
        <h1>平台设置</h1>
        <p>配置文生文、文生图、配音等服务提供商。切换文生文模型后，所有剧本生成功能将使用新的模型。</p>
      </div>
    </div>

    <!-- 文生文 Provider 选择 -->
    <div class="card settings-card">
      <div class="section-head">
        <div>
          <h2>文生文 · 模型选择</h2>
          <p class="hint">选择用于剧本生成、场景拆分、扩写的文本生成模型</p>
        </div>
        <span class="badge" :class="saved ? 'badge-green' : 'badge-gray'">{{ saved ? '已保存' : '未保存' }}</span>
      </div>

      <div class="provider-selector">
        <div class="provider-option" :class="{ active: form.text_provider === 'volcano' }" @click="form.text_provider = 'volcano'">
          <div class="provider-icon">🌋</div>
          <div class="provider-info">
            <strong>火山引擎 Ark</strong>
            <span>在线大模型 · DeepSeek / Doubao 等</span>
          </div>
          <div class="provider-check" v-if="form.text_provider === 'volcano'">✓</div>
        </div>
        <div class="provider-option" :class="{ active: form.text_provider === 'llama' }" @click="form.text_provider = 'llama'">
          <div class="provider-icon">🦙</div>
          <div class="provider-info">
            <strong>llama.cpp (本地)</strong>
            <span>OpenAI-compatible · Qwen / Llama 等</span>
          </div>
          <div class="provider-check" v-if="form.text_provider === 'llama'">✓</div>
        </div>
        <div class="provider-option" :class="{ active: form.text_provider === 'minimax_coding' }" @click="form.text_provider = 'minimax_coding'">
          <div class="provider-icon">⌨️</div>
          <div class="provider-info">
            <strong>MiniMax Coding Plan</strong>
            <span>国内 OpenAI 兼容文本模型</span>
          </div>
          <div class="provider-check" v-if="form.text_provider === 'minimax_coding'">✓</div>
        </div>
      </div>

      <!-- 火山引擎配置 -->
      <div v-if="form.text_provider === 'volcano'" class="provider-config">
        <h3>火山引擎 Ark 配置</h3>
        <p class="hint">前往 <a href="https://console.volcengine.com/ark" target="_blank" rel="noopener">火山方舟控制台</a> 创建 API Key，并在「开通管理」中开通所需模型</p>
        <div class="form-grid">
          <div class="field span-2">
            <label for="api_key">API Key <span class="req">必填</span></label>
            <div class="key-row">
              <input id="api_key" v-model="form.volc_api_key" type="password" class="input" autocomplete="off"
                :placeholder="apiKeyPlaceholder" />
              <button type="button" class="btn btn-sm btn-ghost" @click="showKey = !showKey">
                {{ showKey ? '隐藏' : '显示' }}
              </button>
            </div>
            <div class="field-hint">打码显示时保存不会覆盖原 Key</div>
          </div>
          <div class="field span-2">
            <label for="base_url">接口地址</label>
            <input id="base_url" v-model="form.volc_base_url" type="text" class="input" />
          </div>
          <div class="field">
            <label for="text_model">文生文模型</label>
            <input id="text_model" v-model="form.volc_text_model" type="text" class="input" placeholder="deepseek-v4-flash-260425" />
            <div class="field-hint">用于剧本 / 分镜生成</div>
          </div>
        </div>
      </div>

      <!-- llama.cpp 配置 -->
      <div v-if="form.text_provider === 'llama'" class="provider-config">
        <h3>llama.cpp 配置</h3>
        <p class="hint">配置本地运行的 llama.cpp 服务器（需支持 OpenAI-compatible API，即 <code>/v1/chat/completions</code> 端点）</p>
        <div class="form-grid">
          <div class="field span-2">
            <label for="llama_base_url">服务器地址</label>
            <input id="llama_base_url" v-model="form.llama_base_url" type="text" class="input" placeholder="http://localhost:8080/v1" />
            <div class="field-hint">llama.cpp 服务器的 base URL，需包含 /v1</div>
          </div>
          <div class="field">
            <label for="llama_model">模型名称</label>
            <input id="llama_model" v-model="form.llama_model" type="text" class="input" placeholder="qwen3.5-9b" />
            <div class="field-hint">与服务器启动时加载的模型名一致</div>
          </div>
        </div>
      </div>

      <div v-if="form.text_provider === 'minimax_coding'" class="provider-config">
        <h3>MiniMax Coding Plan 配置</h3>
        <p class="hint">按 OpenAI-compatible <code>/chat/completions</code> 接口调用，仅用于创作方案、剧本拆分和扩写。</p>
        <div class="form-grid">
          <div class="field span-2">
            <label for="minimax_coding_api_key">API Key <span class="req">必填</span></label>
            <input id="minimax_coding_api_key" v-model="form.minimax_coding_api_key" type="password" class="input" autocomplete="off" :placeholder="miniMaxKeyPlaceholder" />
          </div>
          <div class="field span-2">
            <label for="minimax_coding_base_url">OpenAI 兼容 Base URL <span class="req">必填</span></label>
            <input id="minimax_coding_base_url" v-model="form.minimax_coding_base_url" type="text" class="input" placeholder="填写 Coding Plan 提供的 .../v1 地址" />
          </div>
          <div class="field">
            <label for="minimax_coding_model">模型名称</label>
            <input id="minimax_coding_model" v-model="form.minimax_coding_model" type="text" class="input" placeholder="MiniMax-M2.5" />
          </div>
          <div class="field">
            <label for="minimax_coding_reasoning_effort">思考深度</label>
            <select id="minimax_coding_reasoning_effort" v-model="form.minimax_coding_reasoning_effort" class="input">
              <option value="">不指定（模型默认）</option>
              <option value="low">low（最快）</option>
              <option value="medium">medium</option>
              <option value="high">high</option>
              <option value="xhigh">xhigh</option>
              <option value="max">max（最慢）</option>
            </select>
            <div class="field-hint">MiniMax-M4 / M3.1-Flash 不指定时按 max 思考，最慢；M3 会忽略此项。思考越深单次越慢，超过 4 分半会直接报错停止。</div>
          </div>
        </div>
      </div>

      <div class="provider-config">
        <label class="vision-switch"><input v-model="form.text_provider_vision" type="checkbox" true-value="true" false-value="false" /> 当前文本模型支持看图</label>
        <p class="hint">默认关闭。只有打开后才会把截图或首帧图片发给上面选中的文本模型（用于「从截图提取风格」和首帧润色）；系统不会按模型名猜测，模型不支持看图时会直接显示接口报错。</p>
      </div>

      <div class="provider-config">
        <label class="vision-switch"><input v-model="form['experimental.topview']" type="checkbox" true-value="true" false-value="false" /> 实验：俯视调度</label>
        <p class="hint">默认关闭。打开后可为场景资产生成俯视结构图，并在人物站位中推演本 Scene 结尾的俯视调度；俯视图只在 H3 参考槽位有空余时作为可选参考注入。是否默认开启需先做 3 个 Scene 的 A/B 对比。</p>
      </div>

      <div v-if="error" class="notice error-notice">{{ error }}</div>
      <div v-if="success" class="notice success-notice">{{ success }}</div>

      <div class="actions-row">
        <button class="btn btn-lg" :disabled="saving" @click="save">
          {{ saving ? '保存中…' : '保存配置' }}
        </button>
        <button class="btn btn-secondary" :disabled="testing || saving" @click="test('text')">
          {{ testing === 'text' ? '测试中…' : '测试文生文' }}
        </button>
        <div v-if="testResult" class="test-result" :class="{ ok: testResultOk }">
          <span class="dot" :class="testResultOk ? 'dot-green' : 'dot-red'"></span>{{ testResult }}
        </div>
      </div>
    </div>

    <div class="card settings-card">
      <div class="section-head"><div><h2>IndexTTS 2.5 · 执行方式</h2><p class="hint">默认使用ComfyUI集群；Rust本地模式仅在用户明确选择时启用，不会在集群失败后静默回退。</p></div><span class="badge" :class="form.index_tts_available==='true'?'badge-green':'badge-gray'">{{form.index_tts_execution_mode==='disabled'?'已关闭':(form.index_tts_available==='true'?'可用':'待检查')}}</span></div>
      <div class="provider-selector index-tts-modes">
        <button type="button" class="provider-option" :class="{active:form.index_tts_execution_mode==='comfyui'}" @click="form.index_tts_execution_mode='comfyui'">
          <span class="provider-icon">🖧</span><span class="provider-info"><strong>ComfyUI集群（默认）</strong><span>按节点能力、队列和GPU负载调度Python IndexTTS ComfyUI工作流</span></span><span v-if="form.index_tts_execution_mode==='comfyui'" class="provider-check">✓</span>
        </button>
        <button type="button" class="provider-option" :class="{active:form.index_tts_execution_mode==='native_local'}" @click="form.index_tts_execution_mode='native_local'">
          <span class="provider-icon">🦀</span><span class="provider-info"><strong>Rust本地</strong><span>当前后端进程直接调用本机DLL，仅用于明确选择的本机运行/诊断</span></span><span v-if="form.index_tts_execution_mode==='native_local'" class="provider-check">✓</span>
        </button>
        <button type="button" class="provider-option" :class="{active:form.index_tts_execution_mode==='disabled'}" @click="form.index_tts_execution_mode='disabled'">
          <span class="provider-icon">⏸</span><span class="provider-info"><strong>关闭IndexTTS</strong><span>不提交本地或集群IndexTTS任务</span></span><span v-if="form.index_tts_execution_mode==='disabled'" class="provider-check">✓</span>
        </button>
      </div>
      <div class="index-tts-status">
        <span>当前模式：<b>{{indexTTSModeLabel}}</b></span><span>设备：{{form.index_tts_device || ('GPU '+(form.index_tts_device_index||0))}}</span><span v-if="form.index_tts_runtime_version">Runtime {{form.index_tts_runtime_version}}</span>
        <p v-if="form.index_tts_error" class="notice error-notice">{{form.index_tts_error}}</p>
      </div>
      <div class="actions-row"><button class="btn" :disabled="saving" @click="save">{{saving?'保存中…':'保存IndexTTS执行方式'}}</button></div>
    </div>

    <!-- 火山引擎 文生图配置（始终显示） -->
    <div class="card settings-card">
      <div class="section-head">
        <div>
          <h2>火山引擎 · 图生图</h2>
          <p class="hint">配置用于分镜画面生成的文生图模型（以角色标准人像图为底）</p>
        </div>
      </div>

      <div class="form-grid">
        <div class="field">
          <label for="image_model">文生图模型</label>
          <input id="image_model" v-model="form.volc_image_model" type="text" class="input" placeholder="doubao-seedream-5-0-260128" />
          <div class="field-hint">用于分镜画面生成</div>
        </div>
        <div class="field">
          <label for="image_size">画面尺寸</label>
          <select id="image_size" v-model="form.volc_image_size" class="input">
            <option value="1920x1920">1920x1920（最低要求，默认）</option>
            <option value="2k">2K（高清，慢）</option>
            <option value="3k">3K（更清晰）</option>
            <option value="4k">4K（超清，最慢）</option>
          </select>
        </div>
        <div class="field">
          <label for="video_concurrency">视频生成并发数</label>
          <input id="video_concurrency" v-model.number="form.video_concurrency" type="number" min="1" :max="instanceCount || undefined" class="input" placeholder="4" />
          <div class="field-hint">同时生成的视频任务数（默认 4，动态生效）；上限为已登记的 ComfyUI 实例数{{ instanceCount ? `（当前 ${instanceCount} 个）` : '' }}</div>
        </div>
        <div class="field">
          <label for="video_resolution">视频分辨率</label>
          <select id="video_resolution" v-model="form.video_resolution" class="input">
            <option value="480p">480p（测试机默认，最快）</option>
            <option value="720p">720p（较清晰）</option>
            <option value="1080p">1080p（更清晰）</option>
            <option value="2k">2K（最清晰，慢）</option>
          </select>
          <div class="field-hint">场景视频生成分辨率；越高越慢、显存越大</div>
        </div>
        <div class="field">
          <label for="h3_max_duration_seconds">MiniMax H3 单任务时长上限（秒）</label>
          <input id="h3_max_duration_seconds" v-model.number="form.h3_max_duration_seconds" type="number" :min="modelLimits.scene_min_seconds" :max="modelLimits.scene_max_seconds" step="1" class="input" />
          <div class="field-hint">默认{{modelLimits.shot_max_seconds}}秒。超过{{modelLimits.shot_max_seconds}}秒只用于已实测的高显存实例；本机约{{modelLimits.h3_reference_gpu_memory_gb}}GB显存不建议提高，{{modelLimits.h3_high_risk_seconds}}秒以上通常风险很高。该设置是执行门禁，不改变内部Shot规则（单镜不超过{{modelLimits.shot_max_seconds}}秒，反应/细节镜头可短于{{modelLimits.shot_typical_min_seconds}}秒）。</div>
        </div>
        <div class="field">
          <label for="comfy_output_subfolders">ComfyUI 输出子目录（恢复素材用）</label>
          <input id="comfy_output_subfolders" v-model.trim="form.comfy_output_subfolders" type="text" class="input" placeholder="例如 krea2, storyboard_candidates" />
          <div class="field-hint">逗号分隔的相对子目录，位于 ComfyUI 的 output 目录下。清空 input 后恢复素材时，先按任务记录的实际子目录查找，再依次尝试这里配置的目录；留空则只使用任务记录。不要填写绝对路径或盘符。</div>
        </div>
      </div>

      <div class="actions-row">
        <button class="btn btn-secondary" :disabled="testing || saving" @click="test('image')">
          {{ testing === 'image' ? '测试中…' : '测试文生图' }}
        </button>
        <button class="btn btn-danger" :disabled="restarting" @click="restartAll">
          {{ restarting ? '重启中…' : '重启全部' }}
        </button>
      </div>
    </div>

    <!-- 阿里云 TTS 后期配音 -->
    <div class="card settings-card ali-tts-card">
      <div class="section-head">
        <div>
          <h2>后期配音 · 阿里云 TTS</h2>
          <p class="hint">使用阿里云百炼语音合成（qwen3-tts-flash 等）为对白生成配音，支持按角色配置不同音色</p>
        </div>
        <span class="badge" :class="aliConfigured ? 'badge-green' : 'badge-gray'">{{ aliConfigured ? '已配置' : '未配置' }}</span>
      </div>

      <div class="form-grid">
        <div class="field span-2">
          <label for="ali_api_key">阿里云 API Key</label>
          <div class="key-row">
            <input id="ali_api_key" v-model="form.ali_api_key" type="password" class="input" autocomplete="off"
              :placeholder="aliKeyPlaceholder" />
            <button type="button" class="btn btn-sm btn-ghost" @click="showAliKey = !showAliKey">
              {{ showAliKey ? '隐藏' : '显示' }}
            </button>
          </div>
          <div class="field-hint">打码显示时保存不会覆盖原 Key</div>
        </div>
        <div class="field span-2">
          <label for="ali_base_url">接口地址</label>
          <input id="ali_base_url" v-model="form.ali_base_url" type="text" class="input" />
        </div>
        <div class="field">
          <label for="ali_tts_model">TTS 模型</label>
          <input id="ali_tts_model" v-model="form.ali_tts_model" type="text" class="input" placeholder="qwen3-tts-flash" />
          <div class="field-hint">可用：qwen3-tts-flash / qwen3-tts-instruct-flash / qwen-tts</div>
        </div>
        <div class="field">
          <label for="ali_tts_voice">默认音色</label>
          <select id="ali_tts_voice" v-model="form.ali_tts_voice" class="input">
            <option value="" disabled>请选择默认音色…</option>
            <optgroup label="👩 女声（推荐）">
              <option value="Cherry">Cherry · 甜美清澈（推荐女主）</option>
              <option value="Serena">Serena · 温柔成熟</option>
              <option value="Chelsie">Chelsie · 清爽知性</option>
            </optgroup>
            <optgroup label="👨 男声（推荐）">
              <option value="Ethan">Ethan · 沉稳磁性（推荐男主）</option>
            </optgroup>
          </select>
          <div class="field-hint">对白未指定角色音色时使用；角色卡可单独设置音色</div>
        </div>
        <div class="field">
          <label for="ali_voice_male">男声默认音色</label>
          <select id="ali_voice_male" v-model="form.ali_voice_male" class="input">
            <option value="" disabled>请选择男声音色…</option>
            <option value="Ethan">Ethan · 沉稳磁性（推荐）</option>
          </select>
          <div class="field-hint">男角色（男主/皇帝/太子等）自动使用，无需逐个配置</div>
        </div>
        <div class="field span-2">
          <label>角色音色映射（JSON，可为空）</label>
          <textarea id="ali_tts_style" v-model="aliStyleText" class="textarea" rows="3"
            placeholder='{"林晓":"Cherry","柳如烟":"Serena"}'></textarea>
          <div class="field-hint">可选：为指定角色固定音色（优先级最高）；未配置时男角色自动用男声、女角色自动用女声默认音色</div>
        </div>
        <div class="field span-2">
          <label>额外参数（JSON，可为空）</label>
          <textarea id="ali_tts_extra" v-model="aliExtraText" class="textarea" rows="2"
            placeholder='{"speed":1.0}'></textarea>
          <div class="field-hint">如语速 speed、情感等模型支持参数</div>
        </div>
      </div>

      <div class="actions-row">
        <button class="btn btn-secondary" :disabled="testing || saving" @click="test('tts')">
          {{ testing === 'tts' ? '测试中…' : '🔊 测试配音' }}
        </button>
        <div v-if="testResult" class="test-result" :class="{ ok: testResultOk }">
          <span class="dot" :class="testResultOk ? 'dot-green' : 'dot-red'"></span>{{ testResult }}
        </div>
      </div>
    </div>

    <div class="card info-card">
      <h2>模型分工</h2>
      <div class="pipeline">
        <div class="pipe-step">
          <span class="pipe-icon icon-purple">✍</span>
          <div><strong>文生文</strong><p>剧本生成<br>场景拆分</p></div>
        </div>
        <span class="pipe-arrow">→</span>
        <div class="pipe-step">
          <span class="pipe-icon icon-orange">🖼</span>
          <div><strong>图生图</strong><p>分镜画面<br>（角色人像图为底）</p></div>
        </div>
        <span class="pipe-arrow">→</span>
        <div class="pipe-step">
          <span class="pipe-icon icon-teal">🎬</span>
          <div><strong>图生视频</strong><p>本地 L40<br>MiniMax H3</p></div>
        </div>
        <span class="pipe-arrow">→</span>
        <div class="pipe-step">
          <span class="pipe-icon icon-green">✂</span>
          <div><strong>合并成片</strong><p>ffmpeg 拼接<br>输出成片</p></div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { useAppStore } from '../stores/app'
import { MODEL_LIMIT_DEFAULTS, mergeModelLimits } from '../utils/modelLimits.js'

const store = useAppStore()
// 视频并发上限跟随实例数（config.yaml 的 gpu_count），不再写死 8
const instanceCount = computed(() => store.instances.length)

const form = ref({})
const saved = ref(false)
const saving = ref(false)
const testing = ref('')
const error = ref('')
const success = ref('')
const showKey = ref(false)
const showAliKey = ref(false)
const testResult = ref('')
const testResultOk = ref(false)
const restarting = ref(false)
const aliStyleText = ref('{}')
const aliExtraText = ref('{}')
const aliKeyPlaceholder = ref('')
const miniMaxKeyPlaceholder = ref('')

const apiKeyPlaceholder = ref('')
const modelLimits = ref({ ...MODEL_LIMIT_DEFAULTS })

const aliConfigured = computed(() => !!(form.value.ali_api_key || aliKeyPlaceholder.value))
const indexTTSModeLabel = computed(() => ({ comfyui:'ComfyUI集群', native_local:'Rust本地', disabled:'已关闭' }[form.value.index_tts_execution_mode] || 'ComfyUI集群'))

onMounted(async () => {
  api.modelCapabilities().then(({ data }) => { modelLimits.value = mergeModelLimits(data) }).catch(() => {})
  if (!store.instances.length) api.instances().then(({ data }) => { if (Array.isArray(data)) store.instances = data }).catch(() => {})
  try {
    const { data } = await api.settings()
    form.value = { ...data }
    if (!['comfyui','native_local','disabled'].includes(form.value.index_tts_execution_mode)) form.value.index_tts_execution_mode = 'comfyui'
    // 确保 text_provider 有默认值
    if (!form.value.text_provider) {
      form.value.text_provider = 'volcano'
    }
    // 设置 llama 默认值
    if (!form.value.llama_base_url) {
      form.value.llama_base_url = 'http://localhost:8080/v1'
    }
    if (!form.value.llama_model) {
      form.value.llama_model = 'qwen3.5-9b'
    }
    if (!form.value.minimax_coding_model) {
      form.value.minimax_coding_model = 'MiniMax-M2.5'
    }
    if (!form.value.h3_max_duration_seconds) {
      form.value.h3_max_duration_seconds = modelLimits.value.shot_max_seconds
    }
    aliStyleText.value = data.ali_tts_style || '{}'
    aliExtraText.value = data.ali_tts_extra || '{}'
    if (data.volc_api_key && data.volc_api_key.includes('****')) {
      apiKeyPlaceholder.value = data.volc_api_key
      form.value.volc_api_key = ''
    }
    if (data.ali_api_key && data.ali_api_key.includes('****')) {
      aliKeyPlaceholder.value = data.ali_api_key
      form.value.ali_api_key = ''
    }
    if (data.minimax_coding_api_key && data.minimax_coding_api_key.includes('****')) {
      miniMaxKeyPlaceholder.value = data.minimax_coding_api_key
      form.value.minimax_coding_api_key = ''
    }
  } catch (e) {
    error.value = e.response?.data?.error || '读取设置失败'
  }
})

async function save(showFeedback = true) {
  error.value = ''
  success.value = ''
  saving.value = true
  try {
    const payload = { ...form.value }
    if (!payload.volc_api_key) delete payload.volc_api_key
    if (!payload.ali_api_key) delete payload.ali_api_key
    if (!payload.minimax_coding_api_key) delete payload.minimax_coding_api_key
    if (payload.video_concurrency != null) {
      if (instanceCount.value && Number(payload.video_concurrency) > instanceCount.value) throw new Error(`视频生成并发数不能超过实例数 ${instanceCount.value}`)
      payload.video_concurrency = String(payload.video_concurrency)
    }
    if (payload.h3_max_duration_seconds != null) payload.h3_max_duration_seconds = String(payload.h3_max_duration_seconds)
    // 校验 JSON
    try { JSON.parse(aliStyleText.value) } catch { throw new Error('角色音色映射不是合法 JSON') }
    try { JSON.parse(aliExtraText.value) } catch { throw new Error('额外参数不是合法 JSON') }
    payload.ali_tts_style = aliStyleText.value
    payload.ali_tts_extra = aliExtraText.value
    await api.saveSettings(payload)
    saved.value = true
    if (showFeedback) {
      success.value = '配置已保存，立即生效'
      setTimeout(() => { success.value = '' }, 3000)
    }
    if (form.value.volc_api_key) apiKeyPlaceholder.value = ''
    if (form.value.ali_api_key) aliKeyPlaceholder.value = ''
    if (form.value.minimax_coding_api_key) miniMaxKeyPlaceholder.value = ''
    return true
  } catch (e) {
    error.value = e.response?.data?.error || e.message || '保存失败'
    return false
  } finally {
    saving.value = false
  }
}

async function test(type) {
  error.value = ''
  success.value = ''
  testResult.value = ''
  testing.value = type
  try {
    // 文本 provider 选择和连接参数必须先持久化；否则后端会测试上一次保存的 provider。
    if (type === 'text' && !(await save(false))) return
    const { data } = type === 'text' ? await api.testText() : type === 'tts' ? await api.testTTS() : await api.testImage()
    testResultOk.value = data.ok
    testResult.value = data.message
  } catch (e) {
    testResultOk.value = false
    testResult.value = e.response?.data?.error || '测试失败'
  } finally {
    testing.value = ''
  }
}

async function restartAll() {
  if (!confirm('确定重启全部 ComfyUI 实例？正在执行的任务会被中断，重启约需数分钟。')) return
  error.value = ''
  success.value = ''
  restarting.value = true
  try {
    await api.restartAll()
    success.value = '重启指令已下发，全部实例正在重启（异步执行，可在实例页查看状态）'
    setTimeout(() => { success.value = '' }, 5000)
  } catch (e) {
    error.value = e.response?.data?.error || '重启指令下发失败'
  } finally {
    restarting.value = false
  }
}
</script>

<style scoped>
.settings-hero {
  display: flex;
  align-items: center;
  gap: 20px;
  padding: 28px 0 20px;
}
.settings-hero-icon {
  width: 64px;
  height: 64px;
  border-radius: 18px;
  background: var(--gradient);
  color: #fff;
  font-size: 28px;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 12px 30px rgba(0, 122, 255, 0.25);
  flex: 0 0 auto;
}
.hero-eyebrow {
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 1.5px;
  color: var(--accent);
}
.settings-hero h1 { margin: 4px 0 6px; font-size: 28px; }
.settings-hero p { color: var(--text-secondary); margin: 0; font-size: 14px; }
.settings-card { padding: 28px; margin-bottom: 20px; }
.section-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 22px; gap: 16px; }
.section-head h2 { margin: 0 0 4px; }
.section-head .hint { margin: 0; color: var(--text-secondary); font-size: 13px; }
.section-head .hint a { color: var(--accent); }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 18px; }
.span-2 { grid-column: span 2; }
.field label { display: block; font-size: 13px; font-weight: 600; margin-bottom: 6px; color: var(--text); }
.field .req { color: var(--red, #ff3b30); margin-left: 4px; }
.field-hint { font-size: 12px; color: var(--text-tertiary); margin-top: 5px; }
.key-row { display: flex; gap: 8px; }
.key-row .input { flex: 1; }
.actions-row { display: flex; align-items: center; gap: 10px; margin-top: 24px; flex-wrap: wrap; }
.notice { border-radius: 12px; padding: 12px 16px; font-size: 13px; margin-top: 16px; }
.error-notice { background: rgba(255, 69, 58, 0.1); color: var(--red); }
.success-notice { background: rgba(48, 209, 88, 0.12); color: #1d9e45; }
.test-result { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 500; color: var(--text-secondary); }
.dot { width: 8px; height: 8px; border-radius: 50%; }
.dot-green { background: var(--green); }
.dot-red { background: var(--red, #ff3b30); }
.test-result.ok { color: var(--green); }
.info-card { padding: 24px 28px; }
.info-card h2 { margin: 0 0 20px; font-size: 18px; }
.pipeline { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; }
.pipe-step { display: flex; align-items: center; gap: 12px; background: rgba(0, 0, 0, 0.035); border-radius: 14px; padding: 12px 16px; }
.pipe-icon { width: 40px; height: 40px; border-radius: 11px; display: flex; align-items: center; justify-content: center; font-size: 18px; color: #fff; }
.icon-purple { background: var(--purple, #af52de); }
.icon-orange { background: #ff9500; }
.icon-teal { background: #30b0c7; }
.icon-green { background: var(--green); }
.pipe-step strong { font-size: 14px; }
.pipe-step p { margin: 3px 0 0; font-size: 12px; color: var(--text-secondary); }
.pipe-arrow { color: var(--text-tertiary); font-size: 18px; }

/* Provider selector */
.provider-selector {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  margin-bottom: 24px;
}
.provider-option {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 18px;
  border: 2px solid var(--border, #e5e5e5);
  border-radius: 14px;
  cursor: pointer;
  transition: all 0.2s;
}
.provider-option:hover {
  border-color: var(--accent);
  background: rgba(0, 122, 255, 0.03);
}
.provider-option.active {
  border-color: var(--accent);
  background: rgba(0, 122, 255, 0.06);
}
.provider-icon {
  font-size: 32px;
  line-height: 1;
}
.provider-info {
  flex: 1;
}
.provider-info strong {
  display: block;
  font-size: 15px;
  margin-bottom: 4px;
}
.provider-info span {
  font-size: 12px;
  color: var(--text-secondary);
}
.provider-check {
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: var(--accent);
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 14px;
  font-weight: bold;
}

/* Provider config section */
.provider-config {
  padding-top: 20px;
  border-top: 1px solid var(--border, #e5e5e5);
  margin-bottom: 20px;
}
.provider-config h3 {
  margin: 0 0 8px;
  font-size: 16px;
}
.provider-config .hint {
  margin: 0 0 16px;
  color: var(--text-secondary);
  font-size: 13px;
}
.provider-config .hint a {
  color: var(--accent);
}
.provider-config code {
  background: rgba(0,0,0,0.06);
  padding: 2px 6px;
  border-radius: 4px;
  font-family: monospace;
  font-size: 12px;
}

@media (max-width: 780px) {
  .form-grid { grid-template-columns: 1fr; }
  .span-2 { grid-column: span 1; }
  .pipeline { flex-direction: column; align-items: flex-start; }
  .pipe-arrow { transform: rotate(90deg); }
  .provider-selector { grid-template-columns: 1fr; }
}
</style>
