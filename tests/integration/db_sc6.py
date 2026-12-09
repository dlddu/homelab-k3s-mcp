"""Deployed-server e2e for db/AC6 (도구 표기).

검증 시나리오: test-db.md#시나리오 6
실행 대상: primary
병렬 레인: aws
"""

from __future__ import annotations

import asyncio

from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac6_annotations(session) -> None:
    """AC: db/AC6 — db_query is advertised read-only, db_exec destructive and not idempotent."""
    tools = {t.name: t for t in (await session.list_tools()).tools}
    query, execute = tools["db_query"], tools["db_exec"]

    assert query.annotations.readOnlyHint is True, query.annotations
    assert query.annotations.idempotentHint is True, query.annotations
    assert execute.annotations.readOnlyHint is False, execute.annotations
    assert execute.annotations.destructiveHint is True, execute.annotations
    assert execute.annotations.idempotentHint is False, execute.annotations
    for tool in (query, execute):
        assert tool.inputSchema["required"] == ["database", "sql"], tool.inputSchema
    assert "max_rows" in query.inputSchema["properties"], query.inputSchema
    assert "max_rows" not in execute.inputSchema["properties"], execute.inputSchema
    print("db tool annotations ok")


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url) as session:
        print("--- db/AC6 ---")
        await test_db_ac6_annotations(session)
        print("ok: db/AC6")


if __name__ == "__main__":
    asyncio.run(run())
