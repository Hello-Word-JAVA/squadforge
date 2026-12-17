#!/usr/bin/env python3
"""
Builds the authoritative, zero-omission Parity Ledger (spec/parity-ledger.json)
directly from the read-only Golden Reference Oracle (d:/workSpace/alibabacloud-autowonder).

Every Java Controller, HTTP endpoint, MySQL table, MCP tool, WebSocket endpoint,
and background scheduled job is inventoried and assigned to a deterministic Phase (1..8).
"""
from __future__ import annotations

import datetime as dt
import json
import os
import re
from collections import defaultdict
from typing import Any

NEXT_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ORACLE_ROOT = os.environ.get(
    "SQUADFORGE_ORACLE_ROOT",
    os.environ.get(
        "AUTOWONDER_ORACLE_ROOT",
        os.path.join(os.path.dirname(NEXT_ROOT), "alibabacloud-autowonder"),
    ),
)
JAVA_ROOT = os.path.join(ORACLE_ROOT, "src", "main", "java", "com", "aliyun")
SPEC_DIR = os.path.join(NEXT_ROOT, "spec")

# Deterministic Phase assignment for every top-level Java domain package
PACKAGE_PHASE: dict[str, int] = {
    # Phase 1: Core Infra, Crypto, i18n, Auth, User, Federation, Settings, Audit
    "autowonder": 1,
    "common": 1,
    "configuration": 1,
    "security": 1,
    "autowondercrypto": 1,
    "filter": 1,
    "tenant": 1,
    "context": 1,
    "json": 1,
    "util": 1,
    "storage": 1,
    "redis": 1,
    "model": 1,
    "controller": 1,
    "auth": 1,
    "user": 1,
    "access": 1,
    "branding": 1,
    "setting": 1,
    "feature": 1,
    "audit": 1,
    # Phase 2: Workspace, Repo, Env, Category, Skill, Memory, SDLC, StateMachine, Agent, Squad, Harness
    "workspace": 2,
    "repo": 2,
    "category": 2,
    "environment": 2,
    "skill": 2,
    "memory": 2,
    "sdlc": 2,
    "statemachine": 2,
    "template": 2,
    "agent": 2,
    "squad": 2,
    "harness": 2,
    "frontendproject": 2,
    # Phase 3: Workitem, PRD, Clarification, Artifact, TaskData, TaskPackager
    "workitem": 3,
    "prd": 3,
    "clarification": 3,
    "artifact": 3,
    "taskdata": 3,
    "taskpackage": 3,
    # Phase 4: WebSocket Hub, Executor Management, Dispatch Engine, Guidance, DebugLog
    "websocket": 4,
    "executor": 4,
    "dispatch": 4,
    "guidance": 4,
    "debuglog": 4,
    # (Phase 5 is the Rust Client Runtime `executor-rust`)
    # Phase 6: MCP Server (157 tools) + Conversation + AI Session + AI Usage
    "mcp": 6,
    "conversation": 6,
    "ai": 6,
    "aiusage": 6,
    # Phase 7: Scheduled Tasks, Notifications, IM (DingTalk/Feishu), Email, Integrations, Evolution
    "scheduledtask": 7,
    "notification": 7,
    "im": 7,
    "email": 7,
    "integration": 7,
    "evolution": 7,
    # Phase 8: Dashboards, Insights, Backup, Telemetry/Log
    "dashboard": 8,
    "spacedashboard": 8,
    "insights": 8,
    "backup": 8,
    "log": 8,
}

MAPPING_ANNOT_RE = re.compile(
    r"@(GetMapping|PostMapping|PutMapping|DeleteMapping|PatchMapping|RequestMapping)\b"
)
STRING_LITERAL_RE = re.compile(r'"((?:[^"\\]|\\.)*)"')
REQ_METHOD_RE = re.compile(r"RequestMethod\.(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)")
METHOD_DECL_RE = re.compile(
    r"(?:public|protected|private)?\s*(?:static\s+)?[\w<>\[\],\?\s]+\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*\("
)


def extract_annotation_block(text: str, start_idx: int) -> tuple[str, int]:
    """Extracts `@FooMapping(...)` handling balanced parentheses, or `@FooMapping` with no parens."""
    m = MAPPING_ANNOT_RE.match(text, start_idx)
    if not m:
        return "", start_idx + 1
    pos = m.end()
    while pos < len(text) and text[pos].isspace():
        pos += 1
    if pos >= len(text) or text[pos] != "(":
        return text[start_idx:pos], pos
    depth = 0
    in_str = False
    esc = False
    i = pos
    while i < len(text):
        ch = text[i]
        if in_str:
            if esc:
                esc = False
            elif ch == "\\":
                esc = True
            elif ch == '"':
                in_str = False
        else:
            if ch == '"':
                in_str = True
            elif ch == "(":
                depth += 1
            elif ch == ")":
                depth -= 1
                if depth == 0:
                    return text[start_idx : i + 1], i + 1
        i += 1
    return text[start_idx:], len(text)


def parse_paths_and_methods(annot_name: str, annot_body: str) -> tuple[list[str], list[str]]:
    http_map = {
        "GetMapping": ["GET"],
        "PostMapping": ["POST"],
        "PutMapping": ["PUT"],
        "DeleteMapping": ["DELETE"],
        "PatchMapping": ["PATCH"],
    }
    if annot_name in http_map:
        methods = http_map[annot_name]
    else:
        found_m = REQ_METHOD_RE.findall(annot_body)
        methods = sorted(set(found_m)) if found_m else ["ANY"]

    inner = ""
    p_idx = annot_body.find("(")
    if p_idx != -1 and annot_body.endswith(")"):
        inner = annot_body[p_idx + 1 : -1].strip()

    if not inner:
        return [""], methods

    # Check explicit value = ... or path = ...
    explicit = re.search(
        r"\b(?:value|path)\s*=\s*(\{[^}]*\}|\"(?:[^\"\\]|\\.)*\")", inner, re.S
    )
    if explicit:
        paths = STRING_LITERAL_RE.findall(explicit.group(1))
        return (paths if paths else [""]), methods

    # If positional argument (no `key =` before first string/brace)
    eq_pos = inner.find("=")
    q_pos = inner.find('"')
    b_pos = inner.find("{")
    first_val_pos = min([p for p in (q_pos, b_pos) if p != -1], default=-1)
    if first_val_pos != -1 and (eq_pos == -1 or first_val_pos < eq_pos):
        if b_pos != -1 and (q_pos == -1 or b_pos < q_pos):
            end_b = inner.find("}", b_pos)
            segment = inner[b_pos : end_b + 1] if end_b != -1 else inner
            paths = STRING_LITERAL_RE.findall(segment)
            return (paths if paths else [""]), methods
        else:
            m_str = STRING_LITERAL_RE.search(inner)
            if m_str:
                return [m_str.group(1)], methods

    return [""], methods


def join_url(base: str, sub: str) -> str:
    b = base.strip()
    s = sub.strip()
    if not b and not s:
        return "/"
    if not b:
        return s if s.startswith("/") else "/" + s
    if not s:
        return b if b.startswith("/") else "/" + b
    b_clean = b.rstrip("/")
    s_clean = s.lstrip("/")
    joined = f"{b_clean}/{s_clean}" if s_clean else b_clean
    return joined if joined.startswith("/") else "/" + joined


def strip_comments(java_src: str) -> str:
    java_src = re.sub(r"/\*.*?\*/", "", java_src, flags=re.S)
    java_src = re.sub(r"//[^\n]*", "", java_src)
    return java_src


def parse_controller_endpoints(java_src: str, pkg: str, ctrl_name: str, rel_path: str) -> list[dict[str, Any]]:
    clean = strip_comments(java_src)
    class_m = re.search(r"\bclass\s+" + re.escape(ctrl_name) + r"\b", clean)
    if not class_m:
        class_m = re.search(r"\bclass\s+[A-Za-z0-9_]+\b", clean)
    if not class_m:
        return []

    header = clean[: class_m.start()]
    body = clean[class_m.end() :]

    base_paths = [""]
    for m in MAPPING_ANNOT_RE.finditer(header):
        block, _ = extract_annotation_block(header, m.start())
        paths, _ = parse_paths_and_methods(m.group(1), block)
        if paths:
            base_paths = paths

    endpoints: list[dict[str, Any]] = []
    pos = 0
    while True:
        m = MAPPING_ANNOT_RE.search(body, pos)
        if not m:
            break
        annot_name = m.group(1)
        block, next_pos = extract_annotation_block(body, m.start())
        sub_paths, methods = parse_paths_and_methods(annot_name, block)

        # Find Java handler method name shortly after annotation block
        tail = body[next_pos : next_pos + 600]
        # Skip subsequent annotations on the same method
        tail_lines = [
            ln for ln in tail.splitlines() if not ln.strip().startswith("@")
        ]
        tail_clean = " ".join(tail_lines)
        mm = METHOD_DECL_RE.search(tail_clean)
        java_method = mm.group(1) if mm else "unknownHandler"

        for bp in base_paths:
            for sp in sub_paths:
                full_path = join_url(bp, sp)
                for hm in methods:
                    endpoints.append(
                        {
                            "id": f"{pkg}.{ctrl_name}.{java_method}:{hm}:{full_path}",
                            "phase": PACKAGE_PHASE[pkg],
                            "package": pkg,
                            "controller": ctrl_name,
                            "handler": java_method,
                            "method": hm,
                            "path": full_path,
                            "source": rel_path,
                            "status": "pending",
                        }
                    )
        pos = next_pos

    return endpoints


def assign_table_phase(table_name: str) -> int:
    t = table_name.lower()
    if any(k in t for k in ("scheduled_task",)):
        return 7
    if any(k in t for k in ("feishu", "dingtalk", "im_", "email", "external_", "integration", "evolution")):
        return 7
    if any(k in t for k in ("mcp_", "conversation", "elicitation", "ai_session", "ai_message", "ai_usage", "token_usage")):
        return 6
    if any(k in t for k in ("dispatch", "executor", "guidance", "debug_log", "checkpoint", "presence")):
        return 4
    if any(k in t for k in ("workitem", "prd", "clarification", "artifact", "task_data", "task_package", "comment", "watcher")):
        return 3
    if any(k in t for k in ("dashboard", "insight", "backup", "metric")):
        return 8
    if any(k in t for k in ("notification",)):
        return 7
    if any(
        k in t
        for k in (
            "workspace",
            "org",
            "member",
            "repo",
            "category",
            "env",
            "skill",
            "memory",
            "sdlc",
            "status_template",
            "state_machine",
            "template",
            "agent",
            "squad",
            "harness",
            "frontend_project",
        )
    ):
        return 2
    return 1


def main() -> None:
    controllers: list[dict[str, Any]] = []
    endpoints: list[dict[str, Any]] = []
    scheduled_jobs: list[dict[str, Any]] = []
    unmapped_packages: set[str] = set()

    for dirpath, _, filenames in os.walk(JAVA_ROOT):
        for fn in sorted(filenames):
            if not fn.endswith(".java"):
                continue
            full = os.path.join(dirpath, fn)
            rel = os.path.relpath(full, JAVA_ROOT).replace("\\", "/")
            parts = rel.split("/")
            pkg = parts[1] if parts[0] == "autowonder" and len(parts) > 2 else parts[0]
            if pkg not in PACKAGE_PHASE:
                unmapped_packages.add(pkg)

            with open(full, "r", encoding="utf-8", errors="ignore") as f:
                src = f.read()

            phase = PACKAGE_PHASE.get(pkg, 1)

            if (
                "@Scheduled" in src
                or "ScheduledExecutorService" in src
                or "scheduleWithFixedDelay" in src
                or "scheduleAtFixedRate" in src
                or "addFixedDelayTask" in src
            ):
                scheduled_jobs.append(
                    {
                        "id": f"job:{pkg}.{fn[:-5]}",
                        "phase": phase,
                        "package": pkg,
                        "class": fn[:-5],
                        "source": rel,
                        "status": "pending",
                    }
                )

            if "@RestController" in src or "@Controller" in src:
                ctrl_name = fn[:-5]
                eps = parse_controller_endpoints(src, pkg, ctrl_name, rel)
                controllers.append(
                    {
                        "package": pkg,
                        "phase": phase,
                        "controller": ctrl_name,
                        "source": rel,
                        "endpoint_count": len(eps),
                    }
                )
                endpoints.extend(eps)

    if unmapped_packages:
        raise RuntimeError(f"Unmapped Java packages detected: {sorted(unmapped_packages)}")

    # Parse all SQL tables
    schema_path = os.path.join(ORACLE_ROOT, "docs", "autowonder-schema.sql")
    with open(schema_path, "r", encoding="utf-8") as f:
        schema_sql = f.read()
    raw_tables = sorted(
        set(
            re.findall(
                r"CREATE TABLE\s+(?:IF NOT EXISTS\s+)?`?([a-zA-Z0-9_]+)`?",
                schema_sql,
                re.I,
            )
        )
    )
    tables = [
        {
            "table": t,
            "phase": assign_table_phase(t),
            "status": "pending",
        }
        for t in raw_tables
    ]

    # Parse all MCP tools
    mcp_dir = os.path.join(JAVA_ROOT, "autowonder", "mcp")
    raw_mcp: set[str] = set()
    for fn in sorted(os.listdir(mcp_dir)):
        if fn.endswith(".java"):
            with open(os.path.join(mcp_dir, fn), "r", encoding="utf-8") as f:
                raw_mcp.update(re.findall(r'"(autowonder\.[a-z0-9_]+)"', f.read()))
    mcp_tools = [
        {"name": name, "phase": 6, "status": "pending"} for name in sorted(raw_mcp)
    ]

    ws_endpoints = [
        {
            "path": "/ws",
            "phase": 4,
            "oracle": "autowonder/websocket/BrowserRealtimeEndpoint.java",
            "description": "Browser realtime subscription channel",
            "status": "pending",
        },
        {
            "path": "/ws/executor",
            "phase": 4,
            "oracle": "autowonder/websocket/ExecutorWsEndpoint.java",
            "description": "Bidirectional scheduler <-> executor runtime protocol channel",
            "status": "pending",
        },
    ]

    rust_crates = [
        {"crate": "squadforge-protocol", "phase": 5, "status": "done"},
        {"crate": "squadforge-capsule", "phase": 5, "status": "done"},
        {"crate": "squadforge-sandbox", "phase": 5, "status": "done"},
        {"crate": "squadforge-providers", "phase": 5, "status": "done"},
        {"crate": "squadforge-daemon", "phase": 5, "status": "done"},
        {"crate": "squadforge-cli", "phase": 5, "status": "done"},
    ]

    phase_breakdown: dict[str, dict[str, int]] = {}
    for p in range(1, 9):
        phase_breakdown[f"phase_{p}"] = {
            "controllers": sum(1 for c in controllers if c["phase"] == p),
            "http_routes": sum(1 for e in endpoints if e["phase"] == p),
            "tables": sum(1 for t in tables if t["phase"] == p),
            "mcp_tools": sum(1 for m in mcp_tools if m["phase"] == p),
            "ws_endpoints": sum(1 for w in ws_endpoints if w["phase"] == p),
            "scheduled_jobs": sum(1 for j in scheduled_jobs if j["phase"] == p),
            "rust_crates": sum(1 for r in rust_crates if r["phase"] == p),
        }

    ledger = {
        "schema_version": "1.0.0",
        "generated_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "oracle_root": "../alibabacloud-autowonder",
        "summary": {
            "total_controllers": len(controllers),
            "total_expanded_http_routes": len(endpoints),
            "total_tables": len(tables),
            "total_mcp_tools": len(mcp_tools),
            "total_ws_endpoints": len(ws_endpoints),
            "total_scheduled_jobs": len(scheduled_jobs),
            "total_rust_crates": len(rust_crates),
        },
        "phase_breakdown": phase_breakdown,
        "ws_endpoints": ws_endpoints,
        "rust_crates": rust_crates,
        "tables": tables,
        "mcp_tools": mcp_tools,
        "scheduled_jobs": scheduled_jobs,
        "controllers": controllers,
        "http_routes": endpoints,
    }

    os.makedirs(SPEC_DIR, exist_ok=True)
    ledger_path = os.path.join(SPEC_DIR, "parity-ledger.json")
    with open(ledger_path, "w", encoding="utf-8") as f:
        json.dump(ledger, f, ensure_ascii=False, indent=2)

    phases_dir = os.path.join(SPEC_DIR, "phases")
    os.makedirs(phases_dir, exist_ok=True)
    for p in range(1, 9):
        phase_payload = {
            "phase": p,
            "http_routes": [e for e in endpoints if e["phase"] == p],
            "ws_endpoints": [w for w in ws_endpoints if w["phase"] == p],
            "mcp_tools": [m for m in mcp_tools if m["phase"] == p],
            "scheduled_jobs": [j for j in scheduled_jobs if j["phase"] == p],
            "rust_crates": [r for r in rust_crates if r["phase"] == p],
            "tables": [t for t in tables if t["phase"] == p],
        }
        with open(os.path.join(phases_dir, f"phase_{p}.json"), "w", encoding="utf-8") as pf:
            json.dump(phase_payload, pf, ensure_ascii=False, indent=2)

    print(f"Wrote {ledger_path} and {phases_dir}/phase_1..8.json")
    print(json.dumps(ledger["summary"], indent=2))
    print("--- Phase Breakdown ---")
    for pk, pv in phase_breakdown.items():
        print(f"  {pk}: {pv}")


if __name__ == "__main__":
    main()
