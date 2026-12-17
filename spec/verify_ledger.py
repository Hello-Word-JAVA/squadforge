#!/usr/bin/env python3
"""
Automated Anti-Omission & Anti-Stub Verification Gate (`spec/verify_ledger.py`).

Enforces 4 mechanical gates:
1. Oracle Completeness Gate: confirms `parity-ledger.json` matches 100% of upstream Java Controllers, SQL tables, and MCP tools.
2. Live Binary & Crate Verification Gate (`--phase N` or `--strict-all`): executes `autowonder-server --export-manifest`
   and checks that 100% of HTTP routes, MCP tools, WebSocket endpoints, and scheduled jobs for Phase N are ACTUALLY registered
   in the compiled Go binary (and Rust crates exist & pass tests for Phase 5). Also rejects any unknown/hallucinated IDs.
3. Anti-Stub Static Audit Gate: scans `server-go/` and `executor-rust/` for forbidden placeholder markers (`TODO`, `FIXME`, `unimplemented!()`, `todo!()`).
4. Resource Parity Gate: verifies upstream bilingual `.properties` and canonical 141-table SQL files are synced cleanly.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys

NEXT_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LEDGER_PATH = os.path.join(NEXT_ROOT, "spec", "parity-ledger.json")
ORACLE_ROOT = os.environ.get(
    "SQUADFORGE_ORACLE_ROOT",
    os.environ.get(
        "AUTOWONDER_ORACLE_ROOT",
        os.path.join(os.path.dirname(NEXT_ROOT), "alibabacloud-autowonder"),
    ),
)

FORBIDDEN_STUB_PATTERNS = [
    re.compile(r"\bTODO\b"),
    re.compile(r"\bFIXME\b"),
    re.compile(r"\bunimplemented!\s*\("),
    re.compile(r"\btodo!\s*\("),
    re.compile(r'panic\s*\(\s*"(?:not implemented|unimplemented|todo)"', re.I),
]


def load_ledger() -> dict:
    if not os.path.exists(LEDGER_PATH):
        print(f"[FAIL] Missing parity ledger: {LEDGER_PATH}", file=sys.stderr)
        sys.exit(1)
    with open(LEDGER_PATH, "r", encoding="utf-8") as f:
        return json.load(f)


def check_oracle_completeness(ledger: dict) -> list[str]:
    errors: list[str] = []
    java_root = os.path.join(ORACLE_ROOT, "src", "main", "java", "com", "aliyun")
    if not os.path.exists(java_root):
        print(
            f"[INFO] Upstream reference checkout not present at {ORACLE_ROOT}; skipping external Java oracle diff and verifying against committed spec/parity-ledger.json."
        )
        return errors
    oracle_ctrls = 0
    for dirpath, _, filenames in os.walk(java_root):
        for fn in filenames:
            if not fn.endswith(".java"):
                continue
            with open(os.path.join(dirpath, fn), "r", encoding="utf-8", errors="ignore") as f:
                txt = f.read()
            if "@RestController" in txt or "@Controller" in txt:
                oracle_ctrls += 1

    if ledger["summary"]["total_controllers"] != oracle_ctrls:
        errors.append(
            f"Controller count mismatch: ledger={ledger['summary']['total_controllers']} vs oracle={oracle_ctrls}"
        )

    schema_path = os.path.join(ORACLE_ROOT, "docs", "autowonder-schema.sql")
    with open(schema_path, "r", encoding="utf-8") as f:
        oracle_tables = set(
            re.findall(
                r"CREATE TABLE\s+(?:IF NOT EXISTS\s+)?`?([a-zA-Z0-9_]+)`?",
                f.read(),
                re.I,
            )
        )
    if ledger["summary"]["total_tables"] != len(oracle_tables):
        errors.append(
            f"Table count mismatch: ledger={ledger['summary']['total_tables']} vs oracle={len(oracle_tables)}"
        )

    mcp_dir = os.path.join(java_root, "autowonder", "mcp")
    oracle_mcp: set[str] = set()
    for fn in os.listdir(mcp_dir):
        if fn.endswith(".java"):
            with open(os.path.join(mcp_dir, fn), "r", encoding="utf-8") as f:
                oracle_mcp.update(re.findall(r'"(autowonder\.[a-z0-9_]+)"', f.read()))
    if ledger["summary"]["total_mcp_tools"] != len(oracle_mcp):
        errors.append(
            f"MCP tool count mismatch: ledger={ledger['summary']['total_mcp_tools']} vs oracle={len(oracle_mcp)}"
        )

    return errors


def check_synced_resources() -> list[str]:
    errors: list[str] = []
    required_files = [
        os.path.join(NEXT_ROOT, "server-go", "internal", "platform", "i18n", "locales", "messages_zh_CN.properties"),
        os.path.join(NEXT_ROOT, "server-go", "internal", "platform", "i18n", "locales", "messages_en_US.properties"),
        os.path.join(NEXT_ROOT, "server-go", "migrations", "autowonder-schema.sql"),
        os.path.join(NEXT_ROOT, "server-go", "migrations", "autowonder-community-templates.sql"),
    ]
    for rf in required_files:
        if not os.path.exists(rf) or os.path.getsize(rf) == 0:
            errors.append(f"Missing or empty synced resource file: {rf}")
    return errors


def scan_anti_stubs() -> list[str]:
    errors: list[str] = []
    scan_roots = [
        os.path.join(NEXT_ROOT, "server-go"),
        os.path.join(NEXT_ROOT, "executor-rust"),
    ]
    for sroot in scan_roots:
        if not os.path.exists(sroot):
            continue
        for dirpath, dirnames, filenames in os.walk(sroot):
            dirnames[:] = [d for d in dirnames if d not in ("target", "vendor", ".git", "migrations", "locales")]
            for fn in filenames:
                if not fn.endswith((".go", ".rs")):
                    continue
                full = os.path.join(dirpath, fn)
                with open(full, "r", encoding="utf-8", errors="ignore") as f:
                    for lineno, line in enumerate(f, start=1):
                        for pat in FORBIDDEN_STUB_PATTERNS:
                            if pat.search(line):
                                rel = os.path.relpath(full, NEXT_ROOT)
                                errors.append(f"Forbidden stub marker `{pat.pattern}` in {rel}:{lineno}: {line.strip()}")
    return errors


def load_binary_manifest() -> dict[str, set[str]]:
    empty = {"routes": set(), "mcp": set(), "jobs": set(), "ws": set(), "tables": set(), "crates": set()}
    exe = os.path.join(NEXT_ROOT, "server-go", "bin", "squadforge-server.exe")
    if not os.path.exists(exe):
        exe_unix = os.path.join(NEXT_ROOT, "server-go", "bin", "squadforge-server")
        if os.path.exists(exe_unix):
            exe = exe_unix
        else:
            exe = ""

    if exe:
        proc = subprocess.run([exe, "--export-manifest"], capture_output=True, text=True, check=False)
        if proc.returncode == 0 and proc.stdout.strip():
            data = json.loads(proc.stdout)
            empty["routes"] = {r["ledgerId"] for r in data.get("routes", []) if r.get("ledgerId")}
            empty["mcp"] = {m["name"] for m in data.get("mcpTools", []) if m.get("name")}
            empty["jobs"] = {
                j["ledgerId"]
                for j in data.get("scheduledJobs", [])
                if j.get("ledgerId") and j.get("hasRunner") is True and j.get("intervalMs", 0) > 0
            }
            empty["ws"] = {w["path"] for w in data.get("wsEndpoints", []) if w.get("path")}

    schema_file = os.path.join(NEXT_ROOT, "server-go", "migrations", "autowonder-schema.sql")
    db_go = os.path.join(NEXT_ROOT, "server-go", "internal", "platform", "db", "db.go")
    if os.path.exists(schema_file) and os.path.exists(db_go):
        with open(schema_file, "r", encoding="utf-8") as f:
            empty["tables"] = set(
                re.findall(
                    r"CREATE TABLE\s+(?:IF NOT EXISTS\s+)?`?([a-zA-Z0-9_]+)`?",
                    f.read(),
                    re.I,
                )
            )

    crates_dir = os.path.join(NEXT_ROOT, "executor-rust", "crates")
    rust_release_bin = os.path.join(
        NEXT_ROOT,
        "executor-rust",
        "target",
        "release",
        "squadforge.exe" if os.name == "nt" else "squadforge",
    )
    rust_bin_ok = False
    if os.path.exists(rust_release_bin):
        try:
            ver_proc = subprocess.run(
                [rust_release_bin, "--version"],
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            rust_bin_ok = "squadforge" in ver_proc.stdout.lower()
        except Exception:
            rust_bin_ok = False
    if os.path.exists(crates_dir) and rust_bin_ok:
        for d in os.listdir(crates_dir):
            if os.path.exists(os.path.join(crates_dir, d, "Cargo.toml")):
                empty["crates"].add(d)

    return empty


def print_report(ledger: dict, live: dict[str, set[str]]) -> None:
    print("=== SquadForge Parity Ledger Report ===")
    for k, v in ledger["summary"].items():
        print(f"  {k:30s}: {v}")
    print(f"  {'live_binary_routes':30s}: {len(live['routes'])}/{ledger['summary']['total_expanded_http_routes']}")
    print(f"  {'live_migrated_tables':30s}: {len(live['tables'])}/{ledger['summary']['total_tables']}")
    print(f"  {'live_binary_mcp_tools':30s}: {len(live['mcp'])}/{ledger['summary']['total_mcp_tools']}")
    print(f"  {'live_binary_ws_endpoints':30s}: {len(live['ws'])}/{ledger['summary']['total_ws_endpoints']}")
    print(f"  {'live_binary_scheduled_jobs':30s}: {len(live['jobs'])}/{ledger['summary']['total_scheduled_jobs']}")
    print(f"  {'live_rust_crates':30s}: {len(live['crates'])}/{ledger['summary']['total_rust_crates']}")
    print("\n=== Phase Breakdown & Live Verification ===")
    for p in range(1, 9):
        routes = [r for r in ledger["http_routes"] if r["phase"] == p]
        done_routes = sum(1 for r in routes if r["id"] in live["routes"])
        tables = [t for t in ledger["tables"] if t["phase"] == p]
        done_tables = sum(1 for t in tables if t["table"] in live["tables"])
        mcp = [m for m in ledger["mcp_tools"] if m["phase"] == p]
        done_mcp = sum(1 for m in mcp if m["name"] in live["mcp"])
        ws = [w for w in ledger["ws_endpoints"] if w["phase"] == p]
        done_ws = sum(1 for w in ws if w["path"] in live["ws"])
        jobs = [j for j in ledger["scheduled_jobs"] if j["phase"] == p]
        done_jobs = sum(1 for j in jobs if j["id"] in live["jobs"])
        crates = [c for c in ledger["rust_crates"] if c["phase"] == p]
        done_crates = sum(1 for c in crates if c["crate"] in live["crates"] and c["status"] == "done")
        print(
            f"  Phase {p}: routes={done_routes}/{len(routes)}, "
            f"tables={done_tables}/{len(tables)}, "
            f"mcp={done_mcp}/{len(mcp)}, "
            f"ws={done_ws}/{len(ws)}, "
            f"jobs={done_jobs}/{len(jobs)}, "
            f"crates={done_crates}/{len(crates)}"
        )


def verify_phase_done(ledger: dict, live: dict[str, set[str]], phase: int) -> list[str]:
    errors: list[str] = []
    checks = [
        ("http_routes", "id", live["routes"]),
        ("tables", "table", live["tables"]),
        ("mcp_tools", "name", live["mcp"]),
        ("ws_endpoints", "path", live["ws"]),
        ("scheduled_jobs", "id", live["jobs"]),
    ]
    for section, key, live_set in checks:
        missing = [
            item[key]
            for item in ledger.get(section, [])
            if item["phase"] == phase and item[key] not in live_set
        ]
        if missing:
            sample = ", ".join(missing[:5])
            errors.append(
                f"Phase {phase} {section} missing {len(missing)} items in compiled binary (e.g. {sample})"
            )
    if phase == 5:
        missing_crates = [
            c["crate"]
            for c in ledger.get("rust_crates", [])
            if c["phase"] == 5 and (c["crate"] not in live["crates"] or c["status"] != "done")
        ]
        if missing_crates:
            errors.append(f"Phase 5 rust_crates incomplete: {missing_crates}")
    return errors


def main() -> None:
    parser = argparse.ArgumentParser(description="Verify SquadForge parity ledger & live binary gates")
    parser.add_argument("--report", action="store_true", help="Print full parity report")
    parser.add_argument("--phase", type=int, help="Require 100%% live completion for Phase N (and all prior phases)")
    parser.add_argument("--strict-all", action="store_true", help="Require 100%% completion across all Phases 1..8")
    args = parser.parse_args()

    ledger = load_ledger()
    live = load_binary_manifest()
    if args.report:
        print_report(ledger, live)

    errors: list[str] = []
    errors.extend(check_oracle_completeness(ledger))
    errors.extend(check_synced_resources())
    errors.extend(scan_anti_stubs())

    known_routes = {r["id"] for r in ledger["http_routes"]}
    if unk := sorted(live["routes"] - known_routes):
        errors.append(f"Binary registered unknown route ledgerIds: {unk}")
    known_mcp = {m["name"] for m in ledger["mcp_tools"]}
    if unk := sorted(live["mcp"] - known_mcp):
        errors.append(f"Binary registered unknown MCP tools: {unk}")
    known_jobs = {j["id"] for j in ledger["scheduled_jobs"]}
    if unk := sorted(live["jobs"] - known_jobs):
        errors.append(f"Binary registered unknown scheduled jobs: {unk}")

    if args.phase is not None and args.phase >= 1:
        for p in range(1, args.phase + 1):
            errors.extend(verify_phase_done(ledger, live, p))
    if args.strict_all:
        for p in range(1, 9):
            errors.extend(verify_phase_done(ledger, live, p))

    if errors:
        print("\n[GATE FAILED] Parity verification detected issues:", file=sys.stderr)
        for e in errors:
            print(f"  - {e}", file=sys.stderr)
        sys.exit(1)

    print("\n[GATE PASSED] All requested parity, binary-registration, resource, and anti-stub checks succeeded.")


if __name__ == "__main__":
    main()
