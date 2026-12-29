"""Deployed-server e2e for session-create/AC8 (메모리 등급 옵션이 제어면에 그대로 실린다).

검증 시나리오: test-session-create.md#시나리오 8
실행 대상: primary
병렬 레인: session

관측은 세 겹이다 — 도구가 돌려준 세션, **제어면이 저장한 세션 레코드**, 그리고 그 레코드가
가리키는 파드의 메모리 request/limit. 첫째만 보면 「도구가 옵션을 받았다」까지만 증명하므로,
제어면이 실제로 등급을 적용했는지(파드 스펙)는 따로 본다.

이 픽스처가 배선하는 워크로드 타입은 shell 하나다 — claude-code 타입은 자격 증명 Secret 과
자격 프록시 사이드카가 필요해 이 하네스에서 뜨지 않는다(픽스처 머리말 참조). 그래서 메모리 등급은
배치 가능한 타입 위에서 관측하고, claude-code 경로의 본문 전달은 Go 단위
(TestCreateSessionSendsMemoryMultiplier)가 맡는다.

정리는 도구가 아니라 제어면에 직접 한다 — 삭제를 도구로 하면 이 파일의 실패가 다른 도구의 결함으로
읽힐 수 있다.
"""

from __future__ import annotations

import asyncio
import json
import re

import httpx
from mcp.shared.exceptions import McpError

from _helpers import base_url, open_session, wait_for_healthz
from _session_platform import (
    CREATE_TIMEOUT,
    SESSIONS_PATH,
    control_plane,
    delete_and_reclaim,
    kubectl,
    pod_names,
    sessions_from,
)

SESSION_NAME = "e2e create sc8"
SESSION_NAME_PLAIN = "e2e create sc8 plain"

#: 세션 파드의 기본 메모리 등급 — session-platform 의 워크로드 컨테이너 기본값
#: (k8s.WorkloadMemoryRequest · k8s.WorkloadMemoryLimit). 등급 N 이면 이 값의 N 배다.
BASE_REQUEST = "512Mi"
BASE_LIMIT = "1Gi"

_MEMORY_QUANTITY = re.compile(r"([0-9]+)([KMGT]i)?")
_MEMORY_UNIT_BYTES = {"Ki": 1024, "Mi": 1024**2, "Gi": 1024**3, "Ti": 1024**4}


def _memory_in_mib(value: str) -> int:
    """One memory quantity as whole Mi — 2Gi and 2048Mi are the same amount."""
    match = _MEMORY_QUANTITY.fullmatch(value.strip())
    assert match, f"unparsable memory quantity: {value!r}"
    number, unit = int(match.group(1)), match.group(2) or ""
    return number * _MEMORY_UNIT_BYTES.get(unit, 1) // (1024**2)


def _memory_mib_pairs(pairs: set[tuple[str, str]]) -> set[tuple[int, int]]:
    """The pod's (request, limit) pairs counted in Mi — the unit spelling does not matter."""
    return {(_memory_in_mib(request), _memory_in_mib(limit)) for request, limit in pairs}


def _stored_session(session_id: str) -> dict:
    """The control plane's own stored record for one session."""
    raw = kubectl(
        "get",
        "configmap",
        f"session-{session_id}",
        "-o",
        "jsonpath={.data.session}",
    )
    return json.loads(raw)


def _pod_memory_pairs(pod: str) -> set[tuple[str, str]]:
    """Every container's (memory request, memory limit) in the session pod."""
    spec = json.loads(kubectl("get", "pod", pod, "-o", "json"))
    pairs = set()
    for container in spec["spec"]["containers"]:
        resources = container.get("resources") or {}
        requests = (resources.get("requests") or {}).get("memory", "")
        limits = (resources.get("limits") or {}).get("memory", "")
        pairs.add((requests, limits))
    return pairs


async def _snapshot(session) -> tuple[set[str], set[str]]:
    listed = sessions_from(await session.call_tool("session_list", {}))
    return {s["id"] for s in listed}, pod_names()


async def test_session_create_sc8_passes_the_memory_tier(session) -> dict:
    result = await session.call_tool(
        "session_create", {"name": SESSION_NAME, "memoryMultiplier": 4}
    )
    assert result.isError is False, result
    created = result.structuredContent["session"]
    assert created["name"] == SESSION_NAME, created
    assert created["memoryMultiplier"] == 4, created
    assert created.get("pod"), f"an active session must name its pod: {created}"
    assert created["pod"] in pod_names(), (
        f"pod {created['pod']} does not exist when session_create returned"
    )
    print("create ok:", created["id"], "pod", created["pod"], "tier 4")
    return created


async def test_session_create_sc8_the_control_plane_stored_the_tier(
    session, session_id: str, pod: str
) -> None:
    stored = _stored_session(session_id)
    assert stored.get("memoryMultiplier") == 4, stored
    pairs = _pod_memory_pairs(pod)
    scaled = (4 * _memory_in_mib(BASE_REQUEST), 4 * _memory_in_mib(BASE_LIMIT))
    assert scaled in _memory_mib_pairs(pairs), (
        f"the tier-4 pod does not carry the scaled memory: {sorted(pairs)}"
    )
    print("control plane stored tier 4 ok:", sorted(pairs))


async def test_session_create_sc8_omits_an_unset_tier(session) -> dict:
    result = await session.call_tool("session_create", {"name": SESSION_NAME_PLAIN})
    assert result.isError is False, result
    created = result.structuredContent["session"]
    assert created["name"] == SESSION_NAME_PLAIN, created
    assert "memoryMultiplier" not in created, created
    stored = _stored_session(created["id"])
    assert "memoryMultiplier" not in stored, stored
    pairs = _pod_memory_pairs(created["pod"])
    default = (_memory_in_mib(BASE_REQUEST), _memory_in_mib(BASE_LIMIT))
    assert default in _memory_mib_pairs(pairs), (
        f"an untiered pod must keep the default memory: {sorted(pairs)}"
    )
    print("omitted tier ok:", created["id"])
    return created


async def test_session_create_sc8_refuses_a_bad_tier_without_touching_the_control_plane(
    session,
) -> None:
    before = await _snapshot(session)
    for bad in ("4", 3, 2.5):
        try:
            await session.call_tool(
                "session_create", {"name": SESSION_NAME, "memoryMultiplier": bad}
            )
        except McpError as exc:
            assert "memoryMultiplier" in str(exc), f"{bad!r}: {exc}"
            print("tier refusal ok:", bad)
        else:
            raise AssertionError(f"memoryMultiplier {bad!r} was not refused")
        assert await _snapshot(session) == before, (
            f"memoryMultiplier {bad!r} changed the platform"
        )


def _cleanup(url: str) -> None:
    listing = httpx.get(f"{url}{SESSIONS_PATH}", timeout=30.0)
    listing.raise_for_status()
    for leftover in listing.json().get("sessions") or []:
        if leftover.get("name") in (SESSION_NAME, SESSION_NAME_PLAIN):
            delete_and_reclaim(url, leftover)


async def run() -> None:
    url = base_url()
    wait_for_healthz(url)

    with control_plane() as cp_url:
        try:
            async with open_session(url, timeout=CREATE_TIMEOUT) as session:
                print("--- session-create/시나리오 8 ---")
                tiered = await test_session_create_sc8_passes_the_memory_tier(session)
                await test_session_create_sc8_the_control_plane_stored_the_tier(
                    session, tiered["id"], tiered["pod"]
                )
                await test_session_create_sc8_omits_an_unset_tier(session)
                await test_session_create_sc8_refuses_a_bad_tier_without_touching_the_control_plane(
                    session
                )
                print("ok: test-session-create.md#시나리오 8")
        finally:
            _cleanup(cp_url)


if __name__ == "__main__":
    asyncio.run(run())
