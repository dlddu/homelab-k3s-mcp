"""drop_token_issue: drop 의 거부 사유가 구분돼 돌아온다 (e2e).

검증 시나리오: test-drop-token-issue.md#시나리오 4
실행 대상: primary

세 거부는 drop 쪽 상태로만 만들어진다 — 제시한 서비스 계정 토큰의 audience(401)·drop 의
SA_ALLOW(403)·drop 자신의 TokenReview 권한(502). 한 배포는 토큰 하나(audience 하나·SA
하나)와 DROP_URL 하나만 가지므로 세 거부는 세 변형이 각각 만든다
(tests/k8s/kind/drop-refusal-variant.yaml · tests/k8s/kind/drop.yaml 의 drop-no-tokenreview).
이 파일은 그 세 변형에 포트포워드로 붙는다 — «실행 대상» 은 러너 배차 그룹이고 관측 대상은
그 그룹의 주 배포가 아니라 이 파일이 세는 세 변형이다.
"""

from __future__ import annotations

import asyncio
import socket

from _helpers import open_session, port_forward, wait_for_healthz

NAMESPACE = "homelab-k3s-mcp"
# tests/k8s/kind/drop-refusal-variant.yaml 의 MCP_API_KEYS 와 같아야 한다.
API_KEY = "ci-e2e-key"

TOOL = "drop_token_issue"

# (변형 배포 이름, 그 거부를 가리키는 도구 에러의 조각)
CASES = [
    ("drop-refusal-401", 'audience "drop"'),
    ("drop-refusal-403", "SA_ALLOW"),
    ("drop-refusal-502", "system:auth-delegator"),
]


def _ephemeral_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


async def refusal_text(service: str) -> str:
    with port_forward(NAMESPACE, service, 80, _ephemeral_port(), "/healthz") as url:
        wait_for_healthz(url)
        async with open_session(
            url, headers={"Authorization": f"Bearer {API_KEY}"}
        ) as session:
            result = await session.call_tool(TOOL, {"valid_minutes": 5})
            assert result.isError is True, f"{service} did not refuse: {result}"
            assert result.content, result
            block = result.content[0]
            assert block.type == "text", block
            text = block.text
            survivor = await session.call_tool("ping", {})
            assert survivor.isError is False, f"ping broke after {service}: {survivor}"
    return text


async def main() -> None:
    texts: dict[str, str] = {}
    for service, _ in CASES:
        texts[service] = await refusal_text(service)
        print(f"--- {service}: {texts[service]}")
    for service, needle in CASES:
        text = texts[service]
        assert needle in text, f"{service} error text = {text!r}, expected {needle!r}"
        assert "drop unavailable" not in text, text
    assert len(set(texts.values())) == len(CASES), f"refusals are not distinct: {texts}"


if __name__ == "__main__":
    asyncio.run(main())
