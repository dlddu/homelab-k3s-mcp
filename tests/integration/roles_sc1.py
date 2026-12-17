"""roles: 역할은 관리 화면에서만 바뀌고 버전으로 쌓인다 (e2e).

검증 시나리오: test-roles.md#시나리오 1
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz
from _roles import create_role, primary_admin, refused_change, role_for, roles_page, write_version
from _tenancy import change, post


async def read(session, **arguments) -> dict:
    return structured(await session.call_tool("role_get", arguments))


async def test_roles_ac1_versions_accumulate(url: str, admin: str) -> None:
    """AC: roles/AC1 — every edit is a new version, old ones stay readable, a stale edit is refused, db_* never sees them."""
    role = role_for("versions")
    create_role(admin, role, "첫 지침")
    write_version(admin, role, 1, "둘째 지침")
    assert "그사이 다른 변경" in refused_change(
        admin, "/roles/versions", role=role, base="1", content="늦은 수정", note=""
    )
    async with open_session(url) as session:
        current = await read(session, role=role)
        assert (current["version"], current["content"]) == (2, "둘째 지침"), current
        first = await read(session, role=role, version=1)
        assert (first["content"], first["currentVersion"]) == ("첫 지침", 2), first

        change(admin, "/roles/current", role=role, version="1")
        rolled_back = await read(session, role=role)
        assert (rolled_back["version"], rolled_back["content"]) == (1, "첫 지침"), rolled_back
        write_version(admin, role, 2, "셋째 지침")
        assert (await read(session, role=role))["version"] == 3

        overview = await read(session)
        assert {"workType": role, "role": role, "description": "e2e"} in overview["workTypes"], overview

        structured(await exec_sql(session, "role", "CREATE TABLE IF NOT EXISTS mine (v)"))
        tables = structured(await query_sql(session, "role", "SELECT name FROM sqlite_master"))["rows"]
        assert tables == [["mine"]], f"db_* reached the role database: {tables}"

    assert f"{role}</span>" in roles_page(admin)
    refused_change(admin, "/roles/delete", name=role)
    refused_change(admin, "/roles", name="Upper Case", title="x")
    refused_change(admin, "/roles/versions", role=role, base="3", content="가" * 8001)
    refused_change(admin, "/work-types", name=role, role="no-such-role")
    foreign = post(admin, "/roles/current", headers={"Sec-Fetch-Site": "cross-site"}, role=role, version="1")
    assert foreign.status_code == 403, foreign.status_code


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    with primary_admin() as admin:
        print("--- roles/AC1 ---")
        await test_roles_ac1_versions_accumulate(url, admin)
        print("ok: roles/AC1")


if __name__ == "__main__":
    asyncio.run(run())
