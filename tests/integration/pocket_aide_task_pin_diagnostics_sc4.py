"""30일이 지난 기록은 읽히지 않다가 디스크에서 지워지고, 남은 기록은 PocketAide 재시작을 넘긴다.

검증 시나리오: test-pocket-aide-task-pin-diagnostics.md#시나리오 4
실행 대상: primary

시계도 저장된 행도 손대지 않는다. 앱이 적은 시각이 만료 직전인 기록을 보내고 실제로 만료되기를 기다린다.
"""

from __future__ import annotations

import asyncio
import time

from _task_pins import ALICE, RETENTION_MS, Phone, fresh_history, history, reader, restart_pocket_aide, seqs, stored_rows

EXPIRES_IN_MS = 30_000


async def test_expired_events_go_and_the_rest_survive_a_restart(url: str) -> None:
    phone = Phone(url, ALICE)
    async with reader("mcp-alice") as session:
        now = int(time.time() * 1000)
        phone.saw("store_read", at=now - RETENTION_MS - 60_000, after=[], ok=True)
        phone.saw("store_read", at=now - RETENTION_MS + EXPIRES_IN_MS, after=[], ok=True)
        phone.saw("store_read", at=now, after=[], ok=True)
        assert phone.send() == {"kept": 2, "dropped": 1}

        page = await history(session)
        assert seqs(page) == [2, 3] and page["retention_seconds"] * 1000 == RETENTION_MS, page

        await asyncio.sleep((now + EXPIRES_IN_MS) / 1000 - time.time() + 1)
        page = await history(session)
        assert seqs(page) == [3] and page["total"] == 1, page
        assert stored_rows() == 2, "정리 전에는 만료된 행이 디스크에 남아 있어야 한다"

        restart_pocket_aide()
        deadline = time.monotonic() + 30
        while stored_rows() != 1 and time.monotonic() < deadline:
            await asyncio.sleep(1)
        assert stored_rows() == 1, "기동 때의 정리가 만료된 행을 지우지 않았다"
        assert seqs(await history(session)) == [3]


async def run() -> None:
    with fresh_history() as url:
        await test_expired_events_go_and_the_rest_survive_a_restart(url)
    print("ok: pocket-aide-task-pin-diagnostics/AC1 (보관 기간)")


if __name__ == "__main__":
    asyncio.run(run())
