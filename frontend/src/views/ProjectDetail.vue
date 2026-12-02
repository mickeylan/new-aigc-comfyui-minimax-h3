<template>
  <div class="page fade-up" v-if="project">
    <!-- 项目头 -->
    <div class="project-head">
      <div>
        <div class="head-links">
          <router-link to="/projects" class="back">← 全部项目</router-link>
        </div>
        <h1>{{ project.title }}</h1>
        <p class="synopsis">{{ project.synopsis }}</p>
        <div class="meta-tags">
          <span v-if="project.genre" class="tag">{{ project.genre }}</span>
          <span v-if="project.style" class="tag tag-orange">{{ project.style }}</span>
          <span v-if="project.aspect_ratio" class="tag tag-gray">{{ aspectLabel(project.aspect_ratio) }}</span>
        </div>
      </div>
      <div class="head-actions">
        <span class="badge" :class="projectBadgeClass">{{ projectStatusText }}</span>
        <button class="btn btn-ghost btn-sm" :disabled="busy" @click="openEditProject">✎ 编辑信息</button>
        <button class="btn btn-secondary btn-sm" :disabled="combatLoraBusy" @click="openCombatLoras('project')">武戏 LoRA 默认</button>
        <router-link v-if="project.source_type === 'novel'" :to="`/projects/${id()}/novel`" class="btn btn-secondary btn-sm">📚 小说章节</router-link>
        <router-link v-if="isRollingPlanningProject" :to="`/projects/${id()}/adaptation`" class="btn btn-secondary btn-sm">🧭 滚动规划</router-link>
        <button v-if="!isRollingPlanningProject" class="btn btn-secondary btn-sm" :disabled="busy || generatingPlan || !project.synopsis" @click="generatePlan">
          {{ generatingPlan ? '方案生成中…' : (project.plan ? '📋 重新生成创作方案' : '📋 生成创作方案') }}
        </button>
        <button class="btn btn-ghost btn-sm" :disabled="generatingScript" @click="regenerateScript">
          {{ generatingScript ? '剧本生成中…' : ('🔄 重新生成第' + activeEpN + '集剧本') }}
        </button>
        <button v-if="!isRollingPlanningProject" class="btn btn-sm" :disabled="busy || pipelineActive || !project.synopsis" @click="startPipeline">
          {{ pipelineActive ? `第${project.pipeline_episode || activeEpN}集生成中…` : `⚡ 一键生成(第${activeEpN}集全流程)` }}
        </button>
        <button v-if="pipelineActive" class="btn btn-danger btn-sm" :disabled="busy" @click="resetGenerationState">解除卡住的生成状态</button><button class="btn btn-ghost btn-sm" :disabled="busy" @click="dubAll">🎤 全集配音</button>
        <router-link :to="`/projects/${id()}/episodes/${activeEpN}/voice`" class="btn btn-secondary btn-sm">🎙️ 第{{ activeEpN }}集声音工作台</router-link>
        <button class="btn btn-secondary btn-sm" @click="showGeneratedHistory = true">🖼 生成图片历史</button>
        <router-link :to="`/projects/${id()}/editor`" class="btn btn-secondary btn-sm">🎬 剪辑台</router-link>
        <router-link :to="`/studio/video/${id()}`" class="btn btn-secondary btn-sm">🎞 视频剪辑</router-link>
        <a class="btn btn-ghost btn-sm" :href="api.srtUrl(id(), activeEpN)" target="_blank">📜 第{{ activeEpN }}集字幕</a>
        <button class="btn btn-danger btn-sm" @click="removeProject">🗑 删除</button>
      </div>

    <nav class="episode-quick-nav" aria-label="快速切换分集">
      <div class="episode-quick-current"><span>当前分集</span><strong>第{{activeEpN}}集</strong><small v-if="currentEpTitle">{{currentEpTitle}}</small><router-link :to="`/projects/${id()}/episodes/${activeEpN}/voice`" class="episode-voice-link">声音工作台</router-link></div>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="activeEpN<=1" @click="selectEp(activeEpN-1)">← 上一集</button>
      <label class="episode-quick-select"><span>选择分集</span><select :value="activeEpN" class="input" @change="selectEp(Number($event.target.value))"><option v-for="episode in episodeQuickOptions" :key="episode.n" :value="episode.n">第{{episode.n}}集{{episode.title?' · '+episode.title:''}}</option></select></label>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="activeEpN>=episodeUpperBound" @click="selectEp(activeEpN+1)">下一集 →</button>
      <button v-if="nextEpisodeScriptN" type="button" class="btn btn-sm episode-next-script" :disabled="generatingScript" @click="generateNextEpisodeScript">
        {{ generatingScript && generatingEpisodeN === nextEpisodeScriptN ? `正在生成第${nextEpisodeScriptN}集剧本…` : `生成第${nextEpisodeScriptN}集剧本 →` }}
      </button>
      <form class="episode-quick-jump" @submit.prevent="jumpToEpisode"><label for="episode-quick-number">跳至第</label><input id="episode-quick-number" v-model.number="episodeJump" type="number" min="1" :max="episodeUpperBound" step="1" class="input" aria-label="输入集数"><span>集</span><button type="submit" class="btn btn-sm btn-secondary">进入</button></form>
      <div class="episode-neighbours" aria-label="相邻分集快捷入口"><button v-for="episode in episodeNeighbourOptions" :key="episode.n" type="button" class="episode-chip" :class="{active:episode.n===activeEpN}" @click="selectEp(episode.n)">{{episode.n}}</button></div>
    </nav>
    </div>

    <div v-if="isRollingPlanningProject" class="card plan-generation-progress">
      <div class="plan-progress-head"><strong>长篇项目：{{ rollingPlanningEpisodeTarget }} 集</strong><router-link :to="`/projects/${id()}/adaptation`" class="btn btn-sm">进入5–20集滚动规划</router-link></div>
      <p>不会一次生成整部方案。请按故事弧、原文章节和生产批次逐步审核并接入Episode流水线。</p>
    </div>

    <div v-if="generatingPlan" class="card plan-generation-progress" role="status" aria-live="polite">
      <div class="plan-progress-head"><strong>正在生成创作方案</strong><span>{{ planProgressLabel }} · 已等待 {{ planElapsed }} 秒</span></div>
      <div class="plan-progress-track"><span :style="{ width: planProgress + '%' }"></span></div>
      <p>AI 正在按目标 {{ project.episodes }} 集规划人物、三幕结构、分集钩子和资产；返回后系统还会严格校验集数，数量不符会自动校正。</p>
    </div>

    <div v-if="project.status === 'failed'" class="notice project-failure-notice" role="alert">
      <div>
        <strong>项目生成异常</strong>
        <p>{{ project.error || '后端未保存具体错误信息。可重新执行失败步骤；若仍失败，请查看对应场景或任务详情。' }}</p>
      </div>
      <button class="btn btn-ghost btn-sm" :disabled="busy || pipelineActive" @click="startPipeline">重试当前集流程</button>
    </div>

    <!-- 创作方案（short-drama 方法论两阶段：先方案后分镜） -->
    <section class="section" v-if="project.plan || !project.plan === false">
      <div class="section-head">
        <div>
          <span class="overline">创作规划</span>
          <h2>创作方案</h2>
          <p class="sub" v-if="plan">剧名「{{ plan.title }}」· {{ plan.logline }}</p>
        </div>
        <div v-if="project.plan" class="section-actions">
          <button class="btn btn-ghost btn-sm" @click="showPlan = !showPlan">{{ showPlan ? '收起' : '展开' }}</button>
        </div>
      </div>
      <div class="card plan-card" v-if="showPlan || !project.plan">
        <template v-if="plan">
          <div class="plan-grid">
            <div class="plan-block">
              <h4>三幕结构</h4>
              <p v-for="a in plan.acts" :key="a.name" class="plan-line"><b>{{ a.name }}</b>（{{ a.range }}）：{{ a.event }}</p>
            </div>
            <div class="plan-block">
              <h4>主要角色</h4>
              <p v-for="ch in plan.characters" :key="ch.name" class="plan-line"><b>{{ ch.name }}</b>（{{ ch.role }}）：{{ ch.arc }}</p>
            </div>
            <div class="plan-block">
              <h4>四层反派</h4>
              <p v-for="v in plan.villains" :key="v.layer + v.name" class="plan-line"><b>{{ v.layer }}</b> {{ v.name }}：{{ v.motif }}</p>
            </div>
            <div class="plan-block">
              <h4>节奏 / 卡点 / 爽点</h4>
              <p class="plan-line">{{ plan.rhythm }}</p>
              <p class="plan-line">{{ plan.paywall }}</p>
              <p class="plan-line">{{ plan.satisfaction }}</p>
            </div>
            <div class="plan-block plan-episodes">
              <h4>分集目录（{{ epEdits.length }} 集）
                <button class="btn btn-sm btn-secondary" :disabled="epSaving || epDirtyCount === 0" @click="saveEpisodes">
                  {{ epSaving ? '保存中…' : '保存分集修改' }}
                </button>
                <span v-if="epDirtyCount > 0" class="ep-dirty-hint">{{ epDirtyCount }} 集未保存</span>
              </h4>
              <p class="plan-hint">点击集数或「进入」切换该集分镜场景；修改后先保存分集内容，再点击页面顶部「重新生成第{{ activeEpN }}集剧本」使新提示词生效</p>
              <div v-for="e in epEdits" :key="e.n" class="plan-episode-row"
                :class="{ 'ep-active': activeEpN === e.n, 'ep-dirty-row': isEpDirty(e) }">
                <span class="ep-n ep-link" :title="'查看第' + e.n + '集分镜'" @click="selectEp(e.n)">第{{ e.n }}集</span>
                <input v-model="e.title" class="input input-sm ep-title" :class="{ 'ep-dirty': isEpDirty(e) }" placeholder="集标题" @click.stop />
                <span v-if="e.tag" class="ep-tag">{{ e.tag }}</span>
                <textarea v-model="e.brief" rows="1" class="textarea textarea-sm ep-brief" :class="{ 'ep-dirty': isEpDirty(e) }" placeholder="剧情提示词" @click.stop />
                <span class="ep-duration" :title="'目标时长：' + e.target_duration + '秒，目标镜头：' + e.target_scenes + '个'">
                  {{ fmtSec(e.target_duration) }} / {{ e.target_scenes }}镜
                </span>
                <input type="number" v-model.number="e.target_duration" class="input input-xs ep-dur" min="60" max="600" step="10" @click.stop :class="{ 'ep-dirty': isEpDirty(e) }" title="目标时长（秒）" />
                <input type="number" v-model.number="e.target_scenes" class="input input-xs ep-scene-count" min="10" max="50" step="5" @click.stop :class="{ 'ep-dirty': isEpDirty(e) }" title="目标镜头数" />
                <button class="btn btn-sm btn-ghost ep-enter" @click.stop="selectEp(e.n)">进入 ▶</button>
              </div>
            </div>
          </div>
        </template>
        <div v-else class="plan-empty">
          点击「生成创作方案」，AI 将按专业短剧方法论（题材指南/节奏曲线/钩子设计/付费卡点/爽感矩阵/四层反派）产出剧名、三幕结构、角色档案与分集目录，随后「重新生成剧本」将基于方案渲染分镜场景。
        </div>
      </div>
    </section>

    <!-- 资产库（角色 / 道具 / 场景 + 角色音色）：跨分镜、跨集一致性 -->
    <section class="section" v-if="characters.length || assets.length || project.plan !== undefined">
      <div class="section-head">
        <div>
          <span class="overline">资产设定</span>
          <h2>角色 · 道具 · 场景</h2>
          <p class="sub">统一角色外貌、道具与场景环境，并可锁定角色音色；分镜画面生成时自动注入设定与参考图，保证跨集一致</p>
        </div>
        <div class="section-actions">
          <button class="btn btn-primary btn-sm" :disabled="busy || assetCompletionBusy" @click="completeCurrentEpisodeAssets">{{assetCompletionBusy?'AI补全中…':`AI补全第${activeEpN}集角色/场景/道具`}}</button>
          <button class="btn btn-secondary btn-sm" :disabled="busy" @click="syncProductionEntities">仅补建缺失卡片</button>
          <button v-if="assetTab === 'char'" class="btn btn-ghost btn-sm" :disabled="busy || approvedCharsWithoutPortrait === 0" @click="allPortraits">
            一键生成已审核标准像 ({{ approvedCharsWithoutPortrait }})
          </button>
          <button v-else class="btn btn-ghost btn-sm" :disabled="busy || assetsWithoutImage === 0" @click="allAssetImages">
            一键 Krea2 生成{{ assetKindLabel }}参考图 ({{ assetsWithoutImage }})
          </button>
          <button class="btn btn-ghost btn-sm" :disabled="reconciliationBusy" @click="assetTab='char';$nextTick(()=>document.getElementById('character-alias-panel')?.scrollIntoView({behavior:'smooth',block:'center'}))">角色别名与身份合并</button>
          <button v-if="assetTab === 'char'" class="btn btn-secondary btn-sm" @click="openCreateCharacter">＋ 新建角色</button>
          <button v-else class="btn btn-secondary btn-sm" @click="openCreateAsset">＋ 新建{{ assetKindLabel }}</button>
        </div>
      </div>
      <div class="asset-tabs">
        <button class="asset-tab" :class="{ active: assetTab === 'char' }" @click="assetTab = 'char'">👤 角色 ({{ characters.length }})</button>
        <button class="asset-tab" :class="{ active: assetTab === 'prop' }" @click="assetTab = 'prop'">🎒 道具 ({{ propAssets.length }})</button>
        <button class="asset-tab" :class="{ active: assetTab === 'location' }" @click="assetTab = 'location'">🏞 场景 ({{ locationAssets.length }})</button>
      </div>

      <!-- 角色卡片 -->
      <div v-show="assetTab === 'char'">
        <section id="character-alias-panel" class="card character-alias-panel" aria-label="角色别名与身份合并">
          <div><span class="overline">角色身份</span><h3>角色别名与身份合并</h3><p class="sub">同一人物前期可能叫“青衣高大男子 / 石头哥哥”，后期揭示为“柳石”。在这里确认一次后，所有现有及未来Scene自动继承目标角色的标准像、四视图、套装和H3 Subject。</p></div>
          <div class="character-alias-form"><label>剧本中出现的别名<input v-model.trim="characterAliasForm.alias" class="input" placeholder="例如：柳石"></label><label>合并到现有角色<select v-model.number="characterAliasForm.target_id" class="input"><option :value="0">请选择权威角色</option><option v-for="ch in characters" :key="ch.id" :value="ch.id">{{ch.name}}{{ch.portrait||ch.sheet?' · 已有参考图':' · 暂无参考图'}}</option></select></label><button type="button" class="btn btn-primary" :disabled="reconciliationBusy||!characterAliasForm.alias||!characterAliasForm.target_id" @click="confirmCharacterAlias">确认全项目继承</button></div>
          <p class="field-hint">示例：别名填“柳石”，目标选择“青衣高大男子”。这不会复制人物，也不需要逐个分镜重复绑定。</p>
        </section>
        <div v-if="characters.length" class="character-grid">
          <div v-for="ch in characters" :key="ch.id" class="card character-card">
            <div class="character-card-main"><div class="char-portrait" @click="viewCharPortrait(ch)" :title="ch.sheet ? '四视图面部特写，点击查看完整四视图' : ''">
              <img v-if="ch.sheet" :src="api.inputUrl(id(), ch.sheet)" :class="ch._sheetWide === false ? 'sheet-whole' : 'sheet-face'" alt="角色四视图面部特写" @load="markSheetLayout(ch, $event)" />
              <img v-else-if="ch.portrait" :src="charPortraitUrl(ch)" alt="角色标准像" />
              <div v-else class="char-portrait-ph">{{ (ch.name || '?').slice(0, 1) }}</div>
            </div>
            <div class="char-body">
              <div class="char-name-row">
                <span class="char-name">{{ ch.name }}</span>
                <button type="button" class="btn btn-sm btn-ghost" @click="openAssetRename('character', ch)">改名</button>
                <button type="button" class="btn btn-sm btn-danger" :disabled="isAssetDeleting('character', ch.id)" @click="removeCharacter(ch)">{{ isAssetDeleting('character', ch.id) ? '删除中…' : '删除' }}</button>
                <span v-if="ch.role" class="char-role">{{ ch.role }}</span>
                <span v-if="ch.source === 'auto'" class="tag tag-gray">方案抽取</span>
              </div>
              <p v-if="ch.trait" class="char-trait">🎨 {{ ch.trait }}</p>
              <p v-if="ch.style" class="char-style">👔 {{ ch.style }}</p>
              <span v-if="bodyProfileSummary(ch, project?.body_proportion)" class="char-voice" title="3D 白模体型档案">🧍 {{ bodyProfileSummary(ch, project?.body_proportion) }}</span>
              <span v-if="ch.voice_id" class="char-voice" title="已用参考语音注册复刻音色，配音音色全剧一致">🎤 复刻音色（参考语音）</span>
              <span v-else-if="ch.voice" class="char-voice">🎵 音色：{{ ch.voice }}</span>
              <span class="char-appear">出场 {{ characterCounts[ch.id] || 0 }} 场</span>
              <button class="char-history-toggle" :disabled="historyLoading === ch.id" @click.stop="toggleCharacterHistory(ch)">
                {{ historyLoading === ch.id ? '历史加载中…' : openHistoryCharacterID === ch.id ? '收起历史' : '查看历史' }}
              </button>
              <div v-if="openHistoryCharacterID === ch.id" class="char-history-popover">
                <template v-if="characterHistory[ch.id]">
                  <div class="char-history-summary">
                    <b>最近出现</b>
                    <span v-if="characterHistory[ch.id].last_seen">第{{ characterHistory[ch.id].last_seen.episode_n }}集 · 场{{ characterHistory[ch.id].last_seen.scene_order }}{{ characterHistory[ch.id].last_seen.shot_order ? ` · 镜${characterHistory[ch.id].last_seen.shot_order}` : '' }}</span>
                    <span v-else>尚未出现</span>
                  </div>
                  <div class="char-history-tags">
                    <span v-for="episode in characterHistory[ch.id].episodes" :key="episode.number" class="tag tag-gray">
                      第{{ episode.number }}集 {{ episode.scenes.length }}场 / {{ historyShotCount(episode) }}镜
                    </span>
                  </div>
                  <div class="char-history-context">
                    <span v-if="characterHistory[ch.id].last_approved_look">造型：{{ characterHistory[ch.id].last_approved_look.name }}</span>
                    <span v-if="characterHistory[ch.id].last_approved_outfit">套装：{{ characterHistory[ch.id].last_approved_outfit.name }}</span>
                    <span v-if="characterHistory[ch.id].props.length">道具：{{ characterHistory[ch.id].props.map(p => p.name).join('、') }}</span>
                    <span v-if="characterHistory[ch.id].voice_config.voice_id || characterHistory[ch.id].voice_config.voice">音色：{{ characterHistory[ch.id].voice_config.voice_id ? '复刻音色' : characterHistory[ch.id].voice_config.voice }}</span>
                  </div>
                </template>
                <span v-else class="field-hint">暂无历史数据</span>
              </div>
              <span v-if="ch._portraitSubmitting" class="char-voice">⏳ 正在创建标准像任务，请稍候…</span>
              <span v-else-if="ch.portrait_task_id" class="char-voice">⏳ 标准像任务 {{ ch.portrait_task_id }} 已提交，正在调度或生成</span>
              <span v-if="ch.portrait_error" class="fail-msg">{{ ch.portrait_error }}</span>
              <span v-if="ch.sheet_task_id" class="char-voice">⏳ 角色四视图生成中</span>
              <span v-if="ch.sheet_error" class="fail-msg">{{ ch.sheet_error }}</span>
              <span v-if="ch.registration_task_id" class="char-voice">⏳ 登记照生成中</span>
              <span v-if="ch.registration_error" class="fail-msg">{{ ch.registration_error }}</span>
              <div class="character-look-entry">
                <div><strong>基于标准像换装 / 追加年龄形象</strong><span>新形象都是追加的，不会替换当前标准像、四视图或已有套装；跨年龄（如6岁→15岁）就每个年龄各追加一个，再按集指定。</span></div>
                <div class="character-look-entry-actions"><router-link :to="`/projects/${id()}/characters/${ch.id}/looks?mode=stages&new=1`" class="btn btn-sm">＋ 追加年龄形象</router-link><router-link :to="`/projects/${id()}/characters/${ch.id}/looks?mode=outfits&design=1`" class="btn btn-sm">＋ AI换装设计</router-link><router-link :to="`/projects/${id()}/characters/${ch.id}/looks?mode=outfits`" class="btn btn-sm btn-secondary">管理完整套装</router-link></div>
              </div>
              <div class="char-actions">
                <button class="btn btn-sm btn-secondary" :disabled="busy || ch._portraitSubmitting || !!ch.portrait_task_id || ch.profile_status !== 'approved' || !ch.reference_prompt || !portraitEngineReady(ch)" @click="genPortrait(ch)"
                  :title="ch.profile_status !== 'approved' ? '请先审核通过角色档案' : !ch.reference_prompt ? '请先生成或填写参考像提示词' : !portraitEngineReady(ch) ? '所选 Qwen-Image-2.1 工作流模板未安装' : ch.portrait_task_id ? '已有任务，不会重复提交；请先检查生成结果' : ''">
                  {{ ch._portraitSubmitting ? '正在提交任务…' : ch.portrait_task_id ? '标准像生成中…' : ch.portrait ? imageEngineLabel(ch.portrait_engine) + ' 重生成标准像' : imageEngineLabel(ch.portrait_engine) + ' 生成标准像' }}
                </button>
                <CharacterFaceDesign :project-id="id()" :character="ch" :disabled="busy || ch._portraitSubmitting" @submitted="load" />
                <button v-if="ch.portrait_task_id" class="btn btn-sm btn-ghost" :disabled="ch._recovering" @click="recoverPortrait(ch)">{{ch._recovering?'检查中…':'检查生成结果'}}</button>
                <button v-if="ch.portrait_task_id" class="btn btn-sm btn-danger" :disabled="ch._resetting" @click="resetPortrait(ch)">{{ch._resetting?'重置中…':'重置生成状态'}}</button>
                <button class="btn btn-sm btn-ghost" :disabled="busy || ch._uploading" @click="uploadPortrait(ch)">
                  {{ ch._uploading ? '上传中…' : '上传图片替换' }}
                </button>
                <button class="btn btn-sm btn-secondary" :disabled="busy || !!ch.sheet_task_id || ch.profile_status !== 'approved' || !sheetEngineReady(ch)" @click="genCharacterSheet(ch)"
                  :title="ch.profile_status !== 'approved' ? '请先审核通过角色档案' : !sheetEngineReady(ch) ? `所选 ${sheetEngineLabel(ch.sheet_engine)} 工作流模板未安装` : '直接文生四视图，无需标准像；下游分镜与 H3 视频将优先使用四视图'">
                  {{ ch.sheet_task_id ? '四视图生成中…' : sheetEngineLabel(ch.sheet_engine) + (ch.sheet ? ' 重生成四视图' : ' 生成四视图') }}
                </button>
                <button v-if="ch.portrait" class="btn btn-sm btn-ghost" :disabled="busy || !!ch.sheet_task_id" @click="genCharacterSheet(ch, true)"
                  title="以现有标准像锁定脸部，用 Krea2 编辑生成四视图">基于标准像生成四视图</button>
                <button class="btn btn-sm btn-ghost" :disabled="busy || ch._sheetUploading" @click="uploadCharacterSheet(ch)"
                  title="已画好的四视图可直接上传，无需标准像；下游分镜与 H3 视频将优先使用它锁定身份">
                  {{ ch._sheetUploading ? '上传中…' : '上传四视图' }}
                </button>
                <button v-if="ch.sheet" class="btn btn-sm btn-ghost" @click="viewCharacterSheet(ch)">查看四视图</button>
                <button v-if="ch.sheet" class="btn btn-sm btn-ghost" :disabled="busy || !!ch.registration_task_id" @click="genRegistrationPhoto(ch)"
                  title="用 Qwen Edit 从四视图提取单人正面胸像；生成后可在分镜参考图中勾选作为人脸参考">
                  {{ ch.registration_task_id ? '登记照生成中…' : ch.registration_photo ? '重生成登记照' : '生成登记照' }}
                </button>
                <button v-if="ch.registration_photo" class="btn btn-sm btn-ghost" @click="viewRegistrationPhoto(ch)">查看登记照</button>
                <button class="btn btn-sm btn-ghost" @click="openVariants('character_portrait', ch.id, ch.name + ' · 标准像')">标准像版本</button>
                <button class="btn btn-sm btn-ghost" @click="openVariants('character_sheet', ch.id, ch.name + ' · 四视图')">四视图版本</button>
                <button class="btn btn-sm btn-ghost" @click="openEditCharacter(ch)">编辑角色档案</button>
              </div>
              <div class="char-actions">
                <button class="btn btn-sm btn-ghost" :disabled="busy || ch._voiceUploading" @click="uploadVoice(ch)"
                  :title="'上传 10~20 秒清晰人声，注册为该角色的复刻音色（全剧配音一致）'">
                  {{ ch._voiceUploading ? '注册中…' : (ch.voice_ref ? '↻ 重传参考语音' : '🎤 上传参考语音') }}
                </button>
                <button v-if="ch.voice_ref && !ch.voice_id" class="btn btn-sm btn-ghost" :disabled="busy || ch._voiceUploading" @click="retryCloneVoice(ch)">
                  重试注册音色
                </button>
                <button v-if="ch.voice || ch.voice_id" class="btn btn-sm btn-ghost" :disabled="busy" @click="clearVoice(ch)">清除语音</button>
              </div>
            </div>
            </div>
          </div>
        </div>
        <div v-else class="card empty-inline">
          <template v-if="pipelineActive || generatingPlan">AI 正在分析故事并生成角色草稿，请稍候。生成后你可以审核、修改、删除或补充角色。</template>
          <template v-else>暂无角色。请先生成创作方案，AI 会从故事内容自动生成角色草稿；「新建角色」仅用于审核后的人工补充。</template>
        </div>
      </div>

      <!-- 道具 / 场景卡片 -->
      <div v-show="assetTab !== 'char'">
        <div v-if="currentAssets.length" class="character-grid">
          <div v-for="a in currentAssets" :key="a.id" class="card character-card">
            <div class="char-portrait" @click="viewAssetImage(a)">
              <img v-if="a.image" :src="assetImageUrl(a)" :alt="assetKindLabel + '参考图'" />
              <div v-else class="char-portrait-ph">{{ assetTab === 'prop' ? '🎒' : '🏞' }}</div>
            </div>
            <div class="char-body">
              <div class="char-name-row">
                <span class="char-name">{{ a.name }}</span>
                <button type="button" class="btn btn-sm btn-ghost" @click="openAssetRename('asset', a)">改名</button>
                <button type="button" class="btn btn-sm btn-danger" :disabled="isAssetDeleting(a.kind, a.id)" @click="removeAsset(a)">{{ isAssetDeleting(a.kind, a.id) ? '删除中…' : '删除' }}</button>
                <span v-if="a.source === 'auto'" class="tag tag-gray">方案抽取</span><span v-if="a.kind === 'location' && a.visual_type === 'megastructure'" class="tag badge-mega">巨构 · {{ assetMegaLabel(a.mega_type) }}</span><span v-if="a.derived_from_id" class="tag tag-gray" :title="'出图时以来源的当前参考图为底，用 Qwen-Image-2.1 编辑'">派生自 {{ assetBaseName(a) }}</span>
              </div>
              <p v-if="a.description" class="char-trait">📝 {{ a.description }}</p>
              <span class="char-appear">出场 {{ assetCounts[a.id] || 0 }} 场</span>
              <span v-if="a.image_task_id" class="char-voice">⏳ {{ imageEngineLabel(a.image_engine) }} 参考图生成中</span>
              <span v-if="a.image_error" class="fail-msg">{{ a.image_error }}</span>
              <span v-if="a.kind === 'prop' && a.sheet_task_id" class="char-voice">⏳ 道具四视图生成中</span>
              <span v-if="a.kind === 'prop' && a.sheet_error" class="fail-msg">{{ a.sheet_error }}</span>
              <div class="char-actions">
                <button v-if="a.derived_from_id" class="btn btn-sm btn-secondary" :disabled="busy || !!a.image_task_id || !qwenEditTemplateReady || !assetBaseHasImage(a)" :title="derivedImageBlocker(a) || '以「' + assetBaseName(a) + '」当前参考图为底，按变化清单用 Qwen-Image-2.1 编辑'" @click="genAssetImage(a)">
                  {{ a.image_task_id ? 'Qwen 编辑中…' : (a.image ? 'Qwen 重新编辑派生图' : 'Qwen 编辑生成派生图') }}
                </button>
                <button v-else class="btn btn-sm btn-secondary" :disabled="busy || !!a.image_task_id || !assetEngineReady(a)" :title="assetEngineReady(a) ? '' : '所选 ' + imageEngineLabel(a.image_engine) + ' 工作流模板未安装'" @click="genAssetImage(a)">
                  {{ a.image_task_id ? imageEngineLabel(a.image_engine) + ' 生成中…' : (a.image ? imageEngineLabel(a.image_engine) + ' 重生成参考图' : imageEngineLabel(a.image_engine) + ' 生成参考图') }}
                </button>
                <button class="btn btn-sm btn-ghost" :disabled="busy || a._uploading" @click="uploadAssetImage(a)">
                  {{ a._uploading ? '上传中…' : '上传图片替换' }}
                </button>
                <button v-if="a.kind === 'prop'" class="btn btn-sm btn-secondary" :disabled="busy || !a.image || !!a.sheet_task_id" @click="genPropSheet(a)"
                  :title="!a.image ? '请先生成或上传道具参考图' : '下游分镜与 H3 视频将优先使用四视图'">
                  {{ a.sheet_task_id ? '四视图生成中…' : a.sheet ? '重生成四视图' : '生成四视图' }}
                </button>
                <button v-if="a.kind === 'prop'" class="btn btn-sm btn-ghost" :disabled="busy || a._sheetUploading" @click="uploadPropSheet(a)"
                  title="已画好的四视图可直接上传，无需参考图；下游分镜与 H3 视频将优先使用它">
                  {{ a._sheetUploading ? '上传中…' : '上传四视图' }}
                </button>
                <button v-if="a.kind === 'prop' && a.sheet" class="btn btn-sm btn-ghost" @click="viewPropSheet(a)">查看四视图</button>
                <button class="btn btn-sm btn-ghost" @click="openVariants('asset_image', a.id, a.name + ' · 参考图')">参考图版本</button>
                <button v-if="a.kind === 'location'" class="btn btn-sm btn-ghost" :disabled="busy || a._panoSplitting" title="上传 2:1 等距柱状（ERP）360° 全景图，本地拆成水平 16:9 视角，加入「参考图版本」供选用；当前参考图不变" @click="splitPanorama(a)">
                  {{ a._panoSplitting ? '拆视角中…' : '全景图拆视角' }}
                </button>
                <button v-if="a.kind === 'location'" class="btn btn-sm btn-ghost" :disabled="busy || !!a.panorama_task_id" title="用 MiniMax H3-Image 按场景描述生成 2:1 的 360° 全景图（5632×2816），完成后自动拆成 6 个视角加入「参考图版本」；当前参考图不变。生成式全景可能有接缝或变形，请核对「正后方」视角" @click="genLocationPanorama(a)">
                  {{ a.panorama_task_id ? '全景图生成中…' : '生成全景图' }}
                </button>
                <button v-if="a.kind === 'location' && a.panorama_image" class="btn btn-sm btn-ghost" title="查看最近一次生成的 2:1 全景原图；拆出的视角在「参考图版本」中预览" @click="viewLocationPanorama(a)">查看全景图</button>
                <button v-if="a.kind === 'prop'" class="btn btn-sm btn-ghost" @click="openVariants('asset_sheet', a.id, a.name + ' · 四视图')">四视图版本</button>
                <button v-if="topviewEnabled && a.kind === 'location'" class="btn btn-sm btn-secondary" :disabled="busy || !a.image || !!a.topview_task_id" :title="!a.image ? '请先生成或上传场景参考图' : '实验：只还原参考图可见区域、不含人物的正俯视结构图，按场景图缓存'" @click="genTopviewStructure(a, topviewCacheValid(a))">
                  {{ a.topview_task_id ? '俯视图生成中…' : (topviewCacheValid(a) ? '重新生成俯视图' : '生成俯视图（实验）') }}
                </button>
                <button v-if="topviewEnabled && a.kind === 'location' && topviewCacheValid(a)" class="btn btn-sm btn-ghost" @click="viewTopview(a)">查看俯视图</button>
                <LocationReferenceDesign v-if="a.kind === 'location'" :project-id="id()" :location="a" :disabled="busy" @submitted="load" />
                <button class="btn btn-sm btn-ghost" @click="openEditAsset(a)">编辑</button>
                <button class="btn btn-sm btn-ghost" title="以此为基础派生一个新资产（如爆碎后、破损后），出图时以本资产当前参考图为底编辑" @click="openDeriveAsset(a)">以此派生</button>
              </div>
              <span v-if="topviewEnabled && a.kind === 'location' && a.topview_error" class="fail-msg">{{ a.topview_error }}</span>
              <span v-if="a.kind === 'location' && a.panorama_error" class="fail-msg">{{ a.panorama_error }}</span>
            </div>
          </div>
        </div>
        <div v-else class="card empty-inline">
          暂无{{ assetKindLabel }}。生成创作方案后会自动抽取关键{{ assetKindLabel }}（分镜引用的{{ assetKindLabel }}也会自动建卡），分镜画面生成时会自动以{{ assetKindLabel }}参考图锁定外观，保证全剧一致；也可点击「新建{{ assetKindLabel }}」手动添加。
        </div>
      </div>
    </section>

    <!-- 流程步骤条 -->
    <div class="steps-bar card">
      <div class="step" :class="{ done: !!project.plan, active: !project.plan }">
        <span class="step-n">1</span><span>创作方案</span>
      </div>
      <span class="step-arrow">→</span>
      <div class="step" :class="{ done: allRefsReady, active: !!project.plan && !allRefsReady }" :title="allRefsReady ? '角色/道具/场景参考图就绪，画面将锁定人物与道具环境一致' : '建议先生成参考图（角色标准像、道具图、场景图），画面生成时才能锁定人物、道具与环境一致'">
        <span class="step-n">2</span><span>参考图（角色/道具/场景）</span>
      </div>
      <span class="step-arrow">→</span>
      <div class="step" :class="{ done: scenes.length > 0 && imageCount === scenes.length }">
        <span class="step-n">3</span><span>分镜画面</span>
      </div>
      <span class="step-arrow">→</span>
      <div class="step" :class="{ done: scenes.length > 0 && videoReadyCount === scenes.length }">
        <span class="step-n">4</span><span>场景视频</span>
      </div>
      <span class="step-arrow">→</span>
      <div class="step" :class="{ done: merges.some(m => m.status === 'success') }">
        <span class="step-n">5</span><span>合并成片</span>
      </div>
      <span class="step-status" v-if="project.status === 'ready' || project.status === 'finished'">
        <span class="dot green"></span>{{ project.status === 'finished' ? '成片已完成' : '全部视频就绪，可合并成片' }}
      </span>
    </div>

    <section class="section episode-production-center" aria-label="分集制作与剧本生成">
      <div class="section-head">
        <div><span class="overline">分集制作</span><h2>分集制作</h2><p class="sub">在这里进入任意规划分集，并直接生成或重新生成该集剧本。</p></div>
        <div class="episode-production-current"><span>当前页面</span><strong>第{{activeEpN}}集</strong><small>{{currentEpTitle}}</small></div>
      </div>
      <div class="card episode-production-controls">
        <button type="button" class="btn btn-ghost" :disabled="episodeProductionTarget<=1" @click="episodeProductionTarget--">← 上一集</button>
        <label class="episode-production-select"><span>已有分集</span><select v-model.number="episodeProductionTarget" class="input"><option v-for="episode in episodeQuickOptions" :key="episode.n" :value="episode.n">第{{episode.n}}集{{episode.title?' · '+episode.title:''}}{{episodeHasScript(episode.n)?' · 已生成剧本':' · 未生成剧本'}}</option></select></label>
        <label class="episode-production-number"><span>其他集数</span><input v-model.number="episodeProductionTarget" type="number" min="1" max="100000" step="1" class="input" aria-label="输入要进入或生成的其他集数"></label>
        <button type="button" class="btn btn-ghost" @click="episodeProductionTarget++">下一集 →</button>
        <div class="episode-production-target"><strong>第{{episodeProductionTarget}}集</strong><span class="badge" :class="episodeHasScript(episodeProductionTarget)?'badge-green':'badge-orange'">{{episodeHasScript(episodeProductionTarget)?'剧本已生成':'剧本未生成'}}</span></div>
        <button type="button" class="btn btn-secondary" @click="selectEp(episodeProductionTarget)">进入第{{episodeProductionTarget}}集</button>
        <button type="button" class="btn btn-primary episode-next-primary" :disabled="generatingScript" @click="generateEpisodeScriptAt(episodeProductionTarget)">{{generatingScript&&generatingEpisodeN===episodeProductionTarget?`正在生成第${episodeProductionTarget}集…`:`${episodeHasScript(episodeProductionTarget)?'重新生成':'生成'}第${episodeProductionTarget}集剧本`}}</button>
      </div>
    </section>

    <!-- 剧本（当前集，可编辑后 AI 重新生成分镜） -->
    <section id="episode-workspace" class="section" v-if="project.script || project.scripts">
      <div class="section-head">
        <div>
          <span class="overline">剧情</span>
          <h2>第{{ activeEpN }}集 剧本 <span v-if="currentEpTitle && !currentEpTitle.includes('第')">· {{ currentEpTitle }}</span></h2>
          <p class="sub">修改本集剧本正文后点击「保存并 AI 重新生成分镜」，将按新剧本重建该集的分镜场景</p>
        </div>
        <div class="section-actions">
          <router-link class="btn btn-sm" :to="`/projects/${id()}/episodes/${activeEpN}/screenplay`">结构化剧本编辑器</router-link>
          <button class="btn btn-ghost btn-sm" :disabled="revisionBusy" @click="createRevision">
            {{ revisionBusy ? '保存中…' : '📌 保存版本' }}
          </button>
          <button class="btn btn-ghost btn-sm" :disabled="revisionBusy" @click="toggleRevisions">
            {{ showRevisions ? '收起版本' : '版本历史' }}
          </button>
          <button class="btn btn-ghost btn-sm" :disabled="screenplayBusy" @click="importScreenplay(false)">{{ screenplayBusy ? '导入中…' : '导入剧本' }}</button>
          <button class="btn btn-ghost btn-sm" :disabled="screenplayBusy" title="外部剧本先由AI只整理格式外壳；原文每句话必须原样保留且只出现一次，否则拒绝导入并列出差异" @click="importScreenplay(true)">AI 整理格式后导入</button>
          <button class="btn btn-ghost btn-sm" :disabled="busy || storyDialogueSyncBusy" @click="syncStoryDialogues">{{ storyDialogueSyncBusy ? '补回中…' : '补回本集对白到故事内容' }}</button>
          <a v-for="format in ['fountain', 'fdx', 'txt']" :key="format" class="btn btn-ghost btn-sm" :href="api.screenplayExportUrl(id(), activeEpN, format)">导出 {{ format.toUpperCase() }}</a>
          <button class="btn btn-secondary btn-sm" :disabled="busy || expandingScript || !scriptDraft.trim()" @click="aiExpand">
            {{ expandingScript ? 'AI 扩写中…' : '✨ AI 扩写' }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="busy || scriptRendering || !scriptDraft.trim()" @click="saveAndRender">
            {{ scriptRendering ? '重建中…' : '💾 按当前剧本重建分镜（不重写剧本）' }}
          </button>
          <button class="btn btn-sm" :disabled="generatingScript" @click="regenerateScript">
            {{ generatingScript ? 'AI排重重写中…' : ('✨ AI重新生成第' + activeEpN + '集剧本（自动排重）') }}
          </button>
          <button class="btn btn-ghost btn-sm" @click="showScript = !showScript">
            {{ showScript ? '收起' : '展开' }}
          </button>
        </div>
      </div>
      <div class="card revision-card" v-if="showRevisions">
        <div v-if="revisionBusy" class="field-hint">正在读取版本…</div>
        <div v-else-if="!scriptRevisions.length" class="field-hint">本集还没有已保存版本。</div>
        <div v-for="revision in scriptRevisions" :key="revision.id" class="revision-row">
          <div>
            <strong>{{ revisionReason(revision.reason) }}</strong>
            <span class="field-hint">{{ formatRevisionTime(revision.created_at) }}</span>
          </div>
          <button class="btn btn-danger btn-sm" :disabled="revisionBusy" @click="restoreRevision(revision)">恢复</button>
        </div>
      </div>
      <div class="card script-card" v-if="showScript">
        <textarea v-model="scriptDraft" class="textarea script-edit" rows="10"
          :placeholder="'编辑第' + activeEpN + '集剧本正文…'" @input="scriptDirty = true" />
        <div class="field-hint">推荐格式：`【动作】画面描述`、`【对白｜角色名】原文`、`【旁白】原文`、`【内心独白｜角色名】原文`。旧格式和常见自然写法会尽量兼容，但不会把普通心理或氛围描写擅自转换成发声。</div>
        <div class="script-edit-bar">
          <span v-if="scriptDirty" class="script-dirty-hint">已修改，未保存</span>
          <span v-else-if="!scriptDraft.trim()" class="script-dirty-hint">该集剧本尚未生成，可直接编写或点击「重新生成剧本」</span>
          <button class="btn btn-sm btn-secondary" :disabled="busy || scriptRendering || !scriptDraft.trim()" title="只按当前文本重新拆分Scene，不会重写重复剧情" @click="saveAndRender">
            {{ scriptRendering ? '重建中…' : '💾 按当前剧本重建分镜（不重写剧本）' }}
          </button>
          <button class="btn btn-sm" :disabled="generatingScript" @click="regenerateScript">
            {{ generatingScript ? 'AI排重重写中…' : ('✨ AI重新生成第' + activeEpN + '集剧本（自动排重）') }}
          </button>
        </div>
      </div>
    </section>

    <section class="section compact-tool-section">
      <div class="section-head">
        <div><span class="overline">提示词策略</span><h2>提示词策略覆盖</h2><p class="sub">按项目维护图像/视频提示词策略，并查看当前生效来源。</p></div>
        <div class="section-actions"><button class="btn btn-sm btn-ghost" :disabled="policyBusy" @click="loadPromptPolicies">刷新</button><button class="btn btn-sm btn-secondary" :disabled="policyBusy" @click="editPromptPolicy()">新增项目覆盖</button></div>
      </div>
      <div class="card compact-list">
        <div v-if="!promptPolicies.length" class="field-hint">暂无项目策略覆盖。</div>
        <div v-for="policy in promptPolicies" :key="policy.id" class="revision-row">
          <div><strong>{{ policy.policy_key }}</strong><span class="field-hint">{{ policyScope(policy) }} · v{{ policy.version }} · {{ policy.content }}</span></div>
          <div class="section-actions"><button class="btn btn-sm btn-ghost" @click="showEffectivePolicy(policy)">查看生效</button><button class="btn btn-sm btn-secondary" @click="editPromptPolicy(policy)">编辑</button><button class="btn btn-sm btn-danger" @click="removePromptPolicy(policy)">删除</button></div>
        </div>
      </div>
    </section>

    <!-- 场景工作区（按当前集显示） -->
    <section class="section" v-if="currentScenes.length">
      <div class="section-head">
        <div>
          <span class="overline">分镜</span>
          <h2>第{{ activeEpN }}集 · {{ currentEpTitle }} <span class="count">{{ curReadyText }}</span></h2>
        </div>
        <div class="section-actions">
          <button class="btn btn-secondary" :disabled="busy || curPendingScenes === 0" @click="allImages">
            <span class="live-dot"></span> 生成该集全部画面 ({{ curPendingScenes }})
          </button>
          <button class="btn" :disabled="busy || curImageReadyScenes === 0" @click="allVideos">
            🎬 生成该集全部视频 ({{ curImageReadyScenes }})
          </button>
          <button v-if="!shotSplitBatchOpen(shotSplitDetail?.batch)" class="btn btn-secondary" :disabled="busy || curShotSplitScenes === 0" title="后台逐场调用AI导演草稿，按剧情变化拆成内部Shot并保存；已有Shot、已出片或生成中的场景会跳过。关闭页面不会中断，保存的Shot只作H3参考，可随时人工修改。" @click="splitEpisodeByPlot">
            🎞 按剧情拆镜 ({{ curShotSplitScenes }})
          </button>
          <template v-else>
            <button v-if="shotSplitBatchActive(shotSplitDetail.batch)" class="btn btn-secondary" @click="controlShotSplit('pause')">暂停拆镜 {{ shotSplitDone }}/{{ shotSplitDetail.batch.total_items }}</button>
            <button v-else class="btn btn-secondary" @click="controlShotSplit('resume')">继续拆镜 {{ shotSplitDone }}/{{ shotSplitDetail.batch.total_items }}</button>
            <button class="btn btn-danger" @click="controlShotSplit('cancel')">取消拆镜</button>
          </template>
          <button class="btn btn-secondary" :disabled="selectedMergeSceneIDs.length < 2 || mergeBusy || !mergeSelectionConsecutive" @click="previewSelectedSceneMerge">
            {{ mergeBusy ? '处理中…' : `预览合镜 (${selectedMergeSceneIDs.length})` }}
          </button>
          <router-link class="btn btn-primary" :class="{disabled:curVideoReadyScenes===0}" :to="`/projects/${id()}/editor?episode=${activeEpN}&workspace=delivery`">
            ⚡ 进入最终成片编排
          </router-link>
        </div>
      </div>

      <div v-if="shotSplitDetail && shotSplitView" class="card shot-split-report">
        <div class="section-head"><strong>按剧情拆镜（{{ shotSplitStatusLabel(shotSplitDetail.batch.status) }}）：已保存 {{ shotSplitView.saved.length }} 场 · 跳过 {{ shotSplitView.skipped.length }} 场 · 失败 {{ shotSplitView.failed.length }} 场 · 待处理 {{ shotSplitView.pending.length }} 场</strong><button v-if="!shotSplitBatchOpen(shotSplitDetail.batch)" class="btn btn-sm btn-ghost" @click="shotSplitDetail = null">关闭</button></div>
        <p class="field-hint">Shot 只作 H3 镜头参考，不限定最终镜头数；请在各场景的导演 Shot 中逐场审核和修改。<span v-if="shotSplitDetail.batch.error">{{ shotSplitDetail.batch.error }}</span></p>
        <button v-if="shotSplitView.failed.length && !shotSplitBatchOpen(shotSplitDetail.batch)" class="btn btn-sm btn-secondary" @click="controlShotSplit('retry')">重试失败的 {{ shotSplitView.failed.length }} 场</button>
        <ul v-if="shotSplitView.saved.length"><li v-for="row in shotSplitView.saved" :key="`s${row.item.id}`">#{{ row.scene.order }} {{ row.scene.title }}：{{ row.item.shot_count }} 个Shot</li></ul>
        <ul v-if="shotSplitView.failed.length"><li v-for="row in shotSplitView.failed" :key="`f${row.item.id}`" class="error-text">#{{ row.scene.order }} {{ row.scene.title }}：{{ row.item.error || '拆镜失败' }}</li></ul>
        <details v-if="shotSplitView.skipped.length"><summary>跳过的场景</summary><ul><li v-for="row in shotSplitView.skipped" :key="`k${row.item.id}`">#{{ row.scene.order }} {{ row.scene.title }}：{{ row.item.skip_reason }}</li></ul></details>
      </div>

      <div class="scene-grid">
        <div v-for="sc in pagedScenes" :key="sc.id" class="card scene-card" :class="{ 'scene-active': isWorking(sc) }">
          <div class="scene-head">
            <label class="scene-merge-select" title="选择相邻分镜进行合镜"><input type="checkbox" :checked="selectedMergeSceneIDs.includes(sc.id)" :disabled="!availableScenes.some(item => item.id === sc.id) || mergeBusy" @change="toggleMergeScene(sc)"> 合镜</label>
            <span class="scene-order" :class="orderColor(sc.order)">{{ sc.order }}</span>
            <div class="scene-title">
              <div>{{ sc.title || '场景 ' + sc.order }}</div>
              <span class="badge" :class="sceneBadgeClass(sc)">{{ sceneStatusText(sc) }}</span>
            </div>
            <button class="btn btn-sm btn-secondary scene-director-entry" title="在当前页完成扩写、导演拆镜、参考图和生成准备" @click="openEditScene(sc, 'scene')">导演工作台</button>
            <button v-if="sceneSupportsCombatLoras(sc)" class="btn btn-sm btn-ghost" :disabled="combatLoraBusy" @click="openCombatLoras('scene', sc)">武戏 LoRA</button>
          </div>

          <div class="scene-preview">
            <img v-if="sc.image_file" :src="imageUrl(sc)" class="scene-img" alt="分镜画面"
              @click="viewImage(sc)" />
            <div v-else class="scene-placeholder">
              <span class="ph-icon">🎨</span>
              <span v-if="sc.status === 'image_pending'">画面生成中…（约 30 秒）</span>
              <span v-else-if="sc.status === 'failed' && sc.error && sc.error.includes('画面')">画面生成失败</span>
              <span v-else>{{ sc.content ? '等待生成画面' : '等待生成剧本' }}</span>
              <span v-if="sc.status === 'image_pending'" class="ph-bar">
                <span class="ph-bar-fill"></span>
              </span>
            </div>
          </div>

          <p class="scene-content">{{ sc.content }}</p>
          <div class="scene-blocking-summary"><button class="btn btn-xs btn-secondary" @click="openDialogueAnalysis(sc)">对白分析</button><button class="btn btn-xs btn-secondary scene-blocking-entry" @click="openBlocking(sc)">人物站位</button><span>{{ blockingSummary(sc) }}</span><span v-if="sc.blocking_json" class="badge" :class="sc.blocking_image_applied?'badge-green':'badge-gray'">分镜图{{sc.blocking_image_applied?'已应用':'未应用'}}</span><span v-if="sc.blocking_json" class="badge" :class="sc.blocking_video_applied?'badge-green':'badge-gray'">视频{{sc.blocking_video_applied?'已应用':'未应用'}}</span><span v-if="sc.blocking_json && sc.blocking_stale" class="badge badge-red" title="本场正文已改动，已保存的人物站位不会再注入分镜图或视频提示词；请重新做站位分析或重新保存">站位已失效</span></div>
          <div class="scene-flow-status" aria-label="Scene生产进度"><span v-for="item in sceneWorkflowStages(sc)" :key="item.key" class="badge" :class="item.done?'badge-green':item.current?'badge-orange':'badge-gray'">{{item.label}}</span></div>
          <p v-if="sc.image_prompt" class="scene-prompt">🎨 {{ sc.image_prompt }}</p>
          <div v-if="sceneDialogues(sc).length" class="scene-dialogues">
            <div class="dialogue-budget" :class="{ danger: dialogueBudget(sc).overflow }">
              对白预计 {{ dialogueBudget(sc).minimum.toFixed(1) }} 秒 · 镜头 {{ Number(sc.duration || 0).toFixed(1) }} 秒
              <span v-if="dialogueBudget(sc).overflow">{{ dialogueBudget(sc).minimum > shotMaxSeconds ? '建议拆分镜头' : '建议增加时长' }}（不阻止生成）</span>
              <button v-if="dialogueBudget(sc).overflow && dialogueBudget(sc).minimum <= shotMaxSeconds" class="btn btn-xs btn-ghost" :disabled="busy" @click="applyDialogueDuration(sc)">应用建议时长</button>
            </div>
            <div v-for="d in sceneDialogues(sc)" :key="d.id" class="dialogue-row">
              <span class="dl-char">{{ dialogueSpeakerLabel(d) }}</span>
              <span class="dl-text">{{ d.text }}</span>
              <audio v-if="d.audio_file && d.status === 'ready'" :src="dubAudioUrl(d)" controls preload="none" class="dl-audio" />
              <span v-else-if="d.status === 'synthesizing'" class="dl-state">合成中…</span>
              <span v-else-if="d.status === 'failed'" class="dl-state dl-fail" :title="d.error">失败</span>
            </div>
          </div>

          <div class="scene-actions">
            <router-link class="btn btn-sm btn-secondary scene-studio-entry" :to="{ path: '/studio/scene', query: { project_id: id(), scene_id: sc.id } }" title="打开本场次完整3D Studio：搭白模、人物站位、机位；历史存档需人工选择恢复">3D Studio · 白模/机位</router-link>
            <button class="btn btn-sm btn-secondary" :disabled="busy" @click="openSceneSupplement(sc)">在此后插入补镜</button>
            <button class="btn btn-sm btn-secondary" :disabled="busy" title="铅笔故事版总图，仅供审阅，不进入视频生成" @click="openStoryboardSheet(sc)">故事版总图</button>
            <button v-if="sc.image_file && hasTemplate('minimax_h3_orbit_keyframes')" class="btn btn-sm btn-secondary" :disabled="busy" title="对当前分镜图做360°环绕，从全部帧里挑选满意的角度作为新的分镜图候选；适合1～3人、站位集中的中近景，多人或全景大概率转不起来" @click="openSceneOrbit(sc)">多角度重选（环绕）</button>
            <router-link class="btn btn-sm btn-secondary" :to="{ path: `/projects/${id()}/editor`, query: { episode: sc.episode_n || activeEpN, scene: sc.id, screen_text: 1, screen_text_cue: sceneScreenTextCues(sc)[0]?.id || undefined } }">{{sceneScreenTextCues(sc).length?'编辑功能字幕/屏幕文字':'＋ 功能字幕/屏幕文字'}}</router-link>
            <!-- 画面：无图生成，有图重新生成（始终可单独触发） -->
            <template v-if="!sc.image_file">
              <span v-if="sc.status === 'image_pending'" class="working">
                <span class="dot blue pulse"></span>画面生成中…
              </span>
              <template v-else>
                <button class="btn btn-sm btn-secondary" :disabled="busy || sc._working || !sceneEngineReady(sc)" :title="sceneEngineReady(sc) ? '' : '所选 Qwen-Image-2.1 工作流模板未安装'" @click="genImage(sc)">
                  {{ sc._working ? '生成中…' : (sc.status === 'failed' && sc.image_retries > 0 ? '重试画面' : '生成画面') }}
                </button>
                <label class="btn btn-sm btn-ghost" :class="{ disabled: busy || sc._working }">
                  上传分镜图<input type="file" accept="image/png,image/jpeg,image/webp" :disabled="busy || sc._working" hidden @change="e => uploadSceneImage(sc, e)" />
                </label>
              </template>
            </template>
            <template v-else>
              <button class="btn btn-sm btn-secondary" :disabled="busy || sc._working || isVideoWorking(sc) || !sceneEngineReady(sc)" :title="sceneEngineReady(sc) ? '' : '所选 Qwen-Image-2.1 工作流模板未安装'" @click="genImage(sc)">
                {{ sc._working ? '生成中…' : '重新生成画面' }}
              </button>
              <label class="btn btn-sm btn-ghost" :class="{ disabled: busy || sc._working || isVideoWorking(sc) }">
                替换分镜图<input type="file" accept="image/png,image/jpeg,image/webp" :disabled="busy || sc._working || isVideoWorking(sc)" hidden @change="e => uploadSceneImage(sc, e)" />
              </label>
              <!-- 视频：画面就绪即可单独触发；就绪后仍可重新生成 -->
              <span v-if="isVideoWorking(sc)" class="working">
                <span class="dot blue pulse"></span>{{ videoProgress(sc) }}
                <button class="btn btn-sm btn-danger stop-video" :disabled="sc._stopping" @click="stopVideo(sc)">
                  {{ sc._stopping ? '停止中…' : '⏹ 停止' }}
                </button>
              </span>
              <button v-else class="btn btn-sm" :class="{ 'btn-ghost': sc.status === 'video_ready' }" @click="genVideo(sc)">
                {{ sc.status === 'video_ready' ? '重新生成视频' : (sc.video_retries > 0 ? '重试视频' : '生成视频') }}
              </button>
              <button class="btn btn-sm btn-ghost" @click="viewImage(sc)">查看画面</button>
              <button class="btn btn-sm btn-ghost" @click="viewVideoPrompt(sc)">编辑视频提示词</button>
              <button v-if="sc.video_input_file || (sc.video_file && sc.video_gpu !== null && sc.video_gpu !== undefined)" class="btn btn-sm btn-secondary" @click="openFrameBrowser(sc)">查看全部帧</button>
              <button class="btn btn-sm btn-secondary frame-purpose-entry" @click="openFramePurpose(sc)">分镜图用于视频：{{ framePurposeLabel(sc) }}</button>
              <details class="scene-video-replace"><summary class="btn btn-sm btn-secondary">替换当前视频</summary><div class="scene-video-replace-menu"><label class="btn btn-sm btn-primary" :class="{disabled:busy||sc._videoReplacing||isVideoWorking(sc)}">{{sc._videoReplacing?'替换中…':'上传视频替换'}}<input type="file" accept="video/mp4,video/webm,video/quicktime,video/x-matroska" hidden :disabled="busy||sc._videoReplacing||isVideoWorking(sc)" @change="e=>replaceSceneVideoUpload(sc,e)"></label><select v-model.number="sceneVideoMaterialSelection[sc.id]" class="input input-sm"><option :value="0">选择项目视频素材</option><option v-for="material in projectVideoMaterials" :key="material.id" :value="material.id">{{material.name||material.path}}</option></select><button class="btn btn-sm btn-primary" :disabled="busy||sc._videoReplacing||!sceneVideoMaterialSelection[sc.id]" @click="replaceSceneVideoMaterial(sc)">使用所选素材替换</button><small>仅替换当前Scene正式视频；原视频和历史候选保留。</small></div></details>
              <button class="btn btn-sm btn-secondary" @click="openContinuity(sc)">连续性设置</button>
            </template>
            <span v-if="sc.status === 'failed' && sc.error" class="fail-msg">{{ sc.error }}</span>
          </div>

          <div v-if="sc.video_input_file || (sc.video_file && sc.video_gpu !== null && sc.video_gpu !== undefined)" class="video-box">
            <div class="scene-video-stage">
              <video :ref="el => sceneVideoEls[sc.id] = el" :src="videoUrl(sc)" controls preload="metadata" class="scene-video" @timeupdate="sceneVideoTimes[sc.id]=$event.target.currentTime" @seeked="sceneVideoTimes[sc.id]=$event.target.currentTime"></video>
              <div v-for="cue in activeSceneScreenText(sc)" :key="cue.id" class="scene-screen-text" :style="sceneScreenTextStyle(cue)"><strong>{{sceneScreenTextValue(cue)}}</strong><small v-if="cue.subtext" :style="cue.subtext_size>0?{fontSize:`${cue.subtext_size}px`}:{}">{{cue.subtext}}</small></div>
            </div>
            <p v-if="screenTextCues.some(cue=>cue.scene_id===sc.id&&cue.enabled&&cue.review_status==='approved')" class="screen-text-preview-note">当前播放器按本分镜0秒起实时预览功能文字；原始视频不变，正式导出使用同一相对时间。</p>
            <a class="btn btn-sm btn-ghost download" :href="videoUrl(sc) + '?download=1'">下载原始视频</a>
            <SceneSubtitleCheck :project-id="project.id" :scene-id="sc.id" @seek="t => seekSceneVideo(sc, t)" />
          </div>
        </div>
      </div>

      <!-- 场景分页 -->
      <nav v-if="currentScenes.length > scenePageSize" class="pager" aria-label="分镜分页">
        <button type="button" class="btn btn-sm btn-ghost" :disabled="scenePage <= 1" @click="goToScenePage(1)">« 首页</button>
        <button type="button" class="btn btn-sm btn-ghost" :disabled="scenePage <= 1" @click="goToScenePage(scenePage-1)">← 上一页</button>
        <div class="pager-pages" aria-label="分镜页码">
          <template v-for="item in scenePageItems" :key="item.key">
            <span v-if="item.ellipsis" class="pager-ellipsis" aria-hidden="true">…</span>
            <button v-else type="button" class="pager-page" :class="{active:item.page===scenePage}" :aria-current="item.page===scenePage?'page':undefined" @click="goToScenePage(item.page)">{{item.page}}</button>
          </template>
        </div>
        <button type="button" class="btn btn-sm btn-ghost" :disabled="scenePage >= scenePageCount" @click="goToScenePage(scenePage+1)">下一页 →</button>
        <button type="button" class="btn btn-sm btn-ghost" :disabled="scenePage >= scenePageCount" @click="goToScenePage(scenePageCount)">末页 »</button>
        <form class="pager-jump" @submit.prevent="jumpToScenePage">
          <label for="scene-page-jump">跳至</label>
          <input id="scene-page-jump" v-model.number="scenePageJump" type="number" min="1" :max="scenePageCount" step="1" class="input" aria-label="输入分镜页码">
          <button type="submit" class="btn btn-sm btn-secondary">跳转</button>
        </form>
        <span class="pager-info">第 {{ scenePage }} / {{ scenePageCount }} 页 · 共 {{ currentScenes.length }} 个分镜</span>
      </nav>
    </section>

    <!-- 只读成片历史；正式编排与合并仅在剪辑台“最终成片”工作区 -->
    <section class="section" v-if="visibleMerges.length">
      <div class="section-head">
        <div>
          <span class="overline">已导出成片</span>
          <h2>第{{ activeEpN }}集 · 成片历史</h2>
          <p class="sub">这里只播放和下载已经提交的成片，不提供第二套合并或编排操作。</p>
        </div>
      </div>

      <div class="merge-history-grid">
          <article v-for="m in visibleMerges" :key="m.id" class="card merge-history-card">
            <div class="merge-info">
              <span class="badge" :class="mergeBadgeClass(m.status)">{{ mergeStatusText(m) }}</span>
              <span class="merge-time">第{{ m.episode_n || 1 }}集 · {{ m.created_at?.slice(0, 16).replace('T', ' ') }}</span>
              <span v-if="m.error" class="fail-msg">{{ m.error }}</span>
            </div>
            <div v-if="m.status === 'success' && m.output_file" class="merge-result">
              <video :src="outputUrl(0, m.output_file)" controls preload="metadata" class="merge-history-video"></video>
              <div class="merge-links">
                <a class="btn btn-sm btn-ghost" :href="outputUrl(0, m.output_file) + '?download=1'">下载成片</a>
                <a class="btn btn-sm btn-ghost" :href="outputUrl(0, m.output_file.replace(/\.mp4$/, '.srt')) + '?download=1'" v-if="m.subtitle">下载字幕</a>
                <button class="btn btn-sm btn-danger" :disabled="m._deleting" @click="deleteMergeRecord(m)">{{m._deleting?'删除中…':'删除'}}</button>
              </div>
            </div>
            <div v-else-if="m.status === 'running' || m.status === 'pending'" class="merge-working">
              <span class="dot blue pulse"></span>正在拼接视频，请稍候…
            </div>
          </article>
          <nav v-if="mergePageCount > 1" class="merge-pagination" aria-label="成片历史分页">
            <button type="button" class="btn btn-sm btn-ghost" :disabled="mergePage===1" @click="goToMergePage(mergePage-1)">← 上一页</button>
            <button v-for="item in mergePageItems" :key="`merge-page-${item}`" type="button" class="btn btn-sm" :class="item===mergePage?'btn-primary':'btn-ghost'" @click="goToMergePage(item)">{{item}}</button>
            <button type="button" class="btn btn-sm btn-ghost" :disabled="mergePage===mergePageCount" @click="goToMergePage(mergePage+1)">下一页 →</button>
            <span class="merge-page-info">第 {{mergePage}} / {{mergePageCount}} 页 · 共 {{episodeMerges.length}} 条</span>
          </nav>
        </div>
    </section>

    <div v-if="sceneMergePreview" class="modal-mask" @click.self="closeSceneMergePreview">
      <div class="modal card modal-lg scene-merge-modal">
        <h2>确认合并 {{ sceneMergePreview.scene_ids.length }} 个相邻分镜</h2>
        <div class="field"><label>新分镜标题（预览，只读）</label><input :value="sceneMergePreview.title" class="input" readonly /></div>
        <div class="field"><label>合并内容（预览，只读，不进行 AI 重写）</label><textarea :value="sceneMergePreview.content" class="textarea" rows="10" readonly /></div>
        <p>总时长：{{ Number(sceneMergePreview.duration || 0).toFixed(1) }} 秒。默认镜头建议约 {{ shotMaxSeconds }} 秒；超过 {{ shotMaxSeconds }} 秒仍可手工合并，约 {{ longShotSeconds }} 秒一段通常更便于后续生成。</p>
        <ul class="scene-merge-warnings"><li v-for="warning in sceneMergePreview.warnings" :key="warning">{{ warning }}</li><li>原分镜将归档且媒体保留；新分镜不带图片或视频，不会自动生成图片或视频。</li></ul>
        <div v-if="mergeError" class="notice error-notice">{{ mergeError }}</div>
        <label class="merge-confirm"><input v-model="sceneMergeConfirmed" type="checkbox" /> 我确认归档原分镜，并创建无图片、无视频的新分镜</label>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="mergeBusy" @click="closeSceneMergePreview">取消</button><button class="btn btn-danger" :disabled="mergeBusy || !sceneMergeConfirmed" @click="applySelectedSceneMerge">{{ mergeBusy ? '合并中…' : '确认合镜' }}</button></div>
      </div>
    </div>

    <div v-if="sheetScene" class="modal-mask" @click.self="closeStoryboardSheet">
      <div class="modal card modal-lg storyboard-sheet-modal">
        <h2>「{{ sheetScene.title }}」故事版总图</h2>
        <p class="field-hint">先生成或手写锚点（每行一个「P1：…」，最多15个），确认后再提交 Qwen 出图。总图只供审阅，不会作为 H3 参考图，也不会进入任何视频提交。</p>
        <div class="field"><label>故事版锚点</label><textarea v-model="sheetAnchors" class="textarea" rows="8" :disabled="sheetBusy" placeholder="P1：……&#10;P2：……" /></div>
        <div v-if="sheetError" class="notice error-notice">{{ sheetError }}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="sheetBusy" @click="closeStoryboardSheet">关闭</button><button class="btn btn-secondary" :disabled="sheetBusy" @click="draftStoryboardAnchors">{{ sheetBusy && !sheetAnchors ? '拆解中…' : (sheetAnchors ? '重新拆解锚点' : 'AI拆解锚点') }}</button><button class="btn" :disabled="sheetBusy || !sheetAnchors.trim() || sheetGenerating" @click="submitStoryboardSheet">{{ sheetGenerating ? '出图中…' : '确认锚点并出图' }}</button></div>
        <template v-if="sheetLatest">
          <p v-if="sheetLatest.source_sha256 && sheetLatest.source_sha256 !== sheetSourceHash" class="error-text">本场正文、镜头或对白在出图后已变化，此总图可能过期</p>
          <div v-if="sheetLatest.error" class="notice error-notice">{{ sheetLatest.error }}</div>
          <img v-if="sheetLatest.image" :src="api.inputUrl(id(), sheetLatest.image)" class="storyboard-sheet-image" alt="故事版总图" @click="viewer = api.inputUrl(id(), sheetLatest.image)" />
        </template>
      </div>
    </div>

    <div v-if="orbitScene" class="modal-mask" @click.self="closeSceneOrbit">
      <div class="modal card modal-lg scene-orbit-modal">
        <h2>「{{ orbitScene.title }}」多角度重选（环绕）</h2>
        <p class="field-hint">以当前分镜图为首帧和尾帧做一次360°水平环绕：时间冻结、人物姿势不变，只有机位移动；原机位背后的背景由模型推测，不会改动作，也不做俯仰和推拉。生成后请从下方所有帧中挑选满意的角度，采用后成为新的分镜图候选，旧图可在候选中切回。</p>
        <p class="field-hint">画幅保持原图比例（如16:9），不裁切、不拉伸；生成时按约768×768像素量计算，采用时放大回原图尺寸，放大不增加细节。</p>
        <div class="notice">仅适合1～3人、站位集中的中近景。环绕LoRA只用单人素材训练，多人、人物分散或远景全景时大概率转不起来，只会得到几乎静止的画面；宽画幅也未经LoRA作者测试。</div>
        <div v-if="orbitError" class="notice error-notice">{{ orbitError }}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="orbitBusy" @click="closeSceneOrbit">关闭</button><button class="btn" :disabled="orbitBusy || orbitGenerating" @click="submitSceneOrbit">{{ orbitGenerating ? '环绕生成中…' : (orbitFrameList.length ? '重新环绕' : '开始环绕') }}</button></div>
        <template v-if="orbitLatest">
          <div v-if="orbitLatest.error" class="notice error-notice">{{ orbitLatest.error }}</div>
          <template v-if="orbitFrameList.length">
            <img :src="api.inputUrl(id(), orbitFrameList[orbitPick])" class="orbit-preview" alt="所选角度" @click="viewer = api.inputUrl(id(), orbitFrameList[orbitPick])" />
            <div class="field"><label>第 {{ orbitPick + 1 }} / {{ orbitFrameList.length }} 帧<span v-if="orbitLatest.adopted_frame === orbitPick">（已采用）</span></label><input v-model.number="orbitPick" type="range" min="0" :max="orbitFrameList.length - 1" step="1" class="orbit-slider" /></div>
            <div class="orbit-thumbs"><img v-for="(file, i) in orbitFrameList" :key="file" :src="api.inputUrl(id(), file)" :class="['orbit-thumb', { active: i === orbitPick }]" :alt="`第${i + 1}帧`" loading="lazy" @click="orbitPick = i" /></div>
            <div class="modal-actions"><button class="btn" :disabled="orbitBusy" @click="adoptSceneOrbitFrame">采用为分镜图候选</button></div>
          </template>
        </template>
      </div>
    </div>

    <div v-if="supplementScene" class="modal-mask" @click.self="closeSceneSupplement">
      <div class="modal card modal-lg scene-supplement-modal">
        <h2>在「{{ supplementScene.title }}」之后插入补镜</h2>
        <div class="field"><label>补镜描述（本场唯一剧情来源；台词只能写在这里）</label><textarea v-model="supplementBrief" class="textarea" rows="3" :disabled="supplementBusy" placeholder="例：韩立收功起身，望向洞外" /></div>
        <p class="field-hint">前后相邻场景只用于保持人物、服装、伤势、道具和光线连续；地点默认沿用前一场。草稿确认后才插入，不会自动生成图片或视频。</p>
        <template v-if="supplementDraft">
          <div class="field"><label>标题</label><input v-model="supplementDraft.draft.title" class="input" /></div>
          <div class="field"><label>正文</label><textarea v-model="supplementDraft.draft.content" class="textarea" rows="6" /></div>
          <div class="field"><label>时长（秒）</label><input v-model.number="supplementDraft.draft.duration" type="number" :min="sceneMinSeconds" :max="shotMaxSeconds" step="0.5" class="input" /></div>
          <p>地点：{{ supplementDraft.draft.location || '未指定' }} · 人物：{{ (supplementDraft.draft.characters || []).join('、') || '无' }}</p>
          <div v-if="supplementDraft.draft.dialogues?.length" class="scene-dialogues"><div v-for="(d, i) in supplementDraft.draft.dialogues" :key="i" class="dialogue-row"><span class="dl-char">{{ d.character || '旁白' }}</span><span class="dl-text">{{ d.text }}</span></div></div>
          <ul v-if="supplementDraft.warnings?.length" class="scene-merge-warnings"><li v-for="warning in supplementDraft.warnings" :key="warning">{{ warning }}</li></ul>
        </template>
        <div v-if="supplementError" class="notice error-notice">{{ supplementError }}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="supplementBusy" @click="closeSceneSupplement">取消</button><button class="btn btn-secondary" :disabled="supplementBusy || !supplementBrief.trim()" @click="draftSceneSupplement">{{ supplementBusy && !supplementDraft ? '生成中…' : (supplementDraft ? '重新生成草稿' : '生成草稿') }}</button><button class="btn" :disabled="supplementBusy || !supplementDraft" @click="applySceneSupplementDraft">确认插入</button></div>
      </div>
    </div>

    <!-- 独立改名弹窗：只调用 rename PATCH，不复用会更新媒体字段的旧编辑表单 -->
    <div v-if="framePurposeScene" class="modal-mask frame-purpose-mask" @click.self="closeFramePurpose">
      <div class="modal card frame-purpose-modal">
        <h2>分镜图用于视频</h2>
        <div class="field"><label>用途</label><select v-model="framePurposeForm.role" class="input"><option value="start">起始帧</option><option value="keyframe">关键帧</option><option value="end">结束帧</option><option value="none">不用于视频</option></select></div>
        <div v-if="framePurposeForm.role === 'keyframe'" class="field"><label>关键帧时间（秒，可不填）</label><input v-model="framePurposeForm.time" type="number" min="0" :max="framePurposeScene.duration" step="0.01" class="input" placeholder="未指定" /></div>
        <p class="field-hint">Ref2VA 中这是软约束而非硬帧；严格首尾需选择对应首尾帧模式。连续性尾帧会覆盖当前显式设置，手工选择的帧优先级更高。默认用途为关键帧，时间未指定；“不用于视频”不会删除图片。</p>
        <div v-if="framePurposeError" class="notice error-notice">{{ framePurposeError }}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="framePurposeSaving" @click="closeFramePurpose">取消</button><button class="btn" :disabled="framePurposeSaving || !framePurposeValid" @click="saveFramePurpose">{{ framePurposeSaving ? '保存中…' : '显式保存' }}</button></div>
      </div>
    </div>

    <div v-if="assetRenameTarget" class="modal-mask" @click.self="closeAssetRename">
      <form class="modal card" @submit.prevent="saveAssetRename">
        <h2>{{ assetRenameTarget.kind === 'character' ? '角色' : (assetRenameTarget.assetKind === 'location' ? '场景' : '道具') }}改名</h2>
        <div class="field">
          <label for="asset-rename-name">新名称</label>
          <input id="asset-rename-name" v-model="assetRenameName" class="input" maxlength="100" autofocus />
          <span class="field-hint">去除首尾空格后最多 100 个字符</span>
        </div>
        <div v-if="assetRenameError" class="notice error-notice" role="alert">{{ assetRenameError }}</div>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" :disabled="assetRenameBusy" @click="closeAssetRename">取消</button>
          <button type="submit" class="btn" :disabled="assetRenameBusy || !assetRenameName.trim()">{{ assetRenameBusy ? '保存中…' : '保存' }}</button>
        </div>
      </form>
    </div>

    <!-- 场景编辑弹窗 -->
    <div v-if="editingScene" class="modal-mask scene-director-mask" role="dialog" aria-modal="true" aria-label="Scene导演工作台">
      <div class="modal card scene-edit-modal scene-director-workspace">
        <div class="scene-workspace-head">
          <div><span class="overline">场景导演工作区</span><h2>场景 {{ editingScene.order }} · {{ editingScene.title || '未命名' }}</h2><p class="sub">在当前页连续完成场景扩写、导演拆镜、参考图和生成准备；关闭后仍保留原分页与步骤。</p></div>
          <button class="btn btn-sm btn-ghost" @click="closeSceneWorkspace">关闭</button>
        </div>
        <nav class="scene-workspace-steps" aria-label="Scene导演流程">
          <button class="btn btn-sm" :class="sceneWorkspaceStep==='scene'?'btn-primary':'btn-ghost'" @click="setSceneWorkspaceStep('scene')">1. 场景扩写</button>
          <button class="btn btn-sm" :class="sceneWorkspaceStep==='director'?'btn-primary':'btn-ghost'" @click="setSceneWorkspaceStep('director')">2. AI导演拆镜</button>
          <button class="btn btn-sm" :class="sceneWorkspaceStep==='media'?'btn-primary':'btn-ghost'" @click="setSceneWorkspaceStep('media')">3. 参考图与生成</button>
        </nav>
        <StudioSceneGeneration v-if="sceneWorkspaceStep !== 'director'" :project-id="id()" :scene-id="editingScene.id" :image-file="editingScene.image_file || ''" :video-file="editingScene.video_3d_ref_video || ''" allow-adopt @scene-changed="refreshSceneWorkspace" />
        <div v-show="sceneWorkspaceStep === 'scene'" class="scene-workspace-pane">
        <div class="field">
          <label>场景标题</label>
          <input v-model="sceneForm.title" class="input" />
        </div>
        <div class="field">
          <label>分镜时长（秒）</label>
          <input v-model.number="sceneForm.duration" class="input" type="number" :min="sceneMinSeconds" :max="h3DurationMax" step="0.1" />
          <div class="field-hint">当前平台生成上限为 {{h3DurationMax}} 秒；普通分镜建议保持{{sceneMinSeconds}}–{{shotMaxSeconds}}秒，只有高显存实例实测通过后才应提高平台上限。</div>
        </div>
        <div class="field">
          <label>导演类型</label>
          <select v-model="sceneForm.scene_mode" class="input"><option value="">自动判断（兼容旧场景）</option><option value="文戏">文戏</option><option value="武戏">武戏 / 追逐 / 近身攻防 / 仙术对轰</option><option value="文武混合">文武混合</option></select>
          <div class="field-hint">选择后，AI导演拆镜与MiniMax H3视频提示词将使用对应规则；武戏强调3–6秒实时动作、碰撞结果和禁止慢动作。</div>
        </div>
        <div class="field">
          <div class="field-label-actions"><label>场景正文（视频提示词）</label><div><button type="button" class="btn btn-sm btn-secondary" :disabled="storyPreviewBusy || savingScene || storyApplyBusy || !sceneForm.content.trim()" @click="previewIntegratedStory">{{ storyPreviewBusy ? '整合分析中…' : '按原文整合对白' }}</button><button type="button" class="btn btn-sm btn-secondary" :disabled="expandingSceneContent || !sceneForm.content.trim()" @click="expandSceneContent">{{ expandingSceneContent ? '导演扩写中…' : 'AI导演扩写' }}</button></div></div>
          <textarea v-model="sceneForm.content" class="textarea" rows="3" placeholder="描述画面动作、镜头运动、对白…" />
          <input v-model="sceneExpandRequirements" class="input" placeholder="可选：输入创作要求，如加强逃亡节奏与空间阻碍" />
          <div v-if="sceneExpandPreview" class="scene-expand-preview">
            <label>扩写预览（可编辑，尚未保存）</label>
            <textarea v-model="sceneExpandPreview.content" class="textarea" rows="10" />
            <div v-if="sceneExpandPreview.director_note" class="field-hint"><strong>导演说明：</strong>{{ sceneExpandPreview.director_note }}</div>
            <div class="field-hint">已有结构化 Shots 不会被自动覆盖；可用下方入口保存正文并继续 AI 镜头设计，预览确认后再替换旧镜头。</div>
            <button type="button" class="btn btn-sm" @click="applyExpandedSceneContent">应用到正文</button>
            <button type="button" class="btn btn-sm btn-secondary" :disabled="savingScene" @click="applyAndOpenSceneDirector">应用、保存并继续镜头设计</button>
          </div>
        </div>
        <div class="field"><label>人物用途</label><div v-if="characters.length" class="role-grid"><div v-for="ch in characters" :key="ch.id" class="role-row"><strong>{{ ch.name }}</strong><label><input type="checkbox" :checked="sceneRoleHas('visible', ch.name)" @change="toggleSceneRole('visible', ch.name, $event.target.checked)" /> 画面可见</label><label><input type="checkbox" :checked="sceneRoleHas('voice', ch.name)" @change="toggleSceneRole('voice', ch.name, $event.target.checked)" /> 发声</label><label><input type="checkbox" :checked="sceneRoleHas('mentioned', ch.name)" @change="toggleSceneRole('mentioned', ch.name, $event.target.checked)" /> 仅提及</label></div></div><div v-else class="field-hint">请先建立角色资产。</div><div class="field-hint">可见与发声可同时勾选；“仅提及”与二者互斥。只有画面可见人物需要四视图。</div></div>
        <div class="field"><label>场景图生成模板</label><select v-model="sceneForm.image_engine" class="input"><option value="minimax_h3">MiniMax H3 SelfLift（当前默认）</option><option value="qwen_image_2_1" :disabled="!qwenSceneTemplateReady">Qwen-Image-2.1{{ qwenSceneTemplateReady ? '' : '（工作流模板未安装）' }}</option></select><div class="field-hint">仅决定剧情场景图工作流；视频仍使用现有 H3 流程。Qwen 模板安装并启用后才可选择。</div></div>
        <div class="field">
          <div class="field-label-actions"><label>{{sceneForm.image_engine==='qwen_image_2_1'?'Qwen-Image-2.1 场景图提示词':`H3 ${sceneFrameChoiceLabel}画面提示词`}}</label><span class="scene-frame-choice" data-testid="scene-frame-choice"><select v-model="sceneFrameChoice.role" class="input input-sm" :disabled="redesigningScenePrompt" aria-label="分镜帧类型"><option value="start">首帧（起始帧）</option><option value="keyframe">关键帧</option><option value="end">尾帧（结束帧）</option><option value="none">不用于视频</option></select><input v-if="sceneFrameChoice.role === 'keyframe'" v-model="sceneFrameChoice.time" type="number" min="0" :max="sceneForm.duration" step="0.1" class="input input-sm scene-frame-time" placeholder="秒，可不填" aria-label="关键帧时间（秒）" :disabled="redesigningScenePrompt" /><button class="btn btn-sm btn-secondary" :disabled="redesigningScenePrompt || !sceneForm.content.trim() || !sceneFrameChoiceValid" @click="redesignScenePrompt">{{ redesigningScenePrompt ? '生成中…' : sceneForm.image_engine==='qwen_image_2_1'?'生成 Qwen-Image-2.1 提示词':`生成 H3 ${sceneFrameChoiceLabel}提示词` }}</button></span></div>
          <div class="field-hint">先选择这张分镜图是首帧、关键帧还是尾帧，AI 会按所选帧和剧情定格对应时刻；生成时同时保存为「分镜图用于视频」的用途。</div>
          <PromptReferenceBar v-if="sceneForm.image_engine !== 'qwen_image_2_1'" :bindings="sceneStoryboardBindings" :hint="sceneReferencesUnsaved ? '参考图勾选或顺序已改动但未保存，编号以保存或重新生成提示词后为准' : ''" @insert="insertSceneImageTag" />
          <textarea v-if="sceneForm.image_engine==='qwen_image_2_1'" v-model="sceneForm.image_prompt" class="textarea" rows="6" placeholder="根据剧情和有序 <imageN> 参考图生成 Qwen-Image-2.1 单段画面描述。" />
          <template v-else>
            <PromptReferenceEditor ref="sceneImagePromptInput" v-model="sceneForm.image_prompt" :bindings="sceneStoryboardBindings" :rows="6" :placeholder="`根据当前剧情、镜头设计和已选参考图，生成 H3 六段式${sceneFrameChoiceLabel}提示词。`" />
            <div v-for="item in sceneImagePromptIssues" :key="item.raw" class="field-hint prompt-ref-issue">{{ item.raw }}：{{ item.issue }}</div>
          </template>
          <div class="field-hint">人物身份与造型由参考图控制；提示词只描述当前镜头中实际出现的主体、动作、构图和光线。修改后需保存并重新生成画面。</div>
        </div>
        <div class="field"><label>视频动作正文（可手工修改）</label><textarea v-model="sceneForm.video_prompt" class="textarea" rows="6" placeholder="填写可见动作、结束状态和运镜；留空则自动生成。首帧、连续性和 H3 六段契约由系统固定保护。" /></div>
        <div class="field">
          <label>本场角色造型套装</label>
          <div v-if="!sceneCharactersForOutfits().length" class="field-hint">本场未识别到项目角色。</div>
          <div v-for="ch in sceneCharactersForOutfits()" :key="ch.id" class="outfit-select-row"><strong>{{ch.name}}</strong><select v-model.number="selectedSceneOutfits[ch.id]" class="input"><option :value="0">未选择（使用默认）</option><optgroup v-for="g in groupOutfitsByStage(sceneOutfitOptions[ch.id]||[])" :key="g.key" :label="g.label"><option v-for="o in g.outfits" :key="o.id" :value="o.id" :disabled="o.audit_status!=='approved'&&o.audit_status!=='published'">{{o.name}} · {{o.audit_status}}</option></optgroup></select><router-link :to="`/projects/${id()}/characters/${ch.id}/looks`" class="btn btn-sm btn-ghost">管理造型</router-link></div>
          <div class="field-hint">每个角色在一个场景中选择一套完整造型；镜头未单独覆盖时继承本场选择。</div>
        </div>
        <div class="field">
          <label>参考图片</label>
          <div class="reference-search">
            <input v-model="sceneReferenceSearch" type="search" class="input" aria-label="搜索参考素材" placeholder="输入人名、场景或道具名中的任意字，快速过滤素材">
            <button v-if="sceneReferenceSearch" type="button" class="btn btn-xs btn-ghost" @click="sceneReferenceSearch=''">清空搜索</button>
            <span class="field-hint" aria-live="polite">显示 {{filteredSceneReferenceCandidates.length}} / {{sceneReferenceCandidates.length}} 张 · 已选 {{selectedSceneReferences.length}} 张（筛选不影响勾选）</span>
          </div>
          <div v-if="sceneReferenceCandidates.length && !filteredSceneReferenceCandidates.length" class="field-hint">没有匹配的素材，请换个字或清空搜索；已选素材仍保留。</div>
          <div v-if="!sceneReferenceCandidates.length" class="field-hint">暂无可用图片，请先生成或上传人物四视图、造型、场景或道具参考图。</div>
          <p v-for="ref in invalidSceneReferences" :key="referenceKey(ref)" class="field-hint" role="alert">失效参考 {{referenceKey(ref)}}：{{ref.invalid_reason || '来源不存在或不可用'}}。不会静默替换；请核对并重新勾选后保存。</p>
          <div class="reference-picker"><div v-for="ref in filteredSceneReferenceCandidates" :key="ref.key" class="reference-option" :class="{ selected: referenceIndex(ref) >= 0 }"><img :src="api.inputUrl(id(), ref.covered_image || ref.image)" @click="toggleSceneReference(ref)"><div><strong>{{ referenceIndex(ref) >= 0 ? `${selectedSceneReferences[referenceIndex(ref)].use_krea2 ? '用于生成分镜图' : '不用于分镜图'} / ${selectedSceneReferences[referenceIndex(ref)].use_h3 ? '用于后续视频参考' : '不用于后续视频'}` : '未选择' }}</strong><span>{{ ref.label }}</span><div v-if="faceCoverAllowed(ref)" class="reference-face-cover"><em v-if="ref.covered_image" class="tag">已遮脸（仅本Scene）</em><button type="button" class="btn btn-xs btn-ghost" @click="faceCoverTarget = ref">{{ ref.covered_image ? '调整遮脸 / 恢复原图' : '局部遮脸' }}</button></div><div v-if="referenceIndex(ref) >= 0" class="reference-flags"><label><input v-model="selectedSceneReferences[referenceIndex(ref)].use_krea2" type="checkbox"> 生成分镜图时使用</label><label><input v-model="selectedSceneReferences[referenceIndex(ref)].use_h3" type="checkbox"> 后续视频时使用</label><button type="button" @click="moveReference(referenceIndex(ref), -1)">↑</button><button type="button" @click="moveReference(referenceIndex(ref), 1)">↓</button></div></div></div></div>
          <div class="field-hint"><strong>角色名变化：</strong>请在项目资产区点击“资产名称对账”，把“柳石”合并到已有“青衣高大男子”等同一角色；确认一次后，所有现有及未来Scene自动继承同一套标准像，无需逐镜绑定。<br><strong>生成场景图：</strong>MiniMax H3 SelfLift 最多 9 张参考图；Qwen-Image-2.1 多图编辑最多 16 张。出场人物四视图会自动补入。<br><strong>生成后续视频：</strong>已确认的分镜图作为起始帧；这里只选择需要额外提供给视频模型的人物、造型或道具参考图，最多 8 张。</div>
        </div>
        <div v-if="sceneError" class="notice error-notice">{{ sceneError }}</div>
        <div class="modal-actions">
          <button class="btn btn-ghost" @click="closeSceneWorkspace">返回当前分页</button>
          <button class="btn btn-secondary" :disabled="savingScene || storyApplyBusy" @click="saveScene(true)">{{ savingScene ? '保存中…' : '保存并关闭' }}</button>
          <button class="btn" :disabled="savingScene || storyApplyBusy" @click="saveSceneAndContinueDirector">{{ savingScene ? '保存中…' : '保存并继续AI导演拆镜' }}</button>
        </div>
        </div>
        <div v-show="sceneWorkspaceStep === 'director'" class="scene-workspace-pane scene-director-pane">
          <ShotDirectorEditor ref="sceneShotDirector" :key="`detail-shot-director-${editingScene.id}`" :project-id="id()" :scene-id="editingScene.id" :genre="project?.genre || ''" :tone="project?.tone || ''" :scene-title="editingScene.title || ''" :scene-content="editingScene.content || ''" :scene-mode="editingScene.scene_mode || ''" @scene-changed="refreshSceneWorkspace" @scene-materialized="handleWorkspaceMaterialized" />
          <div class="scene-workspace-footer"><button class="btn btn-ghost" @click="setSceneWorkspaceStep('scene')">← 返回场景扩写</button><button class="btn" @click="setSceneWorkspaceStep('media')">继续参考图与生成 →</button></div>
        </div>
        <div v-show="sceneWorkspaceStep === 'media'" class="scene-workspace-pane">
          <div class="scene-production-summary"><span class="badge" :class="sceneBadgeClass(editingScene)">{{ sceneStatusText(editingScene) }}</span><strong>{{ editingScene.shot_count || 0 }} 个导演 Shot</strong><span>{{ Number(editingScene.duration || 0).toFixed(1) }} 秒</span></div>
          <p class="sub">参考图仍在“场景扩写”步骤中统一选择；这里直接完成画面、连续性和视频提示词审核。</p>
          <div class="scene-workspace-media-actions">
            <button class="btn btn-secondary" :disabled="busy || editingScene._working || !sceneEngineReady(editingScene)" @click="workspaceGenerateImage">{{ editingScene.image_file ? '重新生成分镜图' : '生成分镜图' }}</button>
            <button class="btn btn-secondary" @click="openWorkspaceContinuity">连续性设置</button>
            <button class="btn" @click="openWorkspaceVideoPrompt">准备并审核视频提示词</button>
            <button v-if="editingScene.image_file" class="btn btn-ghost" @click="viewImage(editingScene)">查看分镜图</button>
          </div>
          <div v-if="editingScene.image_file" class="scene-workspace-preview"><img :src="imageUrl(editingScene)" alt="当前分镜图" /></div>
          <div class="scene-workspace-footer"><button class="btn btn-ghost" @click="setSceneWorkspaceStep('director')">← 返回导演拆镜</button><button class="btn btn-secondary" @click="openNextSceneWorkspace">保存进度并处理下一 Scene →</button><button class="btn btn-ghost" @click="closeSceneWorkspace">返回第 {{ scenePage }} 页</button></div>
        </div>
      </div>
    </div>

    <div v-if="storyPreview" class="modal-mask" @click.self="closeStoryPreview">
      <div class="modal card blocking-modal"><h2>按原文整合故事与对白</h2><p class="field-hint">AI 结合当前故事动作、原文章节和逐字对白，分析说话人、画外发声与自然时序。下列对白文字只读；未知归属不会猜成普通对白，必须人工审阅。</p>
        <div class="field"><label>故事预览（可编辑，尚未保存）</label><textarea v-model="storyPreview.content" class="textarea" rows="12" /></div>
        <div v-for="dialogue in storyPreview.dialogues" :key="dialogue.id" class="card"><label>原句（只读）</label><textarea :value="dialogue.text" readonly class="textarea" rows="2"/><div class="field-row"><div class="field"><label>说话人</label><input v-model="dialogue.speaker" class="input" placeholder="待确认"></div><div class="field"><label>类型</label><select v-model="dialogue.speech_type" class="input"><option value="dialogue">对白</option><option value="offscreen_dialogue">画外对白</option><option value="monologue">内心独白</option><option value="narration">旁白</option><option value="sound_effect">音效</option><option value="unknown">未知（必须审阅）</option></select></div></div></div>
        <div v-if="storyPreview.warnings.length" class="warning"><div v-for="warning in storyPreview.warnings" :key="warning">{{warning}}</div></div><div v-if="storyPreviewError" class="notice error-notice">{{storyPreviewError}}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="storyApplyBusy" @click="closeStoryPreview">关闭</button><button class="btn" :disabled="storyApplyBusy || !storyPreview.content.trim()" @click="applyIntegratedStory">{{storyApplyBusy?'应用中…':'确认应用故事与对白'}}</button></div>
      </div>
    </div>

    <div v-if="dialogueAnalysisScene" class="modal-mask" @click.self="dialogueAnalysisScene = null">
      <div class="modal card blocking-modal"><h2>场景 {{dialogueAnalysisScene.order}} · 对白分析</h2><p class="field-hint">台词来自 Scene 原文引号，保持原字节与标点；AI 只分析归属。请审阅后显式应用；未知角色仍会保留原台词并标记待确认。</p><p class="warning">删除对白只排除该原文项，不改故事内容、媒体、配音文件；需应用生效。已排除对白不会参与生成，配音不会混音排除项。</p>
        <div class="modal-actions"><button class="btn btn-secondary" :disabled="dialogueAnalysisBusy" @click="analyzeDialogue">{{dialogueAnalysisBusy?'分析中…':'AI分析归属'}}</button></div>
        <div v-for="item in dialogueAnalysis.items" :key="item.index" class="card dialogue-analysis-item" :class="{ 'dialogue-analysis-excluded': item.excluded }"><div class="field-label-actions"><label>原文台词 {{item.index+1}}（只读）</label><button type="button" class="btn btn-xs" :class="item.excluded ? 'btn-secondary' : 'btn-ghost'" :disabled="dialogueAnalysisBusy" @click="setDialogueExcluded(item, !item.excluded)">{{item.excluded ? '恢复这条对白' : '删除这条对白'}}</button></div><textarea :value="item.text" readonly class="textarea" rows="2"/><p v-if="item.excluded" class="field-hint">已排除，不会参与生成</p><div v-else class="field-row"><div class="field"><label>说话人</label><input v-model="item.speaker" class="input" placeholder="待确认"></div><div class="field"><label>受话人</label><input v-model="item.addressee" class="input"></div><div class="field"><label>类型</label><select v-model="item.speech_type" class="input"><option value="dialogue">对白</option><option value="offscreen_dialogue">画外对白</option><option value="monologue">内心独白</option><option value="narration">旁白</option></select></div><div class="field"><label>时间段</label><input v-model="item.time_segment" class="input" placeholder="如 2—5秒"></div></div><span v-if="!item.excluded && item.needs_review" class="badge badge-orange">待确认</span></div>
        <p v-if="!dialogueAnalysis.items.length" class="field-hint">尚未提取；点击 AI 分析。即使 AI 失败，已抽取的原文台词仍会显示。</p><div v-if="dialogueAnalysisWarning" class="warning">{{dialogueAnalysisWarning}}</div><div class="modal-actions"><button class="btn btn-ghost" @click="dialogueAnalysisScene=null">取消</button><button class="btn btn-secondary" :disabled="dialogueAnalysisBusy||!dialogueAnalysis.items.length" @click="applyDialogueAnalysis(false)">仅应用到对白表</button><button class="btn" :disabled="dialogueAnalysisBusy||!dialogueAnalysis.items.length" @click="applyDialogueAnalysis(true)">应用并更新视频提示词</button></div>
      </div>
    </div>

    <div v-if="blockingScene" class="modal-mask" @click.self="requestCloseBlocking">
      <div class="modal card blocking-modal"><h2>场景 {{blockingScene.order}} · 人物站位 · 空间与动作关系</h2><p class="field-hint">原文事实与 AI 建议分开保存；仅作为后续分镜图/视频提示词上下文，不自动生成、不阻断生成。朝向请同时写“面向谁”和“相对镜头正面/侧面/背面”。例如抱拳行礼应面向受礼者，不是两人一起向镜头行礼。</p>
        <div class="modal-actions"><button class="btn btn-secondary" :disabled="blockingBusy" @click="analyzeBlocking">{{blockingBusy?'分析中…':'AI站位分析'}}</button><button class="btn btn-ghost" :disabled="blockingBusy" @click="inheritBlocking">继承上一镜</button></div>
        <p v-if="blockingScene.blocking_stale" class="error-text" role="alert">本场正文已改动，已保存的人物站位不会再注入分镜图或视频提示词；请重新做「AI站位分析」或重新「显式保存」。</p>
        <button v-if="!showScenePrevis" type="button" class="btn btn-secondary" @click="showScenePrevis=true">打开轻量 3D 站位 / 机位预演</button>
        <ScenePrevisualization v-if="showScenePrevis" :key="blockingScene.id" :project-id="id()" :scene-id="blockingScene.id" :names="blockingDraft.characters.map(c=>c.name).filter(Boolean)" @adopt="adoptScenePrevis" @preview-prompt="preparePrevisPrompt" @frame-prompt-adopted="applyShotFramePromptResult" @invalidate-prompt="previsPromptRequest=null" @close="showScenePrevis=false" />
        <SceneBlockingPromptDraft v-if="previsPromptRequest" :key="previsPromptRequest.key" :project-id="id()" :scene-id="blockingScene.id" :request="previsPromptRequest" @close="previsPromptRequest=null" @adopted="applyPrevisPromptResult" />
        <div class="field-row"><div class="field"><label>原文事实（每行一条）</label><textarea v-model="blockingDraft.factsText" class="textarea" rows="4" /></div><div class="field"><label>站位建议（每行一条）</label><textarea v-model="blockingDraft.suggestionsText" class="textarea" rows="4" /></div></div>
        <div class="blocking-characters"><div class="field-label-actions"><label>人物表</label><button type="button" class="btn btn-sm btn-secondary" @click="addBlockingCharacter">＋ 添加人物</button></div><div v-for="(character,index) in blockingDraft.characters" :key="index" class="blocking-character-row"><input v-model="character.name" class="input" placeholder="姓名"><input v-model="character.position" class="input" placeholder="位置"><input v-model="character.facing" class="input" placeholder="面向谁 / 相对镜头正面、侧面、背面" title="例如：面向青年，身体相对镜头三分之二侧面；视线在右侧单独填写"><input v-model="character.gaze" class="input" placeholder="视线"><input v-model="character.visibility" class="input" placeholder="可见性"><button type="button" class="btn btn-sm btn-danger" @click="removeBlockingCharacter(index)">删除</button></div></div>
        <div class="blocking-relations"><div class="field-label-actions"><label>空间与动作关系（最多40条）</label><button type="button" class="btn btn-sm btn-secondary" :disabled="blockingDraft.relations.length>=40" @click="addBlockingRelation">＋ 添加关系</button></div><div v-for="(relation,index) in blockingDraft.relations" :key="relation.id||index" class="card dialogue-analysis-item"><div class="field-row"><div class="field"><label>类型</label><select v-model="relation.kind" class="input"><option value="interpersonal">人物关系</option><option value="camera">机位关系</option><option value="object_function">物体功能</option><option value="motion">动作轨迹</option></select></div><div class="field"><label>来源</label><select v-model="relation.source" class="input"><option value="fact">原文事实</option><option value="suggestion">建议</option></select></div></div><div class="field-row"><div class="field"><label>主体</label><input v-model="relation.subject" class="input"></div><div class="field"><label>参照物</label><input v-model="relation.reference" class="input"></div><div class="field"><label>关系</label><input v-model="relation.relation" class="input"></div></div><div class="field-row"><div class="field"><label>功能终点</label><input v-model="relation.functional_end" class="input"></div><div class="field"><label>起点</label><input v-model="relation.start" class="input"></div><div class="field"><label>终点</label><input v-model="relation.end" class="input"></div><div class="field"><label>轨迹</label><input v-model="relation.trajectory" class="input"></div></div><div class="field"><label>原文证据（每行一条；事实必填）</label><textarea v-model="relation.evidenceText" class="textarea" rows="2"/></div><button type="button" class="btn btn-sm btn-danger" @click="removeBlockingRelation(index)">删除关系</button></div></div>
        <div class="field-row"><div class="field"><label>机位 / 镜头</label><input v-model="blockingDraft.camera" class="input"></div><div class="field"><label>起始状态</label><input v-model="blockingDraft.start" class="input"></div><div class="field"><label>结束状态</label><input v-model="blockingDraft.end" class="input"></div></div><div class="field"><label>站位摘要</label><textarea v-model="blockingDraft.summary" class="textarea" rows="2" /></div>
        <div v-if="topviewEnabled" class="topview-dispatch card">
          <div class="field-label-actions"><label>实验：本 Scene 结尾俯视调度</label><button type="button" class="btn btn-sm btn-secondary" :disabled="topviewBusy || blockingBusy" @click="draftTopviewDispatch">{{ topviewBusy ? '推演中…' : 'AI推演结尾调度' }}</button></div>
          <p class="field-hint">只推演可见人物在本 Scene 结束时锚定场景地标的位置，不写画面坐标和外观；人物颜色标记跨 Scene 保持不变。确认后上一 Scene 的结尾写入「起始状态」、本次结果写入「结束状态」。</p>
          <template v-if="topviewDraft">
            <p class="field-hint">上一 Scene 结尾：{{ topviewPreviousEnd }}</p>
            <div v-for="(character, index) in topviewDraft.characters" :key="character.name" class="blocking-character-row"><span class="topview-marker">{{ character.name }}（{{ character.marker_color }}）</span><input v-model="topviewDraft.characters[index].position" class="input" placeholder="锚定场景地标的位置"><input v-model="topviewDraft.characters[index].posture" class="input" placeholder="姿态"><input v-model="topviewDraft.characters[index].facing" class="input" placeholder="朝向"><input v-model="topviewDraft.characters[index].holding" class="input" placeholder="持有物"></div>
            <div class="field"><label>概括</label><input v-model="topviewDraft.summary" class="input"></div>
            <div class="modal-actions"><button class="btn btn-ghost" :disabled="topviewBusy" @click="topviewDraft = null">放弃</button><button class="btn" :disabled="topviewBusy" @click="applyTopviewDispatch">确认写入人物站位</button></div>
          </template>
        </div>
        <div v-if="blockingScene.blocking_json" class="modal-actions"><button class="btn btn-secondary" :disabled="blockingBusy" @click="previewBlockingPrompt('image')">按此站位更新分镜图提示词</button><button class="btn btn-secondary" :disabled="blockingBusy" @click="previewBlockingPrompt('video')">按此站位更新视频完整执行稿</button></div><div v-if="blockingPromptPreview.kind" class="field"><label>{{blockingPromptPreview.kind==='image'?'分镜图提示词':'英文完整视频执行稿'}}预览（可编辑，尚未保存）</label><textarea v-model="blockingPromptPreview.prompt" class="textarea" rows="10"/><p v-if="blockingPromptPreview.kind==='video'" class="field-hint">这是按当前参考图、对白和站位编译的完整合法执行稿。明确确认后将保存为实际生成使用的 video_full_prompt，并同步提取动作正文；不会自动启动 GPU。</p><button class="btn" :disabled="blockingBusy||!blockingPromptPreview.prompt.trim()" @click="applyBlockingPrompt">确认保存此{{blockingPromptPreview.kind==='video'?'完整执行稿':'提示词'}}</button></div>
        <div v-if="blockingError" class="notice error-notice">{{blockingError}}</div><div class="modal-actions"><button class="btn btn-ghost" @click="requestCloseBlocking">关闭</button><button class="btn" :disabled="blockingBusy" @click="saveBlocking">显式保存</button></div>
        <div class="scene-end-state"><div class="field-label-actions"><label>本场结尾人物状态（下一场连续性参考）</label><span v-if="endState.stale" class="error-text">正文、角色或镜头结束状态已变化，此记录已失效，不会注入下一场</span><span v-else-if="endState.extractedBy" class="field-hint">来源：{{ ({ llm: 'AI提取', explicit: '正文结尾状态块' })[endState.extractedBy] || '手动' }}</span></div>
          <p class="field-hint">下一场若同地点、同时段，继承全部字段；换地点、换时段或回忆/梦境切换时只延续伤势。只注入下一场画面中可见的角色，与下一场正文冲突时以正文为准。</p>
          <div v-for="(c,index) in endState.characters" :key="`c${index}`" class="blocking-character-row"><input v-model="c.name" class="input" placeholder="姓名"><input v-model="c.posture" class="input" placeholder="姿态与位置"><input v-model="c.face" class="input" placeholder="面部"><input v-model="c.holding" class="input" placeholder="持有物（哪只手）"><input v-model="c.emotion" class="input" placeholder="可见情绪"><input v-model="c.injury" class="input" placeholder="伤势"><button type="button" class="btn btn-sm btn-danger" @click="endState.characters.splice(index,1)">删除</button></div>
          <div v-for="(p,index) in endState.props" :key="`p${index}`" class="blocking-character-row"><input v-model="p.name" class="input" placeholder="道具"><input v-model="p.state" class="input" placeholder="位置或持有者"><button type="button" class="btn btn-sm btn-danger" @click="endState.props.splice(index,1)">删除</button></div>
          <div class="modal-actions"><button type="button" class="btn btn-sm btn-secondary" @click="endState.characters.push({name:'',posture:'',face:'',holding:'',emotion:'',injury:''})">＋ 人物</button><button type="button" class="btn btn-sm btn-secondary" @click="endState.props.push({name:'',state:''})">＋ 道具</button><button class="btn btn-secondary" :disabled="endStateBusy || !endState.skillReady" :title="endState.skillReady ? '根据本场正文与各镜头结束状态提取，会覆盖当前记录' : '人物结尾状态归档 Skill 尚未启用，目前只能手动填写'" @click="extractEndState">{{ endStateBusy ? '处理中…' : 'AI提取' }}</button><button class="btn" :disabled="endStateBusy" @click="saveEndState">保存结尾状态</button></div>
          <div v-if="endStateError" class="notice error-notice">{{ endStateError }}</div></div>
      </div>
    </div>

    <div v-if="videoTaskDetail" class="modal-mask" role="dialog" aria-modal="true" aria-label="编辑视频提示词">
      <div class="modal card video-task-modal"><h2>编辑视频提示词</h2><StudioSceneGeneration v-if="videoTaskScene" :project-id="id()" :scene-id="videoTaskScene.id" :image-file="videoTaskScene.image_file || ''" :video-file="videoTaskRef3D" /><ScenePreparationStages v-if="videoTaskScene" :key="`${id()}:${videoTaskScene.id}`" :project-id="id()" :scene-id="videoTaskScene.id" /><button v-if="videoTaskScene" class="btn btn-sm btn-secondary frame-purpose-entry" @click="openFramePurpose(videoTaskScene)">分镜图用于视频：{{ framePurposeLabel(videoTaskScene) }}</button><div v-if="videoTaskDetail.continuity_frame" class="continuity-prompt-source"><img :src="videoTaskDetail.continuity_frame.image_url" /><div><b>已使用上一镜末尾帧</b><p>连续性模式：{{ continuityModeLabel(videoTaskDetail.continuity_mode) }}</p><p>{{ formatFrameTime(videoTaskDetail.continuity_frame.timestamp_ms) }}</p></div></div><div v-else-if="videoTaskDetail.continuity_mode && videoTaskDetail.continuity_mode !== 'independent'" class="warning">连续性已配置，但上一镜末尾帧尚未就绪。</div><div class="field-row"><div class="field"><label>视频模板</label><select v-model="videoTaskTemplate" class="input"><option v-for="model in videoCatalog" :key="model.template_code" :value="model.template_code">{{ model.name }} · 最多{{ model.max_references }}张参考图{{ model.supports_audio ? ' · 音频' : '' }}</option></select></div><div class="field"><label>尺寸 / 时长 / 帧率</label><p class="info-text">{{ videoTaskDetail.width }}×{{ videoTaskDetail.height }} / {{ videoTaskDetail.duration }}秒 / {{ videoTaskDetail.fps }} FPS</p></div></div><div class="field-row"><div class="field"><label>3D 结构参考视频（可选）</label><select v-model="videoTaskRef3D" class="input"><option value="">不用（按普通参考图生成）</option><option v-for="m in videoRef3DOptions" :key="m.id" :value="m.name">{{ m.name }} · {{ Math.max(1, Math.round((m.size || 0) / 1024)) }} KB</option></select><p class="field-hint">同一 AI 布景的「逐镜视频导出 → 人工确认存视频素材库」WebM，或旧「序列存库 → 合成视频」mp4 均可在这里选择。上方核对与场景图的同源版本；改景后请重新导出，不会自动替换。选中后本次提交改用 minimax_h3_ref2v_3d，把这段机位当 <code>&lt;Video 1&gt;</code> 结构参考；首尾帧/武戏专用模板没有这条通路，会被拒绝。选 SolarRenderer 模板时则不改模板：这段结构视频逐帧决定布局、动作与机位，外观只来自首帧（需 24fps 导出，最长约 6.6 秒）。</p></div></div><div v-if="selectedTemplateNeedsReviewedAudio" :class="reviewedSceneAudioReady ? 'info-text' : 'warning'"><template v-if="reviewedSceneAudioReady">将使用已接受且与当前 Dialogue 哈希一致的生产音频候选 #{{ videoTaskDetail.reviewed_audio.candidate?.id || videoTaskDetail.reviewed_audio.scene_candidate?.id }}。{{ videoTaskTemplate === 'minimax_h3_video_then_audio_mux' ? '此模式仅后期封装音频，不保证口型同步。' : '此模式让审核音频参与视频生成。' }}</template><template v-else>该模板当前不可用：{{ reviewedSceneAudioReason }}<div v-if="videoTaskDetail.reviewed_audio?.requires_scene_mix"><button class="btn btn-sm btn-secondary" :disabled="sceneAudioBusy" @click="createSceneAudioMix">{{ sceneAudioBusy ? '处理中…' : '生成Scene连续音轨候选' }}</button></div><div v-else class="field-hint">请先在声音工作台生成并接受当前Dialogue的配音候选。</div></template></div><div v-if="sceneAudioCandidates.length" class="compact-list"><div v-for="candidate in sceneAudioCandidates" :key="candidate.id" class="info-text"><audio controls preload="none" :src="api.inputUrl(id(), candidate.file)" /> <span>#{{ candidate.id }} · {{ candidate.duration.toFixed(2) }}秒 · {{ candidate.review_status }}<template v-if="candidate.stale"> · 已过期</template></span><label v-if="!candidate.stale && candidate.review_status !== 'accepted'" class="scene-audio-confirm"><input v-model="sceneAudioAuditConfirmed[candidate.id]" type="checkbox" />我已试听完整音轨，并核对所有Native Shot的文字范围、音频范围与声音归属</label><button v-if="!candidate.stale && candidate.review_status !== 'accepted'" class="btn btn-sm btn-secondary" :disabled="sceneAudioBusy || !sceneAudioAuditConfirmed[candidate.id]" @click="reviewSceneAudioMix(candidate, 'accepted')">接受</button><button v-if="!candidate.is_current" class="btn btn-sm btn-ghost" :disabled="sceneAudioBusy" @click="reviewSceneAudioMix(candidate, 'rejected')">拒绝</button><details v-if="candidate.source_snapshot" class="scene-audio-audit"><summary>审核 Native Shot 对白与音频时间</summary><p class="field-hint">时间映射：{{ sceneAudioTimingMethodLabel(candidate.source_snapshot.fragment_timing_method) }}；这是确定性自然语速/标点权重，不冒充ASR字级对齐。</p><div v-for="shot in candidate.source_snapshot.shots || []" :key="shot.id" class="scene-audio-shot-audit"><b>Shot {{ shot.order }} · {{ formatAuditSeconds(sceneAudioShotStart(candidate.source_snapshot.shots, shot.order)) }}–{{ formatAuditSeconds(sceneAudioShotStart(candidate.source_snapshot.shots, shot.order) + Number(shot.duration || 0)) }}</b><span class="badge badge-gray">{{ sceneAudioPresentationLabel(shot.presentation) }}</span><span v-if="shot.continues_from_previous" class="badge badge-orange">承接上一镜声音</span><span v-if="shot.continues_to_next" class="badge badge-orange">延续到下一镜</span><span v-if="!shot.fragments?.length">静音镜头</span><div v-for="fragment in shot.fragments || []" :key="`${fragment.dialogue_id}-${fragment.start_rune}-${fragment.end_rune}`"><code>Dialogue {{ fragment.dialogue_id }} [{{ fragment.start_rune }},{{ fragment.end_rune }})</code>「{{ fragment.text }}」 · 音频 {{ formatAuditSeconds(fragment.audio_start) }}–{{ formatAuditSeconds(fragment.audio_end) }}</div></div></details><div v-else-if="candidate.audit_error" class="warning">{{ candidate.audit_error }}</div></div></div><div v-if="videoTaskTemplate === 'minimax_h3_first_last' || videoTaskTemplate === 'minimax_h3_solarrenderer'" class="field-row"><div class="field"><label>首帧图片</label><select v-model="videoTaskFirstFrame" class="input"><option value="">请选择…</option><option v-if="videoTaskDetail.continuity_frame?.image_file" :value="videoTaskDetail.continuity_frame.image_file">连续性设置：上一镜确认尾帧</option><option v-if="videoTaskScene.image_file" :value="videoTaskScene.image_file">当前场景分镜图</option><option v-if="videoTaskFirstFrame && videoTaskFirstFrame!==videoTaskScene.image_file && videoTaskFirstFrame!==videoTaskDetail.continuity_frame?.image_file" :value="videoTaskFirstFrame">自定义图片：{{videoTaskFirstFrame}}</option></select><label class="btn btn-sm btn-ghost frame-upload">上传其他首帧<input hidden type="file" accept="image/png,image/jpeg,image/webp" @change="e=>uploadVideoFrame('first',e)"></label></div><div v-if="videoTaskTemplate === 'minimax_h3_first_last'" class="field"><label>尾帧图片</label><select v-model="videoTaskLastFrame" class="input"><option value="">请选择…</option><option v-if="videoTaskScene.image_file" :value="videoTaskScene.image_file">当前场景分镜图</option><option v-if="videoTaskDetail.continuity_frame?.image_file" :value="videoTaskDetail.continuity_frame.image_file">连续性设置：上一镜确认尾帧</option><option v-if="videoTaskLastFrame && videoTaskLastFrame!==videoTaskScene.image_file && videoTaskLastFrame!==videoTaskDetail.continuity_frame?.image_file" :value="videoTaskLastFrame">自定义图片：{{videoTaskLastFrame}}</option></select><label class="btn btn-sm btn-ghost frame-upload">上传其他尾帧<input hidden type="file" accept="image/png,image/jpeg,image/webp" @change="e=>uploadVideoFrame('last',e)"></label></div></div><div v-if="videoTaskDialoguePlacement.unplaced.length" class="warning dialogue-placement-warning"><b>当前保存稿尚未完整编排以下对白；点击“AI 重新生成”，系统会结合剧情自动安排</b><div v-for="item in videoTaskDialoguePlacement.unplaced" :key="item.dialogue_id" class="info-text"><b>{{ item.character || '未知说话人' }}</b>：「{{ item.text }}」<span v-if="item.reason"> · {{ item.reason }}</span></div><p class="field-hint">无需维护内部对白映射或手工填写时间。重新生成会先补齐并核对对白，再返回完整预览；已有手工稿不会自动覆盖。</p></div><details v-if="videoTaskDialoguePlacement.placed.length" class="dialogue-placement-placed"><summary>已定位对白（{{ videoTaskDialoguePlacement.placed.length }}）</summary><div class="compact-list"><div v-for="item in videoTaskDialoguePlacement.placed" :key="item.dialogue_id" class="info-text">{{ item.character || '未知说话人' }} → Shot {{ item.shot_number }}<template v-if="item.time_segment"> · {{ item.time_segment }}</template></div></div></details><template v-if="isBilingualVideoPrompt"><div class="field-label-actions"><label>中文主稿（默认编辑）</label><div><button v-if="videoTaskUntranslated" class="btn btn-sm btn-ghost" :disabled="regeneratingVideoPrompt" @click="retryGeneratedVideoTranslation">重试翻译中文预览</button><button class="btn btn-sm btn-secondary" :disabled="regeneratingVideoPrompt" @click="regenerateVideoPrompt">{{ regeneratingVideoPrompt ? 'AI 生成并转换中…' : 'AI 重新生成中文预览' }}</button></div></div><PromptReferenceBar :bindings="videoTaskDetail.reference_bindings || []" @insert="insertVideoMasterTag" /><PromptReferenceEditor ref="videoMasterZHInput" v-model="videoTaskMasterZH" :bindings="videoTaskDetail.reference_bindings || []" :rows="14" /><div v-for="item in videoMasterPromptIssues" :key="item.raw" class="field-hint prompt-ref-issue">{{ item.raw }}：{{ item.issue }}</div><div v-if="videoTaskProposedZH" class="field"><label>AI 中文候选（不会自动覆盖）</label><textarea v-model="videoTaskProposedZH" class="textarea" rows="10" /><button class="btn btn-sm btn-secondary" @click="applyProposedChinesePrompt">应用此中文候选</button></div><div class="modal-actions"><button class="btn btn-secondary" :disabled="savingVideoPrompt" @click="saveChineseMaster">仅保存中文主稿</button><button class="btn" :disabled="translatingVideoPrompt || savingVideoPrompt" @click="translateChineseToEnglish">{{ translatingVideoPrompt ? '翻译中…' : '保存中文并翻译英文预览' }}</button></div><details open><summary>高级：英文执行稿（译后可编辑）</summary><textarea v-model="videoTaskExecPreview" class="textarea" rows="20" /><p v-if="!videoTaskSourceHash" class="field-hint">源内容已有变化；当前英文草稿仍可直接审核、保存或生成。</p></details></template><template v-else><div class="field-label-actions"><label>最终提交给 H3 的完整提示词（可直接修改）</label><div><button class="btn btn-sm btn-ghost" :disabled="translatingVideoPrompt || !videoTaskPromptDraft.trim()" @click="convertLegacyPromptToChinese">{{ translatingVideoPrompt ? '转换中…' : '转换为中文对照' }}</button><button v-if="videoTaskUntranslated" class="btn btn-sm btn-ghost" :disabled="regeneratingVideoPrompt" @click="retryGeneratedVideoTranslation">重试翻译中文预览</button><button class="btn btn-sm btn-secondary" :disabled="regeneratingVideoPrompt" @click="regenerateVideoPrompt">{{ regeneratingVideoPrompt ? 'AI 生成中…' : 'AI 重新生成完整提示词' }}</button></div></div><textarea v-model="videoTaskPromptDraft" class="textarea" rows="20" /><div v-if="videoTaskProposedZH" class="field"><label>中文对照预览（显式应用后进入中文主稿模式）</label><textarea v-model="videoTaskProposedZH" class="textarea" rows="10" /><button class="btn btn-sm btn-secondary" @click="applyProposedChinesePrompt">应用为中文主稿</button></div></template><div v-if="videoTaskTemplate !== videoTaskDetail.template" class="warning">模板已切换，现有提示词协议不会直接复用。请点击“AI 重新生成完整提示词”生成新模板对应协议后再保存。</div><div v-if="videoTaskDetail.reference_limit_warning" class="warning">{{ videoTaskDetail.reference_limit_warning }}</div><div v-if="videoTaskDetail.prompt_stale" class="warning">分镜剧情、人物分类或参考图已变化。请重新生成或人工确认并保存当前完整提示词后再生成视频。</div><div v-if="!videoTaskDetail.has_saved_prompt" class="warning">当前没有已保存的视频提示词。编辑窗口不会自动生成；请手工填写，或明确点击“AI 重新生成完整提示词”。</div><div v-if="videoTaskDetail.prompt_issues?.length" class="warning">参考图已变化：{{ videoTaskDetail.prompt_issues.join('；') }}。系统不会自动覆盖，请手工调整或明确点击 AI 重新生成。</div><div class="field-hint">这里原样显示已保存的最终六段 Ref2VA 提示词；打开编辑窗口不会自动生成或重建。<b v-if="videoTaskTemplate === 'minimax_h3_first_last'">　⚠ 首尾帧模板已选择，请确认首帧和尾帧图片已正确指定。</b></div><details open><summary>当前将提交的完整提示词</summary><p v-if="videoTaskDetail.dialogue_generation_note" class="field-hint">{{ videoTaskDetail.dialogue_generation_note }}</p><pre class="task-prompt">{{ previewVideoFullPrompt }}</pre><div v-if="videoTaskDetail.generation_translation_warnings?.length" class="warning">{{videoTaskDetail.generation_translation_warnings.join('；')}}</div><details v-if="videoTaskDetail.generated_before_translation" open><summary>本次生成的翻译前完整稿（用于核对对白传递，不是旧稿）</summary><pre class="task-prompt">{{videoTaskDetail.generated_before_translation}}</pre></details></details><details v-if="videoTaskDetail.history_prompt"><summary>上次实际提交的提示词</summary><pre class="task-prompt">{{ videoTaskDetail.history_prompt }}</pre></details><details v-if="videoTaskDetail.params_json"><summary>上次实际参数与输入图片</summary><pre class="task-prompt">{{ formatTaskParams(videoTaskDetail.params_json) }}</pre></details><details v-if="generationSnapshots.length" class="generation-snapshots"><summary>生成快照（{{ generationSnapshots.length }}）· 与上一次对比</summary><p class="field-hint">每次提交时记录实际使用的模板、提示词和参考图哈希，只用于追溯，不影响生成。</p><div v-if="generationSnapshots.length > 1" class="info-text"><b>最近一次与上一次相比：</b><span v-if="!snapshotChanges.length">输入完全相同</span><div v-for="change in snapshotChanges" :key="change">{{ change }}</div></div><details v-for="snap in generationSnapshots" :key="snap.id"><summary>#{{ snap.id }} · {{ formatRevisionTime(snap.created_at) }} · {{ snap.template_code }} · 提示词 {{ (snap.prompt_sha256 || '').slice(0,12) }} · 参考 {{ parseSnapshotRefs(snap).length }} 张</summary><div v-for="ref in parseSnapshotRefs(snap)" :key="`${ref.role}-${ref.file}`" class="field-hint">{{ ref.role }} · {{ ref.file }} · {{ ref.sha256 ? ref.sha256.slice(0,12) : '未能读取' }}</div><pre class="task-prompt">{{ snap.full_prompt }}</pre></details></details><div class="modal-actions"><button class="btn btn-ghost" @click="closeVideoPrompt">取消</button><template v-if="isBilingualVideoPrompt"><button class="btn btn-secondary" @click="confirmEnglishAndGenerate(false)">确认保存英文执行稿</button><button class="btn" @click="confirmEnglishAndGenerate(true)">{{ savingVideoPrompt ? '处理中…' : '确认英文并生成视频' }}</button></template><template v-else><button class="btn btn-secondary" :disabled="savingVideoPrompt || (selectedTemplateNeedsReviewedAudio && !reviewedSceneAudioReady)" @click="saveVideoPrompt(false)">保存提示词</button><button class="btn" :disabled="savingVideoPrompt || (selectedTemplateNeedsReviewedAudio && !reviewedSceneAudioReady)" @click="saveVideoPrompt(true)">{{ savingVideoPrompt ? '处理中…' : '保存最新提示词并生成视频' }}</button></template></div></div>
    </div>

    <!-- 项目信息编辑弹窗 -->
    <div v-if="editingProject" class="modal-mask" @click.self="editingProject = false">
      <div class="modal card">
        <h2>编辑项目</h2>
        <div class="field">
          <label>项目名称</label>
          <input v-model="projectForm.title" class="input" />
        </div>
        <div class="field-row">
          <div class="field">
            <label>题材</label>
            <input v-model="projectForm.genre" class="input" placeholder="如：科幻+悬疑" />
          </div>
          <div class="field">
            <label>画风</label>
            <input v-model="projectForm.style" class="input" placeholder="如：国漫 / 赛博朋克 / 水墨" />
          </div>
        </div>
        <div class="field-row">
          <div class="field">
            <label>目标受众</label>
            <select v-model="projectForm.audience" class="input">
              <option value="">不限</option>
              <option>女频</option>
              <option>男频</option>
              <option>全龄</option>
            </select>
          </div>
          <div class="field">
            <label>故事基调</label>
            <select v-model="projectForm.tone" class="input">
              <option value="">不限</option>
              <option>爽</option>
              <option>甜</option>
              <option>虐</option>
              <option>燃</option>
              <option>搞笑</option>
              <option>悬疑</option>
            </select>
          </div>
        </div>
        <div class="field-row">
          <div class="field">
            <label>结局类型</label>
            <select v-model="projectForm.ending" class="input">
              <option value="">不限</option>
              <option value="HE">HE（大团圆）</option>
              <option value="BE">BE（悲剧）</option>
              <option value="OE">OE（开放式）</option>
            </select>
          </div>
          <div class="field">
            <label>目标集数</label>
            <input v-model.number="projectForm.episodes" class="input" type="number" min="1" max="100000" step="1" placeholder="例如 1800" />
            <div class="field-hint">全剧预计总集数。长篇小说可超过500集，并在改编规划页按5–20集滚动规划。</div>
          </div>
        </div>
        <div class="field">
          <label>画幅 <span class="optional">影响视频与画面比例</span></label>
          <select v-model="projectForm.aspect_ratio" class="input">
            <option value="16:9">横屏 16:9（YouTube / 横屏）</option>
            <option value="9:16">竖屏 9:16（短剧 / 抖音 / 快手）</option>
            <option value="1:1">方形 1:1</option>
          </select>
          <div class="field-hint">切换画幅后需重新生成画面与视频</div>
        </div>
        <div class="field">
          <label>3D 白模默认比例 <span class="optional">角色未单独设定时使用</span></label>
          <select v-model="projectForm.body_proportion" class="input">
            <option value="">写实（默认）</option>
            <option v-for="o in bodyProportionOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
          <div class="field-hint">只影响 3D 预演白模的头身比与腿长；最终画风仍由参考图决定，不会作废已有画面。</div>
        </div>
        <div class="field-row">
          <div class="field">
            <label>H3 全项目旁白音色</label>
            <select v-model="projectForm.narrator_voice_gender" class="input">
              <option value="">未指定（各分镜可能随机）</option>
              <option value="male">统一男声</option>
              <option value="female">统一女声</option>
              <option value="custom">自定义固定音色</option>
            </select>
          </div>
          <div class="field">
            <label>旁白声音描述 <span class="optional">可选；自定义时必填</span></label>
            <input v-model="projectForm.narrator_voice_description" class="input" placeholder="如：成熟沉稳、低沉清晰、纪录片式克制语气" />
          </div>
        </div>
        <div class="field-hint">该设定应用于整个项目所有 Scene 的 H3 原生旁白，避免不同分镜在男声和女声之间随机切换；不会修改 Dialogue 原文。</div>
        <div class="field">
          <label>故事创意</label>
          <textarea v-model="projectForm.synopsis" class="textarea" rows="3" />
          <div class="field-hint">修改创意后请先「生成创作方案」，再「重新生成剧本」更新分镜</div>
        </div>
        <div v-if="projectError" class="notice error-notice">{{ projectError }}</div>
        <div class="modal-actions">
          <button class="btn btn-ghost" @click="editingProject = false">取消</button>
          <button class="btn" :disabled="savingProject" @click="saveProject">
            {{ savingProject ? '保存中…' : '保存' }}
          </button>
        </div>
      </div>
    </div>

    <!-- 角色新建/编辑弹窗 -->
    <div v-if="editingCharacter" class="modal-mask" @click.self="editingCharacter = null">
      <div class="modal card modal-lg">
        <h2>{{ editingCharacter === 'new' ? '新建角色' : '编辑角色' }} <span v-if="editingCharacter !== 'new' && editingCharacter.name">「{{ editingCharacter.name }}」</span></h2>

        <!-- 角色编辑标签页（仅已保存的角色显示档案标签） -->
        <div v-if="editingCharacter !== 'new'" class="char-edit-tabs">
          <button class="char-edit-tab" :class="{ active: charProfileTab === 'basic' }" @click="charProfileTab = 'basic'">基础信息</button>
          <button class="char-edit-tab" :class="{ active: charProfileTab === 'profile' }" @click="charProfileTab = 'profile'">
            详细档案 <span v-if="editingCharacter.profile_status" :class="'badge ' + profileStatusClass(editingCharacter.profile_status)">{{ profileStatusText(editingCharacter.profile_status) }}</span>
          </button>
          <button class="char-edit-tab" :class="{ active: charProfileTab === 'prompt' }" @click="charProfileTab = 'prompt'">四视图提示词</button>
        </div>

        <!-- 基础信息标签页 -->
        <div v-if="charProfileTab === 'basic'">
          <div class="field">
            <label>角色名 <span class="req">必填</span></label>
            <input v-model="charForm.name" class="input" placeholder="如：林夏" />
          </div>
          <div class="field">
            <label>身份定位 <span class="optional">可选，不影响档案审核</span></label>
            <input v-model="charForm.role" class="input" placeholder="主角 / 女主 / 反派 / 配角…" />
          </div>
          <div class="field">
            <div class="field-label-actions"><label>外貌特征 <span class="optional">用于保证人物一致</span></label><button class="btn btn-sm btn-secondary" :disabled="polishing || !charForm.name.trim() || !charForm.trait.trim()" @click="polishDescription('character', charForm, 'trait')">{{ polishing ? '润色中…' : '润色' }}</button></div>
            <textarea v-model="charForm.trait" class="textarea" rows="3"
              placeholder="发型、五官、体型、年龄感、肤色…" />
            <div v-if="polishDraft && polishDraft.form === charForm" class="polish-compare"><div><strong>润色前</strong><p>{{ polishDraft.before }}</p></div><div><strong>润色后</strong><p>{{ polishDraft.after }}</p></div><div class="modal-actions"><button class="btn btn-sm btn-ghost" @click="polishDraft = null">放弃</button><button class="btn btn-sm" @click="acceptPolish">采用（保存后生效）</button></div></div>
          </div>
          <div class="field">
            <label>服装造型</label>
            <textarea v-model="charForm.style" class="textarea" rows="2"
              placeholder="标志性服装、配饰、主色调…" />
          </div>
          <div class="field"><label>角色四视图生成模板</label><select v-model="charForm.sheet_engine" class="input"><option value="moss" :disabled="!mossSheetTemplateReady">Moss（默认）{{mossSheetTemplateReady?'':'（工作流模板未安装）'}}</option><option value="krea2">Krea2</option><option value="qwen_image_2_1" :disabled="!qwenAssetTemplateReady">Qwen-Image-2.1{{qwenAssetTemplateReady?'':'（工作流模板未安装）'}}</option></select><div class="field-hint">直接文生四视图，无需标准像；切换不会作废已有四视图。“基于标准像生成四视图”仍走Krea2编辑流程。</div></div>
          <div class="field"><label>人物标准照生成模板 <span class="optional">可选</span></label><select v-model="charForm.portrait_engine" class="input"><option value="krea2">Krea2（默认）</option><option value="qwen_image_2_1" :disabled="!qwenAssetTemplateReady">Qwen-Image-2.1{{qwenAssetTemplateReady?'':'（工作流模板未安装）'}}</option></select><div class="field-hint">只影响可选的人物标准照。</div></div>
          <div class="field">
            <label>配音音色 <span class="optional">可选，预设音色 ID</span></label>
            <input v-model="charForm.voice" class="input" list="voice-presets" placeholder="如 Cherry / Ethan；留空使用平台设置的音色映射" />
            <datalist id="voice-presets">
              <option v-for="v in voicePresets" :key="v" :value="v" />
            </datalist>
            <div class="field-hint">角色级音色优先于平台设置的角色音色映射；上传参考语音复刻的音色优先级最高（在角色卡片上传）</div>
          </div>
          <div class="field" data-testid="character-body-profile">
            <div class="field-label-actions"><label>3D 白模体型 <span class="optional">只用于预演白模，不影响档案审核与已有参考图</span></label><button class="btn btn-sm btn-secondary" type="button" @click="suggestCharacterBody">从外貌描述推测</button></div>
            <div class="field-row">
              <input v-model="charBodyForm.body_height" class="input" type="number" min="0.5" max="2.6" step="0.01" placeholder="身高（米），如 1.75" />
              <select v-model="charBodyForm.body_build" class="input"><option value="">体型未设定</option><option v-for="o in bodyBuildOptions" :key="o.value" :value="o.value">{{ o.label }}</option></select>
              <select v-model="charBodyForm.body_age_group" class="input"><option value="">年龄段未设定</option><option v-for="o in bodyAgeGroupOptions" :key="o.value" :value="o.value">{{ o.label }}</option></select>
              <select v-model="charBodyForm.body_proportion" class="input"><option value="">比例跟随项目</option><option v-for="o in bodyProportionOptions" :key="o.value" :value="o.value">{{ o.label }}</option></select>
            </div>
            <div v-if="charBodyEvidence" class="field-hint">已按原文推测并填入，请核对后保存：{{ charBodyEvidence }}</div>
            <div class="field-hint">放进 3D 预演时按此缩放人物，多人同框的身高差、胖瘦才会准确。留空则用标准成年人（1.75m、匀称）。</div>
          </div>
        </div>

        <!-- 详细档案标签页（LumxAI 风格） -->
        <div v-if="charProfileTab === 'profile'">
          <div v-if="editingCharacter !== 'new'" class="field-hint">这里修改的是角色<strong>主档案</strong>（默认年龄的形象），采用并保存后会改变主形象描述。要追加其他年龄或新造型、且保留现有形象，请使用<router-link :to="`/projects/${id()}/characters/${editingCharacter.id}/looks?mode=stages&new=1`">追加年龄形象</router-link>或<router-link :to="`/projects/${id()}/characters/${editingCharacter.id}/looks?mode=outfits&design=1`">AI换装设计</router-link>。</div>
          <CharacterProfileDesign v-if="editingCharacter !== 'new'" ref="profileDesigner" :key="editingCharacter.id" :project-id="id()" :character-id="editingCharacter.id" :form="charProfileForm" :disabled="busy" @adopt="patch => Object.assign(charProfileForm, patch)" />
          <div class="profile-hint">
            <p>💡 AI 将从故事内容中提取角色的详细特征；所有字段均可人工修改。已审核档案修改保存后会自动回到草稿状态。</p>
            <div class="profile-actions">
              <button class="btn btn-secondary btn-sm" :disabled="generatingProfile || editingCharacter === 'new'" @click="generateCharacterProfile">
                {{ generatingProfile ? 'AI 生成中…' : '🤖 AI 生成完整档案草稿' }}
              </button>
              <button class="btn btn-sm" :disabled="busy || editingCharacter === 'new'" @click="saveCharacterProfile">{{ busy ? '保存中…' : '💾 保存详细档案' }}</button>
            </div>
          </div>

          <div class="field">
            <label>性别（权威角色事实）</label>
            <select v-model="charProfileForm.gender" class="select">
              <option value="">请选择</option>
              <option value="男性">男性</option>
              <option value="女性">女性</option>
              <option value="原文未明确">原文未明确</option>
            </select>
            <div class="field-hint">标准像、造型和视频身份均使用此字段；不得依据姓名、发型或服装猜测。</div>
          </div>
          <div class="field">
            <label>外貌描述</label>
            <textarea v-model="charProfileForm.appearance" class="textarea" rows="4"
              placeholder="发型（形状/长度/颜色/质感）、脸型、眉眼（形状/眼神特点）、鼻型、唇形、肤色、身材、特殊标记…" />
          </div>
          <div class="field">
            <label>性格特点</label>
            <textarea v-model="charProfileForm.personality" class="textarea" rows="3"
              placeholder="MBTI 性格类型、核心性格标签、行为模式、情绪表达习惯…" />
          </div>
          <div class="field">
            <label>背景故事</label>
            <textarea v-model="charProfileForm.background" class="textarea" rows="4"
              placeholder="出身背景、成长经历、关键事件、角色动机、个人目标与欲望…" />
          </div>
          <div class="field">
            <label>关系图谱</label>
            <textarea v-model="charProfileForm.relationships" class="textarea" rows="3"
              placeholder="与其他角色的关系描述（亲子/恋人/朋友/敌人等），关系动态变化…" />
          </div>
          <div class="field-row">
            <div class="field">
              <label>情绪表达</label>
              <textarea v-model="charProfileForm.emotions" class="textarea" rows="2"
                placeholder="喜怒哀乐的表现形式，面部表情和肢体语言特点…" />
            </div>
            <div class="field">
              <label>习惯动作</label>
              <textarea v-model="charProfileForm.habits" class="textarea" rows="2"
                placeholder="小动作、口头禅、紧张/放松时的标志性行为…" />
            </div>
          </div>
          <div class="field">
            <label>服装细节</label>
            <textarea v-model="charProfileForm.wardrobe_detail" class="textarea" rows="3"
              placeholder="材质、颜色、款式、重要配饰、随时间变化的造型演变…" />
          </div>
          <div class="field-row">
            <div class="field">
              <label>光影氛围</label>
              <input v-model="charProfileForm.lighting_mood" class="input"
                placeholder="柔和/硬朗/戏剧性、暖色调/冷色调…" />
            </div>
            <div class="field">
              <label>角色色调</label>
              <input v-model="charProfileForm.color_palette" class="input"
                placeholder="主色调、辅色调、点缀色…" />
            </div>
          </div>

          <!-- 审核工作流 -->
          <div class="profile-review" v-if="editingCharacter !== 'new'">
            <h4>审核工作流</h4>
            <div class="review-status">
              <span :class="'badge ' + profileStatusClass(editingCharacter.profile_status)">
                {{ profileStatusText(editingCharacter.profile_status) }}
              </span>
              <span v-if="editingCharacter.review_note" class="review-note">{{ editingCharacter.review_note }}</span>
            </div>
            <div class="review-actions">
              <button class="btn btn-sm btn-secondary" :disabled="busy || editingCharacter === 'new'" @click="saveCharacterProfile">
                {{ busy ? '保存中…' : '💾 保存档案' }}
              </button>
              <button class="btn btn-sm btn-primary" :disabled="busy" @click="approveCharacterProfile('审核通过')">
                ✓ 审核通过
              </button>
              <button class="btn btn-sm btn-danger" :disabled="busy" @click="showRejectDialog">
                ✗ 驳回修改
              </button>
              <button class="btn btn-sm btn-ghost" :disabled="busy" @click="resetCharacterProfile">
                重置为草稿
              </button>
            </div>
          </div>
        </div>

        <!-- 参考像提示词标签页 -->
        <div v-if="charProfileTab === 'prompt'">
          <div class="profile-hint">
            <p>💡 四视图是角色的主身份参考。AI 按设定集样例写法生成人物描述，可针对发型、服饰、腰饰、鞋履等逐项修改；保存不会触发重新审核，也不会作废已有四视图。留空时生成四视图会按档案自动拼接。</p>
            <div class="profile-actions">
              <button class="btn btn-secondary btn-sm" :disabled="generatingSheetPrompt || editingCharacter === 'new'" @click="generateSheetPrompt">
                {{ generatingSheetPrompt ? '生成中…' : '生成四视图提示词' }}
              </button>
              <button class="btn btn-sm" :disabled="busy || editingCharacter === 'new'" @click="saveSheetPrompt">{{ busy ? '保存中…' : '💾 保存四视图提示词' }}</button>
            </div>
          </div>

          <div class="field">
            <label>四视图提示词</label>
            <textarea v-model="charProfileForm.sheet_prompt" class="textarea" rows="10"
              placeholder="女性，20岁，发型、五官、妆容、服饰层次、腰饰、鞋履、面料与画风……由左到右排列：正面面部特写、正面全身站立、侧面全身站立、背面全身站立。" />
            <div class="field-hint">删掉“由左到右排列…”版式句时，生成四视图会自动补回鞋履锁定和四格版式。</div>
          </div>

          <div class="profile-hint">
            <p>标准照提示词（可选）：可由 AI 生成，也可直接人工修改。保存后以文本框中的当前提示词为准；已审核档案会自动回到草稿状态。</p>
            <div class="profile-actions">
              <button class="btn btn-secondary btn-sm" :disabled="generatingPrompt || editingCharacter === 'new'" @click="generateReferencePrompt">
                {{ generatingPrompt ? '生成中…' : '生成参考像提示词' }}
              </button>
              <button class="btn btn-sm" :disabled="busy || editingCharacter === 'new'" @click="saveCharacterProfile">{{ busy ? '保存中…' : '💾 保存参考像提示词' }}</button>
            </div>
          </div>

          <div class="field">
            <label>标准照提示词 <span class="optional">可选，仅用于单独生成标准照</span></label>
            <textarea v-model="charProfileForm.reference_prompt" class="textarea" rows="8"
              placeholder="系统将根据角色档案生成高质量的参考像提示词，也可手动编辑…" />
            <div class="field-hint">提示词应包含人物正面/3/4侧面照描述、精确外貌特征、服装造型、场景环境、光影氛围、构图方式、画风描述。</div>
          </div>

          <div v-if="charProfileForm.reference_prompt" class="prompt-preview">
            <h4>提示词预览</h4>
            <pre class="prompt-text">{{ charProfileForm.reference_prompt }}</pre>
          </div>
        </div>

        <div class="modal-actions">
          <button class="btn btn-ghost" @click="editingCharacter = null">关闭</button>
          <button class="btn" :disabled="busy || (charProfileTab === 'basic' && !charForm.name.trim())" @click="saveCurrentCharacterTab">
            {{ busy ? '保存中…' : (charProfileTab === 'basic' ? '保存基础信息' : charProfileTab === 'profile' ? '保存详细档案' : '保存参考像提示词') }}
          </button>
        </div>
      </div>
    </div>

    <!-- 驳回原因弹窗 -->
    <div v-if="showRejectModal" class="modal-mask" @click.self="showRejectModal = false">
      <div class="modal card">
        <h2>驳回角色档案</h2>
        <div class="field">
          <label>驳回原因 <span class="req">必填</span></label>
          <textarea v-model="rejectReason" class="textarea" rows="4"
            placeholder="请说明需要修改的内容…" />
        </div>
        <div class="modal-actions">
          <button class="btn btn-ghost" @click="showRejectModal = false">取消</button>
          <button class="btn btn-danger" :disabled="busy || !rejectReason.trim()" @click="confirmReject">
            {{ busy ? '提交中…' : '确认驳回' }}
          </button>
        </div>
      </div>
    </div>

    <!-- 道具/场景新建/编辑弹窗 -->
    <div v-if="editingAsset" class="modal-mask" @click.self="editingAsset = null">
      <div class="modal card">
        <h2>{{ editingAsset === 'new' ? `新建${assetKindLabel}` : `编辑${assetKindLabel}` }}</h2>
        <div class="field">
          <label>{{ assetKindLabel }}名 <span class="req">必填</span></label>
          <input v-model="assetForm.name" class="input" :placeholder="assetTab === 'prop' ? '如：青铜古镜' : '如：云隐宗大殿'" />
          <div class="field-hint">名称须与剧本分镜中引用的{{ assetKindLabel }}名完全一致，才能自动匹配参考图</div>
        </div>
        <div v-if="assetTab === 'location'" class="field">
          <label>场景生成类型</label>
          <select v-model="assetForm.visual_type" class="input"><option value="normal">普通场景</option><option value="megastructure">巨构场景（Krea2 专项增强）</option></select>
          <select v-if="assetForm.visual_type === 'megastructure'" v-model="assetForm.mega_type" class="input"><option value="architecture">建筑巨构</option><option value="creature">巨兽/生物</option><option value="geological">自然/地质</option><option value="mechanical">机械/载具</option><option value="surreal">超现实混合</option></select>
          <div class="field-hint">只影响该场景资产参考图：强化尺度参照、结构可读性、大气分层和重量感，不作用于剧情分镜。</div>
        </div>
        <div class="field">
          <label>交互设计 <span class="optional">AI 出稿 → 你指方向 → AI 改稿；稿子只在这里，保存才写入</span></label>
          <AssetDesignPanel :key="assetDesignKey" v-model:base-id="assetForm.derived_from_id" v-model:directions="assetForm.design_directions" :project-id="id()" :kind="assetTab" :asset-id="editingAsset === 'new' ? 0 : editingAsset.id" :name="assetForm.name" :description="assetForm.description" :base-options="assetBaseOptions" @adopt="adoptAssetDesign" />
        </div>
        <div v-if="assetForm.derived_from_id" class="field">
          <label>相对来源的变化 <span class="optional">每行一条；派生出图时作为 Qwen 编辑指令</span></label>
          <textarea v-model="assetForm.derive_changes" class="textarea" rows="3" placeholder="例如：巨石已碎成散落的碎块&#10;天色转为深夜" />
          <div class="field-hint">派生资产出图固定以来源的当前参考图为底，用 Qwen-Image-2.1 编辑（下面的模板选项对它不生效）；不会退回文生图。<span v-if="!qwenEditTemplateReady" class="warn">Qwen-Image-2.1 编辑模板未安装，暂时无法出图。</span></div>
        </div>
        <div class="field"><label>参考图生成模板</label><select v-model="assetForm.image_engine" class="input"><option value="moss" :disabled="!mossAssetTemplateReady">Moss（默认）{{ mossAssetTemplateReady ? '' : '（工作流模板未安装）' }}</option><option value="krea2">Krea2</option><option value="qwen_image_2_1" :disabled="!qwenAssetTemplateReady">Qwen-Image-2.1{{ qwenAssetTemplateReady ? '' : '（工作流模板未安装）' }}</option></select><div class="field-hint">默认使用 Moss，中文文字可读；需要清晰中文时推荐 Moss 或 Qwen-Image-2.1，Krea2 生成的中文基本不可读。模板未安装时不可选择。</div></div>
        <div class="field"><label>画面内可读文字 <span class="optional">可选，需逐字呈现</span></label><textarea v-model="assetForm.visible_text" class="textarea" rows="2" placeholder="例如：天阙宗；留空表示画面不需要文字"/><div v-if="assetForm.visible_text.trim() && assetForm.image_engine === 'krea2'" class="field-hint warn">检测到可读文字，Krea2 生成的中文基本不可读，建议改用 Moss 或 Qwen-Image-2.1。</div><div v-else-if="assetForm.visible_text.trim() && !mossAssetTemplateReady && !qwenAssetTemplateReady" class="field-hint warn">检测到可读文字，建议安装 Moss 或 Qwen-Image-2.1 文生图模板后生成。</div></div>
        <div class="field">
          <div class="field-label-actions"><label>简单说明 / AI 设计结果 <span class="optional">用于保证{{ assetKindLabel }}一致</span></label><button class="btn btn-sm btn-secondary" :disabled="redesigningAsset" @click="redesignAssetDescription">{{ redesigningAsset ? 'AI 设计中…' : 'AI 重新设计' }}</button></div>
          <textarea v-model="assetForm.description" class="textarea" rows="6"
            :placeholder="assetTab === 'prop' ? '简单写：青玉玉佩，金色云纹；AI 会补全形状、材质、比例和辨识细节。' : '简单写：云隐宗大殿，宏伟、晨雾；AI 会补全空间布局、建筑、陈设、材质和光线。'" />
          <button v-if="assetTab === 'location'" class="btn btn-sm btn-ghost" :disabled="polishing || !assetForm.name.trim()" @click="polishDescription('scene', assetForm, 'description')">{{ polishing ? '润色中…' : '润色（保留原有设定）' }}</button>
          <div v-if="polishDraft && polishDraft.form === assetForm" class="polish-compare"><div><strong>润色前</strong><p>{{ polishDraft.before }}</p></div><div><strong>润色后</strong><p>{{ polishDraft.after }}</p></div><div class="modal-actions"><button class="btn btn-sm btn-ghost" @click="polishDraft = null">放弃</button><button class="btn btn-sm" @click="acceptPolish">采用（保存后生效）</button></div></div>
        </div>
        <div v-if="assetError" class="notice error-notice">{{ assetError }}</div>
        <div class="modal-actions">
          <button class="btn btn-ghost" @click="editingAsset = null">取消</button>
          <button class="btn" :disabled="busy || !assetForm.name.trim()" @click="saveAsset">
            {{ busy ? '保存中…' : '保存' }}
          </button>
        </div>
      </div>
    </div>

    <div v-if="combatLoraTarget" class="modal-mask" @click.self="closeCombatLoras">
      <div class="modal card combat-lora-modal">
        <h2>{{ combatLoraTarget.kind === 'project' ? '武戏 LoRA 默认' : `场景 ${combatLoraTarget.scene.order} · 武戏 LoRA` }}</h2>
        <p class="field-hint">只影响下一次视频生成，已生成媒体保留。旧项目未配置时沿用工作流模板默认值。</p>
        <div v-if="combatLoraBusy && !combatLoraLoaded" class="field-hint">LoRA 配置加载中…</div>
        <template v-else>
          <div class="combat-lora-modes"><label><input v-model="combatLoraMode" type="radio" value="inherit"> {{ combatLoraTarget.kind === 'project' ? '工作流默认' : '继承项目默认' }}</label><label><input v-model="combatLoraMode" type="radio" value="custom"> 自定义</label></div>
          <div v-if="combatLoraMode === 'custom'" class="combat-lora-slots">
            <div v-for="(entry, index) in combatLoraEntries" :key="entry.key" class="combat-lora-slot">
              <input v-model="entry.on" type="checkbox" aria-label="启用 LoRA"><input v-model.trim="entry.lora" class="input" type="text" list="combat-lora-files" placeholder="相对路径/模型.safetensors" aria-label="LoRA 文件名"><input v-model.number="entry.strength" class="input" type="number" min="-100" max="100" step="0.1" aria-label="LoRA 权重">
              <button class="btn btn-ghost btn-sm" :disabled="index === 0" aria-label="上移" @click="moveCombatLora(index, -1)">↑</button><button class="btn btn-ghost btn-sm" :disabled="index === combatLoraEntries.length - 1" aria-label="下移" @click="moveCombatLora(index, 1)">↓</button><button class="btn btn-ghost btn-sm" aria-label="删除 LoRA" @click="removeCombatLora(index)">删除</button>
            </div>
            <datalist id="combat-lora-files"><option v-for="name in combatLoraFiles" :key="name" :value="name"></option></datalist>
            <button class="btn btn-secondary btn-sm" @click="addCombatLora">+ 添加新 LoRA</button>
            <p class="field-hint">rgthree 必须由 worker 安装，且所填模型文件必须已存在于 worker。</p>
          </div>
        </template>
        <div v-if="combatLoraError" class="notice error-notice">{{ combatLoraError }}</div>
        <div class="modal-actions"><button class="btn btn-ghost" :disabled="combatLoraBusy" @click="closeCombatLoras">取消</button><button class="btn" :disabled="combatLoraBusy || !combatLoraLoaded" @click="saveCombatLoras">{{ combatLoraBusy ? (combatLoraLoaded ? '保存中…' : '加载中…') : '保存' }}</button></div>
      </div>
    </div>

    <!-- 当前分镜视频逐帧审核：遮罩不关闭，避免长时间提取后误触丢失选择。 -->
    <div v-if="frameBrowserScene" class="modal-mask frame-browser-mask">
      <div class="modal card frame-browser-modal">
        <SceneFrameBrowser
          :project-id="Number(id())"
          :scene-id="frameBrowserScene.id"
          :scene-order="frameBrowserScene.order"
          @close="closeFrameBrowser"
          @saved="onSceneFrameSaved"
        />
      </div>
    </div>

    <!-- 视频分镜连续性弹窗 -->
    <div v-if="continuityScene" class="modal-mask" @click.self="closeContinuity">
      <div class="modal card continuity-modal">
        <FrameSelector
          :project-id="Number(id())"
          :scene-id="continuityScene.id"
          :scene-order="continuityScene.order"
          :source-scene-id="continuitySourceScene?.id || 0"
          :source-scene-order="continuitySourceScene?.order || 0"
          :source-video-ready="!!(continuitySourceScene?.video_input_file || continuitySourceScene?.video_file)"
          @close="closeContinuity"
          @frame-selected="onContinuityFrameSelected"
          @applied="onContinuityApplied"
        />
      </div>
    </div>

    <!-- Scene 补充参考图局部遮脸 -->
    <div v-if="faceCoverTarget && editingScene" class="modal-mask" @click.self="faceCoverTarget = null">
      <div class="modal card face-cover-modal">
        <FaceCoverEditor
          :project-id="Number(id())"
          :scene-id="editingScene.id"
          :reference-key="faceCoverTarget.key"
          :label="faceCoverTarget.label"
          :image-url="api.inputUrl(id(), faceCoverTarget.image)"
          @close="faceCoverTarget = null"
          @changed="onFaceCoverChanged"
        />
      </div>
    </div>

    <!-- 资产图片版本 -->
    <div v-if="variantTarget" class="modal-mask" @click.self="variantTarget = null">
      <div class="modal card">
        <h2>{{ variantTarget.label }}</h2>
        <p class="field-hint">{{ ['character_portrait', 'character_sheet'].includes(variantTarget.entityType) ? '生成、上传、重新生成档案或改名时替换下来的旧标准像/四视图全部保留，不自动清理；回忆、闪回段落可设为当前，或在 Scene 参考图里直接选用历史版本。' : '生成与上传产生的历史版本。收藏版本不会被自动清理。' }}</p>
        <div v-if="variantBusy" class="field-hint">版本加载中…</div>
        <div v-else-if="!assetVariantRows.length" class="empty-inline">暂无历史版本。</div>
        <div v-for="variant in assetVariantRows" :key="variant.id" class="revision-row">
          <img :src="api.inputUrl(id(), variant.file)" class="variant-thumb" :alt="variant.prompt || variant.file" title="点击查看大图" loading="lazy" @click="viewVariant(variant)" />
          <div class="variant-info"><strong>{{ variant.prompt || variant.file }}</strong><span class="field-hint">{{ variant.file }} · {{ variant.provenance || '未记录来源' }} · {{ formatRevisionTime(variant.created_at) }}</span></div>
          <div class="section-actions"><span v-if="variant.selected" class="tag">当前</span><button class="btn btn-sm btn-ghost" @click="toggleVariantFavorite(variant)">{{ variant.favorite ? '★ 已收藏' : '☆ 收藏' }}</button><button class="btn btn-sm btn-secondary" :disabled="variant.selected" @click="selectVariant(variant)">设为当前</button></div>
        </div>
        <div class="modal-actions"><button class="btn btn-ghost" @click="variantTarget = null">关闭</button></div>
      </div>
    </div>

    <GeneratedMediaHistoryDrawer :project-id="id()" :open="showGeneratedHistory" @close="showGeneratedHistory=false" @changed="load" />

    <!-- 360° 全景查看：写在图片查看弹窗之前，「查看原图」打开的大图盖在上方，关闭后回到全景 -->
    <div v-if="panoramaView" class="modal-mask viewer-mask" tabindex="-1" ref="panoramaMask" @click.self="closePanoramaView" @keydown.esc="closePanoramaView">
      <div class="viewer-panel panorama-panel" role="dialog" aria-modal="true" aria-label="360° 全景查看">
        <div class="viewer-head">
          <span>360° 全景 · {{ panoramaView.name }}</span>
          <button class="viewer-close" type="button" @click="closePanoramaView" aria-label="关闭全景查看" title="关闭 (Esc)">✕</button>
        </div>
        <div class="viewer-body panorama-body">
          <PanoramaViewer :src="panoramaView.src" />
        </div>
        <div class="viewer-foot">
          <span class="viewer-hint">方向与拆出视角的标签一致；点击遮罩或按 Esc 关闭</span>
          <div class="viewer-actions">
            <button class="btn btn-sm btn-ghost" type="button" @click="viewPanoramaOriginal">查看原图</button>
            <a :href="panoramaView.src + '?download=1'" class="btn btn-sm btn-download" @click.stop>下载原图</a>
            <button class="btn btn-sm btn-ghost btn-close" type="button" @click="closePanoramaView">关闭</button>
          </div>
        </div>
      </div>
    </div>

    <!-- 图片查看弹窗 -->
    <div v-if="viewer" class="modal-mask viewer-mask" tabindex="-1" ref="viewerMask" @click.self="closeViewer" @keydown.esc="closeViewer">
      <div class="viewer-panel" role="dialog" aria-modal="true" aria-label="图片预览">
        <div class="viewer-head">
          <span>图片预览</span>
          <button class="viewer-close" type="button" @click="closeViewer" aria-label="关闭图片预览" title="关闭 (Esc)">✕</button>
        </div>
        <div class="viewer-body">
          <img :src="viewer" alt="预览图片" class="viewer-img" />
        </div>
        <div class="viewer-foot">
          <span class="viewer-hint">点击遮罩或按 Esc 关闭</span>
          <div class="viewer-actions">
            <a :href="viewer + '?download=1'" class="btn btn-sm btn-download" @click.stop>下载原图</a>
            <button class="btn btn-sm btn-ghost btn-close" type="button" @click="closeViewer">关闭</button>
          </div>
        </div>
      </div>
    </div>
  </div>

  <div v-else-if="loadError" class="page empty">
    <div class="empty-icon">!</div>
    <div>{{ loadError }}</div>
    <button class="btn btn-sm" @click="load">重新加载</button>
  </div>
  <div v-else class="page empty">
    <div class="empty-icon">✦</div>
    <div>加载中…</div>
  </div>
</template>

<script setup>
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import ScenePreparationStages from '../components/ScenePreparationStages.vue'
import StudioSceneGeneration from '../components/StudioSceneGeneration.vue'
import CharacterFaceDesign from '../components/CharacterFaceDesign.vue'
import LocationReferenceDesign from '../components/LocationReferenceDesign.vue'
const ScenePrevisualization = defineAsyncComponent(() => import('../components/ScenePrevisualization.vue'))
const SceneBlockingPromptDraft = defineAsyncComponent(() => import('../components/SceneBlockingPromptDraft.vue'))
import { mergePrevisBlocking } from '../utils/scenePrevisualization.js'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { useAppStore } from '../stores/app'
import { useToastStore } from '../stores/toast'
import FrameSelector from '../components/FrameSelector.vue'
import SceneFrameBrowser from '../components/SceneFrameBrowser.vue'
import GeneratedMediaHistoryDrawer from '../components/GeneratedMediaHistoryDrawer.vue'
import ShotDirectorEditor from '../components/ShotDirectorEditor.vue'
import FaceCoverEditor from '../components/FaceCoverEditor.vue'
import SceneSubtitleCheck from '../components/SceneSubtitleCheck.vue'
import PromptReferenceBar from '../components/PromptReferenceBar.vue'
import PromptReferenceEditor from '../components/PromptReferenceEditor.vue'
import PanoramaViewer from '../components/PanoramaViewer.vue'
import AssetDesignPanel from '../components/AssetDesignPanel.vue'
import CharacterProfileDesign from '../components/CharacterProfileDesign.vue'
import { promptReferenceIssues } from '../utils/promptReferences.js'
import { groupOutfitsByStage } from '../utils/characterAgeStage.js'
import { bodyAgeGroupOptions, bodyBuildOptions, bodyProfileForm, bodyProfilePayload, bodyProfileSummary, bodyProportionOptions, emptyBodyProfile, suggestBodyProfileFromText } from '../utils/characterBody.js'
import { overlayDialogueExclusions, setDialogueItemExcluded, snapshotDialogueExclusions } from '../utils/dialogueAnalysis'
import { estimateDialogueListDuration } from '../utils/dialogueDuration.js'
import { MODEL_LIMIT_DEFAULTS, mergeModelLimits } from '../utils/modelLimits.js'
import { filterReferenceCandidates } from '../utils/referenceSearch.js'
import { requestErrorMessage, stepErrorMessage } from '../utils/requestError.js'
import { episodeShotSplitSkipReason, shotSplitBatchActive, shotSplitBatchOpen, shotSplitReport, shotSplitStatusLabel } from '../utils/episodeShotSplit.js'
import { compareGenerationSnapshots, parseSnapshotRefs } from '../utils/generationSnapshot.js'
import { materialList } from '../utils/materialList.js'

const route = useRoute()
const router = useRouter()
const store = useAppStore()
const toast = useToastStore()

const project = ref(null)
const assetCompletionBusy = ref(false)
const scenes = ref([])
const framePurposeScene = ref(null)
const framePurposeForm = reactive({ role: 'keyframe', time: '' })
const framePurposeSaving = ref(false)
const framePurposeError = ref('')
let framePurposeEpoch = 0
const framePurposeLabel = sc => ({ start: '起始帧', keyframe: '关键帧', end: '结束帧', none: '不使用' }[sc?.storyboard_video_role || 'keyframe'])
const framePurposeValid = computed(() => {
  if (framePurposeForm.role !== 'keyframe' || framePurposeForm.time === '') return true
  const n = Number(framePurposeForm.time)
  return Number.isFinite(n) && n >= 0 && n <= Number(framePurposeScene.value?.duration || 0)
})
function openFramePurpose(sc) {
  framePurposeEpoch++
  framePurposeScene.value = sc
  framePurposeForm.role = sc.storyboard_video_role || 'keyframe'
  framePurposeForm.time = sc.storyboard_video_time == null ? '' : String(sc.storyboard_video_time)
  framePurposeError.value = ''
}
function closeFramePurpose() { framePurposeEpoch++; framePurposeScene.value = null; framePurposeSaving.value = false; framePurposeError.value = '' }
async function saveFramePurpose() {
  if (!framePurposeScene.value || !framePurposeValid.value) return
  const sceneId = framePurposeScene.value.id, projectId = id(), epoch = ++framePurposeEpoch
  const payload = { storyboard_video_role: framePurposeForm.role, storyboard_video_time: framePurposeForm.role === 'keyframe' && framePurposeForm.time !== '' ? Number(framePurposeForm.time) : null, expected_updated_at: framePurposeScene.value.updated_at }
  framePurposeSaving.value = true; framePurposeError.value = ''
  try {
    const { data } = await api.updateSceneStoryboardVideoRole(projectId, sceneId, payload)
    if (epoch !== framePurposeEpoch || id() !== projectId || framePurposeScene.value?.id !== sceneId) return
    const local = scenes.value.find(sc => sc.id === sceneId)
    if (local) for (const key of ['storyboard_video_role', 'storyboard_video_time', 'updated_at', 'prompt_stale']) local[key] = data[key]
    framePurposeScene.value = null
    toast.success(data.prompt_stale ? '用途已保存；旧视频提示词已过期，请先预览或人工确认，不会自动生成。' : '分镜图视频用途已保存')
  } catch (e) {
    if (epoch !== framePurposeEpoch || id() !== projectId || framePurposeScene.value?.id !== sceneId) return
    framePurposeError.value = e.response?.data?.error || e.message || '保存失败'
    toast.error(framePurposeError.value)
  } finally { if (epoch === framePurposeEpoch) framePurposeSaving.value = false }
}
const merges = ref([])
const projectVideoMaterials = ref([])
const sceneVideoMaterialSelection = reactive({})
const characters = ref([])
const characterCounts = ref({})
const characterHistory = reactive({})
const openHistoryCharacterID = ref(null)
const historyLoading = ref(null)
const dialogues = ref([])
const screenTextCues = ref([])
const sceneVideoTimes = reactive({})
const sceneVideoEls = {}
function seekSceneVideo(sc, seconds) { const el = sceneVideoEls[sc.id]; if (el) { el.currentTime = Number(seconds) || 0; el.pause() } }
const curEpDubReady = computed(() => {
  const ids = currentScenes.value.map(s => s.id)
  const dubs = dialogues.value.filter(d => ids.includes(d.scene_id))
  return dubs.length > 0 && dubs.every(d => d.status === 'ready')
})
const editingCharacter = ref(null)
const charForm = reactive({ name: '', role: '', trait: '', style: '', voice: '', portrait_engine: 'krea2', sheet_engine: 'moss' })
// 3D 白模体型档案单独保存，避免影响角色形象的审核与参考图。
const charBodyForm = reactive(emptyBodyProfile())
const charBodyEvidence = ref('')

// 角色档案（LumxAI 风格）状态
const charProfileTab = ref('basic') // basic / profile / prompt
const charProfileForm = reactive({
  gender: '', appearance: '', personality: '', background: '', relationships: '',
  emotions: '', habits: '', wardrobe_detail: '', lighting_mood: '',
  color_palette: '', reference_prompt: '', sheet_prompt: ''
})
const profileDesigner = ref(null)
const generatingProfile = ref(false)
const generatingPrompt = ref(false)
const generatingSheetPrompt = ref(false)
const profileStatusClass = (status) => ({
  draft: 'badge-gray', approved: 'badge-green', rejected: 'badge-red'
}[status] || 'badge-gray')
const profileStatusText = (status) => ({
  draft: '草稿', approved: '已审核', rejected: '已驳回'
}[status] || status)
const showRejectModal = ref(false)
const rejectReason = ref('')
function showRejectDialog() {
  rejectReason.value = ''
  showRejectModal.value = true
}
async function confirmReject() {
  showRejectModal.value = false
  await rejectCharacterProfile(rejectReason.value)
}

// 道具/场景资产 + 角色语音
const assetTab = ref('char') // char / prop / location
const assets = ref([])
const assetCounts = ref({})
const editingAsset = ref(null)
const assetError = ref('')
const assetRenameTarget = ref(null)
const assetRenameName = ref('')
const assetRenameError = ref('')
const assetRenameBusy = ref(false)
const deletingAssets = ref(new Set())
const assetDeleteKey = (kind, id) => `${kind}:${id}`
const isAssetDeleting = (kind, id) => deletingAssets.value.has(assetDeleteKey(kind, id))
function setAssetDeleting(kind, id, deleting) {
  const next = new Set(deletingAssets.value)
  if (deleting) next.add(assetDeleteKey(kind, id))
  else next.delete(assetDeleteKey(kind, id))
  deletingAssets.value = next
}
let assetRenameEpoch = 0
const assetForm = reactive({ name: '', description: '', visual_type: 'normal', mega_type: 'architecture', image_engine: 'moss', visible_text: '', design_directions: '', derived_from_id: 0, derive_changes: '' })
// 每次打开弹窗重建设计面板，上一次的稿子不带过来。
const assetDesignKey = ref(0)
// Polish returns a draft only; adopting it fills the form, and the user's own save persists it.
const polishing = ref(false)
const polishDraft = ref(null)
async function polishDescription(target, form, field) {
  polishing.value = true
  try {
    const { data } = await api.polishDescription(id(), { target, name: form.name.trim(), description: form[field].trim() })
    polishDraft.value = { form, field, before: data.before, after: data.after }
  } catch (e) {
    toast.error(e.response?.data?.error || 'AI 润色失败')
  } finally {
    polishing.value = false
  }
}
function acceptPolish() {
  const draft = polishDraft.value
  if (draft) draft.form[draft.field] = draft.after
  polishDraft.value = null
}
// 有可读文字时避开 Krea2（中文基本不可读）：优先 Moss，未安装时退到 Qwen。
watch(() => assetForm.visible_text, value => {
  if (!String(value || '').trim() || (assetForm.image_engine !== 'krea2' && assetEngineReady(assetForm))) return
  if (mossAssetTemplateReady.value) assetForm.image_engine = 'moss'
  else if (qwenAssetTemplateReady.value) assetForm.image_engine = 'qwen_image_2_1'
})
const redesigningAsset = ref(false)
const voicePresets = ['Cherry', 'Ethan', 'Chelsie', 'Serena', 'Nofish', 'Dylan', 'Jada', 'Peter', 'Sunny', 'Luna']
const showScript = ref(false)
const showRevisions = ref(false)
const scriptRevisions = ref([])
const revisionBusy = ref(false)
const screenplayBusy = ref(false)
const storyDialogueSyncBusy = ref(false)
let storyDialogueSyncEpoch = 0
const policyBusy = ref(false)
const promptPolicies = ref([])
const reconciliationBusy = ref(false)
const characterAliasForm = reactive({ alias: '', target_id: 0 })
const variantBusy = ref(false)
const variantTarget = ref(null)
const assetVariantRows = ref([])
const showPlan = ref(false)
const viewer = ref(null)
const panoramaView = ref(null)
const panoramaMask = ref(null)
const continuityScene = ref(null)
const continuitySourceScene = ref(null)
const frameBrowserScene = ref(null)
const videoTaskDetail = ref(null)
const videoTaskScene = ref(null)
const videoTaskPromptDraft = ref('')
const videoTaskTemplate = ref('minimax_h3_ref2v')
const modelCatalog = ref([])
// System-wide limits from /model-capabilities; the fallback mirrors the backend values.
const modelLimits = ref({ ...MODEL_LIMIT_DEFAULTS })
const shotMaxSeconds = computed(() => modelLimits.value.shot_max_seconds)
const sceneMinSeconds = computed(() => modelLimits.value.scene_min_seconds)
const longShotSeconds = computed(() => modelLimits.value.long_shot_seconds)
const h3DurationMax = computed(() => Number(modelCatalog.value.find(m => m.template_code === 'minimax_h3_ref2v')?.duration?.max || shotMaxSeconds.value))
const hasTemplate = code => modelCatalog.value.some(m => m.template_code === code)
const qwenAssetTemplateReady = computed(() => hasTemplate('qwen_image_2_1_t2i'))
const qwenSceneTemplateReady = computed(() => hasTemplate('qwen_image_2_1_t2i') || hasTemplate('qwen_image_2_1_multi_edit'))
const portraitEngineReady = ch => (ch.portrait_engine || 'krea2') !== 'qwen_image_2_1' || qwenAssetTemplateReady.value
const mossSheetTemplateReady = computed(() => hasTemplate('moss_character_sheet'))
const sheetEngineReady = ch => {
  const engine = ch.sheet_engine || 'moss'
  return engine === 'moss' ? mossSheetTemplateReady.value : engine !== 'qwen_image_2_1' || qwenAssetTemplateReady.value
}
const sheetEngineLabel = engine => (engine || 'moss') === 'moss' ? 'Moss' : imageEngineLabel(engine)
const mossAssetTemplateReady = computed(() => hasTemplate('moss_image_t2i'))
const qwenEditTemplateReady = computed(() => hasTemplate('qwen_image_2_1_multi_edit'))
const assetEngineReady = a => {
  const engine = a.image_engine || 'moss'
  return engine === 'moss' ? mossAssetTemplateReady.value : engine !== 'qwen_image_2_1' || qwenAssetTemplateReady.value
}
const sceneEngineReady = sc => (sc.image_engine || 'minimax_h3') !== 'qwen_image_2_1' || qwenSceneTemplateReady.value
const imageEngineLabel = engine => engine === 'qwen_image_2_1' ? 'Qwen-Image-2.1' : engine === 'moss' ? 'Moss' : 'Krea2'
const videoCatalog = computed(() => {
  const rows = modelCatalog.value.filter(m => String(m.mode || '').includes('video'))
  return rows.length ? rows : [
    { template_code: 'minimax_h3_ref2v', name: '多图参考生视频', max_references: 9 },
    { template_code: 'minimax_h3_i2v', name: '图生视频', max_references: 1 },
    { template_code: 'minimax_h3_first_last', name: '首尾帧生视频', max_references: 2 }
  ]
})
const videoTaskFirstFrame = ref('')
const videoTaskLastFrame = ref('')
// 3D 结构参考视频：素材库里由 3D 编辑器合成的 mp4（序列合成视频）。
const videoTaskRef3D = ref('')
const videoRef3DOptions = ref([])
const savingVideoPrompt = ref(false)
const regeneratingVideoPrompt = ref(false)
const translatingVideoPrompt = ref(false)
const videoTaskMasterZH = ref('')
const videoMasterZHInput = ref(null)
const videoMasterPromptIssues = computed(() => promptReferenceIssues(videoTaskMasterZH.value, videoTaskDetail.value?.reference_bindings || []))
const videoTaskExecPreview = ref('')
const videoTaskSourceHash = ref('')
const videoTaskProposedZH = ref('')
// 英文稿已生成、中文预览尚未拿到：翻译失败时只需重试翻译，不必重新生成。
const videoTaskUntranslated = ref(false)
const emptyDialoguePlacement = () => ({ unplaced: [], placed: [] })
const normalizeDialoguePlacement = value => ({
  unplaced: Array.isArray(value?.unplaced) ? value.unplaced : [],
  placed: Array.isArray(value?.placed) ? value.placed : []
})
const videoTaskDialoguePlacement = ref(emptyDialoguePlacement())
const videoPromptBaseline = ref('')
const videoPromptState = () => JSON.stringify({
  prompt: videoTaskPromptDraft.value, master: videoTaskMasterZH.value, exec: videoTaskExecPreview.value,
  proposed: videoTaskProposedZH.value, template: videoTaskTemplate.value,
  first: videoTaskFirstFrame.value, last: videoTaskLastFrame.value,
  ref3d: videoTaskRef3D.value
})
const videoPromptDirty = computed(() => Boolean(videoTaskDetail.value) && videoPromptBaseline.value !== '' && videoPromptState() !== videoPromptBaseline.value)
let videoPromptRequestEpoch = 0
let videoPromptHydrating = false
const isBilingualVideoPrompt = computed(() => Boolean(videoTaskDetail.value?.master_prompt_zh))
const videoPromptDraftKey = sceneId => `h3-video-prompt-draft:${id()}:${sceneId}`
function readVideoPromptDraft(sceneId) {
  try { return JSON.parse(localStorage.getItem(videoPromptDraftKey(sceneId)) || 'null') }
  catch { return null }
}
function persistVideoPromptDraft() {
  const sceneId = videoTaskScene.value?.id
  if (!sceneId || videoPromptHydrating || !isBilingualVideoPrompt.value) return
  const execPrompt = videoTaskExecPreview.value
  if (!execPrompt) return localStorage.removeItem(videoPromptDraftKey(sceneId))
  localStorage.setItem(videoPromptDraftKey(sceneId), JSON.stringify({ execPrompt, sourceHash: videoTaskSourceHash.value || '' }))
}
function clearVideoPromptDraft(sceneId) {
  if (sceneId) localStorage.removeItem(videoPromptDraftKey(sceneId))
}
function invalidateVideoPromptPreview() {
  // Keep the user's English text visible; only its confirmation eligibility is stale.
  videoTaskSourceHash.value = ''
  persistVideoPromptDraft()
  videoPromptRequestEpoch++
  translatingVideoPrompt.value = false
  regeneratingVideoPrompt.value = false
  savingVideoPrompt.value = false
}
watch([videoTaskMasterZH, videoTaskTemplate, videoTaskFirstFrame, videoTaskLastFrame, videoTaskRef3D], () => {
  if (videoPromptHydrating) return
  if (videoTaskDetail.value && isBilingualVideoPrompt.value) invalidateVideoPromptPreview()
})
watch([videoTaskExecPreview, videoTaskSourceHash], persistVideoPromptDraft)
const sceneAudioCandidates = ref([])
const sceneAudioBusy = ref(false)
const sceneAudioAuditConfirmed = ref({})
const viewerMask = ref(null)
const showGeneratedHistory = ref(false)
const busy = ref(false)
const shotSplitDetail = ref(null)
let shotSplitTimer = null
const generatingScript = ref(false)
const generatingEpisodeN = ref(0)
const rollingPlanningTarget = ref(0)
const rollingPlanningHasBatches = ref(false)
const rollingPlanningLoaded = ref(false)
const rollingPlanningEpisodeTarget = computed(() => Math.max(Number(project.value?.episodes || 0), Number(rollingPlanningTarget.value || 0)))
const isRollingPlanningProject = computed(() => rollingPlanningHasBatches.value || rollingPlanningEpisodeTarget.value > 20)
const generatingPlan = ref(false)
const planElapsed = ref(0)
const planProgress = ref(0)
const planProgressLabel = computed(() => planElapsed.value < 5 ? '提交故事设定' : planElapsed.value < 30 ? 'AI规划分集与角色' : planElapsed.value < 90 ? '生成完整方案' : '校验并校正分集数量')
let planProgressTimer = null
const scriptRendering = ref(false)
const expandingScript = ref(false)
const scriptDraft = ref('')
const scriptDirty = ref(false)
const videoProgressMap = ref({})
const editingScene = ref(null)
const sceneShotDirector = ref(null)
const sceneWorkspaceStep = ref(['scene', 'director', 'media'].includes(String(route.query.step || '')) ? String(route.query.step) : 'scene')
const editingProject = ref(false)
const savingScene = ref(false)
const redesigningScenePrompt = ref(false)
// 分镜帧类型由用户在生成提示词前选择，与「分镜图用于视频」是同一个字段。
const sceneFrameChoice = reactive({ role: 'keyframe', time: '' })
const sceneFrameChoiceLabel = computed(() => ({ start: '首帧', keyframe: '关键帧', end: '尾帧', none: '分镜图' }[sceneFrameChoice.role] || '关键帧'))
const sceneFrameChoiceValid = computed(() => {
  if (sceneFrameChoice.role !== 'keyframe' || sceneFrameChoice.time === '' || sceneFrameChoice.time == null) return true
  const n = Number(sceneFrameChoice.time)
  return Number.isFinite(n) && n >= 0 && n <= Number(sceneForm.duration || 0)
})
const expandingSceneContent = ref(false)
const sceneExpandRequirements = ref('')
const sceneExpandPreview = ref(null)
const storyPreview = ref(null)
const storyPreviewBusy = ref(false)
const storyApplyBusy = ref(false)
const storyPreviewError = ref('')
let storyRequestEpoch = 0
const dialogueAnalysisScene = ref(null)
const dialogueAnalysis = reactive({ items: [], source: '', content_hash: '' })
const dialogueAnalysisBusy = ref(false)
const dialogueAnalysisWarning = ref('')
const blockingScene = ref(null)
const showScenePrevis = ref(false)
const previsPromptRequest = ref(null)
let previsPromptKey = 0
watch([showScenePrevis,blockingScene],()=>{previsPromptRequest.value=null},{flush:'sync'})
function preparePrevisPrompt({kind,suggestion}) {
  previsPromptRequest.value={key:++previsPromptKey,kind,blocking:mergePrevisBlocking(blockingPayload(),suggestion)}
}
function applyShotFramePromptResult(data) {
  const local=scenes.value.find(x=>x.id===blockingScene.value?.id)
  if(!local)return
  local.image_prompt=data.prompt;local.blocking_image_applied=false;local.prompt_stale=true
  if(editingScene.value?.id===local.id)editingScene.value.image_prompt=data.prompt
  previsPromptRequest.value=null
  Object.assign(blockingPromptPreview,{kind:'',prompt:'',blockingHash:''})
  toast.success('已采用Shot选帧分镜图提示词；未修改站位或启动生成')
}
function applyPrevisPromptResult(data) {
  const local=scenes.value.find(x=>x.id===blockingScene.value?.id)
  if(!local)return
  local.blocking_json=JSON.stringify(data.blocking)
  local.blocking_content_hash=data.blocking.source_content_hash
  local.blocking_image_applied=false;local.blocking_video_applied=false
  if(data.kind==='image'){local.image_prompt=data.prompt;local.blocking_image_applied=!!data.applied;local.prompt_stale=true}
  else{local.video_full_prompt=data.prompt;local.video_prompt=data.action_prompt;local.blocking_video_applied=!!data.applied;local.prompt_stale=false;if(data.source_hash){local.video_exec_source_hash=data.source_hash;local.video_exec_confirmed_hash=data.exec_hash;local.video_exec_confirmed_at=data.confirmed_at}}
  setBlockingDraft(data.blocking)
  Object.assign(blockingPromptPreview,{kind:'',prompt:'',blockingHash:''})
  previsPromptRequest.value=null
  toast.success('已同时保存站位与对应提示词，未启动生成任务')
}
function adoptScenePrevis(value) {
  if (!blockingScene.value || !window.confirm('将3D坐标与机位填入当前站位表单（同名人物的位置/朝向将更新，原文事实与视线保留）。仍需手工保存人物站位，继续？')) return
  for (const character of value.characters) {
    const current = blockingDraft.characters.find(c => c.name === character.name)
    if (current) { current.position = character.position; current.facing = character.facing }
    else blockingDraft.characters.push(character)
  }
  blockingDraft.camera = value.camera
  blockingDraft.suggestionsText = [...new Set([...blockingDraft.suggestionsText.split('\n').filter(Boolean), ...value.suggestions])].join('\n')
  toast.info('已填入可编辑站位表单；尚未保存，也未修改提示词')
}
const blockingDraft = reactive({ schema_version: 2, source_content_hash: '', factsText: '', suggestionsText: '', characters: [], relations: [], camera: '', start: '', end: '', summary: '' })
watch(blockingDraft,()=>{previsPromptRequest.value=null},{deep:true,flush:'sync'})
let blockingEpoch = 0
const blockingBusy = ref(false)
const blockingError = ref('')
const blockingPromptPreview = reactive({ kind: '', prompt: '', blockingHash: '' })
// Experimental top-view dispatch (off unless enabled in Settings).
const topviewEnabled = ref(false)
const topviewBusy = ref(false)
const topviewDraft = ref(null)
const topviewPreviousEnd = ref('')
const endState = reactive({ characters: [], props: [], stale: false, skillReady: false, extractedBy: '' })
const endStateBusy = ref(false)
const generationSnapshots = ref([])
const snapshotChanges = computed(() => compareGenerationSnapshots(generationSnapshots.value[0], generationSnapshots.value[1]))
const endStateError = ref('')
const savingProject = ref(false)
const combatLoraTarget = ref(null)
const combatLoraBusy = ref(false)
const combatLoraLoaded = ref(false)
const combatLoraError = ref('')
const combatLoraMode = ref('inherit')
const combatLoraEntries = ref([])
const combatLoraFiles = ref([])
let combatLoraEntryKey = 0
const sceneError = ref('')
const projectError = ref('')
const loadError = ref('')
const sceneForm = reactive({ title: '', content: '', duration: 5, scene_mode: '', image_prompt: '', image_engine: 'minimax_h3', video_prompt: '', visible_characters: '', voice_characters: '', mentioned_characters: '', visual_type: 'normal', mega_type: 'architecture' })
const sceneWorkspaceBaseline = ref('')
const sceneWorkspaceState = () => JSON.stringify({ form: { ...sceneForm }, references: canonicalSceneReferences(selectedSceneReferences.value), outfits: canonicalSceneOutfits(selectedSceneOutfits.value), expansion: sceneExpandPreview.value?.content || '' })
const sceneWorkspaceDirty = computed(() => Boolean(editingScene.value) && sceneWorkspaceBaseline.value !== '' && sceneWorkspaceState() !== sceneWorkspaceBaseline.value)
const roleField = { visible: 'visible_characters', voice: 'voice_characters', mentioned: 'mentioned_characters' }
const roleNames = value => String(value || '').split(/[,，、;；\n]/).map(v => v.trim()).filter(Boolean)
function sceneRoleHas(role, name) { return roleNames(sceneForm[roleField[role]]).includes(name) }
function setSceneRole(role, names) { sceneForm[roleField[role]] = [...new Set(names)].join(', ') }
function toggleSceneRole(role, name, checked) {
  const names = roleNames(sceneForm[roleField[role]])
  setSceneRole(role, checked ? [...names, name] : names.filter(item => item !== name))
  if (checked && role === 'mentioned') { setSceneRole('visible', roleNames(sceneForm.visible_characters).filter(item => item !== name)); setSceneRole('voice', roleNames(sceneForm.voice_characters).filter(item => item !== name)) }
  if (checked && role !== 'mentioned') setSceneRole('mentioned', roleNames(sceneForm.mentioned_characters).filter(item => item !== name))
}
const sceneReferenceCandidates = ref([])
const sceneReferenceSearch = ref('')
// 遮脸只用于补充参考图；人物、造型、新形象是正式身份参考，后端同样拒绝。
const faceCoverTarget = ref(null)
const faceCoverAllowed = (ref) => ref.source_type === 'asset' || ref.source_type === 'shared_material'
const filteredSceneReferenceCandidates = computed(() => filterReferenceCandidates(sceneReferenceCandidates.value, sceneReferenceSearch.value))
const selectedSceneReferences = ref([])
const invalidSceneReferences = ref([])
const sceneReferencesBaseline = ref(null)
// 分镜图提示词的 <Subject N>/<Picture N> 编号对照（按已保存的参考图）；只用于显示。
const sceneStoryboardBindings = ref([])
// 编号所依据的参考图选择；失效旧参考图不参与编号，所以不能拿含失效行的保存基线来比较。
const sceneBindingsSelection = ref(null)
const sceneImagePromptInput = ref(null)
const sceneReferencesUnsaved = computed(() => sceneBindingsSelection.value !== null && canonicalSceneReferences(selectedSceneReferences.value) !== sceneBindingsSelection.value)
const sceneImagePromptIssues = computed(() => promptReferenceIssues(sceneForm.image_prompt, sceneStoryboardBindings.value))
const sceneOutfitOptions = ref({})
const selectedSceneOutfits = ref({})
const sceneOutfitsBaseline = ref(null)
const projectForm = reactive({ title: '', genre: '', style: '', synopsis: '', audience: '', tone: '', ending: '', episodes: 10, aspect_ratio: '16:9', narrator_voice_gender: '', narrator_voice_description: '', body_proportion: '' })
let timer = null
let pollTimer = null
let loadRequestEpoch = 0
let projectLoadInFlight = false
let projectLoadQueued = false
let detailDisposed = false
let screenTextLoadedKey = ''
let screenTextRequestedKey = ''
let screenTextRetryAt = 0
const screenTextRequests = new Map()

const id = () => route.params.id

function parseCombatLoraConfig(raw) {
  if (!raw) return null
  try { const value = typeof raw === 'string' ? JSON.parse(raw) : raw; return value && typeof value === 'object' ? value : null } catch { return null }
}
function cloneCombatLoraEntries(config, files = []) {
  combatLoraEntries.value = (config?.loras || []).map(entry => ({ key: ++combatLoraEntryKey, on: !!entry.on, lora: String(entry.lora || ''), strength: Number(entry.strength) }))
  combatLoraFiles.value = Array.isArray(files) ? [...files] : []
}
function addCombatLora() { combatLoraEntries.value.push({ key: ++combatLoraEntryKey, on: true, lora: '', strength: 1 }) }
function removeCombatLora(index) { combatLoraEntries.value.splice(index, 1) }
function moveCombatLora(index, offset) {
  const next = index + offset
  if (next < 0 || next >= combatLoraEntries.value.length) return
  const [entry] = combatLoraEntries.value.splice(index, 1)
  combatLoraEntries.value.splice(next, 0, entry)
}
function sceneSupportsCombatLoras(sc) { return ['武戏', '文武混合'].includes(sc?.scene_mode) || sc?.video_template === 'minimax_h3_ref2v_combat' }
async function openCombatLoras(kind, scene = null) {
  if (combatLoraBusy.value) return
  const projectId = Number(id()), sceneId = Number(scene?.id || 0)
  const rawConfig = parseCombatLoraConfig(kind === 'project' ? project.value?.combat_loras_json : scene?.combat_loras_json)
  const target = { kind, scene, projectId, sceneId }
  combatLoraTarget.value = target
  combatLoraMode.value = rawConfig?.mode === 'custom' ? 'custom' : 'inherit'
  combatLoraError.value = ''
  combatLoraLoaded.value = false
  combatLoraBusy.value = true
  try {
    const response = kind === 'project' ? await api.getProjectCombatLoras(projectId) : await api.getSceneCombatLoras(projectId, sceneId)
    if (combatLoraTarget.value !== target || Number(id()) !== projectId) return
    cloneCombatLoraEntries(response.data.config, response.data.files)
    combatLoraLoaded.value = true
  } catch (error) {
    if (combatLoraTarget.value === target && Number(id()) === projectId) combatLoraError.value = error.response?.data?.error || error.message || 'LoRA 配置加载失败'
  } finally {
    if (combatLoraTarget.value === target) combatLoraBusy.value = false
  }
}
function closeCombatLoras() { if (!combatLoraBusy.value) combatLoraTarget.value = null }
async function saveCombatLoras() {
  const target = combatLoraTarget.value
  if (!target || combatLoraBusy.value || !combatLoraLoaded.value) return
  const projectId = target.projectId, sceneId = target.sceneId
  const loras = combatLoraEntries.value.map(entry => ({ on: !!entry.on, lora: entry.lora.trim(), strength: Number(entry.strength) }))
  const payload = combatLoraMode.value === 'custom' ? { mode: 'custom', loras } : (target.kind === 'project' ? {} : { mode: 'inherit', loras: [] })
  if (payload.loras?.some(entry => !entry.lora || !Number.isFinite(entry.strength) || entry.strength < -100 || entry.strength > 100)) { combatLoraError.value = '请填写 LoRA 相对文件名，权重必须在 -100 到 100 之间'; return }
  combatLoraBusy.value = true
  try {
    const response = target.kind === 'project' ? await api.updateProjectCombatLoras(projectId, payload) : await api.updateSceneCombatLoras(projectId, sceneId, payload)
    const stored = target.kind === 'project' && combatLoraMode.value === 'inherit' ? '' : JSON.stringify(payload)
    ++loadRequestEpoch
    if (target.kind === 'project' && Number(id()) === projectId && project.value) project.value.combat_loras_json = stored
    if (target.kind === 'scene' && Number(id()) === projectId) { const row = scenes.value.find(item => Number(item.id) === sceneId); if (row) row.combat_loras_json = stored }
    if (combatLoraTarget.value === target) combatLoraTarget.value = null
    return response.data
  } catch (error) { combatLoraError.value = error.response?.data?.error || error.message || '保存失败' }
  finally { combatLoraBusy.value = false }
}

const pendingScenes = computed(() => scenes.value.filter(s => s.status === 'pending').length)
const imageReadyScenes = computed(() => scenes.value.filter(s => s.status === 'image_ready').length)
const imageCount = computed(() => scenes.value.filter(s => s.image_file).length)
const videoReadyCount = computed(() => scenes.value.filter(s => s.status === 'video_ready').length)
const allPortraitsReady = computed(() => characters.value.length > 0 && characters.value.every(c => c.portrait))
const approvedCharsWithoutPortrait = computed(() => characters.value.filter(c => !c.portrait && c.profile_status === 'approved' && c.reference_prompt).length)
const propAssets = computed(() => assets.value.filter(a => a.kind === 'prop'))
const locationAssets = computed(() => assets.value.filter(a => a.kind === 'location'))
const currentAssets = computed(() => (assetTab.value === 'location' ? locationAssets.value : propAssets.value))
// 可选的派生来源：同类资产，排除正在编辑的自己；成环由后端校验。
const assetBaseOptions = computed(() => currentAssets.value.filter(a => editingAsset.value === 'new' || a.id !== editingAsset.value?.id))
const assetBase = a => currentAssets.value.find(x => x.id === a.derived_from_id) || null
const assetBaseName = a => assetBase(a)?.name || '已删除的资产'
const assetBaseHasImage = a => !!assetBase(a)?.image
const derivedImageBlocker = a => {
  if (!assetBase(a)) return '派生来源已删除，请在「编辑」里重新选择来源或取消派生'
  if (!assetBaseHasImage(a)) return `请先给「${assetBaseName(a)}」生成或上传参考图`
  if (!qwenEditTemplateReady.value) return 'Qwen-Image-2.1 编辑工作流模板未安装'
  return ''
}
const assetKindLabel = computed(() => (assetTab.value === 'location' ? '场景' : '道具'))
const assetsWithoutImage = computed(() => currentAssets.value.filter(a => !a.image && !a.image_task_id).length)
const allAssetImagesReady = computed(() => assets.value.length === 0 || assets.value.every(a => a.image))
const allRefsReady = computed(() => allPortraitsReady.value && allAssetImagesReady.value)
const readyText = computed(() => `${videoReadyCount.value}/${scenes.value.length} 视频就绪`)
const pipelineActive = computed(() => ['plan', 'plan_running', 'script', 'script_running', 'script_manual', 'images', 'videos', 'merge'].includes(project.value?.pipeline_stage))
const projectStatusText = computed(() => ({
  draft: '草稿', plan_done: '方案就绪', script_done: '剧本就绪', producing: '制作中', ready: '全部就绪', finished: '成片完成', failed: '异常'
}[project.value.status] || project.value.status))
const projectBadgeClass = computed(() => ({
  draft: 'badge-gray', plan_done: 'badge-purple', script_done: 'badge-blue', producing: 'badge-orange', ready: 'badge-green', finished: 'badge-green', failed: 'badge-red'
}[project.value.status] || 'badge-gray'))
const plan = computed(() => {
  if (!project.value?.plan) return null
  try { return JSON.parse(project.value.plan) } catch (_) { return null }
})

const epEdits = ref([])
const epSaving = ref(false)
const epDirtyCount = computed(() => epEdits.value.filter(isEpDirty).length)
function trackEpisodes() {
  const p = plan.value
  if (!p || !p.episodes || p.episodes.length === 0) return
  epEdits.value = p.episodes.map(e => ({
    n: e.n, title: e.title || '', brief: e.brief || '', tag: e.tag || '',
    origTitle: e.title || '', origBrief: e.brief || '',
    // 目标时长/镜头数（兼容旧项目缺失字段）
    target_duration: e.target_duration || 180,
    target_scenes: e.target_scenes || 25,
    origTargetDuration: e.target_duration || 180,
    origTargetScenes: e.target_scenes || 25
  }))
  if (!activeEpN.value || !p.episodes.some(e => e.n === activeEpN.value)) {
    activeEpN.value = p.episodes[0].n
    syncEpisodeQuery(activeEpN.value)
  }
}
function isEpDirty(e) {
  return e.origTitle !== e.title || e.origBrief !== e.brief || e.origTargetDuration !== e.target_duration || e.origTargetScenes !== e.target_scenes
}
async function saveEpisodes() {
  if (epEdits.value.length === 0) return
  const eps = epEdits.value.map(e => ({
    n: e.n, title: e.title.trim(), brief: e.brief.trim(),
    target_duration: e.target_duration, target_scenes: e.target_scenes
  }))
  epSaving.value = true
  try {
    const { data } = await api.updatePlanEpisodes(id(), eps)
    project.value = data.project
    trackEpisodes()
    toast.show('分集提示词已保存，重新生成剧本后生效')
  } catch (e) {
    toast.show(e.response?.data?.error || '保存失败')
  } finally {
    epSaving.value = false
  }
}

// ---------- 按集工作区 ----------
const queryEpisode = Number.parseInt(String(route.query.episode || ''), 10)
const activeEpN = ref(Number.isInteger(queryEpisode) && queryEpisode > 0 ? queryEpisode : 1)
const episodeJump = ref(activeEpN.value)
const episodeUpperBound = computed(() => Math.max(1, rollingPlanningEpisodeTarget.value, ...epEdits.value.map(item => Number(item.n || 0)), ...scenes.value.map(scene => Number(scene.episode_n || 1))))
const persistedEpisodeScripts = computed(() => {
  try { return project.value?.scripts ? JSON.parse(project.value.scripts) : {} } catch { return {} }
})
function episodeHasScript(episodeN) {
  const text = persistedEpisodeScripts.value[String(Number(episodeN))] ?? persistedEpisodeScripts.value[Number(episodeN)]
  if (String(text || '').trim()) return true
  return Number(episodeN) === 1 && Boolean(String(project.value?.script || '').trim())
}
const nextEpisodeScriptN = computed(() => {
  for (let episodeN = 1; episodeN <= episodeUpperBound.value; episodeN++) {
    if (!episodeHasScript(episodeN)) return episodeN
  }
  return 0
})
const episodeProductionTarget = ref(activeEpN.value)
watch([nextEpisodeScriptN, episodeUpperBound], ([missing, upper]) => {
  if (missing) episodeProductionTarget.value = missing
  else if (episodeProductionTarget.value < 1 || episodeProductionTarget.value > upper) episodeProductionTarget.value = activeEpN.value
}, { immediate: true })
const episodeQuickOptions = computed(() => {
  const upper = episodeUpperBound.value
  const titles = new Map(epEdits.value.map(item => [Number(item.n), String(item.title || '')]))
  const numbers = new Set([activeEpN.value])
  if (upper <= 500) for (let n = 1; n <= upper; n++) numbers.add(n)
  else {
    epEdits.value.forEach(item => numbers.add(Number(item.n)))
    scenes.value.forEach(scene => numbers.add(Number(scene.episode_n || 1)))
    for (let n = Math.max(1, activeEpN.value - 2); n <= Math.min(upper, activeEpN.value + 2); n++) numbers.add(n)
  }
  return [...numbers].filter(n => Number.isInteger(n) && n > 0 && n <= upper).sort((a,b) => a-b).map(n => ({n, title:titles.get(n)||''}))
})
const episodeNeighbourOptions = computed(() => {
  const options = []
  for (let n = Math.max(1, activeEpN.value - 2); n <= Math.min(episodeUpperBound.value, activeEpN.value + 2); n++) options.push({n})
  return options
})
function jumpToEpisode() {
  const target = Math.max(1, Math.min(episodeUpperBound.value, Math.trunc(Number(episodeJump.value) || 1)))
  selectEp(target)
}
async function selectEp(n) {
  const episodeN = Number(n)
  if (!Number.isInteger(episodeN) || episodeN <= 0) return
  if (episodeN !== activeEpN.value && scriptDirty.value && !confirm(`第${activeEpN.value}集剧本有未保存修改，切换后将丢弃？`)) return
  activeEpN.value = episodeN
  episodeJump.value = episodeN
  syncEpisodeQuery(episodeN)
  scriptDirty.value = false
  showRevisions.value = false
  scriptRevisions.value = []
  scenePage.value = 1
  scenePageJump.value = 1
  router.replace({ query: { ...route.query, episode: String(episodeN), scene_page: '1' } })
  await load()
  await nextTick()
  // 即使该集尚无分镜，也滚动到剧本工作区，让“进入”操作有明确反馈。
  const target = document.querySelector('.scene-grid') || document.querySelector('#episode-workspace')
  target?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
function syncEpisodeQuery(n) {
  if (String(route.query.episode || '') === String(n)) return
  router.replace({ query: { ...route.query, episode: String(n) } })
}
const currentScenes = computed(() => scenes.value
  .filter(s => (s.episode_n || 1) === activeEpN.value)
  .sort((a, b) => a.order - b.order))
const selectedMergeSceneIDs = ref([])
const sceneMergePreview = ref(null)
const sceneMergeConfirmed = ref(false)
const mergeBusy = ref(false)
const mergeError = ref('')
let sceneMergeEpoch = 0
// A scene needs only a usable duration; shots and generated media are deliberately not prerequisites.
const availableScenes = computed(() => currentScenes.value.filter(sc => Number(sc.duration || 0) >= 5 && !isWorking(sc)))
const selectedMergeScenes = computed(() => currentScenes.value.filter(sc => selectedMergeSceneIDs.value.includes(sc.id)))
const mergeSelectionConsecutive = computed(() => selectedMergeScenes.value.length >= 2 && selectedMergeScenes.value.every((sc, index, rows) => index === 0 || sc.order === rows[index - 1].order + 1))
// Storyboard sheets are review-only: anchors are drafted, edited and confirmed here, and the
// resulting image is never used as an H3 reference.
const sheetScene = ref(null)
const sheetAnchors = ref('')
const sheetSourceHash = ref('')
const sheetLatest = ref(null)
const sheetBusy = ref(false)
const sheetError = ref('')
const sheetGenerating = computed(() => !!sheetLatest.value?.task_id)
let sheetPollTimer = null
function stopStoryboardSheetPoll() {
  if (sheetPollTimer) clearInterval(sheetPollTimer)
  sheetPollTimer = null
}
async function loadStoryboardSheets(sc) {
  const { data } = await api.listStoryboardSheets(id(), sc.id)
  if (sheetScene.value !== sc) return
  sheetSourceHash.value = data.source_hash || ''
  sheetLatest.value = data.items?.[0] || null
  if (!sheetGenerating.value) stopStoryboardSheetPoll()
}
function pollStoryboardSheets(sc) {
  stopStoryboardSheetPoll()
  sheetPollTimer = setInterval(() => { loadStoryboardSheets(sc).catch(() => {}) }, 5000)
}
async function openStoryboardSheet(sc) {
  sheetScene.value = sc
  sheetAnchors.value = ''
  sheetLatest.value = null
  sheetError.value = ''
  try {
    await loadStoryboardSheets(sc)
    if (sheetScene.value !== sc) return
    sheetAnchors.value = sheetLatest.value?.anchors || ''
    if (sheetGenerating.value) pollStoryboardSheets(sc)
  } catch (e) {
    sheetError.value = requestErrorMessage(e, '读取故事版总图失败')
  }
}
function closeStoryboardSheet() {
  if (sheetBusy.value) return
  stopStoryboardSheetPoll()
  sheetScene.value = null
}
async function draftStoryboardAnchors() {
  const sc = sheetScene.value
  if (!sc || sheetBusy.value) return
  sheetBusy.value = true
  sheetError.value = ''
  try {
    const { data } = await api.storyboardSheetAnchors(id(), sc.id)
    if (sheetScene.value !== sc) return
    sheetAnchors.value = data.anchors
    sheetSourceHash.value = data.source_hash
  } catch (e) {
    sheetError.value = requestErrorMessage(e, '故事版锚点生成失败')
  } finally {
    sheetBusy.value = false
  }
}
async function submitStoryboardSheet() {
  const sc = sheetScene.value
  if (!sc || sheetBusy.value) return
  sheetBusy.value = true
  sheetError.value = ''
  try {
    const { data } = await api.generateStoryboardSheet(id(), sc.id, { anchors: sheetAnchors.value.trim(), source_hash: sheetSourceHash.value })
    if (sheetScene.value !== sc) return
    sheetLatest.value = data.sheet
    pollStoryboardSheets(sc)
    toast.success(data.message || '故事版总图任务已提交')
  } catch (e) {
    sheetError.value = requestErrorMessage(e, '故事版总图提交失败')
  } finally {
    sheetBusy.value = false
  }
}
// Orbit takes re-shoot a storyboard image from other camera angles. The user picks the frame;
// nothing replaces the storyboard until a frame is explicitly adopted as a candidate.
const orbitScene = ref(null)
const orbitLatest = ref(null)
const orbitPick = ref(0)
const orbitBusy = ref(false)
const orbitError = ref('')
const orbitGenerating = computed(() => !!orbitLatest.value?.task_id && !orbitLatest.value?.frames_json && !orbitLatest.value?.error)
const orbitFrameList = computed(() => {
  try { return JSON.parse(orbitLatest.value?.frames_json || '[]') } catch { return [] }
})
let orbitPollTimer = null
function stopSceneOrbitPoll() {
  if (orbitPollTimer) clearInterval(orbitPollTimer)
  orbitPollTimer = null
}
async function loadSceneOrbits(sc) {
  const { data } = await api.listSceneOrbits(id(), sc.id)
  if (orbitScene.value !== sc) return
  const latest = data.items?.[0] || null
  if (latest?.id !== orbitLatest.value?.id || latest?.frames_json !== orbitLatest.value?.frames_json) orbitPick.value = Math.max(0, latest?.adopted_frame ?? 0)
  orbitLatest.value = latest
  if (!orbitGenerating.value) stopSceneOrbitPoll()
}
function pollSceneOrbits(sc) {
  stopSceneOrbitPoll()
  orbitPollTimer = setInterval(() => { loadSceneOrbits(sc).catch(() => {}) }, 5000)
}
async function openSceneOrbit(sc) {
  orbitScene.value = sc
  orbitLatest.value = null
  orbitPick.value = 0
  orbitError.value = ''
  try {
    await loadSceneOrbits(sc)
    if (orbitScene.value === sc && orbitGenerating.value) pollSceneOrbits(sc)
  } catch (e) {
    orbitError.value = requestErrorMessage(e, '读取环绕结果失败')
  }
}
function closeSceneOrbit() {
  if (orbitBusy.value) return
  stopSceneOrbitPoll()
  orbitScene.value = null
}
async function submitSceneOrbit() {
  const sc = orbitScene.value
  if (!sc || orbitBusy.value) return
  orbitBusy.value = true
  orbitError.value = ''
  try {
    const { data } = await api.startSceneOrbit(id(), sc.id)
    if (orbitScene.value !== sc) return
    orbitLatest.value = data.take
    orbitPick.value = 0
    pollSceneOrbits(sc)
    toast.success(data.message || '环绕多角度任务已提交')
  } catch (e) {
    orbitError.value = requestErrorMessage(e, '环绕多角度提交失败')
  } finally {
    orbitBusy.value = false
  }
}
async function adoptSceneOrbitFrame() {
  const sc = orbitScene.value
  const take = orbitLatest.value
  if (!sc || !take || orbitBusy.value) return
  orbitBusy.value = true
  orbitError.value = ''
  try {
    const { data } = await api.adoptSceneOrbitFrame(id(), sc.id, take.id, orbitPick.value)
    if (orbitScene.value !== sc) return
    orbitLatest.value = { ...take, adopted_frame: orbitPick.value }
    toast.success(data.message || '已采用为分镜图候选')
    await load()
  } catch (e) {
    orbitError.value = requestErrorMessage(e, '采用失败')
  } finally {
    orbitBusy.value = false
  }
}
// Supplement drafts are reviewed and editable here; the server re-validates dialogue against the
// brief and the insertion point before inserting, and never starts image or video generation.
const supplementScene = ref(null)
const supplementBrief = ref('')
const supplementDraft = ref(null)
const supplementBusy = ref(false)
const supplementError = ref('')
function openSceneSupplement(sc) {
  supplementScene.value = sc
  supplementBrief.value = ''
  supplementDraft.value = null
  supplementError.value = ''
}
function closeSceneSupplement() {
  if (supplementBusy.value) return
  supplementScene.value = null
  supplementDraft.value = null
}
async function draftSceneSupplement() {
  const sc = supplementScene.value
  if (!sc || supplementBusy.value) return
  supplementBusy.value = true
  supplementError.value = ''
  try {
    const { data } = await api.sceneSupplementDraft(id(), sc.id, supplementBrief.value.trim())
    if (supplementScene.value === sc) supplementDraft.value = data
  } catch (e) {
    supplementError.value = e.response?.data?.error || '补镜草稿生成失败'
  } finally {
    supplementBusy.value = false
  }
}
async function applySceneSupplementDraft() {
  const sc = supplementScene.value
  const draft = supplementDraft.value
  if (!sc || !draft || supplementBusy.value) return
  supplementBusy.value = true
  supplementError.value = ''
  try {
    await api.applySceneSupplement(id(), sc.id, { brief: supplementBrief.value.trim(), source_hash: draft.source_hash, draft: draft.draft })
    supplementBusy.value = false
    closeSceneSupplement()
    await load()
    toast.success('补镜已插入；未自动生成图片或视频')
  } catch (e) {
    supplementError.value = e.response?.data?.error || '补镜插入失败'
  } finally {
    supplementBusy.value = false
  }
}
function toggleMergeScene(sc) {
  const ids = selectedMergeSceneIDs.value
  selectedMergeSceneIDs.value = ids.includes(sc.id) ? ids.filter(value => value !== sc.id) : [...ids, sc.id]
}
function closeSceneMergePreview() {
  sceneMergePreview.value = null
  sceneMergeConfirmed.value = false
}
async function previewSelectedSceneMerge() {
  if (!mergeSelectionConsecutive.value || mergeBusy.value) return
  const projectID = id()
  const episodeN = activeEpN.value
  const sceneIDs = selectedMergeScenes.value.map(sc => sc.id)
  const requestEpoch = ++sceneMergeEpoch
  mergeBusy.value = true
  mergeError.value = ''
  try {
    const { data } = await api.previewSceneMerge(projectID, sceneIDs)
    if (requestEpoch !== sceneMergeEpoch || projectID !== id() || episodeN !== activeEpN.value) return
    sceneMergePreview.value = data
    sceneMergeConfirmed.value = false
  } catch (error) {
    if (requestEpoch === sceneMergeEpoch) mergeError.value = error.response?.data?.error || '合镜预览失败，请重试'
  } finally {
    if (requestEpoch === sceneMergeEpoch) mergeBusy.value = false
  }
}
async function applySelectedSceneMerge() {
  if (!sceneMergePreview.value || !sceneMergeConfirmed.value || mergeBusy.value) return
  const projectID = id()
  const episodeN = activeEpN.value
  const sceneIDs = [...sceneMergePreview.value.scene_ids]
  const sourceHash = sceneMergePreview.value.source_hash
  const requestEpoch = ++sceneMergeEpoch
  mergeBusy.value = true
  mergeError.value = ''
  try {
    const { data: mergedScene } = await api.applySceneMerge(projectID, sceneIDs, sourceHash)
    if (requestEpoch !== sceneMergeEpoch || projectID !== id() || episodeN !== activeEpN.value) return
    await load()
    if (requestEpoch !== sceneMergeEpoch || projectID !== id() || episodeN !== activeEpN.value) return
    selectedMergeSceneIDs.value = []
    closeSceneMergePreview()
    toast.success('分镜已合并；新分镜未自动生成图片或视频')
  } catch (error) {
    if (requestEpoch === sceneMergeEpoch) mergeError.value = error.response?.data?.error || '合镜失败，请刷新后重试'
  } finally {
    if (requestEpoch === sceneMergeEpoch) mergeBusy.value = false
  }
}
watch(activeEpN, () => {
  sceneMergeEpoch++
  selectedMergeSceneIDs.value = []
  sceneMergePreview.value = null
  sceneMergeConfirmed.value = false
  mergeBusy.value = false
  mergeError.value = ''
})
// 场景分页
const scenePageSize = 6
const initialScenePage = Math.max(1, Math.trunc(Number(route.query.scene_page) || 1))
const scenePage = ref(initialScenePage)
const scenePageJump = ref(initialScenePage)
const scenePageCount = computed(() => Math.max(1, Math.ceil(currentScenes.value.length / scenePageSize)))
const scenePageItems = computed(() => {
  const total = scenePageCount.value
  const current = scenePage.value
  const pages = new Set([1, total])
  for (let page = Math.max(1, current - 2); page <= Math.min(total, current + 2); page++) pages.add(page)
  const ordered = [...pages].sort((a, b) => a - b)
  const items = []
  ordered.forEach((page, index) => {
    if (index > 0 && page - ordered[index - 1] > 1) items.push({ key:`ellipsis-${ordered[index - 1]}-${page}`, ellipsis:true })
    items.push({ key:`page-${page}`, page })
  })
  return items
})
const pagedScenes = computed(() => {
  const start = (scenePage.value - 1) * scenePageSize
  return currentScenes.value.slice(start, start + scenePageSize)
})
function goToScenePage(page) {
  const parsed = Number(page)
  if (!Number.isFinite(parsed)) return
  scenePage.value = Math.max(1, Math.min(scenePageCount.value, Math.trunc(parsed)))
  scenePageJump.value = scenePage.value
  if (String(route.query.scene_page || '') !== String(scenePage.value)) router.replace({ query: { ...route.query, scene_page: String(scenePage.value) } })
}
function jumpToScenePage() { goToScenePage(scenePageJump.value) }
watch(scenePageCount, count => { if (scenePage.value > count) goToScenePage(count) })
// 三列布局每页显示两整行，避免最后一行留下空位。
const mergePageSize = 6
const mergePage = ref(1)
const episodeMerges = computed(() => merges.value.filter(row => Number(row.episode_n || 1) === activeEpN.value))
const mergePageCount = computed(() => Math.max(1, Math.ceil(episodeMerges.value.length / mergePageSize)))
const visibleMerges = computed(() => {
  const start = (mergePage.value - 1) * mergePageSize
  return episodeMerges.value.slice(start, start + mergePageSize)
})
const mergePageItems = computed(() => Array.from({length: mergePageCount.value}, (_, index) => index + 1))
function goToMergePage(page) { mergePage.value = Math.min(mergePageCount.value, Math.max(1, Number(page) || 1)) }
watch([activeEpN, mergePageCount], () => { if (mergePage.value !== 1) mergePage.value = 1 })
const currentEpTitle = computed(() => {
  const e = epEdits.value.find(x => x.n === activeEpN.value)
  return e ? (e.title || `第${e.n}集`) : `第${activeEpN.value}集`
})
const curPendingScenes = computed(() => currentScenes.value.filter(s => s.status === 'pending').length)
const curImageReadyScenes = computed(() => currentScenes.value.filter(s => s.status === 'image_ready').length)
const curVideoReadyCount = computed(() => currentScenes.value.filter(s => s.status === 'video_ready').length)
const curReadyText = computed(() => `${curVideoReadyCount.value}/${currentScenes.value.length} 视频就绪`)
const curReadyScenes = computed(() => currentScenes.value.filter(s => s.status === 'video_ready'))
function isWorking(sc) {
  return sc.status === 'video_creating' || sc.status === 'video_pending' || sc.status === 'video_running' || sc.status === 'image_pending'
}
function isVideoWorking(sc) {
  return sc.status === 'video_creating' || sc.status === 'video_pending' || sc.status === 'video_running'
}
function sceneStatusText(sc) {
  return {
    pending: '待画面', image_pending: '画面生成中', image_ready: '画面就绪', video_pending: '视频排队',
    video_creating: '创建视频任务', video_running: '视频生成中', video_ready: '视频就绪', failed: '失败'
  }[sc.status] || sc.status
}
function sceneBadgeClass(sc) {
  return {
    pending: 'badge-gray', image_pending: 'badge-blue', image_ready: 'badge-blue', video_pending: 'badge-orange',
    video_creating: 'badge-orange', video_running: 'badge-orange', video_ready: 'badge-green', failed: 'badge-red'
  }[sc.status] || 'badge-gray'
}
function sceneWorkflowStages(sc) {
  const expanded = Boolean(String(sc.content || '').trim())
  const directed = Number(sc.shot_count || 0) > 0
  const referenced = Boolean(String(sc.reference_images_json || '').trim())
  const imaged = Boolean(sc.image_file)
  const prompted = Boolean(sc.video_full_prompt || sc.video_prompt)
  const videoReady = sc.status === 'video_ready'
  const rows = [
    ['scene', '场景正文', expanded], ['director', '导演Shots', directed], ['refs', '参考图', referenced],
    ['image', '分镜图', imaged], ['prompt', '视频提示词', prompted], ['video', '视频', videoReady]
  ]
  const firstPending = rows.findIndex(row => !row[2])
  return rows.map((row, index) => ({ key: row[0], label: row[1], done: row[2], current: index === firstPending }))
}
function mergeStatusText(m) {
  return { pending: '等待中', running: '合并中', success: '成片完成', failed: '失败' }[m.status] || m.status
}
function mergeBadgeClass(m) {
  return { pending: 'badge-gray', running: 'badge-orange', success: 'badge-green', failed: 'badge-red' }[m.status] || 'badge-gray'
}
function orderColor(n) {
  return ['', 'icon-blue', 'icon-purple', 'icon-teal', 'icon-orange', 'icon-green', 'icon-pink', 'icon-indigo', 'icon-brown'][n % 8 + 1]
}
function fmtSec(s) {
  // 格式化为 mm:ss 或 ss（秒）
  const sec = Math.round(Number(s) || 0)
  if (sec < 60) return sec + 's'
  return Math.floor(sec / 60) + ':' + String(sec % 60).padStart(2, '0')
}
function videoProgress(sc) {
  const p = videoProgressMap.value[sc.video_task_id]
  return p !== undefined ? `视频生成中 ${Math.min(99, Math.floor(p))}%` : '视频生成中…'
}
function imageUrl(sc) {
  return api.inputUrl(project.value.id, sc.image_file)
}
function openFrameBrowser(sc) { frameBrowserScene.value = sc }
function closeFrameBrowser() { frameBrowserScene.value = null }
function onSceneFrameSaved(frame, setAsSceneImage = false) {
  if (!frame?.file) return
  if (setAsSceneImage) {
    const scene = scenes.value.find(item => item.id === frameBrowserScene.value?.id)
    if (scene) {
      scene.image_file = frame.file
      scene.status = scene.video_file || scene.video_input_file ? 'video_ready' : 'image_ready'
      scene.prompt_stale = true
    }
    toast.success(`已保存 PNG 并设为当前分镜图：${frame.file}`)
    return
  }
  toast.success(`已保存 PNG 视频帧：${frame.file}`)
}
function openContinuity(sc) {
  continuityScene.value = sc
  continuitySourceScene.value = scenes.value
    .filter(candidate => candidate.episode_n === sc.episode_n && candidate.generation === sc.generation && candidate.order < sc.order)
    .sort((a, b) => b.order - a.order)[0] || null
}
function closeContinuity() {
  continuityScene.value = null
  continuitySourceScene.value = null
}
function onContinuityFrameSelected(frame) {
  toast.success(frame.source === 'manual_upload' ? '高清衔接帧已替换' : `已选择第 ${frame.frame_index + 1} 张衔接帧`)
}
async function onContinuityApplied(_continuity, openPrompt = false) {
  const sceneId = continuityScene.value?.id
  closeContinuity()
  await load()
  toast.success('连续性生成方式已保存')
  if (openPrompt && sceneId) {
    const scene = scenes.value.find(item => item.id === sceneId)
    if (scene) await viewVideoPrompt(scene)
  }
}

function closeVideoPrompt(force = false) {
  if (!force && videoPromptDirty.value && !window.confirm('视频提示词有未保存修改，确认关闭？本地英文草稿会保留，但其他未保存设置将丢失。')) return false
  videoPromptRequestEpoch++
  videoPromptBaseline.value = ''
  videoTaskDetail.value = null
  videoTaskScene.value = null
  videoTaskUntranslated.value = false
  videoTaskDialoguePlacement.value = emptyDialoguePlacement()
}
async function viewVideoPrompt(sc) {
  // Opening the editor is a read-only operation. Cancel any superseded generate/
  // translate/save UI state before fetching the saved prompt; an older request's
  // epoch-guarded finally block may intentionally no longer own these flags.
  const epoch = ++videoPromptRequestEpoch
  videoTaskDialoguePlacement.value = emptyDialoguePlacement()
  regeneratingVideoPrompt.value = false
  translatingVideoPrompt.value = false
  savingVideoPrompt.value = false
  videoTaskUntranslated.value = false
  videoPromptHydrating = false
  try {
    const { data: preview } = await api.sceneVideoPrompt(id(), sc.id)
    if (epoch !== videoPromptRequestEpoch) return
    let history = null
    if (sc.video_task_id) {
      try { history = (await api.task(sc.video_task_id)).data } catch { /* 历史任务不可用不影响生成前编辑 */ }
    }
    if (epoch !== videoPromptRequestEpoch) return
    videoTaskScene.value = sc
    generationSnapshots.value = []
    api.sceneGenerationSnapshots(id(), sc.id, 'video').then(({ data }) => { if (epoch === videoPromptRequestEpoch) generationSnapshots.value = data?.items || [] }).catch(() => {})
    const localDraft = readVideoPromptDraft(sc.id)
    videoTaskDetail.value = { ...preview, history_prompt: history?.prompt || '', params_json: history?.params_json || '', ...(localDraft?.execPrompt ? { exec_status: 'unconfirmed' } : {}) }
    videoTaskDialoguePlacement.value = normalizeDialoguePlacement(preview.dialogue_placement)
    videoPromptHydrating = true
    videoTaskPromptDraft.value = preview.exec_prompt || preview.prompt || ''
    videoTaskMasterZH.value = preview.master_prompt_zh || ''
    videoTaskExecPreview.value = localDraft?.execPrompt || preview.exec_prompt || ''
    videoTaskSourceHash.value = localDraft?.execPrompt ? (localDraft.sourceHash || '') : (preview.exec_status === 'confirmed' ? (preview.source_hash || '') : '')
    videoTaskProposedZH.value = ''
    videoTaskTemplate.value = preview.template || sc.video_template || 'minimax_h3_ref2v'
    videoTaskFirstFrame.value = preview.first_frame_img || sc.video_first_frame_img || sc.image_file || ''
    videoTaskLastFrame.value = preview.last_frame_img || sc.video_last_frame_img || ''
    videoTaskRef3D.value = preview.ref3d_video || sc.video_3d_ref_video || ''
    // 3D 结构参考视频只能从素材库的视频分栏里挑（3D 编辑器「合成视频」产出）。
    // 裸数组与 {items: []} 两种响应都认：只认 data.items 时下拉框会永远为空。
    const referenceProjectID = Number(id())
    videoRef3DOptions.value = []
    // 不分页获取后按归属过滤：project_id 查询仅返回本项目，不包含共享素材。
    api.materials({ type: 'video' })
      .then(({ data }) => {
        if (epoch !== videoPromptRequestEpoch || Number(id()) !== referenceProjectID) return
        videoRef3DOptions.value = materialList(data).filter(material => material.project_id == null || Number(material.project_id) === referenceProjectID)
      })
      .catch(() => { if (epoch === videoPromptRequestEpoch && Number(id()) === referenceProjectID) videoRef3DOptions.value = [] })
    await nextTick()
    videoPromptHydrating = false
    videoPromptBaseline.value = videoPromptState()
    try { sceneAudioCandidates.value = (await api.sceneAudioCandidates(id(), sc.id)).data?.candidates || [] } catch { sceneAudioCandidates.value = [] }
    sceneAudioAuditConfirmed.value = {}
  } catch (e) { toast.error(e.response?.data?.error || '读取视频提示词失败') }
}
async function regenerateVideoPrompt() {
  if (!videoTaskScene.value) return
  const sceneId = videoTaskScene.value.id
  const epoch = ++videoPromptRequestEpoch
  regeneratingVideoPrompt.value = true
  try {
    let data
    try { ({ data } = await api.regenerateSceneVideoPrompt(id(), sceneId, { template: videoTaskTemplate.value })) }
    catch (e) { if (epoch === videoPromptRequestEpoch) toast.error(stepErrorMessage(e, 'AI 生成英文稿失败')); return }
    if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
    const generated = data.full_prompt || data.prompt || ''
    videoTaskDetail.value = { ...videoTaskDetail.value, generated_before_translation: generated, generated_dialogue_counts: { dialogue: data.dialogue_count, prompt: data.prompt_dialogue_count }, generation_translation_warnings: [], dialogue_generation_note: `本次读取有效对白 ${data.dialogue_count ?? '未知'} 条；翻译前生成稿 ${data.prompt_dialogue_count ?? '未知'} 个对白块` }
    videoTaskDialoguePlacement.value = normalizeDialoguePlacement(data.dialogue_placement)
    videoTaskUntranslated.value = true
    await translateGeneratedVideoPrompt(sceneId, epoch)
  } finally { if (epoch === videoPromptRequestEpoch) regeneratingVideoPrompt.value = false }
}
async function retryGeneratedVideoTranslation() {
  if (!videoTaskScene.value || !videoTaskDetail.value?.generated_before_translation) return
  const epoch = ++videoPromptRequestEpoch
  regeneratingVideoPrompt.value = true
  try { await translateGeneratedVideoPrompt(videoTaskScene.value.id, epoch) }
  finally { if (epoch === videoPromptRequestEpoch) regeneratingVideoPrompt.value = false }
}
// 英文稿保存在 generated_before_translation 中；翻译失败不丢弃它。
async function translateGeneratedVideoPrompt(sceneId, epoch) {
  const generated = videoTaskDetail.value.generated_before_translation
  const counts = videoTaskDetail.value.generated_dialogue_counts || {}
  let translated
  try { translated = await api.translateSceneVideoPrompt(id(), sceneId, { prompt: generated, language: 'zh', direction: 'to_zh', template: videoTaskTemplate.value, first_frame_img: videoTaskFirstFrame.value, last_frame_img: videoTaskLastFrame.value }) }
  catch (e) { if (epoch === videoPromptRequestEpoch) toast.error(`${stepErrorMessage(e, '英文稿已生成，翻译中文预览失败')}。可点「重试翻译中文预览」，无需重新生成`); return }
  if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
  videoTaskUntranslated.value = false
  videoTaskProposedZH.value = translated.data.preview || translated.data.prompt || ''
  const previewDialogueCount = (videoTaskProposedZH.value.match(/<d>[\s\S]*?<\/d>/g) || []).length
  videoTaskDetail.value = { ...videoTaskDetail.value, dialogue_generation_note: `本次读取有效对白 ${counts.dialogue ?? '未知'} 条；生成稿 ${counts.prompt ?? '未知'} 个对白块；中文预览 ${previewDialogueCount} 个对白块` }
  videoTaskDetail.value.generation_translation_warnings = translated.data.warnings || []
  if (translated.data.warnings?.length) toast.error(`翻译预览已保留，请复核：${translated.data.warnings.join('；')}`)
  toast.success('AI 结果已转为中文预览；应用后才会写入中文主稿，旧英文保持不变')
}
async function uploadVideoFrame(kind,event) {
  const file=event.target.files?.[0];event.target.value='';if(!file||!videoTaskScene.value)return
  try { const {data}=await api.uploadSceneVideoFrame(id(),videoTaskScene.value.id,kind,file);if(kind==='first')videoTaskFirstFrame.value=data.file;else videoTaskLastFrame.value=data.file;toast.success(kind==='first'?'已选择新的首帧图片':'已选择新的尾帧图片') }
  catch(e){toast.error(e.response?.data?.error||'上传帧图片失败')}
}
async function createSceneAudioMix() {
  if (!videoTaskScene.value) return
  sceneAudioBusy.value = true
  try {
    await api.createSceneAudioCandidate(id(), videoTaskScene.value.id)
    const { data } = await api.sceneAudioCandidates(id(), videoTaskScene.value.id)
    sceneAudioCandidates.value = data.candidates || []
    toast.success('Scene连续音轨候选已生成，请试听后明确接受')
  } catch (e) { toast.error(e.response?.data?.error || 'Scene连续音轨生成失败') }
  finally { sceneAudioBusy.value = false }
}
async function reviewSceneAudioMix(candidate, status) {
  if (!videoTaskScene.value) return
  if (status === 'accepted' && !sceneAudioAuditConfirmed.value[candidate.id]) {
    toast.error('接受前必须确认已核对完整音轨、Native Shot文字范围、音频范围和声音归属')
    return
  }
  sceneAudioBusy.value = true
  try {
    await api.reviewSceneAudioCandidate(id(), videoTaskScene.value.id, candidate.id, {
      status, reason: '',
      expected_source_hash: candidate.source_hash,
      expected_file_sha256: candidate.file_sha256,
      audit_confirmed: status !== 'accepted' || Boolean(sceneAudioAuditConfirmed.value[candidate.id])
    })
    const [{ data }, { data: preview }] = await Promise.all([api.sceneAudioCandidates(id(), videoTaskScene.value.id), api.sceneVideoPrompt(id(), videoTaskScene.value.id)])
    sceneAudioCandidates.value = data.candidates || []
    videoTaskDetail.value = { ...videoTaskDetail.value, reviewed_audio: preview.reviewed_audio }
    toast.success(status === 'accepted' ? 'Scene连续音轨已接受，可用于H3' : 'Scene连续音轨已拒绝')
  } catch (e) { toast.error(e.response?.data?.error || 'Scene音轨审核失败') }
  finally { sceneAudioBusy.value = false }
}
function applyProposedChinesePrompt() {
  if (!videoTaskProposedZH.value) return
  videoTaskMasterZH.value = videoTaskProposedZH.value
  videoTaskProposedZH.value = ''
  if (!isBilingualVideoPrompt.value) videoTaskDetail.value = { ...videoTaskDetail.value, master_prompt_zh: videoTaskMasterZH.value, exec_status: 'unconfirmed' }
  invalidateVideoPromptPreview()
}
async function convertLegacyPromptToChinese() {
  if (!videoTaskPromptDraft.value.trim() || !videoTaskScene.value) return
  const sceneId = videoTaskScene.value.id
  const epoch = ++videoPromptRequestEpoch
  translatingVideoPrompt.value = true
  try {
    const { data } = await api.translateSceneVideoPrompt(id(), sceneId, { prompt: videoTaskPromptDraft.value, language: 'zh', template: videoTaskTemplate.value, first_frame_img: videoTaskFirstFrame.value, last_frame_img: videoTaskLastFrame.value })
    if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
    videoTaskProposedZH.value = data.preview || data.prompt || ''
  } catch (e) { if (epoch === videoPromptRequestEpoch) toast.error(e.response?.data?.error || '转换中文失败') }
  finally { if (epoch === videoPromptRequestEpoch) translatingVideoPrompt.value = false }
}
async function saveChineseMaster() {
  if (!videoTaskMasterZH.value.trim()) return toast.error('中文主稿不能为空')
  savingVideoPrompt.value = true
  try {
    await api.updateSceneVideoPromptMaster(id(), videoTaskScene.value.id, { master_prompt_zh: videoTaskMasterZH.value, template: videoTaskTemplate.value, first_frame_img: videoTaskFirstFrame.value, last_frame_img: videoTaskLastFrame.value, ref3d_video: videoTaskRef3D.value })
    videoTaskDetail.value = { ...videoTaskDetail.value, master_prompt_zh: videoTaskMasterZH.value.trim(), exec_status: 'unconfirmed' }
    invalidateVideoPromptPreview()
    await nextTick()
    videoPromptBaseline.value = videoPromptState()
    toast.success('中文主稿已保存；未覆盖旧英文执行稿')
  } catch (e) { toast.error(e.response?.data?.error || '保存中文主稿失败') }
  finally { savingVideoPrompt.value = false }
}
async function translateChineseToEnglish() {
  if (!videoTaskMasterZH.value.trim()) return toast.error('中文主稿不能为空')
  const sceneId = videoTaskScene.value.id
  const epoch = ++videoPromptRequestEpoch
  const masterPromptZH = videoTaskMasterZH.value
  const template = videoTaskTemplate.value
  const firstFrameImg = videoTaskFirstFrame.value
  const lastFrameImg = videoTaskLastFrame.value
  const ref3dVideo = videoTaskRef3D.value
  translatingVideoPrompt.value = true
  try {
    await api.updateSceneVideoPromptMaster(id(), sceneId, { master_prompt_zh: masterPromptZH, template, first_frame_img: firstFrameImg, last_frame_img: lastFrameImg, ref3d_video: ref3dVideo })
    if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
    const { data } = await api.translateSceneVideoPrompt(id(), sceneId, { master_prompt_zh: masterPromptZH, language: 'en', template, first_frame_img: firstFrameImg, last_frame_img: lastFrameImg })
    if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
    videoTaskExecPreview.value = data.preview || data.prompt || ''
    videoTaskSourceHash.value = data.source_hash || ''
    videoTaskDetail.value = { ...videoTaskDetail.value, master_prompt_zh: masterPromptZH.trim(), exec_status: 'unconfirmed' }
    toast.success('英文执行稿预览已生成，请检查编辑后确认')
  } catch (e) { if (epoch === videoPromptRequestEpoch) toast.error(e.response?.data?.error || '翻译英文失败') }
  finally { if (epoch === videoPromptRequestEpoch) translatingVideoPrompt.value = false }
}
async function confirmEnglishAndGenerate(generateAfterConfirm = false) {
  if (!videoTaskExecPreview.value.trim()) return toast.error('英文执行稿不能为空')
  const sceneId = videoTaskScene.value.id
  const epoch = ++videoPromptRequestEpoch
  const execPrompt = videoTaskExecPreview.value
  const sourceHash = videoTaskSourceHash.value
  savingVideoPrompt.value = true
  try {
    await api.confirmSceneVideoPrompt(id(), sceneId, { exec_prompt: execPrompt, source_hash: sourceHash })
    if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
    videoTaskDetail.value = { ...videoTaskDetail.value, exec_status: 'confirmed', exec_prompt: execPrompt, has_saved_prompt: true }
    videoTaskScene.value.video_full_prompt = execPrompt
    videoTaskScene.value.prompt_stale = false
    clearVideoPromptDraft(sceneId)
    await nextTick()
    videoPromptBaseline.value = videoPromptState()
    if (generateAfterConfirm) {
      await api.generateSceneVideo(id(), sceneId)
      if (epoch !== videoPromptRequestEpoch || videoTaskScene.value?.id !== sceneId) return
      refreshSoon()
      videoTaskDetail.value = null
      toast.success('英文执行稿已确认并创建视频任务')
    } else toast.success('英文执行稿已确认')
  } catch (e) { if (epoch === videoPromptRequestEpoch) toast.error(e.response?.data?.error || '确认英文执行稿失败') }
  finally { if (epoch === videoPromptRequestEpoch) savingVideoPrompt.value = false }
}
async function saveVideoPrompt(generateAfterSave = false) {
  if (selectedTemplateNeedsReviewedAudio.value && !reviewedSceneAudioReady.value) {
    toast.error(`所选模板需要已审核生产音频：${reviewedSceneAudioReason.value || '当前场景音频不可用'}`)
    return
  }
  if (videoTaskTemplate.value === 'minimax_h3_first_last' && (!videoTaskFirstFrame.value || !videoTaskLastFrame.value)) {
    toast.show('首尾帧模板需要同时指定首帧图片和尾帧图片')
    return
  }
  if (videoTaskTemplate.value === 'minimax_h3_solarrenderer' && (!videoTaskFirstFrame.value || !videoTaskRef3D.value)) {
    toast.show('SolarRenderer 模板需要指定首帧图片和 3D 结构参考视频')
    return
  }
  savingVideoPrompt.value = true
  try {
    const { data } = await api.updateSceneVideoPrompt(id(), videoTaskScene.value.id, { prompt: videoTaskPromptDraft.value, template: videoTaskTemplate.value, first_frame_img: videoTaskFirstFrame.value, last_frame_img: videoTaskLastFrame.value, ref3d_video: videoTaskRef3D.value })
    videoTaskPromptDraft.value = data.video_full_prompt || videoTaskPromptDraft.value.trim()
    videoTaskScene.value.video_full_prompt = videoTaskPromptDraft.value
    videoTaskScene.value.video_template = videoTaskTemplate.value
    videoTaskScene.value.video_first_frame_img = videoTaskFirstFrame.value
    videoTaskScene.value.video_last_frame_img = videoTaskLastFrame.value
    videoTaskScene.value.video_3d_ref_video = videoTaskRef3D.value
    if (generateAfterSave) {
      await api.generateSceneVideo(id(), videoTaskScene.value.id)
      toast.success('已保存最新提示词并创建视频任务')
      refreshSoon()
    } else {
      toast.success('视频提示词和模板已保存，下次生成视频时生效')
    }
    videoTaskDetail.value = null
  } catch (e) { toast.error(e.response?.data?.error || '保存视频提示词失败') }
  finally { savingVideoPrompt.value = false }
}
function sceneAudioShotStart(shots, order) { return (shots || []).filter(item => Number(item.order) < Number(order)).reduce((sum, item) => sum + Number(item.duration || 0), 0) }
function formatAuditSeconds(value) { return `${Number(value || 0).toFixed(3)}s` }
function sceneAudioTimingMethodLabel(method) { return method === 'dialogue_text_duration_weighted_v1' ? '自然语速与标点加权 v1' : (method || '未知') }
function sceneAudioPresentationLabel(value) { return ({ visible_speaker_lipsync: '可见说话人口型', listener_reaction_carryover: '闭嘴听者反应·声音跨切', narration_voiceover: '旁白画外音', internal_monologue: '内心独白·闭口', offscreen_dialogue: '命名角色画外对白', mixed_authoritative_speech: '混合权威语音', silent_visual: '静音画面' })[value] || (value || '未分类') }
const reviewedAudioTemplateCodes = new Set(['minimax_h3_audio_driven_ref2v', 'minimax_h3_audio_driven_ref2v_t8_enhanced', 'minimax_h3_video_then_audio_mux'])
const selectedTemplateNeedsReviewedAudio = computed(() => reviewedAudioTemplateCodes.has(videoTaskTemplate.value))
const reviewedSceneAudioReady = computed(() => Boolean(videoTaskDetail.value?.reviewed_audio?.ready))
const reviewedSceneAudioReason = computed(() => videoTaskDetail.value?.reviewed_audio?.reason || '')
const previewVideoFullPrompt = computed(() => String(isBilingualVideoPrompt.value ? videoTaskExecPreview.value : videoTaskPromptDraft.value || '').trim())
function continuityModeLabel(mode) { return mode === 'bridge_to_storyboard' ? '上一镜末尾帧 → 当前分镜图' : '从上一镜末尾帧继续' }
function formatFrameTime(ms) { const value = Number(ms || 0); return value < 0 ? `${(value / 1000).toFixed(3)} 秒（距上一镜结尾）` : `${(value / 1000).toFixed(3)} 秒` }
function formatTaskParams(raw) { try { return JSON.stringify(JSON.parse(raw || '{}'), null, 2) } catch { return raw || '' } }

function videoUrl(sc) {
  return sc.video_input_file ? api.inputUrl(project.value.id, sc.video_input_file) : api.outputUrl(sc.video_gpu, sc.video_file)
}
function sceneScreenTextCues(sc) {
  return screenTextCues.value.filter(cue => Number(cue.scene_id) === Number(sc.id))
}
function activeSceneScreenText(sc) {
  const now = Number(sceneVideoTimes[sc.id] || 0)
  return screenTextCues.value.filter(cue => cue.scene_id === sc.id && cue.enabled && cue.review_status === 'approved' && now >= Number(cue.start_time) && now < Number(cue.end_time))
}
function sceneScreenTextValue(cue) {
  const value = String(cue.text || '')
  return String(cue.writing_mode || '').startsWith('vertical') || cue.writing_mode === 'stacked-upright' ? value.replace(/[\s　]+/g, '') : value
}
function sceneScreenTextStyle(cue) {
  const points = { top_left:[10,10], top_center:[50,10], top_right:[90,10], center:[50,50], left_center:[10,50], right_center:[90,50], bottom_left:[10,90], bottom_center:[50,90], bottom_right:[90,90], subject_left:[25,50], subject_right:[75,50] }
  const point = cue.anchor === 'custom' ? [Number(cue.position_x||.5)*100, Number(cue.position_y||.5)*100] : (points[cue.anchor] || points.bottom_center)
  return { left:`${point[0]}%`, top:`${point[1]}%`, fontSize:cue.font_size>0?`${cue.font_size}px`:undefined, color:cue.primary_color||undefined, WebkitTextStroke:cue.outline_size>0?`${cue.outline_size}px ${cue.outline_color||'#000000'}`:undefined, textShadow:cue.shadow_size>0?`${cue.shadow_size}px ${cue.shadow_size}px ${cue.shadow_size}px ${cue.shadow_color||'#000000'}`:undefined, writingMode:String(cue.writing_mode||'').startsWith('vertical')?'vertical-rl':'horizontal-tb' }
}
function outputUrl(gpu, path) {
  return api.outputUrl(gpu, path)
}
function viewImage(sc) {
  viewer.value = imageUrl(sc)
  nextTick(() => viewerMask.value?.focus())
}
function closeViewer() {
  viewer.value = null
}

async function deleteMergeRecord(row){
  if(row.status==='pending'||row.status==='running'){toast.error('进行中的合并记录不能删除');return}
  if(!window.confirm('删除这条合并记录及其成片文件？此操作不可恢复。'))return
  row._deleting=true
  try{await api.deleteMerge(id(),row.id);toast.success('合并记录和成片文件已删除');await load()}
  catch(e){toast.error(e.response?.data?.error||'删除合并记录失败')}
  finally{row._deleting=false}
}

function openAssetRename(kind, item) {
  assetRenameEpoch++
  assetRenameTarget.value = {
    kind,
    id: item.id,
    projectID: id(),
    assetKind: kind === 'asset' ? item.kind : ''
  }
  assetRenameName.value = item.name || ''
  assetRenameError.value = ''
}
function closeAssetRename() {
  if (assetRenameBusy.value) return
  assetRenameEpoch++
  assetRenameTarget.value = null
  assetRenameName.value = ''
  assetRenameError.value = ''
}
async function saveAssetRename() {
  const target = assetRenameTarget.value
  const name = assetRenameName.value.trim()
  if (!target || assetRenameBusy.value || !name) return
  if (name.length > 100) {
    assetRenameError.value = '名称不能超过 100 个字符'
    return
  }
  const requestEpoch = ++assetRenameEpoch
  const captureID = target.id
  const projectID = target.projectID
  assetRenameBusy.value = true
  assetRenameError.value = ''
  try {
    if (target.kind === 'character') await api.renameCharacter(projectID, captureID, name)
    else await api.renameAsset(projectID, target.assetKind, captureID, name)
    if (requestEpoch !== assetRenameEpoch || assetRenameTarget.value?.id !== captureID) return
    await load()
    if (requestEpoch !== assetRenameEpoch || assetRenameTarget.value?.id !== captureID) return
    assetRenameBusy.value = false
    assetRenameTarget.value = null
    assetRenameName.value = ''
    toast.success('改名成功')
  } catch (e) {
    if (requestEpoch === assetRenameEpoch && assetRenameTarget.value?.id === captureID) {
      assetRenameError.value = e.response?.data?.error || '改名失败'
    }
  } finally {
    if (requestEpoch === assetRenameEpoch && assetRenameTarget.value?.id === captureID) assetRenameBusy.value = false
  }
}

async function loadScreenTextCues(force = false) {
  const projectID = id()
  const episodeN = activeEpN.value
  const key = `${projectID}:${episodeN}`
  if (screenTextRequestedKey !== key) {
    screenTextRequestedKey = key
    screenTextLoadedKey = ''
    screenTextCues.value = []
    screenTextRetryAt = 0
  }
  if (!force && (screenTextLoadedKey === key || Date.now() < screenTextRetryAt)) return
  if (screenTextRequests.has(key)) return screenTextRequests.get(key)
  const request = (async () => {
    try {
      const { data } = await api.screenTextCues(projectID, episodeN)
      if (detailDisposed || `${id()}:${activeEpN.value}` !== key) return
      screenTextCues.value = data || []
      screenTextLoadedKey = key
      screenTextRetryAt = 0
    } catch {
      if (!detailDisposed && `${id()}:${activeEpN.value}` === key) screenTextRetryAt = Date.now() + 30000
    } finally {
      screenTextRequests.delete(key)
    }
  })()
  screenTextRequests.set(key, request)
  return request
}

function refreshScreenTextOnFocus() {
  if (document.visibilityState !== 'hidden') loadScreenTextCues(true)
}

async function load() {
  if (detailDisposed || savingScene.value || storyApplyBusy.value) return
  if (projectLoadInFlight) { projectLoadQueued = true; return }
  projectLoadInFlight = true
  const requestEpoch = ++loadRequestEpoch
  try {
    const [{ data }, catalogRes, materialsRes, limitsRes] = await Promise.all([api.project(id()), api.modelCatalog(), api.materials({ project_id: id(), type: 'video' }), api.modelCapabilities().catch(() => null)])
    if (requestEpoch !== loadRequestEpoch || savingScene.value || storyApplyBusy.value) return
    modelCatalog.value = catalogRes.data?.items || []
    if (limitsRes?.data) modelLimits.value = mergeModelLimits(limitsRes.data)
    projectVideoMaterials.value = (materialsRes.data || []).filter(item => item.type === 'video')
    loadError.value = ''
    project.value = data.project
    if (!rollingPlanningLoaded.value) {
      rollingPlanningLoaded.value = true
      try {
        const planning = await api.planningBatches(id())
        rollingPlanningTarget.value = Number(planning.data?.total_episode_target || 0)
        rollingPlanningHasBatches.value = Array.isArray(planning.data?.batches) && planning.data.batches.length > 0
      } catch {
        rollingPlanningTarget.value = Number(data.project?.episodes || 0)
        rollingPlanningHasBatches.value = false
      }
      if (requestEpoch !== loadRequestEpoch || savingScene.value || storyApplyBusy.value) return
    }
    if (epDirtyCount.value === 0) trackEpisodes()
    const cur = (data.project.scripts ? JSON.parse(data.project.scripts) : {})[activeEpN.value] || ''
    if (!scriptDirty.value) {
      scriptDraft.value = cur
    }
    merges.value = data.merges || []
    const previousCharacters = new Map(characters.value.map(character => [character.id, character]))
    const nextCharacters = data.characters || []
    for (const character of nextCharacters) {
      const previous = previousCharacters.get(character.id)
      if (previous?.portrait_task_id && !character.portrait_task_id && character.portrait && character.portrait !== previous.portrait) {
        toast.show(`角色「${character.name}」标准像生成完成`)
      } else if (previous?.portrait_task_id && !character.portrait_task_id && character.portrait_error) {
        toast.show(`角色「${character.name}」标准像处理失败：${character.portrait_error}`)
      }
      if (previous?.sheet_task_id && !character.sheet_task_id && character.sheet && character.sheet !== previous.sheet) {
        toast.success(`角色「${character.name}」四视图生成完成`)
      } else if (previous?.sheet_task_id && !character.sheet_task_id && character.sheet_error) {
        toast.error(`角色「${character.name}」四视图生成失败：${character.sheet_error}`)
      }
      if (previous?.registration_task_id && !character.registration_task_id && character.registration_photo && character.registration_photo !== previous.registration_photo) {
        toast.success(`角色「${character.name}」登记照生成完成`)
      } else if (previous?.registration_task_id && !character.registration_task_id && character.registration_error) {
        toast.error(`角色「${character.name}」登记照生成失败：${character.registration_error}`)
      }
    }
    characters.value = nextCharacters
    characterCounts.value = data.character_counts || {}
    const previousAssets = new Map(assets.value.map(asset => [asset.id, asset]))
    const nextAssets = data.assets || []
    for (const asset of nextAssets) {
      const previous = previousAssets.get(asset.id)
      const label = asset.kind === 'location' ? '场景' : '道具'
      if (previous?.image_task_id && !asset.image_task_id && asset.image && asset.image !== previous.image) {
        toast.success(`${label}「${asset.name}」Krea2 参考图生成完成`)
      } else if (previous?.image_task_id && !asset.image_task_id && asset.image_error) {
        toast.error(`${label}「${asset.name}」Krea2 参考图生成失败：${asset.image_error}`)
      }
      if (asset.kind === 'prop' && previous?.sheet_task_id && !asset.sheet_task_id && asset.sheet && asset.sheet !== previous.sheet) {
        toast.success(`道具「${asset.name}」四视图生成完成`)
      } else if (asset.kind === 'prop' && previous?.sheet_task_id && !asset.sheet_task_id && asset.sheet_error) {
        toast.error(`道具「${asset.name}」四视图生成失败：${asset.sheet_error}`)
      }
    }
    assets.value = nextAssets
    assetCounts.value = data.asset_counts || {}
    dialogues.value = data.dialogues || []
    await loadScreenTextCues()
    if (requestEpoch !== loadRequestEpoch || savingScene.value || storyApplyBusy.value) return
    scenes.value = (data.scenes || []).map(s => {
      s._working = isWorking(s)
      return s
    })
    if (data.scenes?.some(s => isVideoWorking(s))) {
      fetchProgress()
    }
  } catch (e) {
    loadError.value = e.response?.data?.error || '项目加载失败，请检查服务连接'
  } finally {
    projectLoadInFlight = false
    if (projectLoadQueued && !detailDisposed) {
      projectLoadQueued = false
      refreshSoon()
    }
  }
}

async function fetchProgress() {
  try {
    const { data } = await api.tasks({ size: 50 })
    const map = {}
    ;(data.items || []).forEach(t => { map[t.task_id] = t.progress })
    videoProgressMap.value = map
  } catch (_) {
  }
}

function refreshSoon() {
  clearTimeout(timer)
  timer = setTimeout(load, 400)
}

async function syncStoryDialogues() {
  const projectID = id()
  const episodeN = activeEpN.value
  if (!window.confirm(`只会把第${episodeN}集已保存台词补回对应 Scene 正文；不会删除原文、不会修改说话人或媒体，也不会发起 AI/GPU。是否继续？`)) return
  const requestEpoch = ++storyDialogueSyncEpoch
  storyDialogueSyncBusy.value = true
  try {
    const { data } = await api.syncEpisodeStoryDialogues(projectID, episodeN)
    if (requestEpoch !== storyDialogueSyncEpoch || id() !== projectID || activeEpN.value !== episodeN) return
    await load()
    if (requestEpoch !== storyDialogueSyncEpoch || id() !== projectID || activeEpN.value !== episodeN) return
    toast.success(`已补回本集对白到 Scene 正文，共更新 ${data.count_changed || 0} 场`)
  } catch (e) {
    if (requestEpoch === storyDialogueSyncEpoch && id() === projectID && activeEpN.value === episodeN) toast.error(e.response?.data?.error || '补回对白失败')
  } finally {
    if (requestEpoch === storyDialogueSyncEpoch) storyDialogueSyncBusy.value = false
  }
}

// adapt=true first asks the format Skill to reshape an external script; the server rejects the
// result unless every original sentence survived exactly once. Either way the user confirms the
// preview, and imported Scenes carry no Shots until the plot-based director split runs.
async function importScreenplay(adapt = false) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = adapt ? '.txt,.fountain,.md,text/plain' : '.fountain,.fdx,.txt,text/plain,application/xml'
  input.onchange = async () => {
    const file = input.files?.[0]
    if (!file) return
    screenplayBusy.value = true
    let imported = false
    try {
      const { data: preview } = adapt ? await api.adaptScreenplayImport(id(), activeEpN.value, file) : await api.previewScreenplayImport(id(), activeEpN.value, file)
      const headings = (preview.scenes || []).slice(0, 5).map((scene, index) => `${index + 1}. ${scene.heading}`).join('\n')
      const notes = [...(preview.conflicts || []).map(c => `格式冲突：${c}`), ...(preview.warnings || [])].slice(0, 8).join('\n')
      if (!window.confirm(`导入预览：${preview.scene_count} 场、${preview.element_count} 个元素\n${headings}${notes ? `\n\n请核对：\n${notes}` : ''}\n\n应用后将替换本集场景、镜头与对白，是否继续？`)) return
      await api.applyScreenplayImport(id(), activeEpN.value, preview)
      scriptDirty.value = false
      await load()
      toast.success('剧本已导入，原内容已保存为安全版本')
      imported = true
    } catch (e) {
      const issues = (e.response?.data?.issues || []).slice(0, 5).map(i => `「${i.sentence}」原文${i.expected}次，结果${i.actual}次`).join('；')
      toast.error('剧本导入失败：' + (e.response?.data?.error || e.message) + (issues ? `：${issues}` : ''))
    } finally {
      screenplayBusy.value = false
    }
    // Imported Scenes go through the director draft; splitEpisodeByPlot asks before any model call.
    if (imported) await splitEpisodeByPlot()
  }
  input.click()
}

function policyScope(policy) {
  if (policy.shot_id) return `镜头 #${policy.shot_id}`
  if (policy.scene_id) return `场景 #${policy.scene_id}`
  if (policy.episode_id) return `分集 #${policy.episode_id}`
  return '项目级'
}
async function loadPromptPolicies() {
  policyBusy.value = true
  try {
    const { data } = await api.promptPolicyOverrides(id())
    promptPolicies.value = data || []
  } catch (e) {
    toast.error('提示词策略加载失败：' + (e.response?.data?.error || e.message) + (e.response?.data?.detail ? `；${e.response.data.detail}` : '') + (e.response?.data?.code ? ` [${e.response.data.code}]` : ''))
  } finally {
    policyBusy.value = false
  }
}
async function editPromptPolicy(policy = null) {
  const key = policy?.policy_key || window.prompt('策略键（如 image_prompt_polish）', 'image_prompt_polish')
  if (!key) return
  const content = window.prompt('策略内容', policy?.content || '')
  if (!content?.trim()) return
  policyBusy.value = true
  try {
    if (policy) await api.updatePromptPolicyOverride(id(), policy.id, content)
    else await api.createPromptPolicyOverride(id(), { policy_key: key.trim(), content: content.trim() })
    await loadPromptPolicies()
    toast.success('提示词策略已保存')
  } catch (e) {
    toast.error('策略保存失败：' + (e.response?.data?.error || e.message))
  } finally {
    policyBusy.value = false
  }
}
async function showEffectivePolicy(policy) {
  try {
    const { data } = await api.effectivePromptPolicy(id(), { policy_key: policy.policy_key, system_default: '' })
    window.alert(`生效来源：${data.source}${data.source_id ? ` #${data.source_id}` : ''}\n版本：${data.version}\n\n${data.content || '（空）'}`)
  } catch (e) { toast.error('查询生效策略失败：' + (e.response?.data?.error || e.message)) }
}
async function removePromptPolicy(policy) {
  if (!window.confirm(`删除 ${policy.policy_key} 的${policyScope(policy)}覆盖？`)) return
  try { await api.deletePromptPolicyOverride(id(), policy.id); await loadPromptPolicies(); toast.success('策略覆盖已删除') }
  catch (e) { toast.error('删除失败：' + (e.response?.data?.error || e.message)) }
}

function splitNames(value) { return String(value || '').split(/[，,\n]/).map(v => v.trim()).filter(Boolean) }
async function confirmCharacterAlias() {
  const alias = characterAliasForm.alias.trim()
  const target = characters.value.find(ch => ch.id === Number(characterAliasForm.target_id))
  if (!alias || !target) { toast.error('请填写别名并选择权威角色'); return }
  if (alias === target.name) { toast.info('别名与权威角色名相同，无需合并'); return }
  if (!window.confirm(`确认将“${alias}”作为“${target.name}”的全项目别名？\n所有现有及未来Scene会自动复用“${target.name}”的参考图。`)) return
  reconciliationBusy.value = true
  try {
    await api.applyAssetReconciliation(id(), [{ entity_type: 'character', proposed_name: alias, action: 'merge', target_id: target.id }])
    characterAliasForm.alias = ''
    characterAliasForm.target_id = 0
    await load()
    toast.success(`已确认：${alias} = ${target.name}；全项目Scene将自动继承人物参考图`)
  } catch (e) {
    toast.error('角色身份合并失败：' + (e.response?.data?.error || e.message))
  } finally { reconciliationBusy.value = false }
}
async function reviewAssetReconciliation() {
  const charactersInput = window.prompt('待对账角色名（逗号或换行分隔）', '')
  if (charactersInput === null) return
  const locationsInput = window.prompt('待对账场景名（逗号或换行分隔）', '')
  if (locationsInput === null) return
  const propsInput = window.prompt('待对账道具名（逗号或换行分隔）', '')
  if (propsInput === null) return
  reconciliationBusy.value = true
  try {
    const { data } = await api.reconcileAssetsPreview(id(), { characters: splitNames(charactersInput), locations: splitNames(locationsInput), props: splitNames(propsInput) })
    const decisions = []
    for (const suggestion of (data.suggestions || [])) {
      const detail = suggestion.target_name ? `匹配“${suggestion.target_name}”` : '未匹配现有资产'
      const action = window.prompt(`${suggestion.entity_type}「${suggestion.proposed_name}」：${detail}\n操作：merge / create-local / skip`, suggestion.recommended)
      if (action === null) return
      let targetID = suggestion.target_id || 0
      if (suggestion.entity_type === 'character' && action.trim() === 'merge' && !targetID) {
        const options = characters.value.map(ch => `${ch.id}:${ch.name}`).join('\n')
        const target = window.prompt(`把“${suggestion.proposed_name}”作为哪个现有角色的全项目别名？\n${options}\n请输入角色ID或精确名称`, '')
        if (target === null) return
        const matched = characters.value.find(ch => String(ch.id) === target.trim() || ch.name === target.trim())
        if (!matched) throw new Error(`未找到要合并的目标角色：${target}`)
        targetID = matched.id
      }
      decisions.push({ entity_type: suggestion.entity_type, proposed_name: suggestion.proposed_name, action: action.trim(), target_id: targetID })
    }
    if (!decisions.length) { toast.info('没有需要对账的名称'); return }
    if (!window.confirm(`确认应用 ${decisions.length} 条资产对账决定？`)) return
    await api.applyAssetReconciliation(id(), decisions)
    await load()
    toast.success('资产对账已应用')
  } catch (e) {
    toast.error('资产对账失败：' + (e.response?.data?.error || e.message))
  } finally { reconciliationBusy.value = false }
}
async function loadVariants() {
  if (!variantTarget.value) return
  variantBusy.value = true
  try {
    const { data } = await api.assetVariants(id(), variantTarget.value.entityType, variantTarget.value.entityId)
    assetVariantRows.value = data.variants || []
  } catch (e) { toast.error('资产版本加载失败：' + (e.response?.data?.error || e.message)) }
  finally { variantBusy.value = false }
}
async function openVariants(entityType, entityId, label) {
  variantTarget.value = { entityType, entityId, label }
  assetVariantRows.value = []
  await loadVariants()
}
function viewVariant(variant) {
  viewer.value = api.inputUrl(id(), variant.file)
  nextTick(() => viewerMask.value?.focus())
}
async function selectVariant(variant) {
  try { await api.selectAssetVariant(id(), variant.id); await Promise.all([loadVariants(), load()]); toast.success('已切换当前资产版本') }
  catch (e) { toast.error('切换失败：' + (e.response?.data?.error || e.message)) }
}
async function toggleVariantFavorite(variant) {
  try { await api.favoriteAssetVariant(id(), variant.id, !variant.favorite); await loadVariants() }
  catch (e) { toast.error('收藏失败：' + (e.response?.data?.error || e.message)) }
}

const revisionReasonLabels = {
  manual: '手动保存',
  before_script_replace: '重建分镜前自动保存',
  before_script_expand: 'AI 扩写前自动保存',
  before_restore: '恢复前安全保存'
}
function revisionReason(reason) { return revisionReasonLabels[reason] || reason || '剧本版本' }
function formatRevisionTime(value) { return value ? new Date(value).toLocaleString() : '' }
async function loadRevisions() {
  revisionBusy.value = true
  try {
    const { data } = await api.scriptRevisions(id(), activeEpN.value)
    scriptRevisions.value = data || []
  } catch (e) {
    toast.error('版本历史加载失败：' + (e.response?.data?.error || e.message))
  } finally {
    revisionBusy.value = false
  }
}
async function toggleRevisions() {
  showRevisions.value = !showRevisions.value
  if (showRevisions.value) await loadRevisions()
}
async function createRevision() {
  const reason = window.prompt('版本说明（可选）', 'manual')
  if (reason === null) return
  revisionBusy.value = true
  try {
    await api.createScriptRevision(id(), activeEpN.value, reason.trim() || 'manual')
    toast.success('当前剧本版本已保存')
    const { data } = await api.scriptRevisions(id(), activeEpN.value)
    scriptRevisions.value = data || []
    showRevisions.value = true
  } catch (e) {
    toast.error('保存版本失败：' + (e.response?.data?.error || e.message))
  } finally {
    revisionBusy.value = false
  }
}
async function restoreRevision(revision) {
  if (!window.confirm(`确定恢复 ${formatRevisionTime(revision.created_at)} 的版本？当前状态会先自动保存，随后替换本集剧本、场景、镜头和对白。`)) return
  revisionBusy.value = true
  try {
    await api.restoreScriptRevision(id(), revision.id)
    scriptDirty.value = false
    await load()
    const { data } = await api.scriptRevisions(id(), activeEpN.value)
    scriptRevisions.value = data || []
    toast.success('剧本版本已恢复')
  } catch (e) {
    toast.error('恢复版本失败：' + (e.response?.data?.error || e.message))
  } finally {
    revisionBusy.value = false
  }
}

async function resetGenerationState(){
  if(!window.confirm('仅解除卡住的生成状态，不删除现有方案、剧本、角色、资产或媒体。确定继续吗？'))return
  busy.value=true
  try{await api.resetProjectGeneration(id());await load();toast.show('已解除生成锁，可重新生成方案、剧本或启动全流程')}
  catch(e){toast.show('解除生成状态失败：'+(e.response?.data?.error||e.message))}
  finally{busy.value=false}
}
async function completeCurrentEpisodeAssets(){
  assetCompletionBusy.value=true
  try{
    const {data}=await api.generateAdaptationAssets(id(),activeEpN.value)
    await load()
    const warnings=data.warnings||[]
    toast.success(`第${activeEpN.value}集已AI补全 ${data.characters||0} 个角色档案、${data.assets||0} 个场景/道具设定`)
    if(warnings.length)toast.error(`部分项目未完成，但其余资产已继续生成：\n${warnings.join('\n')}`)
  }catch(e){toast.error(e.response?.data?.error||'AI补全角色/场景/道具失败')}
  finally{assetCompletionBusy.value=false}
}
async function syncProductionEntities(){
  busy.value=true
  try{await api.syncProjectProductionEntities(id());await load();toast.show('已从现有方案和剧本补建角色、场景与道具卡')}
  catch(e){toast.show('补建资产失败：'+(e.response?.data?.error||e.message))}
  finally{busy.value=false}
}

// 剧本生成按钮只受本次剧本请求约束：其他后台操作或缺少 synopsis 都不应把它永久置灰。
const SCRIPT_GENERATION_WATCHDOG_MS = 330000
let scriptGenerationWatchdog = null
function beginScriptGeneration(target) {
  busy.value = true
  generatingScript.value = true
  generatingEpisodeN.value = target
  clearTimeout(scriptGenerationWatchdog)
  scriptGenerationWatchdog = setTimeout(() => {
    if (!generatingScript.value) return
    // HTTP 客户端在 300 秒终止请求；若 Promise 未按预期结束，也必须解锁按钮。
    generatingScript.value = false
    generatingEpisodeN.value = 0
    busy.value = false
    scriptGenerationWatchdog = null
    toast.error('剧本生成请求超时未返回。服务端可能仍在生成，请稍后刷新确认；按钮已解锁，可重试。')
  }, SCRIPT_GENERATION_WATCHDOG_MS)
}
function endScriptGeneration() {
  clearTimeout(scriptGenerationWatchdog)
  scriptGenerationWatchdog = null
  busy.value = false
  generatingScript.value = false
  generatingEpisodeN.value = 0
}
function scriptGenerationError(e) {
  const data = e?.response?.data
  if (typeof data === 'string' && data.trim()) return data.trim()
  if (data?.error) return `${data.error}${data.episode_n ? `（目标：第${data.episode_n}集）` : ''}`
  return e?.message || '未知错误'
}
function staleScriptClaim(e) {
  const status = e?.response?.status
  const message = String(e?.response?.data?.error || e?.message || '')
  return status === 409 && message.includes('已有生成任务正在进行')
}
// 上一次生成异常中断时，项目可能仍被 script_manual 锁占用；显式确认后解除并重试一次。
async function releaseStaleScriptClaim(e) {
  if (!staleScriptClaim(e)) return false
  const message = `剧本生成失败：${scriptGenerationError(e)}\n\n上一次生成异常中断后仍占用项目生成锁。解除该锁不会删除方案、剧本、场景或媒体。是否解除并立即重试？`
  if (!window.confirm(message)) return false
  try {
    await api.resetProjectGeneration(id())
  } catch (resetError) {
    toast.error('解除生成锁失败：' + (resetError.response?.data?.error || resetError.message))
    return false
  }
  return true
}

async function regenerateScript() {
  if (generatingScript.value) return
  if (!window.confirm(`重新生成第${activeEpN.value}集剧本会替换本集现有 Scene、Shot、Dialogue，并使旧媒体失效；系统会先保存安全版本。确定继续吗？`)) return
  const target = activeEpN.value
  beginScriptGeneration(target)
  try {
    try {
      await api.generateScript(id(), target)
      await load()
    } catch (e) {
      if (!await releaseStaleScriptClaim(e)) throw e
      beginScriptGeneration(target)
      await api.generateScript(id(), target)
      await load()
      toast.success(`第${target}集剧本已重新生成`)
    }
  } catch (e) {
    toast.error('生成剧本失败：' + scriptGenerationError(e))
  } finally {
    endScriptGeneration()
  }
}

async function generateEpisodeScriptAt(target) {
  if (generatingScript.value) return
  target = Number(target)
  if (!Number.isInteger(target) || target < 1 || target > 100000) {
    toast.error('请输入1–100000之间的目标集数')
    return
  }
  if (scriptDirty.value && !window.confirm(`第${activeEpN.value}集剧本有未保存修改；生成完成后将进入第${target}集。是否放弃这些修改并继续？`)) return
  const replacing = episodeHasScript(target)
  const message = replacing
    ? `第${target}集已有剧本。重新生成会替换该集 Scene、Shot 和 Dialogue，并使旧媒体失效；系统会先保存安全版本。确定继续吗？`
    : `将根据已审核规划和前序集生产内容生成第${target}集剧本，完成后自动进入第${target}集。确定继续吗？`
  if (!window.confirm(message)) return
  beginScriptGeneration(target)
  try {
    try {
      await api.generateScript(id(), target)
      scriptDirty.value = false
      await selectEp(target)
      toast.success(`第${target}集剧本已生成并打开`)
    } catch (e) {
      const redirect = e?.response?.data?.redirect
      if (redirect) {
        toast.info(e.response?.data?.error || `请先规划第${target}集`)
        await router.push(redirect)
      } else if (await releaseStaleScriptClaim(e)) {
        beginScriptGeneration(target)
        await api.generateScript(id(), target)
        scriptDirty.value = false
        await selectEp(target)
        toast.success(`第${target}集剧本已生成并打开`)
      } else {
        throw e
      }
    }
  } catch (e) {
    toast.error(`生成第${target}集剧本失败：${scriptGenerationError(e)}`)
  } finally {
    endScriptGeneration()
  }
}
async function generateNextEpisodeScript() { if (nextEpisodeScriptN.value) await generateEpisodeScriptAt(nextEpisodeScriptN.value) }

// 保存编辑后的剧本，并调用 AI 重新渲染该集分镜场景
async function saveAndRender() {
  if (!scriptDraft.value.trim()) return
  scriptRendering.value = true
  try {
    await api.renderScriptFromText(id(), activeEpN.value, scriptDraft.value.trim())
    scriptDirty.value = false
    await load()
    toast.show(`第${activeEpN.value}集分镜场景已按新剧本重新生成，可在下方生成画面`)
  } catch (e) {
    toast.show('重新生成分镜失败：' + (e.response?.data?.error || e.message))
  } finally {
    scriptRendering.value = false
  }
}

// AI 扩写剧本正文：根据当前内容丰富场景/对白/冲突，回填编辑框（不自动保存，用户确认后可保存重生分镜）
async function aiExpand() {
  if (!scriptDraft.value.trim()) return
  expandingScript.value = true
  try {
    const { data } = await api.expandScript(id(), activeEpN.value, scriptDraft.value.trim())
    if (data.script && data.script.trim()) {
      scriptDraft.value = data.script
      scriptDirty.value = true
      toast.success('AI 扩写完成，确认满意后点「保存并 AI 重新生成分镜」')
    } else {
      toast.show('AI 扩写返回为空，请重试')
    }
  } catch (e) {
    toast.error('扩写失败：' + (e.response?.data?.error || e.message))
  } finally {
    expandingScript.value = false
  }
}

async function generatePlan() {
  if (project.value.plan && !window.confirm('重新生成创作方案会更新角色与分集规划。生成后请再重新生成目标集剧本，确定继续吗？')) return
  busy.value = true
  generatingPlan.value = true
  planElapsed.value = 0
  planProgress.value = 4
  clearInterval(planProgressTimer)
  planProgressTimer = setInterval(() => {
    planElapsed.value += 1
    planProgress.value = Math.min(92, 4 + Math.round(88 * (1 - Math.exp(-planElapsed.value / 45))))
  }, 1000)
  try {
    const { data } = await api.generatePlan(id())
    project.value = data.project
    showPlan.value = true
    await load() // 刷新角色列表（方案抽取的角色）
  } catch (e) {
    toast.show('生成方案失败：' + (e.response?.data?.error || e.message))
  } finally {
    clearInterval(planProgressTimer)
    planProgressTimer = null
    planProgress.value = 100
    busy.value = false
    generatingPlan.value = false
  }
}

// ---------- 角色资产 ----------
function charPortraitUrl(ch) {
  return api.inputUrl(project.value.id, ch.portrait)
}
// 角色卡优先展示四视图：横幅四格只显示第1格面部特写；手绘上传等非横幅版式整张显示，避免裁错。
function markSheetLayout(ch, event) {
  const img = event.target
  ch._sheetWide = img.naturalWidth >= img.naturalHeight * 1.6
}
function viewCharPortrait(ch) {
  if (ch.sheet) return viewCharacterSheet(ch)
  if (ch.portrait) {
    viewer.value = charPortraitUrl(ch)
    nextTick(() => viewerMask.value?.focus())
  }
}
async function allPortraits() {
  busy.value = true
  try {
    const { data } = await api.generateAllPortraits(id())
    toast.show(data.message || '已提交')
    refreshSoon()
  } catch (e) {
    toast.show(e.response?.data?.error || '生成失败')
  } finally {
    busy.value = false
  }
}
async function genPortrait(ch) {
  if (ch._portraitSubmitting || ch.portrait_task_id) return
  ch._portraitSubmitting = true
  toast.show(`正在为角色「${ch.name}」创建标准像任务，请稍候…`)
  try {
    const { data } = await api.generateCharacterPortrait(id(), ch.id)
    toast.success(`${data?.message || `角色「${ch.name}」标准像任务已提交`}${data?.task_id ? `（任务 ${data.task_id}）` : ''}`)
    await load()
  } catch (e) {
    toast.error(`标准像任务创建失败：${e.response?.data?.error || e.message || '未知错误'}`)
  } finally {
    ch._portraitSubmitting = false
  }
}
async function recoverPortrait(ch) {
  ch._recovering = true
  try {
    const { data } = await api.recoverCharacterPortrait(id(), ch.id)
    const current = data.character || {}
    if (current.portrait) toast.success('已找到并回写标准像')
    else if (current.portrait_error) toast.error(current.portrait_error)
    else toast.show(`任务状态：${data.task?.status || '未知'}，尚未发现可用图片`)
    await load()
  } catch (e) { toast.error(e.response?.data?.error || '检查生成结果失败') }
  finally { ch._recovering = false }
}
async function resetPortrait(ch) {
  if (!confirm(`重置角色“${ch.name}”的标准像生成状态？旧任务将被取消。`)) return
  ch._resetting = true
  try { await api.resetCharacterPortrait(id(), ch.id); await load(); toast.success('生成状态已重置，可以重新生图') }
  catch (e) { toast.error(e.response?.data?.error || '重置失败') }
  finally { ch._resetting = false }
}
async function genCharacterSheet(ch, fromPortrait = false) {
  try {
    const { data } = await api.generateCharacterSheet(id(), ch.id, fromPortrait)
    toast.show(data.message || '角色四视图任务已提交')
    await load()
  } catch (e) {
    toast.error(e.response?.data?.error || '角色四视图任务提交失败')
  }
}
async function genRegistrationPhoto(ch) {
  try {
    const { data } = await api.generateCharacterRegistrationPhoto(id(), ch.id)
    toast.show(data.message || '登记照任务已提交')
    await load()
  } catch (e) {
    toast.error(e.response?.data?.error || '登记照任务提交失败')
  }
}
function viewRegistrationPhoto(ch) {
  if (ch.registration_photo) {
    viewer.value = api.inputUrl(project.value.id, ch.registration_photo)
    nextTick(() => viewerMask.value?.focus())
  }
}
function viewCharacterSheet(ch) {
  if (ch.sheet) {
    viewer.value = api.inputUrl(project.value.id, ch.sheet)
    nextTick(() => viewerMask.value?.focus())
  }
}
async function uploadPortrait(ch) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/*'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) {
      toast.show('请上传 JPG/PNG/WebP 图片')
      return
    }
    if (f.size > 10 * 1024 * 1024) {
      toast.show('图片不能超过 10MB')
      return
    }
    ch._uploading = true
    try {
      await api.uploadCharacterPortrait(id(), ch.id, f)
      toast.show('照片已设为角色标准像')
      await load()
    } catch (e) {
      toast.error(requestErrorMessage(e, '上传标准像失败'))
    } finally {
      ch._uploading = false
    }
  }
  input.click()
}
async function uploadCharacterSheet(ch) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/*'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) {
      toast.show('请上传 JPG/PNG/WebP 图片')
      return
    }
    if (f.size > 10 * 1024 * 1024) {
      toast.show('图片不能超过 10MB')
      return
    }
    ch._sheetUploading = true
    try {
      const { data } = await api.uploadCharacterSheet(id(), ch.id, f)
      // 上传结果优先于仍在运行的生成任务，先更新本地状态以免误报为 Krea2 完成。
      ch.sheet = data.sheet || ch.sheet
      ch.sheet_task_id = ''
      ch.sheet_error = ''
      toast.show('图片已设为角色四视图')
      await load()
    } catch (e) {
      toast.error(requestErrorMessage(e, '上传角色四视图失败'))
    } finally {
      ch._sheetUploading = false
    }
  }
  input.click()
}
function historyShotCount(episode) {
  return (episode?.scenes || []).reduce((total, scene) => total + (scene.shots?.length || 0), 0)
}
async function toggleCharacterHistory(ch) {
  if (openHistoryCharacterID.value === ch.id) {
    openHistoryCharacterID.value = null
    return
  }
  openHistoryCharacterID.value = ch.id
  historyLoading.value = ch.id
  try {
    const { data } = await api.characterHistory(id(), ch.id)
    characterHistory[ch.id] = data.characters?.[0] || null
  } catch (e) {
    openHistoryCharacterID.value = null
    toast.error('角色历史加载失败：' + (e.response?.data?.error || e.message))
  } finally {
    historyLoading.value = null
  }
}
function openCreateCharacter() {
  Object.assign(charForm, { name: '', role: '', trait: '', style: '', voice: '', portrait_engine: 'krea2', sheet_engine: 'moss' })
  Object.assign(charBodyForm, emptyBodyProfile())
  charBodyEvidence.value = ''
  editingCharacter.value = 'new'
}
function openEditCharacter(ch) {
  Object.assign(charForm, { name: ch.name, role: ch.role, trait: ch.trait, style: ch.style, voice: ch.voice || '', portrait_engine: ch.portrait_engine || 'krea2', sheet_engine: ch.sheet_engine || 'moss' })
  Object.assign(charBodyForm, bodyProfileForm(ch))
  charBodyEvidence.value = ''
  // 加载 LumxAI 风格档案字段
  Object.assign(charProfileForm, {
    gender: ch.gender || '',
    appearance: ch.appearance || '',
    personality: ch.personality || '',
    background: ch.background || '',
    relationships: ch.relationships || '',
    emotions: ch.emotions || '',
    habits: ch.habits || '',
    wardrobe_detail: ch.wardrobe_detail || '',
    lighting_mood: ch.lighting_mood || '',
    color_palette: ch.color_palette || '',
    reference_prompt: ch.reference_prompt || '',
    sheet_prompt: ch.sheet_prompt || ''
  })
  charProfileTab.value = 'basic'
  editingCharacter.value = ch
}
async function saveCurrentCharacterTab() {
  if (charProfileTab.value === 'basic' || editingCharacter.value === 'new') return saveCharacter()
  return saveCharacterProfile()
}
function suggestCharacterBody() {
  const ch = editingCharacter.value && editingCharacter.value !== 'new' ? editingCharacter.value : {}
  const { suggestion, evidence } = suggestBodyProfileFromText(charForm.trait, ch.appearance, charProfileForm.appearance)
  const found = Object.keys(suggestion)
  if (!found.length) {
    charBodyEvidence.value = ''
    toast.show('外貌描述里没有可推测的身高/体型/年龄，请手动填写')
    return
  }
  Object.assign(charBodyForm, suggestion)
  charBodyEvidence.value = found.map(key => `「${evidence[key]}」`).join('、')
}
async function saveCharacter() {
  if (!charForm.name.trim()) return
  const body = bodyProfilePayload(charBodyForm)
  if (body.error) { toast.show(body.error); return }
  busy.value = true
  try {
    if (editingCharacter.value === 'new') {
      await api.createCharacter(id(), { ...charForm, ...body.payload })
    } else {
      await api.updateCharacter(id(), editingCharacter.value.id, { ...charForm })
      const before = bodyProfilePayload(bodyProfileForm(editingCharacter.value)).payload
      if (JSON.stringify(before) !== JSON.stringify(body.payload)) await api.updateCharacterBodyProfile(id(), editingCharacter.value.id, body.payload)
    }
    editingCharacter.value = null
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '保存失败')
  } finally {
    busy.value = false
  }
}
async function removeCharacter(ch) {
  if (isAssetDeleting('character', ch.id)) return
  if (!confirm(`确定删除角色「${ch.name}」？角色记录及其标准像、四视图等角色资产将被删除；已有分镜和视频保留。`)) return
  setAssetDeleting('character', ch.id, true)
  try {
    await api.deleteCharacter(id(), ch.id)
    await load()
    toast.success(`角色「${ch.name}」已删除`)
  } catch (e) {
    toast.error(e.response?.data?.error || '删除角色失败')
  } finally {
    setAssetDeleting('character', ch.id, false)
  }
}

// ---------- 角色档案（LumxAI 风格） ----------
async function generateCharacterProfile() {
  if (!editingCharacter.value || editingCharacter.value === 'new') {
    toast.show('请先保存角色后再生成档案')
    return
  }
  generatingProfile.value = true
  try {
    await profileDesigner.value?.generateFull()
  } catch (e) {
    toast.show(e.response?.data?.error || '生成档案失败')
  } finally {
    generatingProfile.value = false
  }
}

async function generateReferencePrompt() {
  if (!editingCharacter.value || editingCharacter.value === 'new') {
    toast.show('请先保存角色后再生成参考像提示词')
    return
  }
  generatingPrompt.value = true
  try {
    // 提示词必须基于当前表单；先保存完整档案，避免使用数据库中的旧内容。
    const saved = await api.updateCharacterProfile(id(), editingCharacter.value.id, { ...charProfileForm })
    editingCharacter.value = saved.data.character
    const { data } = await api.generateReferencePrompt(id(), editingCharacter.value.id)
    charProfileForm.reference_prompt = data.prompt
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '参考像提示词已生成')
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '生成提示词失败')
  } finally {
    generatingPrompt.value = false
  }
}

async function generateSheetPrompt() {
  if (!editingCharacter.value || editingCharacter.value === 'new') {
    toast.show('请先保存角色后再生成四视图提示词')
    return
  }
  generatingSheetPrompt.value = true
  try {
    const { data } = await api.generateSheetPrompt(id(), editingCharacter.value.id)
    charProfileForm.sheet_prompt = data.prompt
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '四视图提示词已生成')
  } catch (e) {
    toast.show(e.response?.data?.error || '生成四视图提示词失败')
  } finally {
    generatingSheetPrompt.value = false
  }
}

// 四视图提示词单独保存：只改提示词，不把已审核档案退回草稿。
async function saveSheetPrompt() {
  if (!editingCharacter.value || editingCharacter.value === 'new') return
  busy.value = true
  try {
    const { data } = await api.saveSheetPrompt(id(), editingCharacter.value.id, charProfileForm.sheet_prompt)
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '四视图提示词已保存')
  } catch (e) {
    toast.show(e.response?.data?.error || '保存失败')
  } finally {
    busy.value = false
  }
}

async function saveCharacterProfile() {
  if (!editingCharacter.value || editingCharacter.value === 'new') {
    toast.show('请先保存角色后再编辑档案')
    return
  }
  busy.value = true
  try {
    const { data } = await api.updateCharacterProfile(id(), editingCharacter.value.id, { ...charProfileForm })
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show('角色档案已保存')
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '保存失败')
  } finally {
    busy.value = false
  }
}

async function approveCharacterProfile(note = '') {
  if (!editingCharacter.value || editingCharacter.value === 'new') return
  busy.value = true
  try {
    // 审核必须针对当前表单内容，先完整保存，避免批准数据库中的旧版本。
    const saved = await api.updateCharacterProfile(id(), editingCharacter.value.id, { ...charProfileForm })
    editingCharacter.value = saved.data.character
    const { data } = await api.approveCharacterProfile(id(), editingCharacter.value.id, note)
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '角色档案已审核通过')
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '审核失败')
  } finally {
    busy.value = false
  }
}

async function rejectCharacterProfile(reason) {
  if (!editingCharacter.value || editingCharacter.value === 'new') return
  if (!reason || !reason.trim()) {
    toast.show('请提供驳回原因')
    return
  }
  busy.value = true
  try {
    const { data } = await api.rejectCharacterProfile(id(), editingCharacter.value.id, reason)
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '角色档案已驳回')
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '操作失败')
  } finally {
    busy.value = false
  }
}

async function resetCharacterProfile() {
  if (!editingCharacter.value || editingCharacter.value === 'new') return
  busy.value = true
  try {
    const { data } = await api.resetCharacterProfile(id(), editingCharacter.value.id)
    editingCharacter.value = data.character
    const idx = characters.value.findIndex(c => c.id === data.character.id)
    if (idx !== -1) characters.value[idx] = data.character
    toast.show(data.message || '角色档案已重置为草稿')
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '操作失败')
  } finally {
    busy.value = false
  }
}

// ---------- 角色语音（预设音色 / 参考语音复刻） ----------
async function uploadVoice(ch) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'audio/*'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (!/\.(mp3|wav|m4a|aac)$/i.test(f.name)) {
      toast.show('请上传 MP3/WAV/M4A/AAC 音频（建议 10~20 秒清晰人声）')
      return
    }
    if (f.size > 10 * 1024 * 1024) {
      toast.show('参考语音不能超过 10MB')
      return
    }
    ch._voiceUploading = true
    try {
      const { data } = await api.uploadCharacterVoice(id(), ch.id, f)
      if (data.warning) toast.warning(data.warning)
      else toast.success(data.message || '参考语音已上传')
      await load()
    } catch (e) {
      toast.error(requestErrorMessage(e, '上传参考语音失败'))
    } finally {
      ch._voiceUploading = false
    }
  }
  input.click()
}
async function retryCloneVoice(ch) {
  ch._voiceUploading = true
  try {
    const { data } = await api.cloneCharacterVoice(id(), ch.id)
    toast.success(data.message || '复刻音色注册成功')
    await load()
  } catch (e) {
    toast.error(requestErrorMessage(e, '音色注册失败'))
  } finally {
    ch._voiceUploading = false
  }
}
async function clearVoice(ch) {
  if (!confirm(`确定清除「${ch.name}」的语音配置（预设音色与参考语音复刻）？`)) return
  try {
    await api.clearCharacterVoice(id(), ch.id)
    await load()
  } catch (e) {
    toast.show(e.response?.data?.error || '清除失败')
  }
}

// ---------- 道具/场景资产 ----------
function assetImageUrl(a) {
  return api.inputUrl(project.value.id, a.image)
}
function viewAssetImage(a) {
  if (a.image) {
    viewer.value = assetImageUrl(a)
    nextTick(() => viewerMask.value?.focus())
  }
}
async function genPropSheet(a) {
  try {
    const { data } = await api.generatePropSheet(id(), a.id)
    toast.show(data.message || '道具四视图任务已提交')
    await load()
  } catch (e) {
    toast.error(e.response?.data?.error || '道具四视图任务提交失败')
  }
}
// ---------- 实验：俯视调度 ----------
function topviewCacheValid(a) { return !!(a && a.image && a.topview_image && a.topview_source_image === a.image) }
async function genTopviewStructure(a, force) {
  try {
    const { data } = await api.generateTopviewStructure(id(), a.id, force)
    toast.show(data.message || '俯视结构图任务已提交')
    await load()
  } catch (e) {
    toast.error(e.response?.data?.error || '俯视结构图任务提交失败')
  }
}
function viewTopview(a) {
  if (!topviewCacheValid(a)) return
  viewer.value = api.inputUrl(project.value.id, a.topview_image)
  nextTick(() => viewerMask.value?.focus())
}
async function draftTopviewDispatch() {
  if (!blockingScene.value) return
  const sceneId = blockingScene.value.id
  topviewBusy.value = true
  blockingError.value = ''
  try {
    const { data } = await api.draftTopviewDispatch(id(), sceneId)
    if (blockingScene.value?.id !== sceneId) return
    topviewDraft.value = data.dispatch
    topviewPreviousEnd.value = data.previous_end || '无'
  } catch (e) {
    blockingError.value = e.response?.data?.error || '俯视调度推演失败'
  } finally { topviewBusy.value = false }
}
async function applyTopviewDispatch() {
  if (!blockingScene.value || !topviewDraft.value) return
  const sceneId = blockingScene.value.id
  topviewBusy.value = true
  blockingError.value = ''
  try {
    const { data } = await api.applyTopviewDispatch(id(), sceneId, topviewDraft.value)
    if (blockingScene.value?.id !== sceneId) return
    const local = scenes.value.find(x => x.id === sceneId)
    if (local) { local.blocking_json = JSON.stringify(data.blocking); local.topview_dispatch_json = JSON.stringify(data.dispatch) }
    setBlockingDraft(data.blocking)
    topviewDraft.value = null
    toast.show('俯视调度已写入人物站位的起始/结束状态')
  } catch (e) {
    blockingError.value = e.response?.data?.error || '俯视调度保存失败'
  } finally { topviewBusy.value = false }
}
function viewPropSheet(a) {
  if (a.sheet) {
    viewer.value = api.inputUrl(project.value.id, a.sheet)
    nextTick(() => viewerMask.value?.focus())
  }
}
async function allAssetImages() {
  busy.value = true
  try {
    const { data } = await api.generateAllAssetImages(id(), assetTab.value)
    toast.show(data.message || '已提交')
    refreshSoon()
  } catch (e) {
    toast.show(e.response?.data?.error || '生成失败')
  } finally {
    busy.value = false
  }
}
async function genAssetImage(a) {
  try {
    const { data } = await api.generateAssetImage(id(), a.kind, a.id)
    toast.show(data.message || 'Krea2 参考图任务已提交')
    await load()
  } catch (e) {
    toast.error(e.response?.data?.error || 'Krea2 参考图任务提交失败')
  }
}
function viewLocationPanorama(a) {
  if (!a.panorama_image) return
  panoramaView.value = { src: api.inputUrl(project.value.id, a.panorama_image), name: a.name }
  nextTick(() => panoramaMask.value?.querySelector('.pano-viewer')?.focus())
}
function closePanoramaView() {
  panoramaView.value = null
}
// 平铺的 2:1 原图仍可查看，用于核对左右接缝和两极变形。
function viewPanoramaOriginal() {
  viewer.value = panoramaView.value?.src || null
  nextTick(() => viewerMask.value?.focus())
}
// 生成的全景图在后端完成后自动拆视角，同样只进入版本列表。
async function genLocationPanorama(a) {
  try {
    const { data } = await api.generateLocationPanorama(id(), a.id)
    toast.show(data.message || '全景图任务已提交')
    await load()
  } catch (e) {
    toast.error(requestErrorMessage(e, '全景图任务提交失败'))
  }
}
// ERP 全景图拆出的视角只进入版本列表，由用户在版本弹窗里显式选用。
function splitPanorama(a) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/jpeg,image/png'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (f.size > 64 * 1024 * 1024) {
      toast.show('全景图不能超过 64MB')
      return
    }
    const raw = window.prompt('拆出几个视角？（4 / 6 / 8，沿水平方向均匀分布）', '6')
    if (raw === null) return
    a._panoSplitting = true
    try {
      const { data } = await api.splitLocationPanorama(id(), a.id, f, Number(raw.trim()) || 6)
      toast.success(data.message || '已拆出全景视角')
      await openVariants('asset_image', a.id, a.name + ' · 参考图')
    } catch (e) {
      toast.error(requestErrorMessage(e, '全景图拆视角失败'))
    } finally {
      a._panoSplitting = false
    }
  }
  input.click()
}
function uploadAssetImage(a) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/*'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) {
      toast.show('请上传 JPG/PNG/WebP 图片')
      return
    }
    if (f.size > 10 * 1024 * 1024) {
      toast.show('图片不能超过 10MB')
      return
    }
    a._uploading = true
    try {
      const { data } = await api.uploadAssetImage(id(), a.kind, a.id, f)
      // 上传结果优先于仍在运行的生成任务，先更新本地状态以免误报为 Krea2 完成。
      a.image = data.image || a.image
      a.image_task_id = ''
      a.image_error = ''
      toast.show('图片已设为参考图')
      await load()
    } catch (e) {
      toast.error(requestErrorMessage(e, '上传参考图失败'))
    } finally {
      a._uploading = false
    }
  }
  input.click()
}
async function uploadPropSheet(a) {
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/*'
  input.onchange = async () => {
    const f = input.files && input.files[0]
    if (!f) return
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) {
      toast.show('请上传 JPG/PNG/WebP 图片')
      return
    }
    if (f.size > 10 * 1024 * 1024) {
      toast.show('图片不能超过 10MB')
      return
    }
    a._sheetUploading = true
    try {
      const { data } = await api.uploadPropSheet(id(), a.id, f)
      // 上传结果优先于仍在运行的生成任务，先更新本地状态以免误报为 Krea2 完成。
      a.sheet = data.sheet || a.sheet
      a.sheet_task_id = ''
      a.sheet_error = ''
      toast.show('图片已设为道具四视图')
      await load()
    } catch (e) {
      toast.error(requestErrorMessage(e, '上传道具四视图失败'))
    } finally {
      a._sheetUploading = false
    }
  }
  input.click()
}
function openCreateAsset() {
  assetError.value = ''
  Object.assign(assetForm, { name: '', description: '', visual_type: 'normal', mega_type: 'architecture', image_engine: 'moss', visible_text: '', design_directions: '', derived_from_id: 0, derive_changes: '' })
  assetDesignKey.value++
  editingAsset.value = 'new'
}
function openEditAsset(a) {
  assetError.value = ''
  Object.assign(assetForm, { name: a.name, description: a.description, visual_type: a.visual_type || 'normal', mega_type: a.mega_type || 'architecture', image_engine: a.image_engine || 'moss', visible_text: a.visible_text || '', design_directions: a.design_directions || '', derived_from_id: a.derived_from_id || 0, derive_changes: a.derive_changes || '' })
  assetDesignKey.value++
  editingAsset.value = a
}
// 以此派生：新建同类资产，类型、文字、长期方向沿用来源，描述留空等 AI 或用户填。
function openDeriveAsset(a) {
  assetError.value = ''
  Object.assign(assetForm, { name: '', description: '', visual_type: a.visual_type || 'normal', mega_type: a.mega_type || 'architecture', image_engine: a.image_engine || 'moss', visible_text: a.visible_text || '', design_directions: a.design_directions || '', derived_from_id: a.id, derive_changes: '' })
  assetDesignKey.value++
  editingAsset.value = 'new'
}
function adoptAssetDesign({ description, changes }) {
  assetForm.description = description
  if (assetForm.derived_from_id) assetForm.derive_changes = changes.join('\n')
  toast.success('已填入描述框，确认后点「保存」')
}
async function redesignAssetDescription() {
  if (!assetForm.name.trim()) {
    assetError.value = `请先填写${assetKindLabel.value}名称，AI需要名称来识别设计对象`
    return
  }
  redesigningAsset.value = true
  assetError.value = ''
  try {
    const kind = editingAsset.value === 'new' ? assetTab.value : editingAsset.value.kind
    const { data } = await api.redesignAssetDescription(id(), kind, { name: assetForm.name.trim(), brief: assetForm.description.trim() })
    assetForm.description = data.description
    toast.success(`${kind === 'location' ? '场景' : '道具'}设定已由 AI 重新设计，请确认后保存`)
  } catch (e) {
    assetError.value = e.response?.data?.error || 'AI 重新设计失败'
  } finally {
    redesigningAsset.value = false
  }
}

function assetMegaLabel(type) { return ({ architecture: '建筑', creature: '巨兽', geological: '地质', mechanical: '机械', surreal: '超现实' }[type] || '建筑') }

async function saveAsset() {
  if (!assetForm.name.trim()) return
  busy.value = true
  try {
    if (editingAsset.value === 'new') {
      await api.createAsset(id(), assetTab.value, { ...assetForm })
    } else {
      await api.updateAsset(id(), editingAsset.value.kind, editingAsset.value.id, { ...assetForm })
    }
    editingAsset.value = null
    await load()
  } catch (e) {
    assetError.value = e.response?.data?.error || '保存失败'
  } finally {
    busy.value = false
  }
}
async function removeAsset(a) {
  if (isAssetDeleting(a.kind, a.id)) return
  const label = a.kind === 'location' ? '场景' : '道具'
  if (!confirm(`确定删除${label}「${a.name}」？资产记录及其参考图、四视图等资产将被删除；已有分镜和视频保留。`)) return
  setAssetDeleting(a.kind, a.id, true)
  try {
    await api.deleteAsset(id(), a.kind, a.id)
    await load()
    toast.success(`${label}「${a.name}」已删除`)
  } catch (e) {
    toast.error(e.response?.data?.error || `删除${label}失败`)
  } finally {
    setAssetDeleting(a.kind, a.id, false)
  }
}

// ---------- 对白配音与字幕 ----------
function dialogueSpeakerLabel(d) {
  const type=String(d?.speech_type||'').toLowerCase()
  if(type==='narration')return'旁白'
  if(type==='monologue'||type==='internal_monologue')return String(d?.character||'').trim()||'内心独白'
  return String(d?.character||'').trim()||'未指定说话人'
}
function sceneDialogues(sc) {
  return dialogues.value.filter(d => d.scene_id === sc.id)
}
function dialogueBudget(sc) {
  const minimum = estimateDialogueListDuration(sceneDialogues(sc))
  return { minimum, overflow: minimum > Number(sc.duration || 0) + 0.05 }
}
async function applyDialogueDuration(sc) {
  const duration = dialogueBudget(sc).minimum
  if (!duration || duration > shotMaxSeconds.value) return
  busy.value = true
  try {
    await api.updateScene(id(), sc.id, { title: sc.title, content: sc.content, image_prompt: sc.image_prompt, duration })
    await load()
    toast.show(`已将镜头时长调整为 ${duration.toFixed(1)} 秒`)
  } catch (e) {
    toast.error(e.response?.data?.error || '应用建议时长失败')
  } finally { busy.value = false }
}
function dubAudioUrl(d) {
  return api.dubAudioUrl(project.value.id, d.audio_file)
}
async function dubScene(sc) {
  try {
    const { data } = await api.generateSceneDub(id(), sc.id)
    toast.show(data.message || '配音已提交')
    refreshSoon()
  } catch (e) {
    toast.error(e.response?.data?.error || '配音失败')
  }
}
async function dubAll() {
  busy.value = true
  try {
    const { data } = await api.generateProjectDub(id())
    toast.show(data.message || '配音已提交')
    refreshSoon()
  } catch (e) {
    toast.error(e.response?.data?.error || '配音失败')
  } finally {
    busy.value = false
  }
}

async function replaceSceneVideoUpload(sc,event){
  const file=event.target.files?.[0];event.target.value='';if(!file)return
  if(!window.confirm(`用“${file.name}”替换场景${sc.order}的当前正式视频？原视频和历史候选会保留。`))return
  sc._videoReplacing=true
  try{const {data}=await api.uploadSceneVideo(id(),sc.id,file);toast.success(data.message||'当前Scene视频已替换');await load()}
  catch(e){toast.error(e.response?.data?.error||'上传替换视频失败')}
  finally{sc._videoReplacing=false}
}
async function replaceSceneVideoMaterial(sc){
  const materialID=Number(sceneVideoMaterialSelection[sc.id]||0);if(!materialID)return
  if(!window.confirm(`使用所选项目素材替换场景${sc.order}的当前正式视频？原视频和历史候选会保留。`))return
  sc._videoReplacing=true
  try{const {data}=await api.replaceSceneVideoFromMaterial(id(),sc.id,materialID);toast.success(data.message||'当前Scene视频已替换');sceneVideoMaterialSelection[sc.id]=0;await load()}
  catch(e){toast.error(e.response?.data?.error||'使用素材替换视频失败')}
  finally{sc._videoReplacing=false}
}

async function stopVideo(sc) {
  if (!confirm(`确定停止场景 ${sc.order} 的视频生成？已生成画面会保留，可稍后重新生成视频。`)) return
  sc._stopping = true
  try {
    await api.cancelSceneVideo(id(), sc.id)
    refreshSoon()
  } catch (e) {
    toast.show('停止失败：' + (e.response?.data?.error || e.message))
    sc._stopping = false
  }
}

async function startPipeline() {
  busy.value = true
  try {
    const { data } = await api.generateProject(id(), activeEpN.value)
    toast.show(data.message || '完整生成流程已启动')
    await load()
  } catch (e) {
    toast.show('启动完整生成失败：' + (e.response?.data?.error || e.message))
  } finally {
    busy.value = false
  }
}

async function genImage(sc) {
  sc._working = true
  try {
    await api.generateSceneImage(id(), sc.id)
    refreshSoon()
  } catch (e) {
    toast.show('生成画面失败：' + (e.response?.data?.error || e.message))
    sc._working = false
  }
}

async function uploadSceneImage(sc, event) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file || busy.value || sc._working || isVideoWorking(sc)) return
  sc._working = true
  try {
    const { data } = await api.uploadSceneImage(id(), sc.id, file)
    toast.show(data.message || '分镜图已上传')
    await load()
  } catch (e) {
    toast.show('上传分镜图失败：' + (e.response?.data?.error || e.message))
  } finally {
    sc._working = false
  }
}

async function genVideo(sc) {
  sc._working = true
  try {
    await api.generateSceneVideo(id(), sc.id)
    refreshSoon()
  } catch (e) {
    toast.show('创建视频任务失败：' + (e.response?.data?.error || e.message))
    sc._working = false
  }
}

async function allImages() {
  busy.value = true
  try {
    const { data } = await api.generateAllImages(id(), activeEpN.value)
    currentScenes.value.forEach(s => {
      if (s.status === 'pending') s._working = true
    })
    toast.show(`第${activeEpN.value}集：` + (data.message || '已提交'))
  } catch (e) {
    toast.show(e.response?.data?.error || '提交失败')
  } finally {
    busy.value = false
    refreshSoon()
  }
}

const curShotSplitScenes = computed(() => currentScenes.value.filter(sc => !episodeShotSplitSkipReason(sc)).length)
const shotSplitView = computed(() => shotSplitDetail.value ? shotSplitReport(shotSplitDetail.value, scenes.value) : null)
const shotSplitDone = computed(() => {
  const b = shotSplitDetail.value?.batch
  return b ? b.saved_items + b.skipped_items + b.failed_items : 0
})
// The batch runs on the server; the page only polls, so leaving or reloading never
// interrupts it and an open batch is picked up again when the episode is shown.
function scheduleShotSplitPoll() {
  clearTimeout(shotSplitTimer)
  if (detailDisposed || !shotSplitBatchActive(shotSplitDetail.value?.batch)) return
  shotSplitTimer = setTimeout(pollShotSplit, 3000)
}
async function pollShotSplit() {
  const batch = shotSplitDetail.value?.batch
  if (!batch || detailDisposed) return
  try {
    const { data } = await api.getShotSplitBatch(id(), batch.episode_n, batch.id)
    if (detailDisposed || shotSplitDetail.value?.batch?.id !== batch.id) return
    const before = shotSplitDetail.value.batch
    shotSplitDetail.value = data
    if (data.batch.saved_items !== before.saved_items || !shotSplitBatchActive(data.batch)) refreshSoon()
  } catch (e) { /* transient; retry on next tick */ }
  scheduleShotSplitPoll()
}
async function loadShotSplitBatch() {
  const epN = activeEpN.value
  if (!epN || detailDisposed) return
  try {
    const { data } = await api.listShotSplitBatches(id(), epN)
    if (detailDisposed || activeEpN.value !== epN) return
    const open = (data || []).find(shotSplitBatchOpen)
    if (!open) { shotSplitDetail.value = null; return }
    const detail = await api.getShotSplitBatch(id(), epN, open.id)
    if (!detailDisposed && activeEpN.value === epN) { shotSplitDetail.value = detail.data; scheduleShotSplitPoll() }
  } catch (e) { /* the entry button stays available */ }
}
async function splitEpisodeByPlot() {
  const count = curShotSplitScenes.value
  if (!count || !confirm(`将在后台逐场调用AI导演，为第${activeEpN.value}集 ${count} 个尚无Shot的场景按剧情拆镜并保存。\n已有Shot、已出片或生成中的场景会跳过；每场约需一到两次模型调用，可随时暂停或取消。是否继续？`)) return
  busy.value = true
  try {
    const { data } = await api.createShotSplitBatch(id(), activeEpN.value)
    shotSplitDetail.value = data
    scheduleShotSplitPoll()
  } catch (e) {
    toast.show(requestErrorMessage(e, '发起拆镜失败'))
  } finally {
    busy.value = false
  }
}
async function controlShotSplit(action) {
  const batch = shotSplitDetail.value?.batch
  if (!batch) return
  if (action === 'cancel' && !confirm('取消后，正在生成的那一场草稿不会保存，剩余场景不再拆镜。是否取消？')) return
  try {
    const { data } = await api.controlShotSplitBatch(id(), batch.episode_n, batch.id, action)
    shotSplitDetail.value = data
    scheduleShotSplitPoll()
    refreshSoon()
  } catch (e) {
    toast.show(requestErrorMessage(e, '操作失败'))
  }
}
watch(activeEpN, () => { clearTimeout(shotSplitTimer); shotSplitDetail.value = null; loadShotSplitBatch() })

async function allVideos() {
  busy.value = true
  try {
    const { data } = await api.generateAllVideos(id(), activeEpN.value)
    toast.show(`第${activeEpN.value}集：` + (data.message || '已提交'))
  } catch (e) {
    toast.show(e.response?.data?.error || '提交失败')
  } finally {
    busy.value = false
    refreshSoon()
  }
}

async function removeProject() {
  if (!confirm(`确定删除项目「${project.value.title}」？项目数据及项目目录中的生成文件将被删除，此操作不可恢复。`)) return
  try {
    await api.deleteProject(id())
    router.push('/projects')
  } catch (e) {
    toast.error('删除项目失败：' + (e.response?.data?.error || e.message || '未知错误'))
  }
}

// ---------- Scene 导演工作台 ----------

function parseDialogueAnalysis(sc) { try { return JSON.parse(sc?.dialogue_analysis_json || '') } catch { return null } }
function setDialogueAnalysis(value = {}) { dialogueAnalysis.items = Array.isArray(value.items) ? value.items.map(item => ({ ...item, excluded: Boolean(item.excluded) })) : []; dialogueAnalysis.source = value.source || ''; dialogueAnalysis.content_hash = value.content_hash || '' }
function openDialogueAnalysis(sc) { dialogueAnalysisScene.value = sc; dialogueAnalysisWarning.value = ''; setDialogueAnalysis(parseDialogueAnalysis(sc) || {}) }
function setDialogueExcluded(item, excluded) { setDialogueItemExcluded(item, excluded) }
async function analyzeDialogue() { if (!dialogueAnalysisScene.value) return; const sid = dialogueAnalysisScene.value.id; const exclusions = snapshotDialogueExclusions(dialogueAnalysis.items); dialogueAnalysisBusy.value = true; dialogueAnalysisWarning.value = ''; try { const { data } = await api.analyzeSceneDialogue(id(), sid); if (dialogueAnalysisScene.value?.id !== sid) return; setDialogueAnalysis(data.analysis); dialogueAnalysis.items = overlayDialogueExclusions(dialogueAnalysis.items, exclusions); dialogueAnalysisWarning.value = data.warning || '' } catch (e) { if (dialogueAnalysisScene.value?.id === sid) dialogueAnalysisWarning.value = e.response?.data?.error || '对白分析失败' } finally { if (dialogueAnalysisScene.value?.id === sid) dialogueAnalysisBusy.value = false } }
async function applyDialogueAnalysis(updateVideoPrompt = false) { if (!dialogueAnalysisScene.value) return; const sid = dialogueAnalysisScene.value.id; dialogueAnalysisBusy.value = true; try { const { data } = await api.applySceneDialogue(id(), sid, { items: dialogueAnalysis.items, source: 'ai_reviewed', content_hash: dialogueAnalysis.content_hash }); if (dialogueAnalysisScene.value?.id !== sid) return; const warnings = data.warnings || []; dialogueAnalysisScene.value = null; await load(); if (updateVideoPrompt) { const scene = scenes.value.find(item => item.id === sid); if (scene) { await viewVideoPrompt(scene); await regenerateVideoPrompt() } } else toast.success(`已应用 ${data.applied} 条对白${warnings.length ? `；${warnings.join('；')}` : ''}`) } catch (e) { if (dialogueAnalysisScene.value?.id === sid) dialogueAnalysisWarning.value = e.response?.data?.error || '应用对白失败'; else toast.error(e.response?.data?.error || '更新视频提示词失败') } finally { dialogueAnalysisBusy.value = false } }

function parseBlocking(sc) { try { return JSON.parse(sc?.blocking_json || '') } catch { return null } }
function blockingSummary(sc) { const value = parseBlocking(sc); return value?.summary || (sc?.blocking_json ? '已保存站位' : '未设置') }
function setBlockingDraft(value = {}) { blockingDraft.schema_version = 2; blockingDraft.source_content_hash = value.source_content_hash || ''; blockingDraft.factsText = Array.isArray(value.facts) ? value.facts.join('\n') : ''; blockingDraft.suggestionsText = Array.isArray(value.suggestions) ? value.suggestions.join('\n') : ''; blockingDraft.characters = Array.isArray(value.characters) ? value.characters.map(character => ({ name: '', position: '', facing: '', gaze: '', visibility: '', ...character })) : []; blockingDraft.relations = Array.isArray(value.relations) ? value.relations.slice(0,40).map(relation => ({ id:'', kind:'interpersonal', subject:'', reference:'', relation:'', start:'', end:'', functional_end:'', trajectory:'', source:'suggestion', ...relation, evidenceText:Array.isArray(relation.evidence)?relation.evidence.join('\n'):'' })) : []; blockingDraft.camera = value.camera || ''; blockingDraft.start = value.start || ''; blockingDraft.end = value.end || ''; blockingDraft.summary = value.summary || '' }
function blockingPayload() { const lines = text => text.split(/\r?\n/).map(line => line.trim()).filter(Boolean); return { schema_version: 2, source_content_hash: blockingDraft.source_content_hash, facts: lines(blockingDraft.factsText), suggestions: lines(blockingDraft.suggestionsText), characters: blockingDraft.characters.map(character => ({ ...character })), relations: blockingDraft.relations.slice(0,40).map(({evidenceText,...relation})=>({...relation,evidence:lines(evidenceText||'')})), camera: blockingDraft.camera, start: blockingDraft.start, end: blockingDraft.end, summary: blockingDraft.summary } }
function openBlocking(sc) { showScenePrevis.value = false; blockingEpoch++; blockingScene.value = sc; blockingBusy.value = false; blockingError.value = ''; topviewDraft.value = null; topviewPreviousEnd.value = ''; Object.assign(blockingPromptPreview,{kind:'',prompt:'',blockingHash:''}); const value=parseBlocking(sc)||{}; if(!value.source_content_hash&&sc.blocking_content_hash)value.source_content_hash=sc.blocking_content_hash; setBlockingDraft(value); loadEndState() }
function requestCloseBlocking(){ if(showScenePrevis.value&&!window.confirm('3D预演可能有未保存修改，确定关闭人物站位窗口？'))return; closeBlocking() }
function closeBlocking(){ blockingEpoch++; showScenePrevis.value=false; blockingScene.value=null; blockingBusy.value=false }
function applyEndStateView(data) {
  const state = data?.state || {}
  endState.characters = Object.entries(state.characters || {}).map(([name, c]) => ({ name, posture: '', face: '', holding: '', emotion: '', injury: '', ...c }))
  endState.props = Object.entries(state.props || {}).map(([name, value]) => ({ name, state: value }))
  endState.stale = !!data?.stale
  endState.skillReady = !!data?.skill_ready
  endState.extractedBy = data?.record?.extracted_by || ''
}
function endStatePayload() {
  const characters = {}
  for (const c of endState.characters) {
    const name = (c.name || '').trim()
    if (name) characters[name] = { posture: c.posture || '', face: c.face || '', holding: c.holding || '', emotion: c.emotion || '', injury: c.injury || '' }
  }
  const props = {}
  for (const p of endState.props) {
    const name = (p.name || '').trim()
    if (name && (p.state || '').trim()) props[name] = p.state.trim()
  }
  return { characters, props }
}
// Every end-state request re-checks the open Scene so a slow reply never lands in another Scene's form.
async function runEndState(request, fallback) {
  const sceneId = blockingScene.value?.id
  if (!sceneId) return
  endStateBusy.value = true
  endStateError.value = ''
  try {
    const { data } = await request(id(), sceneId)
    if (blockingScene.value?.id === sceneId) applyEndStateView(data)
  } catch (e) {
    if (blockingScene.value?.id === sceneId) endStateError.value = requestErrorMessage(e, fallback)
  } finally {
    if (blockingScene.value?.id === sceneId) endStateBusy.value = false
  }
}
function loadEndState() { applyEndStateView(null); return runEndState(api.getSceneEndState, '读取结尾状态失败') }
function extractEndState() { return runEndState(api.extractSceneEndState, 'AI提取结尾状态失败') }
function saveEndState() { const payload = endStatePayload(); return runEndState((pid, sid) => api.saveSceneEndState(pid, sid, payload), '保存结尾状态失败') }
function addBlockingCharacter() { blockingDraft.characters.push({ name: '', position: '', facing: '', gaze: '', visibility: '' }) }
function removeBlockingCharacter(index) { blockingDraft.characters.splice(index, 1) }
function addBlockingRelation(){ if(blockingDraft.relations.length<40)blockingDraft.relations.push({id:'',kind:'interpersonal',source:'suggestion',subject:'',reference:'',relation:'',functional_end:'',start:'',end:'',trajectory:'',evidenceText:''}) }
function removeBlockingRelation(index){ blockingDraft.relations.splice(index,1) }
async function analyzeBlocking() { if (!blockingScene.value) return; const epoch = ++blockingEpoch; const projectId = id(); const sceneId = blockingScene.value.id; const source={content:blockingScene.value.content||'',image_file:blockingScene.value.image_file||'',blocking_json:blockingScene.value.blocking_json||''}; blockingBusy.value=true; blockingError.value=''; try { const {data}=await api.analyzeSceneBlocking(projectId, sceneId); if (blockingScene.value?.id !== sceneId) return; if (epoch !== blockingEpoch || id() !== projectId) return; if(source.content!==(blockingScene.value.content||'')||source.image_file!==(blockingScene.value.image_file||'')||source.blocking_json!==(blockingScene.value.blocking_json||'')){blockingError.value='分析来源已过期，请重新分析';return} setBlockingDraft(data.blocking) } catch(e) { if (epoch === blockingEpoch && id() === projectId && blockingScene.value?.id === sceneId) blockingError.value=e.response?.data?.error||'AI站位分析失败' } finally { if (epoch === blockingEpoch && blockingScene.value?.id === sceneId) blockingBusy.value=false } }
async function inheritBlocking() { if (!blockingScene.value) return; const epoch = ++blockingEpoch; const projectId = id(); const sceneId = blockingScene.value.id; const source={content:blockingScene.value.content||'',image_file:blockingScene.value.image_file||'',blocking_json:blockingScene.value.blocking_json||''}; blockingBusy.value=true; blockingError.value=''; try { const {data}=await api.inheritSceneBlocking(projectId, sceneId); if (blockingScene.value?.id !== sceneId) return; if (epoch !== blockingEpoch || id() !== projectId) return; if(source.content!==(blockingScene.value.content||'')||source.image_file!==(blockingScene.value.image_file||'')||source.blocking_json!==(blockingScene.value.blocking_json||'')){blockingError.value='继承来源已过期，请重试';return} setBlockingDraft(data.blocking) } catch(e) { if (epoch === blockingEpoch && id() === projectId && blockingScene.value?.id === sceneId) blockingError.value=e.response?.data?.error||'继承上一镜失败' } finally { if (epoch === blockingEpoch && blockingScene.value?.id === sceneId) blockingBusy.value=false } }
async function saveBlocking() { if (!blockingScene.value) return; const epoch=++blockingEpoch; const projectId=id(); const sceneId=blockingScene.value.id; const value=blockingPayload(); blockingBusy.value=true; blockingError.value=''; try { const {data}=await api.saveSceneBlocking(projectId,sceneId,value); if (blockingScene.value?.id !== sceneId) return; if (epoch !== blockingEpoch || id() !== projectId) return; const local=scenes.value.find(x=>x.id===sceneId); if(local){local.blocking_json=JSON.stringify(data.blocking);local.prompt_stale=true;local.blocking_image_applied=false;local.blocking_video_applied=false} Object.assign(blockingPromptPreview,{kind:'',prompt:'',blockingHash:''}); toast.success('人物站位已保存，可按此站位更新提示词') } catch(e) { if (epoch === blockingEpoch && id() === projectId && blockingScene.value?.id === sceneId) blockingError.value=e.response?.data?.error||'保存站位失败' } finally { if (epoch === blockingEpoch && blockingScene.value?.id === sceneId) blockingBusy.value=false } }
async function previewBlockingPrompt(kind) { if(!blockingScene.value)return; const sceneId=blockingScene.value.id; blockingBusy.value=true; blockingError.value=''; try { const {data}=await api.previewSceneBlockingPrompt(id(),sceneId,kind); if(blockingScene.value?.id!==sceneId)return; Object.assign(blockingPromptPreview,{kind,prompt:data.prompt,blockingHash:data.blocking_hash}) } catch(e){ if(blockingScene.value?.id===sceneId)blockingError.value=e.response?.data?.error||'提示词预览失败' } finally { if(blockingScene.value?.id===sceneId)blockingBusy.value=false } }
async function applyBlockingPrompt() { if(!blockingScene.value||!blockingPromptPreview.kind)return; const sceneId=blockingScene.value.id, kind=blockingPromptPreview.kind; blockingBusy.value=true; blockingError.value=''; try { const {data}=await api.applySceneBlockingPrompt(id(),sceneId,kind,{prompt:blockingPromptPreview.prompt,blocking_hash:blockingPromptPreview.blockingHash}); if(blockingScene.value?.id!==sceneId)return; const local=scenes.value.find(x=>x.id===sceneId); if(local){ if(kind==='image'){local.image_prompt=blockingPromptPreview.prompt;local.blocking_image_applied=!!data.applied}else{local.video_full_prompt=blockingPromptPreview.prompt;local.video_prompt=data.action_prompt;local.blocking_video_applied=!!data.applied;local.prompt_stale=false;if(data.source_hash){local.video_exec_source_hash=data.source_hash;local.video_exec_confirmed_hash=data.exec_hash;local.video_exec_confirmed_at=data.confirmed_at}} } Object.assign(blockingPromptPreview,{kind:'',prompt:'',blockingHash:''}); if(data.warning)toast.warning(data.warning);else toast.success(kind==='video'?'完整视频执行稿已确认保存，未启动生成任务':'提示词已确认保存，未启动生成任务') } catch(e){ if(blockingScene.value?.id===sceneId)blockingError.value=e.response?.data?.error||'应用提示词失败' } finally { if(blockingScene.value?.id===sceneId)blockingBusy.value=false } }

function setSceneWorkspaceStep(step) {
  if (!['scene', 'director', 'media'].includes(step)) return
  sceneWorkspaceStep.value = step
  if (editingScene.value) router.replace({ query: { ...route.query, episode: String(editingScene.value.episode_n || activeEpN.value), scene_page: String(scenePage.value), scene: String(editingScene.value.id), panel: 'director', step } })
}
function closeSceneWorkspace(force = false) {
  const mayHaveDirectorDraft = sceneWorkspaceStep.value === 'director'
  if (!force && (sceneWorkspaceDirty.value || mayHaveDirectorDraft) && !window.confirm('Scene导演工作台可能有未保存内容，确认关闭并保留本地草稿供下次恢复？')) return false
  closeStoryPreview()
  sceneWorkspaceBaseline.value = ''
  editingScene.value = null
  const query = { ...route.query, episode: String(activeEpN.value), scene_page: String(scenePage.value) }
  delete query.scene
  delete query.panel
  delete query.step
  router.replace({ query })
  return true
}
async function refreshSceneWorkspace() {
  const sceneId = editingScene.value?.id
  await load()
  if (sceneId) editingScene.value = scenes.value.find(scene => scene.id === sceneId) || null
}
async function handleWorkspaceMaterialized(firstSceneId) {
  await load()
  const target = scenes.value.find(scene => scene.id === firstSceneId)
  if (!target) return closeSceneWorkspace(true)
  activeEpN.value = target.episode_n || activeEpN.value
  const index = currentScenes.value.findIndex(scene => scene.id === target.id)
  if (index >= 0) goToScenePage(Math.floor(index / scenePageSize) + 1)
  await openEditScene(target, 'media')
}
async function saveSceneAndContinueDirector() {
  const sceneId = editingScene.value?.id
  if (!(await saveScene(false)) || editingScene.value?.id !== sceneId) return
  setSceneWorkspaceStep('director')
}
async function workspaceGenerateImage() {
  if (!editingScene.value) return
  const sceneId = editingScene.value.id
  await genImage(editingScene.value)
  await load()
  editingScene.value = scenes.value.find(scene => scene.id === sceneId) || editingScene.value
}
function openWorkspaceContinuity() {
  if (!editingScene.value) return
  openContinuity(editingScene.value)
}
async function openWorkspaceVideoPrompt() {
  if (!editingScene.value) return
  await viewVideoPrompt(editingScene.value)
}
async function openNextSceneWorkspace() {
  if (!editingScene.value) return
  const index = currentScenes.value.findIndex(scene => scene.id === editingScene.value.id)
  const next = index >= 0 ? currentScenes.value[index + 1] : null
  if (!next) return toast.info('当前已经是本集最后一个 Scene')
  goToScenePage(Math.floor((index + 1) / scenePageSize) + 1)
  await openEditScene(next, 'scene')
}

async function openEditScene(sc, step = 'scene') {
  sceneReferenceSearch.value = ''
  sceneWorkspaceStep.value = ['scene', 'director', 'media'].includes(step) ? step : 'scene'
  router.replace({ query: { ...route.query, episode: String(sc.episode_n || activeEpN.value), scene_page: String(scenePage.value), scene: String(sc.id), panel: 'director', step: sceneWorkspaceStep.value } })
  sceneError.value = ''
  sceneExpandRequirements.value = ''
  sceneExpandPreview.value = null
  closeStoryPreview()
  editingScene.value = sc
  sceneFrameChoice.role = sc.storyboard_video_role || 'keyframe'
  sceneFrameChoice.time = sc.storyboard_video_time == null ? '' : String(sc.storyboard_video_time)
  Object.assign(sceneForm, {
    title: sc.title, content: sc.content, duration: Number(sc.duration) || 5, scene_mode: sc.scene_mode || '', image_prompt: sc.image_prompt, video_prompt: sc.video_prompt || '',
    visible_characters: sc.character_roles_set ? (sc.visible_characters || '') : (sc.characters || ''),
    voice_characters: sc.voice_characters || '', mentioned_characters: sc.mentioned_characters || '',
    image_engine: sc.image_engine || 'minimax_h3', visual_type: sc.visual_type || 'normal', mega_type: sc.mega_type || 'architecture'
  })
  sceneReferenceCandidates.value = []
  selectedSceneReferences.value = []
  invalidSceneReferences.value = []
  sceneReferencesBaseline.value = null
  sceneStoryboardBindings.value = []
  sceneBindingsSelection.value = null
  sceneOutfitOptions.value = {}
  selectedSceneOutfits.value = {}
  sceneOutfitsBaseline.value = null
  try {
    const sceneChars = sceneCharactersForOutfits(sc)
    const [{ data }, { data: videoPrompt }, { data: assigned }, outfitLists] = await Promise.all([
      api.sceneReferences(id(), sc.id),
      api.sceneVideoPrompt(id(), sc.id),
      api.sceneOutfits(id(), sc.id),
      Promise.all(sceneChars.map(ch => api.characterOutfits(id(), ch.id).then(r=>({cid:ch.id,rows:r.data||[]}))))
    ])
    sceneReferenceCandidates.value = data.candidates || []
    sceneStoryboardBindings.value = data.storyboard_bindings || []
    selectedSceneReferences.value = (data.references || []).map(x => ({ ...x }))
    sceneBindingsSelection.value = canonicalSceneReferences(selectedSceneReferences.value)
    invalidSceneReferences.value = (data.invalid_references || []).map(x => ({ ...x }))
    // Keep invalid historical rows in the baseline only. The next explicit save compares
    // against the valid editable list and removes those unusable rows transactionally.
    sceneReferencesBaseline.value = canonicalSceneReferences([...selectedSceneReferences.value, ...invalidSceneReferences.value])
    if (invalidSceneReferences.value.length) {
      const keys = invalidSceneReferences.value.map(reference => `${reference.source_type}:${reference.source_id}:${reference.variant}`).join('、')
      toast.info(`已隔离${invalidSceneReferences.value.length}条失效旧参考图（${keys}），不会再阻止修改；请从当前参考图库重新选择后保存`)
    }
    sceneOutfitOptions.value = Object.fromEntries(outfitLists.map(x=>[x.cid,x.rows]))
    selectedSceneOutfits.value = Object.fromEntries((assigned||[]).map(x=>[x.character_id,x.outfit_id]))
    sceneOutfitsBaseline.value = canonicalSceneOutfits(selectedSceneOutfits.value)
    sceneForm.video_prompt = videoPrompt.prompt || ''
  } catch (e) {
    sceneError.value = e.response?.data?.error || '加载参考图库失败'
  }
  await nextTick()
  sceneWorkspaceBaseline.value = sceneWorkspaceState()
}

function sceneCharactersForOutfits(sc=editingScene.value) { const source=sc?.character_roles_set?(sc?.visible_characters||''):(sc?.characters||sc?.visible_characters||'');const names=String(source).split(/[，,、;；\n]/).map(x=>x.trim()).filter(Boolean);return characters.value.filter(ch=>names.includes(ch.name)) }
function canonicalSceneReferences(references) {
  return JSON.stringify((references || []).map(ref => ({
    source_type: String(ref.source_type || ''), source_id: Number(ref.source_id), variant: String(ref.variant || ''),
    asset_variant_id: Number(ref.asset_variant_id || 0), use_krea2: Boolean(ref.use_krea2), use_h3: Boolean(ref.use_h3), bind_character: String(ref.bind_character || ''),
    binding_version: Number(ref.binding_version || 0), bound_file: String(ref.bound_file || ''), bound_sha256: String(ref.bound_sha256 || '')
  })))
}
function sceneOutfitAssignments(outfits) {
  return Object.entries(outfits || {}).filter(([, oid]) => Number(oid) > 0)
    .map(([cid, oid]) => ({ character_id: Number(cid), outfit_id: Number(oid) }))
    .sort((a, b) => a.character_id - b.character_id || a.outfit_id - b.outfit_id)
}
function canonicalSceneOutfits(outfits) { return JSON.stringify(sceneOutfitAssignments(outfits)) }
function referenceKey(ref) { const base = `${ref.source_type}:${ref.source_id}:${ref.variant}`; return Number(ref.asset_variant_id || 0) ? `${base}:${Number(ref.asset_variant_id)}` : base }
function referenceIndex(ref) { const key = referenceKey(ref); return selectedSceneReferences.value.findIndex(x => referenceKey(x) === key) }
function toggleSceneReference(ref) { const i = referenceIndex(ref); if (i >= 0) selectedSceneReferences.value.splice(i, 1); else selectedSceneReferences.value.push({ source_type: ref.source_type, source_id: ref.source_id, variant: ref.variant, asset_variant_id: Number(ref.asset_variant_id || 0), use_krea2: true, use_h3: true, bind_character: '' }) }
// 遮脸只刷新候选缩略图，不覆盖尚未保存的参考图勾选与排序。
async function onFaceCoverChanged(message) {
  faceCoverTarget.value = null
  toast.success(message)
  if (!editingScene.value) return
  try {
    const { data } = await api.sceneReferences(id(), editingScene.value.id)
    sceneReferenceCandidates.value = data.candidates || []
  } catch (e) {
    sceneError.value = e.response?.data?.error || '刷新参考图库失败'
  }
}
function insertSceneImageTag(tag) { return sceneImagePromptInput.value?.insert(tag) }
function insertVideoMasterTag(tag) { return videoMasterZHInput.value?.insert(tag) }
function moveReference(index, delta) { const target = index + delta; if (target < 0 || target >= selectedSceneReferences.value.length) return; const [item] = selectedSceneReferences.value.splice(index, 1); selectedSceneReferences.value.splice(target, 0, item) }

function closeStoryPreview() {
  if (storyApplyBusy.value) return
  ++storyRequestEpoch
  storyPreview.value = null
  storyPreviewBusy.value = false
  storyApplyBusy.value = false
  storyPreviewError.value = ''
}
async function previewIntegratedStory() {
  if (savingScene.value || storyApplyBusy.value || !editingScene.value || !sceneForm.content.trim()) return
  const projectId = String(id()), sceneId = editingScene.value.id, epoch = ++storyRequestEpoch
  const sourceContent = sceneForm.content
  storyPreviewBusy.value = true
  storyPreviewError.value = ''
  try {
    const { data } = await api.previewSceneStory(projectId, sceneId, { content: sourceContent })
    if (epoch !== storyRequestEpoch || String(id()) !== projectId || editingScene.value?.id !== sceneId) return
    storyPreview.value = { content: data.content || '', dialogues: (data.dialogues || []).map(item => ({ ...item })), source_hash: data.source_hash || '', warnings: data.warnings || [], persisted: false, projectId, sceneId, sourceContent }
  } catch (e) {
    if (epoch === storyRequestEpoch && String(id()) === projectId && editingScene.value?.id === sceneId) storyPreviewError.value = e.response?.data?.error || '故事与对白预览失败'
  } finally {
    if (epoch === storyRequestEpoch) storyPreviewBusy.value = false
  }
}
async function applyIntegratedStory() {
  if (savingScene.value || storyApplyBusy.value) return
  const preview = storyPreview.value
  if (!preview || !editingScene.value || preview.sceneId !== editingScene.value.id || preview.projectId !== String(id())) return
  if (sceneForm.content !== preview.sourceContent && !window.confirm('场景正文在预览期间已有修改。确认仍用此预览覆盖当前正文并保存吗？')) return
  if (!window.confirm('确认将当前预览故事与对白直接保存到服务器？现有图片、视频、参考图等媒体不会被覆盖。')) return
  const epoch = ++storyRequestEpoch, sceneId = preview.sceneId, projectId = preview.projectId
  storyApplyBusy.value = true
  storyPreviewError.value = ''
  try {
    const { data } = await api.applySceneStory(projectId, sceneId, { content: preview.content, dialogues: preview.dialogues.map(({ id, speaker, speech_type, text }) => ({ id, speaker, speech_type, text })), source_hash: preview.source_hash })
    if (epoch !== storyRequestEpoch || String(id()) !== projectId || editingScene.value?.id !== sceneId) return
    const content = data?.content ?? preview.content
    const sceneIndex = scenes.value.findIndex(scene => scene.id === sceneId)
    if (sceneIndex >= 0) scenes.value.splice(sceneIndex, 1, { ...scenes.value[sceneIndex], content, prompt_stale: true })
    editingScene.value = sceneIndex >= 0 ? scenes.value[sceneIndex] : { ...editingScene.value, content, prompt_stale: true }
    const savedDialogueById = new Map((data?.dialogues || []).map(item => [item.id, item]))
    dialogues.value = dialogues.value.map(item => {
      const saved = savedDialogueById.get(item.id)
      return saved && item.scene_id === sceneId ? { ...item, character: saved.speaker, speech_type: saved.speech_type, source: 'ai_reviewed' } : item
    })
    sceneForm.content = content
    await nextTick()
    if (epoch === storyRequestEpoch && editingScene.value?.id === sceneId) sceneShotDirector.value?.syncAuthoritativeSceneContent(content)
    storyPreview.value = null
    if (data?.warnings?.length) data.warnings.forEach(warning => toast.warning(warning))
    toast.success('故事与对白已保存，现有媒体与其他场景编辑未改动')
  } catch (e) {
    if (epoch === storyRequestEpoch && String(id()) === projectId && editingScene.value?.id === sceneId) storyPreviewError.value = e.response?.data?.error || '应用故事与对白失败'
  } finally {
    if (epoch === storyRequestEpoch) storyApplyBusy.value = false
  }
}

async function expandSceneContent() {
  if (!editingScene.value || !sceneForm.content.trim()) return
  const sceneId = editingScene.value.id
  const sourceContent = sceneForm.content
  expandingSceneContent.value = true
  sceneError.value = ''
  sceneExpandPreview.value = null
  try {
    const { data } = await api.expandSceneContent(id(), sceneId, { content: sceneForm.content, requirements: sceneExpandRequirements.value })
    if (editingScene.value?.id !== sceneId) return
    sceneExpandPreview.value = { content: data.content || '', director_note: data.director_note || '', sceneId, sourceContent }
  } catch (e) {
    if (editingScene.value?.id === sceneId) sceneError.value = e.response?.data?.error || 'AI 导演扩写失败'
  } finally {
    expandingSceneContent.value = false
  }
}
function applyExpandedSceneContent() {
  if (!sceneExpandPreview.value?.content || editingScene.value?.id !== sceneExpandPreview.value.sceneId) return false
  if (sceneForm.content !== sceneExpandPreview.value.sourceContent && !window.confirm('正文在扩写期间已有修改，是否用当前预览替换？')) return false
  sceneForm.content = sceneExpandPreview.value.content
  sceneExpandPreview.value = null
  toast.success('已应用到未保存正文，请确认并点击保存')
  return true
}
async function applyAndOpenSceneDirector() {
  if (!editingScene.value || !applyExpandedSceneContent()) return
  await saveSceneAndContinueDirector()
}

// 后端按已保存的分镜图用途决定定格哪一刻，所以先把用户选择的首帧/关键帧/尾帧保存下来再生成。
async function saveSceneFrameChoice() {
  const sc = editingScene.value
  const time = sceneFrameChoice.role === 'keyframe' && sceneFrameChoice.time !== '' && sceneFrameChoice.time != null ? Number(sceneFrameChoice.time) : null
  const savedTime = sc.storyboard_video_time == null ? null : Number(sc.storyboard_video_time)
  if ((sc.storyboard_video_role || 'keyframe') === sceneFrameChoice.role && savedTime === time) return
  const { data } = await api.updateSceneStoryboardVideoRole(id(), sc.id, { storyboard_video_role: sceneFrameChoice.role, storyboard_video_time: time, expected_updated_at: sc.updated_at })
  const frameFields = {}
  for (const key of ['storyboard_video_role', 'storyboard_video_time', 'updated_at', 'prompt_stale']) frameFields[key] = data[key]
  const local = scenes.value.find(scene => scene.id === sc.id)
  if (local) Object.assign(local, frameFields)
  if (editingScene.value?.id === sc.id && editingScene.value !== local) Object.assign(editingScene.value, frameFields)
}

async function redesignScenePrompt() {
  if (!editingScene.value || !sceneForm.content.trim()) return
  redesigningScenePrompt.value = true
  sceneError.value = ''
  try {
    // 仅把当前选择作为 AI 预览上下文，不改动保存时用于判断用户修改的基线。
    const outfitAssignments = Object.entries(selectedSceneOutfits.value)
      .filter(([, oid]) => Number(oid) > 0)
      .map(([cid, oid]) => ({ character_id: Number(cid), outfit_id: Number(oid) }))
      .sort((a, b) => a.character_id - b.character_id || a.outfit_id - b.outfit_id)
    const sentSelection = canonicalSceneReferences(selectedSceneReferences.value)
    await saveSceneFrameChoice()
    const { data } = await api.redesignScenePrompt(id(), editingScene.value.id, { brief: sceneForm.content.trim(), image_engine: sceneForm.image_engine, outfits: outfitAssignments, references: selectedSceneReferences.value })
    sceneForm.image_prompt = data.prompt
    if (data.storyboard_bindings) { sceneStoryboardBindings.value = data.storyboard_bindings; sceneBindingsSelection.value = sentSelection }
    toast.success('场景画面提示词已由 AI 重新设计，请确认后保存')
  } catch (e) {
    sceneError.value = e.response?.data?.error || 'AI 重新设计失败'
  } finally {
    redesigningScenePrompt.value = false
  }
}

async function saveScene(close = true) {
  if (savingScene.value || storyApplyBusy.value || !editingScene.value) return false
  const sceneId = editingScene.value.id
  const originalScene = { ...editingScene.value }
  const payload = {
    title: sceneForm.title, content: sceneForm.content, duration: Number(sceneForm.duration),
    image_prompt: sceneForm.image_prompt, image_engine: sceneForm.image_engine, scene_mode: sceneForm.scene_mode,
    video_prompt: sceneForm.video_prompt, visible_characters: sceneForm.visible_characters,
    voice_characters: sceneForm.voice_characters, mentioned_characters: sceneForm.mentioned_characters,
    visual_type: sceneForm.visual_type, mega_type: sceneForm.mega_type
  }
  const references = selectedSceneReferences.value.map(reference => ({ ...reference }))
  const outfits = sceneOutfitAssignments({ ...selectedSceneOutfits.value })
  const referencesSnapshot = canonicalSceneReferences(references)
  const outfitsSnapshot = JSON.stringify(outfits)
  const referencesBaseline = sceneReferencesBaseline.value
  let boundReferencesSnapshot = null
  const outfitsBaseline = sceneOutfitsBaseline.value
  savingScene.value = true
  ++loadRequestEpoch // Any project response started before this save is stale.
  sceneError.value = ''
  try {
    const { data } = await api.updateScene(id(), sceneId, payload)
    if (referencesBaseline !== null && referencesSnapshot !== referencesBaseline) {
      const { data: boundData } = await api.updateSceneReferences(id(), sceneId, references)
      if (editingScene.value?.id === sceneId && canonicalSceneReferences(selectedSceneReferences.value) === referencesSnapshot && Array.isArray(boundData?.references)) {
        selectedSceneReferences.value = boundData.references.map(ref => ({ ...ref }))
        boundReferencesSnapshot = canonicalSceneReferences(selectedSceneReferences.value)
        sceneReferencesBaseline.value = boundReferencesSnapshot
        sceneBindingsSelection.value = boundReferencesSnapshot
        invalidSceneReferences.value = []
      }
      // 编号随已保存的参考图变化；刷新失败只影响显示，不影响保存结果。
      api.sceneReferences(id(), sceneId).then(({ data }) => { if (editingScene.value?.id === sceneId) { sceneStoryboardBindings.value = data.storyboard_bindings || []; sceneBindingsSelection.value = canonicalSceneReferences(data.references || references) } }).catch(() => {})
    }
    if (outfitsBaseline !== null && outfitsSnapshot !== outfitsBaseline) await api.updateSceneOutfits(id(), sceneId, outfits)
    const responseScene = data?.scene || (data?.id === sceneId ? data : null)
    const savedScene = { ...originalScene, ...payload, ...(responseScene || {}) }
    const sceneIndex = scenes.value.findIndex(scene => scene.id === sceneId)
    if (sceneIndex >= 0) scenes.value.splice(sceneIndex, 1, { ...scenes.value[sceneIndex], ...savedScene })
    if (editingScene.value?.id === sceneId) {
      editingScene.value = sceneIndex >= 0 ? scenes.value[sceneIndex] : savedScene
      if (!close) {
        if (referencesBaseline !== null) sceneReferencesBaseline.value = referencesSnapshot
        if (boundReferencesSnapshot !== null) sceneReferencesBaseline.value = boundReferencesSnapshot
        if (outfitsBaseline !== null) sceneOutfitsBaseline.value = outfitsSnapshot
      }
      await nextTick()
      sceneWorkspaceBaseline.value = sceneWorkspaceState()
      sceneShotDirector.value?.syncAuthoritativeSceneContent(payload.content)
      if (close) closeSceneWorkspace(true)
    }
    if (payload.image_prompt !== originalScene.image_prompt) toast.show('画面提示词已修改；现有分镜图已保留，请自行决定是否重新生成')
    return true
  } catch (e) {
    sceneError.value = e.response?.data?.error || '保存失败'
    return false
  } finally {
    savingScene.value = false
  }
}

function aspectLabel(a) {
  return { '16:9': '横屏 16:9', '9:16': '竖屏 9:16', '1:1': '方形 1:1' }[a] || a || '横屏 16:9'
}
function openEditProject() {
  projectError.value = ''
  editingProject.value = true
  Object.assign(projectForm, {
    title: project.value.title,
    genre: project.value.genre,
    style: project.value.style,
    synopsis: project.value.synopsis,
    audience: project.value.audience || '',
    tone: project.value.tone || '',
    ending: project.value.ending || '',
    episodes: project.value.episodes || 0,
    aspect_ratio: project.value.aspect_ratio || '16:9',
    narrator_voice_gender: project.value.narrator_voice_gender || '',
    narrator_voice_description: project.value.narrator_voice_description || '',
    body_proportion: project.value.body_proportion || ''
  })
}

async function saveProject() {
  savingProject.value = true
  projectError.value = ''
  try {
    const { body_proportion: bodyProportion, ...fields } = projectForm
    const proportionChanged = bodyProportion !== (project.value.body_proportion || '')
    const { data } = await api.updateProject(id(), fields)
    if (proportionChanged) {
      await api.updateProjectBodyProportion(id(), bodyProportion)
      data.body_proportion = bodyProportion
    }
    project.value = data
    editingProject.value = false
  } catch (e) {
    projectError.value = e.response?.data?.error || '保存失败'
  } finally {
    savingProject.value = false
  }
}

// ---------- 实时刷新 ----------

watch(
  () => store.lastEvent,
  (t) => {
    if (!t || detailDisposed) return
    const belongsToProject = Number(t.project_id) === Number(id()) || scenes.value.some(s => s.video_task_id === t.task_id || s.image_task_id === t.task_id) || characters.value.some(ch => ch.portrait_task_id === t.task_id || ch.sheet_task_id === t.task_id) || assets.value.some(asset => asset.image_task_id === t.task_id || asset.sheet_task_id === t.task_id)
    if (!belongsToProject) return
    if (scenes.value.some(s => s.video_task_id === t.task_id)) videoProgressMap.value[t.task_id] = t.progress
    refreshSoon()
  }
)

watch(
  () => store.lastProjectUpdate,
  (event) => {
    if (!event || detailDisposed) return
    // Older servers send a global notification without a project ID.
    if (event.project_id != null && Number(event.project_id) !== Number(id())) return
    refreshSoon()
  }
)

onMounted(async () => {
  api.settings().then(({ data }) => { topviewEnabled.value = data?.['experimental.topview'] === 'true' }).catch(() => {})
  await load()
  const requestedSceneID = Number(route.query.scene || 0)
  if (route.query.panel === 'director' && requestedSceneID > 0) {
    const scene = scenes.value.find(item => item.id === requestedSceneID)
    if (scene) {
      const index = currentScenes.value.findIndex(item => item.id === requestedSceneID)
      if (index >= 0) goToScenePage(Math.floor(index / scenePageSize) + 1)
      await openEditScene(scene, String(route.query.step || 'scene'))
    }
  }
  loadPromptPolicies()
  loadShotSplitBatch()
  document.addEventListener('visibilitychange', refreshScreenTextOnFocus)
  window.addEventListener('focus', refreshScreenTextOnFocus)
  pollTimer = setInterval(() => { if (document.visibilityState !== 'hidden') load() }, 5000)
})

onBeforeUnmount(() => {
  clearInterval(planProgressTimer)
  stopStoryboardSheetPoll()
  stopSceneOrbitPoll()
  detailDisposed = true
  ++loadRequestEpoch
  document.removeEventListener('visibilitychange', refreshScreenTextOnFocus)
  window.removeEventListener('focus', refreshScreenTextOnFocus)
  clearInterval(pollTimer)
  clearTimeout(timer)
  clearTimeout(shotSplitTimer)
})
</script>

<style scoped>
.plan-generation-progress { margin: 12px 0 20px; padding: 16px 18px; border-left: 4px solid #6257d9; }
.topview-dispatch { margin: 12px 0; padding: 12px; }
.topview-marker { min-width: 96px; align-self: center; font-size: 13px; }
.plan-progress-head { display: flex; justify-content: space-between; gap: 16px; margin-bottom: 10px; }
.plan-progress-head span, .plan-generation-progress p { color: var(--text-muted, #8f98aa); }
.plan-generation-progress p { margin: 9px 0 0; font-size: 13px; }
.plan-progress-track { height: 9px; overflow: hidden; border-radius: 99px; background: rgba(255,255,255,.09); }
.plan-progress-track span { display: block; height: 100%; border-radius: inherit; background: linear-gradient(90deg,#6257d9,#52b8e8); transition: width .8s ease; }
.project-head {
  display: block;
  padding: 14px 0;
  position: sticky;
  top: var(--nav-h);
  z-index: 50;
  background: var(--bg);
  border-bottom: 1px solid var(--border);
}
.project-head > :first-child { min-width: 0; width: 100%; }
.head-links .back { color: var(--text-secondary); font-size: 13px; text-decoration: none; }
.back:hover { color: var(--accent); }
.project-head h1 { margin: 10px 0 6px; max-width: 100%; font-size: 30px; line-height: 1.2; white-space: normal; word-break: break-word; overflow-wrap: break-word; }
.synopsis { margin: 0 0 8px; color: var(--text-secondary); font-size: 13px; max-width: 720px; line-height: 1.5; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.meta-tags { display: flex; gap: 8px; }
.tag {
  font-size: 11px; font-weight: 600; padding: 3px 10px; border-radius: 980px;
  background: var(--accent-soft); color: var(--accent);
}
.tag-orange { background: rgba(255, 159, 10, 0.14); color: #c47f00; }
.head-actions { display: flex; align-items: center; justify-content: flex-start; gap: 8px; flex-wrap: wrap; width: 100%; max-width: none; margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--border); }
.episode-quick-nav{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-top:10px;padding:9px 10px;border:1px solid var(--border);border-radius:10px;background:var(--surface-secondary);box-shadow:0 4px 16px rgba(0,0,0,.08)}.episode-next-script{font-weight:750;box-shadow:0 3px 12px rgba(255,122,0,.22)}.episode-production-center{scroll-margin-top:88px}.episode-production-current{display:flex;align-items:baseline;gap:8px;flex-wrap:wrap}.episode-production-current span,.episode-production-select span{font-size:11px;font-weight:700;letter-spacing:.08em;color:var(--text-tertiary)}.episode-production-current strong{color:var(--accent);font-size:18px}.episode-production-current small{color:var(--text-secondary)}.episode-production-controls{display:flex;align-items:end;gap:10px;flex-wrap:wrap;padding:18px;border:2px solid color-mix(in srgb,var(--accent) 48%,var(--border));background:linear-gradient(135deg,var(--surface),var(--accent-soft));box-shadow:0 8px 24px rgba(255,122,0,.1)}.episode-production-select{display:grid;gap:6px;flex:1;min-width:280px}.episode-production-number{display:grid;gap:6px;width:120px}.episode-production-number span{font-size:11px;font-weight:700;letter-spacing:.08em;color:var(--text-tertiary)}.episode-production-target{display:flex;align-items:center;gap:8px}.episode-next-primary{min-height:40px;font-weight:800;box-shadow:0 5px 16px rgba(255,122,0,.24)}@media(max-width:720px){.episode-production-controls{align-items:stretch;flex-direction:column}.episode-production-select{min-width:0}.episode-production-controls>.btn{width:100%}}.episode-quick-current{display:flex;align-items:baseline;gap:7px;min-width:160px}.episode-quick-current span,.episode-quick-select span{font-size:11px;color:var(--text-tertiary)}.episode-quick-current strong{color:var(--accent)}.episode-quick-current small{max-width:180px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:var(--text-secondary)}.episode-quick-select{display:flex;align-items:center;gap:6px}.episode-quick-select .input{width:min(310px,32vw);height:32px;padding:4px 8px}.episode-quick-jump{display:flex;align-items:center;gap:5px;color:var(--text-secondary);font-size:12px}.episode-quick-jump .input{width:74px;height:32px;padding:4px 7px}.episode-neighbours{display:flex;gap:4px}.episode-chip{min-width:30px;height:30px;padding:0 7px;border:1px solid var(--border);border-radius:7px;background:var(--surface);color:var(--text-secondary);cursor:pointer}.episode-chip:hover,.episode-chip.active{border-color:var(--accent);color:var(--accent)}.episode-chip.active{background:var(--accent-soft);font-weight:700}
.steps-bar { display: flex; align-items: center; gap: 12px; padding: 14px 20px; margin: 18px 0 26px; flex-wrap: wrap; }
.step { display: flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 600; color: var(--text-secondary); }
.step-n {
  width: 22px; height: 22px; border-radius: 50%; background: rgba(0, 0, 0, 0.08);
  display: flex; align-items: center; justify-content: center; font-size: 12px; color: var(--text-tertiary);
}
.step.done { color: var(--text); }
.step.done .step-n { background: var(--gradient); color: #fff; }
.step-arrow { color: var(--text-tertiary); }
.step-status { margin-left: auto; display: inline-flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 700; color: var(--green); }
.section { margin-bottom: 30px; }
.section-head { display: flex; justify-content: space-between; align-items: flex-end; margin-bottom: 14px; gap: 16px; flex-wrap: wrap; }
.overline { font-size: 11px; letter-spacing: 1.4px; color: var(--text-tertiary); font-weight: 700; }
.section-head h2 { margin: 2px 0 0; font-size: 21px; }
.section-head .count { font-size: 13px; color: var(--text-secondary); font-weight: 500; margin-left: 6px; }
.section-head .sub { margin: 4px 0 0; font-size: 13px; color: var(--text-secondary); }
.section-actions { display: flex; gap: 10px; }
.live-dot { display: inline-block; width: 7px; height: 7px; border-radius: 50%; background: var(--accent); margin-right: 2px; }
.script-card { padding: 20px; }
.script-text { white-space: pre-wrap; font-family: inherit; font-size: 13.5px; line-height: 1.8; color: var(--text); margin: 0; }
.plan-card { padding: 20px; }
.plan-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 18px; }
.plan-block h4 { margin: 0 0 8px; font-size: 13px; color: var(--accent); }
.plan-line { margin: 0 0 6px; font-size: 13px; line-height: 1.6; color: var(--text-secondary); }
.plan-line b { color: var(--text); }
.plan-episodes { grid-column: 1 / -1; }
.plan-empty { color: var(--text-tertiary); font-size: 13px; line-height: 1.7; }
.plan-hint { margin: 0 0 10px; font-size: 12px; color: var(--text-tertiary); }
.script-edit { font-size: 13px; line-height: 1.7; color: var(--text); min-height: 220px; }
.script-edit-bar { display: flex; align-items: center; gap: 10px; margin-top: 8px; }
.script-dirty-hint { font-size: 12px; color: var(--accent); }
.plan-episode-row { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; padding: 4px 8px; border-radius: 8px; border: 1px solid transparent; cursor: default; }
.plan-episode-row:hover { background: var(--accent-soft); }
.plan-episode-row.ep-active { border-color: var(--accent); background: var(--accent-soft); }
.plan-episode-row.ep-dirty-row { border-style: dashed; border-color: var(--accent); }
.plan-episode-row .ep-n { flex: 0 0 52px; font-size: 13px; color: var(--text-secondary); font-weight: 600; }
.plan-episode-row .ep-link { cursor: pointer; }
.plan-episode-row .ep-link:hover { color: var(--accent); text-decoration: underline; }
.plan-episode-row .ep-title { flex: 0 0 180px; }
.plan-episode-row .ep-brief { flex: 1; }
.plan-episode-row .ep-tag { flex: 0 0 auto; font-size: 12px; }
.plan-episode-row .ep-duration { flex: 0 0 60px; font-size: 12px; color: var(--text-secondary); text-align: center; }
.plan-episode-row .ep-dur { flex: 0 0 64px; font-size: 12px; }
.plan-episode-row .ep-scene-count { flex: 0 0 52px; font-size: 12px; }
.plan-episode-row .ep-enter { flex: 0 0 auto; padding: 2px 10px; font-size: 12px; }
.input-sm { padding: 5px 8px; font-size: 13px; min-height: 30px; }
.textarea-sm { padding: 5px 8px; font-size: 13px; min-height: 30px; resize: vertical; }
.ep-dirty { border-color: var(--accent) !important; }
.ep-dirty-hint { margin-left: 8px; font-size: 12px; color: var(--accent); }
.plan-episodes h4 { display: flex; align-items: center; }
.plan-episodes h4 .btn { margin-left: 10px; }
.stop-video { margin-left: 8px; padding: 2px 10px; font-size: 12px; }
.character-alias-panel { margin-bottom: 16px; padding: 18px; border-color: color-mix(in srgb, var(--accent) 38%, var(--border)); background: color-mix(in srgb, var(--surface) 92%, var(--accent)); }
.character-alias-panel h3 { margin: 4px 0 6px; }
.character-alias-form { display: grid; grid-template-columns: minmax(180px, 1fr) minmax(240px, 1.4fr) auto; gap: 12px; align-items: end; margin-top: 14px; }
.character-alias-form label { display: grid; gap: 6px; font-size: 12px; color: var(--text-secondary); }
.character-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(520px, 1fr)); gap: 18px; align-items: start; }
.asset-tabs { display: flex; gap: 8px; margin-bottom: 14px; flex-wrap: wrap; }
.asset-tab {
  padding: 7px 16px; border-radius: 980px; border: 1.5px solid var(--border); background: transparent;
  font-size: 13px; font-weight: 600; color: var(--text-secondary); cursor: pointer; transition: all 0.2s;
}
.asset-tab:hover { border-color: var(--accent); color: var(--accent); }
.asset-tab.active { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
.char-voice { margin-top: 6px; font-size: 12px; color: var(--accent); font-weight: 600; }
.character-card { padding: 0; overflow: hidden; }
.character-card-main { display: grid; grid-template-columns: 132px minmax(0, 1fr); gap: 18px; padding: 18px; }
.char-portrait { position: relative; width: 132px; aspect-ratio: 3/4; max-height: 176px; border-radius: 14px; overflow: hidden; background: rgba(0, 0, 0, 0.04); cursor: zoom-in; }
.char-portrait img { width: 100%; height: 100%; object-fit: cover; display: block; }
.char-portrait img.sheet-face { position: absolute; left: 0; top: 50%; width: 400%; height: auto; max-width: none; object-fit: initial; transform: translateY(-50%); }
.char-portrait img.sheet-whole { object-fit: contain; background: #fff; }
.char-portrait-ph { width: 100%; height: 100%; display: flex; align-items: center; justify-content: center; font-size: 34px; font-weight: 700; color: #fff; background: var(--gradient); }
.char-body { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.char-name-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.char-name { font-weight: 700; font-size: 15px; }
.char-role { font-size: 11px; padding: 2px 9px; border-radius: 980px; background: var(--accent-soft); color: var(--accent); }
.char-trait, .char-style { margin: 4px 0 0; font-size: 12px; color: var(--text-secondary); line-height: 1.5; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.char-appear { margin-top: 6px; font-size: 12px; color: var(--text-tertiary); }
.char-history-toggle { align-self: flex-start; margin-top: 5px; padding: 0; border: 0; background: transparent; color: var(--accent); font-size: 12px; cursor: pointer; }
.char-history-toggle:disabled { opacity: .55; cursor: wait; }
.char-history-popover { margin-top: 7px; padding: 9px 10px; border: 1px solid var(--border); border-radius: 10px; background: var(--bg-secondary); font-size: 11px; color: var(--text-secondary); }
.char-history-summary { display: flex; justify-content: space-between; gap: 8px; }
.char-history-tags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 7px; }
.char-history-context { display: flex; flex-direction: column; gap: 3px; margin-top: 7px; }
.char-actions { display: flex; gap: 6px; flex-wrap: wrap; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border); }
.char-actions .btn { padding: 5px 9px; font-size: 11px; }
.character-look-entry { display: grid; grid-template-columns: minmax(0, 1fr); align-items: start; gap: 10px; margin-top: 12px; padding: 12px 14px; border: 1px solid color-mix(in srgb, var(--accent) 42%, var(--border)); border-radius: 11px; background: linear-gradient(135deg, var(--accent-soft), transparent); }
.character-look-entry > div:first-child { display: grid; gap: 2px; min-width: 0; }
.character-look-entry strong { font-size: 13px; color: var(--accent); }
.character-look-entry span { font-size: 11px; color: var(--text-secondary); line-height: 1.4; }
.character-look-entry-actions { display: flex; gap: 6px; flex-wrap: wrap; justify-content: flex-start; }
@media (max-width: 720px) { .character-alias-form { grid-template-columns: 1fr; } .character-grid { grid-template-columns: 1fr; } .character-card-main { grid-template-columns: 92px minmax(0, 1fr); gap: 12px; padding: 14px; } .char-portrait { width: 92px; } }
.empty-inline { padding: 18px; color: var(--text-tertiary); font-size: 13px; text-align: center; }
.field .req { color: var(--red); margin-left: 4px; font-weight: 400; }
.field .optional { color: var(--text-tertiary); font-weight: 400; margin-left: 4px; }
.tag-gray { background: rgba(0, 0, 0, 0.06); color: var(--text-secondary); }
.scene-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(340px, 1fr)); gap: 16px; }
.scene-card { padding: 18px; display: flex; flex-direction: column; }
.scene-active { border-color: var(--accent); box-shadow: 0 0 0 3px var(--accent-soft); }
.scene-head { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; }
.scene-order {
  width: 30px; height: 30px; border-radius: 9px; color: #fff; font-weight: 700; font-size: 14px;
  display: flex; align-items: center; justify-content: center; flex: 0 0 auto;
}
.icon-blue { background: var(--accent); }
.icon-purple { background: var(--purple); }
.icon-teal { background: var(--teal); }
.icon-orange { background: var(--orange); }
.icon-green { background: var(--green); }
.icon-pink { background: #ff6482; }
.icon-indigo { background: #5856d6; }
.icon-brown { background: #a2845e; }
.scene-title { flex: 1; display: flex; align-items: center; justify-content: space-between; gap: 8px; min-width: 0; }
.scene-title div { font-weight: 700; font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.icon-btn {
  border: none; background: transparent; color: var(--text-tertiary); font-size: 14px; cursor: pointer;
  padding: 4px 6px; border-radius: 6px; transition: all 0.2s; flex: 0 0 auto;
}
.icon-btn:hover { color: var(--accent); background: var(--accent-soft); }
.scene-preview { border-radius: 12px; overflow: hidden; background: rgba(0, 0, 0, 0.04); margin-bottom: 10px; aspect-ratio: 16/9; }
.scene-img { width: 100%; height: 100%; object-fit: cover; display: block; cursor: zoom-in; }
.scene-placeholder {
  height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px;
  color: var(--text-tertiary); font-size: 13px;
}
.ph-icon { font-size: 26px; }
.ph-bar { width: 120px; height: 4px; border-radius: 2px; background: rgba(0, 0, 0, 0.08); overflow: hidden; }
.ph-bar-fill {
  display: block; width: 40%; height: 100%; border-radius: 2px;
  background: var(--gradient); animation: slide 1.2s ease-in-out infinite;
}
@keyframes slide { 0% { transform: translateX(-100%); } 100% { transform: translateX(320%); } }
.scene-content {
  margin: 0 0 6px; font-size: 13px; color: var(--text-secondary); line-height: 1.6;
  display: -webkit-box; -webkit-line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden;
}
.scene-prompt {
  margin: 0 0 10px; font-size: 12px; color: var(--text-tertiary); line-height: 1.6;
  display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden;
}
.scene-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: auto; }
.scene-video-replace{position:relative}.scene-video-replace>summary{list-style:none;cursor:pointer}.scene-video-replace>summary::-webkit-details-marker{display:none}.scene-video-replace-menu{position:absolute;right:0;top:calc(100% + 6px);z-index:35;display:grid;gap:8px;min-width:260px;padding:10px;border:1px solid var(--border);border-radius:10px;background:var(--card);box-shadow:0 10px 30px rgba(0,0,0,.22)}.scene-video-replace-menu small{color:var(--text-tertiary);line-height:1.5}.scene-video-replace-menu .btn{justify-content:center}
.scene-dialogues { margin: 0 0 10px; display: flex; flex-direction: column; gap: 5px; }
.dialogue-budget { font-size: 12px; color: var(--text-secondary); }
.dialogue-budget.danger { color: var(--red); font-weight: 700; }
.dialogue-budget span { margin-left: 6px; }
.dialogue-row { display: flex; align-items: center; gap: 8px; font-size: 12px; padding: 5px 9px; border-radius: 8px; background: rgba(0, 0, 0, 0.03); }
.dl-char { flex: 0 0 auto; font-weight: 700; color: var(--accent); }
.dl-text { flex: 1; min-width: 0; color: var(--text-secondary); line-height: 1.4; }
.dl-audio { flex: 0 0 auto; height: 26px; max-width: 180px; }
.dl-state { flex: 0 0 auto; font-size: 11px; color: var(--text-tertiary); }
.dl-fail { color: var(--red); }
.working { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 600; color: var(--accent); }
.ready { font-size: 12px; font-weight: 700; color: var(--green); }
.fail-msg { font-size: 12px; color: var(--red); }
.video-box { position: relative; margin-top: 12px; border-radius: 12px; overflow: hidden; background: #000; }
.modal-mask.frame-browser-mask{z-index:220;padding:8px}.modal.frame-browser-modal{width:calc(100vw - 16px);height:calc(100vh - 16px);max-width:none;max-height:none;padding:0;overflow:hidden}
.scene-video-stage{position:relative}.scene-video { width: 100%; display: block; max-height: 260px; }
.scene-screen-text{position:absolute;z-index:3;display:flex;align-items:center;gap:8px;transform:translate(-50%,-50%);max-width:86%;max-height:86%;white-space:nowrap;color:#f4e4c0;font-family:"Noto Sans SC",sans-serif;font-size:34px;letter-spacing:.12em;text-shadow:0 2px 4px #000,0 0 3px #000;pointer-events:none}.scene-screen-text small{font-size:18px;color:#d1b98b}.screen-text-preview-note{margin:6px 10px 42px;color:#ddd;font-size:11px}
.download { position: absolute; right: 8px; bottom: 8px; background: rgba(0, 0, 0, 0.55); color: #fff; border-color: transparent; }
.merge-card { padding: 20px; }
.merge-select { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 16px; }
.merge-hint { font-size: 12px; color: var(--text-tertiary); margin-left: 6px; }
.merge-chip {
  display: inline-flex; align-items: center; gap: 8px; padding: 7px 12px; border-radius: 980px;
  border: 1.5px solid var(--border); background: transparent; font-size: 13px; cursor: pointer;
  transition: all 0.2s; color: var(--text-secondary);
}
.merge-chip .chip-check { opacity: 0; color: var(--green); font-weight: 700; }
.merge-chip.active { border-color: var(--accent); background: var(--accent-soft); color: var(--text); }
.merge-chip.active .chip-check { opacity: 1; }
.chip-n {
  width: 20px; height: 20px; border-radius: 50%; background: rgba(0, 0, 0, 0.08);
  display: flex; align-items: center; justify-content: center; font-size: 11px; font-weight: 700;
}
.merge-chip.active .chip-n { background: var(--accent); color: #fff; }
.merge-list { border-top: 1px solid var(--border); padding-top: 14px; display: flex; flex-direction: column; gap: 16px; }
.merge-pagination{display:flex;align-items:center;justify-content:center;flex-wrap:wrap;gap:7px;padding-top:12px;border-top:1px solid var(--border)}.merge-page-info{margin-left:6px;color:var(--text-tertiary);font-size:12px}
.pager { display:flex;align-items:center;justify-content:center;flex-wrap:wrap;gap:8px;margin-top:16px; }
.pager-pages{display:flex;align-items:center;gap:5px}.pager-page{min-width:34px;height:32px;padding:0 8px;border:1px solid var(--border);border-radius:7px;background:var(--surface-secondary);color:var(--text-secondary);cursor:pointer}.pager-page:hover{border-color:var(--accent);color:var(--accent)}.pager-page.active{border-color:var(--accent);background:var(--accent);color:#fff;font-weight:700}.pager-ellipsis{min-width:22px;text-align:center;color:var(--text-tertiary)}
.pager-jump{display:flex;align-items:center;gap:6px;margin-left:6px;color:var(--text-secondary);font-size:12px}.pager-jump .input{width:68px;height:32px;padding:4px 7px}.pager-info{width:100%;text-align:center;font-size:13px;color:var(--text-secondary)}
.merge-info { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; }
.merge-time { font-size: 12px; color: var(--text-tertiary); }
.merge-result { display: flex; gap: 12px; align-items: flex-start; }
.merge-video { width: min(480px, 100%); border-radius: 12px; }
.merge-history-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:14px}.merge-history-card{display:grid;align-content:start;gap:8px;padding:12px;min-width:0}.merge-history-card .merge-info{display:grid;gap:4px;margin:0}.merge-history-card .merge-result{display:grid;gap:8px}.merge-history-video{display:block;width:100%;aspect-ratio:16/9;max-height:230px;object-fit:contain;border-radius:9px;background:#000}.merge-history-grid .merge-pagination{grid-column:1/-1}@media(max-width:1100px){.merge-history-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}@media(max-width:700px){.merge-history-grid{grid-template-columns:1fr}}
.merge-working { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-secondary); }
.merge-opt { display: inline-flex; align-items: center; gap: 4px; font-size: 13px; color: var(--text-secondary); cursor: pointer; white-space: nowrap; }
.merge-opt input { width: 14px; height: 14px; cursor: pointer; margin: 0; }
.modal-mask {
  position: fixed; inset: 0; background: rgba(0, 0, 0, 0.6); backdrop-filter: blur(10px);
  display: flex; align-items: center; justify-content: center; z-index: 200; padding: 24px;
}
/* 用途选择可以从视频提示词弹窗打开，必须位于其遮罩上方。 */
.frame-purpose-mask { z-index: 220; }
/* 图片查看：整图可见、无需滚动 */
.viewer-mask { overflow: hidden; padding: 32px; }
.viewer-panel {
  width: min(860px, calc(100vw - 64px)); max-height: min(82vh, 700px);
  display: grid; grid-template-rows: auto minmax(0, 1fr) auto;
  overflow: hidden; border-radius: 18px; background: var(--card-solid);
  box-shadow: 0 28px 80px rgba(0, 0, 0, 0.42);
}
.viewer-head {
  min-height: 52px; padding: 0 12px 0 18px; display: flex; align-items: center; justify-content: space-between;
  color: var(--text); font-size: 14px; font-weight: 650; border-bottom: 1px solid var(--border);
}
.viewer-body { min-height: 0; padding: 16px; display: flex; align-items: center; justify-content: center; background: #111; }
.viewer-img {
  display: block; max-width: 100%; max-height: min(62vh, 560px); border-radius: 10px; object-fit: contain;
}
.viewer-close {
  width: 36px; height: 36px; flex: 0 0 36px; border-radius: 10px;
  border: 1px solid var(--border); background: var(--bg); color: var(--text);
  font-size: 18px; cursor: pointer; display: flex; align-items: center; justify-content: center; transition: 0.2s;
}
.viewer-close:hover { background: var(--red); border-color: var(--red); color: #fff; }
.viewer-foot {
  min-height: 58px; padding: 10px 14px 10px 18px; display: flex; align-items: center; justify-content: space-between; gap: 16px;
  border-top: 1px solid var(--border);
}
.viewer-hint { font-size: 12px; color: var(--text-tertiary); }
.viewer-actions { display: flex; align-items: center; gap: 10px; }
.viewer-foot .btn-download { background: var(--accent); color: #fff; border-color: transparent; }
.viewer-foot .btn-close { min-width: 68px; }
.panorama-panel { width: min(1180px, calc(100vw - 64px)); max-height: none; height: min(86vh, 820px); }
.panorama-body { padding: 0; }
.modal { width: min(520px, calc(100vw - 32px)); padding: 28px; animation: pop 0.25s ease; max-height: 90vh; overflow-y: auto; }
.modal h2 { margin: 0 0 18px; font-size: 19px; }
.combat-lora-modal{width:min(820px,calc(100vw - 32px))}.combat-lora-modes{display:flex;gap:20px;margin:16px 0}.combat-lora-modes label{display:flex;align-items:center;gap:7px}.combat-lora-slots{display:grid;gap:10px}.combat-lora-slot{display:grid;grid-template-columns:auto minmax(180px,1fr) 110px auto auto auto;align-items:center;gap:8px;padding:9px 0;border-bottom:1px solid var(--border)}
.field label { display: block; font-size: 13px; font-weight: 600; margin-bottom: 6px; }
.field + .field { margin-top: 14px; }
.field-row { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-top: 14px; }
.field-row + .field { margin-top: 14px; }
.field-hint { font-size: 12px; color: var(--text-tertiary); margin-top: 5px; }
.revision-card { margin-bottom: 12px; padding: 8px 16px; }
.revision-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 0; border-bottom: 1px solid var(--border); }
.revision-row:last-child { border-bottom: 0; }
.variant-thumb { width: 96px; height: 54px; flex: 0 0 96px; object-fit: cover; border-radius: 6px; background: #111; cursor: zoom-in; }
.variant-info { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow-wrap: anywhere; }
.revision-row .field-hint { display: block; }
.notice { border-radius: 12px; padding: 10px 14px; font-size: 13px; margin-top: 14px; }
.error-notice { background: rgba(255, 69, 58, 0.1); color: var(--red); }
.project-failure-notice { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin: 0 0 20px; background: rgba(255, 69, 58, 0.1); color: var(--red); border: 1px solid rgba(255, 69, 58, 0.22); }
.project-failure-notice p { margin: 4px 0 0; white-space: pre-wrap; color: inherit; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 22px; }
@keyframes pop { from { transform: scale(0.94); opacity: 0; } to { transform: scale(1); opacity: 1; } }

/* 角色档案编辑样式 */
.modal-lg { max-width: 800px; }
.storyboard-sheet-image { width: 100%; margin-top: 8px; border: 1px solid var(--border, #ddd); cursor: zoom-in; }
.orbit-preview { display: block; max-width: 100%; max-height: 420px; margin: 8px auto; border: 1px solid var(--border, #ddd); cursor: zoom-in; }
.orbit-slider { width: 100%; }
.orbit-thumbs { display: grid; grid-template-columns: repeat(auto-fill, minmax(72px, 1fr)); gap: 4px; max-height: 240px; overflow-y: auto; }
.orbit-thumb { width: 100%; height: auto; border: 2px solid transparent; cursor: pointer; }
.orbit-thumb.active { border-color: var(--primary, #409eff); }
.char-edit-tabs {
  display: flex;
  gap: 8px;
  margin-bottom: 20px;
  border-bottom: 1px solid var(--border);
  padding-bottom: 12px;
}
.char-edit-tab {
  padding: 8px 16px;
  border-radius: 8px;
  border: 1.5px solid var(--border);
  background: transparent;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-secondary);
  cursor: pointer;
  transition: all 0.2s;
  display: flex;
  align-items: center;
  gap: 6px;
}
.char-edit-tab:hover { border-color: var(--accent); color: var(--accent); }
.char-edit-tab.active { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
.profile-hint {
  background: var(--accent-soft);
  border-radius: 10px;
  padding: 14px 16px;
  margin-bottom: 16px;
  font-size: 13px;
  color: var(--text-secondary);
  line-height: 1.6;
}
.profile-hint p { margin: 0 0 10px; }
.profile-actions { display: flex; gap: 10px; flex-wrap: wrap; }
.field-row { display: flex; gap: 16px; }
.field-row .field { flex: 1; }
.profile-review {
  background: rgba(0, 0, 0, 0.03);
  border-radius: 10px;
  padding: 16px;
  margin-top: 20px;
}
.profile-review h4 { margin: 0 0 12px; font-size: 14px; color: var(--text); }
.review-status {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}
.review-note { font-size: 13px; color: var(--text-secondary); }
.review-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.prompt-preview {
  background: rgba(0, 0, 0, 0.03);
  border-radius: 10px;
  padding: 16px;
  margin-top: 12px;
}
.prompt-preview h4 { margin: 0 0 10px; font-size: 14px; color: var(--text); }
.prompt-text {
  white-space: pre-wrap;
  font-size: 12px;
  line-height: 1.6;
  color: var(--text-secondary);
  margin: 0;
  max-height: 300px;
  overflow-y: auto;
  background: rgba(0, 0, 0, 0.04);
  padding: 12px;
  border-radius: 6px;
}
.scene-edit-modal { width: min(920px, 94vw); max-height: calc(100vh - 48px); overflow-y: auto; }
.scene-director-workspace { width: min(1240px, 96vw); }
.scene-workspace-head, .scene-workspace-footer, .scene-production-summary, .scene-workspace-media-actions { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; }
.scene-workspace-head { position:sticky; top:-20px; z-index:4; padding:16px 0 12px; background:var(--surface); border-bottom:1px solid var(--border); }
.scene-workspace-head h2 { margin:2px 0; }
.scene-workspace-steps { position:sticky; top:77px; z-index:3; display:flex; gap:8px; padding:10px 0; background:var(--surface); border-bottom:1px solid var(--border); }
.scene-workspace-pane { padding-top:14px; }
.scene-director-pane { min-height:420px; }
.scene-workspace-footer { margin-top:18px; padding-top:14px; border-top:1px solid var(--border); }
.scene-workspace-media-actions { justify-content:flex-start; margin:18px 0; }
.scene-workspace-preview img { width:min(720px,100%); aspect-ratio:16/9; object-fit:contain; border-radius:8px; background:#111; }
.scene-flow-status { display:flex; flex-wrap:wrap; gap:6px; margin:8px 0; }
.scene-director-entry { white-space:nowrap; }
@media (max-width: 720px) { .scene-workspace-steps { top:104px; overflow-x:auto; } .scene-workspace-steps .btn { white-space:nowrap; } .scene-workspace-head { top:-20px; } }
.continuity-modal { width: min(1000px, 94vw); padding: 0; max-height: calc(100vh - 48px); overflow-y: auto; }
.video-task-modal { width: min(900px, 94vw); max-height: calc(100vh - 48px); overflow-y: auto; }
.continuity-prompt-source { display: flex; align-items: center; gap: 14px; margin: 12px 0 18px; padding: 12px; border: 1px solid var(--border); border-radius: 8px; background: var(--surface-secondary); }
.continuity-prompt-source img { width: 180px; aspect-ratio: 16 / 9; object-fit: cover; border-radius: 6px; }
.continuity-prompt-source p { margin: 4px 0 0; color: var(--text-secondary); font-size: 13px; }
.task-prompt { white-space: pre-wrap; overflow-wrap: anywhere; background: var(--surface-secondary); padding: 14px; border-radius: 8px; font-size: 12px; line-height: 1.6; }
.field-label-actions { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
.scene-frame-choice { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.scene-frame-choice .input { width: auto; }
.scene-frame-time { max-width: 110px; }
.prompt-ref-issue { color: var(--red); }
.polish-compare { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-top: 8px; padding: 10px; border: 1px solid var(--border, #ddd); border-radius: 6px; }
.polish-compare p { margin: 4px 0 0; white-space: pre-wrap; font-size: 13px; }
.polish-compare .modal-actions { grid-column: 1 / -1; }
.reference-picker { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 8px; margin-top: 8px; }
.reference-option { display: grid; grid-template-columns: auto 46px 1fr; align-items: center; gap: 8px; padding: 8px; border: 1px solid var(--border); border-radius: 8px; font-size: 12px; }
.reference-option img { width: 46px; height: 46px; object-fit: cover; border-radius: 6px; }
.reference-face-cover { display: flex; align-items: center; gap: 6px; margin-top: 4px; }
.modal.face-cover-modal { width: min(880px, 94vw); max-height: 92vh; }
.outfit-select-row { display: grid; grid-template-columns: minmax(90px, auto) minmax(220px, 1fr) auto; align-items: center; gap: 10px; margin-top: 8px; }
.role-grid { display: grid; gap: 8px; }
.role-row { display: grid; grid-template-columns: minmax(100px, 1fr) repeat(3, minmax(90px, auto)); gap: 12px; align-items: center; padding: 8px 10px; border: 1px solid var(--border); border-radius: 8px; }
.role-row label { display: flex; align-items: center; gap: 6px; margin: 0; }
.badge-green { background: rgba(34, 197, 94, 0.15); color: #16a34a; }
.badge-red { background: rgba(239, 68, 68, 0.12); color: #dc2626; }

@media (max-width: 780px) {
  .project-head h1 { font-size: 25px; }
  .head-actions { gap: 6px; }
  .scene-grid { grid-template-columns: 1fr; }
  .viewer-mask { padding: 12px; }
  .viewer-panel { width: calc(100vw - 24px); max-height: calc(100vh - 24px); }
  .viewer-img { max-height: calc(100vh - 176px); }
  .viewer-hint { display: none; }
  .modal-lg { max-width: 100%; }
  .field-row { flex-direction: column; }
}
</style>
