"""역할 e2e 의 공유 헬퍼 (매칭 단위가 아니다).

역할은 docstore 픽스처의 DB 하나에 있어 어느 배포의 admin 으로 바꿔도, 어느 배포의 도구로 읽어도
같다. 주 배포는 인증을 끄고 돌아 세션 헤더가 없으면 소유자이고, 있으면 그 세션이다. API 키
호출자는 tenancy 변형으로 본다. 헤더 이름은 internal/mcp.SessionIDHeader 와 같아야 한다.
"""

from __future__ import annotations

import contextlib
from collections.abc import Iterator

import httpx

from _helpers import port_forward
from _opensearch import RUN_ID
from _tenancy import ADMIN_PORT, change, post

SESSION_HEADER = "X-Session-Platform-Session-Id"


def role_for(case: str) -> str:
    return f"e2e-{case}-{RUN_ID}"


@contextlib.contextmanager
def primary_admin() -> Iterator[str]:
    with port_forward("homelab-k3s-mcp", "homelab-k3s-mcp", ADMIN_PORT, 18091, ready_path="/roles") as admin:
        yield admin


def write_version(admin: str, role: str, base: int, content: str) -> None:
    change(admin, "/roles/versions", role=role, base=str(base), content=content, note="e2e")


def create_role(admin: str, role: str, content: str) -> None:
    """역할 하나와, 그 역할이 맡는 같은 이름의 작업 종류."""
    change(admin, "/roles", name=role, title=f"e2e {role}")
    write_version(admin, role, 0, content)
    change(admin, "/work-types", name=role, role=role, description="e2e")


def set_permission(admin: str, role: str, base: int, tools: list[str], grades: dict[str, int]) -> httpx.Response:
    """권한 폼 제출. 도구는 같은 이름(tool)으로 여러 번 간다."""
    form: dict[str, str | list[str]] = {"role": role, "base": str(base), "note": "e2e", "tool": tools}
    form.update({f"grade:{work}": str(grade) for work, grade in grades.items()})
    return httpx.post(admin + "/roles/permissions", data=form, timeout=60, follow_redirects=False)


def roles_page(admin: str) -> str:
    response = httpx.get(admin + "/roles", timeout=60)
    assert response.status_code == 200, response.text[:2000]
    return response.text


def refused_change(admin: str, path: str, **form: str) -> str:
    response = post(admin, path, **form)
    assert response.status_code == 422, f"{path} {form}: {response.status_code} {response.text[:2000]}"
    return response.text


def in_session(session_id: str, headers: dict[str, str] | None = None) -> dict[str, str]:
    return {**(headers or {}), SESSION_HEADER: session_id}
