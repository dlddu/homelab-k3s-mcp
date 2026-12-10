# PRD: session_github_credentials_install

`claude-code`·`codex-task` 세션 안에 단명 GitHub 토큰을 git·gh 설정으로 설치하는 도구. 부르는 쪽(주로
codex-chat 매니저 세션)은 작업 세션을 **id로 지목**하고, 토큰은 **그 작업 세션의 파드 안에서** 발급되어
그 세션의 HOME에 쓰인다. 부르는 쪽 대화에도, 이 서버의 응답에도 토큰은 나타나지 않는다.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 제어면의 `POST /api/v1/sessions/{id}/github-credentials`
  (session-platform AC-E10)를 도구로 연다. 매니저가 작업 세션을 만들고(`session_create`) 일을 맡기기
  (`session_write`) 전에, 그 세션이 클론·푸시·PR을 할 수 있게 자격 증명을 넣어 둘 수 있다.
- **V3: 안전한 운영(Safe-by-default)** — 토큰이 부르는 쪽 컨텍스트를 지나지 않는 길을 기본으로 둔다.
  거부 사유(없는 세션·대상이 아닌 타입·동결된 세션·발급 실패)를 구분해 전달하고, 미설정 시 graceful
  거부가 기본값이다.

## 도구 개요
- 입력: `id`(필수 — 설치할 `claude-code`·`codex-task` 세션의 id), `repositories`(선택 — 소유자 없는 레포
  이름 배열), `permissions`(선택 — 권한 이름 → `read`/`write`). 뒤 둘은 `github_app_installation_token`의
  인자와 같은 모양이며 **바꾸지 않고 그대로** 제어면에 넘긴다.
- 동작: 동결 여부를 먼저 읽고(`snapshot`이면 거부), 제어면에 설치를 요청한다. 제어면은 유휴 세션을 깨워
  그 세션 파드의 에이전트에 넘기고, 에이전트가 자기 파드의 K3s MCP 사이드카로
  `github_app_installation_token`을 불러 받은 토큰을 `~/.git-credentials`(+ `~/.gitconfig`의 github.com
  credential helper)·`~/.config/gh/hosts.yml`(+ `config.yml`의 `version`)에 쓴다. 다시 부르면 그 세션의
  github.com 자격 증명이 바뀐다 — 만료 뒤 갱신하는 방법이 이것이다.
- 반환: `session`(`session_list`와 같은 필드)·`path`(어느 분기가 처리했는지)·`expiresAt`·
  `repositorySelection`·`permissions`(K3s MCP가 알린 그대로)·`files`(쓴 파일). **토큰은 없다.**
- 서버 요구 설정: `SESSION_PLATFORM_ENDPOINT` (세션 도구 공유)
- 어노테이션: `readOnlyHint=false`, `destructiveHint=false`, `idempotentHint=false`,
  `openWorldHint=true`
  (destructive=false: 그 세션의 github.com 자격 증명 줄만 바꾸고 다른 설정은 보존한다.
  idempotent=false: 부를 때마다 새 토큰이 발급된다)
- 승인 게이트: 대상 밖이다. 제어면 API 호출이지 쿠버네티스 권한을 행사하지 않으므로
  `prd-approval-gate`의 정의 범위 밖이다(`session_write`와 같은 자리). 토큰 발급 자체는 대상 세션의
  사이드카가 이 서버의 `github_app_installation_token`을 부르는 것이므로, 그 도구의 호출자 상한
  (`githubToken` caps)은 **이 도구를 부른 쪽이 아니라 대상 세션 사이드카의 신원**에 걸린다.
- 범위: 테넌트 토큰을 싣는 서버(`prd-session-create` AC5)는 제어면에서 그 테넌트로 보이므로 자기
  테넌트 소속 세션에만 설치할 수 있다.

> **구현 상태(2026-12-09)**: `internal/sessionplatform`의 `InstallGitHubCredentials`와 `internal/mcp`의
> `session_github_credentials_install` 등록·디스패치가 이 PRD와 같은 변경에서 착지했다. 제어면·에이전트 쪽은
> session-platform AC-E10(같은 날의 짝 변경)이다. 시나리오별 자동화 현황은
> `test-session-github-credentials-install.md`의 각 「자동화」 필드가 말한다.

## Acceptance Criteria

### AC1: 대상 세션 안에서의 발급·설치, 토큰 비노출
- **설명**: 살아 있는 `claude-code`·`codex-task` 세션의 id로 부르면 `repositories`·`permissions`가 바뀌지
  않고 제어면에 한 번 전달되고, 결과는 `session`·`path`·`expiresAt`·`repositorySelection`·`permissions`·
  `files`이며 어디에도 토큰(`ghs_…`)이 없다. 생성·쓰기·읽기·삭제는 부르지 않는다. 그 뒤 대상 세션의
  git·gh가 github.com에 그 토큰으로 인증한다.
- **달성 가치**: V5, V3
- **검증 방법**: 대상 세션에 설치한 뒤 결과에 토큰이 없고, 대상 세션 안에서 `git credential fill`이
  `x-access-token`을, `gh auth token`이 토큰을 돌려주는지 확인한다.

### AC2: 동결된 세션은 되살리지 않고 거부
- **설명**: 대상이 `snapshot`이면 제어면에 설치를 보내지 않고 `session_restore`를 먼저 부르라는 도구 에러로
  답한다(복원은 엣지의 유휴 타임아웃을 넘길 수 있어 `session_write`와 같이 다루지 않는다).
- **달성 가치**: V3
- **검증 방법**: 동결된 세션 id로 부르면 `session_restore`를 가리키는 에러가 오고 설치 요청이 나가지 않는다.

### AC3: 거부 응답의 구분 전달
- **설명**: 없는 id(not found), 대상이 아닌 워크로드 타입·잘못된 인자(invalid argument), 대상 세션
  사이드카에 K3s MCP 토큰이 없음(제어면 503)·K3s MCP가 발급하지 않음(제어면 502)이 서로, 그리고 이
  서버의 미설정(AC5)과 다르게 읽힌다. 503·502는 대상 세션의 사정이라 unavailable 류가 아니다. `id`가
  없거나 `repositories`·`permissions`의 모양이 틀리면 제어면에 요청을 보내기 전에 인자 오류로 거부된다.
- **달성 가치**: V3
- **검증 방법**: 없는 id·`shell` 세션·사이드카 토큰이 없는 세션을 각각 재현해 서로 다른 도구 에러로
  읽히는지 확인한다.

### AC4: 도구 표기
- **설명**: `tools/list`에서 이 도구가 `readOnlyHint=false`, `destructiveHint=false`,
  `idempotentHint=false`, `openWorldHint=true`로 광고되고 `id`를 필수 인자로, `repositories`·
  `permissions`를 선택 인자로 받는다.
- **달성 가치**: V3
- **검증 방법**: `tools/list` 응답의 어노테이션과 `required`·`properties`를 확인한다.

### AC5: 미설정 시 graceful 거부
- **설명**: `SESSION_PLATFORM_ENDPOINT`가 없으면 unavailable 류 에러를 반환하며, 서버
  기동·다른 도구에는 영향을 주지 않는다.
- **달성 가치**: V3
- **검증 방법**: 관련 env가 비어 있을 때 unavailable 에러가 반환되고 서버는 계속 동작한다.

## 결정 사항 (2026-12-09, 사용자)
- **부르는 곳은 codex-chat 세션, 저장되는 곳은 지목한 작업 세션** — 토큰은 작업 세션 파드 안에서 발급·저장한다.
- **경로는 이 서버의 `session_` 도구 + 제어면 공개 API** — `session_write`와 같은 길을 탄다.
- **대상은 `claude-code`·`codex-task` 세션 전부** — 세션 id만 맞으면 된다(테넌트 범위는 제어면이 그대로 적용).
- **인자는 `github_app_installation_token`의 것을 그대로 전달**한다.
