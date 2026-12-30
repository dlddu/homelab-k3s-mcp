"""Deployed-server e2e for session-create/AC7 (늦는 생성은 「준비 중」으로 답하고 제어면 요청은 이어진다).

검증 시나리오: test-session-create.md#시나리오 7
실행 대상: primary

관측은 둘이다 — **도구가 먼저 답한 뒤에도 제어면 요청이 살아 있는가**와 **그 요청이 결국
어떻게 끝났는가**. 그래서 이 파일은 자기가 포트포워드로 여는 상대 배포(대기 상한 1초짜리
변형 `tests/k8s/kind/session-wait-variant.yaml`)를 상대로 일어난다: 주 배포의 20초 상한으로는
「준비 중」 답을 볼 수 없다 — 상한이 만드는 것이 곧 이 시나리오의 대상이다.

배치는 세 단계다. ⑴ 변형 배포가 살아 있고, ⑵ 그 배포의 세션 목록에 이 생성의 이름이
`starting` 으로 걸려 있다, ⑶ 호출자가 떠나도 그 생성은 `created`/`failed` 로 끝난다.

정리는 도구가 아니라 제어면에 직접 한다 — 삭제를 도구로 하면 이 파일의 실패가 다른 도구의
결함으로 읽힐 수 있다.
"""

from __future__ import annotations

import asyncio
import time

import httpx

from _helpers import base_url, open_session, port_forward, wait_for_healthz
from _session_platform import (
    SESSIONS_PATH,
    control_plane,
    delete_and_reclaim,
)

#: 대기 상한이 1초인 변형 배포. 같은 네임스페이스의 주 배포와 이름이 달라 포트포워드가
#: 이 배포의 파드에만 닿는다.
VARIANT_NAMESPACE = "homelab-k3s-mcp"
VARIANT_SERVICE = "homelab-k3s-mcp-session-wait"
#: 필요한 순간에만 여는 로컬 포트. `ci.yml` 의 그룹 포워드(8080·8088·8089·8090)와
#: `platform_auth_safety_sc2.py` 의 18080 · `platform_auth_safety_sc8.py` 의 18081·18082 를 피한다.
VARIANT_LOCAL_PORT = 18090

#: 늦는 생성의 이름 — 세션 이름은 정규화되므로 공백 없는 이름을 쓴다.
PENDING_NAME = "e2e-create-sc7-pending"
#: 상한 안에 끝나는 생성의 이름 — 주 배포(20초 상한)를 상대로 부른다.
QUICK_NAME = "e2e-create-sc7-quick"


def _pending_entries(result) -> list[dict]:
    """session_list 의 pendingCreates 목록 — 비어 있으면 필드가 아예 없다."""
    content = result.structuredContent or {}
    return list(content.get("pendingCreates") or [])


def _entry_for(entries: list[dict], name: str) -> dict | None:
    for entry in entries:
        if entry.get("name") == name:
            return entry
    return None


async def _wait_for_pending_entry(url: str, name: str, timeout: float = 60.0) -> dict:
    """The pending create shows up in session_list as `starting`."""
    deadline = time.monotonic() + timeout
    seen: list[dict] = []
    async with open_session(url) as session:
        while time.monotonic() < deadline:
            result = await session.call_tool("session_list", {})
            seen = _pending_entries(result)
            entry = _entry_for(seen, name)
            if entry is not None:
                print("pendingCreates entry:", entry)
                return entry
            await asyncio.sleep(1.0)
    raise AssertionError(
        f"{name} never appeared in pendingCreates within {timeout:.0f}s: {seen}"
    )


async def _wait_for_outcome(url: str, name: str, timeout: float = 180.0) -> dict:
    """The pending create reaches `created` (with a session id) or `failed` (with an error)."""
    deadline = time.monotonic() + timeout
    last: list[dict] = []
    async with open_session(url) as session:
        while time.monotonic() < deadline:
            result = await session.call_tool("session_list", {})
            last = _pending_entries(result)
            entry = _entry_for(last, name)
            if entry is not None and entry.get("state") in ("created", "failed"):
                return entry
            await asyncio.sleep(1.0)
    raise AssertionError(
        f"{name} never reached created/failed within {timeout:.0f}s: {last}"
    )


async def test_session_create_sc7_answers_pending_before_the_cap(url: str) -> None:
    """(a) The cap is shorter than the create, so the tool answers `pending`."""
    async with open_session(url) as session:
        result = await session.call_tool("session_create", {"name": PENDING_NAME})
    assert result.isError is False, result
    content = result.structuredContent or {}
    assert content.get("pending") is True, content
    started = content.get("session") or {}
    assert started.get("state") == "starting", content
    assert started.get("name") == PENDING_NAME, content
    message = content.get("message") or ""
    assert "session_list" in message, message
    assert PENDING_NAME in message, message
    print("pending answer ok:", started.get("id"), "->", message)


async def test_session_create_sc7_the_pending_create_is_listed(url: str) -> None:
    """(e-1) Right after the answer, session_list reports the create as `starting`."""
    entry = await _wait_for_pending_entry(url, PENDING_NAME)
    assert entry.get("state") == "starting", entry
    assert entry.get("workloadType"), entry


async def test_session_create_sc7_the_control_plane_request_survives_the_caller(
    url: str,
) -> None:
    """(b)(c)(e-2) The caller is gone right after the answer; the create still ends.

    The pending answer already told the caller everything it gets, so the caller's
    session is dropped between the two reads on purpose. The create must NOT be
    cancelled with it: the next read has to find the same name reaching `created`
    or `failed`.
    """
    entry = await _wait_for_outcome(url, PENDING_NAME)
    state = entry.get("state")
    if state == "created":
        assert entry.get("id"), entry
        print("the create completed after the answer:", entry.get("id"))
    else:
        assert entry.get("error"), entry
        print("the create failed after the answer:", entry.get("error"))


async def test_session_create_sc7_a_create_inside_the_cap_is_not_pending(url: str) -> None:
    """(d) The primary deployment's 20s cap answers with the session itself."""
    async with open_session(url) as session:
        result = await session.call_tool("session_create", {"name": QUICK_NAME})
    assert result.isError is False, result
    content = result.structuredContent or {}
    assert "pending" not in content, content
    created = content.get("session") or {}
    assert created.get("state") == "active", content
    assert created.get("name") == QUICK_NAME, content
    print("create inside the cap ok:", created.get("id"))


async def test_session_create_sc7_cleanup() -> None:
    """The names this file used must not stay behind in the harness."""
    with control_plane() as cp_url:
        listing = httpx.get(f"{cp_url}{SESSIONS_PATH}", timeout=30.0)
        listing.raise_for_status()
        for leftover in listing.json().get("sessions") or []:
            if leftover.get("name") in (PENDING_NAME, QUICK_NAME):
                delete_and_reclaim(cp_url, leftover)
    print("cleanup ok")


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)
    with port_forward(
        VARIANT_NAMESPACE,
        VARIANT_SERVICE,
        80,
        VARIANT_LOCAL_PORT,
        "/healthz",
    ) as variant_url:
        wait_for_healthz(variant_url)
        await test_session_create_sc7_answers_pending_before_the_cap(variant_url)
        await test_session_create_sc7_the_pending_create_is_listed(variant_url)
    # The caller is gone here — the create must survive it.
    with port_forward(
        VARIANT_NAMESPACE,
        VARIANT_SERVICE,
        80,
        VARIANT_LOCAL_PORT,
        "/healthz",
    ) as variant_url:
        await test_session_create_sc7_the_control_plane_request_survives_the_caller(
            variant_url
        )
    await test_session_create_sc7_a_create_inside_the_cap_is_not_pending(url)
    await test_session_create_sc7_cleanup()


if __name__ == "__main__":
    asyncio.run(run())
