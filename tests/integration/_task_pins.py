"""작업 고정 진단 e2e 가 격리 PocketAide(``pocket-aide-task-pins.yaml``)를 다루는 공유 헬퍼.

이력은 앱이 쓰는 경로(사용자 로그인 → ``POST /api/chat/task-pin-diagnostics``)로만 넣고, 읽기는 그
PocketAide 를 상대로 뜬 MCP 배포의 도구로만 한다. 이력은 사용자 단위라 이 파일들은 레인을 선언하지
않고, 각자 ``fresh_history`` 로 빈 표에서 시작한다.

그 PocketAide 는 이 파일들만 쓰므로 핀·빌드·배포도 여기서 한다(먼저 도는 파일이 한 번). 공용 핀
(``POCKET_AIDE_SHA``)에는 이 경로가 없다.
"""

from __future__ import annotations

import contextlib
import json
import pathlib
import secrets
import subprocess
import tempfile
import time
from collections.abc import AsyncIterator, Iterator
from typing import Any

import httpx

from _approval_gate import _ensure_tokens, _ephemeral_port, _headers
from _auth_variant import API_KEY
from _helpers import open_session, port_forward

TOOL = "pocket_aide_task_pin_diagnostics_get"
NAMESPACE = "pocket-aide-task-pins"

#: dlddu/pocket-aide#566 의 커밋.
POCKET_AIDE_TASK_PINS_SHA = "5923be6cadb4efecf00d72a6a58682d601eda63f"
IMAGE = "pocket-aide:ci-task-pins"
KIND_CLUSTER = "homelab-k3s-mcp"
KIND_DIR = pathlib.Path(__file__).resolve().parent.parent / "k8s" / "kind"

ALICE = "e2e-primary"
BOB = "e2e-approval-variant"
#: 읽는 배포와 그 ServiceAccount 를 등록한 사용자.
READERS = {"mcp-alice": ALICE, "mcp-bob": BOB}
UNREGISTERED = "mcp-unregistered"

RETENTION_MS = 30 * 24 * 3600 * 1000

_SQL = """
import json, sqlite3, sys
conn = sqlite3.connect("file:/data/pocket-aide.db?mode=rw", uri=True, timeout=10)
with conn:
    print(json.dumps(conn.execute(sys.argv[1], json.loads(sys.argv[2])).fetchall()))
"""


def _run(*argv: str, cwd: str | pathlib.Path | None = None) -> str:
    done = subprocess.run(argv, cwd=cwd, capture_output=True, text=True, timeout=600)
    assert done.returncode == 0, f"{argv[:5]}: {done.stdout[-2000:]}{done.stderr[-4000:]}"
    return done.stdout


def _kubectl(*args: str) -> str:
    return _run("kubectl", "-n", NAMESPACE, *args)


def _build_image() -> None:
    with tempfile.TemporaryDirectory() as tmp:
        source, context = pathlib.Path(tmp, "src"), pathlib.Path(tmp, "context")
        context.mkdir()
        _run("git", "init", "-q", str(source))
        _run(
            "git", "fetch", "-q", "--depth", "1", "https://github.com/dlddu/pocket-aide",
            POCKET_AIDE_TASK_PINS_SHA, cwd=source,
        )
        _run("git", "checkout", "-q", "FETCH_HEAD", cwd=source)
        head = _run("git", "rev-parse", "HEAD", cwd=source).strip()
        assert head == POCKET_AIDE_TASK_PINS_SHA, head
        _run("go", "build", "-ldflags=-s -w", "-o", str(context / "pocket-aide"), "./cmd/server", cwd=source / "backend")
        _run(
            "docker", "build", "-f", str(KIND_DIR / "Dockerfile.pocket-aide"),
            "--build-arg", "BINARY=pocket-aide", "-t", IMAGE, str(context),
        )
    _run("kind", "load", "docker-image", IMAGE, "--name", KIND_CLUSTER)


def ensure_deployed() -> None:
    deployments = ("pocket-aide", *READERS, UNREGISTERED)
    if not _kubectl("get", "deploy", "-o", "name").strip():
        started = time.monotonic()
        _build_image()
        _run("kubectl", "apply", "-f", str(KIND_DIR / "pocket-aide-task-pins.yaml"))
        print(f"격리 PocketAide {POCKET_AIDE_TASK_PINS_SHA} 배포: {time.monotonic() - started:.0f}s")
    for name in deployments:
        _kubectl("rollout", "status", f"deploy/{name}", "--timeout=180s")


def _dump() -> None:
    for args in (
        ("get", "all", "-o", "wide"),
        ("describe", "pods"),
        ("logs", "deploy/pocket-aide", "-c", "pocket-aide", "--tail=100"),
        ("logs", "deploy/mcp-alice", "--tail=50"),
    ):
        subprocess.run(["kubectl", "-n", NAMESPACE, *args], timeout=60)


def sql(statement: str, *params: Any) -> list[list[Any]]:
    out = _kubectl(
        "exec", "deploy/pocket-aide", "-c", "sqlite", "--", "python3", "-c", _SQL, statement, json.dumps(params)
    )
    return json.loads(out)


def stored_rows() -> int:
    return sql("SELECT count(*) FROM chat_task_pin_events")[0][0]


def restart_pocket_aide() -> None:
    _kubectl("rollout", "restart", "deploy/pocket-aide")
    _kubectl("rollout", "status", "deploy/pocket-aide", "--timeout=120s")


@contextlib.contextmanager
def pocket_aide() -> Iterator[str]:
    _ensure_tokens((ALICE, BOB))
    with port_forward(NAMESPACE, "pocket-aide", 8080, _ephemeral_port(), "/healthz") as url:
        yield url


@contextlib.contextmanager
def fresh_history() -> Iterator[str]:
    """두 배포를 등록하고 빈 이력에서 시작하게 한 뒤 PocketAide 의 URL 을 넘긴다."""
    try:
        ensure_deployed()
        with _registered() as url:
            yield url
    except BaseException:
        _dump()
        raise


@contextlib.contextmanager
def _registered() -> Iterator[str]:
    with pocket_aide() as url:
        for account, owner in READERS.items():
            answer = httpx.post(
                f"{url}/api/approval-keys",
                headers=_headers(owner),
                json={"name": account, "kind": "k8s_sa", "service_account": f"{NAMESPACE}/{account}"},
                timeout=10.0,
            )
            assert answer.status_code in (201, 409), f"{account}: {answer.status_code} {answer.text[:200]}"
        sql("DELETE FROM chat_task_pin_events")
        yield url


@contextlib.asynccontextmanager
async def reader(deployment: str) -> AsyncIterator[Any]:
    with port_forward(NAMESPACE, deployment, 80, _ephemeral_port(), "/healthz") as url:
        async with open_session(url, headers={"Authorization": f"Bearer {API_KEY}"}) as session:
            yield session


class Phone:
    """한 기기. ``seq`` 는 기기가 적은 순서다."""

    def __init__(self, url: str, owner: str) -> None:
        self.url, self.owner = url, owner
        self.install = secrets.token_hex(8)
        self.events: list[dict[str, Any]] = []
        self._seq = 0

    def saw(self, kind: str, at: int | None = None, **fields: Any) -> None:
        self._seq += 1
        self.events.append(
            {
                "install": self.install, "seq": self._seq, "process": "cccccccc", "vm": "aaaaaaaa",
                "at": at if at is not None else int(time.time() * 1000), "kind": kind,
                "session": "000000000a01", **fields,
            }
        )

    def send(self) -> dict[str, int]:
        answer = httpx.post(
            f"{self.url}/api/chat/task-pin-diagnostics",
            headers=_headers(self.owner), json={"events": self.events}, timeout=10.0,
        )
        assert answer.status_code == 200, f"{answer.status_code} {answer.text[:200]}"
        self.events = []
        return answer.json()


async def history(session: Any, **arguments: Any) -> dict[str, Any]:
    result = await session.call_tool(TOOL, arguments)
    assert result.isError is False, result
    return result.structuredContent


async def refusal(session: Any) -> str:
    """거부 문장. 거부에 이력 모양의 값이 딸려 오면 실패한다."""
    result = await session.call_tool(TOOL, {})
    assert result.isError is True, f"call did not refuse: {result}"
    assert not (result.structuredContent or {}).get("events"), result
    return result.content[0].text


def seqs(page: dict[str, Any]) -> list[int]:
    return [event["seq"] for event in page["events"]]
