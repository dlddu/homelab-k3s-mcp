# PRD: pocket_aide_task_pin_diagnostics_get

PocketAide(`dlddu/pocket-aide`) 채팅 탭의 **작업 고정이 지난 30일 동안 겪은 일**과 그 이력에서 읽히는 이상 징후를
조회하는 읽기 전용 도구.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — PocketAide 의 진단 조회 엔드포인트
  (`GET /api/external/task-pin-diagnostics`)를 도구로 열어, 고정이 조작·쓰기·읽기·화면 반영 중 어디서
  어긋났는지를 에이전트가 읽는다.
- **V3: 안전한 운영(Safe-by-default)** — 읽기만 하고 고정을 되돌리지 않는다. 대상은 호출자를 등록한 사용자로
  고정이라 남의 이력을 물을 인자가 없고, 실패는 빈 이력으로 둔갑하지 않는다.

## 왜 필요한가

고정해 둔 작업 서너 개 중 하나만 남고 나머지는 목록에 있는데 표시만 사라졌다는 보고가 있었다. 고정은 기기에만
저장되고 이력이 없어, 세션이 바뀐 것인지 다른 화면이 덮어쓴 것인지 저장이 실패한 것인지 가를 수 없었다. 앱이 그
단계들을 적어 보내고, 이 도구가 그 기록을 읽는다. **원인은 아직 확정되지 않았다.**

## 도구 개요
- 입력: `limit`(1~500, 기본은 PocketAide 가 정한 200)과 `before`(앞 응답의 `next_before`). 둘 다 선택이고 그 밖의
  인자는 거부한다.
- 반환: `{events, count, total, next_before, findings, finding_counts, capacity, retention_seconds}`
  - `events` — 페이지는 최신부터, 페이지 안은 오래된 것부터. `install`+`seq` 가 한 기기가 적은 순서이고 `at` 은 기기의
    unix 밀리초, `process`·`vm` 은 앱 프로세스와 ViewModel 이다. `before`·`after`·`stored`·`shown`·`hidden`·`absent`·
    `carried`·`evicted` 는 **없으면 「보지 않았다」, 비어 있으면 「하나도 없다」** 다.
  - `findings` — 페이지와 무관하게 **전체 이력**에서 PocketAide 가 판정한 것
- 작업·세션 ID 는 SHA-256 앞 12자다. 아는 작업은 `printf %s <작업 ID> | sha256sum | cut -c1-12` 로 찾는다.
- **읽는 방법**: `findings` 를 먼저 본다.

| level | kind | 뜻 |
| --- | --- | --- |
| `suspected_loss` | `overwrite_dropped_pins` | 쓰기가 기존 고정을 떨어뜨렸다. `other_vm` 이 있으면 다른 ViewModel 이 쓴 값을 덮었다 |
| | `stored_pins_missing` | 기록된 쓰기 없이 저장값이 줄었다 |
| | `write_failed` · `write_not_kept` · `read_failed` | 저장소 단계의 실패 |
| | `stored_shown_mismatch` · `stored_drawn_mismatch` | 저장값과 화면 상태 · 실제 그려진 표시가 다르다 |
| `difference` | `session_switch_difference` | 매니저 세션이 바뀌어 고정 목록이 달라졌다. `carried` 는 여전히 목록에 있는데 표시를 잃은 작업이다 |
| | `session_evicted` · `history_gap` | 보관 한도로 밀려난 세션 · 빠진 기록(그 너머는 판정하지 않는다) |
| `explained` | `unpinned_by_user` · `hidden_by_filter` · `absent_from_list` | 해제 · 필터로 숨김 · 목록의 일시적 누락 |

- 서버 요구 설정: `pocket_aide_chat_diagnostics_get` 과 같은 `APPROVAL_GATE_URL` 과 projected 토큰.

## Acceptance Criteria

### AC1: 본인의 이력과 이상 징후 조회
이 서버의 ServiceAccount 토큰으로 `GET /api/external/task-pin-diagnostics` 한 건을 보내고 이벤트·판정·보관 창을
그대로 넘긴다. 빠진 목록과 빈 목록의 구분이 유지되고, 이 서버가 모르는 필드는 버려진다. `limit`·`before` 로 이어 읽는다.

### AC2: 대상을 고를 수 없다
`limit`·`before` 밖의 인자(`user`·`install`·`session` 등)와 범위를 벗어난 값은 `-32602` 로 거부하고 PocketAide 로
요청이 가지 않는다. 조용히 무시하면 본인의 이력이 남의 것으로 읽힌다.

### AC3: 실패를 빈 이력으로 답하지 않는다
401(호출자 미등록)·404(경로가 없는 판)·그 외 상태·읽을 수 없는 본문·`APPROVAL_GATE_URL` 미설정이 각자의 문장으로 온다.

## 상대 쪽 전제
`dlddu/pocket-aide` 에 `GET /api/external/task-pin-diagnostics` 와 앱 계측이 있어야 한다(dlddu/pocket-aide#566).
없는 판에는 404 문장으로 답한다. 계측이 든 앱을 설치하기 전의 유실은 이력에 없다.
