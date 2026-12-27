"""docstore-tenancy: 테넌트마다 데이터가 따로다 (e2e).

검증 시나리오: test-docstore-tenancy.md#시나리오 1
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _db import error_text, exec_sql, query_sql, structured
from _helpers import open_session, wait_for_healthz
from _opensearch import put_doc, search
from _tenancy import KEY_A, KEY_B, assign_two_tenants, auth, variant_urls

async def test_docstore_tenancy_ac1_data_is_separate(url, admin) -> None:
    """AC: docstore-tenancy/AC1 — the same index, id and database name are different things in two tenants."""
    assign_two_tenants(admin)
    async with open_session(url, headers=auth(KEY_A)) as a, open_session(url, headers=auth(KEY_B)) as b:
        await put_doc(a, "notes", {"title": "from a"}, doc_id="1")
        assert (await search(b, "*"))["total"] == 0
        assert (await put_doc(b, "notes", {"title": "from b"}, doc_id="1"))["result"] == "created"
        for session, title in ((a, "from a"), (b, "from b")):
            hits = (await search(session, "*"))["hits"]
            assert [h["source"]["title"] for h in hits] == [title], hits

        structured(await exec_sql(a, "ledger", "CREATE TABLE t (v); INSERT INTO t VALUES ('a')"))
        refused = error_text(await query_sql(b, "ledger", "SELECT v FROM t"))
        assert "database_not_found_exception" in refused, refused


async def run() -> None:
    with variant_urls() as (url, admin):
        wait_for_healthz(url)
        print("--- docstore-tenancy/AC1 ---")
        await test_docstore_tenancy_ac1_data_is_separate(url, admin)
        print("ok: docstore-tenancy/AC1")


if __name__ == "__main__":
    asyncio.run(run())
