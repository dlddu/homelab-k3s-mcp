"""docstore-tenancy: 배정 없는 신원은 거부된다 (e2e).

검증 시나리오: test-docstore-tenancy.md#시나리오 2
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _helpers import open_session, wait_for_healthz
from _tenancy import KEY_UNASSIGNED, auth, change, identity_of, page, variant_urls

CALLS = {
    "opensearch_search": {"query": "*"},
    "opensearch_document_put": {"index": "notes", "document": {}},
    "opensearch_document_delete": {"index": "notes", "id": "1"},
    "db_query": {"database": "ledger", "sql": "SELECT 1"},
    "db_exec": {"database": "ledger", "sql": "CREATE TABLE t (v)"},
}

async def test_docstore_tenancy_ac2_unassigned_is_refused(url, admin) -> None:
    """AC: docstore-tenancy/AC2 — every tool refuses, the identity shows up as waiting, other tools keep working."""
    identity = identity_of(KEY_UNASSIGNED)
    change(admin, "/identities/delete", identity=identity)
    assert identity not in page(admin)
    async with open_session(url, headers=auth(KEY_UNASSIGNED)) as session:
        for tool, arguments in CALLS.items():
            result = await session.call_tool(tool, arguments)
            assert result.isError is True, f"{tool} answered an unassigned caller: {result}"
            assert f"tenant not assigned: caller {identity}" in result.content[0].text, result
        assert (await session.call_tool("ping", {})).isError is False
    listed = page(admin)
    assert identity in listed and f"거부 {len(CALLS)}회" in listed, listed


async def run() -> None:
    with variant_urls() as (url, admin):
        wait_for_healthz(url)
        print("--- docstore-tenancy/AC2 ---")
        await test_docstore_tenancy_ac2_unassigned_is_refused(url, admin)
        print("ok: docstore-tenancy/AC2")


if __name__ == "__main__":
    asyncio.run(run())
