"""앱이 보낸 덮어쓰기 이력이 실물 PocketAide 의 판정과 함께 도구로 읽힌다.

검증 시나리오: test-pocket-aide-task-pin-diagnostics.md#시나리오 1
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from _task_pins import ALICE, Phone, fresh_history, history, reader, seqs, sql

ONE, TWO, THREE, FOUR = (f"{n:012x}" for n in range(1, 5))


async def test_a_lost_pin_reads_as_its_history_and_a_finding(url: str) -> None:
    phone = Phone(url, ALICE)
    pinned: list[str] = []
    for task in (ONE, TWO, THREE):
        after = [*pinned, task]
        phone.saw(
            "store_write", source="toggle_task_pin", action="pin", target=task,
            before=pinned, after=after, stored=after, evicted=[], ok=True, title="작업 제목",
        )
        pinned = after
    phone.saw(
        "store_write", vm="bbbbbbbb", source="toggle_task_pin", action="pin", target=FOUR,
        before=pinned, after=[FOUR], stored=[FOUR], evicted=[], ok=True,
    )
    phone.saw("list_refreshed", vm="bbbbbbbb", stored=[FOUR], shown=[FOUR], hidden=[FOUR])
    assert phone.send() == {"kept": 5, "dropped": 0}
    assert sql("SELECT count(*) FROM chat_task_pin_events WHERE instr(event, 'title') > 0") == [[0]]

    async with reader("mcp-alice") as session:
        walked: list[int] = []
        page = await history(session, limit=2)
        newest = page
        while True:
            assert page["total"] == 5 and page["findings"] == newest["findings"], page
            walked = seqs(page) + walked
            if page["next_before"] is None:
                break
            page = await history(session, limit=2, before=page["next_before"])
    assert walked == [1, 2, 3, 4, 5], walked

    overwrite = newest["events"][0]
    assert overwrite["before"] == [ONE, TWO, THREE] and overwrite["after"] == [FOUR], overwrite
    assert overwrite["evicted"] == [] and "shown" not in overwrite, overwrite

    assert newest["finding_counts"] == {"suspected_loss": 1, "difference": 0, "explained": 1}, newest
    lost, hidden = newest["findings"]
    assert (lost["kind"], lost["tasks"]) == ("overwrite_dropped_pins", [ONE, TWO, THREE]), lost
    assert (lost["vm"], lost["other_vm"]) == ("bbbbbbbb", "aaaaaaaa"), lost
    assert (hidden["level"], hidden["kind"]) == ("explained", "hidden_by_filter"), hidden


async def run() -> None:
    with fresh_history() as url:
        await test_a_lost_pin_reads_as_its_history_and_a_finding(url)
    print("ok: pocket-aide-task-pin-diagnostics/AC1")


if __name__ == "__main__":
    asyncio.run(run())
