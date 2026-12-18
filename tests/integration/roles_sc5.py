"""roles: 도구 표기와, 저장소 미설정 시 graceful 거부 (e2e).

검증 시나리오: test-roles.md#시나리오 5
실행 대상: auth-variant
"""

from __future__ import annotations

import asyncio

from _auth_variant import API_KEY, assert_unavailable_refusal
from _helpers import base_url, open_session, wait_for_healthz

REFUSAL = "roles unavailable: OPENSEARCH_ENDPOINT is not set to a docstore with tenants"


async def test_roles_ac5_annotations_and_unconfigured_refusal(session) -> None:
    """AC: roles/AC5 — role_get is advertised read-only, role_session_start is not; without a store both refuse and the server keeps serving."""
    tools = {t.name: t for t in (await session.list_tools()).tools}
    get, start = tools["role_get"].annotations, tools["role_session_start"].annotations
    assert (get.readOnlyHint, get.idempotentHint) == (True, True), get
    assert (start.readOnlyHint, start.destructiveHint, start.idempotentHint) == (False, False, False), start
    await assert_unavailable_refusal(session, "role_get", {}, REFUSAL)
    await assert_unavailable_refusal(
        session, "role_session_start", {"workType": "x", "name": "x", "workloadType": "shell"}, REFUSAL
    )


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url, headers={"Authorization": f"Bearer {API_KEY}"}) as session:
        print("--- roles/AC5 ---")
        await test_roles_ac5_annotations_and_unconfigured_refusal(session)
        print("ok: roles/AC5")


if __name__ == "__main__":
    asyncio.run(run())
