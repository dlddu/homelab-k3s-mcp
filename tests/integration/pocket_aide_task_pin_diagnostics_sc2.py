"""두 사용자의 이력이 함께 저장돼 있어도 각 배포는 자기를 등록한 사용자의 것만 읽는다.

검증 시나리오: test-pocket-aide-task-pin-diagnostics.md#시나리오 2
실행 대상: primary
"""

from __future__ import annotations

import asyncio

from mcp.shared.exceptions import McpError

from _task_pins import ALICE, BOB, TOOL, Phone, fresh_history, history, reader, stored_rows


async def test_each_reader_gets_only_its_own_owner(url: str) -> None:
    alice, bob = Phone(url, ALICE), Phone(url, BOB)
    async with reader("mcp-alice") as as_alice, reader("mcp-bob") as as_bob:
        for stored in (["000000000001", "000000000002"], ["000000000001"]):
            alice.saw("list_refreshed", stored=stored, shown=stored)
        alice.send()

        nothing = await history(as_bob)
        assert nothing["events"] == [] and nothing["findings"] == [] and nothing["total"] == 0, nothing

        bob.saw("list_refreshed", stored=["000000000009"], shown=["000000000009"])
        bob.send()
        assert stored_rows() == 3

        hers, his = await history(as_alice), await history(as_bob)
        assert [e["install"] for e in hers["events"]] == [alice.install] * 2, hers
        assert [f["kind"] for f in hers["findings"]] == ["stored_pins_missing"], hers
        assert [e["install"] for e in his["events"]] == [bob.install], his
        assert his["findings"] == [] and his["total"] == 1, his

        for arguments in ({"user": ALICE}, {"install": alice.install}):
            try:
                answer = await as_bob.call_tool(TOOL, arguments)
            except McpError as exc:
                assert exc.error.code == -32602, exc.error
            else:
                raise AssertionError(f"{arguments} 가 거부되지 않았다: {answer}")


async def run() -> None:
    with fresh_history() as url:
        await test_each_reader_gets_only_its_own_owner(url)
    print("ok: pocket-aide-task-pin-diagnostics/AC2")


if __name__ == "__main__":
    asyncio.run(run())
