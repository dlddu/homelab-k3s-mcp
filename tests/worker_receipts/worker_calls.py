"""Manager CLI fixture for the pinned marketplace ledger tests, using the registered provider tools."""
import json
from pathlib import Path
import subprocess
import time
from urllib.parse import urlencode
from urllib.request import ProxyHandler, Request, build_opener


def run_worker_calls(job, db_call):
    target = job["target"]
    local = build_opener(ProxyHandler({}))

    def invoke(number, server, tool, args, send):
        item = dict(id=str(number), type="mcp_tool_call", server=server, tool=tool, arguments=args)
        print(json.dumps(dict(type="item.started", item=dict(item, status="in_progress"))), flush=True)
        result = send()
        print(json.dumps(dict(type="item.completed", item=dict(item, status="completed", result=result))), flush=True)
        return result

    def project(tool, args, path, payload=None):
        with local.open(Request(job["worker"] + path, data=payload), timeout=5) as response:
            body = json.load(response)
        # Only control-plane routing metadata is supplied by the local adapter.
        body.update(path="active", session=dict(id=target, workloadType="codex-task", state="active"))
        raw = subprocess.check_output([job["provider_handler"], "-test.run=^TestMarketplaceProviderProjection$"],
            input=json.dumps(dict(tool=tool, args=args, body=body)), text=True)
        result = json.loads(raw.splitlines()[0])
        assert result["isError"] is False
        assert json.loads(result["content"][0]["text"]) == result["structuredContent"]
        assert result["structuredContent"]["session"]["id"] == target
        return result

    args = job["intent"]
    invoke(1, "db", "turn_dispatch", args, lambda: db_call("turn_dispatch", args))
    args = dict(id=target, payload=job["instruction"])
    queued = invoke(2, "k3s", "session_write", args, lambda: project(
        "session_write", args, "/write", args["payload"].encode()))["structuredContent"]
    ticket, seq = queued["ticket"], queued["accepted_seq"]
    Path(job["mode"]).write_text("phased\n")
    args = dict(id=target, offset=0, ticket=ticket)
    path = "/read?" + urlencode(dict(offset=0, ticket=ticket))
    for i in range(100):
        page = invoke(3+i, "k3s", "session_read", args, lambda: project("session_read", args, path))["structuredContent"]
        turn = page.get("turn")
        if turn and turn["state"] == "done":
            assert turn["ticket"] == ticket and turn["seq"] == seq and turn["status"] == "ok"
            assert turn["ended_at"] and turn["final_answer"] == job["final"]
            Path(job["receipt"]).write_text(json.dumps(turn))
            return
        time.sleep(0.03)
    raise AssertionError("worker did not return a completed turn for the accepted ticket")
