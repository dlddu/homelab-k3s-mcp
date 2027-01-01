"""roles: 역할 세션은 역할의 최신 권한이 여는 도구만 부른다 (e2e).

검증 시나리오: test-roles.md#시나리오 6
실행 대상: primary
병렬 레인: session

권한은 관리 화면에서 바꾸고, 같은 세션의 다음 호출에 바로 적용되는지 본다.
"""

from __future__ import annotations

import asyncio

from _db import error_text, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, in_session, primary_admin, role_for, set_permission
from _session_platform import CREATE_TIMEOUT, control_plane, delete_and_reclaim

TOOLS = ["ping", "session_list", "session_write"]


async def listed(url: str, session_id: str) -> set[str]:
    async with open_session(url, headers=in_session(session_id)) as inside:
        return {tool.name for tool in (await inside.list_tools()).tools}


async def refusal(url: str, session_id: str, tool: str, arguments: dict) -> str:
    async with open_session(url, headers=in_session(session_id)) as inside:
        result = await inside.call_tool(tool, arguments)
        return error_text(result) if result.isError else ""


async def test_roles_ac6_permission_is_checked_on_every_call(url: str, admin: str, role: str, session_id: str) -> None:
    assert await listed(url, session_id) == {"role_get"}
    assert "no permission written" in await refusal(url, session_id, "ping", {})

    response = set_permission(admin, role, 0, TOOLS, {role: 0})
    assert response.status_code == 303, response.text[:2000]
    assert await listed(url, session_id) == {"role_get", "ping", "session_list"}
    assert await refusal(url, session_id, "ping", {}) == ""
    write = {"id": session_id, "payload": "echo nope\n"}
    assert "grade 0, permission revision 1" in await refusal(url, session_id, "session_write", write)

    response = set_permission(admin, role, 1, TOOLS, {role: 1})
    assert response.status_code == 303, response.text[:2000]
    assert "session_write" in await listed(url, session_id)
    async with open_session(url, headers=in_session(session_id)) as inside:
        own = structured(await inside.call_tool("role_get", {}))
        assert own["permission"] == {"revision": 2, "grade": 1, "tools": sorted(["role_get", *TOOLS])}, own

    stale = set_permission(admin, role, 1, [], {})
    assert stale.status_code == 422 and "다른 권한 변경" in stale.text, stale.status_code
    too_high = set_permission(admin, role, 2, TOOLS, {role: 2})
    assert too_high.status_code == 422 and "0이나 1" in too_high.text, too_high.status_code


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("permission")
    with primary_admin() as admin, control_plane() as cp_url:
        create_role(admin, role, "맡은 일")
        started = None
        try:
            async with open_session(url, timeout=CREATE_TIMEOUT) as owner:
                started = structured(
                    await owner.call_tool("role_session_start", {"workType": role, "name": role, "workloadType": "shell"})
                )
            assert not started.get("pending"), started
            print("--- roles/AC6 ---")
            await test_roles_ac6_permission_is_checked_on_every_call(url, admin, role, started["session"]["id"])
            print("ok: roles/AC6")
        finally:
            if started and started["session"].get("id"):
                delete_and_reclaim(cp_url, started["session"])


if __name__ == "__main__":
    asyncio.run(run())
