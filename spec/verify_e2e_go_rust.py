#!/usr/bin/env python3
"""
End-to-End Dual-Binary Live Acceptance Test:
Spawns `squadforge-server` (Go Control Plane + Embedded React SPA + SQLite 141-table DB + Local SigV4 S3)
AND `squadforge` (Rust Client Runtime & Executor Daemon) and verifies the complete autonomous SDLC loop!
"""
from __future__ import annotations

import io
import json
import os
import shlex
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

NEXT_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GO_SERVER_EXE = os.path.join(
    NEXT_ROOT, "server-go", "bin", "squadforge-server.exe" if os.name == "nt" else "squadforge-server"
)
RUST_CLI_EXE = os.path.join(
    NEXT_ROOT, "executor-rust", "target", "release", "squadforge.exe" if os.name == "nt" else "squadforge"
)

# Bypass any Windows system HTTP proxy when talking to 127.0.0.1 loopback
DIRECT_OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def pick_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def http_req(
    method: str,
    url: str,
    token: str = "",
    json_body: object = None,
    raw_body: bytes | None = None,
    headers: dict[str, str] | None = None,
) -> tuple[int, bytes, dict[str, str]]:
    hdrs = dict(headers or {})
    if token:
        hdrs["Authorization"] = f"Bearer {token}"
    data = raw_body
    if json_body is not None:
        data = json.dumps(json_body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with DIRECT_OPENER.open(req, timeout=10) as resp:
            return resp.status, resp.read(), dict(resp.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), dict(e.headers)


def http_json(method: str, url: str, token: str = "", json_body: object = None) -> tuple[int, dict]:
    st, raw, _ = http_req(method, url, token=token, json_body=json_body)
    try:
        return st, json.loads(raw.decode("utf-8"))
    except Exception as exc:
        raise RuntimeError(f"{method} {url} -> HTTP {st}, non-JSON body: {raw[:400]!r}") from exc


def build_multipart_file(field: str, filename: str, content_type: str, data: bytes) -> tuple[str, bytes]:
    boundary = "----AutoWonderE2EBoundary987654321"
    buf = io.BytesIO()
    buf.write(f"--{boundary}\r\n".encode())
    buf.write(f'Content-Disposition: form-data; name="{field}"; filename="{filename}"\r\n'.encode())
    buf.write(f"Content-Type: {content_type}\r\n\r\n".encode())
    buf.write(data)
    buf.write(f"\r\n--{boundary}--\r\n".encode())
    return f"multipart/form-data; boundary={boundary}", buf.getvalue()


def assert_true(cond: bool, msg: str) -> None:
    if not cond:
        raise AssertionError(msg)


def main() -> None:
    assert_true(os.path.exists(GO_SERVER_EXE), f"Missing Go server binary: {GO_SERVER_EXE}")
    assert_true(os.path.exists(RUST_CLI_EXE), f"Missing Rust executor binary: {RUST_CLI_EXE}")

    tmp_root = os.path.join(NEXT_ROOT, "data", f"e2e_{int(time.time() * 1000)}")
    os.makedirs(tmp_root, exist_ok=True)
    srv_log_path = os.path.join(tmp_root, "server.log")
    rust_log_path = os.path.join(tmp_root, "rust.log")
    srv_log = open(srv_log_path, "w", encoding="utf-8")
    rust_log = open(rust_log_path, "w", encoding="utf-8")
    server_proc = None
    rust_proc = None
    try:
        port = pick_free_port()
        base_url = f"http://127.0.0.1:{port}"
        ws_url = f"ws://127.0.0.1:{port}/ws/executor"
        data_dir = os.path.join(tmp_root, "server_data")
        exec_ws_dir = os.path.join(tmp_root, "rust_workspaces")

        env = os.environ.copy()
        env["SQUADFORGE_PUBLIC_BASE_URL"] = base_url
        env["NO_PROXY"] = "127.0.0.1,localhost"
        env["no_proxy"] = "127.0.0.1,localhost"
        for k in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"):
            env.pop(k, None)

        print(f"[1/10] Starting Go Control Plane ({GO_SERVER_EXE}) on {base_url} ...", flush=True)
        t_boot_start = time.perf_counter()
        server_proc = subprocess.Popen(
            [GO_SERVER_EXE, "--addr", f"127.0.0.1:{port}", "--data-dir", data_dir, "--standalone=true"],
            env=env,
            stdout=srv_log,
            stderr=subprocess.STDOUT,
            text=True,
        )

        ready = False
        for _ in range(80):
            if server_proc.poll() is not None:
                break
            try:
                st, body, _ = http_req("GET", f"{base_url}/checkpreload.htm")
                if st == 200 and body.decode().strip() == "success":
                    ready = True
                    break
            except Exception:
                pass
            time.sleep(0.05)
        cold_start_ms = (time.perf_counter() - t_boot_start) * 1000.0
        if not ready:
            srv_log.flush()
            log_tail = open(srv_log_path, encoding="utf-8", errors="ignore").read()[-2000:]
            raise AssertionError(f"Go server failed readiness probe /checkpreload.htm; server.log:\n{log_tail}")

        st_hz, hz_doc = http_json("GET", f"{base_url}/healthz")
        assert_true(st_hz == 200 and hz_doc.get("status") == "ok", f"/healthz check failed: {st_hz} {hz_doc!r}")
        st_spa, spa_html, _ = http_req("GET", f"{base_url}/register")
        assert_true(st_spa == 200 and b'id="root"' in spa_html, f"Embedded SPA failed on /register: {st_spa}")
        st_cap, cap_doc = http_json("GET", f"{base_url}/api/integrations/capabilities")
        assert_true(st_cap == 200 and cap_doc.get("success") is True, f"Capabilities check failed: {cap_doc}")
        print("      Readiness probes (/checkpreload.htm + /healthz), embedded React 18 SPA (/register), and capabilities check PASSED.", flush=True)

        print("[2/9] Registering first user (auto-promoted to Platform Admin) and logging in ...", flush=True)
        st, reg_doc = http_json(
            "POST",
            f"{base_url}/api/auth/register",
            json_body={"username": "admin", "password": "Password123!", "email": "admin@autowonder.local", "nickname": "Admin"},
        )
        assert_true(st == 200 and reg_doc["success"] is True, f"Register failed: {reg_doc}")
        st, login_doc = http_json(
            "POST",
            f"{base_url}/api/auth/login",
            json_body={"username": "admin", "password": "Password123!"},
        )
        assert_true(st == 200 and login_doc["data"]["user"]["isAdmin"] is True, f"Expected first user isAdmin=True: {login_doc}")
        token = login_doc["data"]["accessToken"]

        print("[3/9] Creating workspace & switching into workspace context ...", flush=True)
        st, ws_doc = http_json(
            "POST",
            f"{base_url}/api/workspaces",
            token=token,
            json_body={"name": "SquadForge-E2E", "description": "Go + Rust E2E Verification"},
        )
        assert_true(st == 200 and ws_doc["success"] is True, f"Create workspace failed: {ws_doc}")
        ws_id = ws_doc["data"]["id"]
        st, sw_doc = http_json("POST", f"{base_url}/api/workspaces/{ws_id}/switch", token=token)
        assert_true(st == 200 and sw_doc["success"] is True, f"Switch workspace failed: {sw_doc}")
        ws_token = sw_doc["data"]["accessToken"]

        print("[4/9] Applying Community Squad Template ('独立开发者') to provision Squad, Enabled SDLC & Online Digital Worker ...", flush=True)
        st, tpls_doc = http_json("GET", f"{base_url}/api/squad-templates", token=ws_token)
        assert_true(st == 200 and len(tpls_doc["data"]) >= 4, f"Expected >=4 community templates: {tpls_doc}")
        solo_tpl = next((t for t in tpls_doc["data"] if "独立开发" in t["name"]), tpls_doc["data"][0])
        st, apply_doc = http_json("POST", f"{base_url}/api/squad-templates/{solo_tpl['id']}/apply", token=ws_token)
        assert_true(st == 200 and apply_doc["success"] is True, f"Apply squad template failed: {apply_doc}")
        squad_id = apply_doc["data"]["squadId"]
        agent_id = apply_doc["data"]["agents"][0]["agentId"]
        print(f"      Provisioned squadId={squad_id}, online agentId={agent_id}.", flush=True)

        print("[5/10] Generating UI Launch Command (`POST /api/executors/{id}/launch-command`) & connecting Rust Executor ...", flush=True)
        st, exec_doc = http_json(
            "POST",
            f"{base_url}/api/agents/{agent_id}/executors",
            token=ws_token,
            json_body={"name": "rust-win-executor-01", "clientKind": "QODER_CLI", "maxConcurrentDispatches": 5},
        )
        assert_true(st == 200 and exec_doc["success"] is True, f"Create executor failed: {exec_doc}")
        executor_id = exec_doc["data"]["id"]
        executor_token = exec_doc["data"]["token"]
        assert_true(bool(executor_token), f"Expected issued executor token: {exec_doc}")

        st_lc, lc_doc = http_json(
            "POST",
            f"{base_url}/api/executors/{executor_id}/launch-command",
            token=ws_token,
            json_body={"os": "posix", "debug": True},
        )
        assert_true(st_lc == 200 and lc_doc.get("success") is True, f"Build launch-command failed: {lc_doc}")
        lc_data = lc_doc["data"]
        assert_true(lc_data.get("runtimeLauncher") == "rust", f"Expected default runtimeLauncher=rust, got {lc_data}")
        assert_true(lc_data["command"].startswith("squadforge connect "), f"Expected native Rust launch command, got {lc_data['command']}")
        assert_true(lc_data["npmCommand"].startswith("npx -y @alicloud/autowonder@"), f"Expected distinct npmCommand, got {lc_data['npmCommand']}")

        # Parse the server-generated command flags directly so E2E exercises the exact UI-generated CLI contract
        generated_argv = shlex.split(lc_data["command"])
        generated_argv[0] = RUST_CLI_EXE
        # Switch --provider to deterministic headless `mock` while keeping every other server-generated flag intact
        prov_idx = generated_argv.index("--provider")
        generated_argv[prov_idx + 1] = "mock"
        generated_argv.extend(["--workspace-root", exec_ws_dir])

        rust_proc = subprocess.Popen(
            generated_argv,
            env=env,
            stdout=rust_log,
            stderr=subprocess.STDOUT,
            text=True,
        )

        online_exec = None
        for _ in range(50):
            st, ex_list = http_json("GET", f"{base_url}/api/agents/{agent_id}/executors", token=ws_token)
            if st == 200 and ex_list.get("success"):
                for item in ex_list["data"]:
                    if item["id"] == executor_id and item.get("status") == "ONLINE" and item.get("version"):
                        online_exec = item
                        break
                if online_exec:
                    break
            time.sleep(0.15)
        if not online_exec:
            srv_log.flush()
            rust_log.flush()
            print("RUST LOG:\n" + open(rust_log_path, encoding="utf-8", errors="ignore").read()[-2000:])
            raise AssertionError("Rust executor launched from server-generated command did not report ONLINE + version")
        assert_true(online_exec.get("clientKind") == "QODER_CLI", f"Expected clientKind=QODER_CLI, got {online_exec}")
        assert_true(online_exec.get("version") == "0.1.0", f"Expected Rust runtime version 0.1.0, got {online_exec}")
        assert_true(online_exec.get("restartSupported") is True, f"Expected restartSupported=True, got {online_exec}")
        print(
            f"      Rust Executor (id={executor_id}, clientKind={online_exec['clientKind']}, version={online_exec['version']}) connected via server-generated launch command!",
            flush=True,
        )

        print("[6/9] Creating Workitem & verifying SigV4 attachment upload/download + unsigned HTTP 403 gate ...", flush=True)
        st, wi_doc = http_json(
            "POST",
            f"{base_url}/api/workitems",
            token=ws_token,
            json_body={"workType": "REQ", "title": "Implement Go+Rust Autonomous Delivery", "contentMd": "Verify full capsule execution."},
        )
        assert_true(st == 200 and wi_doc["success"] is True, f"Create workitem failed: {wi_doc}")
        workitem_id = wi_doc["data"]["id"]

        md_bytes = b"# Requirement Spec\nMust verify Go control plane + Rust executor roundtrip.\n"
        ctype, mp_body = build_multipart_file("files", "spec.md", "text/markdown", md_bytes)
        st_up, up_raw, _ = http_req(
            "POST",
            f"{base_url}/api/workitems/{workitem_id}/requirement-documents",
            token=ws_token,
            raw_body=mp_body,
            headers={"Content-Type": ctype},
        )
        up_doc = json.loads(up_raw.decode("utf-8"))
        assert_true(st_up == 200 and up_doc["success"] is True and len(up_doc["data"]) == 1, f"Upload attachment failed: {up_doc}")
        att_id = up_doc["data"][0]["id"]

        st_dl_url, dl_url_doc = http_json("GET", f"{base_url}/api/artifacts/{att_id}/download", token=ws_token)
        signed_url = dl_url_doc["data"]
        assert_true("X-Amz-Signature=" in signed_url, f"Expected SigV4 signed URL, got {signed_url}")
        st_signed, dl_bytes, _ = http_req("GET", signed_url)
        assert_true(st_signed == 200 and dl_bytes == md_bytes, "Downloaded attachment bytes mismatch")
        unsigned_url = signed_url.split("?")[0]
        st_unsigned, _, _ = http_req("GET", unsigned_url)
        assert_true(st_unsigned == 403, f"Expected HTTP 403 on unsigned S3 URL, got {st_unsigned}")
        print("      SigV4 signed attachment download matched byte-for-byte & unsigned access rejected with HTTP 403!", flush=True)

        print("[7/9] Assigning Workitem to Digital Worker -> triggering TaskPackager + WS TASK_DISPATCH to Rust Executor ...", flush=True)
        st_asg, asg_doc = http_json(
            "PUT",
            f"{base_url}/api/workitems/{workitem_id}/assignee",
            token=ws_token,
            json_body={"assigneeType": "AGENT", "assigneeRef": agent_id, "squadId": squad_id},
        )
        assert_true(st_asg == 200 and asg_doc["success"] is True, f"Assign workitem failed: {asg_doc}")

        print("[8/9] Waiting for Rust Executor to download capsule, execute 4 SDLC steps, upload deliverable & report SUCCEEDED ...", flush=True)
        succeeded_dispatch = None
        deadline = time.time() + 25.0
        while time.time() < deadline:
            st_d, disp_page = http_json("GET", f"{base_url}/api/dispatches?workitem_id={workitem_id}", token=ws_token)
            if st_d == 200 and disp_page.get("success"):
                d_list = disp_page["data"].get("list", [])
                if d_list and d_list[0]["status"] in ("SUCCEEDED", "FAILED"):
                    succeeded_dispatch = d_list[0]
                    break
            time.sleep(0.2)

        if not succeeded_dispatch or succeeded_dispatch["status"] != "SUCCEEDED":
            srv_log.flush()
            rust_log.flush()
            print("--- SERVER LOG ---\n" + open(srv_log_path, encoding="utf-8", errors="ignore").read()[-3000:], flush=True)
            print("--- RUST LOG ---\n" + open(rust_log_path, encoding="utf-8", errors="ignore").read()[-3000:], flush=True)
            st_d, disp_page = http_json("GET", f"{base_url}/api/dispatches?workitem_id={workitem_id}", token=ws_token)
            raise AssertionError(f"Dispatch did not reach SUCCEEDED within timeout; latest dispatches: {disp_page}")

        dispatch_id = succeeded_dispatch["id"]
        st_art, arts_doc = http_json("GET", f"{base_url}/api/workitems/{workitem_id}/artifacts", token=ws_token)
        art_names = [a["name"] for a in arts_doc.get("data", [])]
        print(f"      Dispatch #{dispatch_id} completed with status=SUCCEEDED! Workitem artifacts: {art_names}", flush=True)
        assert_true(any("summary.md" in n for n in art_names), f"Expected Rust deliverable summary.md in artifacts, got {art_names}")

        print("[9/10] Verifying Deliverable Download, Squad Workflow Graph, Automatic CRON Firing & MCP Tools ...", flush=True)
        summary_art = next(a for a in arts_doc.get("data", []) if "summary.md" in a["name"])
        st_sum_url, sum_url_doc = http_json("GET", f"{base_url}/api/artifacts/{summary_art['id']}/download", token=ws_token)
        assert_true(st_sum_url == 200 and sum_url_doc.get("success") is True, f"Presign deliverable download failed: {sum_url_doc}")
        st_sum_dl, sum_bytes, _ = http_req("GET", sum_url_doc["data"])
        assert_true(st_sum_dl == 200 and b"SquadForge Deliverable Summary" in sum_bytes, "Deliverable summary.md download content mismatch")

        st_wi2, wi2_doc = http_json("GET", f"{base_url}/api/workitems/{workitem_id}", token=ws_token)
        assert_true(st_wi2 == 200 and wi2_doc.get("success") is True, f"Expected valid workitem after completion: {wi2_doc}")
        assert_true(wi2_doc["data"].get("assigneeType") == "HUMAN", f"Expected TASK_HANDOFF to transfer workitem back to HUMAN owner, got {wi2_doc['data']}")

        # Verify Squad Workflow Graph generation (`READY` + `schemaVersion=1.0`)
        st_wf, wf_doc = http_json("POST", f"{base_url}/api/squads/{squad_id}/workflow/generations", token=ws_token, json_body={})
        assert_true(
            st_wf == 200 and wf_doc.get("success") is True and wf_doc["data"].get("status") == "READY"
            and wf_doc["data"]["graph"].get("schemaVersion") == "1.0",
            f"Squad workflow graph generation failed: {wf_doc}",
        )

        # Verify live automatic CRON scheduled task firing (NO manual run-now!)
        st_ct, ct_doc = http_json(
            "POST",
            f"{base_url}/api/scheduled-tasks",
            token=ws_token,
            json_body={
                "name": "E2E Live Cron Patrol",
                "instructionMd": "Verify automatic due-time scanner execution on Rust executor.",
                "squadId": squad_id,
                "initialAgentId": agent_id,
                "scheduleType": "CRON",
                "cronExpression": "*/2 * * * * *",
                "timezone": "UTC",
                "sessionMode": "ISOLATED",
                "overlapPolicy": "SKIP",
                "misfirePolicy": "FIRE_LATEST",
            },
        )
        assert_true(st_ct == 200 and ct_doc.get("success") is True, f"Create CRON scheduled task failed: {ct_doc}")
        cron_task_id = ct_doc["data"]["id"]

        auto_cron_run = None
        cron_deadline = time.time() + 12.0
        while time.time() < cron_deadline:
            st_runs, runs_doc = http_json("GET", f"{base_url}/api/scheduled-tasks/{cron_task_id}/runs", token=ws_token)
            if st_runs == 200 and runs_doc.get("success"):
                r_data = runs_doc.get("data")
                r_list = r_data.get("list", []) if isinstance(r_data, dict) else (r_data or [])
                if r_list and r_list[0].get("status") in ("SUCCEEDED", "RUNNING", "WAITING_EXECUTOR", "STARTING"):
                    auto_cron_run = r_list[0]
                    if auto_cron_run.get("status") == "SUCCEEDED":
                        break
            time.sleep(0.25)
        assert_true(
            auto_cron_run is not None and auto_cron_run.get("triggerType") == "SCHEDULE",
            f"Expected background scanner to fire CRON task automatically without run-now, got {auto_cron_run}",
        )
        st_ct_after, ct_after_doc = http_json("GET", f"{base_url}/api/scheduled-tasks/{cron_task_id}", token=ws_token)
        assert_true(
            st_ct_after == 200 and bool(ct_after_doc["data"].get("lastFireAt")),
            f"Expected lastFireAt populated after automatic CRON execution: {ct_after_doc}",
        )
        print(
            f"      Automatic CRON task #{cron_task_id} fired on schedule (runId={auto_cron_run['id']}, status={auto_cron_run['status']}, lastFireAt={ct_after_doc['data']['lastFireAt']})!",
            flush=True,
        )

        st_mcp_tok, mcp_tok_doc = http_json("POST", f"{base_url}/api/mcp/tokens", token=ws_token, json_body={"name": "E2E MCP Token"})
        assert_true(st_mcp_tok == 200 and mcp_tok_doc.get("success") is True, f"Issue MCP token failed: {mcp_tok_doc}")
        mcp_token = mcp_tok_doc["data"]["token"]

        st_rpc_list, rpc_list_doc = http_json(
            "POST",
            f"{base_url}/api/mcp",
            token=mcp_token,
            json_body={"jsonrpc": "2.0", "id": 101, "method": "tools/list"},
        )
        mcp_tools = rpc_list_doc.get("result", {}).get("tools", [])
        assert_true(st_rpc_list == 200 and len(mcp_tools) == 157, f"Expected 157 live MCP tools, got {len(mcp_tools)}")

        for rpc_id, tool_name, tool_args in [
            (102, "autowonder.get_workitem", {"workspaceId": ws_id, "id": workitem_id}),
            (103, "autowonder.list_executors", {"workspaceId": ws_id}),
            (104, "autowonder.build_executor_launch_command", {"workspaceId": ws_id, "id": executor_id, "os": "posix"}),
            (105, "autowonder.list_scheduled_tasks", {"workspaceId": ws_id}),
            (106, "autowonder.list_executor_client_kinds", {"workspaceId": ws_id}),
            (107, "autowonder.get_executor_launch_options", {"workspaceId": ws_id, "clientKind": "CLAUDE_CODE"}),
            (108, "autowonder.get_executor_launch_options", {"workspaceId": ws_id, "clientKind": "CURSOR_CLI"}),
            (109, "autowonder.get_executor_launch_options", {"workspaceId": ws_id, "clientKind": "GEMINI_CLI"}),
            (110, "autowonder.get_executor_launch_options", {"workspaceId": ws_id, "clientKind": "CUSTOM_CLI"}),
            (111, "squadforge.list_executor_client_kinds", {"workspaceId": ws_id}),
        ]:
            st_rpc_call, rpc_call_doc = http_json(
                "POST",
                f"{base_url}/api/mcp",
                token=mcp_token,
                json_body={
                    "jsonrpc": "2.0",
                    "id": rpc_id,
                    "method": "tools/call",
                    "params": {"name": tool_name, "arguments": tool_args},
                },
            )
            assert_true(
                st_rpc_call == 200 and "error" not in rpc_call_doc and not rpc_call_doc.get("result", {}).get("isError"),
                f"MCP tools/call {tool_name} failed: {rpc_call_doc}",
            )

        for prov in ("qoder", "qodercn", "claude", "codex", "cursor", "gemini", "opencode", "custom"):
            st_cat, cat_doc = http_json("GET", f"{base_url}/api/executor-model-catalogs/{prov}", token=ws_token)
            assert_true(
                st_cat == 200 and cat_doc.get("success") is True and cat_doc["data"].get("provider") == prov,
                f"Model catalog check failed for {prov}: {cat_doc}",
            )

        # Verify CLAUDE_CODE executor creation & launch command (no mandatory model, no --token-aware-enable)
        st_cl, cl_doc = http_json(
            "POST",
            f"{base_url}/api/agents/{agent_id}/executors",
            token=ws_token,
            json_body={"name": "claude-code-executor", "clientKind": "CLAUDE_CODE", "maxConcurrentDispatches": 4},
        )
        assert_true(st_cl == 200 and cl_doc.get("success") is True, f"Create CLAUDE_CODE executor failed: {cl_doc}")
        st_cl_lc, cl_lc_doc = http_json(
            "POST",
            f"{base_url}/api/executors/{cl_doc['data']['id']}/launch-command",
            token=ws_token,
            json_body={"os": "posix"},
        )
        assert_true(
            st_cl_lc == 200
            and "--provider claude" in cl_lc_doc["data"]["command"]
            and "--token-aware-enable" not in cl_lc_doc["data"]["command"],
            f"Unexpected CLAUDE_CODE launch command: {cl_lc_doc}",
        )

        # Verify real Multi-CLI E2E subprocess dispatch via CUSTOM_CLI (`--provider custom` untouched!)
        print("      Verifying real Multi-CLI subprocess execution (`CUSTOM_CLI` -> `--provider custom`) ...", flush=True)
        # Pause automatic CRON task and disconnect first mock executor so second workitem routes deterministically to CUSTOM_CLI
        http_json("POST", f"{base_url}/api/scheduled-tasks/{cron_task_id}/pause", token=ws_token)
        rust_proc.terminate()
        rust_proc.wait(timeout=5)

        fake_cli_script = os.path.join(tmp_root, "fake_custom_agent_cli.py")
        with open(fake_cli_script, "w", encoding="utf-8") as f_cli:
            f_cli.write(
                "import json, os, pathlib, sys, urllib.request\n"
                "cap = pathlib.Path(os.environ['SQUADFORGE_CAPSULE_DIR'])\n"
                "step_id = os.environ.get('SQUADFORGE_STEP_ID', 'unknown')\n"
                "disp_tok = os.environ.get('SQUADFORGE_MCP_TOKEN', '')\n"
                "wi_id = int(os.environ.get('SQUADFORGE_WORKITEM_ID', '0'))\n"
                "if not disp_tok.startswith('awdispatch_'):\n"
                "    raise SystemExit(f'missing awdispatch_ SQUADFORGE_MCP_TOKEN: {disp_tok!r}')\n"
                f"mcp_url = {base_url!r} + '/api/mcp'\n"
                "opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))\n"
                "rpc_body = json.dumps({\n"
                "    'jsonrpc': '2.0', 'id': 1, 'method': 'tools/call',\n"
                "    'params': {'name': 'squadforge.get_workitem', 'arguments': {'id': wi_id}},\n"
                "}).encode('utf-8')\n"
                "req = urllib.request.Request(mcp_url, data=rpc_body, method='POST', headers={\n"
                "    'Content-Type': 'application/json',\n"
                "    'Authorization': 'Bearer ' + disp_tok,\n"
                "})\n"
                "with opener.open(req, timeout=10) as resp:\n"
                "    if resp.status != 200:\n"
                "        raise SystemExit(f'MCP HTTP {resp.status}')\n"
                "    rpc_doc = json.loads(resp.read().decode('utf-8'))\n"
                "if 'error' in rpc_doc or rpc_doc.get('result', {}).get('isError'):\n"
                "    raise SystemExit(f'MCP RPC error: {rpc_doc}')\n"
                "out = cap / 'deliverables' / 'custom-cli-deliverable.md'\n"
                "out.parent.mkdir(parents=True, exist_ok=True)\n"
                "prev = out.read_text(encoding='utf-8') if out.exists() else '# Custom CLI Deliverable\\n'\n"
                "out.write_text(prev + f'- executed step={step_id} mcp_ok=true argv={sys.argv[1:7]}\\n', encoding='utf-8')\n"
                "print(f'[custom-cli] completed step {step_id} with live awdispatch_ MCP call', flush=True)\n"
            )

        st_cu, cu_doc = http_json(
            "POST",
            f"{base_url}/api/agents/{agent_id}/executors",
            token=ws_token,
            json_body={
                "name": "custom-template-cli-executor",
                "clientKind": "CUSTOM_CLI",
                "model": "deepseek-v3-custom",
                "memoryMode": "provider-local",
                "maxConcurrentDispatches": 3,
            },
        )
        assert_true(st_cu == 200 and cu_doc.get("success") is True, f"Create CUSTOM_CLI executor failed: {cu_doc}")
        custom_exec_id = cu_doc["data"]["id"]
        st_cu_lc, cu_lc_doc = http_json(
            "POST",
            f"{base_url}/api/executors/{custom_exec_id}/launch-command",
            token=ws_token,
            json_body={"os": "posix"},
        )
        assert_true(
            st_cu_lc == 200 and "--provider custom" in cu_lc_doc["data"]["command"],
            f"Expected `--provider custom` in CUSTOM_CLI launch command: {cu_lc_doc}",
        )
        custom_argv = shlex.split(cu_lc_doc["data"]["command"])
        custom_argv[0] = RUST_CLI_EXE
        custom_argv.extend(["--workspace-root", os.path.join(tmp_root, "rust_custom_ws")])

        custom_env = env.copy()
        custom_env["SQUADFORGE_CUSTOM_CLI_BIN"] = sys.executable
        custom_env["SQUADFORGE_CUSTOM_CLI_ARGS_JSON"] = json.dumps(
            [
                fake_cli_script,
                "--model", "{{model}}",
                "--step", "{{step_id}}",
                "--step-code", "{{step_code}}",
                "--dispatch", "{{dispatch_id}}",
                "--capsule", "{{capsule_dir}}",
                "{{prompt}}",
            ]
        )
        rust_proc = subprocess.Popen(
            custom_argv,
            env=custom_env,
            stdout=rust_log,
            stderr=subprocess.STDOUT,
            text=True,
        )

        custom_online = False
        for _ in range(50):
            st_exl, exl_doc = http_json("GET", f"{base_url}/api/agents/{agent_id}/executors", token=ws_token)
            if st_exl == 200:
                items = exl_doc.get("data", [])
                first_offline = all(
                    item.get("status") != "ONLINE" for item in items if item["id"] != custom_exec_id
                )
                this_online = any(
                    item["id"] == custom_exec_id and item.get("status") == "ONLINE" for item in items
                )
                if first_offline and this_online:
                    custom_online = True
                    break
            time.sleep(0.15)
        assert_true(custom_online, "CUSTOM_CLI Rust executor did not become sole ONLINE executor")

        st_wi_cu, wi_cu_doc = http_json(
            "POST",
            f"{base_url}/api/workitems",
            token=ws_token,
            json_body={"workType": "REQ", "title": "Multi-CLI Custom Adapter Verification", "contentMd": "Run via --provider custom."},
        )
        assert_true(st_wi_cu == 200 and wi_cu_doc.get("success") is True, f"Create custom CLI workitem failed: {wi_cu_doc}")
        wi_cu_id = wi_cu_doc["data"]["id"]
        st_asg_cu, asg_cu_doc = http_json(
            "PUT",
            f"{base_url}/api/workitems/{wi_cu_id}/assignee",
            token=ws_token,
            json_body={"assigneeType": "AGENT", "assigneeRef": agent_id, "squadId": squad_id},
        )
        assert_true(st_asg_cu == 200 and asg_cu_doc.get("success") is True, f"Assign custom CLI workitem failed: {asg_cu_doc}")

        cu_disp = None
        cu_deadline = time.time() + 25.0
        while time.time() < cu_deadline:
            st_cd, cd_page = http_json("GET", f"{base_url}/api/dispatches?workitem_id={wi_cu_id}", token=ws_token)
            if st_cd == 200 and cd_page.get("success"):
                cd_list = cd_page["data"].get("list", [])
                if cd_list and cd_list[0]["status"] in ("SUCCEEDED", "FAILED"):
                    cu_disp = cd_list[0]
                    break
            time.sleep(0.2)
        assert_true(
            cu_disp is not None and cu_disp["status"] == "SUCCEEDED",
            f"CUSTOM_CLI dispatch did not reach SUCCEEDED: {cu_disp}",
        )
        st_cu_arts, cu_arts_doc = http_json("GET", f"{base_url}/api/workitems/{wi_cu_id}/artifacts", token=ws_token)
        cu_art_names = [a["name"] for a in cu_arts_doc.get("data", [])]
        assert_true(
            any("custom-cli-deliverable.md" in n for n in cu_art_names),
            f"Expected custom-cli-deliverable.md uploaded from real CUSTOM_CLI subprocess, got {cu_art_names}",
        )
        cu_art = next(a for a in cu_arts_doc.get("data", []) if "custom-cli-deliverable.md" in a["name"])
        st_cu_dl_url, cu_dl_url_doc = http_json("GET", f"{base_url}/api/artifacts/{cu_art['id']}/download", token=ws_token)
        assert_true(st_cu_dl_url == 200, f"Presign custom-cli-deliverable.md failed: {cu_dl_url_doc}")
        st_cu_dl, cu_dl_bytes, _ = http_req("GET", cu_dl_url_doc["data"])
        cu_dl_text = cu_dl_bytes.decode("utf-8", errors="replace")
        assert_true(
            st_cu_dl == 200 and "mcp_ok=true" in cu_dl_text and "{{" not in cu_dl_text,
            f"Expected live awdispatch_ MCP success & expanded placeholders in deliverable, got:\n{cu_dl_text}",
        )
        print(
            f"      Multi-CLI + Live awdispatch_ MCP verification PASSED (`CLAUDE_CODE` + real `CUSTOM_CLI` subprocess dispatch #{cu_disp['id']} called /api/mcp & uploaded {cu_art_names})!",
            flush=True,
        )

        st_sched, sched_doc = http_json("GET", f"{base_url}/api/capabilities/scheduled-task", token=ws_token)
        assert_true(st_sched == 200 and sched_doc.get("success") is True, f"Scheduled task capability failed: {sched_doc}")

        st_dash, dash_doc = http_json("GET", f"{base_url}/api/dashboard/overview", token=ws_token)
        assert_true(st_dash == 200 and dash_doc.get("success") is True, f"Dashboard overview failed: {dash_doc}")

        st_bak, bak_doc = http_json("POST", f"{base_url}/api/workspaces/current/backups", token=ws_token)
        assert_true(st_bak == 200 and bak_doc.get("success") is True, f"Workspace backup export failed: {bak_doc}")

        print("[10/10] Measuring quantitative binary sizes, cold-start latency & working-set RSS ...", flush=True)
        go_size_mb = os.path.getsize(GO_SERVER_EXE) / (1024 * 1024)
        rust_size_mb = os.path.getsize(RUST_CLI_EXE) / (1024 * 1024)
        ps_mem = subprocess.check_output(
            [
                "pwsh",
                "-NoProfile",
                "-Command",
                f"$g = (Get-Process -Id {server_proc.pid} -ErrorAction SilentlyContinue).WorkingSet64; "
                f"$r = (Get-Process -Id {rust_proc.pid} -ErrorAction SilentlyContinue).WorkingSet64; "
                f"Write-Output \"$g,$r\"",
            ],
            text=True,
        ).strip()
        go_rss_str, rust_rss_str = (ps_mem.split(",") + ["0", "0"])[:2]
        go_rss_mb = int(go_rss_str or "0") / (1024 * 1024)
        rust_rss_mb = int(rust_rss_str or "0") / (1024 * 1024)
        print(
            f"      METRICS => Go Server: {go_size_mb:.2f} MB binary | {cold_start_ms:.0f} ms cold start (incl. 141-table SQLite migration) | {go_rss_mb:.2f} MB active RSS",
            flush=True,
        )
        print(
            f"      METRICS => Rust Executor: {rust_size_mb:.2f} MB binary | {rust_rss_mb:.2f} MB active RSS",
            flush=True,
        )

        print("\n[E2E PASSED] Go Control Plane <-> Rust Client Executor + 157-Tool MCP + Embedded React 18 SPA succeeded 100%!", flush=True)
    finally:
        if rust_proc and rust_proc.poll() is None:
            rust_proc.terminate()
            try:
                rust_proc.wait(timeout=5)
            except Exception:
                rust_proc.kill()
        if server_proc and server_proc.poll() is None:
            server_proc.terminate()
            try:
                server_proc.wait(timeout=5)
            except Exception:
                server_proc.kill()
        try:
            srv_log.close()
            rust_log.close()
        except Exception:
            pass
        shutil.rmtree(tmp_root, ignore_errors=True)


if __name__ == "__main__":
    main()
