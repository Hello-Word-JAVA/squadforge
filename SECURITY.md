# Security Policy

## Supported Versions

| Version | Supported |
| --- | --- |
| `0.1.x` (`main`) | Yes |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities (such as authentication bypass, sandbox escape, command injection, or SSRF).

Instead, report vulnerabilities privately via **[GitHub Private Vulnerability Reporting](https://github.com/Hello-Word-JAVA/squadforge/security/advisories/new)**. Include:

1. Affected component (`server-go`, `executor-rust`, or `web`) and deployment mode (`--standalone=true` or clustered).
2. Minimal reproduction steps or proof-of-concept payload.
3. Expected security boundary vs. observed behavior.

We aim to acknowledge reports within **72 hours** and coordinate disclosure once a fix and regression test are released.

## Operational Hardening Recommendations

- **Fresh Internet-Facing Deployments**: The very first registered account is automatically promoted to **Platform Administrator**. Complete initial admin registration immediately upon deployment, then configure registration review, email domain allowlists, or disable open self-registration in **Platform Settings**.
- **Transport Security**: Always terminate TLS (`https://` and `wss://`) in production and configure `SQUADFORGE_PUBLIC_BASE_URL` to your external HTTPS origin.
- **Host-Controlled Executor Overrides**: Security-sensitive CLI binary paths (`SQUADFORGE_CUSTOM_CLI_BIN`, `SQUADFORGE_<PROVIDER>_CLI_BIN`) and auto-approval flags are intentionally read **only from the executor host OS environment**, never from server-dispatched task variables.
