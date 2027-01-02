# PRD: session_read

session-platform 세션의 누적 워크로드 출력을 오프셋 커서로 읽는 도구.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 제어면의 `POST /api/v1/sessions/{id}/read`를
  도구로 열어, 세션에 맡겨 둔 작업의 결과를 대화에서 바로 회수한다.
- **V3: 안전한 운영(Safe-by-default)** — 읽기가 유발하는 상태 전이(유휴 승격)를 결과에 명시적으로
  드러내고, 오래 걸리는 스냅샷 복원은 읽기에 숨기지 않고 `session_restore`로 넘기며, 미설정 시
  graceful 거부가 기본값이다.

## 도구 개요
- 입력: `id`(필수 — 세션 id), `offset`(선택, 기본 0 — 이전 호출이 발급한 `nextOffset`), `ticket`(선택, 해당 세션의 write 영수증), `turnKey`(선택, write에 붙인 턴의 이름 — `ticket`과 함께 줄 수 없다. `session_write`와 같은
  형식(1~128자의 영문자·숫자·`_`·`-`)만 받고, 그 밖의 형식은 제어면 read가 나가기 전에
  `-32602`로 거절한다)
- 동작: 제어면에 read를 요청해 `offset` 이후 누적된 출력 텍스트와 다음 커서를 받는다.
  `offset=0`은 세션 시작 이후 전체 출력을 반환한다. 워크로드 타입에 따라 반환되는 것이
  다르다 — `shell`은 PTY stdout/stderr 병합분, **에이전트 타입(`claude-code`·`codex-chat`·
  `codex-task`·`minimax-code`)은 작업 전체의 로그가 아니라 대화 투영**이다: assistant 텍스트와
  진단, 플랫폼의 알림이 실린다. `codex-chat`·`codex-task`는 여기에 MCP 도구 호출이 한 줄씩
  더해지고 그 호출이 실패하면 그 오류도 한 줄로 실린다 — 다만 그들이 돌린 셸 명령이나 도구
  출력은 실리지 않는다(필요한 증거는 세션에게 되묻는다). 커서 규약(append-only 바이트
  오프셋·비파괴)은 모든 워크로드 타입이 동일하다.
- 반환: `payload`, `nextOffset`, `path`(어느 상태 분기로 처리됐는지), 처리 후 세션 상태. 제어면이 제공한 경우 페이지의 `turns` 및 요청 ticket 또는 `turnKey`에 해당하는 `turn`도 전달한다. 영수증은 발급한 실행에서만 풀리고, `turnKey`는 세션의 파드가 바뀐 뒤에도 풀린다. 턴의 turn_key·ticket·epoch·seq, 상태, 종료 시각과 최종 답변 원문으로 작업 결과를 대조할 수 있다.
  `turn_key`는 그 턴에 붙은 이름의 반향이라 `turnKey`로 찾은 턴은 요청한 키와 같다.
- 서버 요구 설정: `SESSION_PLATFORM_ENDPOINT` (session_list와 공유)
- 어노테이션: `readOnlyHint=false`, `destructiveHint=false`, `idempotentHint=true`,
  `openWorldHint=true`
  (readOnly=false: 제어면 read는 대상 세션을 먼저 `active`로 만든 뒤 읽으므로 유휴 승격이라는
  부수 효과가 있다. 다만 기존 출력을 소비·삭제하지 않으므로 파괴적이지는 않다)

> **구현 상태(2026-09-04)**: 구현됨. `internal/sessionplatform`의 `ReadSession`(제어면
> `POST /api/v1/sessions/{id}/read` 클라이언트)과 `internal/mcp`의 도구 등록·디스패치가
> AC1~AC4의 **도구 계층**을 담당하고, Go 단위 테스트가 이를 검증한다. 작성 시점(2026-08-12)의
> 선행 조건이던 "session-platform 배포가 클러스터에서 제거된 상태"는 2026-09-03 해소됐다
> (제어면 재배포 · `SESSION_PLATFORM_ENDPOINT` 배선 완료).
> AC2의 **실클러스터 절반**(스냅샷 세션이 read 한 번으로 실제 파드를 되살리는지)과 AC1~AC4의
> 통합 e2e는 아직 없다 — `docs/doc-tracker/`의 e2e 렌즈가 공백으로 계수한다.

## Acceptance Criteria

### AC1: 오프셋 커서 읽기
- **설명**: `offset` 이후 누적된 출력과 서버가 발급한 `nextOffset`을 반환한다. `offset=0`
  또는 미지정은 전체 출력을 반환하고, 직전 `nextOffset`으로 재호출하면 그 사이 새로 쌓인
  출력만 반환한다. 새 출력이 없으면 빈 payload와 동일한 커서를 반환한다. 읽기는 비파괴적
  이므로 같은 커서로 재호출하면 같은 구간을 다시 읽을 수 있다. **무엇이 누적되는지는
  워크로드 타입이 정한다** — `shell`은 PTY stdout/stderr 병합분이고, 에이전트 타입
  (`claude-code`·`codex-chat`·`codex-task`·`minimax-code`)은 작업 전체의 로그가 아니라
  **대화 투영**이다: assistant 텍스트와 진단, 플랫폼의 알림이 실리고 `codex-chat`·
  `codex-task`에는 MCP 도구 호출이 한 줄씩(실패하면 그 오류도 한 줄로) 더해진다. 그들이
  돌린 셸 명령과 도구 출력은 실리지 않으므로 증거는 세션에게 되묻어야 한다.
- **달성 가치**: V5
- **검증 방법**: `offset=0` 호출로 전체 출력을 받고, 반환된 `nextOffset`으로 재호출하면 빈
  payload가, 이후 새 출력이 쌓인 뒤 같은 커서로 호출하면 증분만 반환된다. 동일 커서 반복
  호출이 같은 구간을 반환한다. 에이전트 타입 세션에서는 누적 출력이 대화 투영(assistant
  텍스트·진단·플랫폼 알림)이고 `codex-chat`·`codex-task`에는 MCP 도구 호출이 한 줄씩
  실리지만 셸 명령·도구 출력은 실리지 않는다 — 커서 규약은 타입이 달라도 같다.

### AC2: 상태 분기 노출
- **설명**: 제어면 read는 대상 세션을 먼저 `active`로 만든 뒤 읽는다(`active`는 직접, `idle`은 승격
  후). **`snapshot` 세션은 되살리지 않고 거부한다**(*2026-11-13 개정 — 전에는 복원 후 읽었다*): 도구가
  먼저 세션 기록을 수동적으로 조회해 `snapshot`이면 제어면 read를 보내지 않고, `session_restore`를
  먼저 부르라는 도구 에러로 답한다. 복원은 새 파드·아카이브를 기다려 엣지 유휴 타임아웃을 넘길 수
  있고, 읽기 안에 숨은 복원이 시간 초과로 끊기면 읽기도 복원도 끝나지 않았기 때문이다 — 복원은
  pending으로 답하는 `session_restore` 하나의 몫이다(`prd-session-restore`). 도구는 어느 분기로
  처리됐는지(`path`)와 처리 후 세션 상태를 결과에 포함해, 유휴 승격이 호출자에게 드러나게 한다.
  조회와 read 사이에 세션이 동결되는 경합에서는 제어면이 예전처럼 복원 후 읽는다.
- **달성 가치**: V3
- **검증 방법**: `active`·`idle` 세션에 각각 호출해 결과의 `path`가 실제 분기와 일치하고 호출 후
  상태가 `active`로 보고된다. `snapshot` 세션에 호출하면 `session_restore`를 가리키는 도구 에러가 나고
  제어면 read가 나가지 않으며 세션은 `snapshot` 그대로다.

### AC3: 대상 부재·잘못된 커서의 명확한 처리
- **설명**: 존재하지 않는 세션 id는 not found로, 음수·비정수 `offset`은 잘못된 인자로
  구분되는 도구 에러를 반환한다. 어느 경우에도 세션 상태는 바뀌지 않는다.
- **달성 가치**: V3
- **검증 방법**: 없는 id 호출은 not found 계열 에러, 음수 offset 호출은 인자 검증 에러를
  반환하며, 호출 후 대상 세션의 상태·`lastAccess`가 변하지 않는다.

### AC4: 미설정 시 graceful 거부
- **설명**: `SESSION_PLATFORM_ENDPOINT`가 없으면 unavailable 류 에러를 반환하며, 서버
  기동·다른 도구에는 영향을 주지 않는다.
- **달성 가치**: V3
- **검증 방법**: 관련 env가 비어 있을 때 unavailable 에러가 반환되고 서버는 계속 동작한다.
