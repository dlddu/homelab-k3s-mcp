"""roles: 세션은 시작할 때의 버전으로 자기 역할만 읽는다 (e2e).

검증 시나리오: test-roles.md#시나리오 3
실행 대상: primary

세션은 주 배포에서 시작하고, 읽기는 API 키를 쓰는 tenancy 변형에서 한다 — 운영의 세션 사이드카와
같은 신원 종류다. 그 변형의 로컬 포트를 다른 레인도 쓰므로 레인을 선언하지 않는다.
"""

from __future__ import annotations

import asyncio

from _db import error_text, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, in_session, primary_admin, role_for, write_version
from _session_platform import CREATE_TIMEOUT, control_plane, delete_and_reclaim
from _tenancy import KEY_A, auth, variant_urls


async def test_roles_ac3_session_reads_its_pinned_role(variant: str, admin: str, role: str, session_id: str) -> None:
    """AC: roles/AC3 — a later version does not reach a started session, which reads no other role or version."""
    async with open_session(variant, headers=in_session(session_id, auth(KEY_A))) as inside:
        before = structured(await inside.call_tool("role_get", {}))
        write_version(admin, role, 1, "바뀐 지침")
        after = structured(await inside.call_tool("role_get", {}))
        assert before == after and after["content"] == "시작할 때의 지침", (before, after)
        for arguments in ({"role": "chief-of-staff"}, {"role": role, "version": 2}):
            refused = error_text(await inside.call_tool("role_get", arguments))
            assert "can read only that" in refused, refused


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    role = role_for("pinned")
    with primary_admin() as admin, control_plane() as cp_url, variant_urls() as (variant, _):
        create_role(admin, role, "시작할 때의 지침")
        started = None
        try:
            async with open_session(url, timeout=CREATE_TIMEOUT) as owner:
                started = structured(
                    await owner.call_tool(
                        "role_session_start", {"workType": role, "name": role, "workloadType": "shell"}
                    )
                )
            assert not started.get("pending") and "prompt" not in started, started
            print("--- roles/AC3 ---")
            await test_roles_ac3_session_reads_its_pinned_role(variant, admin, role, started["session"]["id"])
            print("ok: roles/AC3")
        finally:
            if started and started["session"].get("id"):
                delete_and_reclaim(cp_url, started["session"])


if __name__ == "__main__":
    asyncio.run(run())
