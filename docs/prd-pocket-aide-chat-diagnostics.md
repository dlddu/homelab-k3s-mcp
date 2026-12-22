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

1차 계측으로도 원인을 확정하지 못했다. 어느 **레이어**가 포인터를 봤는지는 적었지만 **어디를**
눌렀는지는 적지 않아, 복사 칩을 겨눈 누름이 칩에 닿았는지·그 위 구분선에 닿았는지·말풍선 바로
아래 빈틈에 닿았는지를 가르지 못했다. 사용자 말풍선·대기 말풍선·아바타·목록 끝 버튼에는 프로브가
없어 그 이웃들이 터치를 가로챘는지 보이지 않았고, 링크는 핸들러가 돌았는지만 적혀 「글자를 눌렀지만
제스처를 빼앗긴 것」과 「애초에 안 닿은 것」이 같은 얼굴이었다. 게다가 사용자당 200건 상한이 포화해
창의 앞 구간이 말없이 사라졌다. 2차 계측은 그 넷을 메운다 — 말풍선 기준 좌표 **버킷**, 빠진 표면의
프로브, 링크 영역의 `pointer_down`, 그리고 상한 상향과 비우기·포화 보고.

그래서 PocketAide 쪽에 제스처가 지나간 자리를 적는 계측을 넣었고, 이 도구가 그 기록을 읽는 창구다.
적는 쪽과 읽는 쪽이 나뉘어 있어야 하는 이유는 권한이다: 적는 것은 앱의 로그인 사용자이고, 읽는 것은
PocketAide 에 등록된 호출자다. 양쪽 모두 사용자 한 명으로 한정된다.

## 도구 개요
- 입력: **없다.** `tools/list` 의 스키마가 속성 0 · `additionalProperties: false` 이고, 인자를 실어
  부르면 PocketAide 로 가기 전에 거부된다(AC3).
- 동작: PocketAide 에 `GET /api/external/chat-diagnostics` 한 건을 이 서버의 ServiceAccount 토큰으로
  보낸다. 조회 대상은 PocketAide 에서 이 서버의 ServiceAccount(`homelab-k3s-mcp/homelab-k3s-mcp`)를
  호출자로 등록한 사용자 하나다. 승인 요청을 만들지 않고, 알림을 보내지 않으며, 사용자를 방해하지 않는다.
- 반환: `{events, count, dropped, capacity, retention_seconds}`
  - `events` — 오래된 것부터. 각 이벤트는 `at`(기기 기준 unix 밀리초), `kind`, `surface` 와, 해당될
    때만 `bubble_height`·`zone`·`travel`·`duration`·`reason`·`streaming`·`scrolling`·`ok`·`target` 을
    싣는다.
    - `kind`: `pointer_down` · `pointer_up` · `pointer_cancel` · `selection_shown` · `selection_gone` ·
      `link_handler` · `system_open` · `copy_handler`
    - `surface`: `list` · `bubble` · `text` · `link` · `chip` · `my_bubble` · `queued_bubble` ·
      `avatar` · `list_end_button` — 터치가 건너야 하는 레이어들과, 그 터치를 가로챌 수 있는 이웃들
    - `bubble_height`: `le_1vp` · `1_2vp` · `gt_2vp` — 말풍선을 목록 뷰포트와 견준 값. **긴/짧은
      말풍선을 가르는 바로 그 값**이라 거의 모든 이벤트가 이걸 달고 온다.
    - `zone`: `text` · `rule` · `chip` · `inside` · `below_8dp` · `below_24dp` · `outside` — 누른
      자리를 **그 자리가 올라탄(또는 바로 밑에 있는) 말풍선 기준으로** 버킷에 넣은 값. **좌표
      원값이 아니다** — 기기가 버킷만 계산해 보내고, 그 외 값은 PocketAide 가 저장을 거부한다.
    - `travel`: `le_8dp` · `8_24dp` · `gt_24dp` — 누르고 있는 동안 포인터가 움직인 거리
    - `duration`: `le_200ms` · `200_600ms` · `gt_600ms`
    - `reason`: `activity_not_found` · `security` · `other`
    - `target` — 기기가 솔트로 계산한 다이제스트(4~16자 소문자 hex). **주소 원문이 아니다.** 두 시도가
      같은 주소에 대한 것인지만 알아보게 한다.
  - `count` — PocketAide 가 돌려준 건수. 이 서버가 세지 않는다.
  - `dropped` · `capacity` — PocketAide 의 사용자별 상한이 **읽히기 전에 밀어낸 건수**와 그 상한.
    `dropped > 0` 이면 창의 **앞 구간이 없다** — 사슬을 완결된 것으로 읽으면 안 된다. 둘 다
    PocketAide 가 말한 값이다.
  - `retention_seconds` — PocketAide 가 그 기록을 들고 있는 창(7200). 값을 서버가 외우지 않고
    PocketAide 가 말한 것을 그대로 넘긴다.
- **읽는 방법**: 이벤트 사슬이 어디서 끊기는지와 **누른 자리**가 답이다. 먼저 `dropped` 를 본다 —
  0 이 아니면 앞 구간이 유실된 사슬이다.
  - `pointer_down` 이 `list`·`bubble` 에는 있고 `text` 에는 없다 → 터치가 **선택 텍스트에 닿지 않았다.**
  - 셋 다 있고 뒤에 `pointer_cancel` + `travel: gt_24dp` → 닿았고 **취소됐다.**
  - `down`·`up` 은 있는데 `duration: gt_600ms` 인데도 `selection_shown` 이 없다 → **선택 제스처가
    시작되지 않았다.**
  - `list_end_button` 에 `pointer_down` 이 있고 `zone: chip` → 목록 모서리에 떠 있는 버튼이 **복사
    칩을 겨눈 누름을 가로챘다.**
  - `zone` 이 `rule`·`inside`·`below_8dp` 인데 `copy_handler` 가 없다 → 복사 칩을 **몇 픽셀 차이로
    빗나갔다.**
  - `link` 에 `pointer_down` 은 있는데 `link_handler` 가 없다 → 링크 글자를 **눌렀고 제스처를 중간에
    빼앗겼다.**
  - `link_handler` 는 있고 `system_open` 이 `ok: false` → 링크는 눌렸고 **시스템이 열지 못했다.**
  - `link` 에 `pointer_down` 자체가 없다 → 링크 영역에 탭이 **닿지 않았다.**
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
- **기록을 지우거나 켜고 끄지 못한다.** 계측을 켜는 것도 버퍼를 비우는 것도 앱 쪽 동작이다 —
  PocketAide 의 채팅 화면이 **열릴 때 제 버퍼를 비운다**(그래서 시도 하나가 빈 창에서 시작한다).
  이 도구에는 비우기 인자도 경로도 없다.
- **좌표를 읽지 못한다.** 누른 자리는 `zone` 버킷 하나로만 오고, 픽셀·dp 값은 기기 밖으로 나오지
  않는다.

## Acceptance Criteria

### AC1: 제스처 기록 조회
이 서버의 ServiceAccount 토큰으로 `GET /api/external/chat-diagnostics` 한 건을 보내고, 돌려받은
`events`·`count`·`retention_seconds` 를 그대로 넘긴다. 요청에는 질의 문자열도 본문도 없다. 토큰은
kubelet 이 제자리에서 갱신하므로 **호출마다 다시 읽는다.**

### AC2: 사슬이 읽히는 형태로 온다
이벤트는 오래된 것부터 오고, 각 이벤트의 `surface`·`kind`·`bubble_height`·`zone`·`travel` 이
보존된다 — 「list·bubble 까지는 왔고 text 에는 안 왔다」와 「목록 끝 버튼이 복사 칩 자리의 누름을
가져갔다」가 결과만 보고 읽혀야 한다. 빈 버퍼는 **빈 목록**이고, 없는 필드가 아니다. 상한이 밀어낸
건수(`dropped`)와 그 상한(`capacity`)도 함께 와서, **포화된 창이 완결된 창으로 읽히지 않는다.**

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
`zone`·`dropped`·`capacity` 는 2차 계측을 담은 판부터 온다 — 그 전 판을 상대하면 세 값이 비거나 0
으로 오고, 나머지 사슬은 전과 같이 읽힌다(이 서버는 없는 필드를 지어내지 않는다).
