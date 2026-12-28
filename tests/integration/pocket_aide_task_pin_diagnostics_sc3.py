"""실물 PocketAide 가 내는 401·404·500 과 미설정이 서로 다른 거부로 읽힌다.

검증 시나리오: test-pocket-aide-task-pin-diagnostics.md#시나리오 3
실행 대상: primary

404 의 상대는 primary 가 붙는 PocketAide(``POCKET_AIDE_SHA``)다. 그 핀이 이 경로를 담은 판으로 옮겨 가면
여기서 실패하므로, 그때 경로 없는 판을 따로 두거나 404 를 단위 시험에만 남길지 정해야 한다.

500 은 alice 의 저장된 행 하나를 깨뜨려 PocketAide 가 스스로 내게 한다. bob 은 그동안에도 자기 이력을 읽는다.
"""

from __future__ import annotations

import asyncio

from _approval_gate import _ephemeral_port
from _auth_variant import API_KEY, POCKET_AIDE_REFUSAL
from _helpers import base_url, open_session, port_forward, wait_for_healthz
from _task_pins import ALICE, BOB, UNREGISTERED, Phone, fresh_history, history, reader, refusal, sql

BROKEN_SEQ = 999


async def test_each_refusal_says_its_own_reason(url: str) -> None:
    alice, bob = Phone(url, ALICE), Phone(url, BOB)
    for phone in (alice, bob):
        phone.saw("list_refreshed", stored=[], shown=[])
        phone.send()

    async with open_session(base_url()) as session:
        no_route = await refusal(session)
    async with reader(UNREGISTERED) as session:
        unregistered = await refusal(session)
    with port_forward("homelab-k3s-mcp-auth", "homelab-k3s-mcp-auth", 80, _ephemeral_port(), "/healthz") as auth:
        async with open_session(auth, headers={"Authorization": f"Bearer {API_KEY}"}) as session:
            unconfigured = await refusal(session)

    async with reader("mcp-alice") as as_alice, reader("mcp-bob") as as_bob:
        try:
            sql(
                "INSERT INTO chat_task_pin_events (user_id, install, seq, event, expires_at) "
                "SELECT user_id, install, ?, '{', expires_at FROM chat_task_pin_events WHERE install = ?",
                BROKEN_SEQ, alice.install,
            )
            broken = await refusal(as_alice)
            assert (await history(as_bob))["total"] == 1
        finally:
            sql("DELETE FROM chat_task_pin_events WHERE seq = ?", BROKEN_SEQ)
        assert sql("SELECT count(*) FROM chat_task_pin_events WHERE seq = ?", BROKEN_SEQ) == [[0]]
        assert (await history(as_alice))["total"] == 1

    assert "(404)" in no_route, no_route
    assert "(401)" in unregistered and "registered" in unregistered, unregistered
    assert "returned 500" in broken, broken
    assert unconfigured == POCKET_AIDE_REFUSAL, unconfigured


async def run() -> None:
    wait_for_healthz(base_url())
    with fresh_history() as url:
        await test_each_refusal_says_its_own_reason(url)
    print("ok: pocket-aide-task-pin-diagnostics/AC3")


if __name__ == "__main__":
    asyncio.run(run())
