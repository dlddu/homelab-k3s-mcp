"""roles: 변경 제안은 agent-office 화면에서 승인해야 반영된다 (e2e).

검증 시나리오: test-roles.md#시나리오 7
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, decide, office_page, role_for


async def propose(url: str, role: str, content: str) -> dict:
    async with open_session(url) as owner:
        return structured(
            await owner.call_tool(
                "role_change_request",
                {"role": role, "kind": "version", "content": content, "rationale": f"e2e 제안 {role}"},
            )
        )


async def current_content(url: str, role: str) -> tuple[int, str]:
    async with open_session(url) as owner:
        own = structured(await owner.call_tool("role_get", {"role": role}))
        return own["version"], own["content"]


async def test_roles_ac7_proposal_waits_for_the_page(url: str, admin: str, role: str) -> None:
    proposed = await propose(url, role, "둘째 지침")
    assert (proposed["status"], proposed["base"]) == ("pending", 1), proposed
    assert await current_content(url, role) == (1, "첫 지침")
    decide(admin, "approve", proposed["id"])
    assert await current_content(url, role) == (2, "둘째 지침")

    rejected = await propose(url, role, "셋째 지침")
    decide(admin, "reject", rejected["id"])
    assert await current_content(url, role) == (2, "둘째 지침")


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("proposal")
    with office_page() as admin:
        create_role(admin, role, "첫 지침")
        print("--- roles/AC7 ---")
        await test_roles_ac7_proposal_waits_for_the_page(url, admin, role)
        print("ok: roles/AC7")


if __name__ == "__main__":
    asyncio.run(run())
