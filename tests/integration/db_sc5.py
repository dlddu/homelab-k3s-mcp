"""Deployed-server e2e for db/AC5 (큰 결과는 잘리고 그렇다고 말한다).

검증 시나리오: test-db.md#시나리오 5
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _db import database_for, exec_sql, query_sql, structured
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac5_truncation_is_reported(session) -> None:
    """AC: db/AC5 — rows stop at max_rows and truncated says more were left."""
    db = database_for("ac5")
    structured(await exec_sql(
        session, db,
        "CREATE TABLE t AS WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 30) SELECT x FROM c",
    ))

    cut = structured(await query_sql(session, db, "SELECT x FROM t ORDER BY x", max_rows=10))
    assert cut["row_count"] == 10 and cut["truncated"] is True, cut
    assert cut["rows"][0] == [1] and cut["rows"][-1] == [10], cut

    whole = structured(await query_sql(session, db, "SELECT x FROM t", max_rows=30))
    assert whole["row_count"] == 30 and whole["truncated"] is False, whole
    print("db truncation ok ->", db)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC5 ---")
        await test_db_ac5_truncation_is_reported(session)
        print("ok: db/AC5")


if __name__ == "__main__":
    asyncio.run(run())
