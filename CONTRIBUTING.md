# Contributing to SquadForge

Thank you for contributing to **SquadForge**!

## Project Structure

- `server-go/` — Go 1.26 Control Plane, 141-table dual-dialect storage (SQLite / MySQL 8.0), WebSocket hub, and 157-tool MCP server.
- `executor-rust/` — 6-crate Rust Native Client Runtime & Multi-CLI sandboxed executor (`squadforge`).
- `web/` — React 18 + TypeScript + Ant Design 5 + AntV G6 web console (embedded into `server-go/internal/web/dist` at release build time).
- `spec/` — Parity ledger, zero-stub static audit (`verify_ledger.py`), and dual-binary E2E acceptance suite (`verify_e2e_go_rust.py`).

## Prerequisites

- **Go** `>= 1.26`
- **Rust** `>= 1.82` (2021 edition)
- **Node.js** `>= 22` & `npm`
- **Python** `>= 3.10` (for `spec/` verification scripts)

## Local Verification Before Submitting a Pull Request

1. **Frontend i18n, Typecheck, Tests & Clean Embed Sync**:
   ```bash
   cd web
   npm ci
   npm run check:i18n
   npm run test:run
   npm run build
   rm -rf ../server-go/internal/web/dist/*
   cp -r dist/* ../server-go/internal/web/dist/
   ```
2. **Go Control Plane Tests & Vet**:
   ```bash
   cd ../server-go
   go vet ./...
   go test -count=1 ./...
   ```
3. **Rust Executor Workspace Tests**:
   ```bash
   cd ../executor-rust
   cargo test --workspace
   ```
4. **Anti-Stub & Dual-Binary End-to-End Acceptance**:
   ```bash
   cd ..
   python spec/verify_ledger.py --strict-all
   python -u spec/verify_e2e_go_rust.py
   ```

## Coding Conventions

- **API Naming**: External JSON request/response fields and new API paths use `camelCase`.
- **Multi-CLI Extensions**: Prefer composition/inheritance (`clispec.BaseCliSpec` in Go and `CliAdapter` + `BaseCliRunner` in Rust) rather than invasive `switch` branches across core scheduling code.
- **Bilingual i18n**: Any new frontend UI string must be added in lockstep to both `web/src/shared/i18n/locales/zh-CN/` and `en-US/` and pass `npm run check:i18n`.
- **Zero Stubs**: Do not commit `TODO`, `FIXME`, `todo!()`, or `unimplemented!()` placeholders in `server-go/` or `executor-rust/`.
