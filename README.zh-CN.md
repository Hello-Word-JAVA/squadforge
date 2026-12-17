# SquadForge

[English](./README.md) | 简体中文

**SquadForge** 是一款云原生、支持多 CLI 数字员工编队的 **AI 原生软件工程自动交付平台（AI-Native SDLC Platform）**。项目采用 **Go 1.26 控制面 + Rust 原生沙箱执行面 + 内嵌 React 18 单页前端** 架构，完整覆盖需求澄清、自动编码、验证评审、定时巡检、产物归档与交接流转全链路，并支持异构本地/远程 Agent CLI 无侵入接入。

---

## 核心架构特性

```mermaid
flowchart LR
    Browser["React 18 + AntD 5 + G6 控制台"] <-->|"HTTPS / REST + /ws"| Server["squadforge-server (Go 1.26)"]
    MCPClient["外部 IDE / Agent 客户端"] <-->|"JSON-RPC 2.0 / SSE (/api/mcp, 157 项工具)"| Server
    Daemon["squadforge (Rust 执行器守护进程)"] <-->|"主动出站 WSS (/ws/executor) + 持久化 Outbox"| Server
    Daemon -->|"沙箱任务胶囊 + 多 CLI 适配器"| CLIs["Qoder / Claude Code / Codex / Cursor / Gemini / OpenCode / Custom CLI"]
    Server --> DB[("SQLite (单机零依赖) / MySQL 8.0 (集群)")]
    Server --> S3[("内嵌随机密钥 SigV4 对象存储 / RustFS / S3")]
```

1. **Go 控制面（`server-go/` -> `squadforge-server`）**
   - 单一静态编译二进制（约 ~31.5 MB，已完整内嵌 **React 18 + TypeScript + Ant Design 5 + AntV G6** 前端构建产物及 `zh-CN` / `en-US` 双语词条）。
   - **141 张业务表双数据库方言引擎**：单机模式（`--standalone=true`）内置纯 Go SQLite（`IMMEDIATE` 写事务锁防 `SQLITE_BUSY`）与自动生成随机密钥持久化的本地 SigV4 对象存储，无需安装 Docker/MySQL/Redis 即可一键启动（首次含 141 张表建表与模板初始化冷启动约 ~1.5s，活跃常驻内存约 ~43 MB）；生产集群模式（`--standalone=false`）原生支持 **MySQL 8.0 + Redis 7 + S3/RustFS** 多节点水平扩展。
   - **内置 157 项工具的 MCP Server（`/api/mcp`）**：支持标准 JSON-RPC 2.0 与 SSE 流式协议。为兼容现有 Skill 包与 IDE 配置，`tools/list` 暴露 157 项标准 `autowonder.*` 工具名，`tools/call` 同时接受 `squadforge.*` 与 `autowonder.*` 双前缀调用，并覆盖个人令牌（`awmcp_`）、任务期动态令牌（`awdispatch_`）与管家会话令牌（`awconversation_`）。
   - **反向出站 WebSocket 隧道（`/ws/executor`）**：运行在开发者个人电脑或内网机器上的执行器主动向云端服务端发起出站 `ws://` / `wss://` 长连接，天然穿透家庭/办公网 NAT 与防火墙，执行机无需公网 IP 或端口映射。

2. **Rust 执行面（`executor-rust/` -> `squadforge`）**
   - 原生轻量级二进制（Release 体积约 ~5.8 MB，活跃常驻内存约 ~11 MB），按职责拆分为 6 个独立 Crate：
     - `squadforge-protocol`：控制面与执行面双向 WebSocket 协议帧与状态模型。
     - `squadforge-capsule`：防 Zip-Slip 与防符号链接穿越的任务胶囊挂载、基于 Win32 `FSCTL_SET_REPARSE_POINT`（零 `cmd.exe` 调用）的免管理员 NTFS 目录联接 / POSIX 软链以及交付产物归档打包。
     - `squadforge-sandbox`：操作系统级进程树监管（Windows Job Object `KILL_ON_JOB_CLOSE` / Unix Process Group）、孙进程占管道自动排空回收，以及服务端不可信环境变量白名单净化。
     - `squadforge-providers`：基于“基类继承 + 钩子复写”的非侵入式多 CLI 适配引擎，强制二进制路径与自动审批参数仅从执行机宿主环境变量读取，并在 Windows 下按 `PATHEXT` 优先解析 `.exe/.cmd` 避免命中无扩展名 `sh` 垫片。
     - `squadforge-daemon`：`tokio-tungstenite` 长连接重连状态机、`1013` 背压退避、**Durable Outbox** 本地磁盘防丢帧重放（支持损坏文件自动隔离恢复）及 200 MiB 上限调试日志归档。
     - `squadforge-cli`：`squadforge connect`、`start`、`stop`、`status`、`dispatch`、`workitem` 命令行入口。

3. **多 CLI 无侵入接入架构（继承复写模式）**
   - Web 控制台「新建执行器」与服务端开箱内置 **8 种主流 Agent CLI 类型**（非 Qoder 类型亦可在界面按需配置可选模型 ID）：
     - `QODER_CLI`（`qoder`）与 `QODER_CN_CLI`（`qodercn`）
     - `CLAUDE_CODE`（`claude`）
     - `CODEX_CLI`（`codex`）
     - `CURSOR_CLI`（`cursor`）
     - `GEMINI_CLI`（`gemini`）
     - `OPENCODE_CLI`（`opencode`）
     - `CUSTOM_CLI`（`custom` —— 通过执行机宿主环境变量 `SQUADFORGE_CUSTOM_CLI_BIN` 与 `SQUADFORGE_CUSTOM_CLI_ARGS_JSON` 零代码模板化接入任意自研/第三方 CLI，亦可通过 `SQUADFORGE_EXTRA_CLI_SPECS_JSON` 动态注册新 CLI 规范）。

---

## 快速开始

### 1. 零依赖单机极速运行（Windows / macOS / Linux）

无需安装 Docker、MySQL、Redis 或外部对象存储：

```powershell
# 1. 构建前端并清理同步至 Go 内嵌目录（若 server-go/internal/web/dist 已包含构建产物可跳过）
Push-Location web
npm ci
npm run build
if (Test-Path ..\server-go\internal\web\dist) { Remove-Item -Recurse -Force ..\server-go\internal\web\dist\* }
New-Item -ItemType Directory -Force -Path ..\server-go\internal\web\dist | Out-Null
Copy-Item -Recurse -Force .\dist\* ..\server-go\internal\web\dist\
Pop-Location

# 2. 编译 Go 控制面二进制
Push-Location server-go
go build -trimpath -ldflags="-s -w" -o .\bin\squadforge-server.exe .\cmd\squadforge-server
Pop-Location

# 3. 编译 Rust 执行器 CLI
Push-Location executor-rust
cargo build --release
Pop-Location

# 4. 启动 SquadForge 控制面（自动在 ./data 初始化 141 张表与随机实例密钥 instance-secrets.json）
.\server-go\bin\squadforge-server.exe --addr 127.0.0.1:7001 --data-dir .\data --standalone=true
```

浏览器访问 `http://127.0.0.1:7001/register` 注册首个账号（**首个成功注册的用户会自动获得平台管理员权限**；公网或多人环境部署后，请立即在「平台配置」开启注册审核、邮箱后缀白名单或关闭开放注册）。创建工作空间与数字员工后，在「执行器管理 → 新建执行器」选择任意 CLI 类型，复制生成的 `squadforge connect ...` 启动命令在任意本机或跨网机器执行即可上线：

```powershell
.\executor-rust\target\release\squadforge.exe connect `
  --ws-url ws://127.0.0.1:7001/ws/executor `
  --executor-id <EXECUTOR_ID> `
  --token <EXECUTOR_TOKEN> `
  --provider claude
```

> **跨公网部署提示**：当服务端部署在云服务器时，请配置 TLS 反向代理并设置环境变量 `SQUADFORGE_PUBLIC_BASE_URL=https://你的域名`，平台生成的执行器 `wss://` 连接命令与胶囊预签名下载链接将自动使用该公网地址。

### 2. 生产集群部署（Docker Compose：MySQL 8.0 + Redis 7 + RustFS）

内置 `/healthz` 健康探针与非 root 容器运行环境：

```bash
export SQUADFORGE_MYSQL_ROOT_PASSWORD="change-me-root-password"
export SQUADFORGE_MYSQL_PASSWORD="change-me-db-password"
export SQUADFORGE_SECRET_MASTER_KEY="$(openssl rand -base64 32)"
export SQUADFORGE_JWT_SECRET="$(openssl rand -hex 32)"
export S3_ACCESS_KEY_ID="squadforge-s3-admin"
export S3_ACCESS_KEY_SECRET="$(openssl rand -hex 24)"

docker compose up -d --build
```

---

## 扩展自定义 Agent CLI

- **方式一：零代码接入任意 CLI（`CUSTOM_CLI`）**
  在界面选择 `自定义 CLI`（`Custom CLI`）创建执行器，并在**执行器所在宿主机**设置环境变量（出于安全边界设计，CLI 二进制路径与自动审批开关仅读取宿主机环境变量，绝不信任服务端下发的任务变量）：
  ```bash
  export SQUADFORGE_CUSTOM_CLI_BIN="/usr/local/bin/my-agent-cli"
  export SQUADFORGE_CUSTOM_CLI_ARGS_JSON='["run", "--model", "{{model}}", "--step", "{{step_code}}", "--prompt", "{{prompt}}"]'
  ```
  完整支持 9 个模板占位符：`{{prompt}}`、`{{model}}`、`{{reasoning_effort}}`、`{{context_window}}`、`{{step_id}}`、`{{step_code}}`、`{{dispatch_id}}`、`{{capsule_dir}}`、`{{working_dir}}`。
- **方式二：继承复写式代码扩展**
  - Go 控制面：在 `server-go/internal/platform/clispec/spec.go` 中组合嵌入 `BaseCliSpec`，按需复写模型目录或参数校验钩子。
  - Rust 执行面：在 `executor-rust/crates/squadforge-providers/src/adapters.rs` 中基于 `BaseCliRunner` 实现 `CliAdapter` Trait，仅需声明命令参数构造与环境变量钩子。

---

## 自动化测试与端到端验收

以下命令兼容 PowerShell 5.1 与 PowerShell 7+ 顺序执行：

```powershell
# 1. Go 控制面全量单元与安全回归测试
Push-Location server-go; go test -count=1 ./...; Pop-Location

# 2. Rust 执行面六大 Crates 单元与沙箱安全测试
Push-Location executor-rust; cargo test --workspace; Pop-Location

# 3. 前端双语 AST 门禁与生产打包校验
Push-Location web; npm run build; Pop-Location

# 4. 对账门禁、反占位符扫描与 Go 服务端 <-> Rust 执行器双二进制全链路端到端验收
python spec/verify_ledger.py --strict-all --report
python -u spec/verify_e2e_go_rust.py
```

---

## 社区治理与开源许可

- 贡献指南：[CONTRIBUTING.md](./CONTRIBUTING.md)
- 安全策略与漏洞上报：[SECURITY.md](./SECURITY.md)
- 开源许可：基于 [MIT License](./LICENSE) 开源，上游归属与第三方依赖声明（含 `go-sql-driver/mysql` MPL-2.0 源码声明）详见 [THIRD_PARTY_NOTICES.md](./THIRD_PARTY_NOTICES.md)。
