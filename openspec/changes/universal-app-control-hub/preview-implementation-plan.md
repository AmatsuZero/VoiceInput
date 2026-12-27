# Preview 发布修复实施计划

> 执行时使用 `superpowers:executing-plans` 或 `superpowers:subagent-driven-development`，按任务核对验收证据。

**目标**　修复 macOS 主包和 Safari 包装器的归档，恢复 `main` 的滚动 Preview。

**架构**　在现有工作流内为两次 Xcode 构建指定各自的 Release 产物目录。归档步骤从同一个目录变量拼出预期 bundle。沿用现有签名、Artifact 名称和发布逻辑。

**工具**　GitHub Actions、XcodeGen、Xcode、`codesign`、`ditto`、`gh`。

**设计**　[Preview 与应用控制 Phase 0 收尾设计](closeout-design.md)。

## 约束

- 以实时 `origin/main` 创建 `.worktrees/fix-preview-macos-products` 对应的独立修复分支，使用仓库 `make worktree-new NAME=fix-preview-macos-products PREFIX=fix BASE=origin/main`。
- Xcode 和 SwiftPM checkout 目录留在该 worktree。主 App 继续使用 `Release`、`arm64` 和现有 ad-hoc 签名方式。发布由审核后的 `main` 触发。

## 评审重点

- 工作区自定义 `Build/Products` 时，归档仍使用本次构建产物。
- 同目录有旧 `.app` 时，缺少新 bundle 或嵌入项须以该路径报错。
- Safari 转换器生成的 `.appex` 必须进入最终包装器 ZIP。
- 解压后的两个 bundle 必须通过签名校验，发布资产与校验文件对应。
- 合并前的验证在本地执行，公开 `preview` 只消费主线发布证据。

### Task 1: 修复两条 macOS 归档路径

**文件**　修改 `.github/workflows/build-preview.yml`。读取 `project.yml`、`scripts/harness/xcode-worktree-setup.sh` 和 `BrowserExtension/scripts/build-safari.sh` 核对目标。

**接口**　`build-macos` job 对两组步骤分别提供绝对路径 `VOICEINPUT_PREVIEW_PRODUCTS`、`SAFARI_PREVIEW_PRODUCTS`，置于 `$GITHUB_WORKSPACE/build/preview-products/` 的不同子目录。消费者为 `VoiceInput.app` 和 `VoiceInputSafariExtension.app` 归档步骤，Artifact 名称和 ZIP 路径与现有下载、发布逻辑一致。

- [ ] 核对已失败的 `52063807101`，保留 `Touch .../Build/Products/Release/VoiceInput.app`、`BUILD SUCCEEDED`、归档失败的三条证据。
- [ ] 给主 App 和 Safari 的 `xcodebuild` 分别传入 `CONFIGURATION_BUILD_DIR`。保留现有 `DerivedData`，并给 SwiftPM 使用对应项目下的 `DerivedData/SourcePackages`。归档时直接检查配置目录下的指定 bundle。
- [ ] 主包检查 `Contents/MacOS/VoiceInput` 和 `Contents/MacOS/voiceinput-mcp`，按现有顺序签名。Safari 检查 `Contents/MacOS/VoiceInputSafariExtension` 和 `Contents/PlugIns` 下的 `.appex` 主可执行文件。完成签名后运行 `codesign --verify --deep --strict`，再写现有 ZIP 路径。
- [ ] 在隔离 worktree 用 `xcodegen generate` 和 `pnpm --dir BrowserExtension install --frozen-lockfile` 准备构建，执行工作流中相同的主 App 和 Safari 构建/归档步骤。使用本地 `GITHUB_WORKSPACE` 指向 worktree，以 `unzip -t` 和临时目录解压后的 `codesign --verify --deep --strict` 验证两个 ZIP。用一个空的预期产物目录验证归档失败，工作区中的旧 app 仍无法通过该检查。
- [ ] 运行 `actionlint`（如已安装）、内嵌 Bash 的 `bash -n`、`git diff --check`、`make preflight BASE=origin/main`。按仓库评审流程检查工作流并提交 `fix(release): resolve macOS preview bundle output paths`。

### Task 2: 验证主线 Preview 发布

**接口**　任务一提供独立修复分支和两个可验证的本地 ZIP。现有 `Build Preview Artifacts & Release` 工作流提供公开 `preview` 资产。

- [ ] 将本地打包验证证据放入修复的评审材料。确认评审后的修复提交已进入 `main`。
- [ ] 用 `gh run list --repo AmatsuZero/VoiceInput --branch main --workflow build-preview.yml --commit <合入提交>` 找到 workflow，用 `gh run watch <run-id> --exit-status` 跟踪该次运行。若失败，定位具体步骤并修复本计划范围内的问题。
- [ ] 用 `gh release view preview --repo AmatsuZero/VoiceInput --json url,isPrerelease,body,assets` 检查 Preview 来源提交和资产。下载发布的 `SHA256SUMS.txt` 和 ZIP，在同一目录执行 `shasum -a 256 -c SHA256SUMS.txt`。以该次发布完成作为 Phase 0 工作的主线基线。
