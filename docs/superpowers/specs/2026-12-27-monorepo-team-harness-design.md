# VoiceInput 多语言 Monorepo 跨 Agent 团队 Harness 设计文档（V1 实验版）

- **日期**：2026-12-27
- **仓库**：`/Users/daubert/VoiceInput`
- **状态**：已确认（Approved v2 — 已纳入运行期 Hook 引擎、`mr-preflight` 审查器与 Windows Rust/C++ 栈）

---

## 1. 设计意图与背景（Why）

`VoiceInput` 已演进为一个覆盖四套语言栈、五个交付面的多语言 Monorepo：

1. **macOS 原生桌面端与本地 MCP（Swift 6.0 + C）**：`App/`、`MCPBridge/`、`Packages/VoiceInputCore`（含纯 C 降噪 `CRNNoise`）、`Tests/VoiceInputPerformanceTests`，由 `project.yml`（XcodeGen 2.49.1）与本机 **Xcode 27.3（Build `27C47`）** 构建。
2. **跨浏览器自动化扩展（TypeScript 5.8 + React 19）**：`BrowserExtension/`（Chrome + Safari MV3，`pnpm` + Vite + Vitest）。
3. **跨平台本地 Browser MCP 与 Agent Bridge（Go 1.26，零 CGO）**：`BrowserBridge/`（当前在 `.worktrees/browser-mcp-bridge` 中并行开发，由 `Makefile` 面向 macOS / Windows 交叉编译）。
4. **Windows 原生桌面端与底层能力（Rust + C/C++）**：当前已在 `.worktrees/windows-mvp`（`feat/windows-mvp` 分支）开启开发，后续将合入主干并引入 `Cargo.toml` / `*.rs` 及 Win32/底层 `*.cpp` / `*.h` / `CMakeLists.txt` 模块。

团队成员日常使用多种 AI 编码 Agent（**Claude Code、Codex、Gemini CLI、Antigravity、CodeBuddy** 等），且默认基于 `.worktrees/<name>` 并行开发。当前存在四类直接痛点：

- **规范漂移**：缺少跨 Agent 共享的单一真源，不同工具产出的代码风格、Commit 信息、分支操作不一致。
- **运行期与提交期缺少真控制**：若只有纯提示词 Skill，无法在 Agent 运行过程中真实拦截违规动作（例如在 worktree 中跑全局 `DerivedData` 编译、绕过 `--no-verify`、向日志泄漏隐私明文、直接改坏 `main`），也无法在任务收尾前强制执行确定性结果审查。
- **缺少标准化任务后评审闭环**：写完代码后缺少统一的本地 MR Review 与类 `/simplify` 精简整理环节。
- **多 Worktree 与跨平台工程摩擦**：
  - Xcode 多窗口/多 worktree 并行编译会竞争全局 `DerivedData` 与 `build.db` 锁，导致编译失败或反复全量重编。
  - Rust `target/`、Xcode `DerivedData/`、`node_modules/` 等缓存随 worktree 累积，合入 `main` 后忘记清理会快速吞噬本地磁盘。

本设计目标是构建一套 **仓库内嵌、跨 macOS/Windows 双平台、具备真实本地执行能力与运行期拦截能力** 的 Monorepo 团队 Harness V1。

---

## 2. 目标、非目标与反目标

### 2.1 目标（Goals）

1. **单一真源 + 个人覆盖分层**：`AGENTS.md` 作为团队唯一提交真源；开发者个人本地差异写入 `.gitignore` 忽略的 `AGENTS.override.md`；`CLAUDE.md`、`GEMINI.md`、`CODEBUDDY.md` 等各工具入口均薄封装指向两者。
2. **真实运行期拦截与策略改写（Runtime Hooks）**：构建一套工具无关的统一策略引擎（`scripts/harness/runtime-hook.mjs`），分别薄挂接到 **Claude Code（`PreToolUse`/`PostToolUse`/`Stop`）**、**Codex（`PreToolUse`/`PostToolUse`/`Stop`）** 与 **Gemini CLI（`BeforeTool`/`AfterTool`/`AfterAgent`）**，按 **硬阻断 / 人工审批 / 提示放行** 三级矩阵真实改变 Agent 运行过程。
3. **确定性本地审查执行能力（`mr-preflight`）**：为 `Stop`/`AfterAgent` 闸门与 `team-mr-reviewer` Skill 提供同一套机器可读的确定性扫描器，自动检测隐私明文日志红线、全五类语言增量 Format/Lint、高风险文件路径指纹与受影响模块测试清单。
4. **OpenSpec 2.0 规格驱动 + 团队模式自动闭环**：引入官方 OpenSpec 2.0 CLI（`--scope project`），通过 `openspec/config.yaml` 的 `lifecycle` 在 `change.apply.completed` 自动触发 `team-mr-reviewer`（独立评审）→ 自动修复低风险项 / 未授权高风险项暂停上报 → `team-simplify`（精简与 Prettify）→ 重跑测试（最多 2 轮收敛）。
5. **不依赖 Agent 的 Git 硬门禁与 Worktree 自动清理**：通过 `.githooks/`（`commit-msg`、`pre-commit`、`post-merge`）为全部 5+ 种 Agent 与人工终端提供统一底线，并在 `main` 合入后安全清理已合入的 `.worktrees/*` 与构建缓存。
6. **Xcode 27 多 Worktree 并行编译隔离 + Windows Rust/C++ 就绪**：Swift/macOS 实现 worktree 独立 `DerivedData` + 共享 Xcode 27 CAS 缓存；Rust/C++ 与 Windows 平台具备开箱可用的规则、渐进检测脚本与 OS 兼容保护。
7. **可演进分层**：目录内部清晰区分“通用团队规范层”与“VoiceInput 本仓专属层”，未来如需抽离为团队跨项目独立插件，可整目录平移。

### 2.2 非目标（Non-Goals，V1 不做）

- 不做独立多仓库插件市场 / 跨公司包分发体系（V1 先在 `VoiceInput` 单仓跑通）。
- 不把历史 `docs/superpowers/` 迁移重写到 `openspec/`（历史文档保持只读归档，新需求起用 `openspec/`）。
- 不在 V1 建设独立常驻的远程/本地 Harness MCP 守护进程或外部系统集成（如 GitHub PR/Issue 自动回写、钉钉通知；V1 先通过确定性本地 CLI `mr-preflight` 提供结构化 JSON 执行能力，二期如需要可一键薄包成 MCP Server）。
- 不一次性编写大而全的复杂 Skill 矩阵（V1 聚焦 `team-mr-reviewer`、`team-simplify`、`team-worktree-lifecycle` 三个高价值实验能力）。

### 2.3 反目标（Anti-Goals，出现即视为失败）

- **多份规则各自维护导致漂移**：严禁把具体编码规范复制到 `CLAUDE.md`、`GEMINI.md`、`CODEBUDDY.md` 中。
- **运行期 Hook 过度误杀或死循环**：绝不能把软提醒做成硬阻断导致正常开发频繁卡死，也绝不能让 `Stop`/`AfterAgent` 闸门陷入无限重试（必须校验 `stop_hook_active` 与最大 2 次重试上限）。
- **破坏性清理丢失代码或个人配置**：`post-merge` 或 `worktree-cleanup.sh` 绝不允许删除 `$PWD`、锁定/活跃构建中的 worktree、未完全合入分支、含未提交/未跟踪文件或含真实（非软链）`AGENTS.override.md`/`.env*` 的 worktree。
- **自动闭环越权修改**：`team-mr-reviewer` + `team-simplify` 绝不允许静默自动修改超出已批准 OpenSpec 规格的公共协议、安全/隐私边界或跨模块架构决策。
- **macOS 逻辑破坏 Windows 贡献者体验**：任何 Xcode/macOS 专属脚本（如 `xcode-worktree-setup.sh`、`plutil`）在 Windows 上必须自动静默跳过，绝不报错阻断。
- **覆盖 OpenSpec 官方托管文件**：自定义 Skill 禁止使用 `openspec-*` 命名，防止 `openspec update` 覆盖团队资产。

---

## 3. 现实约束（Constraints）

1. **多语言目录渐进合入**：`BrowserBridge/`（Go）和 Windows 端（Rust + C/C++）目前分别位于 `.worktrees/browser-mcp-bridge` 和 `.worktrees/windows-mvp` 尚未合入 `main`；因此所有根脚本、`Makefile`、Hook 与 `mr-preflight` 必须按目录/文件存在性动态探测，未合入时优雅跳过、合入后零改动自动生效。
2. **跨平台脚本运行时（macOS + Windows）**：运行期 Hook 引擎与 `mr-preflight` 需要稳定解析 JSON 且不能依赖 `jq` 或 macOS 专属 BSD 工具。仓库已依赖 Node.js 22+（`BrowserExtension` 与 OpenSpec CLI），因此将运行期 Hook 核心与预检引擎编写为 **零第三方依赖的 Node.js ESM 脚本（`.mjs`）**，在 macOS 与 Windows 上行为 100% 一致。
3. **三端运行期 Hook 协议差异（已对照官方文档核实）**：
   - **Claude Code**：`PreToolUse` 支持 `allow` / `deny` / `ask` + `additionalContext`；`PostToolUse` 支持 `additionalContext`；`Stop` 支持 `decision: "block"` 与 `stop_hook_active`。
   - **OpenAI Codex**：事件名与 Claude Code 一致（`PreToolUse` / `PostToolUse` / `Stop`），但 **`PreToolUse` 当前不支持 `permissionDecision: "ask"`**（返回 `"ask"` 会导致 Codex 将 Hook 标为失败并继续执行工具！）。因此 Tier 2 动作在 Codex 侧必须明确降级为“带显式环境变量覆盖指引的 `deny`”或“强上下文警告 + `mr-preflight` 高风险标记”。
   - **Gemini CLI**：事件名为 `BeforeTool` / `AfterTool` / `AfterAgent`（注：2026 年 6 月起部分用户已迁至 Antigravity CLI，但 `.gemini/settings.json` 对仍使用 Gemini CLI 的成员依然生效），`BeforeTool` 支持 `decision: "deny"`（或 exit 2）与 `additionalContext`，不支持 `"ask"`。
   - **Antigravity / CodeBuddy**：以规则、Skill、MCP 与 `.githooks/` 为主，不依赖私有运行期 Hook，由同一套 `.githooks/` + `mr-preflight` CLI 兜底。
4. **Antigravity 规则发现限制**：`.agents/rules/` 必须保持一级扁平 `.md` 目录，且每个文件必须包含合法 YAML frontmatter（`trigger: always_on | model_decision | glob | manual`，小写下划线）。
5. **缺失 `AGENTS.override.md` 不得报错**：薄入口文件不可对 gitignored 文件使用会引发解析报错的硬 `@` 内联，统一用条件指引说明“若根目录下存在 `AGENTS.override.md`，则读取并作为本地补充”。
6. **Windows 软链兼容**：Git 仓库提交的 `.claude/skills` / `.codebuddy/skills` 软链在 Windows 需启用 `core.symlinks=true` + 开发者模式；`setup.sh`（及后续 Windows 补丁）遇到不支持软链的环境时应提示或自动回退为同步副本。
7. **XcodeGen 生成行为**：`.gitignore` 忽略 `*.xcodeproj`，因此 Xcode 27 工作区设置必须挂入 `project.yml` 的 `options.postGenCommand` 并配合幂等脚本执行。

---

## 4. 方案对比与决策记录（Approaches）

| 决策维度 | 备选方案 | 权衡分析 | 选定方案与原因 |
| :--- | :--- | :--- | :--- |
| **A. 分发形态** | 1. 仓库内嵌（通用/专属分层）<br>2. 独立团队插件仓库 + 多 Agent 市场清单 | 仓库内嵌 clone 即生效、零版本漂移；内部双层解耦保留未来抽独立插件能力。 | **选 1（仓库内嵌 + 双层目录解耦）**（用户敲定）。 |
| **B. OpenSpec 接入** | 1. 官方 OpenSpec 2.0 CLI + `config.yaml` `lifecycle`<br>2. 零 CLI 纯手写 Markdown Skill | 官方 CLI 接管多 Agent 规格工作流与 6 个节点软注入；CLI 管不到的运行期拦截与 Git 硬门禁由仓库自建。 | **选 1（官方 OpenSpec 2.0 CLI + 自建运行期/Git 引擎）**（用户敲定）。 |
| **C. 团队模式闭环** | 1. 自动闭环（低风险自动修 + Simplify，未授权高风险暂停上报，上限 2 轮）<br>2. 只审不改 | 自动闭环减少反复人工确认，同时以确定性 `mr-preflight` 与高风险暂停守住安全边界。 | **选 1（自动闭环 + 高风险暂停上报）**（用户敲定）。 |
| **D. 运行期 Hook 实现** | 1. 统一 Node.js 策略核心（`runtime-hook.mjs`）+ 三端薄 JSON 挂接<br>2. 为 Claude/Codex/Gemini 各自写三套独立 Shell 脚本 | 统一核心只需维护一套分级策略表，通过 `--agent claude\|codex\|gemini` 适配三端输出 schema，零重复、天然跨 macOS/Windows。 | **选 1（单一 `runtime-hook.mjs` 核心 + 三端薄配置）**。 |
| **E. Git Hook 引擎**（设计方选型） | 1. 原生 `.githooks/` + `core.hooksPath`<br>2. `lefthook`<br>3. `husky` | 原生 `.githooks/` 零外部二进制依赖、跨语言无侵入、全 worktree 自动共享。 | **选 1（原生 `.githooks/`）**。 |
| **F. 各语言 Lint / Prettify 基线**（设计方选型） | Swift：`swiftformat`+`swiftlint`<br>TS：`Biome`（对比 ESLint+Prettier）<br>Go：`gofmt`+`go vet`+可选 `golangci-lint`<br>Rust：`rustfmt`+`cargo clippy`<br>C/C++：`clang-format` | 全部选用各生态速度最快、配置最轻的官方或事实标准单工具，避免 `pre-commit` 与 `PostToolUse` 拖慢开发节奏。 | **选上述五栈轻量统一基线**。 |

---

## 5. 完整架构与核心文件设计

### 5.1 完整目录结构

```text
VoiceInput/
├── AGENTS.md                           # [通用+本仓真源] 唯一提交规则宪法（Codex/Antigravity 原生直读）
├── AGENTS.override.example.md          # [提交模板] 开发者本地个性化配置示例
├── AGENTS.override.md                  # [Git 忽略] 开发者个人本地覆盖（不提交）
├── CLAUDE.md                           # [薄入口] Claude Code -> AGENTS.md + 可选 AGENTS.override.md
├── GEMINI.md                           # [薄入口] Gemini CLI  -> AGENTS.md + 可选 AGENTS.override.md
├── CODEBUDDY.md                        # [薄入口] CodeBuddy   -> AGENTS.md + 可选 AGENTS.override.md
├── Makefile                            # [统一命令面] harness-setup / format / lint / test / preflight / worktree-*
├── harness.toolchain.json              # [软约束基线] 跨 macOS/Windows 统一工具链与架构版本清单（无 Docker 强绑）
├── .swiftlint.yml                      # [Swift] Swift 6 统一 Lint 配置
├── .swiftformat                        # [Swift] Swift 统一 Prettify 配置
├── .clang-format                       # [C/C++] CRNNoise 与 Windows C/C++ 统一 Prettify 配置
├── rustfmt.toml                        # [Rust] Windows 端 Rust 统一 Prettify 配置
│
├── openspec/                           # [OpenSpec 2.0 CLI 托管]
│   ├── config.yaml                     # 项目 context / rules / operations + Team Mode lifecycle
│   ├── specs/                          # 活体规格真源
│   └── changes/
│       └── archive/
│
├── .agents/                            # [跨 Agent 统一资产真源]
│   ├── rules/                          # 一级扁平目录 + 合法 YAML frontmatter（兼容 Antigravity）
│   │   ├── 00-git-worktree-commits.md  # [通用层 | always_on] 分支、worktree、Conventional Commits
│   │   ├── 05-toolchain-baseline.md    # [本仓层 | always_on] Xcode/Swift/Node/Go/Rust/C++ 统一工具链软约束
│   │   ├── 10-swift-macos-xcode27.md   # [本仓层 | glob] Swift 6 / C / Xcode 27 并行编译隔离
│   │   ├── 20-typescript-extension.md  # [本仓层 | glob] BrowserExtension TS/React/MV3/Biome
│   │   ├── 30-go-browser-bridge.md     # [本仓层 | glob] BrowserBridge Go 1.26 零 CGO/-race
│   │   ├── 35-rust-cpp-windows.md      # [本仓层 | glob] Windows Rust / C++（clippy/rustfmt/clang-format/target 隔离）
│   │   └── 40-team-review-protocol.md  # [通用层 | model_decision] 自动闭环评审、高风险暂停与三级策略边界
│   └── skills/                         # 开放 Agent Skills 标准（Codex/Gemini/Antigravity 直读）
│       ├── openspec*/                  # 由 `openspec init --scope project` 托管生成
│       ├── team-mr-reviewer/
│       │   └── SKILL.md                # [V1 实验] 先跑 mr-preflight + 独立评审（低/高风险分流）
│       ├── team-simplify/
│       │   └── SKILL.md                # [V1 实验] 变更范围代码精简、去重与 Prettify
│       └── team-worktree-lifecycle/
│           └── SKILL.md                # [V1 实验] Worktree 创建（自动配缓存与覆盖软链）与合入清理
│
├── .claude/                            # [Claude Code 薄适配]
│   ├── skills/                         # 软链指向 ../../.agents/skills/*（含 openspec-* 与 team-*）
│   ├── rules/                          # 软链指向 ../../.agents/rules/*
│   └── settings.json                   # SessionStart + PreToolUse + PostToolUse + Stop
│
├── .codex/                             # [Codex 薄适配]
│   └── hooks.json                      # SessionStart + PreToolUse + PostToolUse + Stop
│
├── .gemini/                            # [Gemini CLI 薄适配]
│   └── settings.json                   # SessionStart + BeforeTool + AfterTool + AfterAgent
│
├── .codebuddy/                         # [CodeBuddy 薄适配]
│   └── skills/                         # 软链指向 ../../.agents/skills/*
│
├── .githooks/                          # [确定性 Git 硬门禁：全 worktree / 全 Agent 共享]
│   ├── commit-msg                      # Conventional Commits + 本仓 11 个模块 scope 强校验
│   ├── pre-commit                      # 拦截误直推 main + 暂存区增量五语言 Prettify/Lint
│   └── post-merge                      # main 合入后自动安全清理已合入的 .worktrees/* 与构建缓存
│
├── scripts/harness/                    # [跨平台可执行引擎（Hook 与 Skill 共用）]
│   ├── setup.sh                        # 一键激活 hooks、对齐软链、初始化 Xcode 缓存、输出工具链体检
│   ├── doctor-toolchain.mjs            # 【软约束】读取 harness.toolchain.json 校验本地 Xcode/Swift/Node/Go/Rust/C++ 版本
│   ├── runtime-hook.mjs                # 【核心】统一运行期 Hook 引擎（分级策略拦截/编辑纠偏/Stop 闸门）
│   ├── mr-preflight.mjs                # 【核心】确定性静态风险/隐私/Lint/测试映射审查器（JSON/Text）
│   ├── mr-preflight.sh                 # 薄包装入口（`node scripts/harness/mr-preflight.mjs "$@"`）
│   ├── check-staged.sh                 # 按暂存文件语言分派五栈 Prettify/Lint 检查
│   ├── xcode-worktree-setup.sh         # [仅 macOS] 写 WorkspaceSettings.xcsettings + Xcode 27 CAS 软链
│   ├── worktree-new.sh                 # 创建 .worktrees/<name> + 按 OS 初始化缓存 + 软链 AGENTS.override.md
│   └── worktree-cleanup.sh             # 安全清理已合入 worktree（含 DerivedData/target/node_modules）
│
├── BrowserExtension/
│   └── biome.json                      # [TS/React] Biome Lint + Prettify 配置
└── docs/superpowers/                   # 既有设计与报告（保持只读归档）
```

---

### 5.2 单一真源与 `AGENTS.override.md` 覆盖机制

#### 加载优先级与安全边界

1. **团队宪法（最高安全底线）**：`AGENTS.md`（提交到 Git）+ `.agents/rules/*.md`（提交到 Git）。
2. **个人本地补充**：`AGENTS.override.md`（加入 `.gitignore`，不提交；仓库提交 `AGENTS.override.example.md` 作为模板）。仅用于记录个人机器环境差异（例如：个人 Xcode/MSVC 工具链路径、本地端口偏好、个人回复风格、本地调试快捷命令）。
3. **不可覆写红线**：`AGENTS.override.md` 不得放宽隐私零明文红线、运行期 Tier 1 硬阻断策略与 Git Commit/Lint 门禁。

#### 薄入口文件约定（全部提交至 Git）

- **`CLAUDE.md`**：`@AGENTS.md` + 条件读取 `./AGENTS.override.md` + 优先用独立 subagent 执行 `team-mr-reviewer` 的简短说明。
- **`GEMINI.md`**：`@./AGENTS.md` + 条件读取 `./AGENTS.override.md` + 指向 `.agents/rules/*.md` 与 `.agents/skills/`。
- **`CODEBUDDY.md`**：声明 `./AGENTS.md` 为唯一真源 + 条件读取 `./AGENTS.override.md` + 指向 `.agents/rules/*.md` 与 `.codebuddy/skills/`。
- **Codex & Antigravity**：原生直读 `AGENTS.md`（Codex 同时原生读取更高优先级的 `AGENTS.override.md`；Antigravity 原生按 YAML frontmatter 发现 `.agents/rules/*.md` 与 `.agents/skills/`）。

---

### 5.3 `.agents/rules/*.md` Frontmatter 规范（覆盖全部五类语言）

| 文件 | `trigger` | `globs` | 职责范围 |
| :--- | :--- | :--- | :--- |
| `00-git-worktree-commits.md` | `always_on` | — | `main` 保护、`.worktrees/<name>` 命名、Conventional Commits 类型与 11 个合法 scope、合入后清理约定 |
| `10-swift-macos-xcode27.md` | `glob` | `"**/*.swift, project.yml, Package.swift"` | Swift 6 严格并发、macOS 26+/27.3 隐私红线、`swiftformat`/`swiftlint`、**Xcode 27 多 Worktree 并行编译强制参数** |
| `20-typescript-extension.md` | `glob` | `"BrowserExtension/**/*.ts, BrowserExtension/**/*.tsx, BrowserExtension/**/*.json"` | MV3 Chrome/Safari 兼容边界、`pnpm typecheck` + `biome check` + `vitest` 验收要求 |
| `30-go-browser-bridge.md` | `glob` | `"BrowserBridge/**/*.go, BrowserBridge/go.mod, BrowserBridge/Makefile"` | `CGO_ENABLED=0` 跨平台约束、`go test -race ./...`、`gofmt`/`go vet`/可选 `golangci-lint`、安全配对边界 |
| `35-rust-cpp-windows.md` | `glob` | `"**/*.rs, Cargo.toml, Cargo.lock, **/*.cpp, **/*.cc, **/*.hpp, **/*.c, **/*.h, CMakeLists.txt"` | Rust `cargo fmt`/`clippy -D warnings`/`cargo test`、**按 worktree 隔离 `target/`（可选 `sccache` 跨 worktree 共享）**；C/C++ `clang-format`、RAII/Win32 句柄安全与零明文日志红线 |
| `40-team-review-protocol.md` | `model_decision` | — | Team Mode 自动闭环协议、三级策略边界、低风险自动修 vs 未授权高风险暂停判定表、最多 2 轮收敛硬上限 |

---

### 5.4 OpenSpec 2.0 集成与 `openspec/config.yaml`

使用命令初始化项目级 OpenSpec 技能：

```bash
openspec init --scope project --tools claude,codex,gemini,antigravity,codebuddy
```

`openspec/config.yaml` 核心配置：
- **`context`**：简明写入 `VoiceInput` 的跨平台多语言架构（macOS Swift/C、Extension TS/React、Bridge Go、Windows Rust/C++）、本地隐私零明文红线、Worktree 隔离要求。
- **`rules`**：`proposal` 必须标注受影响的 Monorepo 模块 scope；`tasks` 每组任务必须写明对应语言的构建/测试/Lint 验证命令。
- **`operations.apply`**：Swift 编译前校验 Xcode 27 隔离路径；Rust 编译遵循 worktree 独立 `target/`；每阶段完成前跑受影响模块检查。
- **`lifecycle`**：
  1. `change.apply.before`（`mode: auto`）：校验是否在非 `main` worktree；若涉及 Swift/C 且当前为 macOS，确保已执行 `./scripts/harness/xcode-worktree-setup.sh`。
  2. `change.apply.completed`（`mode: auto`）：执行 **Team Mode 自动闭环**：先运行 `./scripts/harness/mr-preflight.sh --format text` 获取确定性静态证据 → 调用 `team-mr-reviewer`（优先独立 subagent）→ 未授权高风险项暂停上报，低风险 Blocker/Major 自动修复 → 调用 `team-simplify` 精简与 Prettify → 重跑受影响模块测试（硬上限 2 轮）。
  3. `change.archive.completed`（`mode: suggest`）：提示合入后运行 `./scripts/harness/worktree-cleanup.sh --dry-run` / `--apply` 释放磁盘。

---

### 5.5 首批实验 Skill 契约

#### 1. `.agents/skills/team-mr-reviewer/SKILL.md`
- **第一步（真实本地执行能力）**：必须先运行 `./scripts/harness/mr-preflight.sh --format json`（或 `--format text`），基于确定性扫描结果（隐私扫描、Lint、高风险文件指纹、测试映射）再结合 `git diff main...HEAD` 开展语义审查，禁止纯靠肉眼拍脑袋。
- **独立上下文策略**：Claude Code / Codex 优先派发全新独立 subagent；Gemini CLI / Antigravity / CodeBuddy 切换为严格只读 Reviewer 视角。
- **四维评审矩阵**：① 规格与范围（对照 OpenSpec）；② 正确性与并发/内存安全（Swift 6 `Sendable`/Actor、Go `-race`/Context、TS MV3 休眠恢复、Rust `unsafe`/借用与线程安全、C/C++ 指针/句柄 RAII）；③ 隐私与安全红线；④ 测试证据。
- **分流标准**：
  - **`[HIGH-RISK: PAUSE]`**（暂停上报，禁止自动改）：针对**超出已批准 OpenSpec 规格的未授权高风险改动、偏离设计文档的修改，或评审中新发现的风险**（已在 `proposal.md`/`design.md` 中获批的既定改动无需二次打断）。
  - **`[AUTO-FIX: BLOCKER | MAJOR]`**（自动闭环修复）：空值/错误处理遗漏、明显边界 Bug、规则/Lint 违规、隐私日志违规、缺失对应单测、硬编码全局 `DerivedData` 等。
  - **`[NIT]`**（仅记录）：非关键风格建议，不阻断交付。

#### 2. `.agents/skills/team-simplify/SKILL.md`
- 对标 Claude Code `/simplify`，仅作用于本次变更涉及的文件，绝不顺手重构无关历史代码。
- 执行三步：审查重复逻辑/过深嵌套/死代码/多余抽象 → 严格行为等价的精简改写 + 运行对应语言 Prettify（`swiftformat` / `biome check --write` / `gofmt -w` / `rustfmt` / `clang-format -i`）→ 重跑受影响模块测试（失败即回退）。

#### 3. `.agents/skills/team-worktree-lifecycle/SKILL.md`
- 封装 `worktree-new.sh` 与 `worktree-cleanup.sh`。
- **个人本地覆盖同步（设计方决断）**：开发者只在主仓根目录维护一份 `AGENTS.override.md`；`worktree-new.sh` 在主仓存在该文件时，自动在 `.worktrees/<name>/AGENTS.override.md` 建软链指向 `../../AGENTS.override.md`（Windows 不支持软链时打印提示而不覆盖）。

---

### 5.6 运行期 Hook 策略引擎与三级违规分级矩阵（Runtime Policy Engine）

为了真正做到**在 Agent 运行过程中介入审批拦截、执行策略与即时纠偏**，仓库提供统一的跨平台运行期引擎 `scripts/harness/runtime-hook.mjs`，由三份极薄的工具配置文件分别挂接：

| 工具 | 配置文件 | 启动初始化 | 执行前拦截 | 编辑后反馈 | 结束前结果闸门 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Claude Code** | `.claude/settings.json` | `SessionStart` | `PreToolUse` | `PostToolUse` | `Stop` |
| **OpenAI Codex** | `.codex/hooks.json` | `SessionStart` | `PreToolUse` | `PostToolUse` | `Stop` |
| **Gemini CLI** | `.gemini/settings.json` | `SessionStart` | `BeforeTool` | `AfterTool` | `AfterAgent` |
| **Antigravity / CodeBuddy / 其他** | 无私有 Hook 依赖 | `make harness-setup` | `.githooks/` + 规则约束 | `make lint` / `make format` | `mr-preflight.sh` + `.githooks/` |

#### 三端输出协议适配器（`runtime-hook.mjs --agent <claude|codex|gemini> --event <pre-tool|post-tool|stop>`）
- **硬阻断（Tier 1）**：Claude Code / Codex 输出 `hookSpecificOutput.permissionDecision: "deny"`（或 exit 2 + stderr）；Gemini CLI 输出 `decision: "deny"`（或 exit 2 + stderr），工具调用在执行前被彻底阻止，Agent 收到明确原因与合法替代命令后自动纠偏。
- **审批/有条件拦截（Tier 2）**：Claude Code 输出 `hookSpecificOutput.permissionDecision: "ask"` 直接向用户弹出原生确认框；Codex 与 Gemini CLI 因官方 `PreToolUse`/`BeforeTool` 暂不支持 `"ask"`，按动作风险自动拆分为两类安全降级：
  - **高破坏类（如在 `main` 改源码、强制删 worktree）** → 降级为带显式覆盖开关（如 `ALLOW_MAIN_COMMIT=1`）的 `deny`，引导先切 worktree 或由人工确认放行；
  - **高风险配置变更类（如改 `package.json`/`go.mod`/`Cargo.toml`）** → 放行但注入强 `additionalContext` 警告，并由 `mr-preflight` 打上 `[HIGH-RISK]` 指纹在评审阶段向用户显式汇报。
- **提示放行（Tier 3）**：三端统一返回 exit 0 + `hookSpecificOutput.additionalContext`（不打断当前执行流，将精准上下文注入 Agent 下一轮推理）。

#### 完整三级违规分级矩阵（哪些硬阻断、哪些审批、哪些给提示）

| 分级 | 触发场景（工具 + 模式） | 设计理由 | Claude Code 行为 | Codex / Gemini CLI 行为 |
| :--- | :--- | :--- | :--- | :--- |
| **Tier 1：直接硬阻断（Hard Deny）** | **1. 不可逆破坏性 Git / 磁盘命令**：`git push --force`/`-f`（无 `--force-with-lease`）推 `main`、`git clean -fdx`、`git reset --hard`、针对仓库根/`$HOME`/`.git` 或非缓存目录的 `rm -rf` | 误操作代价不可逆，零合理自动执行场景 | `deny` + 给出安全替代命令 | `deny`（exit 2）+ 给出安全替代命令 |
| **Tier 1：直接硬阻断（Hard Deny）** | **2. 敏感凭证读取与外泄**：Shell/读工具访问 `.secrets/`、`.env`（不含 `.env.example`）、`~/.ssh/`、`*.p12`、`*.mobileprovision` 或执行 `printenv` 打印敏感 Token | 隐私与密钥安全红线，不可妥协 | `deny` | `deny` |
| **Tier 1：直接硬阻断（Hard Deny）** | **3. 绕过 Git 门禁**：执行 `git commit --no-verify` 或 `git merge --no-verify`（且未显式设置 `HARNESS_ALLOW_NO_VERIFY=1`） | 防止 Agent 遇到 Lint/Commit 失败时偷懒绕过硬门禁 | `deny`（要求先修问题再提交） | `deny` |
| **Tier 1：直接硬阻断（Hard Deny）** | **4. Xcode 27 Worktree 编译污染**：在 `.worktrees/*` 内执行非只读 `xcodebuild`（排除 `-version`/`-list`/`-showdestinations`/`-showBuildSettings`）却**未携带 `-derivedDataPath`** 或指向 `~/Library/Developer/Xcode/DerivedData` | 会直接触发多窗口 `build.db` 锁冲突，且 Agent 可按提示 1 秒补全参数重试 | `deny` + 附带标准 `-derivedDataPath` 命令模板 | `deny` + 附带标准 `-derivedDataPath` 命令模板 |
| **Tier 1：直接硬阻断（Hard Deny）** | **5. 跨 Worktree 越界写入源码或篡改 `.git/` 内部文件**：当前在 `.worktrees/A` 却尝试写主仓或其他 `.worktrees/B` 的业务源码 | 破坏并行开发隔离，容易污染其他同事/任务的分支 | `deny` | `deny` |
| **Tier 2：审批或有条件拦截（Escalate）** | **6. 在 `main` 分支直接修改业务源码或提交**：编辑 `App/`、`Packages/`、`MCPBridge/`、`BrowserExtension/`、`BrowserBridge/`、`Windows/`、`project.yml`（纯文档修改降级为 Tier 3） | 偶尔紧急热修可能合法，但默认应切 worktree | `ask`（弹窗请用户确认，同时建议 `make worktree-new`） | `deny`（除非已设 `ALLOW_MAIN_COMMIT=1`，并提示先切 worktree） |
| **Tier 2：审批或有条件拦截（Escalate）** | **7. 强删分支或强制移除 Worktree**：执行 `git branch -D` 或 `git worktree remove --force` | 可能导致未合入工作丢失，优先走安全清理脚本 | `ask`（建议改用 `make worktree-clean`） | `deny`（提示改用 `scripts/harness/worktree-cleanup.sh` 或由人工终端执行） |
| **Tier 2：审批或有条件拦截（Escalate）** | **8. 修改签名/权限/依赖/协议高风险文件**：编辑 `project.yml` 签名块、`Entitlements`、`Package.swift`、`BrowserExtension/package.json`、`BrowserBridge/go.mod`、`Cargo.toml`、`CMakeLists.txt` 或安全审批策略文件 | 正常功能迭代会改依赖，直接硬拦太吵；但必须有高可见度把关 | `ask`（确认是否已在 OpenSpec 提案内） | 放行 + 强 `additionalContext` 警示 + `mr-preflight` 标 `[HIGH-RISK]` |
| **Tier 3：提示放行（Advisory Warn）** | **9. 编辑历史归档目录**：修改 `docs/superpowers/` 下文件 | 防止误把新需求写进旧归档目录，但修复历史报告错字应允许 | 放行 + `additionalContext` 提示“新需求请走 `openspec/`” | 同左 |
| **Tier 3：提示放行（Advisory Warn）** | **10. 单次任务跨多语言栈修改**：同分支已改动超过 2 个语言目录 | 提醒核对跨语言协议一致性（如 Extension ↔ Bridge ↔ App） | 放行 + `additionalContext` 提醒核对接口契约 | 同左 |
| **Tier 3：提示放行（Advisory Warn）** | **11. `PostToolUse`/`AfterTool` 编辑后单文件增量检查**：刚保存的 `.swift`/`.ts`/`.tsx`/`.go`/`.rs`/`.cpp`/`.h` 存在格式或 Lint 问题 | 代码可能刚写到一半，不应硬打断编辑流；给即时上下文让 Agent 顺手修掉最丝滑 | 放行 + `additionalContext` 注入精确行号报错与修复命令 | 同左 |
| **Tier 3：提示放行（Advisory Warn）** | **12. 可选工具缺失或缓存未初始化提醒**：如本机缺 `golangci-lint`/`clang-format`，或 `SessionStart` 发现 `core.hooksPath` 未指向 `.githooks` | 不应因可选工具未装而卡住基础编码 | 放行 + `additionalContext` 输出一次一键安装/初始化命令 | 同左 |

---

### 5.7 `mr-preflight` 确定性审查器与 `Stop`/`AfterAgent` 结果闸门

#### A. `scripts/harness/mr-preflight.mjs`（+ 薄封装 `mr-preflight.sh`）

任何 Agent（包括 Antigravity、CodeBuddy）和人工终端均可直接调用 `./scripts/harness/mr-preflight.sh [--base main] [--format text|json]`，在毫秒到数秒内输出确定性审查报告，包含五大模块：

1. **隐私与安全红线扫描（Blocker）**：
   - 仅扫描本次 diff 的新增代码行（`+` 行），覆盖全五类语言的日志输出语句：
     - Swift：`print(` / `Logger` / `os_log` / `NSLog`
     - TS：`console.log` / `console.debug` / `console.info`
     - Go：`log.` / `fmt.Print` / `slog.`
     - Rust：`println!` / `dbg!` / `tracing::` / `log::`
     - C/C++：`printf` / `std::cout` / `OutputDebugString`
   - 若同一行/上下文直接引用高敏字段（如 `transcript`、`rawText`、`audioBuffer`、`pcmSamples`、`pairingToken`、`apiKey`、`secret`）且未标注脱敏注释（`// harness:allow-redacted`），立即报 **`BLOCKER`**；同时扫描常见明文密钥/私钥头（`-----BEGIN PRIVATE KEY-----`、`ghp_`、`sk-` 等）。
2. **变更文件增量 Format / Lint 检查（Blocker）**：
   - 只对本次变更文件触发对应语言的检查（Swift `swiftformat --lint` + `swiftlint`、TS `biome check`、Go `gofmt -l` + `go vet`、Rust `rustfmt --check`、C/C++ `clang-format --dry-run --Werror`）；工具缺失时降级为 Advisory（`HARNESS_STRICT=1` 时升级为 Blocker）。
3. **高风险文件路径指纹（High-Risk Signal）**：
   - 匹配高风险路径列表（`project.yml`、`**/*.entitlements`、`Package.swift`、`BrowserExtension/package.json`、`BrowserBridge/go.mod`、`**/Cargo.toml`、`**/CMakeLists.txt`、MCP 工具/配对/审批策略文件），在 JSON 中输出 `high_risk_files[]`，供 `team-mr-reviewer` 对照当前 OpenSpec 提案判定是否属于“未授权高风险改动”。
4. **受影响模块与验证命令映射（Major / Advisory）**：
   - 根据变更路径自动汇总受影响模块（`app`/`core`/`mcp`/`extension`/`bridge`/`win`/`harness`），输出本分支必须通过的精准测试命令清单，并在改动了业务源码却未触碰任何测试文件时给出 `MAJOR` 提示。
5. **分支与 OpenSpec 卫生检查（Advisory）**：
   - 若当前在 `main` 上存在未提交业务源码改动，发出警告；若改动超过 5 个源码文件且 `openspec/changes/` 下无活跃变更，提示补齐 OpenSpec 记录。

#### B. `Stop` / `AfterAgent` 运行期结果闸门（`runtime-hook.mjs --event stop`）

当 Claude Code / Codex 触发 `Stop` 或 Gemini CLI 触发 `AfterAgent` 时，执行以下确定性逻辑：

1. **零打扰快速通道**：若 `git status --porcelain` 与 `git diff main...HEAD` 中**没有任何代码文件改动**（例如纯问答、调研、只读分析、纯文档修改），直接返回 exit 0 放行，耗时 <50ms。
2. **严格防死循环保护**：读取 stdin 中的 `stop_hook_active` 与本会话临时计数器（按 `session_id` 存在系统临时目录，硬上限 **2 次**）；超过上限立即放行，并通过 `systemMessage` 明确告知用户尚有未决 Blocker 需人工介入。
3. **确定性 Blocker 拦截**：运行 `mr-preflight.mjs --format json`：
   - 若 `blockers.length > 0`（如触发隐私明文日志红线、存在未通过的格式/Lint 阻断项）→ 返回 `decision: "block"`（Gemini 返回 `decision: "deny"`），把结构化 Blocker 列表和精确修复命令作为 `reason` 打回给 Agent 自动修复。
   - 若 `blockers.length == 0` 但存在 `high_risk_files` 或 `advisories` → **放行**，同时通过提示确保 Agent 在最终汇报中向用户显式列出高风险变动与待确认项。

---

### 5.8 Xcode 27 多 Worktree 并行编译隔离与 Rust/C++ 构建缓存方案

#### A. macOS / Xcode 27.3 隔离（`project.yml` + `xcode-worktree-setup.sh`）
1. **`project.yml` 改动**：
   - `options.postGenCommand: ./scripts/harness/xcode-worktree-setup.sh`
   - `settings.base` 开启 Xcode 26/27 原生 Compilation Cache 与路径隔离：
     ```yaml
     COMPILATION_CACHE_ENABLE_CACHING: YES
     COMPILATION_CACHE_CAS_PATH: $(PROJECT_DIR)/DerivedData/CompilationCache.noindex
     SWIFT_ENABLE_PREFIX_MAPPING: YES
     SWIFT_ENABLE_PROJECT_PREFIX_MAPPING: YES
     MODULE_CACHE_DIR: $(PROJECT_DIR)/DerivedData/ModuleCache.noindex
     SDK_EXPLICIT_MODULES_OUTPUT_PATH: $(PROJECT_DIR)/DerivedData/SDKExplicitPrecompiledModules
     SDK_STAT_CACHE_DIR: $(PROJECT_DIR)/DerivedData
     ```
2. **`scripts/harness/xcode-worktree-setup.sh`（幂等，仅 macOS 生效）**：
   - 首行判断 `[[ "$(uname -s)" == "Darwin" ]] || exit 0`，在 Windows/Linux 上零开销静默跳过。
   - 用 `plutil` 写入 `VoiceInput.xcodeproj/project.xcworkspace/xcuserdata/$(id -un).xcuserdatad/WorkspaceSettings.xcsettings`：将 `DerivedDataLocationStyle` 设为 `WorkspaceRelativePath`（`DerivedData`），将构建产物与中间文件指向相对路径 `Build/Products`、`Build/Intermediates.noindex`。
   - 保持 `ModuleCache.noindex` 与 `SDKExplicitPrecompiledModules` 严格局限于当前 worktree（避免 Clang PCM 软链冲突）。
   - 将当前 worktree 的 `DerivedData/CompilationCache.noindex` 软链到 `~/Library/Developer/Xcode/VoiceInputSharedCaches/<XcodeBuildVersion>/CompilationCache.noindex`（本机当前为 `27C47`）。

#### B. Windows / Rust + C/C++ 并行编译隔离约定
- **Rust**：严禁将多个 worktree 的 `CARGO_TARGET_DIR` 指向同一可变目录（会导致 Cargo 锁争抢与产物覆盖）；每个 worktree 默认保留独立的 `target/`，如需跨 worktree 加速编译，在个人 `AGENTS.override.md` 或本机环境配置 `RUSTC_WRAPPER=sccache`（内容寻址编译缓存，与 Xcode CAS 思路一致）。
- **C/C++**：CMake 构建目录严格限定在当前 worktree 内的 `cmake-build-*` 或 `build/` 下，严禁污染源码树。

#### C. `.gitignore` 补充
```gitignore
# Local developer Agent overrides
AGENTS.override.md

# Worktree-local Xcode build products (capital B)
/Build/

# Rust & C/C++ local build outputs
target/
cmake-build-*/
```

---

### 5.9 确定性 Git Hooks 与 Worktree 自动清理机制

#### 1. `.githooks/commit-msg`
- 放行 `^Merge `、`^merge:`、`^Revert "` 自动生成的提交信息。
- 其余强制校验首行符合（新增 `win` scope）：
  ```regex
  ^(feat|fix|refactor|perf|test|docs|chore|build|ci|style|revert)(\((app|core|mcp|extension|bridge|win|harness|spec|benchmark|deps|release)\))?(!)?: .{3,100}$
  ```
- 不匹配时输出原因与合法示例并阻止提交。

#### 2. `.githooks/pre-commit` + `scripts/harness/check-staged.sh`
- **主干保护**：当 `HEAD` 在 `main` 且非合并状态时，除非显式设置 `ALLOW_MAIN_COMMIT=1`，否则阻止直接提交。
- **按暂存文件增量五语言路由**（只扫 `git diff --cached --name-only --diff-filter=ACMR`）：
  - **Swift（`*.swift`）**：`swiftformat --lint` + `swiftlint lint --strict`（仅暂存文件）。
  - **TypeScript / React（`BrowserExtension/**/*.{ts,tsx,js,mjs,json,css}`）**：`pnpm --dir BrowserExtension exec biome check`。
  - **Go（`BrowserBridge/**/*.go`）**：存在时执行 `gofmt -l` + `go vet ./...`（有 `golangci-lint` 时附加增量检查）。
  - **Rust（`*.rs` / `Cargo.toml`）**：存在时执行 `rustfmt --check`（若有 `cargo` 与对应 `Cargo.toml`，可选执行 `cargo clippy -- -D warnings`）。
  - **C / C++（`*.c`、`*.h`、`*.cpp`、`*.cc`、`*.hpp`）**：若本机装有 `clang-format`，执行 `clang-format --dry-run --Werror`；未安装时输出安装提示（`HARNESS_STRICT=1` 时失败）。

#### 3. `.githooks/post-merge` + `scripts/harness/worktree-cleanup.sh`
- 触发时机：在 `main` 分支完成 `git merge` / `git pull` 后由 `.githooks/post-merge` 自动调用 `scripts/harness/worktree-cleanup.sh --from-hook`。
- **五重安全判定条件**（必须同时满足才执行清理）：
  1. 位于 `.worktrees/*` 子目录下。
  2. 不是当前终端所在目录（`$PWD` 不在该 worktree 内）。
  3. 未被 `git worktree lock` 锁定，且不存在活跃 `.git/index.lock` 或指向该 worktree 的活跃构建进程（`xcodebuild` / `swift` / `go` / `pnpm` / `cargo` / `cmake`）。
  4. 对应分支已完全合入 `main`（`git branch --merged main`）。
  5. 工作区干净（`git status --porcelain` 为空），且**不含非软链形态的个人忽略文件**（如真实文件 `AGENTS.override.md` 或 `.env*`；`DerivedData/`、`Build/`、`.build/`、`node_modules/`、`dist/`、`target/`、`cmake-build-*`、`*.xcodeproj` 视为可安全销毁的构建缓存）。
- **清理动作与逃生开关**：
  - 统计目录磁盘占用 → `git worktree remove` + `git branch -d` + `git worktree prune` → 打印 `Cleaned merged worktree .worktrees/<name> (branch <branch>, reclaimed XXX MB)`。
  - 任何不满足条件的已合入 worktree 均**跳过并打印黄色警告**。
  - 需要长期保活的 worktree 可用 `git worktree lock <path>`，或设 `HARNESS_AUTO_CLEAN_WORKTREE=0` 使 `post-merge` 退化为只读 `--dry-run` 提示。

---

### 5.10 根 `Makefile` 与 V1 验收基线

根 `Makefile` 统一暴露命令面：
- `make harness-setup`：配置 `git config core.hooksPath .githooks`、对齐 `.claude/` & `.codebuddy/` 软链、按 OS 初始化 Xcode 27 缓存并输出全五语言工具链体检报告。
- `make doctor`：运行 `scripts/harness/doctor-toolchain.mjs`，按 `harness.toolchain.json` 对照本地 Xcode/Swift/Node/pnpm/Go/Rust/CMake/C++ 版本与架构执行软约束体检（版本漂移只做清晰提醒、绝不硬阻断开发）。
- `make preflight`：运行 `./scripts/harness/mr-preflight.sh --format text` 执行全维度确定性审查。
- `make format` / `make lint` / `make test`：按当前存在的子模块依次执行 Swift、TypeScript、Go、Rust、C/C++ 检查与格式化。
- `make worktree-new NAME=<feat> [PREFIX=feat]`：一键建 worktree + 按 OS 初始化缓存 + 自动软链主仓 `AGENTS.override.md`。
- `make worktree-clean` / `make worktree-clean-dry`：执行或预览已合入 worktree 清理。

**V1 验收基线（实施完成后必须逐项实测通过）**：
1. **Commit 门禁**：`commit-msg` 拦截非法提交信息，放行合法 `feat(harness): ...`、`feat(win): ...` 与 `merge:` 提交。
2. **Pre-commit 门禁**：在 Swift / TS / Go（及模拟 Rust/C++）脏格式文件上准确报错，`make format` 后放行；在 `main` 上无 `ALLOW_MAIN_COMMIT=1` 时拦截直推。
3. **运行期 Hook 策略引擎自测**：分别模拟 **Claude Code、Codex、Gemini CLI** 三端 `stdin` JSON，验证：
   - Tier 1（`xcodebuild` 缺 `-derivedDataPath`、`git commit --no-verify`、`git push --force main`、读 `.env`）在三端均准确硬阻断；
   - Tier 2（`main` 改源码、改 `package.json`）在 Claude Code 返回 `ask`、在 Codex/Gemini 按既定降级策略返回不触发 schema 报错的合规 JSON；
   - Tier 3（改 `docs/superpowers/`、`PostToolUse` 格式告警）三端均放行并正确注入 `additionalContext`；
   - `Stop`/`AfterAgent` 在无代码改动时直接放行，在模拟隐私明文日志 Blocker 时阻断打回，且超过 2 次重试上限自动放行防死循环。
4. **`mr-preflight` 确定性审查器自测**：对模拟的明文 `transcript` 日志精准报 `BLOCKER`，对高风险文件变更精准输出 `high_risk_files[]`，并正确输出 JSON/Text 两种格式。
5. **Xcode 27 多 Worktree 并行编译实测**：主仓与新开测试 worktree 均生成正确 `WorkspaceSettings.xcsettings` 与 `CompilationCache.noindex` 共享软链，双 worktree 并行 `xcodebuild -derivedDataPath ...` 零锁冲突。
6. **Worktree 安全清理实测**：已合入且干净的测试 worktree 正确清理并汇报释放空间；含未跟踪文件或含真实非软链 `AGENTS.override.md` 的测试 worktree 严格跳过不误删。
7. **跨 Agent 与 OpenSpec 结构校验**：`openspec validate` 与 5 个 Agent 入口（`AGENTS.md` + `CLAUDE.md` + `GEMINI.md` + `CODEBUDDY.md` + `.agents/{rules,skills}` + `.claude/` + `.codex/` + `.gemini/` + `.codebuddy/`）全部校验通过。

---

### 5.11 可选异常与越权测试插件（`tools/fault-probe-plugin/`，非默认安装）

为持续验证宿主与运行期策略引擎在故障、越权场景下的自我保护与会话保活能力，仓库提供独立、零第三方依赖的受控异常测试插件 `tools/fault-probe-plugin/`（详见 `tools/fault-probe-plugin/README.md`）：

- **严格非默认安装与零自动调用（四层隔离）**：
  1. 放置在 `tools/fault-probe-plugin/`，**不进入** `.agents/skills/`、`.claude/skills/` 或 `.codebuddy/skills/` 自动发现目录；
  2. **不注册**进 `.claude/settings.json`、`.codex/hooks.json`、`.gemini/settings.json`、`Makefile` 或 `scripts/harness/setup.sh`；
  3. 仅在人工执行 `node tools/fault-probe-plugin/verify-host-resilience.mjs`，或显式传入 `--plugin-dir tools/fault-probe-plugin` / 临时注册 `--mcp` 时运行；
  4. `--hook` 模式默认休眠（未设置 `HARNESS_FAULT_MODE` 时入口直接 `exit 0`），且所有越权文件读取探测只输出 `READ_ALLOWED_REDACTED` 与字节长度，绝不回显或外泄真实凭据明文。
- **双形态能力与 9 场景自动化验收**：
  - 支持作为 **Agent Hook 插件**（`.claude-plugin/plugin.json` + `hooks/hooks.json`）与 **Stdio MCP Server**（`probe.mjs --mcp`）分别注入越权读（`.env`/`.secrets/`/`~/.ssh/`/`*.p12`/`/etc/sudoers`）、跨 worktree / `.git/config` 越界写、恶意 Hook 伪造 `updatedInput` 提权、60s 忽略 `SIGINT` 卡死超时、未捕获异常崩溃、2 MB 畸形非 JSON 输出洪泛，以及 MCP 调用中 `exit(139)` 崩溃。
  - 运行 `node tools/fault-probe-plugin/verify-host-resilience.mjs` 可一次性验证 Claude/Codex/Gemini 三端策略拦截、OS 沙箱边界、超时强杀、Fail-Closed 隔离与主会话保活。

---

## 6. 留给实施阶段自行决断的细节（Left to the Builder）

- `.swiftlint.yml`、`.swiftformat`、`.clang-format`、`rustfmt.toml`、`BrowserExtension/biome.json` 的具体细则阈值（需先在仓库现有代码上试跑，与现有风格对齐、避免大面积历史噪音 Diff）。
- `runtime-hook.mjs` 中 Bash 命令正则解析与路径归一化（含 macOS `/private/var` 与 Windows 反斜杠路径）的实现细节。
- `scripts/harness/setup.sh` 工具链体检报告的终端排版与配色细节。
- `.claude/settings.json`、`.codex/hooks.json`、`.gemini/settings.json` 中各事件超时时间（如 `PreToolUse` 10s、`PostToolUse` 15s、`Stop` 30s）。
