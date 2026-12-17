"""roles: 소유자도 역할 세션도 아닌 호출자는 거부된다 (e2e).

검증 시나리오: test-roles.md#시나리오 4
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import error_text
from _helpers import open_session, wait_for_healthz
from _roles import in_session
from _tenancy import KEY_A, auth, variant_urls

START = {"workType": "any", "name": "e2e refused", "workloadType": "shell"}


async def test_roles_ac4_other_callers_are_refused(variant: str) -> None:
    """AC: roles/AC4 — an API key without a session gets nothing; a session without a role reads none; no session starts one."""
    async with open_session(variant, headers=auth(KEY_A)) as bare:
        for tool, arguments in (("role_get", {}), ("role_session_start", START)):
            refused = error_text(await bare.call_tool(tool, arguments))
            assert "names no session" in refused, refused
        assert (await bare.call_tool("ping", {})).isError is False
    async with open_session(variant, headers=in_session("e2e-unbound", auth(KEY_A))) as unbound:
        refused = error_text(await unbound.call_tool("role_get", {}))
        assert "has no role" in refused, refused
        refused = error_text(await unbound.call_tool("role_session_start", START))
        assert "only the owner" in refused, refused


async def run() -> None:
    with variant_urls() as (variant, _):
        wait_for_healthz(variant)
        print("--- roles/AC4 ---")
        await test_roles_ac4_other_callers_are_refused(variant)
        print("ok: roles/AC4")


if __name__ == "__main__":
    asyncio.run(run())
