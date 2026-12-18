"""pocket_aide_chat_diagnostics_get: 기록이 없으면 빈 목록으로 온다 (e2e).

검증 시나리오: test-pocket-aide-chat-diagnostics.md#시나리오 2
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from mcp import ClientSession

from _helpers import base_url, open_session, wait_for_healthz

TOOL = "pocket_aide_chat_diagnostics_get"


async def test_pocket_aide_chat_diagnostics_sc2_empty_buffer(
    session: ClientSession,
) -> None:
    result = await session.call_tool(TOOL, {})
    assert result.isError is False, result
    assert result.structuredContent is not None, result
    payload = result.structuredContent
    assert "events" in payload, payload
    assert "count" in payload, payload
    assert payload["events"] == [], payload
    assert payload["count"] == 0, payload


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(url) as session:
        print("--- empty buffer (test-pocket-aide-chat-diagnostics.md#시나리오 2) ---")
        await test_pocket_aide_chat_diagnostics_sc2_empty_buffer(session)
        print("empty buffer ok: events=[] count=0")


if __name__ == "__main__":
    asyncio.run(run())
