# PRD: pocket_aide_debug_session_create · pocket_aide_debug_session_get

PocketAide(`dlddu/pocket-aide`) 앱에 **디버깅 세션을 열고**, 그 앱이 스스로 모아 적은 것을 **같은 id 로
읽어오는** 도구 한 쌍.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 에이전트는 사용자의 폰을 들여다볼 수 없다. 지금 그 앱이
  **어떤 빌드로, 어떤 화면 설정에서, 백엔드가 닿는 상태로** 돌고 있는지는 앱만 안다. 이 한 쌍이 그
  물음을 도구로 연다: 에이전트가 세션을 하나 남기면 앱이 자기 폴링으로 그것을 찾아 디버깅 모드를 켜고
  관찰값을 그 세션에 적고, 에이전트는 받은 id 로 그 답을 읽는다. 노출하는 것은 「소유자 한 명의 앱에
  진단 수집을 요청하고 그 결과를 읽기」뿐이다.
- **V3: 안전한 운영(Safe-by-default)** — 세션 생성은 **폰에 닿지 않는다.** 푸시도, 깨우기도, 강제
  실행도 아니고 백엔드에 요청을 남길 뿐이라 사용자를 방해하지 않는다. 앱이 찾아갈 때까지는
  `pending` 이고, 그것이 성공 응답의 의미다. 적히는 값은 PocketAide 가 소유한 닫힌 항목 목록과 짧은
  문자 집합뿐이라 **대화 내용·주소 원문·초안·비밀값이 들어갈 자리가 아예 없다.** 거부 사유(호출자
  미등록·없는 세션·만료·구 버전)를 구분해 돌려주며, 미설정 시 graceful 거부가 기본값이다 —
  **「모른다」를 「아무 일도 없었다」로 답하지 않는다.**

## 왜 필요한가

에이전트가 PocketAide 의 결함을 쫓을 때 번번이 막히는 자리가 같다: **코드는 읽히는데 그 코드가 지금
폰에서 돌고 있는 코드인지를 모른다.** 보고의 절반은 에이전트가 읽고 있는 것과 다른 빌드에 대한
것이고, 「긴 말풍선에서만 안 된다」 같은 증상은 글꼴 배율·화면 높이·다크 모드 같은 값이 없으면 애초에
가려지지 않는다. 백엔드가 그 폰에 닿고 있는지조차 로그만으로는 「요청이 안 왔다」와 구별되지 않는다.

이미 들어가 있는 채팅 제스처 진단(`pocket_aide_chat_diagnostics_get`)은 **한 결함을 쫓기 위한 한 버퍼**다 —
항상 켜져 있고, 무엇을 적을지 고정돼 있으며, 조회에 세션 개념이 없다. 그것으로는 「지금 이 시도에서
앱이 어떤 상태였나」를 묻지 못한다. 그래서 필요한 것이 **에이전트가 열고 앱이 답하는, 끝이 있는 한
단위**다.

구조가 요청·폴링으로 갈린 이유도 권한이다. 에이전트는 폰에 닿을 수 없고, 앱은 바깥에서 불릴 수 없다.
그래서 가운데 백엔드에 요청을 두고, **앱이 자기 폴링으로 가져간다.** 이 방향이면 에이전트가 할 수 있는
일은 「요청을 남기는 것」뿐이고, 앱이 하지 않기로 하면 아무 일도 일어나지 않는다.

## 도구 개요

### pocket_aide_debug_session_create
- 입력: `requester`(필수, 1~200자 — 누가 무엇 때문에 묻는지, 에이전트가 쓴 그대로 사용자에게 보인다),
  `aspects`(선택, enum 배열 — `app_build`·`device`·`display`·`connectivity`·`permissions`·`chat_state`,
  생략하면 전부), `ttl_seconds`(선택, 60~7200, 생략 시 PocketAide 기본값 900).
  `additionalProperties: false` — 필드를 지어낼 자리가 없다.
- 동작: PocketAide 에 `POST /api/external/debug-sessions` 한 건을 이 서버의 ServiceAccount 토큰으로
  보낸다. 대상은 PocketAide 에서 이 서버의 ServiceAccount(`homelab-k3s-mcp/homelab-k3s-mcp`)를 호출자로
  등록한 사용자 하나다. **폰에 닿지 않는다.**
- 반환: 세션 하나 — `id`·`requester`·`status`·`aspects`·`created_at`·`expires_at`·`polled_at`·
  `activated_at`·`observations`·`dropped`. 갓 만든 세션은 `status: "pending"` 이고 `polled_at` ·
  `activated_at` 이 `null` 이며 `observations` 는 빈 목록이다.
- 어노테이션: `readOnlyHint=false`, `destructiveHint=false`, `idempotentHint=false`, `openWorldHint=true`.
  — 쓰기이되 무엇도 부수지 않고, 두 번 부르면 세션이 둘 생긴다.

### pocket_aide_debug_session_get
- 입력: `id`(필수) — create 가 돌려준 id. 소유자의 세션이 아니면 **금지가 아니라 없음**으로 온다.
- 동작: `GET /api/external/debug-sessions/{id}` 한 건. 만들지 않고, 알림을 보내지 않으며, 사용자를
  방해하지 않는다.
- 반환: create 와 같은 모양. 앱이 세션이 사는 동안 **약 1분에 한 번** 새 관찰 묶음을 적으므로, 긴
  세션을 되풀이해 읽으면 값이 변해 가는 것이 보인다.
- 어노테이션: `readOnlyHint=true`, `destructiveHint=false`, `idempotentHint=true`, `openWorldHint=true`.

### 세션의 상태와 읽는 방법
네 값을 **같이** 읽어야 「조용한 폰」과 「바쁜 폰」이 갈린다.

| 보이는 것 | 뜻 | 다음 행동 |
| --- | --- | --- |
| `status: pending`, `polled_at: null` | 내가 물은 뒤 앱이 한 번도 돌지 않았다 | 사용자에게 앱을 열어 달라고 한다 |
| `status: pending`, `polled_at` 있음 | 앱은 돌고 있고 아직 이 세션에 닿지 않았다 | 한 폴링(약 20초) 기다린다 |
| `status: active`, `observations: []` | 디버깅 모드는 켜졌고 첫 묶음이 아직 오는 중이다 | 잠시 뒤 다시 읽는다 |
| `status: active`, `observations` 있음 | 답이 왔다 | 읽는다 |
| `dropped > 0` 인데 목록이 짧다 | 앱이 낸 값을 PocketAide 가 거부했다 — 어휘 불일치 | 양쪽 판을 본다. 조용한 폰이 아니다 |
| `status: expired` | ttl 이 지나 수집이 멈췄다 | 새로 연다 |

관찰값 하나는 `at`(기기 기준 unix 밀리초)·`aspect`(PocketAide 의 분류이지 폰이 고른 것이 아니다)·
`item`·`value` 다. `value` 는 버전 문자열·모델명·숫자·버킷이고 자유 문장이 아니다.

- 서버 요구 설정: 알림·접속 상태·채팅 진단 도구와 같은 `APPROVAL_GATE_URL`(PocketAide 주소)과
  projected 토큰(`APPROVAL_GATE_TOKEN_FILE`, 기본 `/var/run/secrets/pocket-aide/token`,
  audience `pocket-aide`). 새 시크릿·네트워크 설정이 없다.

## 무엇을 하지 않는가
- **폰에 닿지 않는다.** 세션 생성은 푸시도 깨우기도 아니다. 앱이 열려 있지 않으면 아무것도 수집되지
  않고 세션은 답 없이 만료된다 — 아무도 들고 있지 않은 폰에 대한 **정상 결과**이지 오류가 아니다.
- **다른 사용자·다른 기기를 골라 보지 못한다.** 대상은 호출자 등록이 정하고, 남의 세션 id 는 **없음**으로
  온다 — 그 id 가 있는지 자체도 이 호출자가 알 권리가 없기 때문이다.
- **무엇을 적을지 고르지 못한다.** `aspects` 는 **묶음**을 고르는 것이고 항목을 지정하는 것이 아니다.
  항목 목록은 PocketAide 가 소유하며, 모르는 항목이나 묻지 않은 묶음의 항목은 **저장되지 않고
  `dropped` 로 센다.**
- **대화 내용·초안·주소·클립보드·자격값을 읽지 못한다.** 그것이 들어갈 필드가 세션에 없다.
- **임의 로그 조회가 아니다.** 경로·파일·범위를 받지 않고, id 는 PocketAide 가 발급하는 모양(hex,
  64자 이내)인지 **이 서버에서 먼저** 검사한다.
- **디버깅 모드를 끄거나 세션을 지우지 못한다.** 끝내는 것은 ttl 이다.

## Acceptance Criteria

### AC1: 세션 생성은 pending 으로 돌아온다
`POST /api/external/debug-sessions` 한 건을 ServiceAccount 토큰으로 보내고, 받은 세션을 그대로
넘긴다. 갓 만든 세션은 `status: "pending"`, `polled_at: null`, `activated_at: null`, `observations: []`
다. 성공은 **세션이 있다**는 뜻이지 디버깅 모드가 켜졌다는 뜻이 아니며, 도구 설명이 그것을 말한다.
토큰은 kubelet 이 제자리에서 갱신하므로 **호출마다 다시 읽는다.**

### AC2: 조회는 앱이 적은 것을 그대로 돌려준다
`status`·`polled_at`·`activated_at`·`observations`·`dropped` 가 보존된다. `aspect` 는 PocketAide 의
분류를 **중계**하는 것이지 이 서버가 다시 계산하지 않는다. 빈 결과는 **빈 목록**이고 없는 필드가 아니며,
`polled_at`·`activated_at` 은 값이 없을 때 **`null` 로 존재한다** — 키가 사라지면 「앱이 안 돌았다」와
「필드를 모른다」가 구별되지 않는다.

### AC3: 지어낼 수 있는 인자가 없다
두 도구 모두 `additionalProperties: false`. create 의 `aspects` 는 여섯 개 enum 이고 `ttl_seconds` 는
60~7200 이다. 범위 밖 ttl·빈 문자열 묶음·없는 `requester` 는 **PocketAide 로 가기 전에** 거부된다.

### AC4: id 를 다른 곳으로 겨눌 수 없다
`id` 는 hex 64자 이내인지 이 서버가 먼저 검사한다. 빈 값·`../api/external/approvals/1`·`9f2c41ab/../x`·
hex 밖 문자·과길이는 **PocketAide 로 요청이 가지 않고** 거부된다.

### AC5: PocketAide 거부 사유의 구분 전달
401(호출자 미등록)·404(없는 세션이거나 그 경로가 없는 구 버전)·410(만료)·400(PocketAide 가 거부한
요청)·그 외 상태·읽을 수 없는 본문이 각자의 문장으로 온다. 어느 것도 **빈 세션으로 둔갑하지 않는다** —
404 를 「앱이 아무것도 모으지 않았다」로 읽으면 오지 않을 답을 ttl 내내 기다리게 된다.

### AC6: 미설정 시 graceful 거부
`APPROVAL_GATE_URL` 이 없으면 **두 도구 모두** 그 이유를 말하며 거부한다. 있지도 않은 세션을
돌려주지 않는다.

## 상대 쪽 전제
PocketAide 에 `POST /api/external/debug-sessions` 와 `GET /api/external/debug-sessions/{id}` 가 있어야
하고, 앱 쪽에 폴링·디버깅 모드·관찰값 쓰기가 있어야 한다. 그 경로와 앱 동작은 `dlddu/pocket-aide` 쪽
변경이며, 없는 판을 상대하면 이 도구는 404 를 **구분해서** 돌려준다.
