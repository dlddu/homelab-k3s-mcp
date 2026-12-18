"""roles: 역할 세션은 역할이 기록된 뒤에 첫 지시를 받는다 (e2e).

검증 시나리오: test-roles.md#시나리오 2
실행 대상: primary
병렬 레인: session

실물 제어면이 띄우는 세션 종류는 이 픽스처에서 shell 뿐이라, 첫 지시는 셸 명령이다.
"""

from __future__ import annotations

import asyncio

from _db import error_text, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, in_session, primary_admin, role_for
from _session_platform import CREATE_TIMEOUT, control_plane, delete_and_reclaim, sessions_from

READ_POLLS = 30


async def output_of(session, session_id: str, marker: str) -> str:
    for _ in range(READ_POLLS):
        text = structured(await session.call_tool("session_read", {"id": session_id}))["payload"]
        if marker in text:
            return text
        await asyncio.sleep(1)
    raise AssertionError(f"the first prompt never ran: {text!r}")


async def test_roles_ac2_started_session_has_its_role(url: str, role: str, started: dict) -> None:
    """AC: roles/AC2 — the started session is bound to the routed role and version, and its first prompt ran."""
    assert (started["role"], started["version"], started["workType"]) == (role, 1, role), started
    assert started["prompt"]["sent"] is True, started
    session_id = started["session"]["id"]
    async with open_session(url) as owner:
        assert "role-42" in await output_of(owner, session_id, "role-42")
    async with open_session(url, headers=in_session(session_id)) as inside:
        own = structured(await inside.call_tool("role_get", {}))
        assert (own["role"], own["content"], own["session"]) == (role, "맡은 일", session_id), own


async def test_roles_ac2_unknown_work_creates_nothing(url: str, name: str) -> None:
    """AC: roles/AC2 — work no role does is refused before a session exists."""
    async with open_session(url) as owner:
        result = await owner.call_tool(
            "role_session_start", {"workType": "no-such-work", "name": name, "workloadType": "shell"}
        )
        assert "no work type" in error_text(result), result
        assert name not in {s["name"] for s in sessions_from(await owner.call_tool("session_list", {}))}


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("start")
    with primary_admin() as admin, control_plane() as cp_url:
        create_role(admin, role, "맡은 일")
        started = None
        try:
            async with open_session(url, timeout=CREATE_TIMEOUT) as owner:
                print("--- roles/AC2 ---")
                started = structured(
                    await owner.call_tool(
                        "role_session_start",
                        {"workType": role, "name": role, "workloadType": "shell", "prompt": "echo role-$((40+2))\n"},
                    )
                )
            assert not started.get("pending"), started
            await test_roles_ac2_started_session_has_its_role(url, role, started)
            await test_roles_ac2_unknown_work_creates_nothing(url, f"{role}-none")
            print("ok: roles/AC2")
        finally:
            if started and started["session"].get("id"):
                delete_and_reclaim(cp_url, started["session"])


if __name__ == "__main__":
    asyncio.run(run())
