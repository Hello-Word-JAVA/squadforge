# SquadForge

English | [简体中文](./README.zh-CN.md)

**SquadForge** is a cloud-native, multi-agent AI-SDLC delivery platform built with a **Go 1.26 Control Plane**, a **Rust Native Sandboxed Execution Runtime**, and an **Embedded React 18 SPA**. It orchestrates digital worker squads across requirements clarification, code implementation, verification, code review, scheduled patrols, and deliverable archiving—while connecting seamlessly to heterogeneous local or remote Agent CLIs.

---

## Architecture Highlights

```mermaid
flowchart LR
    Browser["React 18 + AntD 5 + G6 SPA"] <-->|"HTTPS / REST + /ws"| Server["squadforge-server (Go 1.26)"]
    MCPClient["External IDEs & Agents"] <-->|"JSON-RPC 2.0 / SSE (/api/mcp, 157 Tools)"| Server
    Daemon["squadforge (Rust Executor Daemon)"] <-->|"Outbound WSS (/ws/executor) + Durable Outbox"| Server
    Daemon -->|"Sandboxed Capsule + Adapter"| CLIs["Qoder / Claude Code / Codex / Cursor / Gemini / OpenCode / Custom CLI"]
    Server --> DB[("SQLite (Standalone) / MySQL 8.0 (Cluster)")]
    Server --> S3[("Embedded SigV4 S3 / RustFS / S3")]
```

1. **Go Control Plane (`server-go/` -> `squadforge-server`)**
   - Single static binary (~31.5 MB including embedded **React 18 + TypeScript + Ant Design 5 + AntV G6** web assets and bilingual `zh-CN` / `en-US` localization bundles).
   - **Dual-Dialect 141-Table Storage Engine**: runs zero-dependency out-of-the-box with Pure-Go SQLite + local random-keyed SigV4 object storage (`--standalone=true`, ~1.5s first-boot 141-table migration, ~43 MB active RSS), or scales horizontally across **MySQL 8.0 + Redis 7 + S3/RustFS** (`--standalone=false`).
   - **Built-in 157-Tool MCP Server (`/api/mcp`)**: full JSON-RPC 2.0 & SSE Model Context Protocol support. `tools/list` exposes the 157 canonical `autowonder.*` tool identifiers for compatibility with existing Skills and IDE profiles, while `tools/call` accepts both `squadforge.*` and `autowonder.*` namespaces across personal (`awmcp_`), live task-dispatch (`awdispatch_`), and Chief conversation (`awconversation_`) credentials.
   - **Outbound Reverse-Tunnel WebSocket Hub (`/ws/executor`)**: executors behind home/office NAT or firewalls dial outbound to cloud servers—zero public IP or port-forwarding required on worker machines.

2. **Rust Execution Plane (`executor-rust/` -> `squadforge`)**
   - Lightweight native binary (~5.8 MB release binary, ~11 MB active RSS) organized into 6 modular crates:
     - `squadforge-protocol`: bidirectional WebSocket frame contracts & state types.
     - `squadforge-capsule`: Zip-Slip- and symlink-traversal-proof task capsule extraction, direct Win32 `FSCTL_SET_REPARSE_POINT` NTFS Directory Junctions / POSIX symlinks, and artifact packaging.
     - `squadforge-sandbox`: OS process-tree supervision (Windows Job Objects with `KILL_ON_JOB_CLOSE` / Unix Process Groups), post-exit orphan pipe draining, and strict untrusted server env sanitization.
     - `squadforge-providers`: non-invasive inheritance/override **Multi-CLI Adapter & Runner** layer with host-only binary/approval governance and Windows `PATHEXT` shim resolution.
     - `squadforge-daemon`: `tokio-tungstenite` persistent connection loop, **Durable Outbox** disk replay across `1013` backpressure/network drops, and 200 MiB bounded debug-log archiving.
     - `squadforge-cli`: `squadforge connect`, `start`, `stop`, `status`, `dispatch`, and `workitem` CLI commands.

3. **Extensible Multi-CLI Integration (Inheritance / Override Pattern)**
   - Built-in support for **8 Agent CLI client kinds** selectable directly in the Web UI and API (with optional model ID configuration for all non-Qoder CLIs):
     - `QODER_CLI` (`qoder`) & `QODER_CN_CLI` (`qodercn`)
     - `CLAUDE_CODE` (`claude`)
     - `CODEX_CLI` (`codex`)
     - `CURSOR_CLI` (`cursor`)
     - `GEMINI_CLI` (`gemini`)
     - `OPENCODE_CLI` (`opencode`)
     - `CUSTOM_CLI` (`custom` — zero-code template integration via host-controlled `SQUADFORGE_CUSTOM_CLI_BIN` & `SQUADFORGE_CUSTOM_CLI_ARGS_JSON`, plus dynamic server spec registration via `SQUADFORGE_EXTRA_CLI_SPECS_JSON`).

---

## Quickstart

### 1. Zero-Dependency Standalone Mode (Windows / macOS / Linux)

No Docker, MySQL, Redis, or external S3 service required:

```powershell
# 1. Build Frontend & cleanly sync into Go embed directory (optional if server-go/internal/web/dist is already populated)
Push-Location web
npm ci
npm run build
if (Test-Path ..\server-go\internal\web\dist) { Remove-Item -Recurse -Force ..\server-go\internal\web\dist\* }
New-Item -ItemType Directory -Force -Path ..\server-go\internal\web\dist | Out-Null
Copy-Item -Recurse -Force .\dist\* ..\server-go\internal\web\dist\
Pop-Location

# 2. Build Go Control Plane
Push-Location server-go
go build -trimpath -ldflags="-s -w" -o .\bin\squadforge-server.exe .\cmd\squadforge-server
Pop-Location

# 3. Build Rust Executor CLI
Push-Location executor-rust
cargo build --release
Pop-Location

# 4. Start SquadForge Control Plane (auto-migrates all 141 tables & generates ./data/instance-secrets.json)
.\server-go\bin\squadforge-server.exe --addr 127.0.0.1:7001 --data-dir .\data --standalone=true
```

Open `http://127.0.0.1:7001/register` in your browser (the first registered user is automatically promoted to **Platform Administrator**; on public deployments, immediately configure registration review or email domain allowlists in Platform Settings), create a workspace, add an executor for your preferred CLI, and run the generated `squadforge connect ...` command on any local or remote worker machine:

```powershell
.\executor-rust\target\release\squadforge.exe connect `
  --ws-url ws://127.0.0.1:7001/ws/executor `
  --executor-id <EXECUTOR_ID> `
  --token <EXECUTOR_TOKEN> `
  --provider claude
```

### 2. Production Clustered Mode (Docker Compose)

Deploys `squadforge-server` (`--standalone=false`, healthchecked on `/healthz`) backed by **MySQL 8.0**, **Redis 7**, and **RustFS (S3)**:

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

## Extending Custom Agent CLIs

- **Zero-Code Custom CLI (`CUSTOM_CLI`)**: choose **Custom CLI** when creating an executor in the UI, and set environment variables **on the executor host** (for security, executable paths and approval flags are never read from server-dispatched environment variables):
  ```bash
  export SQUADFORGE_CUSTOM_CLI_BIN="/usr/local/bin/my-agent-cli"
  export SQUADFORGE_CUSTOM_CLI_ARGS_JSON='["run", "--model", "{{model}}", "--step", "{{step_code}}", "--prompt", "{{prompt}}"]'
  ```
  Supported placeholders: `{{prompt}}`, `{{model}}`, `{{reasoning_effort}}`, `{{context_window}}`, `{{step_id}}`, `{{step_code}}`, `{{dispatch_id}}`, `{{capsule_dir}}`, `{{working_dir}}`.
- **Code-Level CLI Extension**:
  - Go Control Plane: embed `clispec.BaseCliSpec` in `server-go/internal/platform/clispec/spec.go` and override only the hook methods that differ.
  - Rust Execution Plane: implement `CliAdapter` on top of `BaseCliRunner` in `executor-rust/crates/squadforge-providers/src/adapters.rs`.

---

## Verification & Quality Gates

```powershell
# 1. Go Control Plane unit & security regression suite
Push-Location server-go; go test -count=1 ./...; Pop-Location

# 2. Rust Executor 6-crate workspace unit & sandbox security suite
Push-Location executor-rust; cargo test --workspace; Pop-Location

# 3. Frontend bilingual i18n AST gate & production bundle check
Push-Location web; npm run build; Pop-Location

# 4. Parity ledger, anti-stub audit & live Dual-Binary E2E acceptance (Go Server <-> Rust Executor)
python spec/verify_ledger.py --strict-all --report
python -u spec/verify_e2e_go_rust.py
```

---

## Community & Security

- Contribution guidelines: [CONTRIBUTING.md](./CONTRIBUTING.md)
- Vulnerability reporting & hardening guide: [SECURITY.md](./SECURITY.md)
- License: [MIT License](./LICENSE) — see [THIRD_PARTY_NOTICES.md](./THIRD_PARTY_NOTICES.md) for upstream attribution and open-source dependency notices.
