"""session_tool_approval_decide: 결속을 적지 않은 결정은 제어면에 닿지 않는다 (e2e).

검증 시나리오: test-session-tool-approvals.md#시나리오 3
실행 대상: auth-variant

결정은 다섯 칸(``id``·``approvalId``·``decision``·``argsHash``·``epoch``)을 모두
이어야 그 호출이 읽은 대상에 묶인다. 한 칸이라도 빠지거나 ``decision`` 이
``approve``/``deny`` 가 아니거나 ``epoch`` 가 문자열이 아니면 서버는 **서비스를
만지기 전에** ``-32602`` 인자 오류로 거절한다 — 절반만 적힌 결정이 "지금 기다리는
무엇이든"에 적용되어서는 안 되기 때문이다.

"제어면 요청 0건"은 이 배포에서 확인한다: ``auth-variant`` 는 ``SESSION_PLATFORM_ENDPOINT``
가 붙어 있지 않아 **제어면이 아예 없다**. 그래서 인자가 온전한 호출은 「세션 플랫폼
미설정」 거절로 끝나야 하고, 결손된 호출은 그와 다른 ``-32602`` 로 끝나야 한다 — 둘의
차이가 곧 "서비스 계층에 닿지 않았다"의 증거다(통제군).

스키마 표기도 함께 본다 — 결속 다섯 칸이 ``required`` 이고 ``note`` 만 선택이며
``decision`` 의 열거가 ``approve``/``deny`` 인지(도구 계층만으로 확인된다).

선례: `approval_gate_sc12.py` 의 ``-32602`` 단정(``McpError`` 의 ``error.code``),
`session_write_sc5.py` 의 auth-variant 좌석.
"""

from __future__ import annotations

import asyncio

from mcp.shared.exceptions import McpError

from _auth_variant import (
    API_KEY,
    SESSION_PLATFORM_REFUSAL,
    assert_unavailable_refusal,
)
from _helpers import base_url, open_session, wait_for_healthz

DECIDE_TOOL = "session_tool_approval_decide"

COMPLETE = {
    "id": "e2e-tool-approvals-sc3-session",
    "approvalId": "ap_0123456789abcdef",
    "decision": "approve",
    "argsHash": "e2e-sc3-args-hash",
    "epoch": "e2e-sc3-epoch",
}

REQUIRED_FIELDS = ("id", "approvalId", "decision", "argsHash", "epoch")


async def _refused_with_invalid_arguments(session, arguments: dict, label: str) -> None:
    """``-32602`` 인자 오류여야 한다 — 성공으로 돌아오면 안 된다."""
    try:
        result = await session.call_tool(DECIDE_TOOL, arguments)
    except McpError as exc:
        assert exc.error.code == -32602, (
            f"{label}: 거부 코드가 -32602 가 아니다: {exc.error}"
        )
        assert exc.error.message, f"{label}: 거부 메시지가 비어 있다"
        return
    raise AssertionError(f"{label}: 인자 오류가 아니라 성공으로 돌아왔다: {result}")


async def test_session_tool_approvals_sc3_unbound_decision_refused(session) -> None:
    """AC: session-tool-approvals/AC3 — 결속 없는 결정은 제어면에 닿지 않는다"""
    for field in REQUIRED_FIELDS:
        partial = {k: v for k, v in COMPLETE.items() if k != field}
        await _refused_with_invalid_arguments(session, partial, f"{field} 누락")

    await _refused_with_invalid_arguments(
        session, dict(COMPLETE, decision="allow"), "decision=allow"
    )
    await _refused_with_invalid_arguments(session, dict(COMPLETE, epoch=7), "epoch=7")


async def test_session_tool_approvals_sc3_schema_surface(session) -> None:
    """AC: session-tool-approvals/AC3 — 결속 다섯 칸과 결정 열거의 표기"""
    tools = await session.list_tools()
    by_name = {tool.name: tool for tool in tools.tools}
    assert DECIDE_TOOL in by_name, f"{DECIDE_TOOL} 이 tools/list 에 없다: {sorted(by_name)}"
    schema = by_name[DECIDE_TOOL].inputSchema
    required = schema.get("required", [])
    assert required == ["id", "approvalId", "decision", "argsHash", "epoch"], (
        f"required = {required!r}"
    )
    properties = schema.get("properties", {})
    assert "note" in properties, f"note 가 schema 에 없다: {sorted(properties)}"
    assert "note" not in required, f"note 가 필수로 되어 있다: {required!r}"
    assert properties["decision"].get("enum") == ["approve", "deny"], (
        f"decision enum = {properties['decision'].get('enum')!r}"
    )


async def test_session_tool_approvals_sc3_control_plane_untouched(session) -> None:
    """AC: session-tool-approvals/AC3 — 통제군: 온전한 호출은 미설정 거절로 끝난다"""
    await assert_unavailable_refusal(
        session, DECIDE_TOOL, dict(COMPLETE), SESSION_PLATFORM_REFUSAL
    )


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(
        url, headers={"Authorization": f"Bearer {API_KEY}"}
    ) as session:
        print("--- unbound decision (AC: session-tool-approvals/AC3) ---")
        await test_session_tool_approvals_sc3_unbound_decision_refused(session)
        await test_session_tool_approvals_sc3_schema_surface(session)
        await test_session_tool_approvals_sc3_control_plane_untouched(session)
        print("refusal ok: session-tool-approvals/AC3")


if __name__ == "__main__":
    asyncio.run(run())
