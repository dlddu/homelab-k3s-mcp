# PRD: pocket_aide_chat_diagnostics_get

PocketAide(`dlddu/pocket-aide`)의 채팅 화면이 **최근 제스처에 대해 적어 둔 것**을 조회하는 읽기 전용 도구.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — 클러스터 안에서 도는 PocketAide 의 진단 조회 엔드포인트
  (`GET /api/external/chat-diagnostics`)를 도구로 열어, 에이전트가 **앱에서 손가락이 실제로 어디까지
  닿았는지**를 읽는다. 노출하는 것은 「소유자 한 명의 최근 제스처 기록 읽기」뿐이고 조회 대상은
  인자가 아니다.
- **V3: 안전한 운영(Safe-by-default)** — 아무것도 바꾸지 않는 읽기이고, 인자가 없어 남의 기록이나
  다른 세션·임의 로그를 묻는 표면이 아예 없다. 돌려받는 값은 PocketAide 가 소유한 닫힌 어휘(enum)와
  버킷뿐이라 **대화 내용·주소 원문·클립보드·비밀값이 도구 결과로 흘러나오지 않는다.** PocketAide 의
  거부 사유(호출자 미등록·구 버전·그 외 오류)를 구분해 돌려주며, 미설정 시 graceful 거부가
  기본값이다 — **「모른다」를 「아무 일도 없었다」로 답하지 않는다.**

## 왜 필요한가

PocketAide 채팅 탭에 보고된 결함이 하나 있다: **긴 AI 답변 말풍선에서는 탭과 길게 누르기가 아무
일도 하지 않고, 같은 제스처가 짧은 말풍선에서는 동작한다.** 링크가 안 눌리고, 텍스트 선택도 안 되고,
복사도 안 된다는 보고가 같은 조건에서 함께 나왔다.

이 증상은 서로 다른 원인 여러 개가 같은 얼굴을 하고 있다 — 터치가 그 레이어에 **닿지 않은 것**과,
닿았는데 **취소된 것**과, 닿아서 핸들러까지 갔는데 **시스템이 열지 못한 것**은 화면에서 전부 "아무 일도
안 일어남"으로 보인다. 소스만 읽어서는 가려지지 않았고, Android 실행 환경이 없어 재현도 못 했다.

그래서 PocketAide 쪽에 제스처가 지나간 자리를 적는 계측을 넣었고, 이 도구가 그 기록을 읽는 창구다.
적는 쪽과 읽는 쪽이 나뉘어 있어야 하는 이유는 권한이다: 적는 것은 앱의 로그인 사용자이고, 읽는 것은
PocketAide 에 등록된 호출자다. 양쪽 모두 사용자 한 명으로 한정된다.

## 도구 개요
- 입력: **없다.** `tools/list` 의 스키마가 속성 0 · `additionalProperties: false` 이고, 인자를 실어
  부르면 PocketAide 로 가기 전에 거부된다(AC3).
- 동작: PocketAide 에 `GET /api/external/chat-diagnostics` 한 건을 이 서버의 ServiceAccount 토큰으로
  보낸다. 조회 대상은 PocketAide 에서 이 서버의 ServiceAccount(`homelab-k3s-mcp/homelab-k3s-mcp`)를
  호출자로 등록한 사용자 하나다. 승인 요청을 만들지 않고, 알림을 보내지 않으며, 사용자를 방해하지 않는다.
- 반환: `{events, count, retention_seconds}`
  - `events` — 오래된 것부터. 각 이벤트는 `at`(기기 기준 unix 밀리초), `kind`, `surface` 와, 해당될
    때만 `bubble_height`·`travel`·`duration`·`reason`·`streaming`·`scrolling`·`ok`·`target` 을 싣는다.
    - `kind`: `pointer_down` · `pointer_up` · `pointer_cancel` · `selection_shown` · `selection_gone` ·
      `link_handler` · `system_open` · `copy_handler`
    - `surface`: `list` · `bubble` · `text` · `link` · `chip` — 터치가 건너야 하는 레이어들
    - `bubble_height`: `le_1vp` · `1_2vp` · `gt_2vp` — 말풍선을 목록 뷰포트와 견준 값. **긴/짧은
      말풍선을 가르는 바로 그 값**이라 거의 모든 이벤트가 이걸 달고 온다.
    - `travel`: `le_8dp` · `8_24dp` · `gt_24dp` — 누르고 있는 동안 포인터가 움직인 거리
    - `duration`: `le_200ms` · `200_600ms` · `gt_600ms`
    - `reason`: `activity_not_found` · `security` · `other`
    - `target` — 기기가 솔트로 계산한 다이제스트(4~16자 소문자 hex). **주소 원문이 아니다.** 두 시도가
      같은 주소에 대한 것인지만 알아보게 한다.
  - `count` — PocketAide 가 돌려준 건수. 이 서버가 세지 않는다.
  - `retention_seconds` — PocketAide 가 그 기록을 들고 있는 창(7200). 값을 서버가 외우지 않고
    PocketAide 가 말한 것을 그대로 넘긴다.
- **읽는 방법**: 이벤트 사슬이 어디서 끊기는지가 답이다.
  - `pointer_down` 이 `list`·`bubble` 에는 있고 `text` 에는 없다 → 터치가 **선택 텍스트에 닿지 않았다.**
  - 셋 다 있고 뒤에 `pointer_cancel` + `travel: gt_24dp` → 닿았고 **취소됐다.**
  - `down`·`up` 은 있는데 `duration: gt_600ms` 인데도 `selection_shown` 이 없다 → **선택 제스처가
    시작되지 않았다.**
  - `link_handler` 는 있고 `system_open` 이 `ok: false` → 링크는 눌렸고 **시스템이 열지 못했다.**
  - `link_handler` 자체가 없다 → 링크 영역에 탭이 **닿지 않았다.**
- 서버 요구 설정: 알림·접속 상태 도구와 같은 `APPROVAL_GATE_URL`(PocketAide 주소)과 projected 토큰
  (`APPROVAL_GATE_TOKEN_FILE`, 기본 `/var/run/secrets/pocket-aide/token`, audience `pocket-aide`).
  새 시크릿·네트워크 설정이 없다.
- 어노테이션: `readOnlyHint=true`, `destructiveHint=false`, `idempotentHint=true`, `openWorldHint=true`.

## 무엇을 하지 않는가
- **다른 사용자·다른 세션을 골라 보지 못한다.** 인자가 없고, 요청에 질의 문자열도 본문도 붙지 않는다.
- **범용 로그 조회가 아니다.** 경로·파일·범위를 받지 않고, 고정된 한 엔드포인트가 돌려주는 소유자
  버퍼 하나만 읽는다.
- **대화 내용을 읽지 못한다.** PocketAide 가 닫힌 어휘 밖의 값을 저장 자체를 거부하고, 이 서버도
  아는 필드만 디코딩해 넘긴다 — 상대가 나중에 필드를 늘려도 모르는 필드는 **전달되지 않고 버려진다**(AC6).
- **기록을 지우거나 켜고 끄지 못한다.** 계측을 켜는 것도 버퍼를 비우는 것도 앱 쪽 동작이다.

## Acceptance Criteria

### AC1: 제스처 기록 조회
이 서버의 ServiceAccount 토큰으로 `GET /api/external/chat-diagnostics` 한 건을 보내고, 돌려받은
`events`·`count`·`retention_seconds` 를 그대로 넘긴다. 요청에는 질의 문자열도 본문도 없다. 토큰은
kubelet 이 제자리에서 갱신하므로 **호출마다 다시 읽는다.**

### AC2: 사슬이 읽히는 형태로 온다
이벤트는 오래된 것부터 오고, 각 이벤트의 `surface`·`kind`·`bubble_height`·`travel` 이 보존된다 —
「list·bubble 까지는 왔고 text 에는 안 왔다」가 결과만 보고 읽혀야 한다. 빈 버퍼는 **빈 목록**이고,
없는 필드가 아니다.

### AC3: 인자를 받지 않는다
스키마는 속성 0 · `additionalProperties: false`. `user`·`userId`·`session`·`path`·`limit` 등 무엇이든
실어 부르면 `-32602` 로 거부하고 **PocketAide 로 요청이 가지 않는다.** 조용히 무시하면 들어준 것처럼
읽히므로 거부한다.

### AC4: PocketAide 거부 사유의 구분 전달
401(호출자 미등록)·404(그 경로가 없는 구 버전)·그 외 상태 코드·읽을 수 없는 본문이 각자의 문장으로
온다. 어느 것도 **빈 버퍼로 둔갑하지 않는다.**

### AC5: 미설정 시 graceful 거부
`APPROVAL_GATE_URL` 이 없으면 그 이유를 말하며 거부한다. 「아무 일도 없었다」로 답하지 않는다.

### AC6: 모르는 필드는 버린다
상대가 어휘 밖 필드(`content`·`url`·`clipboard`·`token` 등)를 실어 보내도 결과에 **나타나지 않는다.**
이 서버가 고른 필드만 디코딩해 넘기기 때문이다.

## 상대 쪽 전제
PocketAide 에 `GET /api/external/chat-diagnostics` 가 있어야 한다. 그 경로와 앱의 계측은
`dlddu/pocket-aide` 쪽 변경이며, 없는 판을 상대하면 이 도구는 404 를 **구분해서** 돌려준다.
