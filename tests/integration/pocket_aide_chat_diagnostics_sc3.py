"""pocket_aide_chat_diagnostics_get: 남의 기록·다른 세션·임의 로그를 고를 수 없다 (e2e).

검증 시나리오: test-pocket-aide-chat-diagnostics.md#시나리오 3
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from mcp import ClientSession
from mcp.shared.exceptions import McpError

from _helpers import base_url, open_session, wait_for_healthz

TOOL = "pocket_aide_chat_diagnostics_get"

REJECTED = [
    ("user", {"user": "bob"}),
    ("userId", {"userId": 2}),
    ("session", {"session": "other-session"}),
    ("path", {"path": "/var/log/pocket-aide.log"}),
    ("limit", {"limit": 500}),
]


async def refused(session: ClientSession, arguments: dict) -> str:
    try:
        result = await session.call_tool(TOOL, arguments)
    except McpError as exc:
        assert exc.error.code == -32602, exc.error
        return exc.error.message
    assert result.isError is True, f"call did not refuse: {result}"
    assert result.content, result
    block = result.content[0]
    assert block.type == "text", block
    return block.text


async def test_pocket_aide_chat_diagnostics_sc3_takes_no_arguments(
    session: ClientSession,
) -> None:
    for label, arguments in REJECTED:
        message = await refused(session, arguments)
        assert "takes no arguments" in message, f"{label}: refusal = {message!r}"

    result = await session.call_tool(TOOL, {})
    assert result.isError is False, result
    assert result.structuredContent is not None, result

    listed = await session.list_tools()
    tool = next(t for t in listed.tools if t.name == TOOL)
    schema = tool.inputSchema
    assert schema.get("properties") == {}, schema
    assert schema.get("additionalProperties") is False, schema
    description = tool.description or ""
    assert "no other person's or session's events can be asked for" in description, description
    assert "not a general log reader" in description, description


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(url) as session:
        print("--- takes no arguments (test-pocket-aide-chat-diagnostics.md#시나리오 3) ---")
        await test_pocket_aide_chat_diagnostics_sc3_takes_no_arguments(session)
        print("argument refusal ok: 5건 거부 · 정상 호출 1건 · 스키마 0 속성")


if __name__ == "__main__":
    asyncio.run(run())
