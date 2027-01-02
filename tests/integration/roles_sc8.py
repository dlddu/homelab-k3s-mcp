"""roles: 작업은 도구로 맡기고 읽는다 (e2e).

검증 시나리오: test-roles.md#시나리오 8
실행 대상: primary

작업이 여는 세션은 claude-code 라 이 픽스처의 제어면은 만들지 못한다. 그래서 진행은 보지 않고, 끝나면 그만둔다.
"""

from __future__ import annotations

import asyncio

import httpx

from _db import error_text, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, in_session, office_page, role_for


async def test_roles_ac8_task_is_given_and_read(url: str, role: str) -> int:
    asked = {"workType": role, "goal": f"e2e {role}", "criteria": ["하나", "둘"], "skipVerification": True}
    async with open_session(url, headers=in_session("e2e-giver")) as giver:
        given = structured(await giver.call_tool("role_task_create", asked))
        assert given["status"] == "queued" and given["id"] > 0, given
    async with open_session(url) as owner:
        read = structured(await owner.call_tool("role_task_get", {"id": given["id"]}))
        assert (read["goal"], read["criteria"], read["createdBy"]) == (asked["goal"], ["하나", "둘"], "session e2e-giver"), read
        listed = structured(await owner.call_tool("role_task_get", {}))["tasks"]
        assert given["id"] in {task["id"] for task in listed}, listed
        for broken, reason in (({"criteria": [" "]}, "완료 기준"), ({"workType": "no-such-work"}, "no work type")):
            refused = error_text(await owner.call_tool("role_task_create", {**asked, **broken}))
            assert reason in refused, refused
    return given["id"]


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("task")
    with office_page() as admin:
        create_role(admin, role, "맡은 일")
        print("--- roles/AC8 ---")
        task = await test_roles_ac8_task_is_given_and_read(url, role)
        print("ok: roles/AC8")
        httpx.post(admin + "/tasks/cancel", data={"id": str(task)}, headers={"Remote-User": "e2e"}, timeout=60)


if __name__ == "__main__":
    asyncio.run(run())
