"""roles: 변경 제안은 사람이 승인해야 제안 그대로 반영된다 (e2e).

검증 시나리오: test-roles.md#시나리오 7
실행 대상: primary

주 배포의 승인 상대는 실 PocketAide 이고 요청의 주인은 e2e-primary 다. 그 사용자의 자동 응답은
아무 파일도 바꾸지 않는다. 반영은 서버의 정리 루프가 하므로(kind 는 ROLE_CHANGE_POLL_SECONDS=2)
승인 뒤 role_get 을 폴링한다.
"""

from __future__ import annotations

import asyncio
import time

from _approval_gate import approval_url, decide, wait_for_pending
from _db import structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, primary_admin, role_for, roles_page

SETTLE_TIMEOUT = 60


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


async def until(what: str, check) -> None:
    deadline = time.monotonic() + SETTLE_TIMEOUT
    while time.monotonic() < deadline:
        if await check():
            return
        await asyncio.sleep(1)
    raise AssertionError(f"{what} 이(가) {SETTLE_TIMEOUT}초 안에 일어나지 않았다")


async def test_roles_ac7_approved_proposal_is_applied_as_proposed(url: str, approvals: str, admin: str, role: str) -> None:
    proposed = await propose(url, role, "둘째 지침")
    assert (proposed["status"], proposed["base"]) == ("pending", 1), proposed
    assert await current_content(url, role) == (1, "첫 지침")

    request = await wait_for_pending(approvals, role)
    assert "+ 둘째 지침" in request["context"] and "- 첫 지침" in request["context"], request["context"]
    await decide(approvals, request["id"], "APPROVED")

    async def applied() -> bool:
        return await current_content(url, role) == (2, "둘째 지침")

    await until("승인된 제안의 반영", applied)
    assert f"#{proposed['id']} · {role}" in roles_page(admin)


async def test_roles_ac7_rejected_proposal_changes_nothing(url: str, approvals: str, admin: str, role: str) -> None:
    proposed = await propose(url, role, "셋째 지침")
    request = await wait_for_pending(approvals, role)
    await decide(approvals, request["id"], "REJECTED")

    async def closed() -> bool:
        page = roles_page(admin)
        card = page[page.index(f"#{proposed['id']} · {role}") :]
        return "<strong>rejected</strong>" in card[:300]

    await until("거절된 제안의 마감", closed)
    assert await current_content(url, role) == (2, "둘째 지침")


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("proposal")
    with primary_admin() as admin, approval_url() as approvals:
        create_role(admin, role, "첫 지침")
        print("--- roles/AC7 ---")
        await test_roles_ac7_approved_proposal_is_applied_as_proposed(url, approvals, admin, role)
        await test_roles_ac7_rejected_proposal_changes_nothing(url, approvals, admin, role)
        print("ok: roles/AC7")


if __name__ == "__main__":
    asyncio.run(run())
