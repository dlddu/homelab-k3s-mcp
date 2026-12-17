"""docstore-tenancy: 배정은 도구로도 다른 사이트로도 바꿀 수 없다 (e2e).

검증 시나리오: test-docstore-tenancy.md#시나리오 4
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import exec_sql, query_sql, structured
from _helpers import open_session, wait_for_healthz
from _tenancy import KEY_A, KEY_B, assign_two_tenants, auth, identity_of, post, variant_urls

async def test_docstore_tenancy_ac4_assignments_are_out_of_reach(url, admin) -> None:
    """AC: docstore-tenancy/AC4 — db_* never sees the assignment database, and the admin refuses what would open it."""
    assign_two_tenants(admin)
    async with open_session(url, headers=auth(KEY_A)) as session:
        structured(await exec_sql(session, "tenancy", "CREATE TABLE IF NOT EXISTS mine (v)"))
        tables = structured(await query_sql(session, "tenancy", "SELECT name FROM sqlite_master"))["rows"]
        assert tables == [["mine"]], tables

    for name in ("_system", "Upper", "a/b", ""):
        assert post(admin, "/tenants", name=name).status_code == 422, name
    target = {"identity": identity_of(KEY_B), "tenant": "default"}
    foreign = post(admin, "/identities", headers={"Sec-Fetch-Site": "cross-site"}, **target)
    assert foreign.status_code == 403, foreign.status_code


async def run() -> None:
    with variant_urls() as (url, admin):
        wait_for_healthz(url)
        print("--- docstore-tenancy/AC4 ---")
        await test_docstore_tenancy_ac4_assignments_are_out_of_reach(url, admin)
        print("ok: docstore-tenancy/AC4")


if __name__ == "__main__":
    asyncio.run(run())
