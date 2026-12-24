"""docstore 테넌시 e2e 의 공유 헬퍼이자, 주 배포의 신원을 배정하는 CI 준비 단계 (매칭 단위가 아니다).

배정은 docstore 픽스처의 DB 하나에 있어 어느 배포의 admin 으로 바꿔도 같다. 주 배포는
인증을 끄고 돌아 모든 호출이 신원 ``anonymous`` 다 — 배정이 없으면 opensearch_*·db_* e2e 가 전부
거부되므로 ci.yml 이 그룹 실행 전에 이 파일을 한 번 돌린다.
"""

from __future__ import annotations

import contextlib
import hashlib
from collections.abc import Iterator

import httpx

from _helpers import port_forward
from _opensearch import RUN_ID

VARIANT = "homelab-k3s-mcp-tenancy-variant"
ADMIN_PORT = 8081

KEY_A = "ci-tenant-a"
KEY_B = "ci-tenant-b"
KEY_UNASSIGNED = "ci-tenant-none"

TENANT_A = f"ci-a-{RUN_ID}"
TENANT_B = f"ci-b-{RUN_ID}"


def identity_of(key: str) -> str:
    """internal/tenancy.APIKey 와 같은 지문."""
    return "api_key:" + hashlib.sha256(key.encode()).hexdigest()[:16]


def auth(key: str) -> dict[str, str]:
    return {"Authorization": f"Bearer {key}"}


def post(admin: str, path: str, headers: dict[str, str] | None = None, **form: str) -> httpx.Response:
    return httpx.post(admin + path, data=form, headers=headers, timeout=60, follow_redirects=False)


def change(admin: str, path: str, **form: str) -> None:
    response = post(admin, path, **form)
    assert response.status_code == 303, f"{path} {form}: {response.status_code} {response.text[:2000]}"


def page(admin: str) -> str:
    response = httpx.get(admin + "/", timeout=60)
    assert response.status_code == 200, response.text[:2000]
    return response.text


@contextlib.contextmanager
def variant_urls() -> Iterator[tuple[str, str]]:
    """(MCP base URL, admin base URL) of the tenancy variant."""
    with (
        port_forward(VARIANT, VARIANT, 80, 18085, ready_path="/healthz") as url,
        port_forward(VARIANT, VARIANT, ADMIN_PORT, 18086, ready_path="/") as admin,
    ):
        yield url, admin


def assign_two_tenants(admin: str) -> None:
    for key, tenant in ((KEY_A, TENANT_A), (KEY_B, TENANT_B)):
        change(admin, "/tenants", name=tenant, note="e2e")
        change(admin, "/identities", identity=identity_of(key), tenant=tenant, note="e2e")


if __name__ == "__main__":
    with port_forward("homelab-k3s-mcp", "homelab-k3s-mcp", ADMIN_PORT, 18086, ready_path="/") as primary:
        change(primary, "/identities", identity="anonymous", tenant="default", note="kind primary")
    print("assigned: anonymous -> default")
