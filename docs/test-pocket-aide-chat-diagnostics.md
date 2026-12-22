# 테스트 문서: pocket_aide_chat_diagnostics_get

## 검증 대상 AC
- AC1: 제스처 기록 조회 (PRD: pocket_aide_chat_diagnostics_get)
- AC2: 사슬이 읽히는 형태로 온다 (PRD: pocket_aide_chat_diagnostics_get)
- AC3: 인자를 받지 않는다 (PRD: pocket_aide_chat_diagnostics_get)
- AC4: PocketAide 거부 사유의 구분 전달 (PRD: pocket_aide_chat_diagnostics_get)
- AC5: 미설정 시 graceful 거부 (PRD: pocket_aide_chat_diagnostics_get)
- AC6: 모르는 필드는 버린다 (PRD: pocket_aide_chat_diagnostics_get)

> **자동화 상태**: 도구 계층은 구현·검증됐다 — 아래 "자동화" 필드의 Go 단위는 실재하는 테스트
> 이름이고 전부 통과한다(모의 상대 `httptest` 로 검증). 통합 e2e 는 **시나리오 5 만 닫혔고**(전용 파일 `pocket_aide_chat_diagnostics_sc5.py`) **1·2·3·4·6 은 아직 `(미작성)`**
> 이고, 1·2·3·4 의 이유는 픽스처 핀이다: `POCKET_AIDE_SHA` 가 가리키는 판에
> `GET /api/external/chat-diagnostics` 가 아직 없어 실물 상대가 404 만 답한다(그 경로와 앱 계측은
> `dlddu/pocket-aide` 쪽 변경이고, 이 글을 쓰는 시점에 그 저장소의 **로컬 변경으로만** 존재한다).
> 핀이 그 경로를 담은 판으로 올라가면 시나리오 1·2·3·4 가 통합으로 닫힌다.
>
> **관측 밖**: 실제 손가락이 긴/짧은 말풍선에서 어떤 사슬을 남기는지는 Android 실행이 필요하고,
> 이 저장소의 검증 범위가 아니다. 그쪽은 `dlddu/pocket-aide` 의 계측 테스트가 맡는다 — 이 도구의
> 시험은 **모의 사슬이 손실 없이 호출자까지 오는지**까지다.

## 테스트 시나리오

### 시나리오 1: 긴 말풍선 탭의 사슬을 그대로 돌려받는다
- **사전 조건**: PocketAide 에 이 서버의 ServiceAccount 가 호출자로 등록돼 있고, 그 사용자의 채팅
  화면이 긴 말풍선(`bubble_height: gt_2vp`)에서 탭 하나를 기록했다.
- **절차**: 인자 없이 `pocket_aide_chat_diagnostics_get` 을 부른다.
- **기대**: `list` → `bubble` → `pointer_up` 순서로 오고, 첫 이벤트에 `bubble_height: gt_2vp` 와
  `scrolling: false` 가 실려 있다. `text` 이벤트는 없다(= 터치가 선택 텍스트에 닿지 않았다).
  `count`·`retention_seconds` 가 PocketAide 가 말한 값이다. 상대에게 간 요청은
  `GET /api/external/chat-diagnostics` 하나이고 질의 문자열이 없으며 `Bearer` 가 projected 토큰이다.
  2차 계측의 값도 그대로 온다: 누른 자리의 `zone` 버킷(`below_8dp`·`chip`·`text` 등)과 새 표면
  (`list_end_button`·`my_bubble`·`queued_bubble`·`avatar`), 그리고 상한이 밀어낸 `dropped` 와 그
  상한 `capacity`. `tools/list` 설명에 `zone` 어휘와 「never a coordinate」·「dropped above 0」이
  적혀 있어, 버킷이 좌표로 읽히거나 포화된 창이 완결된 창으로 읽히지 않는다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetReturnsTheGestureChain`,
  `TestPocketAideChatDiagnosticsGetCarriesTheZoneAndTheBufferReport`,
  `TestChatDiagnosticsGetsWithTheServiceAccountToken`,
  `TestChatDiagnosticsKeepsTheGestureChainReadable`,
  `TestChatDiagnosticsKeepsTheZoneAndTheBufferReport`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC1, AC2

### 시나리오 2: 기록이 없으면 빈 목록으로 온다
- **사전 조건**: 그 사용자의 버퍼가 비어 있다(아직 아무 제스처도 없거나 창이 지났다).
- **절차**: 같은 호출.
- **기대**: `events` 가 **빈 배열**이고 `count: 0`, `isError: false`. 실패도 아니고 없는 필드도 아니다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetReportsAnEmptyBuffer`,
  `TestChatDiagnosticsReportsAnEmptyBufferAsEmpty`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC2

### 시나리오 3: 남의 기록·다른 세션·임의 로그를 고를 수 없다
- **사전 조건**: 아무 설정도 필요 없다.
- **절차**: `{"user": "bob"}`, `{"userId": 2}`, `{"session": "other-session"}`,
  `{"path": "/var/log/pocket-aide.log"}`, `{"limit": 500}` 로 각각 부른다. 그 다음 `{}` 로 부른다.
- **기대**: 앞의 다섯은 `-32602` 「takes no arguments」로 거부되고 **PocketAide 로 요청이 한 건도
  가지 않는다.** `{}` 는 정상 수행되고 상대 호출이 정확히 1건이다. `tools/list` 의 스키마는 속성 0 ·
  `additionalProperties: false` 이고, 설명에 「다른 사람·세션의 이벤트를 물을 수 없다」와 「범용 로그
  조회가 아니다」가 적혀 있다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetTakesNoArguments`,
  `TestToolsListAdvertisesPocketAideChatDiagnosticsGet`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC3

### 시나리오 4: 거부 사유가 구분돼 온다
- **사전 조건**: 상대가 각각 401 / 404 / 500 / 읽을 수 없는 200 을 답한다.
- **절차**: 각 상황에서 같은 호출.
- **기대**: 401 은 「호출자로 등록돼 있는가」, 404 는 「chat-diagnostics caller route」, 500 은
  「returned 500」, 깨진 본문은 「unreadable response」. 모두 `isError: true` 이고 **어느 것도 빈
  버퍼로 둔갑하지 않는다.** 403 같은 그 외 상태도 코드를 밝힌 문장으로 온다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetSurfacesRefusals`,
  `TestChatDiagnosticsExplainsEachRefusal`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC4

### 시나리오 5: PocketAide 미설정이면 이유를 말하며 거부한다
- **사전 조건**: `APPROVAL_GATE_URL` 이 비어 있다.
- **절차**: 같은 호출.
- **기대**: `isError: true` 이고 본문에 「pocket-aide unavailable」과 「APPROVAL_GATE_URL」이 있다.
  「아무 일도 없었다」로 읽히지 않는다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetSurfacesRefusals`(마지막 절),
  `TestUnavailableChatDiagnosticsRefusesWithTheReason`. 통합 e2e: pocket_aide_chat_diagnostics_sc5.py
- **검증 대상 AC**: AC5

### 시나리오 6: 어휘 밖 필드는 호출자까지 오지 않는다
- **사전 조건**: 상대가 이벤트에 `content`·`url`·`clipboard`·`token` 을 실어 답한다(장래에 상대가
  필드를 늘린 상황, 또는 상대가 바뀐 상황).
- **절차**: 같은 호출.
- **기대**: 결과 이벤트에 그 네 키가 **하나도 없고**, `at`·`kind`·`surface` 셋만 남는다. 2차 계측으로
  늘어난 `zone` 도 같은 규칙을 받는다 — 아는 필드라 전달되지만, 버킷 어휘 밖의 값은 PocketAide 가
  저장 자체를 거부하므로 좌표가 이 경로로 올 수 없다.
- **자동화**: Go 단위 — `TestPocketAideChatDiagnosticsGetRelaysOnlyTheKnownFields`,
  `TestChatDiagnosticsDropsFieldsItDoesNotKnow`. 통합 e2e: (미작성 — 상대가 그런 응답을 만들지 않음)
- **검증 대상 AC**: AC6
