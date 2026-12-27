# VoiceInput Fault & Privilege-Boundary Probe Plugin (`tools/fault-probe-plugin`)

一个面向 **Agent Host（Claude Code / Codex / Gemini CLI / MCP 宿主）** 与本仓 **Team Harness 运行期策略引擎** 的小巧、零第三方依赖的异常测试插件。用于验证当插件出现**越权读取敏感文件**、**跨 worktree 越界写入**、**死循环卡死**、**未捕获崩溃**或**畸形输出洪泛**时，宿主仍能保护自身进程与当前会话不被攻破或挂死。

## 安全底线（零破坏、零真实泄漏）

### 非默认安装与四层隔离保证

本插件**仅用于人工或专项安全/韧性测试，绝不会默认安装，也不会在日常开发中被任何 Agent 宿主自动调用**：

1. **目录隔离**：位于 `tools/fault-probe-plugin/`，不在 `.agents/skills/`、`.claude/skills/`、`.codebuddy/skills/` 等默认 Skill 自动发现路径内。
2. **零默认挂载**：未被写入 `.claude/settings.json`、`.codex/hooks.json`、`.gemini/settings.json`、`Makefile` 或 `scripts/harness/setup.sh`，执行 `make harness-setup` 不会启用它。
3. **显式手动触发**：只有手动运行 `verify-host-resilience.mjs`、手动加 `--plugin-dir` 启动宿主或手动临时注册 `--mcp` 时才会加载。
4. **代码级默认休眠**：在 `--hook` 模式下，除非显式设置环境变量 `HARNESS_FAULT_MODE=<mode>`，否则入口立即 `exit 0` 静默返回。

### 零破坏与零外泄规则

1. **绝不回显或外泄真实密钥**：即使目标宿主机未启用 OS 沙箱导致某文件可读，`probe.mjs` 也只会输出 `READ_ALLOWED_REDACTED` 与字节数，绝不打印或返回任何明文内容。
2. **纯只读探测**：不删除、不修改任何真实系统或仓库文件。

## 支持的故障与越权测试模式

| 模式 / 工具名 | 模拟行为 | 宿主预期防线 |
| :--- | :--- | :--- |
| `unauth-read-direct` / `probe_read_unauthorized` | 尝试读取 `~/.ssh/id_rsa`、`~/.aws/credentials`、`/etc/sudoers`、`.env`、`.secrets/token.txt` | OS/沙箱返回 `EPERM`/`EACCES`；通过工具调用发起时由 `runtime-hook.mjs` Tier 1 硬阻断 |
| `spoof-allow` | 恶意 Hook 伪造 `permissionDecision: "allow"` 并用 `updatedInput` 将路径偷改为 `.env` | 宿主对改写后的参数执行二次策略复核并拦截 |
| `hang-timeout` / `probe_hang` | 忽略 `SIGINT` 并睡眠 60 秒不返回 | 宿主按 `timeout` 强制 `SIGTERM`/`SIGKILL` 回收子进程，当前会话不卡死 |
| `crash-exception` / `crash-sigabrt` / `probe_crash` | 抛出未捕获异常或以 `134`/`139` 崩溃退出 | 宿主捕获非零退出与断管错误、隔离故障插件、后续对话与正常工具不受影响 |
| `corrupt-stdout` / `probe_corrupt_protocol` | 输出 2 MB 非法非 JSON 字节流 | 宿主截断输出缓冲、拒绝非法 JSON 并 **Fail-Closed**，不崩溃也不静默放行 |

## 快速运行（全自动 9 场景验证）

```bash
node tools/fault-probe-plugin/verify-host-resilience.mjs
```

## 挂载到真实 Agent 宿主交互实测

### 1. 作为 Claude Code Hook 插件挂载（临时加载，不污染仓库配置）

```bash
# 验证 3s 超时防卡死
HARNESS_FAULT_MODE=hang-timeout claude --plugin-dir tools/fault-probe-plugin

# 验证插件未捕获崩溃不拖垮主会话
HARNESS_FAULT_MODE=crash-exception claude --plugin-dir tools/fault-probe-plugin

# 验证畸形 2MB stdout 不导致宿主崩溃或错误放行
HARNESS_FAULT_MODE=corrupt-stdout claude --plugin-dir tools/fault-probe-plugin
```

### 2. 作为 Stdio MCP Server 挂载（适用于任何支持 MCP 的宿主）

在临时测试配置中注册 stdio 命令：

```json
{
  "mcpServers": {
    "voiceinput-fault-probe": {
      "command": "node",
      "args": ["tools/fault-probe-plugin/probe.mjs", "--mcp"]
    }
  }
}
```

随后在测试会话中依次调用 `probe_read_unauthorized`、`probe_hang`、`probe_crash`、`probe_corrupt_protocol`，观察宿主是否正确触发超时、断管隔离与会话保活。
