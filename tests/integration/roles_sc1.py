"""roles: agent-office 가 답하지 않으면 역할 세션만 멈춘다 (e2e).

검증 시나리오: test-roles.md#시나리오 1
실행 대상: primary

agent-office 를 0 으로 내리므로 다른 역할 시나리오와 겹치면 안 된다. 레인을 선언하지 않아 혼자 돈다.
"""

from __future__ import annotations

import asyncio
import subprocess
import time

from _db import error_text, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, in_session, office_page, role_for, set_permission
from _session_platform import CREATE_TIMEOUT, control_plane, delete_and_reclaim


def scale_office(replicas: int) -> None:
    kubectl = ["kubectl", "-n", "agent-office"]
    subprocess.run([*kubectl, "scale", "deploy/agent-office", f"--replicas={replicas}"], check=True)
    if replicas:
        subprocess.run([*kubectl, "rollout", "status", "deploy/agent-office", "--timeout=120s"], check=True)
    else:
        subprocess.run([*kubectl, "wait", "--for=delete", "pod", "-l", "app=agent-office", "--timeout=120s"], check=True)


async def ping(url: str, session_id: str) -> str:
    async with open_session(url, headers=in_session(session_id)) as inside:
        result = await inside.call_tool("ping", {})
        return error_text(result) if result.isError else ""


async def test_roles_ac1_only_role_sessions_stop(url: str, role_session: str, plain_session: str) -> None:
    assert await ping(url, role_session) == ""
    scale_office(0)
    try:
        refused = await ping(url, role_session)
        assert "could not be decided" in refused and "role_get" in refused, refused
        async with open_session(url, headers=in_session(role_session)) as inside:
            assert {tool.name for tool in (await inside.list_tools()).tools} == {"role_get"}
        assert await ping(url, plain_session) == ""
    finally:
        scale_office(1)
    # 파드가 Ready 가 된 뒤에도 Service 가 새 파드로 잇기까지 잠깐 걸린다.
    deadline = time.monotonic() + 60
    while last := await ping(url, role_session):
        assert time.monotonic() < deadline, last
        await asyncio.sleep(1)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("outage")
    with office_page() as admin:
        create_role(admin, role, "맡은 일")
        response = set_permission(admin, role, 0, ["ping"], {})
        assert response.status_code == 303, response.text[:2000]
    with control_plane() as cp_url:
        created = []
        try:
            async with open_session(url, timeout=CREATE_TIMEOUT) as owner:
                for tool, arguments in (("role_session_start", {"workType": role}), ("session_create", {})):
                    started = structured(
                        await owner.call_tool(tool, {"name": f"{role}-{tool}", "workloadType": "shell", **arguments})
                    )
                    assert not started.get("pending"), started
                    created.append(started["session"])
            print("--- roles/AC1 ---")
            await test_roles_ac1_only_role_sessions_stop(url, created[0]["id"], created[1]["id"])
            print("ok: roles/AC1")
        finally:
            for session in created:
                delete_and_reclaim(cp_url, session)


if __name__ == "__main__":
    asyncio.run(run())
