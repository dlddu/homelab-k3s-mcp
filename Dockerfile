# syntax=docker/dockerfile:1.7

ARG GO_VERSION=1.24
ARG DEBIAN_CODENAME=bookworm

FROM golang:${GO_VERSION}-${DEBIAN_CODENAME} AS builder
WORKDIR /app

ENV CGO_ENABLED=0 GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN go build -trimpath -ldflags="-s -w" -o /out/homelab-k3s-mcp .

# 런타임 설정은 이 한 곳에만 둔다.
#
# github_publish 가 승인된 ref 를 올릴 때 `git` 과 credential helper 를 실행하는
# `/bin/sh` 가 필요하다 — 자격증명이 인자가 아니라 git 이 직접 호출하는 helper 로
# 전달되는 것이 이 도구의 핵심이고, 그 helper 는 셸 스크립트다. distroless/static
# 에는 둘 다 없으므로 런타임을 slim 으로 바꾸고 git 만 더한다. 늘어나는 것은
# git 과 그 의존성, ca-certificates 뿐이다.
FROM debian:${DEBIAN_CODENAME}-slim AS runtime-base

RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/*

# distroless 의 nonroot 와 같은 uid/gid 를 쓴다 — 배포 매니페스트의
# runAsUser 가 그대로 맞는다.
RUN groupadd --gid 65532 nonroot \
 && useradd --uid 65532 --gid 65532 --home-dir /home/nonroot --create-home nonroot

ENV LISTEN_ADDR=0.0.0.0:3000
EXPOSE 3000
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/homelab-k3s-mcp"]

# builder 스테이지는 캐시 마운트가 GHA 러너 사이에 이어지지 않아 소스가 바뀔 때마다
# 의존성까지 통째로 다시 컴파일한다.
FROM runtime-base AS runtime-prebuilt
COPY homelab-k3s-mcp /usr/local/bin/homelab-k3s-mcp

# 기본 target 이므로 마지막 스테이지로 둔다.
FROM runtime-base AS runtime
COPY --from=builder /out/homelab-k3s-mcp /usr/local/bin/homelab-k3s-mcp
