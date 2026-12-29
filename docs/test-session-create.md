# 테스트 문서: session_create

## 검증 대상 AC
- AC1: 세션 생성과 활성 상태 반환 (PRD: session_create)
- AC2: 잘못된 요청은 아무것도 만들지 않는다 (PRD: session_create)
- AC3: 비파괴 추가 작업 표기 (PRD: session_create)
- AC4: 미설정 시 graceful 거부 (PRD: session_create)
- AC5: 세션 도구는 이 서버의 테넌트로 말한다 (PRD: session_create)
- AC6: 세션 플러그인 선택을 그대로 전달한다 (PRD: session_create)
- AC7: 오래 걸리는 생성은 끊지 않고 「준비 중」으로 답한다 (PRD: session_create)
- AC8: 메모리 2배 옵션을 그대로 전달한다 (PRD: session_create)

> **자동화 상태**: 도구 계층은 구현·검증됐다 — 아래 "자동화" 필드의 Go 단위는 실재하는 테스트
> 이름이다. 통합 e2e의 시나리오별 현황은 **아래 각 "자동화" 필드가 그 자리에서 말한다**
> (`(미작성)` 표기는 `tests/integration/check_ac_mapping.py` 규칙 8이 실측 파일 집합과 대조해
> CI에서 강제한다). kind 픽스처는 `shell` 이미지만 배선하므로, 에이전트 타입 세션의 실제
> 생성은 e2e가 아니라 Go 단위(요청 본문)까지만 검증된다 — 그 대신 그 타입들이 **제공되지 않는
> 배포에서 거부된다**는 것은 시나리오 2가 실 제어면의 타입 목록으로 관측한다.

## 테스트 시나리오

### 시나리오 1: shell 세션 생성과 활성 반환
- **사전 조건**: session-platform 제어면 배포, 서버에 `SESSION_PLATFORM_ENDPOINT` 배선
- **실행 단계**: `session_create`를 `name`만으로 호출 → 반환된 세션의 `pod`를 네임스페이스에서
  조회 → `session_list` 호출 → 정리로 세션 삭제
- **기대 결과**: 반환된 세션은 `workloadType=shell`, `state=active`이고 `pod`를 가진다. 그 파드는
  반환 시점에 이미 존재하고, `session_list`가 같은 id를 열거한다.
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`
  (`TestCreateSessionReturnsTheActiveSession` — POST 한 번과 그 본문,
  `TestCreateSessionOmitsUnsetFields` — 비운 필드는 보내지 않아 제어면 기본값이 적용된다,
  `TestCreateSessionOutlastsTheOrdinaryRequestTimeout`·
  `TestFromEnvCreateBudgetExceedsTheControlPlanesReadyWait` — 생성 대기는 일반 요청 상한이
  아니라 제어면의 파드 대기보다 긴 자기 상한을 쓴다) + `internal/server/mcp_test.go`
  (`TestSessionCreateReturnsTheActiveSession`) + 통합
  `tests/integration/session_create_sc1.py` — 파드가 실제로 뜨는지는 여기서만 관측된다

### 시나리오 2: 잘못된 요청의 무부작용 거부
- **사전 조건**: 시나리오 1과 같다
- **실행 단계**: 공백뿐인 `name`, 제어면이 제공하지 않는 `workloadType`(지어낸 `bash`와, 이
  하네스가 이미지를 배선하지 않은 실재 타입 `claude-code`), `shell` 세션에 `model` 지정을 각각
  호출하고, 매 호출 전후로 세션 목록과 파드 집합을 비교
- **기대 결과**: 첫째는 제어면에 닿기 전 인자 오류(`-32602`)로 거부된다. 제공되지 않는 타입은
  제어면의 타입 목록을 읽은 뒤 생성 요청 없이 `invalid argument` 도구 에러로 거부되고, 메시지가
  제공되는 타입(`shell`)을 나열한다. 마지막은 제어면의 400이 `invalid argument` 도구 에러로
  거부된다. 모든 호출에서 세션 목록과 파드 집합이 그대로다.
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`
  (`TestCreateSessionRejectsBadRequestsBeforeTheWire` — 요청 0건,
  `TestCreateSessionMapsControlPlaneRefusals` — 400·413·500이 각자의 오류 종류로) +
  `internal/sessionplatform/workload_types_test.go`
  (`TestCreateSessionRefusesATypeTheControlPlaneDoesNotOffer` — 목록 조회 뒤 생성 요청 0건,
  `TestCreateSessionAcceptsAnOfferedType` — 이 서버가 모르는 타입도 제어면이 제공하면 생성,
  `TestCreateSessionLooksNothingUpForShell`,
  `TestCreateSessionDefersToAControlPlaneWithoutAList`,
  `TestCreateSessionReportsAnUnreadableConfigAsAnAPIError`) +
  `internal/server/mcp_test.go` (`TestSessionCreateRejectsBadArguments`,
  `TestSessionCreateSurfacesControlPlaneRefusalAsInvalidArgument`) + 통합
  `tests/integration/session_create_sc2.py`

### 시나리오 3: 어노테이션 광고
- **사전 조건**: 서버 기동
- **실행 단계**: `tools/list` 호출
- **기대 결과**: `session_create`가 readOnlyHint=false, destructiveHint=false,
  idempotentHint=false로 광고된다.
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/server/mcp_test.go`
  (`TestToolsListAdvertisesSessionCreate` — 어노테이션 넷과 `required: [name]`,
  `workloadType`에 고정 열거가 없음) + 통합 `tests/integration/session_create_sc3.py`

### 시나리오 4: 미설정 시 도구 에러
- **사전 조건**: `SESSION_PLATFORM_ENDPOINT` 미설정
- **실행 단계**: 유효한 인자로 호출
- **기대 결과**: 서버 정상, 호출만 unavailable 도구 에러. 직후 `ping`은 여전히 `pong`.
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/server/mcp_test.go`
  (`TestSessionCreateUnavailableReturnsToolError`) +
  `internal/sessionplatform/sessionplatform_test.go`
  (`TestUnavailableRefusesCreateAndDelete`) + 통합
  `tests/integration/session_create_sc4.py`(`실행 대상: auth-variant`)

### 시나리오 5: 세션 도구가 테넌트 토큰을 싣는다
- **사전 조건**: 서버에 `SESSION_PLATFORM_ENDPOINT`와 `SESSION_PLATFORM_TOKEN_FILE` 배선, 테넌트가 설정된
  session-platform 제어면(테넌트 `homelab-k3s-mcp`가 이 서버의 ServiceAccount를 주장)
- **실행 단계**: (a) `session_create`(에이전트 타입 포함)·`session_list`·`session_read`·`session_write`·
  `session_delete`를 차례로 호출 → (b) 토큰 파일을 새 토큰으로 바꾼 뒤 `session_list` → (c) 토큰 파일을
  지운 뒤 `session_list` → (d) 변수를 비운 서버로 `session_list`
- **기대 결과**: (a) 제어면이 받은 모든 요청(`GET /config` 포함)에 그 토큰의 `Authorization: Bearer`가
  있고, 만들어진 세션은 테넌트 `homelab-k3s-mcp` 소속이다. (b) 새 토큰이 실린다. (c) 제어면에 요청이
  가지 않고 unavailable 도구 에러다. (d) `Authorization` 헤더가 없다
- **검증 AC**: AC5
- **자동화**: Go 단위 `internal/sessionplatform/tenant_token_test.go`
  (`TestTenantTokenIsSentOnEveryControlPlaneCall`, `TestTenantTokenIsReReadAfterRotation`,
  `TestUnreadableTenantTokenSendsNothing`, `TestFromEnvRefusesAMissingOrEmptyTokenFile`,
  `TestNoTokenFileSendsNoAuthorization`, `TestTenantRefusalNamesTheIdentity`) + 통합 (미작성)

### 시나리오 6: 플러그인 선택이 제어면에 그대로 실린다
- **사전 조건**: 서버에 `SESSION_PLATFORM_ENDPOINT` 배선, 세션 플러그인 선택(session-platform AC-L1)을 받는
  제어면
- **실행 단계**: (a) `session_create`에 `workloadType=claude-code`, `plugins=["session-platform","development"]`
  → (b) 같은 호출에서 `plugins` 생략 → (c) `plugins`에 `[]`·`"development"`·`["development", 7]`을 각각 준 호출
- **기대 결과**: (a) 제어면이 받은 본문의 `plugins`가 `["session-platform","development"]`이고 반환 세션의
  `plugins`도 같다. (b) 본문에 `plugins`가 없고 반환 세션에도 없다. (c) 제어면에 요청이 가지 않고 `-32602`
- **검증 AC**: AC6
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`(`TestCreateSessionSendsPlugins`,
  `TestCreateSessionOmitsUnsetFields`) + `internal/server/mcp_test.go`(`TestSessionCreatePassesPluginsThrough`,
  `TestSessionCreateRejectsBadArguments`) + 통합 (미작성)

### 시나리오 7: 늦는 생성은 「준비 중」으로 답하고 제어면 요청은 이어진다
- **사전 조건**: 생성 요청에 대기 상한보다 늦게 답하는 제어면
- **실행 단계**: (a) 대기 상한을 짧게 둔 서버에서 `session_create` 호출 → (b) 도구가 답한 직후 호출
  요청의 컨텍스트를 취소 → (c) 제어면이 답하게 둔다 → (d) 상한 안에 답하는 제어면으로 다시 호출 →
  (e) (a) 직후와 (c) 뒤에 `session_list` 호출 — 제어면이 실패로 답하는 경우와 성공하는 경우 각각
- **기대 결과**: (a) 상한 안에 `isError=false`, `pending: true`, `session.state="starting"`, 이름을 가리키는
  `message`. (b) 제어면 요청이 취소되지 않는다. (c) 제어면 요청이 완료된다. (d) `pending` 없이 활성 세션
  (e) (a) 직후 `pendingCreates`에 그 이름이 `starting`으로, (c) 뒤에는 실패면 `failed`와 제어면 오류,
  성공이면 `created`와 세션 `id`로 나타난다. (c) 뒤의 끝난 항목에는 그 끝난 시각 `finishedAt`(RFC3339)이
  함께 실리고, 끝나지 않은 항목은 시작한 뒤 약 1시간이 지나면 목록에서 사라진다. 상한 안에 끝난 생성만
  있으면 `pendingCreates`가 없다
- **검증 AC**: AC7
- **자동화**: Go 단위 `internal/server/session_create_wait_test.go`
  (`TestSessionCreateAnswersPendingWhenControlPlaneIsSlow`, `TestSessionCreateKeepsTheControlPlaneRequestAfterAnswering`,
  `TestSessionCreateWithinTheWaitReturnsTheSession`), `internal/server/session_create_outcome_test.go`
  (`TestSessionListReportsHowAPendingCreateEnded`, `TestSessionListOmitsPendingCreatesWhenNoneWerePending`),
  `internal/mcp/session_create_tracker_test.go`
  (`TestCreateTrackerDropsUnansweredCreatesAfterAnHour`, `TestCreateTrackerKeepsFinishedCreateForFifteenMinutes`) + 통합 (미작성)

### 시나리오 8: 메모리 등급 옵션이 제어면에 그대로 실린다
- **사전 조건**: 서버에 `SESSION_PLATFORM_ENDPOINT` 배선, 메모리 등급 옵션(session-platform
  `control-plane/api/openapi.yaml`의 `memoryMultiplier`)을 받는 제어면
- **실행 단계**: (a) `session_create`에 `workloadType=shell`, `memoryMultiplier=4` → (b) 같은
  호출에서 `memoryMultiplier` 생략 → (c) `memoryMultiplier`에 `"4"`·`3`·`2.5`를 각각 준 호출
  (이 픽스처가 배선하는 워크로드 타입은 `shell` 하나다 — `claude-code` 타입은 자격 증명 Secret 과
  자격 프록시 사이드카가 필요해 이 하네스에서 뜨지 않는다. 메모리 등급은 배치 가능한 타입 위에서
  관측하고 `claude-code` 경로의 본문 전달은 Go 단위가 맡는다)
- **기대 결과**: (a) 제어면이 받은 본문의 `memoryMultiplier`가 `4`이고 반환 세션의 `memoryMultiplier`도
  `4`다. (b) 본문에 `memoryMultiplier`가 없고 반환 세션에도 없다. (c) 제어면에 요청이 가지 않고 `-32602`
- **검증 AC**: AC8
- **자동화**: Go 단위 `internal/sessionplatform/sessionplatform_test.go`(`TestCreateSessionSendsMemoryMultiplier`)
  + `internal/server/mcp_test.go`(`TestSessionCreatePassesMemoryMultiplierThrough`,
  `TestSessionCreateRejectsBadArguments`) + 통합 `tests/integration/session_create_sc8.py`
