# 테스트 문서: 역할 (role_get · role_session_start 공통)

## 검증 대상 AC
- AC1: 역할은 관리 화면에서만 바뀌고 버전으로 쌓인다 (PRD: roles)
- AC2: 역할 세션은 역할이 기록된 뒤에 첫 지시를 받는다 (PRD: roles)
- AC3: 세션은 시작할 때의 버전으로 자기 역할만 읽는다 (PRD: roles)
- AC4: 소유자도 역할 세션도 아닌 호출자는 거부된다 (PRD: roles)
- AC5: 도구 표기와 미설정 시 도구 에러 (PRD: roles)
- AC6: 역할 세션은 역할의 최신 권한이 여는 도구만 부른다 (PRD: roles)
- AC7: 변경 제안은 사람이 승인해야 제안 그대로 반영된다 (PRD: roles)

주 배포는 인증을 끄고 돌아, 세션 헤더가 없는 호출은 소유자이고 있는 호출은 그 세션이다. API 키 호출자는
tenancy 변형(`tests/k8s/kind/tenancy-variant.yaml`)으로 본다. 역할 DB는 docstore 픽스처 하나라 두 배포가
같은 것을 본다. 제어면 픽스처가 띄우는 세션은 `shell`뿐이라 첫 지시는 셸 명령이다.

## 테스트 시나리오

### 시나리오 1: 역할은 관리 화면에서만 바뀌고 버전으로 쌓인다
- **사전 조건**: 역할 하나와 첫 버전
- **실행 단계**: 두 번째 버전 저장 → 첫 버전에서 고친 저장 시도 → 첫 버전으로 되돌림 → 세 번째 버전 저장 →
  `db_*`로 데이터베이스 `role` 열기 → 금지된 이름·길이·다른 출처의 폼 전송
- **기대 결과**: 버전마다 내용이 그대로 읽히고, 옛 버전에서 고친 저장과 금지된 변경은 422, 다른 출처는 403,
  `db_*`에는 자기 테이블만 보인다
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/roles/roles_test.go` (`TestChangesAreCheckedBeforeTheyAreWritten`,
  `TestChangesThatMatchNothingAreRefused`) + `internal/admin/roles_test.go`
  (`TestRoleChangesReachTheStore`, `TestRefusedEditKeepsWhatWasTypedAndItsBase`) + 통합
  `tests/integration/roles_sc1.py`.

### 시나리오 2: 역할 세션은 역할이 기록된 뒤에 첫 지시를 받는다
- **사전 조건**: 내용과 작업 종류가 있는 역할
- **실행 단계**: 작업 종류와 첫 지시로 시작 → 출력 읽기 → 그 세션으로 `role_get` → 모르는 작업 종류로 시작
- **기대 결과**: 역할·버전과 `sent: true`, 역할 세션으로 표시된 세션(`session.role: true`), 지시의 출력, 세션이
  읽은 자기 역할. 모르는 작업 종류는 도구 에러이고
  세션이 생기지 않는다
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleSessionIsBoundBeforeItsFirstPrompt`,
  `TestUnrecordedRoleSessionIsDeletedWithoutAPrompt`, `TestUndeliveredFirstPromptIsReportedAndTheSessionKept`,
  `TestPendingRoleSessionIsStillBoundAndReported`) + 통합 `tests/integration/roles_sc2.py`.

### 시나리오 3: 세션은 시작할 때의 버전으로 자기 역할만 읽는다
- **사전 조건**: 첫 버전으로 시작한 역할 세션
- **실행 단계**: API 키와 그 세션 번호로 `role_get` → 새 버전 저장 → 다시 `role_get` → 다른 역할·버전 요청
- **기대 결과**: 두 번 모두 첫 버전의 같은 내용, 다른 역할·버전은 도구 에러
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestSessionReadsOnlyItsOwnPinnedRole`,
  `TestOwnerListsRolesAndReadsAnyVersion`) + 통합 `tests/integration/roles_sc3.py`.

### 시나리오 4: 소유자도 역할 세션도 아닌 호출자는 거부된다
- **사전 조건**: API 키, 묶이지 않은 세션 번호
- **실행 단계**: 키만으로 두 도구와 `ping`, 세션 번호를 붙여 두 도구
- **기대 결과**: 두 도구 모두 이유를 담은 도구 에러, `ping` 정상
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/roles/roles_test.go` (`TestCallerIsBelievedOnlyWhereItCannotBeForged`) +
  `internal/server/roles_test.go` (`TestRoleSessionsAreStartedByTheOwnerForKnownWork`) + 통합
  `tests/integration/roles_sc4.py`.

### 시나리오 5: 도구 표기와 미설정 시 도구 에러
- **사전 조건**: 백엔드를 붙이지 않은 배포
- **실행 단계**: `tools/list`로 표기 확인 → 두 도구 호출 → `ping`
- **기대 결과**: `role_get`만 읽기 전용, 두 도구 모두 「roles unavailable」 도구 에러, `ping` 정상
- **검증 AC**: AC5
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleToolsWithoutAStoreAreUnavailable`,
  `TestRoleToolsRejectBadArguments`) + 통합 `tests/integration/roles_sc5.py`.

### 시나리오 6: 역할 세션은 역할의 최신 권한이 여는 도구만 부른다
- **사전 조건**: 내용과 작업 종류만 있고 권한이 없는 역할, 그 역할로 시작한 세션
- **실행 단계**: 세션에서 `tools/list`·`ping` → 관리 화면에서 도구 셋(`ping`·`session_list`·`session_write`)을
  등급 0으로 저장 → 목록·`ping`·`session_write` → 등급 1로 저장 → 목록·`role_get` → 낡은 판과 등급 2로 저장
- **기대 결과**: 권한 없이는 `role_get`만 보이고 `ping`은 「no permission written」. 등급 0에서는 읽기 도구
  둘만 더해지고 `session_write`는 등급·판을 적은 거부. 등급 1에서는 `session_write`가 보이고 `role_get`이 판 2·
  등급 1·도구 넷을 돌려준다. 낡은 판과 등급 2는 422. 역할 없는 세션과 소유자의 목록은 그대로다
- **검증 AC**: AC6
- **자동화**: Go 단위 `internal/server/role_permissions_test.go` (`TestRoleWithoutPermissionMayOnlyReadItsRole`,
  `TestGradeZeroOpensOnlyTheReadOnlyToolsOfTheList`, `TestUnreadablePermissionRefusesTheRoleSession`) +
  `internal/roles/roles_test.go` (`TestPermissionIsStoredSortedAndOnce`) + `internal/admin/roles_test.go`
  (`TestRolesPageShowsThePermission`) + 통합 `tests/integration/roles_sc6.py`.

### 시나리오 7: 변경 제안은 사람이 승인해야 제안 그대로 반영된다
- **사전 조건**: 내용 1판만 있는 역할, 주 배포의 실 PocketAide(요청 주인 e2e-primary, 자동 응답 없음)
- **실행 단계**: 소유자가 새 버전을 제안 → PocketAide 의 대기 요청을 승인 → `role_get` 폴링 → 다음 버전을 제안 →
  거절 → 관리 화면과 `role_get`
- **기대 결과**: 제안은 `pending`·기준 1로 돌아오고 그 자리에서는 바뀌지 않는다. 요청 본문에 전후 차이가 있다.
  승인 뒤 2판이 제안한 내용 그대로 현재 버전이 된다. 거절한 제안은 관리 화면에서 `rejected`이고 내용은 2판 그대로다
- **검증 AC**: AC7
- **자동화**: Go 단위 `internal/server/role_changes_test.go` (`TestVersionProposalIsAskedAndLeftPending`,
  `TestAutoApprovedProposalIsRefused`, `TestPermissionProposals`, `TestProposalRefusals`) +
  `internal/roles/changes_test.go` (`TestChangeIsCheckedBeforeAnyoneIsAsked`, `TestNarrows`,
  `TestApprovedChangeIsClaimedAppliedAndSettled`, `TestChangeWhoseBaseMovedFails`) + 통합 `tests/integration/roles_sc7.py`.
