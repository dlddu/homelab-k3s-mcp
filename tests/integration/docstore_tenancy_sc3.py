"""docstore-tenancy: 배정을 바꾸면 다음 호출부터 적용된다 (e2e).

검증 시나리오: test-docstore-tenancy.md#시나리오 3
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _helpers import open_session, wait_for_healthz
from _opensearch import put_doc, search
from _tenancy import (
    KEY_A, TENANT_A, TENANT_B, assign_two_tenants, auth, change, identity_of, variant_urls,
)

async def test_docstore_tenancy_ac3_changes_apply_at_once(url, admin) -> None:
    """AC: docstore-tenancy/AC3 — reassigning and unassigning hold from the next call on an open session."""
    assign_two_tenants(admin)
    identity = identity_of(KEY_A)
    async with open_session(url, headers=auth(KEY_A)) as session:
        await put_doc(session, "moves", {"title": "stays in a"}, doc_id="1")
        change(admin, "/identities", identity=identity, tenant=TENANT_B)
        assert (await search(session, "stays"))["total"] == 0
        change(admin, "/identities", identity=identity, tenant="")
        assert (await session.call_tool("opensearch_search", {"query": "*"})).isError is True
        change(admin, "/identities", identity=identity, tenant=TENANT_A)
        assert (await search(session, "stays"))["total"] == 1


async def run() -> None:
    with variant_urls() as (url, admin):
        wait_for_healthz(url)
        print("--- docstore-tenancy/AC3 ---")
        await test_docstore_tenancy_ac3_changes_apply_at_once(url, admin)
        print("ok: docstore-tenancy/AC3")


if __name__ == "__main__":
    asyncio.run(run())
