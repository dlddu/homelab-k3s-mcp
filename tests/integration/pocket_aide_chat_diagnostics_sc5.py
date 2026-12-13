"""PocketAide 미설정이면 이유를 말하며 거부한다 — 아무 일도 없었다로 읽히지 않는다.

검증 시나리오: test-pocket-aide-chat-diagnostics.md#시나리오 5
실행 대상: auth-variant

APPROVAL_GATE_URL 이 비어 있는 배포(auth-fixture.yaml 의 auth-variant)에서는 이
도구가 상대 PocketAide 에 닿지 않고, 그 이유를 말하며 거부한다. 사유 문구는
pocket-aide 가 스스로 쓰는 정확한 문자열("pocket-aide unavailable: PocketAide is
not configured (APPROVAL_GATE_URL)")이고, 그 뒤에도 서버는 살아 있다 — 같은 세션의
ping 이 여전히 pong 이다.
"""

from __future__ import annotations

import asyncio

from mcp import ClientSession

from _auth_variant import API_KEY, POCKET_AIDE_REFUSAL, assert_unavailable_refusal
from _helpers import base_url, open_session, wait_for_healthz

TOOL = "pocket_aide_chat_diagnostics_get"


async def test_pocket_aide_chat_diagnostics_sc5_unconfigured_refusal(
    session: ClientSession,
) -> None:
    await assert_unavailable_refusal(session, TOOL, {}, POCKET_AIDE_REFUSAL)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(
        url, headers={"Authorization": f"Bearer {API_KEY}"}
    ) as session:
        print("--- 미설정 graceful 거부 (시나리오 5) ---")
        await test_pocket_aide_chat_diagnostics_sc5_unconfigured_refusal(session)
        print("refusal ok: pocket_aide_chat_diagnostics_get")


if __name__ == "__main__":
    asyncio.run(run())
