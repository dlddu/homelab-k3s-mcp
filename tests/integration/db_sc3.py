"""Deployed-server e2e for db/AC3 (한 호출이 한 작업 단위다).

검증 시나리오: test-db.md#시나리오 3
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _db import database_for, error_text, exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac3_one_call_one_unit_of_work(session) -> None:
    """AC: db/AC3 — BEGIN…COMMIT in one batch commits; an open or failing transaction leaves nothing behind."""
    db = database_for("ac3")
    structured(await exec_sql(session, db, "CREATE TABLE t (k TEXT UNIQUE)"))

    both = structured(await exec_sql(
        session, db, "BEGIN; INSERT INTO t VALUES ('a'); INSERT INTO t VALUES ('b'); COMMIT;"
    ))
    assert both["rows_affected"] == 2, both

    dangling = error_text(await exec_sql(session, db, "BEGIN; INSERT INTO t VALUES ('dangling');"))
    assert "rolled back" in dangling, dangling
    failing = error_text(await exec_sql(
        session, db, "BEGIN; INSERT INTO t VALUES ('c'); INSERT INTO t VALUES ('a'); COMMIT;"
    ))
    assert "UNIQUE" in failing, failing

    rows = structured(await query_sql(session, db, "SELECT k FROM t ORDER BY k"))
    assert rows["rows"] == [["a"], ["b"]], rows
    print("db unit of work ok ->", db)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC3 ---")
        await test_db_ac3_one_call_one_unit_of_work(session)
        print("ok: db/AC3")


if __name__ == "__main__":
    asyncio.run(run())
