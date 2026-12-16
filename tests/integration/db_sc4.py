"""Deployed-server e2e for db/AC4 (거부 사유가 구분된다).

검증 시나리오: test-db.md#시나리오 4
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _db import database_for, error_text, exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac4_refusals_are_distinct(session) -> None:
    """AC: db/AC4 — missing database, constraint violation and syntax error come back as different tool errors.

    The final ``ping`` turns "no effect on the server" into an assertion.
    """
    db = database_for("ac4")

    missing = error_text(await query_sql(session, database_for("ac4-never"), "SELECT 1"))
    assert "database_not_found_exception" in missing, missing

    structured(await exec_sql(session, db, "CREATE TABLE t (k TEXT PRIMARY KEY)"))
    structured(await exec_sql(session, db, "INSERT INTO t VALUES (?)", ["a"]))
    duplicate = error_text(await exec_sql(session, db, "INSERT INTO t VALUES (?)", ["a"]))
    assert "constraint_violation_exception" in duplicate and "UNIQUE" in duplicate, duplicate

    syntax = error_text(await exec_sql(session, db, "CREAT TABLE u (x)"))
    assert "sql_exception" in syntax and "syntax" in syntax, syntax

    pong = await session.call_tool("ping", {})
    assert pong.isError is False and pong.content[0].text == "pong", pong
    print("db refusals ok ->", db)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC4 ---")
        await test_db_ac4_refusals_are_distinct(session)
        print("ok: db/AC4")


if __name__ == "__main__":
    asyncio.run(run())
