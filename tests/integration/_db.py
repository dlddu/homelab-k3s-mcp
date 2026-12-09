"""db_query·db_exec e2e 의 공유 헬퍼 (매칭 단위가 아니다).

각 전용 파일은 자기 프로세스의 ``RUN_ID`` 로 자기 데이터베이스 ``ci-<case>-<RUN_ID>`` 를
쓴다 — 데이터베이스가 곧 파일이라 파일끼리 서로의 테이블을 보지 못하고, 따뜻한 픽스처에
대한 재실행도 묵은 테이블을 만나지 않는다. 백엔드는 opensearch_* 와 같은 실 docstore
픽스처다(tests/k8s/kind/docstore.yaml, http-trace 프록시 경유).
"""

from __future__ import annotations

from _opensearch import RUN_ID


def database_for(case: str) -> str:
    return f"ci-{case}-{RUN_ID}"


def structured(result):
    assert result.isError is False, result
    assert result.structuredContent is not None, result
    return result.structuredContent


def error_text(result) -> str:
    assert result.isError is True, result
    return result.content[0].text


async def exec_sql(session, database, sql, params=None):
    args = {"database": database, "sql": sql}
    if params is not None:
        args["params"] = params
    return await session.call_tool("db_exec", args)


async def query_sql(session, database, sql, params=None, max_rows=None):
    args = {"database": database, "sql": sql}
    if params is not None:
        args["params"] = params
    if max_rows is not None:
        args["max_rows"] = max_rows
    return await session.call_tool("db_query", args)
