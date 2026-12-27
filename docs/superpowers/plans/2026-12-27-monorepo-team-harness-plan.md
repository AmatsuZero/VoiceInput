# VoiceInput Monorepo 跨 Agent 团队 Harness 分阶段实施计划（V1）

- **日期**：2026-12-27
- **对应设计文档**：`docs/superpowers/specs/2026-12-27-monorepo-team-harness-design.md`（v2，已确认）
- **开发工作树**：`.worktrees/team-harness`（分支 `feat/team-harness`）

---

## 阶段总览

| 阶段 | 核心交付 | 验证目标 |
| :--- | :--- | :--- |
| **Phase 1** | 单一真源（`AGENTS.md` + 模板 + 三端薄入口）、6 份 `.agents/rules/*.md`、OpenSpec 2.0 初始化与 `openspec/config.yaml`、3 个实验 Skill 及软链对齐 | `openspec validate` 通过；YAML frontmatter 与软链完整有效 |
| **Phase 2** | 五语言 Lint / Prettify 基线（`.swiftlint.yml`、`.swiftformat`、`BrowserExtension/biome.json` + `@biomejs/biome`、`.clang-format`、`rustfmt.toml`） | `swiftformat`/`swiftlint`/`biome`/`go` 检查在现有代码上无非预期规则报错 |
| **Phase 3** | Xcode 27 多 Worktree 并行编译隔离（`project.yml` + `xcode-worktree-setup.sh`）与 Worktree 生命周期脚本（`worktree-new.sh` + `worktree-cleanup.sh`） | 双 worktree 独立 `DerivedData` + 共享 CAS 软链，并行 `xcodebuild` 零锁冲突；5 重安全清理测试全通过 |
| **Phase 4** | 确定性审查器（`mr-preflight.mjs`/`.sh`）+ 统一运行期 Hook 策略引擎（`runtime-hook.mjs`）+ 三端 Hook 配置（`.claude/settings.json`、`.codex/hooks.json`、`.gemini/settings.json`） | Claude Code / Codex / Gemini CLI 三端 Tier 1/2/3 与 `Stop`/`AfterAgent` 模拟测试全通过 |
| **Phase 5** | `.githooks/`（`commit-msg`、`pre-commit`、`post-merge`）、`check-staged.sh`、`setup.sh` 与根 `Makefile` | `make harness-setup`、`make preflight`、Git Hook 拦截与放行全部验证通过 |
| **Phase 6** | 端到端 V1 7 项验收基线自动化实测（`scripts/harness/test-harness.mjs` + 真实 Xcode 并行编译与临时 Worktree 清理演练） | 设计文档 5.10 节全部 7 项验收基线实测通过，清零临时测试产物 |

---

## 分阶段详细任务

### Phase 1：单一真源、规则矩阵、OpenSpec 2.0 与首批实验 Skill
1. 更新 `.gitignore`，追加 `AGENTS.override.md`、`/Build/`、`target/`、`cmake-build-*/`。
2. 编写 `AGENTS.md`（团队唯一真源：多语言架构、Worktree/Commit 规范、五语言命令面、Xcode 27 与 Rust/C++ 编译隔离规范、隐私零明文红线、Team Mode 自动闭环流程）与 `AGENTS.override.example.md`。
3. 编写薄入口文件：`CLAUDE.md`、`GEMINI.md`、`CODEBUDDY.md`（零规则复制，条件引用 `./AGENTS.override.md`）。
4. 编写 `.agents/rules/*.md` 6 份一级扁平规则文件，均含合法 Antigravity YAML frontmatter：
   - `00-git-worktree-commits.md`（`always_on`）
   - `10-swift-macos-xcode27.md`（`glob`）
   - `20-typescript-extension.md`（`glob`）
   - `30-go-browser-bridge.md`（`glob`）
   - `35-rust-cpp-windows.md`（`glob`）
   - `40-team-review-protocol.md`（`model_decision`）
5. 使用官方 OpenSpec 2.0 CLI 执行 `pnpm dlx @fission-ai/openspec@latest init --scope project --tools claude,codex,gemini,antigravity,codebuddy`，并定制 `openspec/config.yaml`（`context`、`rules`、`operations`、`lifecycle`）。
6. 编写 3 个自定义实验 Skill（避开 `openspec-*` 前缀）：
   - `.agents/skills/team-mr-reviewer/SKILL.md`
   - `.agents/skills/team-simplify/SKILL.md`
   - `.agents/skills/team-worktree-lifecycle/SKILL.md`
7. 建立 `.claude/skills/*`、`.claude/rules/*` 与 `.codebuddy/skills/*` 指向 `../../.agents/` 的相对软链。

### Phase 2：五语言 Lint / Prettify 基线
1. 编写 `.swiftlint.yml` 与 `.swiftformat`（与现有 Swift 6 源码风格对齐，试跑验证）。
2. 在 `BrowserExtension/` 中安装 `@biomejs/biome` 为 `devDependency`，编写 `BrowserExtension/biome.json`，并在 `BrowserExtension/package.json` 增加 `lint`、`format`、`format:check` 脚本。
3. 编写 `.clang-format`（面向 `CRNNoise` 与 Windows C/C++）与 `rustfmt.toml`（面向 Windows Rust）。

### Phase 3：Xcode 27 多 Worktree 隔离与 Worktree 生命周期脚本
1. 更新 `project.yml`：添加 `options.postGenCommand: ./scripts/harness/xcode-worktree-setup.sh` 及 Xcode 27 编译缓存与路径隔离编译参数。
2. 实现 `scripts/harness/xcode-worktree-setup.sh`（macOS 平台保护、幂等写入 `WorkspaceSettings.xcsettings`、本地 `ModuleCache.noindex`/`SDKExplicitPrecompiledModules` 与共享 `CompilationCache.noindex` 软链）。
3. 实现 `scripts/harness/worktree-new.sh`（创建 `.worktrees/<name>`、按 OS 执行缓存初始化、自动软链主仓 `AGENTS.override.md`）。
4. 实现 `scripts/harness/worktree-cleanup.sh`（五重安全检查、统计释放空间、`--dry-run`/`--apply`/`--from-hook`、`HARNESS_AUTO_CLEAN_WORKTREE=0` 开关、清理 `DerivedData/`/`Build/`/`target/`/`cmake-build-*`/`node_modules/`）。

### Phase 4：确定性审查器（`mr-preflight`）与运行期 Hook 策略引擎
1. 实现 `scripts/harness/mr-preflight.mjs` + 薄封装 `scripts/harness/mr-preflight.sh`：
   - 五语言新增 diff 隐私明文日志与密钥扫描（Blocker）
   - 变更文件增量 Format/Lint 扫描（Blocker / 缺失工具降级 Advisory，`HARNESS_STRICT=1` 升为 Blocker）
   - 高风险文件路径指纹（`high_risk_files[]`）
   - 受影响模块与验证命令映射（未伴随测试变动标 Major）
   - 分支与 OpenSpec 卫生检查（Advisory）
2. 实现 `scripts/harness/runtime-hook.mjs`：
   - 支持 `--agent claude|codex|gemini` 与 `--event session-start|pre-tool|post-tool|stop`
   - 完整实现设计文档 5.6 节 12 项三级分级矩阵（Tier 1 硬阻断 / Tier 2 审批或安全降级 / Tier 3 提示放行）
   - 实现 `PostToolUse`/`AfterTool` 单文件增量 Format/Lint 提示
   - 实现 `Stop`/`AfterAgent` 零打扰快速通道、`stop_hook_active` + `session_id` 2 次重试上限防死循环、确定性 Blocker 拦截
3. 编写三端薄 Hook 配置文件：`.claude/settings.json`、`.codex/hooks.json`、`.gemini/settings.json`。

### Phase 5：确定性 Git Hooks、`setup.sh` 与根 `Makefile`
1. 实现 `.githooks/commit-msg`（Conventional Commits + 11 个合法 scope，含 `win`）。
2. 实现 `.githooks/pre-commit` 与 `scripts/harness/check-staged.sh`（`main` 直推保护 + 暂存区增量五语言检查）。
3. 实现 `.githooks/post-merge`（`main` 合入后触发 `worktree-cleanup.sh --from-hook`）。
4. 实现 `scripts/harness/setup.sh`（激活 `core.hooksPath`、对齐软链、按 OS 初始化 Xcode 缓存、打印工具链体检）。
5. 实现根 `Makefile`（`harness-setup`、`preflight`、`format`、`lint`、`test`、`worktree-new`、`worktree-clean`、`worktree-clean-dry`）。

### Phase 6：全量 V1 验收自测与收尾
1. 编写并运行自动化测试 `scripts/harness/test-harness.mjs`，覆盖验收项 1、2、3、4、7。
2. 实测验收项 5：在主仓或临时测试 worktree 与当前 worktree 并行运行 `xcodegen` + `xcode-worktree-setup.sh` + 双 `xcodebuild -derivedDataPath ...` 编译验证无锁冲突。
3. 实测验收项 6：创建临时合并 worktree（干净 / 含未跟踪文件 / 含真实 `AGENTS.override.md`），验证 `worktree-cleanup.sh` 精准清理并保护个人文件。
4. 对照设计文档运行自我 `mr-preflight` 与检查，确保本分支零遗留临时文件、提交历史干净。
