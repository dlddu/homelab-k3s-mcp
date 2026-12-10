# PRD: session_create

session-platform 제어면에 새 세션을 만드는 도구. 세션마다 전용 워크로드 파드가 프로비저닝되고,
만들어진 세션은 곧바로 `session_read`·`session_write`의 대상이 된다.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 제어면의 `POST /api/v1/sessions`를 도구로 열어,
  세션을 쓰려고 SPA나 포트포워딩을 거치지 않게 한다. 기존 세션 도구 3종은 이미 있는 세션만
  다룰 수 있었고, 세션을 새로 여는 것은 도구 밖의 일이었다.
- **V3: 안전한 운영(Safe-by-default)** — 잘못된 요청은 파드를 만들기 전에 거부되고, 생성이
  끝나기 전에 도구가 먼저 포기해 세션을 고아로 남기지 않으며, 미설정 시 graceful 거부가
  기본값이다.

## 도구 개요
- 입력: `name`(필수 — 공백만으로 된 이름은 거부), `workloadType`(선택 — **제어면이 제공하는
  타입 중 하나**, 생략 시 `shell`), `model`(선택 — 에이전트 타입 전용, 생략 시 제어면이
  `platform-default`로 기록), `plugins`(선택 — 플랫폼 마켓플레이스의 플러그인 이름 배열, 생략 시
  `codex-chat`만 배포의 기본 플러그인을 받고 나머지 타입은 플러그인 없이 뜬다, AC6)
- 워크로드 타입 목록은 이 서버가 갖지 않는다. 제어면의 `GET /api/v1/config`가 그 배포에서
  제공하는 타입(`workloadTypes[].type`)을 내려주므로, `shell` 밖의 타입이 오면 호출마다 그
  목록을 읽어 판정한다. 그래서 플랫폼에 타입이 늘어도(예: `minimax-code`) 이 서버는 바뀌지
  않고, 이미지가 배선되지 않은 타입은 플랫폼에 있어도 거부된다. `tools/list`의 `workloadType`
  스키마에는 열거를 두지 않는다 — 고정된 열거가 제어면과 어긋나는 것이 이 결정의 이유다.
  목록을 내려주지 않는 오래된 제어면이면 판정을 그 제어면의 400에 맡긴다.
- 동작: 제어면에 생성을 요청한다. 제어면은 전용 파드를 띄우고 그 파드의 워크로드 에이전트가
  응답할 때까지 기다린 뒤에야 응답하므로, 이 도구는 **블로킹**이다 — 반환된 세션은 이미
  `active`이고 `pod`를 가진다. 워크로드 타입은 생성 후 바꿀 수 없다.
- 반환: 만들어진 세션(`id`, `name`, `workloadType`, `state`, `pod`, `createdAt`,
  `lastAccess`, 플러그인을 고른 세션이면 `plugins`)
- 생성 대기 상한: 제어면의 파드 Ready 대기 기본값(2분)보다 넉넉한 **5분**. 도구가 제어면보다
  먼저 끊으면, 제어면이 띄운 파드는 남는데 호출자는 그 세션의 id를 받지 못한다.
- 서버 요구 설정: `SESSION_PLATFORM_ENDPOINT` (세션 도구 공유), 선택 `SESSION_PLATFORM_TOKEN_FILE`
  (세션 도구 공유 — 테넌트 신원, AC5)
- 어노테이션: `readOnlyHint=false`, `destructiveHint=false`, `idempotentHint=false`,
  `openWorldHint=true`
  (destructive=false: 기존 세션·출력을 바꾸지 않는 추가적 변경이다. idempotent=false: 같은
  인자로 다시 부르면 이름이 같은 세션이 하나 더 생기고 파드도 하나 더 뜬다 — 이름은 고유
  키가 아니다)
- 승인 게이트: 대상 밖이다. 제어면 API 호출이지 쿠버네티스 권한을 행사하지 않으므로
  `prd-approval-gate`의 정의 범위 밖이다(`session_write`와 같은 자리).

> **개정(2026-10-24)**: `workloadType`의 고정 열거(`shell`·`claude-code`·`approval-gated`)를
> 걷고 제어면의 타입 목록으로 판정하도록 바꿨다 — 플랫폼이 `minimax-code`를 더한 뒤에도 이
> 도구가 그 타입을 거부하고 있었기 때문이다.
>
> **구현 상태(2026-10-16)**: `internal/sessionplatform`의 `CreateSession`과 `internal/mcp`의
> `session_create` 등록·디스패치가 이 PRD와 같은 변경에서 착지했다. 시나리오별 자동화 현황은
> `test-session-create.md`의 각 「자동화」 필드가 말한다.

## Acceptance Criteria

### AC1: 세션 생성과 활성 상태 반환
- **설명**: 호출이 성공하면 제어면에 새 세션이 생기고, 도구는 그 세션의 워크로드 파드가 뜰
  때까지 기다린 뒤 `state=active`이고 `pod`를 가진 세션을 반환한다. 만들어진 세션은
  `session_list`에 나타나고, 반환 시점에 그 파드는 이미 존재한다. 이 서버가 제어면에 거는
  생성 요청의 대기 상한은 제어면의 파드 대기 상한보다 길다. 도구가 응답을 붙잡는 시간은 그보다
  짧게 끊으며, 그 안에 끝나지 않은 생성은 AC7이 다룬다.
- **달성 가치**: V5
- **검증 방법**: shell 세션을 생성한 뒤 반환된 세션이 `active`이고 `pod`를 가지며, 그 파드가
  네임스페이스에 실재하고, `session_list`가 같은 id를 열거함을 확인한다.

### AC2: 잘못된 요청은 아무것도 만들지 않는다
- **설명**: 이름이 비었거나 공백뿐인 요청과 문자열이 아닌 인자는 제어면에 요청을 보내기 전에
  인자 오류(`-32602`)로 거부된다. 제어면이 제공하지 않는 `workloadType`은 제어면의 타입
  목록(`GET /api/v1/config`)을 읽은 뒤 **생성 요청을 보내기 전에** `invalid argument` 도구
  에러로 거부되고, 그 메시지는 제공되는 타입을 나열한다. 제어면만 판정할 수 있는 거부(예:
  `shell` 세션에 `model` 지정)도 `invalid argument`로 구분되어 전달되며, 제어면 장애와 다르게
  읽힌다. 어느 경우든 세션도 파드도 생기지 않는다.
- **달성 가치**: V3
- **검증 방법**: 각 잘못된 요청 뒤 세션 목록과 세션 플랫폼 네임스페이스의 파드 집합이 호출
  전과 같다.

### AC3: 비파괴 추가 작업 표기
- **설명**: `tools/list`에서 이 도구가 `readOnlyHint=false`, `destructiveHint=false`,
  `idempotentHint=false`로 광고된다. 상태를 바꾸지만 기존 것을 지우거나 덮지 않으며, 재호출이
  새 세션을 하나 더 만든다는 사실이 어노테이션에 드러난다.
- **달성 가치**: V3
- **검증 방법**: `tools/list` 응답의 세 어노테이션이 위 값과 같다.

### AC4: 미설정 시 graceful 거부
- **설명**: `SESSION_PLATFORM_ENDPOINT`가 없으면 unavailable 류 에러를 반환하며, 서버
  기동·다른 도구에는 영향을 주지 않는다.
- **달성 가치**: V3
- **검증 방법**: 관련 env가 비어 있을 때 unavailable 에러가 반환되고 서버는 계속 동작한다.

### AC5: 세션 도구는 이 서버의 테넌트로 말한다
- **설명**: `SESSION_PLATFORM_TOKEN_FILE`이 설정되면 세션 도구 다섯(`session_create`·`session_list`·
  `session_read`·`session_write`·`session_delete`)과 그 사전 조회(`GET /api/v1/config`)의 **모든** 제어면
  요청이 그 파일의 토큰을 `Authorization: Bearer`로 싣는다. 토큰은 이 서버 ServiceAccount의 projected
  토큰(audience `session-platform`)이고, 제어면은 그것으로 이 서버를 테넌트 `homelab-k3s-mcp`로 본다
  (session-platform `docs/prd/multitenancy.md` AC-K1) — 그래서 도구가 보고 만드는 세션은 그 테넌트의
  세션이고, 고를 수 있는 타입은 그 테넌트에 허용된 타입이다. kubelet이 토큰을 제자리에서 갈아 끼우므로
  파일은 **요청마다** 다시 읽는다. 기동 때 파일이 없거나 비어 있으면 세션 도구는 unavailable로 거부되고
  (AC4와 같은 자리), 호출 시점에 읽지 못하면 그 호출은 **요청을 보내지 않고** unavailable로 실패한다 —
  토큰 없는 요청은 제어면에서 모든 테넌트의 세션을 보는 운영자가 되므로, 토큰이 빠진 채로 떨어지지
  않는다. 제어면의 401·403은 이 서버의 테넌트 신원이 거절됐다는 메시지로 전달된다. 변수가 비어 있으면
  지금처럼 토큰 없이 부른다(프리뷰·테넌시 이전 제어면).
- **달성 가치**: V3
- **검증 방법**: 토큰 파일을 둔 서버의 세션 도구 호출 전부가 그 토큰을 싣고, 파일을 바꾼 뒤의 호출은
  새 토큰을 실으며, 파일이 사라진 뒤의 호출은 요청 0건으로 실패하고, 변수가 없으면 헤더가 없음을
  확인한다.

### AC6: 세션 플러그인 선택을 그대로 전달한다
- **설명**: `plugins`(선택)는 그 세션이 받을 마켓플레이스 플러그인 이름의 배열이고, 제어면의
  `POST /api/v1/sessions`에 **받은 순서 그대로** 실린다(session-platform `docs/prd/session-plugins.md`
  AC-L1). 지정하면 그 목록이 세션의 플러그인 전부다 — `codex-chat`의 기본 플러그인도 **대체**한다. 생략하면 요청 본문에
  필드가 없고 타입 기본값이 적용된다 — 2026-11-12부터 기본값은 `codex-chat`에만 있고(배포의 `CODEX_PLUGINS`),
  `claude-code`·`codex-task`·`minimax-code`는 플러그인 없이 뜬다(session-platform #231). 이름의 형식·개수·중복과 타입별 허용(`shell`·`approval-gated` 거부)은
  이 서버가 갖지 않고 제어면이 판정한다 — 그 400은 AC2처럼 `invalid argument`로 전달된다. `null`은 다른 인자와 같이
  생략으로 읽는다(이 도구의 인자 규약 — 제어면 API의 `null` 거부와 다르다). 다만 빈 배열은
  요청 본문에서 사라져 조용히 「기본값」이 되므로, 배열이 아닌 값·문자열이 아닌 원소와 함께 제어면에 보내기
  **전에** 인자 오류(`-32602`)로 거부한다. 반환된 세션은 선택이 있으면 `plugins`를 담는다.
- **달성 가치**: V5
- **검증 방법**: `plugins`를 준 호출의 제어면 요청 본문에 같은 배열이 같은 순서로 있고 반환 세션의
  `plugins`가 그 배열이며, 생략한 호출의 본문에는 `plugins`가 없고, 빈 배열·문자열·숫자 원소는 요청
  0건으로 `-32602`임을 확인한다.

### AC7: 오래 걸리는 생성은 끊지 않고 「준비 중」으로 답한다
- **설명**: 세션의 도구 호출은 공개 경계(엣지 프록시)를 거쳐 이 서버에 닿고, 그 경계는 30초 동안
  아무 바이트도 오가지 않는 연결을 끊는다. 제어면은 파드가 Ready가 될 때까지 생성 요청을 붙잡으므로,
  파드가 노드 증설을 기다리면 응답은 30초를 넘는다. 그래서 도구는 응답을 **약 20초**(`WithSessionCreateWait`,
  기본 20초)까지만 붙잡는다. 그 안에 제어면이 답하면 AC1처럼 그 결과를 돌려준다. 답이 없으면
  `isError=false`로 `pending: true`, `state: "starting"`인 세션(이름·`workloadType`)과, 같은 이름을
  `session_list`에서 확인하라는 `message`를 돌려준다 — 이것은 실패가 아니므로 에러로 표시하지 않는다.
  제어면에 건 생성 요청은 **호출자의 연결과 분리되어**(요청의 값, 즉 테넌트 신원은 유지) 제어면이 답할
  때까지 이어진다. 이전에는 경계가 연결을 끊으면 그 취소가 제어면 요청까지 번져 제어면이 만들던 파드를
  지웠고, 재시도마다 노드 증설만 일으키고 아무것도 남기지 않았다. 늦게 끝난 생성의 결과는 이 서버
  로그에 `session_create finished after the tool answered`로 남는다. *2026-11-11 추가*: 그 결말은
  `session_list`도 알려 준다. `pending`으로 답한 생성은 서버 메모리에 기록되고, `session_list` 결과의
  `pendingCreates`에 이름·`workloadType`·`startedAt`과 상태 — 제어면이 아직 답하지 않았으면 `starting`,
  만들어졌으면 `created`와 세션 `id`, 실패했으면 `failed`와 제어면의 오류 — 가 실리고, 끝난 항목에는
  그 끝난 시각 `finishedAt`(RFC3339)이 함께 실린다. 끝난 항목은 약 15분 뒤 사라지고, 끝나지 않은 항목은
  시작한 뒤 약 1시간이 지나도 제어면이 답하지 않으면 조용히 사라진다. 이 서버가 재시작되면 잊힌다.
  이전에는 호출자가 떠난 뒤 제어면이 생성을 실패로
  끝내면 그 사실이 이 서버 로그에만 남아, 호출자는 목록에 세션이 나타나지 않는 것만 보고 「아직
  준비 중」인지 「실패했는지」를 가릴 수 없었다(2026-11-11 claude-code 세션 생성이 제어면 파드 대기
  2분을 넘겨 실패한 사례). `message`가 안내하는 확인 시한도 제어면 파드 대기 5분(session-platform#227)에
  맞춰 약 6분으로 바꿨다.
- **달성 가치**: V3, V5
- **검증 방법**: 제어면이 대기 상한보다 늦게 답할 때 도구가 상한 안에 `pending` 결과를 돌려주고,
  도구가 답하고 호출 요청의 컨텍스트가 취소된 뒤에도 제어면 요청이 취소되지 않고 완료되며, 상한 안에
  답하는 생성은 `pending` 없이 활성 세션을 돌려줌을 확인한다. `pending`으로 답한 생성이 진행 중이면
  `session_list`의 `pendingCreates`에 `starting`으로, 제어면이 실패로 답하면 `failed`와 오류로, 성공하면
  `created`와 `id`로 나타나고, 끝난 항목에는 그 끝난 시각 `finishedAt`(RFC3339)이 실리며, 끝나지 않은
  항목은 시작한 뒤 약 1시간이 지나면 사라지고, 상한 안에 끝난 생성만 있었으면 `pendingCreates`가 없음을
  확인한다.

### AC8: 메모리 등급 옵션을 그대로 전달한다
- **설명**: `memoryMultiplier`(선택, 1·2·4·8 중 하나인 정수)는 그 세션의 워크로드 컨테이너 메모리
  request/limit을 플랫폼 기본값(512Mi/1Gi)의 그 배수로 정하는 제어면 옵션이고(session-platform
  `control-plane/api/openapi.yaml`의 `CreateSessionRequest.memoryMultiplier`, PR dlddu/session-platform#247
  — 그 PR이 #226의 `doubleMemory`를 대체했다), `POST /api/v1/sessions`에 **받은 값 그대로** 실린다.
  생략하면 요청 본문에 필드가 없고(AC6의 `plugins`와 같은 omitempty 계약) 제어면의 기본 메모리가
  적용된다 — 기존 호출자의 동작은 바뀌지 않는다. 1·2·4·8이 아닌 값(문자열·소수·다른 정수 등)은
  제어면에 보내기 **전에** 인자 오류(`-32602`)로 거부한다 — AC2와 같은 자리. 반환된 세션은 등급이
  1보다 클 때만 `memoryMultiplier`를 담는다(제어면이 등급 1을 생략하는 것과 같다). CPU는 이 옵션의
  범위가 아니다 — 제어면도 CPU는 건드리지 않는다.
- **달성 가치**: V5
- **검증 방법**: `memoryMultiplier: 4`를 준 호출의 제어면 요청 본문에 `memoryMultiplier: 4`가 있고
  반환 세션에도 같은 값이 있으며, 생략한 호출의 본문에는 필드가 없고, 문자열·소수·3 같은 값은
  요청 0건으로 `-32602`임을 확인한다.
