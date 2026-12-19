"""docstore-tenancy: DB 하나를 다른 테넌트에 읽기 전용·읽기·쓰기로 연다 (e2e).

검증 시나리오: test-docstore-tenancy.md#시나리오 5
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import error_text, exec_sql, query_sql, structured
from _helpers import open_session, wait_for_healthz
from _tenancy import (
    KEY_A, KEY_B, TENANT_A, TENANT_B, assign_two_tenants, auth, change, post, variant_urls,
)

DB = "shared-ledger"


async def rows(session) -> list:
    return structured(await query_sql(session, DB, "SELECT v FROM t ORDER BY v"))["rows"]


async def test_docstore_tenancy_ac5_shared_database(url, admin) -> None:
    """AC: docstore-tenancy/AC5 — read-only reads and never writes, read-write does both, revoking closes it."""
    assign_two_tenants(admin)
    share = {"owner": TENANT_A, "database": DB, "tenant": TENANT_B}
    async with open_session(url, headers=auth(KEY_A)) as a, open_session(url, headers=auth(KEY_B)) as b:
        structured(await exec_sql(a, DB, "CREATE TABLE t (v); INSERT INTO t VALUES ('a')"))

        change(admin, "/shares", access="read", **share)
        assert await rows(b) == [["a"]]
        refused = error_text(await exec_sql(b, DB, "INSERT INTO t VALUES ('b')"))
        assert "read-only" in refused, refused
        for sql in ("DELETE FROM t", "PRAGMA query_only = ON"):
            error_text(await query_sql(b, DB, sql))
        structured(await exec_sql(a, DB, "INSERT INTO t VALUES ('a2')"))

        change(admin, "/shares", access="write", **share)
        structured(await exec_sql(b, DB, "INSERT INTO t VALUES (?)", ["b"]))
        assert await rows(a) == [["a"], ["a2"], ["b"]]

        change(admin, "/shares/delete", **share)
        assert "database_not_found_exception" in error_text(await query_sql(b, DB, "SELECT v FROM t"))
        structured(await exec_sql(b, DB, "CREATE TABLE own (v)"))
        assert post(admin, "/shares", access="read", **share).status_code == 422


async def run() -> None:
    with variant_urls() as (url, admin):
        wait_for_healthz(url)
        print("--- docstore-tenancy/AC5 ---")
        await test_docstore_tenancy_ac5_shared_database(url, admin)
        print("ok: docstore-tenancy/AC5")


if __name__ == "__main__":
    asyncio.run(run())
