"""Deployed-server e2e for session-github-credentials-install/AC3 (거부 응답의 구분 전달 — 없는 세션).

검증 시나리오: test-session-github-credentials-install.md#시나리오 3
실행 대상: primary
병렬 레인: session
"""

from __future__ import annotations

import asyncio

from _helpers import base_url, open_session, wait_for_healthz

ABSENT_SESSION_ID = "e2e-github-credentials-sc3-absent"


async def test_session_github_credentials_install_sc3_absent_is_not_found(session) -> None:
    result = await session.call_tool(
        "session_github_credentials_install",
        {"id": ABSENT_SESSION_ID, "permissions": {"contents": "read"}},
    )
    assert result.isError is True, result
    text = result.content[0].text
    assert "not found" in text, text
    assert ABSENT_SESSION_ID in text, text
    assert "retry" not in text, f"a missing session must not invite a retry: {text}"
    assert "unavailable" not in text, text
    assert "ghs_" not in text, text

    survivor = await session.call_tool("ping", {})
    assert survivor.isError is False and survivor.content[0].text == "pong", survivor
    print("not found ok:", text)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    async with open_session(url) as session:
        print("--- session-github-credentials-install/시나리오 3 ---")
        await test_session_github_credentials_install_sc3_absent_is_not_found(session)
        print("ok: test-session-github-credentials-install.md#시나리오 3")


if __name__ == "__main__":
    asyncio.run(run())
