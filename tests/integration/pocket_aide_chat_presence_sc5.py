"""pocket_aide_chat_presence_get: PocketAide 미설정 배포에서 graceful 거부 (e2e).

검증 시나리오: test-pocket-aide-chat-presence.md#시나리오 5
실행 대상: auth-variant

이 시나리오는 상대 PocketAide 의 **접속 상태 조회 경로**를 쓰지 않는다 — APPROVAL_GATE_URL
이 없으면 서버는 PocketAide 클라이언트를 아예 만들지 않아(main.go 의 buildPocketAideService
→ pocketaide.NewUnavailable("")) 상대에 요청이 나가지 않는다. 그래서 이 행은 픽스처 핀
(POCKET_AIDE_SHA)과 무관하게 닫히고, auth-variant 좌석(tests/k8s/kind/auth-fixture.yaml —
자격증명을 하나도 붙이지 않은 배포) 상대로 돈다.

단정은 두 가지다: 도구 호출이 unavailable 류 도구 에러로 **거부**되고(present 를 꾸며
내지 않는다), 그 직후 ping 이 pong 으로 붙어 서버와 다른 도구가 영향받지 않는다.
"""

from __future__ import annotations

import asyncio

from mcp import ClientSession

from _auth_variant import (
    API_KEY,
    POCKET_AIDE_REFUSAL,
    assert_unavailable_refusal,
)
from _helpers import base_url, open_session, wait_for_healthz


async def test_pocket_aide_chat_presence_sc5_unconfigured_refusal(
    session: ClientSession,
) -> None:
    await assert_unavailable_refusal(
        session,
        "pocket_aide_chat_presence_get",
        {},
        POCKET_AIDE_REFUSAL,
    )


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(
        url, headers={"Authorization": f"Bearer {API_KEY}"}
    ) as session:
        print("--- unconfigured graceful refusal (AC: pocket-aide-chat-presence/AC5) ---")
        await test_pocket_aide_chat_presence_sc5_unconfigured_refusal(session)
        print("refusal ok: pocket-aide-chat-presence/AC5")


if __name__ == "__main__":
    asyncio.run(run())
