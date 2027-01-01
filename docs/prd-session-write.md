# PRD: session_write

session-platform 세션의 워크로드에 입력을 주입하는 도구.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 제어면의 `POST /api/v1/sessions/{id}/write`를
  도구로 열어, 오래 걸리는 작업을 세션에 맡기고 대화를 이어갈 수 있게 한다.
- **V3: 안전한 운영(Safe-by-default)** — 세션 워크로드에서 임의 동작을 유발할 수 있음을
  `destructiveHint`로 명시하고, 거부 응답을 구분해 전달하며, 미설정 시 graceful 거부가
  기본값이다.

## 도구 개요
- 입력: `id`(필수 — 세션 id), `payload`(필수 — 주입할 입력), `toolApprovals`(선택 —
  `claude-code` 턴의 도구 호출을 세션 소유자의 결정에 건다, 생략 시 걸지 않는다, AC6),
  `turnKey`(선택 — 이 write가 만드는 턴에 호출자가 붙이는 이름, AC1 — 1~128자의 영문자·숫자·`_`·`-`
  만 받는다(`^[A-Za-z0-9_-]{1,128}$`), 그 밖의 형식은 제어면에 보내기 전에 `-32602`로 거절한다)
- 동작: 제어면에 write를 요청한다. 워크로드 타입에 따라 의미가 다르다 — `shell`은 PTY
  stdin 주입(명령·키 입력), **에이전트 타입(`claude-code`·`codex-chat`·`codex-task`·
  `minimax-code`)은 프롬프트 1회 실행을 큐에 넣는다** — 프롬프트는 한 번에 하나씩, 쓴
  순서대로 돈다. 두 종류 모두 **비블로킹**으로 반환하므로, 실행 결과는 이후 `session_read`로
  회수한다.
- 반환: `path`(어느 상태 분기로 처리됐는지), 처리 후 세션 상태. 제어면이 접수 영수증을 반환하면 해당 `ticket`과 `accepted_seq`를 전달한다. 이 영수증은 접수 시점을 나타내며, 종료와 최종 답변은 이후 read에서 확인한다. `turnKey`를 준 write는 세션이 그 키를 기억했다는 표시로 `turn_key`를, 이미 받은 키였으면 `replayed: true`를 함께 전달한다.
- 서버 요구 설정: `SESSION_PLATFORM_ENDPOINT` (session_list와 공유)
- 어노테이션: `readOnlyHint=false`, `destructiveHint=true`, `idempotentHint=false`,
  `openWorldHint=true`
  (destructive=true: 주입된 입력이 세션 안에서 임의의 명령·프롬프트로 실행된다.
  idempotent=false: `turnKey` 없는 같은 payload 재전송은 같은 동작을 한 번 더 실행한다)

> **구현 상태(2026-09-04)**: 도구 계층은 구현됐다 — `internal/sessionplatform`의
> `WriteSession`(제어면 `POST /api/v1/sessions/{id}/write` 클라이언트)과 `internal/mcp`의
> `session_write` 등록·디스패치이며, AC1~AC5가 Go 단위로 검증된다. 이 PRD 작성 시점
> (2026-08-12)에 클러스터에서 제거돼 있던 session-platform 배포도 2026-09-03에 복구됐다.
> 통합 e2e(`tests/integration/`)는 아직 미작성이며, 그 축의 소유자는 AC ↔ e2e 1:1 렌즈다
> (`docs/doc-tracker/`의 e2e 렌즈 절).

## Acceptance Criteria

### AC1: 워크로드 입력 주입
- **설명**: `payload`가 대상 세션의 워크로드에 전달된다. `shell`은 PTY stdin으로 주입되어
  실행되고, **에이전트 타입(`claude-code`·`codex-chat`·`codex-task`·`minimax-code`)은 프롬프트
  1회 실행이 큐에 적재된다** — 프롬프트는 한 번에 하나씩, 쓴 순서대로 돈다. 호출은 실행 완료를
  기다리지 않고 반환하며, 산출물은 `session_read`의 누적 출력으로 관측된다. `turnKey`를 주면 그대로 제어면에
  싣고, 같은 키를 다시 썼을 때 턴을 하나만 만드는 일은 세션이 한다(session-platform
  `docs/test/state-api.md` AC-C3). `turnKey`는 1~128자의 영문자·숫자·`_`·`-`(`^[A-Za-z0-9_-]{1,128}$`)
  만 받는다 — 공백이 든 키·빈 문자열·숫자처럼 문자열이 아닌 값은 형식에 맞지 않는 키라 제어면에
  보내기 전에 `-32602`로 거부한다(요청 자체가 나가지 않는다).
- **달성 가치**: V5
- **검증 방법**: shell 세션에 명령을 write한 뒤 read로 그 명령의 출력이 누적 출력에
  나타남을 확인한다. claude-code 세션에 프롬프트를 write하면 즉시 반환되고, 이후 read에서
  응답 텍스트가 누적된다. 에이전트 타입 세션에서는 프롬프트가 큐에 적재되어 한 번에 하나씩
  쓴 순서대로 돈다 — 연속한 두 프롬프트 중 두 번째는 첫 번째가 끝난 뒤에 돐다.

### AC2: 상태 분기 처리와 노출
- **설명**: `active`는 직접, `idle`은 승격 후 적용한다. **`snapshot`은 되살리지 않고 거부한다**
  (*2026-11-13 개정 — 전에는 복원 후 적용했다*): 도구가 먼저 세션 기록을 수동적으로 조회해
  `snapshot`이면 제어면 write를 보내지 않고, `session_restore`를 먼저 부르라는 도구 에러로 답한다.
  복원은 새 파드·아카이브를 기다려 엣지 유휴 타임아웃을 넘길 수 있고, write 안에 숨은 복원이 시간
  초과로 끊기면 쓰기도 복원도 끝나지 않았기 때문이다 — 복원은 pending으로 답하는 `session_restore`
  하나의 몫이다(`prd-session-restore`). 도구는 어느 분기로 처리됐는지(`path`)와 처리 후 상태를 결과에
  포함해 유휴 승격이 호출자에게 드러나게 한다. 조회와 write 사이에 세션이 동결되는 경합에서는 제어면이
  예전처럼 복원 후 적용한다.
- **달성 가치**: V3
- **검증 방법**: `active`·`idle` 세션에 각각 write하여 반영되고 `path`가 실제 분기와 일치하며 호출 후
  상태가 `active`로 보고된다. `snapshot` 세션에 write하면 `session_restore`를 가리키는 도구 에러가
  나고 제어면 write가 나가지 않으며 세션은 `snapshot` 그대로다.

### AC3: 파괴적 작업 표기
- **설명**: `tools/list`에서 이 도구가 `destructiveHint=true`(및 `readOnlyHint=false`)로
  광고된다. 주입된 입력은 세션 안에서 임의 명령·프롬프트로 실행되므로 되돌릴 수 없는 부수
  효과를 낼 수 있다.
- **달성 가치**: V3
- **검증 방법**: `tools/list` 응답의 어노테이션이 destructiveHint=true, readOnlyHint=false다.

### AC4: 거부 응답의 구분 전달
- **설명**: 제어면이 거부한 이유가 호출자에게 구분되어 전달된다 — 없는 세션(not found),
  페이로드 상한 초과(**상한은 워크로드 타입별** — `claude-code` 프롬프트 1 MiB), 프롬프트 큐
  포화(잠시 후 재시도 가능), 출력 쿼터 소진(기존 출력은 계속 읽을 수 있으나 새 쓰기는
  거부됨). 재시도가 의미 있는 거부와 그렇지 않은 거부가 메시지에서 구별된다.
- **달성 가치**: V3
- **검증 방법**: 각 거부 상황에서 서로 다른 사유가 담긴 도구 에러가 반환되고, 큐 포화·쿼터
  소진의 경우 기존 세션 출력은 `session_read`로 계속 조회된다.

### AC5: 미설정 시 graceful 거부
- **설명**: `SESSION_PLATFORM_ENDPOINT`가 없으면 unavailable 류 에러를 반환하며, 서버
  기동·다른 도구에는 영향을 주지 않는다.
- **달성 가치**: V3
- **검증 방법**: 관련 env가 비어 있을 때 unavailable 에러가 반환되고 서버는 계속 동작한다.

### AC6: claude-code 턴의 도구 승인 선택을 그대로 전달한다
- **설명**: `toolApprovals`(선택)는 그 write 가 큐에 넣는 **`claude-code` 한 턴**의 도구 호출을 **세션
  소유자의 결정**에 거는 선택이고, 제어면의 `POST /api/v1/sessions/{id}/write` 본문에 `payload` 옆에
  실린다(session-platform `docs/prd/claude-code-workload.md` AC-E2 「턴 중 도구 승인」). `true`면 그 턴은
  정책이 허용하는 호출마다 멈춰 소유자의 승인·거절을 기다리고, 기다리는 호출을
  읽고 결정하는 도구는 이 서버에 없다 — 채팅 매니저 세션이 `platform` MCP 의 `session_tool_approvals`·
  `session_tool_approval_decide`로 한다(session-platform `docs/prd/codex-workload.md` AC-J10). 그 턴에만 적용된다 —
  선택 없는 다음 write 는 다시 플랫폼의 방식으로 돈다. **정책을 넓히지 않는다**: 정책이 거부하는 호출은
  사람에게 가지 않고 그대로 거부된다. 생략·`false`·`null`은 모두 요청 본문에 필드가 없는 같은 요청이다.
  타입별 허용(`claude-code` 밖 타입의 거부)은 이 서버가 갖지 않고 제어면이 판정하며, 그 400은 AC4 의 다른
  거부처럼 `invalid argument`로 전달되고 제어면은 활성화 **전에** 거부하므로 거부된 write 가 스냅샷을
  복원하지 않는다. 불리언이 아닌 값은 제어면에 보내기 **전에** 인자 오류(`-32602`)로 거부한다 — 턴이
  조용히 선택 없이 도는 일이 없어야 한다. `tools/list` 의 입력 스키마는 이 인자를 `boolean`으로 광고하고,
  철회된 `permissionMode`는 더 이상 광고하지 않는다.
- **달성 가치**: V5
- **검증 방법**: `toolApprovals: true` 를 준 호출의 제어면 요청 본문에 `"toolApprovals":true` 가 있고,
  생략·`null`·`false` 호출의 본문에는 그 필드가 없으며, 문자열·숫자는 요청 0건으로 `-32602` 이고,
  `tools/list` 의 `toolApprovals` 스키마가 `boolean` 이고 `permissionMode` 가 없음을 확인한다.

> *2026-11-16 개정*: 이 AC 는 본래 `permissionMode`(`auto`·`acceptEdits`)를 전달했다. session-platform 이
> 2026-11-15 턴 단위 권한 모드 선택을 철회해(모든 턴이 `auto` 고정) 그 인자는 제어면에 존재하지 않게 됐고,
> 같은 자리에 들어온 턴의 유일한 선택이 `toolApprovals` 다.
