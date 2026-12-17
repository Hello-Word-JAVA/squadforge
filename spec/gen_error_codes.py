#!/usr/bin/env python3
"""Generates `server-go/internal/platform/result/errors_gen.go` from upstream `ErrorCode.java` when an upstream checkout is present."""
from __future__ import annotations

import os
import re
import sys

ROOT_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ORACLE_ROOT = os.environ.get(
    "SQUADFORGE_ORACLE_ROOT",
    os.path.join(os.path.dirname(ROOT_DIR), "alibabacloud-autowonder"),
)
SRC = os.environ.get(
    "SQUADFORGE_ERROR_CODE_JAVA",
    os.path.join(ORACLE_ROOT, "src", "main", "java", "com", "aliyun", "autowonder", "common", "error", "ErrorCode.java"),
)
DST = os.path.join(ROOT_DIR, "server-go", "internal", "platform", "result", "errors_gen.go")

ENUM_RE = re.compile(r'\b([A-Z][A-Z0-9_]*)\s*\(\s*"([^"]+)"\s*,\s*"((?:[^"\\]|\\.)*)"\s*\)', re.S)


def to_pascal(s: str) -> str:
    return "".join(part.capitalize() for part in s.split("_"))


def main() -> None:
    if not os.path.exists(SRC):
        print(
            f"[SKIP] Upstream ErrorCode.java not found at {SRC}; keeping committed {DST} unchanged.",
            file=sys.stderr,
        )
        return
    with open(SRC, "r", encoding="utf-8") as f:
        txt = f.read()
    txt = re.sub(r"/\*.*?\*/", "", txt, flags=re.S)
    txt = re.sub(r"//[^\n]*", "", txt)

    items = ENUM_RE.findall(txt)
    if len(items) < 150:
        raise RuntimeError(f"Expected 150+ ErrorCodes, got {len(items)}")

    lines = [
        "// Code generated from upstream ErrorCode.java; DO NOT EDIT MANUALLY.",
        "package result",
        "",
        "var (",
    ]
    for name, code, msg in items:
        key = "error." + name.lower()
        go_name = "Err" + to_pascal(name)
        lines.append(
            f'\t{go_name} = ErrorDef{{Code: "{code}", MessageKey: "{key}", DefaultZh: "{msg}"}}'
        )
    lines.append(")")
    lines.append("")
    os.makedirs(os.path.dirname(DST), exist_ok=True)
    with open(DST, "w", encoding="utf-8") as f:
        f.write("\n".join(lines))
    print(f"Generated {len(items)} ErrorDefs -> {DST}")


if __name__ == "__main__":
    main()
