"""db_query·db_exec: OPENSEARCH_ENDPOINT 미설정 시 graceful 거부 (e2e).

검증 시나리오: test-db.md#시나리오 8
실행 대상: auth-variant
"""

from __future__ import annotations

import asyncio

from _auth_variant import API_KEY, OPENSEARCH_REFUSAL, assert_unavailable_refusal
from _helpers import base_url, open_session, wait_for_healthz


async def test_db_ac8_unconfigured_refusal(session) -> None:
    """AC: db/AC8 — with no backend configured both tools answer the unavailable error and the server keeps serving."""
    for tool in ("db_query", "db_exec"):
        await assert_unavailable_refusal(
            session, tool, {"database": "no-config-probe", "sql": "SELECT 1"}, OPENSEARCH_REFUSAL
        )


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    async with open_session(url, headers={"Authorization": f"Bearer {API_KEY}"}) as session:
        print("--- unconfigured graceful refusal (AC: db/AC8) ---")
        await test_db_ac8_unconfigured_refusal(session)
        print("refusal ok: db/AC8")


if __name__ == "__main__":
    asyncio.run(run())
