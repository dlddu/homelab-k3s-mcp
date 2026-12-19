"""session_tool_approvals 표면: 두 도구가 광고하는 표기를 그대로 읽는다 (e2e).

검증 시나리오: test-session-tool-approvals.md#시나리오 6
실행 대상: primary

"조회"와 "결정"은 표기 자체가 다르다 — 읽는 도구는(readOnlyHint·idempotentHint) 파괴적이지
않고, 결정하는 도구는(readOnlyHint=false · destructiveHint · idempotentHint=false) 파괴적이다.
이 파일은 그 구분을 **광고된 표면에서** 읽는다 — 도구를 부르지 않으므로 어느 배포의
제어면에도 닿지 않고, 결정이 실제로 무엇을 고치는지(파괴적이지 않은 게이트의 잔여물인지)
를 관측하는 대신 **표기 자체가 규칙과 맞는지**만 본다.

선례: `platform_auth_safety_sc6.py` 는 배포의 상태 표기를, `_helpers.assert_destructive_annotation`
은 살아 있는 서버의 `tools/list` 에서 파괴적 표기를 읽는다.
"""

from __future__ import annotations

import asyncio

from _helpers import base_url, open_session, wait_for_healthz

READ_TOOL = "session_tool_approvals"
DECIDE_TOOL = "session_tool_approval_decide"


async def test_session_tool_approvals_sc6_surface(session) -> None:
    """AC: session-tool-approvals/AC6 — 표면의 표기"""
    tools = await session.list_tools()
    by_name = {tool.name: tool for tool in tools.tools}

    for name in (READ_TOOL, DECIDE_TOOL):
        assert name in by_name, f"{name} 이 tools/list 에 없다: {sorted(by_name)}"
        assert by_name[name].annotations is not None, f"{name} 이 annotations 를 광고하지 않는다"

    read = by_name[READ_TOOL].annotations
    assert read.readOnlyHint is True, f"{READ_TOOL} readOnlyHint = {read.readOnlyHint!r}"
    assert read.idempotentHint is True, f"{READ_TOOL} idempotentHint = {read.idempotentHint!r}"

    decide = by_name[DECIDE_TOOL].annotations
    assert decide.readOnlyHint is False, f"{DECIDE_TOOL} readOnlyHint = {decide.readOnlyHint!r}"
    assert decide.destructiveHint is True, f"{DECIDE_TOOL} destructiveHint = {decide.destructiveHint!r}"
    assert decide.idempotentHint is False, f"{DECIDE_TOOL} idempotentHint = {decide.idempotentHint!r}"


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(url) as session:
        print("--- tool surface (AC: session-tool-approvals/AC6) ---")
        await test_session_tool_approvals_sc6_surface(session)
        print("surface ok")


if __name__ == "__main__":
    asyncio.run(run())
