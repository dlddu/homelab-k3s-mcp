"""Deployed-server e2e for db/AC7 (docstore 접근 — 클러스터 내부 HTTP, 자격증명 없음).

검증 시나리오: test-db.md#시나리오 7
실행 대상: primary
추가 인자: trace
병렬 레인: aws

도구 응답은 접근 경로를 구분하지 못하므로 http-trace 프록시의 기록을 읽는다
(opensearch_* 의 접근 시나리오와 같은 이유).
"""

from __future__ import annotations

import asyncio

from _db import database_for, exec_sql, query_sql, structured
from _helpers import base_url, fetch_trace, open_session, trace_url, wait_for_healthz
from _opensearch import assert_unsigned_docstore_access


async def test_db_ac7_unsigned_docstore_access(session, trace) -> None:
    """AC: db/AC7 — both tools reach docstore's /_db API through OPENSEARCH_ENDPOINT with no credential."""
    db = database_for("ac7")
    structured(await exec_sql(session, db, "CREATE TABLE t (x)"))
    structured(await query_sql(session, db, "SELECT x FROM t"))

    records = fetch_trace(trace)
    for op in ("_exec", "_query"):
        record = assert_unsigned_docstore_access(records, method="POST", path=f"/_db/{db}/{op}")
        print("db unsigned docstore access ok ->", f"POST {record['path']}")


async def run() -> None:
    url = base_url()
    trace = trace_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC7 ---")
        await test_db_ac7_unsigned_docstore_access(session, trace)
        print("ok: db/AC7")


if __name__ == "__main__":
    asyncio.run(run())
