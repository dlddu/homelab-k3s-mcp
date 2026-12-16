"""Deployed-server e2e for db/AC2 (읽기 도구는 쓰지 않는다).

검증 시나리오: test-db.md#시나리오 2
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _db import database_for, error_text, exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac2_query_is_read_only(session) -> None:
    """AC: db/AC2 — db_query refuses a writing statement and a second statement; the rows are unchanged."""
    db = database_for("ac2")
    structured(await exec_sql(session, db, "CREATE TABLE t (k TEXT); INSERT INTO t VALUES ('kept');"))

    refused = error_text(await query_sql(session, db, "DELETE FROM t"))
    assert "db_exec" in refused or "_exec" in refused, refused
    two = error_text(await query_sql(session, db, "SELECT k FROM t; DELETE FROM t"))
    assert "sql_exception" in two, two

    rows = structured(await query_sql(session, db, "SELECT k FROM t"))
    assert rows["rows"] == [["kept"]], rows
    print("db_query read-only ok ->", db)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC2 ---")
        await test_db_ac2_query_is_read_only(session)
        print("ok: db/AC2")


if __name__ == "__main__":
    asyncio.run(run())
