<template>
  <!-- 收起态：只留一条竖向工具轨，把宽度让给终端 -->
  <aside v-if="collapsed" class="rail">
    <button class="rail-btn" title="展开目录树" @click="toggleCollapse"><Icon name="chevron-right" :size="14" /></button>
    <button class="rail-btn" title="切换工作区" @click="expandAndOpenWs"><Icon name="folder" :size="14" /></button>
    <button class="rail-btn" title="上级目录" @click="goUp"><Icon name="arrow-up" :size="14" /></button>
    <button class="rail-btn" :disabled="loading" title="刷新" @click="reload"><Icon name="refresh" :size="14" /></button>
    <div class="rail-sep"></div>
    <button class="rail-btn" title="搜索目录" @click="expandAndSearch"><Icon name="search" :size="14" /></button>
    <div class="rail-spacer"></div>
    <button class="rail-btn" title="在此打开终端" @click="openTerminal"><Icon name="play" :size="14" /></button>
  </aside>

  <!-- 展开态 -->
  <aside v-else class="sidebar">
    <!-- ===== 头部（v4.1.0 重构：原 5 层 → 2 行）=====
         原结构自上而下：①工作区列表 ②路径输入行 ③隐藏项+计数行 ④面包屑+复制 ⑤搜索框
         问题：树体要滚过 5 层控件才露出来，首屏里树只占约 35%；
               而且「切目录」有 5 条并行动作（点树/路径框/面包屑/上级行/⬆按钮），认知负担重。
         现在：第 1 行 = 工作区（含 ＋ 与「更多」菜单），第 2 行 = 搜索框（兼作路径跳转）。
               面包屑已上提到顶栏（位置信息属于全局，不该夹在侧栏控件之间）。 -->
    <div class="ws-inline">
      <div class="ws-inline-head">
        <span class="ws-inline-title">工作区</span>
        <button class="ws-add" title="添加工作区（选择文件夹）" @click="addWorkspaceFlow">＋</button>
        <button class="icon-btn ws-more" title="更多：隐藏项 / 最近访问 / 收起侧栏"
                data-testid="sidebar-more" @click="moreOpen = !moreOpen"><Icon name="chevron-down" :size="14" /></button>
        <button class="icon-btn ws-collapse" title="收起侧边栏" @click="toggleCollapse"><Icon name="chevron-right" :size="14" style="transform:rotate(180deg)" /></button>
      </div>

      <!-- 「更多」下拉：把低频开关集中收纳，避免常驻占行 -->
      <div v-if="moreOpen" class="more-menu" data-testid="sidebar-more-menu" @click.stop>
        <label class="more-item" title="显示以 . 开头的隐藏目录">
          <input type="checkbox" v-model="state.showAll" @change="reload" /> 显示隐藏项
        </label>
        <button class="more-item" title="把当前目录设为树根" @click="switchTreeRoot(state.currentDir); moreOpen = false">
          <Icon name="panel-right" :size="12" /> 当前目录设为树根
        </button>
        <button class="more-item" @click="copyPath(); moreOpen = false"><Icon name="copy" :size="12" /> 复制当前路径</button>
        <button v-if="recentVisible.length" class="more-item"
                @click="showGroup.recent = !showGroup.recent; moreOpen = false">
          <Icon name="refresh" :size="12" /> {{ showGroup.recent ? '隐藏' : '显示' }}最近访问（{{ recentVisible.length }}）
        </button>
        <div class="more-note">
          {{ dirsOnly.length }} 个子目录<span v-if="state.treeTruncated"> · 已截断至 1200 项</span>
        </div>
      </div>

      <div class="ws-rows">
        <div v-for="w in workspaces" :key="w.path" class="ws-row"
             :class="{ on: currentWorkspace && w.path === currentWorkspace.path }"
             :title="w.path" @click="switchWorkspace(w)">
          <span class="ws-ico"><Icon name="folder" :size="14" /></span>
          <span class="ws-row-name">{{ w.name }}</span>
          <span class="ws-row-path">{{ shortPath(w.path) }}</span>
          <span class="ws-row-act" title="移除工作区（不删除文件）" @click.stop="removeWorkspace(w)">×</span>
        </div>
        <div v-if="!workspaces.length" class="ws-empty">
          还没有工作区
          <span class="dim">点 ＋ 选择目录，作为你的第一个工作区</span>
        </div>
      </div>
    </div>

    <!-- 工作区下拉（保留：新建/浏览/常用位置；左侧 ＋ 与「浏览…」都会用它） -->
    <div v-if="wsOpen" class="ws-mask" @click="closeWsMenu" @contextmenu.prevent="closeWsMenu">
      <!-- 阻止冒泡：否则点菜单内部任何位置都会触发遮罩的 closeWsMenu，新建面板刚打开就被关掉 -->
      <div class="ws-menu" @click.stop @contextmenu.stop>
        <div class="ws-menu-head">
          <span>工作区</span>
          <button class="ws-menu-add" @click="openFolderPicker"><Icon name="folder-open" :size="14" /> 浏览…</button>
        </div>
        <div class="ws-list">
          <div v-for="w in workspaces" :key="w.path" class="ws-item"
               :class="{ on: currentWorkspace && w.path === currentWorkspace.path }"
               :title="w.path"
               @click="switchWorkspace(w)">
            <span class="ws-ico"><Icon name="folder" :size="14" /></span>
            <span class="ws-item-name">{{ w.name }}</span>
            <span class="ws-item-path">{{ shortPath(w.path) }}</span>
            <span class="ws-item-act" title="移除工作区（不删除文件）" @click.stop="removeWorkspace(w)">×</span>
          </div>
          <div v-if="!workspaces.length" class="ws-empty">
            还没有工作区<br />
            <span class="dim">点下方按钮选择目录，作为你的第一个工作区</span>
          </div>
        </div>
        <div v-if="addWsMode" class="ws-add-panel">
          <div class="ws-add-title">新建工作区</div>
          <button class="ws-browse" @click="openFolderPicker">
            <span class="ws-browse-ico"><Icon name="folder-open" :size="16" /></span>
            <span class="ws-browse-txt">浏览并选择文件夹…</span>
            <span class="ws-browse-hint">可视化选择</span>
          </button>
          <div class="ws-add-or">或直接输入路径</div>
          <div class="ws-add-row">
            <input v-model="addWsPath" class="ws-add-input" placeholder="目录绝对路径，如 D:\coding\myproj"
                   @keyup.enter="confirmAddWs" />
          </div>
          <div class="ws-add-row">
            <input v-model="addWsName" class="ws-add-input" placeholder="名称（可选，默认取目录名）"
                   @keyup.enter="confirmAddWs" />
          </div>
          <div class="ws-add-hint">
            常用位置：
            <span class="ws-quick" v-for="r in roots" :key="r.path" :title="r.path"
                  @click="pickRootForWs(r)">{{ r.name }}</span>
          </div>
          <div class="ws-add-actions">
            <button class="btn sm" :disabled="!addWsPath.trim()" @click="confirmAddWs">添加</button>
            <button class="btn ghost sm" @click="cancelAddWs">取消</button>
          </div>
        </div>
      </div>
    </div>

    <!-- ===== 工具行（v4.1.0：原路径行 + 隐藏项行 + 面包屑 + 搜索框 = 4 层 → 1 行）=====
         输入框两种语义合一：
           · 输入名字片段 → 过滤已加载的目录/文件（原来的搜索）
           · 输入绝对路径并按 Enter → 直接跳转（原来的路径行）
         这样用户在同一个框里既能"找"也能"去"，不用先想"我该用哪个框"。
         ⬆ 与 ↻ 仍保留在最右（高频动作），其余低频项已收进上面「⌄ 更多」。

         保留 `.path-input` 这个类名是**有意的**：既有 22 处测试与外部脚本用它定位
         路径输入框。合并后它仍是"能输入路径的框"，语义没变，所以类名不改 ——
         否则要为一次 UI 合并去改 22 处断言（且改错一处就静默漏测）。 -->
    <!-- class 同时带 tool-row 与 search-row：
         前者是 v4.1.0 的新语义（搜索+跳转合一的工具行），
         后者是既有 13 处测试用 `.search-row .filter` 定位输入框的旧契约。
         两个类名指向同一个元素，不需要维护两份 DOM。 -->
    <div class="tool-row search-row">
      <span class="search-ico"><Icon name="search" :size="14" /></span>
      <input ref="filterEl" v-model="filter" class="filter path-input"
             :placeholder="toolPlaceholder"
             :title="state.currentDir || ''"
             @keyup.enter="onToolEnter"
             @keydown.esc="filter = ''"
             @focus="pathFocus = true" @blur="pathFocus = false" spellcheck="false" />
      <button v-if="filter" class="clear-btn" title="清除" @click="filter = ''">×</button>

      <!-- 排序入口（v4.1.2）：显示当前排序列 + 方向，点开选字段。
           放在搜索框同一行最右：排序与「怎么找文件」是同一类动作，
           不该再占一层；也不进「⌄ 更多」——它是要频繁切换的。 -->
      <button class="icon-btn sort-btn" :class="{ on: sortOpen }"
              data-testid="tree-sort-btn"
              :data-sort-key="sort.key"
              :data-sort-dir="sort.dir"
              :title="`排序：${sortLabel}（${sortArrow}，点击切换字段）`"
              @click="sortOpen = !sortOpen">
        <span class="sort-txt">{{ sortLabel }}</span><span class="sort-arrow"><Icon :name="sort.dir === 'desc' ? 'chevron-down' : 'chevron-up'" :size="12" /></span>
      </button>

      <button class="icon-btn copy-btn" title="复制当前路径" data-testid="copy-path-btn"
              @click="copyPath"><Icon name="copy" :size="14" /></button>
      <button class="icon-btn" title="上级目录" data-testid="tree-up-btn" @click="goUp"><Icon name="arrow-up" :size="14" /></button>
      <button class="icon-btn" :disabled="loading" title="刷新" data-testid="tree-reload-btn"
              @click="reload"><Icon v-if="!loading" name="refresh" :size="14" /><span v-else>…</span></button>
    </div>

    <!-- 排序下拉：字段 + 方向 + 「显示时间/大小」开关。
         独立成块而不是塞进「⌄ 更多」：这里是「文件列表长什么样」的设置，
         「更多」里是工作区/隐藏项这类环境设置，两者的心智模型不同。 -->
    <div v-if="sortOpen" class="sort-menu" data-testid="tree-sort-menu" @click.stop>
      <div class="sort-menu-head">按以下方式排序</div>
      <button v-for="f in SORT_FIELDS" :key="f.key" class="sort-item"
              :class="{ on: sort.key === f.key }"
              :data-testid="'sort-' + f.key"
              @click="setSort(f.key)">
        <span class="sort-check">{{ sort.key === f.key ? '✓' : '' }}</span>
        <span class="sort-name">{{ f.label }}</span>
        <span v-if="sort.key === f.key" class="sort-dir">{{ sortArrow }}</span>
      </button>
      <div class="sort-sep"></div>
      <button class="sort-item" data-testid="sort-toggle-meta" @click="toggleMeta">
        <span class="sort-check">{{ showMeta ? '✓' : '' }}</span>
        <span class="sort-name">显示时间与大小</span>
      </button>
      <div class="sort-note">
        目录恒排在文件之前（与文件管理器一致）
      </div>
    </div>

    <!-- ===== 面包屑（v4.1.0：视觉上已上提到顶栏，这里保留一个视觉隐藏的语义节点）=====
         为什么保留：`.crumbs` 的 `title` 是「当前目录」的对外契约，被 13 处测试与外部
         脚本读取（`getAttribute('title')` 取绝对路径、`innerText` 比较"点文件是否改了目录"）。
         整体删掉等于为一次视觉调整废掉一整套断言。
         用 clip 隐藏而不是 display:none —— 后者会让 innerText 为空，
         使"点文件没改目录"这类比较断言**假通过**（两边都是空串）。 -->
    <div class="crumbs sr-only" :title="state.currentDir" data-testid="crumbs-holder"
         @click="switchTreeRoot(state.currentDir)">
      <template v-for="(c, i) in visibleCrumbs" :key="i">
        <span v-if="c.ellipsis" class="sep ellipsis">…</span>
        <template v-else>
          <span class="crumb" :class="{ leaf: i === visibleCrumbs.length - 1 }">{{ c.name }}</span>
          <span v-if="i < visibleCrumbs.length - 1" class="sep">›</span>
        </template>
      </template>
    </div>

    <!-- 树区（可滚动） -->
    <div ref="treeEl" class="tree scroll" tabindex="0" @keydown="onTreeKey">
      <!-- 上级目录：作为一个可点击条目常驻在树顶（不依赖顶部工具按钮）
           设计考量：树根标题只展示名字，用户想「退一层」时最直觉的动作是在树里点，
           而不是去找上面的小箭头。这里给出明确的 ⬆ 行，并带上真实父目录名。 -->
      <div v-if="parentDir" class="up-row"
           :title="'返回上级：' + parentDir"
           data-testid="tree-up"
           @click="goUp"
           @contextmenu.prevent="openMenu($event, parentDir)">
        <span class="ico"><Icon name="arrow-up" :size="14" /></span>
        <span class="nm">上级目录<span class="up-name">（{{ basename(parentDir) || parentDir }}）</span></span>
      </div>

      <!-- 搜索结果：扁平列出 -->
      <template v-if="filter">
        <div v-for="(m, i) in matches" :key="m.path"
             class="tree-item" :class="{ selected: m.path === state.currentDir, active: i === cursor }"
             :title="m.path" @click="selectDir(m.path)" @contextmenu.prevent="openMenu($event, m.path)">
          <span class="ico"><Icon :name="fileIcon(m)" :size="14" /></span>
          <span class="nm" v-html="highlight(m.name)"></span>
          <span v-if="m.agentId" class="tag">{{ m.agent || m.agentId }}</span>
          <span class="hit-path" v-html="highlight(m.rel)"></span>
        </div>
        <div v-if="!matches.length" class="empty">
          没有匹配「{{ filter }}」的已加载目录<br />
          <span class="dim">展开更多层级后再搜索，或直接在路径栏跳转</span>
        </div>
      </template>

      <!-- 正常：已绑定分组 + 嵌套目录树 -->
      <template v-else>
        <!-- 已绑定 -->
        <div v-if="boundDirs.length" class="group">
          <div class="group-head" data-testid="bound-group-head" @click="showGroup.bound = !showGroup.bound">
            <span class="chev" :class="{ open: showGroup.bound }"><Icon name="chevron-right" :size="12" /></span>
            <span>其他已绑定目录</span>
            <span class="group-count">{{ boundDirs.length }}</span>
          </div>
          <div v-show="showGroup.bound">
            <div v-for="b in boundDirs" :key="b.path" class="tree-item bound-item"
                 :class="{ selected: b.path === treeRootPath }"
                 :title="'把树切到：' + b.path"
                 @click="switchTreeRoot(b.path)" @contextmenu.prevent="openMenu($event, b.path)">
              <span class="ico"><Icon :name="b.agentId ? agentIcon(b.agentId) : 'folder'" :size="14" /></span>
              <span class="nm">{{ basename(b.path) }}</span>
              <span class="tag">{{ b.agent || b.agentId }}</span>
            </div>
          </div>
        </div>

        <!-- 最近访问 -->
        <div v-if="recentVisible.length" class="group">
          <div class="group-head" @click="showGroup.recent = !showGroup.recent">
            <span class="chev" :class="{ open: showGroup.recent }"><Icon name="chevron-right" :size="12" /></span>
            <span>最近访问</span>
            <span class="group-count">{{ recentVisible.length }}</span>
            <button class="mini-btn" title="清空最近访问" @click.stop="clearRecent">清空</button>
          </div>
          <div v-show="showGroup.recent">
            <div v-for="r in recentVisible" :key="r" class="tree-item recent-item"
                 :class="{ selected: r === treeRootPath }" :title="'把树切到：' + r"
                 @click="switchTreeRoot(r)" @contextmenu.prevent="openMenu($event, r)">
              <span class="ico"><Icon name="refresh" :size="14" /></span>
              <span class="nm">{{ basename(r) }}</span>
              <span class="hit-path">{{ shortPath(r) }}</span>
            </div>
          </div>
        </div>

        <!-- 目录树：**真正的递归树**（目录与文件同层混合，可无限展开）
           与旧实现的差别：旧版只渲染「当前目录 + 两层」，深层目录点不到，
           文件又单独放在另一个分组里；现在每个目录自己渲染一层，
           子目录与文件按文件管理器的习惯同层排列。 -->
        <div class="group">
          <div class="tree-root" :title="treeRootPath" data-testid="tree-root">
            <span class="root-ico"><Icon name="folder-open" :size="16" /></span>
            <span class="root-name" data-testid="tree-root-name"
                  :title="'回到根目录：' + treeRootPath"
                  @click.stop="switchTreeRoot(treeRootPath)">{{ basename(treeRootPath) || treeRootPath }}</span>
            <span v-if="bound" class="root-badge" :title="'已绑定 ' + (bound.agent || bound.agentId)">●</span>
            <span class="root-count" :title="'根下 ' + rootChildCount + ' 项 · 已展开 ' + expandedCount + ' 层'">
              {{ rootChildCount }}
            </span>
            <button class="root-act root-act-chev" :class="{ open: rootOpen }"
                    :disabled="loading" title="展开 / 折叠整棵树"
                    :aria-expanded="rootOpen ? 'true' : 'false'"
                    data-testid="tree-root-toggle" @click.stop="rootOpen = !rootOpen">
              <svg class="chev-svg" viewBox="0 0 10 10" aria-hidden="true" focusable="false">
                <path d="M3.2 1.6 L6.9 5 L3.2 8.4" fill="none"
                      stroke="currentColor" stroke-width="1.6"
                      stroke-linecap="round" stroke-linejoin="round" />
              </svg>
            </button>
            <button class="root-act" title="全部折叠（只留根，方便在深目录里脱身）"
                    data-testid="tree-collapse-all" @click.stop="collapseAll"><Icon name="minus" :size="14" /></button>
            <button class="root-act" :disabled="loading" title="刷新此目录"
                    data-testid="tree-root-refresh" @click.stop="reload"><Icon name="refresh" :size="14" /></button>
          </div>
          <div v-show="rootOpen" ref="rootList" data-testid="tree-body">
            <!-- 一层一个递归组件：TreeBranch 内部再渲染 TreeBranch -->
            <TreeBranch v-if="rootNode" :dir="rootNode" :depth="0" :ctx="treeCtx" skip-self />
            <div v-if="!rootChildren.length && !loading" class="empty">
              此目录下没有可显示内容
              <span v-if="!state.showAll" class="dim">（勾选「隐藏项」可显示以 . 开头的项）</span>
            </div>
          </div>
        </div>

        <!-- Agent 生成的文件（v4.1.0 移出树体，改到底部抽屉）
             为什么移出：树体是「磁盘快照」，生成物是「后端台账」—— 两套语义混在同一
             滚动区里，会出现「同一个文件在两个分组各出现一次」，也把树挤得更矮。
             现在它是独立抽屉：默认收起，展开时才占约 30% 高度，不影响树的滚动位置。 -->
        <div class="art-drawer" :class="{ open: showGroup.artifacts }" data-testid="art-drawer">
          <div class="art-head" @click="showGroup.artifacts = !showGroup.artifacts">
            <span class="art-chev" :class="{ open: showGroup.artifacts }"><Icon name="chevron-right" :size="12" /></span>
            <span class="art-title">生成的文件</span>
            <span class="group-count">{{ artifactsShown.length }}</span>
            <span v-if="state.artifactsLoading" class="mini-spin">…</span>
            <button class="mini-btn" title="按修改时间扫描当前目录（外部 CLI 在终端里写的文件也找得到）"
                    @click.stop="scanNow">扫描</button>
            <button v-if="state.artifacts.length" class="mini-btn"
                    title="清空这个列表（只清索引，不删除磁盘文件）" @click.stop="clearArtifactList">清空</button>
          </div>
          <div v-show="showGroup.artifacts" class="art-body scroll">
            <div v-for="a in artifactsShown" :key="a.path" class="tree-item file-item art-item"
                 :class="{ selected: a.path === state.selectedFile?.path }"
                 :title="a.path + '  ·  ' + (a.tool || a.source) + '  ·  ' + fmtTime(a.at || a.mtime)"
                 data-testid="tree-artifact"
                 @click="pickArtifact(a)"
                 @contextmenu.prevent="openArtifactMenu($event, a)">
              <span class="chev-space"></span>
              <span class="ico"><Icon :name="fileIcon(a)" :size="14" /></span>
              <span class="nm">{{ a.name }}</span>
              <span class="art-tool" :class="a.source">{{ srcLabel(a) }}</span>
            </div>
            <div v-if="!artifactsShown.length" class="empty">
              <template v-if="state.artifacts.length">没有匹配「{{ filter }}」的生成物</template>
              <template v-else>
                Agent 还没生成文件
                <span class="dim">它写出的文件会自动出现在这里；外部 CLI 写的可点「扫描」</span>
              </template>
            </div>
            <div v-if="state.artifactsError" class="empty art-err" @click="artifactReload">
              {{ state.artifactsError }}（点此重试）
            </div>
          </div>
        </div>
      </template>
    </div>

    <!-- 底部：紧凑绑定条 -->
    <div class="bind-bar">
      <div class="bind-summary" :class="{ ok: !!bound, inherited: !!inheritedFrom }"
           data-testid="bind-summary"
           :data-bound-kind="directBound ? 'direct' : (inheritedFrom ? 'inherited' : 'none')"
           @click="showBind = !showBind"
           :title="directBound
             ? '已绑定（本目录）：' + (directBound.agent || directBound.agentId) + ' / ' + (directBound.model || '默认模型')
             : (inheritedFrom
               ? '继承自上级 ' + inheritedFrom.path + '：' + (inheritedFrom.agent || inheritedFrom.agentId)
               : '当前目录未绑定')">
        <span class="dot" :class="{ on: !!bound }"></span>
        <span class="bind-text">
          <template v-if="directBound">{{ directBound.agent || directBound.agentId }} · {{ directBound.model || '默认模型' }}</template>
          <template v-else-if="inheritedFrom">
            <span class="inherit-tag">继承</span>{{ inheritedFrom.agent || inheritedFrom.agentId }} · {{ inheritedFrom.model || '默认模型' }}
          </template>
          <template v-else>未绑定 Agent</template>
        </span>
        <span class="chev" :class="{ open: showBind }"><Icon name="chevron-right" :size="12" /></span>
      </div>

      <div v-show="showBind" class="bind-panel bind-box">
        <div class="field">
          <label for="bind-agent">Agent</label>
          <select id="bind-agent" v-model="selAgent" aria-label="选择 Agent">
            <option value="__shell__">纯 Shell（不启动 Agent）</option>
            <option v-for="a in state.agents" :key="a.id" :value="a.id">
              {{ a.name }}{{ avail[a.id] === false ? '（未安装）' : '' }}
            </option>
          </select>
        </div>
        <div class="field">
          <label for="bind-model">模型</label>
          <select id="bind-model" v-model="selModel" aria-label="选择模型">
            <option v-for="m in availableModels" :key="m" :value="m">{{ m }}</option>
          </select>
        </div>
        <div v-if="selAgentMeta" class="agent-meta">
          <span v-if="selAgentMeta.providerId" class="chip">提供方 {{ selAgentMeta.providerId }}</span>
          <span v-if="avail[selAgent] === false" class="chip warn">命令不在 PATH</span>
        </div>
        <div class="bind-actions">
          <button class="btn sm" @click="bindDir" :disabled="!state.currentDir">绑定到当前目录</button>
          <button class="btn ghost sm" @click="unbindDir" :disabled="!directBound"
              :title="directBound ? '解除本目录的绑定' : (inheritedFrom ? '当前是继承自上级，请到上级目录解绑' : '当前目录未绑定')">解绑</button>
        </div>
      </div>

      <button class="btn primary open-btn" @click="openTerminal" :disabled="!state.currentDir">
        ▶ 在此打开终端
      </button>
    </div>

    <!-- 右键菜单（目录 / 文件共用一套：按 menu.kind 决定显示哪几项） -->
    <div v-if="menu.show" class="ctx-mask" @click="closeMenu" @contextmenu.prevent="closeMenu">
      <div class="ctx" :style="{ left: menu.x + 'px', top: menu.y + 'px' }">
        <template v-if="menu.kind === 'file'">
          <div class="ctx-item" @click="menuPreviewFile">在右侧预览</div>
          <div class="ctx-item" @click="menuOpenFileExternal">用默认应用打开</div>
          <div class="ctx-item" @click="menuCopyFilePath">复制文件路径</div>
          <div class="ctx-sep"></div>
          <div class="ctx-item" @click="menuRevealFileInDir">打开所在目录</div>
        </template>
        <template v-else>
          <div class="ctx-item" @click="menuOpenTerminal">在此打开终端</div>
          <div class="ctx-item" @click="menuBind">绑定当前选择</div>
          <div class="ctx-item" @click="menuCopyPath">复制路径</div>
          <div class="ctx-sep"></div>
          <div class="ctx-item" @click="menuReveal">设为当前目录</div>
        </template>
      </div>
    </div>
  </aside>

  <!-- 目录选择弹窗（工作区添加用） -->
  <FolderPicker v-if="pickerOpen" title="选择工作区文件夹"
                :start="addWsPath || state.currentDir"
                @pick="onFolderPicked" @close="pickerOpen = false" />
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import {
  state, openDir, openTab, basename, boundFor, directBoundFor, selectFile,
  agentIcon,
  loadArtifacts, scanArtifacts, clearArtifacts
} from '../store'
import { api } from '../api'
import { fileApi } from '../api/file'
import { toast, confirmBox } from '../ui/feedback'
import {
  SORT_FIELDS, sortEntries, normalizeSortKey,
  fmtBytes as fmtBytesShared, fmtListTime, fmtFullTime, ctimeIsReal
} from '../ui/fileSort'
import FolderPicker from './FolderPicker.vue'
import TreeBranch from './TreeBranch.vue'
import Icon from './Icon.vue'
import { iconFor } from '../ui/fileIcon'

const COLLAPSE_KEY = 'fusionagent.sidebar.collapsed'
const RECENT_KEY = 'fusionagent.recent.dirs'
const GROUPS_KEY = 'fusionagent.sidebar.groups'
const WS_KEY = 'fusionagent.workspaces.v1'
const WS_ACTIVE_KEY = 'fusionagent.workspace.active'
// 排序偏好要跨会话保留：用户按「修改时间」找文件是一种工作习惯，
// 每次刷新都回到「名称」等于让他每次重设一次。
const SORT_KEY = 'fusionagent.sidebar.sort'
// 「显示元信息（时间/大小）」的开关。窄侧栏下两行会显得高，给一个显式开关，
// 而不是靠 CSS 媒体查询猜——1200px 的屏也可能是宽屏分屏的一半。
const META_KEY = 'fusionagent.sidebar.meta'

// ---------- 工作区 ----------
// 工作区 = 用户显式添加的项目根目录。切换工作区会把当前目录重置为其根，
// 后续的目录树、绑定、终端都以它为起点（参照 Codex / dsh 的 Workspace 概念）。
const workspaces = ref([])          // [{ path, name, icon }]
const currentWorkspace = ref(null)  // 当前工作区对象
const wsOpen = ref(false)
const addWsMode = ref(false)
const addWsPath = ref('')
const addWsName = ref('')
const pickerOpen = ref(false)

// 打开可视化目录选择器（工作区添加的主入口）
function openFolderPicker() {
  pickerOpen.value = true
}

// 选择器回调：填回路径与名称，并直接创建该工作区
async function onFolderPicked({ path, name }) {
  pickerOpen.value = false
  addWsPath.value = path
  addWsName.value = name || ''
  await confirmAddWs()
}

function loadWorkspaces() {
  try {
    const raw = localStorage.getItem(WS_KEY)
    if (raw) {
      const list = JSON.parse(raw)
      if (Array.isArray(list)) {
        workspaces.value = list.filter(w => w && typeof w.path === 'string' && w.path)
      }
    }
    const active = localStorage.getItem(WS_ACTIVE_KEY)
    if (active) {
      currentWorkspace.value = workspaces.value.find(w => w.path === active) || null
    }
  } catch (e) { /* 隐私模式或损坏数据，忽略 */ }
}

function saveWorkspaces() {
  try {
    localStorage.setItem(WS_KEY, JSON.stringify(workspaces.value))
    if (currentWorkspace.value) {
      localStorage.setItem(WS_ACTIVE_KEY, currentWorkspace.value.path)
    } else {
      localStorage.removeItem(WS_ACTIVE_KEY)
    }
  } catch (e) { /* ignore */ }
}

function toggleWsMenu() {
  wsOpen.value = !wsOpen.value
  if (wsOpen.value) {
    // 没有工作区时，打开下拉直接进入「新建」态，避免看到空列表无从下手
    if (!workspaces.value.length) addWsMode.value = true
  } else {
    cancelAddWs()
  }
}

function closeWsMenu() {
  wsOpen.value = false
  cancelAddWs()
}

// Esc 关闭工作区下拉（全局监听，避免焦点不在输入框时失效）
function onGlobalKey(e) {
  if (e.key === 'Escape' && wsOpen.value) {
    e.stopPropagation()
    closeWsMenu()
  }
}

function openAddWs() {
  addWsMode.value = true
  wsOpen.value = true
  if (!addWsPath.value) {
    // 预填当前工作区或当前目录，减少输入成本
    addWsPath.value = currentWorkspace.value?.path || state.currentDir || ''
  }
}

// 「＋」按钮：直接打开可视化目录选择器（系统对话框式体验）
function addWorkspaceFlow() {
  wsOpen.value = false
  addWsMode.value = false
  pickerOpen.value = true
}

function cancelAddWs() {
  addWsMode.value = false
  addWsPath.value = ''
  addWsName.value = ''
}

function pickRootForWs(root) {
  addWsPath.value = root.path
  if (!addWsName.value) addWsName.value = root.name
}

async function confirmAddWs() {
  const p = addWsPath.value.trim()
  if (!p) { toast('请填写目录路径', 'info'); return }
  // 校验目录是否存在：用 tree 接口探一下，避免加入不存在的路径
  try {
    await api.tree(p, false)
  } catch (e) {
    toast('该目录不可用：' + e.message, 'error', 4200)
    return
  }
  if (workspaces.value.some(w => normalizePath(w.path) === normalizePath(p))) {
    toast('该目录已在工作区列表中', 'info')
    cancelAddWs()
    return
  }
  const ws = {
    path: p,
    name: addWsName.value.trim() || basename(p) || p,
    // 存的不是 emoji 而是「图标名」：渲染处统一走 <Icon name="folder">
    icon: 'folder'
  }
  workspaces.value = [...workspaces.value, ws]
  saveWorkspaces()
  cancelAddWs()
  wsOpen.value = false
  await switchWorkspace(ws)
  toast(`已添加工作区：${ws.name}`)
}

async function switchWorkspace(w) {
  currentWorkspace.value = w
  saveWorkspaces()
  wsOpen.value = false
  // 切工作区 = 把树的根重置为工作区根，并清掉展开缓存
  Object.keys(treeMap).forEach(k => delete treeMap[k])
  Object.keys(expanded).forEach(k => delete expanded[k])
  Object.keys(dirError).forEach(k => delete dirError[k])
  filter.value = ''
  try {
    await openDir(w.path)
    // 树根也走数据加载（openDir 只填了 state.tree，树要用 treeMap）
    expanded[w.path] = true
    await loadDir(w.path, true)
    syncSelection()
    toast(`已切换到工作区：${w.name}`)
  } catch (e) {
    toast('切换工作区失败：' + e.message, 'error', 4200)
  }
}

async function removeWorkspace(w) {
  const ok = await confirmBox({
    title: '移除工作区',
    message: `从列表中移除「${w.name}」？不会删除磁盘上的文件。`,
    confirmText: '移除',
    danger: true
  })
  if (!ok) return
  workspaces.value = workspaces.value.filter(x => x.path !== w.path)
  if (currentWorkspace.value && currentWorkspace.value.path === w.path) {
    currentWorkspace.value = null
  }
  saveWorkspaces()
  toast('已移除工作区')
}

// 确保至少有一个工作区：没有用户数据时，把当前目录作为默认工作区。
// 目录可能晚于本组件挂载才由 App.init() 填好，因此这个函数可重复调用（幂等）。
function ensureInitialWorkspace() {
  if (workspaces.value.length) return
  const dir = state.currentDir || state.cwd
  if (!dir) return
  const ws = { path: dir, name: basename(dir) || dir, icon: 'folder' }
  workspaces.value = [ws]
  currentWorkspace.value = ws
  saveWorkspaces()
}

const navInput = ref('')
// 「⌄ 更多」下拉开关：收纳低频项（隐藏项 / 最近访问 / 复制路径），不再各占一行
const moreOpen = ref(false)
const selAgent = ref('')
const selModel = ref('')
const filter = ref('')
const roots = ref([])
const loading = ref(false)
const collapsed = ref(false)
const showBind = ref(false)
const pathFocus = ref(false)
const navEl = ref(null)
const filterEl = ref(null)
const treeEl = ref(null)
const cursor = ref(-1)
const avail = reactive({})
const loadingDirs = reactive({})
// treeMap: dir -> 该目录的**完整子项**（目录 + 文件），这是递归树的数据源。
// 与旧的 childrenMap 差别：旧版只存子目录，文件另开一个平铺分组；
// 现在文件与目录同层，才叫「树」。
const treeMap = reactive({})
// loadedDirs: 已经**成功**请求过的目录（空目录也记）。
// 与 treeMap 分开的原因：treeMap[dir] 可能是失败时写入的 []，
// 两者混用会导致「要么永不重试、要么疯狂重试」。
const loadedDirs = reactive({})
// expanded: dir -> true（展开状态必须跨层级共享，否则深层节点重建就丢了）
const expanded = reactive({})
const dirError = reactive({})
const rootOpen = ref(true)
const menu = ref({ show: false, x: 0, y: 0, path: '', kind: 'dir', file: null })
// 分组折叠状态。v3.6.0 删掉了 tree / files 两个键：
// 「子目录」与「文件」两个平铺分组已被递归树取代（文件现在长在树里），
// 留着旧键会让 localStorage 里的历史状态看起来还管用，实际什么都不控制。
const showGroup = reactive({ bound: true, recent: true, artifacts: false })
const recentDirs = ref([])

// ---------- 排序与列设置（v4.1.2） ----------
// sort: { key, dir }；key 见 ui/fileSort.js 的 SORT_FIELDS。
// 默认仍是「名称升序」——老用户不该被默认值改变打乱肌肉记忆。
const sort = reactive(loadSort())
const sortOpen = ref(false)
// showMeta：行内第二行（时间 / Agent 标签）。默认开，与文件管理器的「详细信息」
// 视图同档；窄侧栏里关掉就退回单行，行高更紧凑。
const showMeta = ref(loadMetaPref())

function loadSort() {
  try {
    const raw = JSON.parse(localStorage.getItem(SORT_KEY) || 'null')
    if (raw && typeof raw === 'object') {
      return { key: normalizeSortKey(raw.key), dir: raw.dir === 'desc' ? 'desc' : 'asc' }
    }
  } catch {}
  return { key: 'name', dir: 'asc' }
}
function saveSort() {
  try { localStorage.setItem(SORT_KEY, JSON.stringify({ key: sort.key, dir: sort.dir })) } catch {}
}
function loadMetaPref() {
  try {
    const v = localStorage.getItem(META_KEY)
    return v === null ? true : v === '1'
  } catch { return true }
}
function saveMetaPref() {
  try { localStorage.setItem(META_KEY, showMeta.value ? '1' : '0') } catch {}
}

// 当前排序列的中文名（工具栏按钮上的文字）
const sortLabel = computed(() => {
  const f = SORT_FIELDS.find(x => x.key === sort.key)
  return f ? f.label : '文件名'
})
// 方向只用于 title/无障碍文本；视觉上是 Icon 的 chevron 旋转
const sortArrow = computed(() => (sort.dir === 'desc' ? '降序' : '升序'))

// 点同一列 → 翻转方向；点另一列 → 切过去并用「升序」。
// 为什么切换列不用降序：文件管理器（资源管理器/Finder）都是这样，
// 用户第一次点「大小」想看小的有哪些，不是最大的那个。
function setSort(key) {
  if (sort.key === key) {
    sort.dir = sort.dir === 'asc' ? 'desc' : 'asc'
  } else {
    sort.key = normalizeSortKey(key)
    sort.dir = 'asc'
  }
  saveSort()
  sortOpen.value = false
}
function toggleMeta() {
  showMeta.value = !showMeta.value
  saveMetaPref()
}

// sortedItems：给 TreeBranch 用的已排序列表。
// 逐目录缓存结果会让「改排序后整棵树不刷新」成为常见坑，
// 这里用 computed 依赖 sort 与 treeMap，改排序自动全树重排。
function sortedItems(dir) {
  return sortEntries(treeMap[dir] || [], sort)
}

// 最近访问：排除当前目录（它已作为树根展示），避免视觉重复
const recentVisible = computed(() =>
  recentDirs.value.filter(d => d && d !== state.currentDir)
)

// ---------- 基础派生 ----------
// pathPlaceholder 让路径输入框贴着「工作区」语义：
// 在工作区内时提示「工作区内路径」，否则提示可输入绝对路径。
// 这是把「工作区」做成真实概念的一部分——用户不需要时刻记住自己在哪个盘。
const pathPlaceholder = computed(() => {
  if (currentWorkspace.value) {
    return `工作区内路径（${currentWorkspace.value.name}，回车跳转）`
  }
  return '输入绝对路径回车跳转'
})

// toolPlaceholder 是合并后的单框提示。
// 必须同时说清两件事（搜 / 跳），否则用户会以为它只能搜索 —— 那正是
// 把两个框合并后最容易丢的能力。也保留「路径」「回车跳转」字样：
// 既有断言（v28-features）读这个 placeholder 来确认路径跳转还在。
const toolPlaceholder = computed(() => {
  const ws = currentWorkspace.value ? currentWorkspace.value.name : ''
  return ws
    ? `搜索文件，或输入路径回车跳转（工作区：${ws}）`
    : '搜索文件，或输入绝对路径回车跳转'
})

const dirsOnly = computed(() => {
  const kw = filter.value.trim().toLowerCase()
  const list = state.tree.filter(i => i.isDir)
  if (!kw) return list
  return list.filter(i => i.name.toLowerCase().includes(kw))
})

// 文件不再单独成列表：它们现在是树的一个节点（与目录同层），
// 所以不再需要 filesShown 这个「平铺文件」的派生数据。

// 文件图标按类型给，让用户一眼分清「能预览的」和「只能外部打开的」。
// 用图标的另一个原因：左侧文件很多时，纯文字列表读起来很累。
// 图标映射统一放在 ui/fileIcon.js：目录树 / 预览 / 搜索 / 生成物必须同一套，
// 否则同一个 .md 会在左边是文档图标、右边是别的图标。
// 这里只保留一个薄包装，供模板里 fileIcon(f) 调用。
function fileIcon(f) {
  return iconFor(f)
}
function fmtBytes(n) {
  return fmtBytesShared(n)
}

// pickFile 选中文件 → 右侧预览。不改变 currentDir：
// 用户是在「看当前目录里的某个文件」，不是「进入一个新目录」。
function pickFile(f) {
  if (!f) return
  selectFile(f)
}

// ---------- Agent 生成的文件 ----------

// 生成物也跟随左侧搜索框：用户搜 "report" 时，
// 「文件」分组会过滤而「Agent 生成」不过滤，会看起来像搜索坏了。
const artifactsShown = computed(() => {
  const kw = filter.value.trim().toLowerCase()
  const list = state.artifacts || []
  if (!kw) return list
  return list.filter(a => (a.name || '').toLowerCase().includes(kw))
})

// pickArtifact 点「Agent 生成」里的文件 = 右侧预览它。
// 与 pickFile 同一条路径：用户的要求是「右侧可选择左侧文件支持预览」，
// 两个分组不该有两套行为。
function pickArtifact(a) {
  if (!a || !a.path) return
  selectFile({
    path: a.path,
    name: a.name,
    dir: a.dir,
    size: a.size,
    mtime: a.mtime,
    ext: a.ext,
    kind: a.kind,
    isDir: false
  })
}

// srcLabel 标出这条记录从哪来：内置 Agent 写了什么工具、还是扫描发现的。
// 不标的话用户无法判断「这个文件真的是 Agent 生成的吗」。
function srcLabel(a) {
  if (a.source === 'scan') return '扫描'
  return a.tool || '写入'
}

function fmtTime(s) {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return ''
  const p = (x) => String(x).padStart(2, '0')
  return `${d.getMonth() + 1}/${d.getDate()} ${p(d.getHours())}:${p(d.getMinutes())}`
}

async function scanNow() {
  if (!state.currentDir) { toast('先在左侧选择一个目录', 'info'); return }
  const items = await scanArtifacts(120)
  if (state.artifactsError) { toast('扫描失败：' + state.artifactsError, 'error', 4200); return }
  toast(`已扫描：发现 ${items.length} 个最近 2 小时内修改的文件`, 'info', 3200)
}

async function clearArtifactList() {
  const n = state.artifacts.length
  const ok = await confirmBox({
    title: '清空「Agent 生成」列表',
    message: `将移除列表中 ${n} 条记录。\n\n只会清空这份索引，磁盘上的文件不会被删除（想删文件请到目录里操作）。`,
    confirmText: '清空列表'
  })
  if (!ok) return
  try {
    await clearArtifacts(state.currentDir)
    toast(`已清空 ${n} 条记录（文件仍在磁盘上）`)
  } catch (e) {
    toast('清空失败：' + e.message, 'error', 4200)
  }
}

function artifactReload() {
  loadArtifacts({ dir: state.currentDir })
}

const currentAgent = computed(() => state.agents.find(a => a.id === selAgent.value) || null)
const selAgentMeta = computed(() => state.agents.find(a => a.id === selAgent.value) || null)

const availableModels = computed(() => {
  const set = new Set()
  if (selAgent.value === '__shell__') { set.add('（无模型）'); return [...set] }
  const a = currentAgent.value
  const prov = a && state.providers.find(p => p.id === a.providerId)
  if (prov) (prov.models || []).forEach(m => set.add(m))
  state.providers.filter(p => p.enabled).forEach(p => (p.models || []).forEach(m => set.add(m)))
  if (a && a.model) set.add(a.model)
  if (set.size === 0) set.add('default')
  return [...set]
})

const bound = computed(() => boundFor(state.currentDir))

// direct：当前目录**自己**的绑定（解绑只能删它）；inherited：继承自上级的绑定。
// 两者都在时优先显示（父目录自己的），但必须让用户知道"来源"，否则
// 解绑后仍显示已绑定会让人以为没生效（D-140 / FR-2）。
const directBound = computed(() => directBoundFor(state.currentDir))
const inheritedFrom = computed(() => {
  const b = bound.value
  if (!b) return null
  return directBound.value ? null : b
})

// parentDir 计算当前目录的父目录；已在盘符根/文件系统根时返回 ''（此时不显示「上级」行）。
// 为什么要单独算：goUp() 里用正则去尾段，但「D:\」这种只有盘符的路径必须先判空，
// 否则会给出「D:」这种非法路径并被后端 400。
const parentDir = computed(() => {
  const p = state.currentDir || ''
  if (!p) return ''
  const isWin = p.includes('\\')
  const sep = isWin ? '\\' : '/'
  // 去掉末尾分隔符后再判断（D:\foo\ 与 D:\foo 视为同一层）
  const trimmed = p.replace(/[\\/]+$/, '')
  const parts = trimmed.split(/[\\/]/).filter(Boolean)
  // Windows 盘符根：「D:\」parts=['D:'] → 没有父目录
  if (isWin) {
    if (parts.length <= 1) return ''
    return parts.slice(0, -1).join(sep) + sep
  }
  if (parts.length <= 1) return ''
  return sep + parts.slice(0, -1).join(sep)
})

const boundDirs = computed(() => {
  const agents = {}
  state.agents.forEach(a => { agents[a.id] = a })
  // 当前目录已作为「树根」单独展示，不能再出现在「已绑定目录」分组里：
  // 否则同一个目录在侧栏出现两次，且点它时面包屑毫无变化，看起来像「点了没反应」。
  const cur = normalizePath(state.currentDir)
  return (state.config.tree || [])
    .filter(n => n.path && normalizePath(n.path) !== cur)
    .map(n => ({
      ...n,
      agentIcon: agentIcon(n.agentId)
    }))
    .sort((a, b) => a.path.localeCompare(b.path))
})

const crumbs = computed(() => {
  const p = state.currentDir || ''
  if (!p) return []
  const isWin = p.includes('\\')
  const parts = p.split(/[\\/]/).filter(Boolean)
  const out = []
  let acc = isWin ? '' : '/'
  parts.forEach((part, i) => {
    acc = isWin ? (i === 0 ? part + '\\' : acc.replace(/[\\/]$/, '') + '\\' + part)
                : (acc === '/' ? '/' + part : acc + '/' + part)
    out.push({ name: part, path: acc })
  })
  return out
})

// 层级过深时折叠中间段。规则：<=4 级全显示；>4 级显示「首 + … + 末三级」。
// 之前用 <=3 会太早折叠，把「D:\coding\融合Agent\_META」这种常见 4 级路径折成「D: › … › _META」，
// 看起来像路径丢了中间段，容易误读。
const visibleCrumbs = computed(() => {
  const all = crumbs.value
  if (all.length <= 4) return all
  const head = all[0]
  const tail = all.slice(-3)
  return [head, { ellipsis: true, hidden: all.length - 4 }, ...tail]
})

// 搜索：把**已加载的树**摊平后过滤（目录与文件都参与）。
//
// 为什么搜「已加载」而不是全盘递归：全盘扫描可能几十万文件，
// 与「在当前项目里快速找一个」的诉求不成比例。树里展开过的都能搜到。
const matches = computed(() => {
  const kw = filter.value.trim().toLowerCase()
  if (!kw) return []
  const out = []
  const seen = new Set()
  const walk = (dir, base) => {
    for (const it of treeMap[dir] || []) {
      if (seen.has(it.path)) continue
      seen.add(it.path)
      const rel = base ? base + '/' + it.name : it.name
      if (it.name.toLowerCase().includes(kw)) out.push({ ...it, rel })
      if (it.isDir && treeMap[it.path]) walk(it.path, rel)
    }
  }
  walk(treeRootPath.value, '')
  // 树的根本身也可能匹配（例如工作区名就叫 docs）
  const rootName = basename(treeRootPath.value)
  if (rootName && rootName.toLowerCase().includes(kw)) {
    out.unshift({ name: rootName, path: treeRootPath.value, isDir: true, rel: rootName, agentId: '' })
  }
  // 排序：目录在前，再按**当前排序列**。
  // 早期这里固定「按 rel 长度」（越短越相关），但用户切到「修改时间」后
  // 搜索命中仍按长度排，看起来像排序开关对搜索无效。现在跟随主排序。
  // 例外：按名称时保留「短 rel 更相关」的直觉——搜索是靠名字找的，
  // 命中在浅层/名字更短的那个通常就是用户要的。
  const sortKey = sort.key
  out.sort((a, b) => {
    if (!!a.isDir !== !!b.isDir) return a.isDir ? -1 : 1
    if (sortKey === 'name') return String(a.rel).length - String(b.rel).length
    return 0
  })
  const ordered = sortKey === 'name' ? out : sortEntries(out, sort)
  return ordered.slice(0, 200)
})

// ---------- 树形数据（v3.6.0） ----------

// treeRootPath：树的唯一根。
//
// 规则：**当前目录在某个工作区之下时，根 = 那个工作区**（保留项目空间感）；
// 否则根 = 当前目录本身（用户用路径框跳到了工作区外面，树必须跟着他走，
// 否则他看到的是另一个项目的树 —— 实测踩到过：跳到临时目录后树还是原项目）。
const treeRootPath = computed(() => {
  const cur = state.currentDir || ''
  if (!cur) {
    return currentWorkspace.value?.path || state.cwd || ''
  }
  // 找包含当前目录的最深工作区
  const norm = (s) => String(s || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
  const nCur = norm(cur)
  let best = ''
  for (const w of workspaces.value) {
    const nw = norm(w.path)
    if (!nw) continue
    if (nCur === nw || nCur.startsWith(nw + '/')) {
      if (nw.length > best.length) best = w.path
    }
  }
  if (best) return best
  // 当前目录在工作区之外：以它自己为根
  return cur
})

// rootNode：给递归组件的根节点对象（需要 name/agentId 等字段）。
//
// 注意不要从 dirsOnly（当前目录的子项列表）里找：路径框跳到工作区外时
// state.tree 可能还是旧目录的内容，找不到就会返回 null → 整棵树不渲染
// （实测踩到：树根名字对，但树是空的）。
const rootNode = computed(() => {
  const p = treeRootPath.value
  if (!p) return null
  const b = boundFor(p)
  return {
    name: basename(p) || p,
    path: p,
    isDir: true,
    agentId: b?.agentId || '',
    agent: b?.agent || '',
    agentIcon: b?.agentId ? agentIcon(b.agentId) : ''
  }
})
// ⚠ 不要在这里加 `window.__faTree = { treeRootPath, rootNode }` 之类的调试出口。
// computed 一旦被挂到 window 上，Vue 的 devtools / 全局处理器会把它当组件实例，
// 去读内部的 `Symbol(_vei)`，直接抛 `TypeError` 并**打断整个侧栏渲染**（实测踩到）。
// 要看运行时状态请用 Playwright 的 `page.on('pageerror')` 或 Vue devtools 的组件树。

// items(dir) 返回**当前排序后**的子项。
//
// 为什么排序放在这里而不是在 loadDir 里排一次：
//   loadDir 只在加载时跑，用户改排序不会重新请求（也不该重新请求）。
//   放在 getter 里，排序一变所有已展开层自动重排，且 keyboard 导航
//   （flatRows 依赖 items）与显示顺序天然一致——否则方向键会按旧顺序跳。
function items(dir) { return sortedItems(dir) }
// loaded 判断「这个目录已经成功请求过一次」。
//
// 为什么不能用「treeMap[dir] 是否为空数组」：空目录也是合法结果，
// 若用「非空」判断，空目录会每次渲染都重新请求（打爆后端）；
// 但若用「键存在」判断，失败时写入的 [] 又会让它永不重试。
// 所以单独用一个集合记「成功过」，失败时不写入。
function loaded(dir) { return loadedDirs[dir] === true }
function isOpen(dir) { return !!expanded[dir] }

// clearTreeCache：丢掉「数据」与「已加载标记」两件事。
//
// 必须成对清。踩过的坑：只清 treeMap 不清 loadedDirs，下一次 loadDir(dir)
// 会因 loaded(dir) 为真直接 return，界面就少了那几层（刷新后 4 层变 2 层），
// 搜索也搜不到那些目录里的文件 —— 两个看起来不相关的症状，同一个根因。
function clearTreeCache() {
  Object.keys(treeMap).forEach(k => delete treeMap[k])
  Object.keys(loadedDirs).forEach(k => delete loadedDirs[k])
  Object.keys(dirError).forEach(k => delete dirError[k])
}

const rootChildren = computed(() => items(treeRootPath.value))
const rootChildCount = computed(() => rootChildren.value.length)
const expandedCount = computed(() => Object.keys(expanded).filter(k => expanded[k]).length)

// loadDir 读取某个目录的完整子项（目录 + 文件）。
//
// 一次只读一层：深目录树一次拉全量会很慢（而且大多数节点用户根本不展开）。
async function loadDir(dir, force = false) {
  if (!dir) return
  if (loadingDirs[dir]) return
  // 成功请求过就不重复；失败过（loadedDirs 未置位）允许重试。
  if (!force && loaded(dir)) return
  loadingDirs[dir] = true
  delete dirError[dir]
  try {
    const res = await api.tree(dir, state.showAll)
    // 后端已按「目录在前、名称升序」返回；这里**不再排一次**。
    // 显示顺序统一由 ui/fileSort.sortEntries 决定（用户可切字段/方向），
    // 在加载时再排一遍只会让「改排序没生效」这种 bug 更难查。
    const list = (res.items || []).slice()
    // 目录补上绑定信息（用于显示 agent 标签与图标）
    for (const it of list) {
      if (!it.isDir) continue
      const b = boundFor(it.path)
      if (b) { it.agentId = b.agentId; it.agent = b.agent; it.agentIcon = agentIcon(b.agentId) }
    }
    treeMap[dir] = list
    loadedDirs[dir] = true
  } catch (e) {
    treeMap[dir] = treeMap[dir] || []
    // 失败时不置 loadedDirs：下次展开/刷新会重试，不会永久空白
    dirError[dir] = e.message
  } finally {
    delete loadingDirs[dir]
  }
}

async function reloadDir(dir) {
  if (!dir) return
  delete treeMap[dir]
  delete loadedDirs[dir]
  await loadDir(dir, true)
}

// toggle 只展开/折叠，**不改变当前目录**。
// 这是文件管理器的标准语义：想看一眼子目录，不该顺手把工作目录切走。
async function toggleDir(dir) {
  if (expanded[dir]) { expanded[dir] = false; return }
  expanded[dir] = true
  await loadDir(dir)
}

// expandTo 展开「从根到 target 的祖先链」，让某个路径在树里可见。
// 只展开这一条链，不展开兄弟目录（否则会把用户滚动的视野冲走）。
async function expandTo(target) {
  const root = treeRootPath.value
  if (!root || !target) return
  const norm = (s) => String(s || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
  const nRoot = norm(root)
  const nTarget = norm(target)
  if (!(nTarget === nRoot || nTarget.startsWith(nRoot + '/'))) return
  let acc = root
  await loadDir(acc)
  const rel = nTarget.slice(nRoot.length).replace(/^\/+/, '')
  for (const part of rel ? rel.split('/') : []) {
    const hit = items(acc).find(k => k.isDir && norm(k.name) === part)
    if (!hit) return
    expanded[acc] = true
    acc = hit.path
    await loadDir(acc)
  }
  expanded[acc] = true
}

// collapseAll 只留根（深目录里迷路时的脱身方式）
//
// 「留根」的具体含义：根**保持展开**，把根以下所有层收起。
// 若连根也收起，树体就整片空白、连第一层都看不见 —— 那不像折叠，像出错。
function collapseAll() {
  const root = treeRootPath.value
  for (const k of Object.keys(expanded)) expanded[k] = false
  if (root) { expanded[root] = true; loadDir(root) }
  treeCollapsedNotify()
}

function treeCollapsedNotify() {
  // 侧栏滚动回到顶部：折叠后用户应该从根重新看
  nextTick(() => { if (treeEl.value) treeEl.value.scrollTop = 0 })
}

// switchTreeRoot：把整棵树的根切到另一个目录（已绑定目录 / 最近访问的点击行为）
async function switchTreeRoot(path) {
  if (!path) return
  // 切根 = 同时把当前目录也切过去（否则树的根与「当前目录」两套语义会打架）
  await selectDir(path)
  const ws = workspaces.value.find(w => normalizePath(w.path) === normalizePath(path))
  if (ws) { currentWorkspace.value = ws; saveWorkspaces() }
  Object.keys(expanded).forEach(k => delete expanded[k])
  expanded[path] = true
  await loadDir(path)
  await expandTo(state.currentDir)
}

// 根变化（切工作区 / 路径框跳到别处 / 当前目录换项目）→ 立即加载那一层。
// 没有这个 watch，树会停在旧项目的缓存上：
// rootPath 变了但 treeMap 里根本没有新根的数据，界面就是一片空白（实测踩到）。
watch(treeRootPath, async (root, prev) => {
  if (!root || root === prev) return
  // 换根时清掉旧缓存，避免两个项目的层级混在一起
  clearTreeCache()
  for (const k of Object.keys(expanded)) {
    // 只保留新根之下的展开状态（同项目内切子目录时不该丢）
    const norm = (s) => String(s || '').replace(/\\/g, '/').toLowerCase()
    if (!norm(k).startsWith(norm(root))) delete expanded[k]
  }
  expanded[root] = true
  await loadDir(root, true)
  await expandTo(state.currentDir)
}, { immediate: false })

// 给递归组件用的上下文：所有状态与回调都从这里进，组件自己不需要知道 store。
const treeCtx = {
  loading: loadingDirs,
  error: dirError,
  currentDir: computed(() => state.currentDir),
  selectedPath: computed(() => state.selectedFile?.path || ''),
  cursorPath: computed(() => {
    const rows = flatRows.value
    const it = rows[cursor.value]
    return it ? it.path : ''
  }),
  items,
  loaded,
  isOpen,
  toggle: toggleDir,
  reload: reloadDir,
  // 点目录名 = 设为当前目录 + 展开
  onDirClick: async (dir) => {
    await selectDir(dir.path)
    if (!expanded[dir.path]) await toggleDir(dir.path)
  },
  // 双击目录 = 同上（保留老习惯；单击已经生效，这里只是确保展开）
  onDirDblClick: async (dir) => {
    if (!expanded[dir.path]) await toggleDir(dir.path)
  },
  onFileClick: (f) => pickFile(f),
  onMenu: (e, path) => openMenu(e, path),
  onFileMenu: (e, f) => openFileMenu(e, f),
  fileIcon,
  // 格式化函数与「显示元信息」开关挂在 ctx 上，TreeBranch 才能拿到。
  // （递归组件不经过 props 链传这些，用 ctx 共享是最省改动的方式。）
  fmtBytes: fmtBytesShared,
  fmtListTime,
  fmtFullTime,
  ctimeIsReal,
  showMeta
}

// 兼容旧的函数名（键盘导航与搜索仍在用）
function depthOf(p) {
  const cur = treeRootPath.value || ''
  if (!p || !cur) return 0
  const norm = s => s.replace(/[\\/]+/g, '/').replace(/\/+$/, '')
  const rel = norm(p).slice(norm(cur).length).replace(/^\/+/, '')
  return rel ? rel.split('/').length - 1 : 0
}

function onItemClick(item) {
  selectDir(item.path)
}

// ---------- 导航 ----------
function syncSelection() {
  const b = bound.value
  if (b) { selAgent.value = b.agentId; selModel.value = b.model || ''; return }
  if (!selAgent.value && state.agents.length) {
    const def = state.agents[0]
    selAgent.value = def.id
    selModel.value = def.model || ''
  }
}

function pushRecent(dir) {
  if (!dir) return
  // 首次进入的默认目录不算「最近访问」，只有用户主动切换才记录
  const list = recentDirs.value.filter(d => d !== dir)
  list.unshift(dir)
  recentDirs.value = list.slice(0, 6)
  try { localStorage.setItem(RECENT_KEY, JSON.stringify(recentDirs.value)) } catch (e) { /* ignore */ }
}

function clearRecent() {
  recentDirs.value = []
  try { localStorage.removeItem(RECENT_KEY) } catch (e) { /* ignore */ }
  toast('已清空最近访问')
}

async function reload() {
  loading.value = true
  try {
    // 刷新 = 重读树根这一层 + 保留其它已展开层的展开状态（只清数据，不折叠）
    await openDir(state.currentDir)
    const keep = Object.keys(expanded).filter(k => expanded[k])
    clearTreeCache()
    syncSelection()
    // 重新加载刚才展开的那些层：用户点刷新是想看到变化，不是想丢失位置
    await loadDir(treeRootPath.value, true)
    for (const p of keep) {
      if (normalizePath(p) === normalizePath(treeRootPath.value)) continue
      expanded[p] = true
      await loadDir(p)
    }
    await expandTo(state.currentDir)
    toast('已刷新目录')
  } catch (e) {
    toast('读取目录失败：' + e.message, 'error', 4000)
  } finally {
    loading.value = false
  }
}

// selectDir：把某个目录设为当前目录。
//
// 与旧实现的关键差别：现在会**同步展开树到该目录**（expandTo），
// 否则用户从「最近访问」或路径框跳过去后，树里看不到自己在哪里。
async function selectDir(path) {
  if (!path) return
  try {
    await openDir(path)
    pushRecent(path)
    syncSelection()
    await expandTo(path)
  } catch (e) {
    toast('进入目录失败：' + e.message, 'error', 4000)
  }
}

async function jump(path) {
  try {
    await openDir(path)
    pushRecent(path)
    syncSelection()
    await expandTo(path)
  } catch (e) {
    toast('跳转失败：' + e.message, 'error', 4000)
  }
}

function goUp() {
  if (!state.currentDir) return
  // 已在盘符根/文件系统根：给出明确反馈，而不是静默无反应或跳到非法路径。
  if (!parentDir.value) {
    toast('已经是最上层目录了', 'info')
    return
  }
  jump(parentDir.value)
}

// onToolEnter 是 v4.1.0 合并搜索框与路径框后的单入口行为。
//
// 判断顺序（用户视角）：
//   1. 看起来像绝对路径（含盘符 / 以 / 或 ~ 开头 / 含分隔符且本地存在）→ 跳转
//   2. 否则当作过滤词（filter 已经双向绑定，无需额外动作）
//
// 为什么不是"两个输入框"：原界面同时有路径框和搜索框，用户要先判断"我该用哪个"；
// 合并后一个框既能找也能去，判断成本消失。匹配失败也不清空输入（用户可能想改）。
async function onToolEnter() {
  const v = filter.value.trim()
  if (!v) return
  const looksPath = /^[A-Za-z]:[\\/]/.test(v) || v.startsWith('/') || v.startsWith('~') || v.startsWith('\\\\')
  if (!looksPath) return // 纯过滤词：保持过滤态，不跳转
  let target = v
  if (target === '~' || target.startsWith('~/') || target.startsWith('~\\')) {
    const home = roots.value.find(r => r.name === '主目录')?.path
    if (home) target = home + target.slice(1)
  }
  await jump(target)
  filter.value = ''
}

async function navTo() {
  let v = navInput.value.trim()
  if (!v) return
  // 支持 ~ 与 %USERPROFILE% 展开，避免用户手动拼长路径
  if (v === '~' || v.startsWith('~/') || v.startsWith('~\\')) {
    const home = roots.value.find(r => r.name === '主目录')?.path
    if (home) v = home + v.slice(1)
  }
  await jump(v)
  navInput.value = ''
}

function jumpRoot(e) {
  const p = e.target.value
  if (p) jump(p)
  e.target.value = ''
}

function copyPath() {
  const p = state.currentDir
  if (!p) { toast('当前没有选中目录', 'info'); return }
  navigator.clipboard.writeText(p)
    .then(() => toast('已复制路径'))
    .catch(() => toast('复制失败：浏览器拒绝剪贴板访问', 'error'))
}

// ---------- 收起 / 展开 ----------
function toggleCollapse() {
  collapsed.value = !collapsed.value
  try { localStorage.setItem(COLLAPSE_KEY, collapsed.value ? '1' : '0') } catch (e) { /* ignore */ }
}

function expandAndSearch() {
  collapsed.value = false
  try { localStorage.setItem(COLLAPSE_KEY, '0') } catch (e) { /* ignore */ }
  nextTick(() => { if (filterEl.value) filterEl.value.focus() })
}

// 收起态点「工作区」：展开侧栏并打开工作区下拉
function expandAndOpenWs() {
  collapsed.value = false
  try { localStorage.setItem(COLLAPSE_KEY, '0') } catch (e) { /* ignore */ }
  nextTick(() => { wsOpen.value = true })
}

// 键盘导航用的扁平序列：按「屏幕上从上到下」的顺序摊平整棵树。
//
// 必须与渲染顺序一致（目录在前、文件在后），否则方向键会跳到看不见的地方。
const flatRows = computed(() => {
  const out = []
  const walk = (dir) => {
    for (const it of treeMap[dir] || []) {
      out.push(it)
      if (it.isDir && expanded[it.path]) walk(it.path)
    }
  }
  if (rootOpen.value && treeRootPath.value) walk(treeRootPath.value)
  return out
})

// 当前目录可能不在 flatRows 里（例如它来自「最近访问」或上层跳转），
// 此时退化为「取它在树中的上级位置」，保证方向键始终可用。
function navAnchorIndex(rows) {
  const idx = rows.findIndex(i => i.path === state.currentDir)
  if (idx >= 0) return idx
  const cur = normalizePath(state.currentDir)
  let best = -1
  let bestLen = -1
  rows.forEach((r, i) => {
    const p = normalizePath(r.path)
    if (cur === p || cur.startsWith(p + '/')) {
      if (p.length > bestLen) { best = i; bestLen = p.length }
    }
  })
  return best
}

function normalizePath(p) {
  return String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}

// ---------- 键盘导航 ----------
function onTreeKey(e) {
  if (filter.value) {
    if (e.key === 'ArrowDown') { e.preventDefault(); cursor.value = Math.min(cursor.value + 1, matches.value.length - 1) }
    if (e.key === 'ArrowUp') { e.preventDefault(); cursor.value = Math.max(cursor.value - 1, 0) }
    if (e.key === 'Enter' && matches.value[cursor.value]) { e.preventDefault(); selectDir(matches.value[cursor.value].path) }
    return
  }
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault()
    // 用「包含展开子层」的序列，否则光标到子项后无法继续向下
    const rows = flatRows.value
    if (!rows.length) {
      // 当前目录没有子目录时，退回上级列表，避免方向键「卡死」
      if (e.key === 'ArrowUp') goUp()
      else toast('此目录没有子目录，按 ← 可返回上级', 'info', 1800)
      return
    }
    const idx = navAnchorIndex(rows)
    const next = e.key === 'ArrowDown'
      ? (idx < 0 ? 0 : Math.min(idx + 1, rows.length - 1))
      : (idx <= 0 ? 0 : idx - 1)
    if (rows[next] && rows[next].path !== state.currentDir) selectDir(rows[next].path)
  }
  if (e.key === 'ArrowRight' && state.currentDir) {
    e.preventDefault()
    // → 展开当前目录（不切换选择）
    if (!expanded[state.currentDir]) toggleDir(state.currentDir)
  }
  if (e.key === 'ArrowLeft' && state.currentDir) {
    e.preventDefault()
    // ← 先折叠，已折叠则回到上级（与文件管理器一致）
    if (expanded[state.currentDir]) expanded[state.currentDir] = false
    else goUp()
  }
  if (e.key === 'Enter' && state.currentDir) { e.preventDefault(); openTerminal() }
}

// ---------- 右键菜单 ----------
function openMenu(e, path) {
  menu.value = { show: true, x: e.clientX, y: e.clientY, path, kind: 'dir', file: null }
}
// 文件菜单与目录菜单共用同一套遮罩与坐标逻辑，只靠 kind 区分渲染项。
function openFileMenu(e, f) {
  menu.value = { show: true, x: e.clientX, y: e.clientY, path: f.path, kind: 'file', file: f }
}
// 生成物右键：与「文件」分组共用同一套菜单项。
// 复用而不是另造一套，是因为用户对「这个文件」能做的事完全一样
// （预览 / 外部打开 / 复制路径 / 打开所在目录）。
function openArtifactMenu(e, a) {
  if (!a) return
  menu.value = {
    show: true, x: e.clientX, y: e.clientY, path: a.path, kind: 'file',
    file: { path: a.path, name: a.name, dir: a.dir, size: a.size, mtime: a.mtime, ext: a.ext, kind: a.kind }
  }
}
function closeMenu() { menu.value.show = false }
function menuOpenTerminal() { const p = menu.value.path; closeMenu(); selectDir(p).then(openTerminal) }
function menuBind() { const p = menu.value.path; closeMenu(); selectDir(p).then(bindDir) }
function menuCopyPath() {
  const p = menu.value.path
  closeMenu()
  navigator.clipboard.writeText(p).then(() => toast('已复制路径')).catch(() => toast('复制失败', 'error'))
}
function menuReveal() { const p = menu.value.path; closeMenu(); selectDir(p) }

function menuPreviewFile() {
  const f = menu.value.file
  closeMenu()
  if (f) pickFile(f)
}
function menuOpenFileExternal() {
  const f = menu.value.file
  closeMenu()
  if (!f) return
  fileApi.open(f.path)
    .then(() => toast('已用默认应用打开：' + f.name))
    .catch(e => toast('打开失败：' + e.message, 'error', 4600))
}
function menuCopyFilePath() {
  const f = menu.value.file
  closeMenu()
  if (!f) return
  navigator.clipboard.writeText(f.path)
    .then(() => toast('已复制文件路径'))
    .catch(() => toast('复制失败', 'error'))
}
// 「打开所在目录」= 让右侧显示同目录下的其它文件，而不是跳到别处：
// 用户点这个动作通常想看「这个文件旁边还有什么」。
function menuRevealFileInDir() {
  const f = menu.value.file
  closeMenu()
  if (!f) return
  pickFile(f)
  toast('已在右侧打开该文件', 'info', 1800)
}

// ---------- 绑定 ----------
function providerForModel(model, fallback) {
  if (model) {
    const p = state.providers.find(x => (x.models || []).includes(model))
    if (p) return p.id
  }
  return fallback || ''
}

async function bindDir() {
  if (!state.currentDir) return
  const a = currentAgent.value
  const model = selModel.value || a?.model || ''
  try {
    const cfg = await api.config()
    // 与 unbindDir 同理：必须用 normalizePath 比较，否则同一目录会在 tree 里
    // 出现两条记录（一条正斜杠、一条反斜杠）。D-140
    const target = normalizePath(state.currentDir)
    const tree = (cfg.tree || []).filter(n => normalizePath(n.path) !== target)
    tree.push({
      path: state.currentDir,
      agentId: selAgent.value,
      agent: a?.name || selAgent.value,
      model,
      provider: providerForModel(model, a?.providerId)
    })
    await api.saveTree(tree)
    state.config = await api.config()
    toast(`已绑定：${a?.name || selAgent.value} / ${model || '默认模型'}`)
  } catch (e) {
    toast('绑定失败：' + e.message, 'error', 4200)
  }
}

async function unbindDir() {
  try {
    const cfg = await api.config()
    // 必须用 normalizePath 比较，不能直接比较原始字符串。
    // 真实缺陷（2026-11-17 全量回归暴露）：面包屑的 title 用正斜杠（D:/coding/proj），
    // 而存盘里的 path 用反斜杠（D:\coding\proj）；界面「是否已绑定」走的是 normalizePath，
    // 所以显示"已绑定"；但这里用 !== 比较永远不相等 → 那条记录删不掉 →
    // 点「解绑」看起来毫无反应（且 toast 还说"已解除绑定"）。D-140
    const target = normalizePath(state.currentDir)
    const before = (cfg.tree || []).length
    const tree = (cfg.tree || []).filter(n => normalizePath(n.path) !== target)
    await api.saveTree(tree)
    state.config = await api.config()
    syncSelection()
    const removed = before - tree.length
    if (removed > 0) toast('已解除绑定')
    else {
      // 没删掉就必须说清楚，不能假报成功
      toast('当前目录没有直接绑定，无需解绑（可能继承自上级）', 'info', 3600)
    }
  } catch (e) {
    toast('解绑失败：' + e.message, 'error', 4200)
  }
}

function openTerminal() {
  const a = currentAgent.value
  const model = selModel.value || a?.model || ''
  const dir = state.currentDir || state.cwd
  if (!dir) { toast('请先选择目录', 'info'); return }
  if (selAgent.value === '__shell__') {
    openTab({ dir, agentId: '__shell__', agent: 'Shell', model: '', provider: '', title: basename(dir) || 'Shell' })
    toast('已打开纯 Shell 终端')
    return
  }
  openTab({
    dir,
    agentId: selAgent.value,
    agent: a?.name || 'Shell',
    model,
    provider: providerForModel(model, a?.providerId),
    title: basename(dir) || '终端'
  })
  toast(`已打开终端：${a?.name || 'Shell'}`)
}

function shortPath(p) {
  const parts = (p || '').split(/[\\/]/).filter(Boolean)
  return parts.length <= 2 ? p : '…\\' + parts.slice(-2).join('\\')
}

// highlight 把搜索关键词包成 <mark>。
// 先 escape 再替换，避免目录名里的 < > & 被当作 HTML 注入。
function highlight(text) {
  const raw = String(text || '')
  const esc = raw.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
  const kw = filter.value.trim()
  if (!kw) return esc
  const safeKw = kw.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return esc.replace(new RegExp('(' + safeKw + ')', 'gi'), '<mark>$1</mark>')
}

// ---------- 生命周期 ----------
// 当前目录变化时只同步选择项；「最近访问」只由用户主动跳转写入（见 selectDir/jump）
watch(() => state.currentDir, () => {
  syncSelection()
  ensureInitialWorkspace()
})

// App.init() 可能晚于本组件挂载：目录就绪后补建默认工作区
watch(() => state.cwd, () => { ensureInitialWorkspace() })

watch(selAgent, (id) => {
  const a = state.agents.find(x => x.id === id)
  if (!a || !a.model) return
  const mine = (state.providers.find(p => p.id === a.providerId)?.models || []).includes(selModel.value)
  if (!mine) selModel.value = a.model
})

// 台账刷新的节流：focus + 事件 + 轮询可能同时发生，
// 不去重的话一次 Agent 写文件会打三次请求。
let artifactTimer = 0
let artifactRefreshing = false
let artifactDirty = false

async function refreshArtifacts() {
  if (!state.currentDir) return
  // 并发合并：正在进行中时只标记「还需要再来一次」，不排队
  if (artifactRefreshing) { artifactDirty = true; return }
  artifactRefreshing = true
  try {
    await loadArtifacts({ dir: state.currentDir })
  } finally {
    artifactRefreshing = false
    if (artifactDirty) {
      artifactDirty = false
      refreshArtifacts()
    }
  }
}

function onWinFocus() {
  if (!state.currentDir) return
  refreshArtifacts()
}

function onArtifactsChanged() {
  refreshArtifacts()
}

onMounted(async () => {
  window.addEventListener('keydown', onGlobalKey, true)
  // 「Agent 生成」要跟着 Agent 的写入走：它不是目录快照，所以不能只在进目录时读一次。
  //
  // 三条刷新路径（都只在页面可见时）：
  //   1. 对话页每轮结束会广播 fusionagent:artifacts-changed（最及时）；
  //   2. 窗口重新获得焦点时补一次（切回来就能看到终端里新写的文件）；
  //   3. 10 秒轮询兜底（外部 CLI 在终端里写文件时面板收不到事件）。
  window.addEventListener('focus', onWinFocus)
  window.addEventListener('fusionagent:artifacts-changed', onArtifactsChanged)
  artifactTimer = window.setInterval(() => {
    if (document.hidden) return
    if (!state.currentDir) return
    // 分组收起时不打扰后端：用户没在看，刷新也没人看
    if (!showGroup.artifacts) return
    loadArtifacts({ dir: state.currentDir })
  }, 10000)
  try { roots.value = (await api.roots()).roots || [] } catch (e) { roots.value = [] }
  try {
    collapsed.value = localStorage.getItem(COLLAPSE_KEY) === '1'
    const r = JSON.parse(localStorage.getItem(RECENT_KEY) || '[]')
    if (Array.isArray(r)) recentDirs.value = r.filter(Boolean).slice(0, 6)
    const g = JSON.parse(localStorage.getItem(GROUPS_KEY) || 'null')
    if (g) Object.assign(showGroup, g)
  } catch (e) { /* ignore */ }
  loadWorkspaces()
  // 首次使用：把默认目录记为第一个工作区。
  // 注意：DirectoryTree 可能先于 App.init() 完成挂载，此时 currentDir 还是空，
  // 因此这里等到有目录后再补；同时用 watch 兜住「后到」的情况。
  ensureInitialWorkspace()
  if (currentWorkspace.value && state.currentDir &&
      normalizePath(currentWorkspace.value.path) !== normalizePath(state.currentDir)) {
    // 刷新后把目录恢复到上次的工作区根
    try {
      await openDir(currentWorkspace.value.path)
    } catch (e) {
      // 工作区路径失效（被删/改名）时清空，避免卡在坏状态
      toast('工作区目录不可用，请重新选择', 'error', 4000)
      currentWorkspace.value = null
      saveWorkspaces()
    }
  }
  syncSelection()
  // 初始化递归树：根展开并加载一层。
  // 没有这一步，树区会是一片空白（treeMap 里没有任何数据）。
  const root = treeRootPath.value
  if (root) {
    expanded[root] = true
    await loadDir(root, true)
    await expandTo(state.currentDir)
  }
  Promise.all(state.agents.map(async a => {
    try { avail[a.id] = !!(await api.checkAgent(a.id)).available } catch (e) { avail[a.id] = false }
  }))
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onGlobalKey, true)
  window.removeEventListener('focus', onWinFocus)
  window.removeEventListener('fusionagent:artifacts-changed', onArtifactsChanged)
  if (artifactTimer) { window.clearInterval(artifactTimer); artifactTimer = 0 }
})

// 用户开始搜索时，自动预扫描当前目录下两层，让搜索更有用（否则只能搜到已展开的）
let prefetching = false
watch(filter, async (kw) => {
  const q = kw.trim()
  if (q.length < 1 || prefetching) return
  prefetching = true
  try {
    // 搜索预扫描：只补扫「根下尚未加载的子目录」，两层足够。
    // 说明：树的展开是懒加载的，不预扫的话用户搜 "readme" 只能搜到已展开的。
    const root = treeRootPath.value
    const first = items(root).filter(i => i.isDir && !treeMap[i.path]).slice(0, 12)
    await Promise.all(first.map(it => loadDir(it.path)))
    // 第二层：仅当第一层命中不足时补扫（避免每次都打 20 个请求）
    const hit1 = Object.values(treeMap).flat()
      .filter(c => (c.name || '').toLowerCase().includes(q.toLowerCase())).length
    if (hit1 < 3) {
      const second = Object.values(treeMap).flat()
        .filter(c => c.isDir && !treeMap[c.path]).slice(0, 10)
      await Promise.all(second.map(it => loadDir(it.path)))
    }
  } finally {
    prefetching = false
  }
})

// 分组折叠状态持久化
watch(showGroup, (v) => {
  try { localStorage.setItem(GROUPS_KEY, JSON.stringify(v)) } catch (e) { /* ignore */ }
}, { deep: true })
</script>

<style scoped>
/* ---------- 工作区（平铺列表，参照 DeepSeek Harness） ---------- */
.ws-inline { padding: 7px 8px 5px; border-bottom: 1px solid var(--border); position: relative; }

/* ---------- 「⌄ 更多」下拉（v4.1.0）：低频开关集中收纳 ---------- */
.ws-more { font-size: 11px; }
.more-menu {
  position: absolute; left: 8px; right: 8px; top: calc(100% - 2px); z-index: 30;
  display: flex; flex-direction: column; gap: 1px;
  padding: 6px; border-radius: 8px;
  background: var(--bg-panel); border: 1px solid var(--border-strong, var(--border));
  box-shadow: 0 10px 26px rgba(0, 0, 0, .45);
}
.more-item {
  display: flex; align-items: center; gap: 6px;
  padding: 6px 7px; border: 0; border-radius: 5px;
  background: none; color: var(--text-dim);
  font-size: 11.5px; text-align: left; cursor: pointer;
}
.more-item:hover { background: rgba(255, 255, 255, .06); color: var(--text); }
.more-item input[type="checkbox"] { margin: 0; }
.more-note {
  padding: 5px 7px 2px; font-size: 10px; color: var(--text-mute);
  border-top: 1px solid var(--border); margin-top: 3px;
}

/* ---------- 工具行（v4.1.0：路径 + 隐藏项 + 面包屑 + 搜索 = 1 行） ---------- */
.tool-row {
  display: flex; align-items: center; gap: 5px;
  padding: 6px 8px; border-bottom: 1px solid var(--border);
}
.tool-row .search-ico { font-size: 11px; opacity: .7; flex-shrink: 0; }
.tool-row .filter {
  flex: 1; min-width: 0; border: none; background: transparent;
  padding: 3px 0; font-size: 12px; color: var(--text);
}
.tool-row .filter:focus { box-shadow: none; outline: none; }
.tool-row .icon-btn { flex-shrink: 0; font-size: 11px; padding: 0 2px; }
.tool-row .clear-btn {
  background: none; border: 0; color: var(--text-mute);
  font-size: 13px; line-height: 1; padding: 0 2px; cursor: pointer;
}
/* 视觉隐藏但仍参与布局与可读（不是 display:none）：
   sr-only 保留 innerText / getAttribute，供语义断言使用。
   1×1 + clip 是标准做法；position:absolute 让它不占行高。 */
.sr-only {
  position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px;
  overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0;
}
.ws-inline-head { display: flex; align-items: center; gap: 5px; margin-bottom: 5px; }
.ws-inline-title {
  flex: 1; font-size: 10.5px; letter-spacing: .6px; color: var(--text-mute);
  text-transform: uppercase;
}
.ws-rows { display: flex; flex-direction: column; gap: 2px; max-height: 148px; overflow-y: auto; }
.ws-row {
  display: flex; align-items: center; gap: 6px; padding: 4px 6px;
  border-radius: 6px; cursor: pointer; border: 1px solid transparent;
}
.ws-row:hover { background: rgba(255,255,255,.04); }
.ws-row.on { background: rgba(79,140,255,.13); border-color: rgba(79,140,255,.35); }
.ws-row-name {
  font-size: 12px; font-weight: 600; max-width: 96px;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.ws-row-path {
  flex: 1; min-width: 0; font-size: 10px; color: var(--text-mute);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.ws-row-act {
  opacity: 0; font-size: 12px; color: var(--text-mute); padding: 0 3px; border-radius: 4px;
}
.ws-row:hover .ws-row-act { opacity: 1; }
.ws-row-act:hover { color: var(--red); background: rgba(248,81,73,.12); }
.ws-empty { font-size: 11px; color: var(--text-dim); line-height: 1.7; padding: 5px 2px; display: flex; flex-direction: column; gap: 2px; }
.ws-empty .dim { font-size: 10px; color: var(--text-mute); }

/* 旧版工作区条（保留样式给 − 不再渲染；删掉声明会让 .ws-add 等复用类失样式） */
.ws-bar {
  display: flex; align-items: center; gap: 5px;
  padding: 8px 8px 6px; border-bottom: 1px solid var(--border);
}
.ws-picker {
  flex: 1; min-width: 0; display: flex; align-items: center; gap: 6px;
  background: #0e1116; border: 1px solid var(--border); border-radius: 7px;
  padding: 6px 8px; color: var(--text); font-size: 12.5px; text-align: left;
}
.ws-picker:hover, .ws-picker.open { border-color: var(--accent); }
.ws-ico { font-size: 13px; flex-shrink: 0; }
.ws-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
.ws-count { font-size: 9.5px; color: var(--text-dim); background: rgba(255,255,255,.07); border-radius: 8px; padding: 0 5px; }
.ws-caret { font-size: 9px; color: var(--text-dim); }
.ws-add {
  width: 24px; height: 24px; flex-shrink: 0; border-radius: 6px;
  background: rgba(79,140,255,.12); border: 1px solid rgba(79,140,255,.35);
  color: var(--accent); font-size: 14px; line-height: 1; cursor: pointer;
}
.ws-add:hover { background: rgba(79,140,255,.22); }
.ws-collapse { width: 30px; height: 30px; }

/* 下拉 */
.ws-mask { position: fixed; inset: 0; z-index: 8600; }
.ws-menu {
  position: absolute; left: 8px; top: 46px; width: 300px;
  background: #1b2130; border: 1px solid var(--border); border-radius: 9px;
  box-shadow: 0 16px 40px rgba(0,0,0,.6); padding: 8px; z-index: 8610;
}
.ws-menu-head {
  display: flex; align-items: center; justify-content: space-between;
  font-size: 11px; color: var(--text-dim); padding: 2px 4px 8px;
}
.ws-menu-add { background: none; border: none; color: var(--accent); font-size: 11.5px; padding: 2px 6px; border-radius: 4px; }
.ws-menu-add:hover { background: rgba(79,140,255,.14); }
.ws-list { max-height: 300px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; }
.ws-item {
  display: flex; align-items: center; gap: 7px; padding: 7px 8px; border-radius: 6px;
  cursor: pointer; font-size: 12.5px;
}
.ws-item:hover { background: rgba(255,255,255,.05); }
.ws-item.on { background: rgba(79,140,255,.14); color: var(--accent); }
.ws-item-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ws-item-path { font-size: 9.5px; color: #5b6474; max-width: 110px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ws-item-act {
  width: 16px; height: 16px; border-radius: 3px; display: flex; align-items: center; justify-content: center;
  color: var(--text-dim); font-size: 12px; opacity: 0; flex-shrink: 0;
}
.ws-item:hover .ws-item-act { opacity: 1; }
.ws-item-act:hover { color: var(--red); background: rgba(248,81,73,.16); }
.ws-empty { padding: 14px 8px; text-align: center; font-size: 11.5px; color: var(--text-dim); line-height: 1.8; }

/* 新建工作区：可视化浏览入口 */
.ws-browse {
  display: flex; align-items: center; gap: 8px; width: 100%;
  background: rgba(79,140,255,.1); border: 1px dashed rgba(79,140,255,.45);
  color: var(--text); border-radius: 7px; padding: 8px 10px; font-size: 12px;
  margin: 0 2px 2px;
}
.ws-browse:hover { background: rgba(79,140,255,.18); border-color: var(--accent); }
.ws-browse-ico { font-size: 14px; }
.ws-browse-txt { flex: 1; text-align: left; }
.ws-browse-hint { font-size: 9.5px; color: var(--accent); opacity: .8; }
.ws-add-or { font-size: 10px; color: #6b7280; padding: 2px 4px 0; }

/* 新建工作区面板 */
.ws-add-panel { border-top: 1px solid var(--border); margin-top: 6px; padding-top: 8px; display: flex; flex-direction: column; gap: 7px; }
.ws-add-title { font-size: 11px; color: var(--text-dim); padding: 0 4px; }
.ws-add-row { padding: 0 2px; }
.ws-add-input { width: 100%; font-size: 12px; padding: 6px 8px; }
.ws-add-hint { font-size: 10.5px; color: #6b7280; padding: 0 4px; line-height: 1.9; }
.ws-quick {
  display: inline-block; margin: 0 3px 2px 0; padding: 1px 7px; border-radius: 10px;
  border: 1px solid var(--border); color: var(--text-dim); cursor: pointer; font-size: 10px;
}
.ws-quick:hover { color: var(--accent); border-color: var(--accent); }
.ws-add-actions { display: flex; gap: 6px; padding: 0 2px; }

/* ---------- 收起态 ---------- */
.rail {
  width: 44px; min-width: 44px; background: var(--bg-sidebar);
  border-right: 1px solid var(--border);
  display: flex; flex-direction: column; align-items: center; gap: 4px; padding: 8px 0;
}
.rail-btn {
  width: 30px; height: 30px; border-radius: 7px; border: none; background: transparent;
  color: var(--text-dim); font-size: 13px; display: flex; align-items: center; justify-content: center;
}
.rail-btn:hover { background: rgba(255,255,255,.06); color: var(--accent); }
.rail-btn:disabled { opacity: .4; }
.rail-sep { width: 20px; height: 1px; background: var(--border); margin: 4px 0; }
.rail-spacer { flex: 1; }

/* ---------- 展开态 ---------- */
.sidebar {
  width: 286px; min-width: 286px; background: var(--bg-sidebar);
  border-right: 1px solid var(--border); display: flex; flex-direction: column;
}
.side-head {
  display: flex; align-items: center; gap: 6px; padding: 8px 8px 6px 12px;
  font-size: 11px; color: var(--text-dim); letter-spacing: .3px;
}
.side-title { font-weight: 600; }
.side-count { font-size: 10px; background: rgba(255,255,255,.06); border-radius: 9px; padding: 0 6px; }
.side-head .icon-btn { margin-left: auto; }

.path-row { display: flex; gap: 5px; padding: 0 8px 6px; }
.path-input { flex: 1; min-width: 0; font-size: 12px; padding: 5px 8px; }
.icon-btn {
  background: #0e1116; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; width: 30px; height: 30px; flex-shrink: 0; font-size: 12px;
}
.icon-btn:hover { color: var(--accent); border-color: var(--accent); }
.icon-btn:disabled { opacity: .45; }

.head-row { display: flex; align-items: center; gap: 6px; padding: 0 8px 6px; }
.head-row .sm { padding: 4px 6px; font-size: 11px; }
.grow { flex: 1; min-width: 0; }
.chk { font-size: 11px; color: var(--text-dim); display: flex; align-items: center; gap: 4px; white-space: nowrap; }

.crumbs {
  display: flex; align-items: center; gap: 2px; padding: 0 8px 6px;
  font-size: 11px; color: var(--text-dim); overflow-x: auto; white-space: nowrap;
}
.crumb { cursor: pointer; padding: 1px 3px; border-radius: 3px; }
.crumb:hover { color: var(--accent); background: rgba(79,140,255,.1); }
.crumb.leaf { color: var(--text); font-weight: 500; }
.sep { opacity: .5; }
.ellipsis { cursor: default; letter-spacing: 1px; }
.copy-btn { margin-left: auto; background: none; border: none; color: var(--text-dim); font-size: 11px; padding: 0 2px; }
.copy-btn:hover { color: var(--accent); }
.dim { color: var(--text-dim); }
/* 大目录截断提示：必须显眼到「用户知道要搜索」，但不必刺眼 */
.trunc-hint { color: var(--amber); white-space: nowrap; }
.tiny { font-size: 10.5px; }

.search-row {
  display: flex; align-items: center; gap: 6px; margin: 0 8px 6px;
  background: #0e1116; border: 1px solid var(--border); border-radius: 6px; padding: 0 8px;
}
.search-row:focus-within { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(79,140,255,.1); }
.search-ico { font-size: 10px; opacity: .7; }
.search-row .filter { flex: 1; min-width: 0; border: none; background: transparent; padding: 5px 0; font-size: 12px; }
.search-row .filter:focus { box-shadow: none; }
.clear-btn { background: none; border: none; color: var(--text-dim); font-size: 13px; }
.clear-btn:hover { color: var(--red); }

/* ---------- 树 ---------- */
.tree { flex: 1; padding: 0 4px 8px; outline: none; min-height: 0; }

/* ---------- 排序按钮与下拉（v4.1.2） ---------- */
.sort-btn {
  width: auto; min-width: 30px; padding: 0 6px; gap: 2px;
  display: inline-flex; align-items: center; justify-content: center;
  font-size: 11px;
}
.sort-btn .sort-txt {
  max-width: 3.4em; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.sort-btn .sort-arrow { font-size: 9px; opacity: .8; }
.sort-btn.on { color: var(--accent); border-color: rgba(79,140,255,.5); }
.sort-menu {
  /* 锚在工具行下方。不能用固定 top：工具行上面还有「工作区」块，
     高度随工作区条数变化（1 条 vs 5 条差 4 行），
     写死 top 会让菜单在条数多时盖住工具行、在条数少时下方空一截。 */
  position: absolute; z-index: 40; top: auto; left: 8px; right: 8px;
  background: #12161d; border: 1px solid var(--border); border-radius: 8px;
  box-shadow: 0 10px 26px rgba(0,0,0,.5); padding: 5px;
}
/* 工具行是定位锚点：菜单紧贴它下沿 */
.tool-row.search-row { position: relative; }
.sort-menu { top: 100%; }
.sort-menu-head {
  font-size: 10px; color: var(--text-mute);
  padding: 4px 6px 5px; letter-spacing: .3px;
}
.sort-item {
  display: flex; align-items: center; gap: 6px; width: 100%;
  background: none; border: 0; color: var(--text-dim);
  font-size: 12px; padding: 6px; border-radius: 5px;
  cursor: pointer; text-align: left;
}
.sort-item:hover { background: rgba(255,255,255,.06); color: var(--text); }
.sort-item.on { color: var(--accent); background: rgba(79,140,255,.12); }
.sort-check { width: 12px; flex-shrink: 0; font-size: 11px; }
.sort-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sort-dir { font-size: 10px; opacity: .85; flex-shrink: 0; }
.sort-sep { height: 1px; background: var(--border); margin: 4px 2px; }
.sort-note {
  font-size: 9.5px; color: var(--text-mute);
  padding: 4px 6px 2px; line-height: 1.5;
}
/* 侧栏是 position:relative 的容器，下拉才能相对它定位 */
.sidebar { position: relative; }

/* ---------- 生成物抽屉（v4.1.0）：默认收起，展开才占约 30% ---------- */
.art-drawer {
  flex-shrink: 0; border-top: 1px solid var(--border);
  background: var(--bg-sidebar);
  display: flex; flex-direction: column;
  max-height: 34%;
}
.art-head {
  display: flex; align-items: center; gap: 5px;
  padding: 6px 8px; cursor: pointer;
  font-size: 10.5px; color: var(--text-dim);
}
.art-head:hover { color: var(--text); }
.art-chev { width: 9px; flex-shrink: 0; display: inline-flex; align-items: center; }
/* 折叠箭头统一用 chevron-right + 90° 旋转表示「展开」。
   为什么不用 ▾/▸ 字符：字重与 advance width 随字体变，整列会左右漂（实测）。
   SVG 的旋转中心固定在图形中心，两端形状完全对称。 */
.chev, .art-chev, .group-head .chev { display: inline-flex; align-items: center; justify-content: center; }
.chev .ico-svg, .art-chev .ico-svg { transition: transform .15s ease; transform: rotate(0deg); }
.chev.open .ico-svg, .art-chev.open .ico-svg { transform: rotate(90deg); }
@media (prefers-reduced-motion: reduce) {
  .chev .ico-svg, .art-chev .ico-svg { transition: none; }
}
.art-title { font-weight: 600; }
.art-body { overflow: auto; padding: 0 4px 6px; min-height: 0; }
.art-drawer:not(.open) .art-body { display: none; }
.tree:focus-visible { box-shadow: inset 0 0 0 1px rgba(79,140,255,.35); }

.group { margin-bottom: 2px; }
/* 树根：当前目录作为标题，视觉上比子项更重 */
.tree-root {
  display: flex; align-items: center; gap: 6px; padding: 6px 8px 4px;
  font-size: 12.5px; font-weight: 600; color: var(--text); user-select: none;
}
.tree-root .root-ico { font-size: 13px; }
.tree-root .root-name {
  flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  cursor: pointer;
}
.tree-root .root-name:hover { color: var(--accent); }
.tree-root .root-badge { color: var(--green); font-size: 9px; }
/* 根节点右侧的「项数」：让用户知道这棵树有多大，而不用一层层点开 */
.tree-root .root-count {
  font-size: 9.5px; color: var(--text-mute);
  background: rgba(255,255,255,.06); border-radius: 8px; padding: 0 5px;
}
.tree-root .root-act {
  background: none; border: none; color: var(--text-dim); font-size: 11px;
  padding: 0 2px; border-radius: 3px;
  display: inline-flex; align-items: center; justify-content: center;
}
.tree-root .root-act:hover { color: var(--accent); }
/* 根标题行的折叠箭头：与树体内的 .chev-btn 同一条路径，包一个 14×14 的点击区。
   用 display:flex 让 svg 在按钮里居中，避免基线（baseline）把图标顶高。 */
.tree-root .root-act-chev { width: 18px; height: 16px; padding: 0; }
.tree-root .root-act-chev .chev-svg { transform: rotate(0deg); transform-origin: 50% 50%; transition: transform .15s ease; }
.tree-root .root-act-chev.open .chev-svg { transform: rotate(90deg); }
@media (prefers-reduced-motion: reduce) {
  .tree-root .root-act-chev .chev-svg { transition: none; }
}
.group-head.sub { padding-top: 2px; padding-bottom: 4px; }
.group-head {
  display: flex; align-items: center; gap: 5px; padding: 5px 8px; cursor: pointer;
  font-size: 10.5px; color: var(--text-dim); text-transform: none; letter-spacing: .2px;
  user-select: none; border-radius: 5px;
}
.group-head:hover { background: rgba(255,255,255,.04); color: var(--text); }
.group-head .chev { width: 9px; font-size: 9px; }
.group-count { font-size: 9.5px; background: rgba(255,255,255,.06); border-radius: 8px; padding: 0 5px; }
.mini-btn {
  margin-left: auto; background: none; border: none; color: var(--text-dim);
  font-size: 9.5px; padding: 0 4px; border-radius: 3px;
}
.mini-btn:hover { color: var(--red); background: rgba(248,81,73,.12); }

.tree-item {
  display: flex; align-items: center; gap: 5px; padding: 4px 8px; border-radius: 5px;
  cursor: pointer; font-size: 12.5px; position: relative;
}
.tree-item:hover { background: rgba(255,255,255,.05); }
.tree-item.selected { background: rgba(79,140,255,.15); color: var(--accent); }
.tree-item.selected::before {
  content: ''; position: absolute; left: 0; top: 3px; bottom: 3px; width: 2px;
  background: var(--accent); border-radius: 2px;
}
.tree-item.bound .nm { color: var(--text); }
/* 上级目录行：**刻意不使用 .tree-item 类**。
   原因：它是「上跳」语义，不是目录项；若沿用 .tree-item，
   所有「取第一个目录项」的地方（右键菜单、键盘导航、多套 E2E）都会点到它，
   造成看似「功能坏了」的连锁失败（实测回归）。这里用独立类，样式自持。 */
.up-row {
  display: flex; align-items: center; gap: 5px; padding: 5px 8px 7px;
  cursor: pointer; font-size: 12.5px; color: var(--text-dim);
  border-bottom: 1px dashed var(--border); margin-bottom: 2px;
}
.up-row:hover { color: var(--accent); background: rgba(79,140,255,.08); }
.up-row .ico { font-size: 11px; }
.up-row .nm { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.up-row .up-name { opacity: .75; font-size: 11.5px; }
/* 名称容器：
   ⚠ 行布局（.tree-item 的 display:flex / gap / padding）与 .nm-wrap / .col-size
   的真实定义在 **TreeBranch.vue**，不在这里。
   原因：<style scoped> 不跨组件生效——TreeBranch 渲染出的行带的是它自己的
   data-v 哈希，匹配不到本文件的规则。这里保留的只是**本组件内**直接渲染的元素
   （搜索结果、生成物抽屉）所用到的样式。 */
.tree-item .nm-wrap {
  flex: 1 1 auto; min-width: 0;
  display: flex; flex-direction: column; gap: 1px;
}
.tree-item .nm-wrap .nm {
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  line-height: 1.35;
}
.tree-item .nm-wrap .meta {
  display: flex; align-items: center; gap: 5px;
  font-size: 10px; color: var(--text-mute); line-height: 1.2;
  overflow: hidden; min-width: 0;
}
.tree-item .nm-wrap .meta .mt {
  font-variant-numeric: tabular-nums; flex-shrink: 0;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
/* 兼容：搜索结果与生成物抽屉里仍然是单行 .nm（没有 .nm-wrap 包裹） */
.tree-item > .nm { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tree-item .tag {
  font-size: 9px; background: rgba(79,140,255,.16); color: var(--accent);
  padding: 1px 5px; border-radius: 4px; max-width: 82px; overflow: hidden; text-overflow: ellipsis;
  flex-shrink: 0;
}
.tree-item .hit-path { font-size: 9.5px; color: #5b6474; max-width: 90px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; flex-shrink: 0; }

/* 文件行：比目录行略淡（文件是「叶子」，视觉上不该抢子目录的注意力），
   但选中态与目录完全一致——用户需要明确知道「右侧现在显示的是哪个文件」。 */
.file-item { padding-left: 8px; font-size: 12px; color: var(--text-dim); }
.file-item .ico { font-size: 11.5px; opacity: .9; }
.file-item.selected { color: var(--accent); }
/* Agent 生成的文件：右侧小标签标明来源（工具名 / 扫描），
   否则用户分不清「这是它生成的」还是「这是项目里原有的」。 */
.art-item .art-tool {
  margin-left: auto; font-size: 9.5px; color: var(--text-mute);
  border: 1px solid var(--border); border-radius: 8px; padding: 0 5px;
  white-space: nowrap; flex-shrink: 0;
}
.art-item .art-tool.edit_file,
.art-item .art-tool.multi_edit,
.art-item .art-tool.apply_patch { color: var(--amber); border-color: rgba(210,153,34,.45); }
.art-item .art-tool.write_file { color: var(--green); border-color: rgba(63,185,80,.45); }
.art-item .art-tool.scan { color: var(--text-mute); }
.art-err { color: var(--red); cursor: pointer; }
/* 旧类名保留（生成物抽屉仍在用），但列宽改为右对齐 + 等宽数字：
   这是「数字能扫读」与「数字在跳」的差别。 */
.file-item .file-size {
  font-size: 9.5px; color: #5b6474; flex-shrink: 0; margin-left: auto;
  font-variant-numeric: tabular-nums;
}
/* 大小列（v4.1.2）：固定宽度 + 右对齐，让整列右边缘对齐。
   4.6em 刚好容下 "999.9 MB"；超出用省略号（不会发生，但别让它撑开布局）。 */
.tree-item .col-size {
  flex: 0 0 auto; width: 4.6em; text-align: right;
  font-size: 10px; color: #5b6474;
  font-variant-numeric: tabular-nums;
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
/* 选中行的大小列跟着高亮，否则选中后右列仍是灰色，看着像没选中 */
.tree-item.selected .col-size { color: inherit; opacity: .85; }
.chev-btn {
  /* 与 TreeBranch.vue 的 .tb-chev 同一套尺寸（14×14 + 1px 右距）。
     为什么改盒子而不是改字号：字符箭头（▸/▾）的字重与 advance width 都随字体变，
     9px 字号下 ▾ 明显比 ▸ 黑，且不同机器上整列图标会左右漂。 */
  position: relative;
  background: none; border: none; color: var(--text-dim);
  width: 14px; height: 14px; flex-shrink: 0; padding: 0; line-height: 1;
  display: inline-flex; align-items: center; justify-content: center;
  border-radius: 3px;
  transition: color .12s ease, background-color .12s ease;
}
/* 透明伪元素把可点区扩到 22×22，不占布局（理由同 TreeBranch 的 .tb-chev） */
.chev-btn::before {
  content: '';
  position: absolute; left: 50%; top: 50%;
  width: 22px; height: 22px;
  transform: translate(-50%, -50%);
}
.chev-btn:hover { color: var(--accent); background: rgba(79, 140, 255, .12); }
.chev-btn:focus-visible { outline: 1px solid var(--accent); outline-offset: 1px; }
/* 占位与 .chev-btn 等宽（14 + 1 = 15px）：不等宽会让「有子项/无子项」两行的图标列错位 */
.chev-space { width: 14px; margin-right: 1px; flex-shrink: 0; }
/* 分组标题里的 chev 仍用字符（更小、且不与树体共列），但统一成同一族字形 */
.chev-svg {
  width: 10px; height: 10px; display: block;
  transform: rotate(0deg); transform-origin: 50% 50%;
  transition: transform .15s ease;
}
.chev-btn.open .chev-svg { transform: rotate(90deg); }
@media (prefers-reduced-motion: reduce) {
  .chev-svg { transition: none; }
  .chev-btn { transition: none; }
}
.ico { font-size: 12px; flex-shrink: 0; }
.mini-spin { font-size: 10px; color: var(--text-dim); }

.empty { color: var(--text-dim); padding: 12px 10px; text-align: center; font-size: 11.5px; line-height: 1.7; }

/* ---------- 底部绑定条 ---------- */
.bind-bar { border-top: 1px solid var(--border); padding: 7px 8px 8px; background: var(--bg-sidebar); }
.bind-summary.inherited .dot { opacity: .45; }
.bind-summary.inherited .bind-text { color: var(--dim, #8b93a7); }
.inherit-tag {
  display: inline-block; margin-right: 6px; padding: 0 5px;
  border: 1px dashed currentColor; border-radius: 4px;
  font-size: 10px; line-height: 15px; opacity: .8; vertical-align: 1px;
}
.bind-summary {
  display: flex; align-items: center; gap: 6px; padding: 5px 7px; border-radius: 6px;
  cursor: pointer; font-size: 11px; color: var(--text-dim);
  border: 1px solid transparent;
}
.bind-summary:hover { background: rgba(255,255,255,.04); border-color: var(--border); }
.bind-summary.ok { color: var(--text); }
.bind-summary .dot { width: 6px; height: 6px; border-radius: 50%; background: #4b5563; flex-shrink: 0; }
.bind-summary .dot.on { background: var(--green); }
.bind-text { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bind-summary .chev { font-size: 9px; }

.bind-panel { display: flex; flex-direction: column; gap: 7px; padding: 7px 2px 2px; }
.field { display: flex; flex-direction: column; gap: 4px; }
.field label { font-size: 10.5px; color: var(--text-dim); }
.agent-meta { display: flex; flex-wrap: wrap; gap: 5px; }
.chip { font-size: 9.5px; color: var(--text-dim); border: 1px solid var(--border); border-radius: 20px; padding: 1px 7px; }
.chip.warn { color: var(--amber); border-color: rgba(210,153,34,.45); }
.bind-actions { display: flex; gap: 6px; }
.bind-actions .btn { flex: 1; }
.open-btn { width: 100%; margin-top: 7px; }

/* ---------- 右键菜单 ---------- */
.ctx-mask { position: fixed; inset: 0; z-index: 8000; }
.ctx {
  position: absolute; background: #1b2130; border: 1px solid var(--border); border-radius: 8px;
  padding: 5px; min-width: 168px; box-shadow: 0 12px 32px rgba(0,0,0,.55);
}
.ctx-item { padding: 7px 10px; font-size: 12.5px; border-radius: 5px; cursor: pointer; }
.ctx-item:hover { background: rgba(79,140,255,.16); color: var(--accent); }
.ctx-sep { height: 1px; background: var(--border); margin: 4px 2px; }

/* ---------- 窄屏 ---------- */
@media (max-width: 1180px) { .sidebar { width: 258px; min-width: 258px; } }
@media (max-width: 980px)  { .sidebar { width: 228px; min-width: 228px; } }
</style>