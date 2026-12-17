# Third-Party Notices

## Upstream Attribution

`SquadForge` (`github.com/Hello-Word-JAVA/squadforge`) is a cloud-native Go + Rust + React architectural refactoring and multi-CLI extension derived from [`alibabacloud-autowonder`](https://github.com/aliyun/alibabacloud-autowonder) (v1.4.1), originally released under the MIT License (`Copyright (c) 2026 Alibaba Cloud`). The web frontend (`web/`) and database schema migrations are adapted under the MIT License.

---

## Go Control Plane Dependencies (`server-go/go.mod`)

### Direct Dependencies
- `github.com/go-sql-driver/mysql` (`v1.11.0`) — **Mozilla Public License 2.0 (MPL-2.0)**. Used unmodified via standard Go module linkage; its complete upstream source code is available at <https://github.com/go-sql-driver/mysql>.
- `github.com/golang-jwt/jwt/v5` (`v5.4.0`) — MIT License
- `github.com/google/uuid` (`v1.6.0`) — BSD-3-Clause License
- `github.com/gorilla/websocket` (`v1.5.3`) — BSD-2-Clause License
- `golang.org/x/crypto` (`v0.61.0`) — BSD-3-Clause License
- `gopkg.in/yaml.v3` (`v3.0.1`) — MIT / Apache-2.0 License
- `modernc.org/sqlite` (`v1.64.0`) — BSD-3-Clause License

### Transitive Dependencies
- `filippo.io/edwards25519` — BSD-3-Clause License
- `github.com/dustin/go-humanize` — MIT License
- `github.com/mattn/go-isatty` — MIT License
- `github.com/ncruces/go-strftime` — MIT License
- `github.com/remyoudompheng/bigfft` — BSD-3-Clause License
- `golang.org/x/sys` — BSD-3-Clause License
- `modernc.org/libc`, `modernc.org/mathutil`, `modernc.org/memory` — BSD-3-Clause License

---

## Rust Executor Workspace Dependencies (`executor-rust/Cargo.toml`)

- `serde`, `serde_json` — MIT OR Apache-2.0 License
- `thiserror` — MIT OR Apache-2.0 License
- `clap` — MIT OR Apache-2.0 License
- `sha2`, `md-5`, `hex` — MIT OR Apache-2.0 License
- `tokio`, `tokio-tungstenite`, `futures-util` — MIT License / MIT OR Apache-2.0 License
- `reqwest`, `url` — MIT OR Apache-2.0 License
- `zip` — MIT License
- `flate2` — MIT OR Apache-2.0 License
- `chrono` — MIT OR Apache-2.0 License
- `tempfile` — MIT OR Apache-2.0 License

---

## Frontend Runtime & Build Dependencies (`web/package.json`)

- `react`, `react-dom`, `react-router-dom` — MIT License
- `antd`, `@ant-design/icons` — MIT License
- `@antv/g6` — MIT License
- `@tanstack/react-query`, `zustand`, `axios` — MIT License
- `@tiptap/core`, `@tiptap/react`, `@tiptap/starter-kit`, `@tiptap/extension-*`, `tiptap-markdown` — MIT License
- `echarts` — Apache-2.0 License
- `mermaid` — MIT License
- `i18next`, `react-i18next` — MIT License
- `jszip`, `copy-to-clipboard` — MIT License
- `react-markdown`, `remark-gfm`, `rehype-raw`, `rehype-sanitize` — MIT License
- `vite`, `vitest`, `typescript`, `eslint`, `msw`, `jsdom`, `playwright` (devDependencies) — MIT / Apache-2.0 Licenses
