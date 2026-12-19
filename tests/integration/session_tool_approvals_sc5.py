"""session_tool_approvals · session_tool_approval_decide: 미설정 시 두 도구가 거부한다 (e2e).

검증 시나리오: test-session-tool-approvals.md#시나리오 5
실행 대상: auth-variant

``SESSION_PLATFORM_ENDPOINT`` 는 이 변형이 붙이지 않은 끝점이다 — 레포에서 그것을 설정하는
곳은 기본 배포(`k8s/deployment.yaml`) 하나뿐이고 이 변형은 그 배포를 쓰지 않는다. 그래서
이 배포가 아니면 이 시나리오의 전제(미설정)는 성립하지 않는다.

두 도구는 같은 ``Unavailable`` 서비스를 공유한다 — 설정을 확인하는 문구를 한 도구에서
만 보고 다른 도구로 넘어가면 "다른 도구는 계속 동작한다"를 증명하지 못한다. 그래서 두
도구를 **각각** 확인하고, 마지막에 `ping` 이 여전히 ``pong`` 이라 서버와 다른 도구가 멀쩡
하다는 것도 함께 본다(`_auth_variant.assert_unavailable_refusal` 가 그 대조군을 함께
확인한다).

선례: `session_list_sc3.py` · `session_read_sc4.py` · `session_write_sc5.py` — 모두 이 좌석이
"미설정 graceful 거부"의 자리다.
"""

from __future__ import annotations

import asyncio

from _auth_variant import (
    API_KEY,
    SESSION_PLATFORM_REFUSAL,
    assert_unavailable_refusal,
)
from _helpers import base_url, open_session, wait_for_healthz

# 이 배포에는 제어면이 없다 — 그래서 이 id 는 아무 세션도 가리키지 않는다. 거절이
# "대상 조회"보다 먼저 와야 하므로, 실재하지 않는 id 를 일부러 쓴다.
UNRESOLVABLE_SESSION_ID = "e2e-tool-approvals-sc5-unconfigured"

# 결정 도구는 다섯 칸이 모두 있어야 서비스 계층에 닿는다 — 이 호출은 인자 단계에서
# 떨어지지 않도록 온전히 채운다(무관한 인수 오류로 거절 사유를 흐리지 않기 위함).
COMPLETE_DECISION = {
    "id": UNRESOLVABLE_SESSION_ID,
    "approvalId": "ap_0123456789abcdef",
    "decision": "approve",
    "argsHash": "e2e-sc5-args-hash",
    "epoch": "e2e-sc5-epoch",
}


async def test_session_tool_approvals_sc5_unconfigured_refusal(session) -> None:
    """AC: session-tool-approvals/AC5"""
    await assert_unavailable_refusal(
        session,
        "session_tool_approvals",
        {"id": UNRESOLVABLE_SESSION_ID},
        SESSION_PLATFORM_REFUSAL,
    )
    await assert_unavailable_refusal(
        session,
        "session_tool_approval_decide",
        dict(COMPLETE_DECISION),
        SESSION_PLATFORM_REFUSAL,
    )


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(
        url, headers={"Authorization": f"Bearer {API_KEY}"}
    ) as session:
        print("--- unconfigured graceful refusal (AC: session-tool-approvals/AC5) ---")
        await test_session_tool_approvals_sc5_unconfigured_refusal(session)
        print("refusal ok: session-tool-approvals/AC5")


if __name__ == "__main__":
    asyncio.run(run())
