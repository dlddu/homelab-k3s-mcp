# 테스트 문서: 역할 (role_get · role_session_start · role_change_request · role_task_create · role_task_get 공통)

## 검증 대상 AC
- AC1: agent-office가 답하지 않으면 역할 세션만 멈춘다 (PRD: roles)
- AC2: 시작한 역할 세션은 자기 역할을 갖고 첫 지시를 받는다 (PRD: roles)
- AC3: 세션은 시작할 때의 버전으로 자기 역할만 읽는다 (PRD: roles)
- AC4: 소유자도 역할 세션도 아닌 호출자는 거부된다 (PRD: roles)
- AC5: 도구 표기와 미설정 시 도구 에러 (PRD: roles)
- AC6: 역할 세션은 agent-office가 지금 허락하는 도구만 부른다 (PRD: roles)
- AC7: 변경 제안은 agent-office 화면에서 승인해야 반영된다 (PRD: roles)
- AC8: 작업은 도구로 맡기고 읽는다 (PRD: roles)

상대는 운영과 같은 이미지의 agent-office(`tests/k8s/kind/agent-office.yaml`)이고, 역할은 그 화면에서 만든다. 주
배포는 인증을 끄고 돌아, 세션 헤더가 없는 호출은 소유자이고 있는 호출은 그 세션이다. API 키 호출자는 tenancy
변형(`tests/k8s/kind/tenancy-variant.yaml`)으로 본다. 제어면 픽스처가 띄우는 세션은 `shell`뿐이라 첫 지시는 셸
명령이다. 권한의 판단과 제안의 반영 규칙은 agent-office 레포의 테스트가 본다.

## 테스트 시나리오

### 시나리오 1: agent-office가 답하지 않으면 역할 세션만 멈춘다
- **사전 조건**: `ping`이 열린 역할의 세션 하나, 역할 없는 세션 하나
- **실행 단계**: 역할 세션에서 `ping` → agent-office를 0으로 내림 → 두 세션에서 `ping`, 역할 세션에서 `tools/list` →
  다시 올리고 역할 세션에서 `ping`
- **기대 결과**: 내려가 있는 동안 역할 세션은 이유를 적은 도구 에러를 받고 목록에는 `role_get`만 보인다. 역할 없는
  세션의 `ping`은 정상이다. 다시 올리면 역할 세션도 정상이다
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestWithoutAnAnswerOnlyRoleSessionsStop`) +
  `internal/agentoffice/agentoffice_test.go` (`TestClientSpeaksToAgentOffice`) + 통합
  `tests/integration/roles_sc1.py`.

### 시나리오 2: 시작한 역할 세션은 자기 역할을 갖고 첫 지시를 받는다
- **사전 조건**: 내용과 작업 종류가 있는 역할
- **실행 단계**: 작업 종류와 첫 지시로 시작 → 출력 읽기 → 그 세션으로 `role_get` → 모르는 작업 종류로 시작
- **기대 결과**: 역할·버전과 `sent: true`, 역할 세션으로 표시된 세션(`session.role: true`), 지시의 출력, 세션이
  읽은 자기 역할. 모르는 작업 종류는 도구 에러이고
  세션이 생기지 않는다
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleSessionStartShowsTheSessionAsSessionListDoes`,
  `TestSlowRoleSessionIsPendingAndReportedLater`) + 통합 `tests/integration/roles_sc2.py`.

### 시나리오 3: 세션은 시작할 때의 버전으로 자기 역할만 읽는다
- **사전 조건**: 첫 버전으로 시작한 역할 세션
- **실행 단계**: API 키와 그 세션 번호로 `role_get` → 새 버전 저장 → 다시 `role_get` → 다른 역할·버전 요청
- **기대 결과**: 두 번 모두 첫 버전의 같은 내용, 다른 역할·버전은 도구 에러
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleToolsPassTheCallOnAndTheAnswerBack`) + 통합
  `tests/integration/roles_sc3.py`.

### 시나리오 4: 소유자도 역할 세션도 아닌 호출자는 거부된다
- **사전 조건**: API 키, 묶이지 않은 세션 번호
- **실행 단계**: 키만으로 두 도구와 `ping`, 세션 번호를 붙여 두 도구
- **기대 결과**: 두 도구 모두 이유를 담은 도구 에러, `ping` 정상
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleCallerIsBelievedOnlyWhereItCannotBeForged`) + 통합
  `tests/integration/roles_sc4.py`.

### 시나리오 5: 도구 표기와 미설정 시 도구 에러
- **사전 조건**: agent-office를 붙이지 않은 배포
- **실행 단계**: `tools/list`로 표기 확인 → 두 도구 호출 → `ping`
- **기대 결과**: `role_get`만 읽기 전용, 두 도구 모두 「roles unavailable」 도구 에러, `ping` 정상
- **검증 AC**: AC5
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleToolsWithoutAgentOfficeAreUnavailable`,
  `TestRoleToolsRejectBadArguments`) + 통합 `tests/integration/roles_sc5.py`.

### 시나리오 6: 역할 세션은 agent-office가 지금 허락하는 도구만 부른다
- **사전 조건**: 내용과 작업 종류만 있고 권한이 없는 역할, 그 역할로 시작한 세션
- **실행 단계**: 세션에서 `tools/list`·`ping` → agent-office 화면에서 도구 셋(`ping`·`session_list`·`session_write`)을
  등급 0으로 저장 → 목록·`ping`·`session_write` → 등급 1로 저장 → 목록·`role_get`
- **기대 결과**: 권한 없이는 `role_get`만 보이고 `ping`은 「no permission written」. 등급 0에서는 읽기 도구
  둘만 더해지고 `session_write`는 등급·판을 적은 거부. 등급 1에서는 `session_write`가 보이고 `role_get`이 판 2·
  등급 1·도구 넷을 돌려준다
- **검증 AC**: AC6
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleSessionIsHeldToAgentOfficesAnswer`) + 통합
  `tests/integration/roles_sc6.py`.

### 시나리오 7: 변경 제안은 agent-office 화면에서 승인해야 반영된다
- **사전 조건**: 내용 1판만 있는 역할
- **실행 단계**: 소유자가 새 버전을 제안 → `role_get` → 화면에서 승인 → `role_get` → 다음 버전을 제안 → 거절 →
  `role_get`
- **기대 결과**: 제안은 `pending`·기준 1로 돌아오고 그 자리에서는 바뀌지 않는다. 승인하면 2판이 제안한 내용 그대로
  현재 버전이 된다. 거절하면 2판 그대로다
- **검증 AC**: AC7
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleToolsPassTheCallOnAndTheAnswerBack`) + 통합
  `tests/integration/roles_sc7.py`.

### 시나리오 8: 작업은 도구로 맡기고 읽는다
- **사전 조건**: 내용과 작업 종류가 있는 역할
- **실행 단계**: 역할 없는 세션이 검증을 끈 작업을 맡김 → 소유자가 번호로 읽고 목록을 읽음 → 완료 기준이 없는 작업과
  모르는 작업 종류로 맡김
- **기대 결과**: 번호와 상태가 바로 돌아오고, 읽은 작업에 목표·완료 기준·맡긴 세션이 그대로 있다. 뒤의 둘은 이유를
  담은 도구 에러다. 제어면 픽스처에는 에이전트 세션이 없어 작업은 진행되지 않는다
- **검증 AC**: AC8
- **자동화**: Go 단위 `internal/server/roles_test.go` (`TestRoleToolsPassTheCallOnAndTheAnswerBack`) + 통합
  `tests/integration/roles_sc8.py`.
