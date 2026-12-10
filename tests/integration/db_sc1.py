"""Deployed-server e2e for db/AC1 (쓴 행을 그대로 읽는다).

검증 시나리오: test-db.md#시나리오 1
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _db import database_for, exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac1_round_trip(session) -> None:
    """AC: db/AC1 — db_exec creates the database and rows; db_query reads them back as written."""
    db = database_for("ac1")

    created = structured(await exec_sql(
        session, db,
        "CREATE TABLE note (id INTEGER PRIMARY KEY, title TEXT NOT NULL, score REAL, meta TEXT);"
        " CREATE INDEX note_score ON note(score);",
    ))
    assert created["database"] == db, created

    inserted = structured(await exec_sql(
        session, db,
        "INSERT INTO note (title, score, meta) VALUES (?, ?, ?)",
        ["배포 메모", 1.5, {"tags": ["ci"]}],
    ))
    assert inserted["rows_affected"] == 1 and inserted["last_insert_rowid"] == 1, inserted

    got = structured(await query_sql(
        session, db,
        "SELECT id, title, score, json_extract(meta, '$.tags[0]') AS tag FROM note WHERE title = ?1",
        ["배포 메모"],
    ))
    assert got["columns"] == ["id", "title", "score", "tag"], got
    assert got["rows"] == [[1, "배포 메모", 1.5, "ci"]], got
    assert got["row_count"] == 1 and got["truncated"] is False, got
    print("db round trip ok ->", db)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC1 ---")
        await test_db_ac1_round_trip(session)
        print("ok: db/AC1")


if __name__ == "__main__":
    asyncio.run(run())
