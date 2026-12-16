# 테스트 문서: session_github_credentials_install

## 검증 대상 AC
- AC1: 대상 세션 안에서의 발급·설치, 토큰 비노출 (PRD: session_github_credentials_install)
- AC2: 동결된 세션은 되살리지 않고 거부 (PRD: session_github_credentials_install)
- AC3: 거부 응답의 구분 전달 (PRD: session_github_credentials_install)
- AC4: 도구 표기 (PRD: session_github_credentials_install)
- AC5: 미설정 시 graceful 거부 (PRD: session_github_credentials_install)

> **자동화 상태**: 도구 계층은 구현·검증됐다 — 아래 "자동화" 필드의 Go 단위는 실재하는 테스트
> 이름이다. 시나리오 1·2·6의 통합 e2e는 kind 하네스의 제어면이 이 엔드포인트를 가진 이미지로, K3s MCP
> 토큰을 가진 `claude-code` 세션을 세울 수 있게 된 뒤에 쓴다 — 상태 추적의 「⏳ 구현 대기」 표가 해제
> 조건을 적는다.

## 테스트 시나리오

### 시나리오 1: 지목한 세션에 토큰이 설치되고 결과에는 없다
- **사전 조건**: K3s MCP 토큰을 가진 사이드카가 있는 실 `claude-code` 세션 1개
- **실행 단계**: `session_github_credentials_install`(`id`, `repositories`, `permissions`) 호출 →
  `session_write`로 그 세션에 `git credential fill`·`gh auth token` 실행을 맡기고 `session_read`
- **기대 결과**: 결과에 `expiresAt`·`files`가 있고 `ghs_`가 없다. 대상 세션의 git이 `x-access-token`을,
  gh가 토큰을 돌려준다.
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`
  (`TestInstallGitHubCredentialsPostsTheArgumentsAndReadsTheMetadata` — 요청은 github-credentials 경로로 가는
  POST 한 건이고 본문이 인자 그대로다) + `internal/server/session_github_credentials_install_test.go`
  (`TestSessionGitHubCredentialsInstallPassesArgumentsThrough` — 인자가 그대로 가고 결과에 토큰이 없으며
  쓰기·생성을 부르지 않는다) + 통합 `tests/integration/session_github_credentials_install_sc1.py` (미작성)

### 시나리오 2: 동결된 세션은 거부된다
- **사전 조건**: `snapshot` 상태의 세션
- **실행 단계**: `session_github_credentials_install` 호출
- **기대 결과**: `session_restore`를 가리키는 도구 에러가 오고 설치 요청이 나가지 않는다.
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/server/session_github_credentials_install_test.go`
  (`TestSessionGitHubCredentialsInstallRefusesArchivedAndMalformed`) + 통합
  `tests/integration/session_github_credentials_install_sc2.py` (미작성)

### 시나리오 3: 없는 세션은 not found로 거부된다
- **사전 조건**: 존재하지 않는 세션 id
- **실행 단계**: `session_github_credentials_install` 호출 → `ping`
- **기대 결과**: not found 도구 에러에 그 id가 담기고 재시도를 권하지 않는다. 서버는 계속 동작한다.
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`
  (`TestInstallGitHubCredentialsRefusalsAreDistinct`) + 통합
  `tests/integration/session_github_credentials_install_sc3.py`

### 시나리오 4: 도구 표기
- **사전 조건**: 배포된 서버
- **실행 단계**: `tools/list`
- **기대 결과**: 이 도구가 `id`를 필수로, `repositories`·`permissions`를 선택으로 받고 어노테이션이
  `readOnlyHint=false`·`destructiveHint=false`·`idempotentHint=false`·`openWorldHint=true`이다.
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/server/session_github_credentials_install_test.go`
  (`TestToolsListAdvertisesSessionGitHubCredentialsInstall`) + 통합
  `tests/integration/session_github_credentials_install_sc4.py`

### 시나리오 5: 미설정 시 도구 에러
- **사전 조건**: `SESSION_PLATFORM_ENDPOINT`가 없는 서버
- **실행 단계**: `session_github_credentials_install` 호출
- **기대 결과**: unavailable 류 도구 에러가 오고 서버는 계속 동작한다.
- **검증 AC**: AC5
- **자동화**: 통합 `tests/integration/session_github_credentials_install_sc5.py`

### 시나리오 6: 대상이 아닌 타입·사이드카 토큰 없음이 구분된다
- **사전 조건**: 실 `shell` 세션 1개, K3s MCP 토큰이 없는 사이드카의 `claude-code` 세션 1개
- **실행 단계**: 두 세션에 각각 `session_github_credentials_install` 호출
- **기대 결과**: `shell`은 invalid argument, 토큰 없는 세션은 503을 담은 API 에러이며 둘 다 unavailable·
  not found가 아니다. 두 세션 모두 아무 파일도 쓰이지 않는다.
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`
  (`TestInstallGitHubCredentialsRefusalsAreDistinct` — 422→invalid argument, 503·502→API 에러) + 통합
  `tests/integration/session_github_credentials_install_sc6.py` (미작성)
