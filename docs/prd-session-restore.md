# PRD: session_restore

동결(`snapshot`)된 session-platform 세션을 새 파드로 되살리는 도구. `session_read`·`session_write`는
동결된 세션을 되살리지 않고 이 도구를 먼저 부르라며 거부하므로, 동결된 세션을 다시 쓰는 길은 이것
하나다.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 제어면의 `POST /api/v1/sessions/{id}/switch`
  (session-platform AC-C4)를 도구로 연다. 유휴 동결이나 `session_archive`로 잠든 세션을 같은 id로
  다시 깨운다.
- **V3: 안전한 운영(Safe-by-default)** — 복원은 새 파드의 이미지 pull·노드 증설·아카이브 적용을
  기다리므로 엣지 유휴 타임아웃보다 오래 걸릴 수 있다. 읽기·쓰기에 숨은 부수 효과로 두면 그 호출이
  시간 초과로 실패하고 복원도 반쯤 끊겼다(PR325 담당 세션, 2026-11-13). 복원을 전용 도구로 떼어
  `session_create`·`session_archive`처럼 pending으로 답하게 해, 오래 걸리는 복원도 호출자가 다룰 수
  있는 결과로 끝난다. 거부 사유를 구분해 전달하고, 미설정 시 graceful 거부가 기본값이다.

## 도구 개요
- 입력: `id`(필수 — 되살릴 세션의 id)
- 동작: 제어면에 switch를 요청한다. 제어면은 동결된 세션의 파드를 새로 세우고 아카이브(파일·대화
  기록·누적 출력)를 적용해 같은 id의 `active` 세션으로 돌려준다. 동결 전 출력 커서는 그대로 유효하다.
  `idle` 세션은 승격만 되고, `active` 세션은 그대로 돌아온다. 제어면은 호출자가 먼저 떠나도 복원을
  끝까지 진행한다(session-platform AC-A4).
- 반환: 되살아난 세션(`session` — `session_list`와 같은 필드, `pod` 있음). 대기 상한(약 20초) 안에
  끝나지 않으면 `pending: true`·`session`(`id`·`state: "restoring"`)·`message`를 `isError=false`로
  돌려주고, 복원은 요청과 떼어 낸 맥락에서 끝까지 진행된다.
- 서버 요구 설정: `SESSION_PLATFORM_ENDPOINT` (세션 도구 공유)
- 어노테이션: `readOnlyHint=false`, `destructiveHint=false`, `idempotentHint=true`,
  `openWorldHint=true`
  (destructive=false: 세션의 상태와 출력을 지우지 않고 되살린다.
  idempotent=true: 이미 `active`인 세션에 다시 부르면 같은 세션을 그대로 돌려준다)
- 승인 게이트: 대상 밖이다. 제어면 API 호출이지 쿠버네티스 권한을 행사하지 않으므로
  `prd-approval-gate`의 정의 범위 밖이다(`session_archive`·`session_recover`와 같은 자리).
- 범위: 테넌트 토큰을 싣는 서버(`prd-session-create` AC5)는 제어면에서 그 테넌트로 보이므로 자기
  테넌트 소속 세션만 되살릴 수 있다. 파드를 잃어 기록이 정리된 세션은 `session_recover`의 몫이다.

> **구현 상태(2026-11-13)**: `internal/sessionplatform`의 `RestoreSession`과 `internal/mcp`의
> `session_restore` 등록·디스패치가 이 PRD와 같은 변경에서 착지했다. 같은 변경이 `session_read`·
> `session_write`가 동결된 세션을 거부하게 바꿨다(`prd-session-read` AC2, `prd-session-write` AC2).
> 제어면이 호출자가 떠나도 복원을 끝까지 진행하는 것은 dlddu/session-platform#236(AC-A4 확장)이다.
> 시나리오별 자동화 현황은 `test-session-restore.md`의 각 「자동화」 필드가 말한다.

## Acceptance Criteria

### AC1: 동결된 세션의 복원
- **설명**: `snapshot` 세션의 id로 호출하면 같은 id의 세션이 `active`로 돌아오고 `pod`가 있다. 복원
  요청은 제어면에 한 번만 나가며, 목록·읽기·쓰기·생성·삭제·동결은 부르지 않는다. 이미 `active`인
  세션에 부르면 오류 없이 같은 세션을 돌려준다. 되살아난 세션은 `session_read`가 동결 전 출력을
  돌려준다.
- **달성 가치**: V5
- **검증 방법**: 출력에 마커 줄이 있는 세션을 동결한 뒤 복원하면 결과가 같은 id의 `active` 세션이고
  새 파드가 있으며, `session_list`에서 `active`로 보이고, 다시 복원해도 같은 결과이며, offset 0
  `session_read`가 마커 줄을 돌려준다.

### AC2: 긴 복원의 pending 응답
- **설명**: 복원이 대기 상한(엣지의 30초 유휴 타임아웃 아래인 약 20초) 안에 끝나지 않으면 도구는
  오류가 아니라 `pending: true`와, `session_list`에서 `active`를 기다리라는 안내 `message`로 답한다.
  복원은 요청 맥락이 끊겨도 취소되지 않고 끝까지 진행되며, 제어면 요청은 여전히 한 번이다.
- **달성 가치**: V3
- **검증 방법**: 제어면 응답을 대기 상한보다 늦추면 도구가 상한 안에 pending으로 답하고, 그 뒤 제어면
  호출이 끝까지 완료된다.

### AC3: 거부 응답의 구분 전달
- **설명**: 제어면이 거부한 이유가 호출자에게 구분되어 전달된다 — 없는 id(not found: 지워졌거나
  없었거나 다른 테넌트의 세션), 다른 수명주기 작업이 세션을 잡고 있음(conflict: 이미 진행 중인 복원일
  수 있고, 그 작업이 끝난 뒤 재시도할 가치가 있다), 지금은 복원할 수 없음(unavailable: 그 타입의
  아카이브가 꺼졌거나 로그인 슬롯이 없다)이 서로, 그리고 제어면 장애와 다르게 읽힌다. not found는
  재시도를 권하지 않는다. `id`가 없거나 문자열이 아니면 제어면에 요청을 보내기 전에 인자 오류로
  거부된다.
- **달성 가치**: V3
- **검증 방법**: 없는 id·제어면 409·503을 각각 재현해 서로 다른 도구 에러로 읽히는지, 살아 있는
  세션의 복원이 같은 파드의 `active` 세션을 돌려주는지 확인한다.

### AC4: 도구 표기
- **설명**: `tools/list`에서 이 도구가 `readOnlyHint=false`, `destructiveHint=false`,
  `idempotentHint=true`, `openWorldHint=true`로 광고되고 `id`를 필수 인자로 받는다.
- **달성 가치**: V3
- **검증 방법**: `tools/list` 응답의 어노테이션과 `required`를 확인한다.

### AC5: 미설정 시 graceful 거부
- **설명**: `SESSION_PLATFORM_ENDPOINT`가 없으면 unavailable 류 에러를 반환하며, 서버
  기동·다른 도구에는 영향을 주지 않는다.
- **달성 가치**: V3
- **검증 방법**: 관련 env가 비어 있을 때 unavailable 에러가 반환되고 서버는 계속 동작한다.

### AC6: 메모리 등급 옵션으로 복원 등급을 바꾼다
- **설명**: `memoryMultiplier`(선택, 1·2·4·8·16·32 중 하나인 정수)는 복원으로 새로 뜨는 파드의 메모리
  등급을 정하는 제어면 옵션이고(session-platform `control-plane/api/openapi.yaml`의
  `RestoreRequest.memoryMultiplier`), `POST /api/v1/sessions/{id}/switch` 본문에 **받은 값 그대로**
  실린다. 워크로드 컨테이너 메모리 request/limit은 플랫폼 기본값의 그 배수가 되고, 1은 기본값으로
  되돌린다 — 낮추는 요청이므로 1도 본문에 싣는다. 생략하면 본문 없이 보내 지금까지와 같다.
  1·2·4·8·16·32이 아닌 값은 제어면에 보내기 **전에** 인자 오류(`-32602`)로 거부한다. 동결되지 않은 세션에
  다른 등급을 요청하면 제어면이 422로 거부하고 아무것도 바꾸지 않으며, 도구는 그것을 인자 오류
  류의 도구 에러로 전한다. 세션은 바뀐 등급을 이후 복원에도 유지한다.
- **달성 가치**: V5
- **검증 방법**: `memoryMultiplier: 8`·`1`을 준 호출의 제어면 요청 본문에 같은 값이 있고, 생략한
  호출은 본문이 없으며, 문자열·3·0 같은 값은 요청 0건으로 `-32602`이고, 제어면의 422가 인자 오류
  류로 구분됨을 확인한다.
