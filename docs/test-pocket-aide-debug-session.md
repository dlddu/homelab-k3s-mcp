# 테스트 문서: pocket_aide_debug_session_create · pocket_aide_debug_session_get

## 검증 대상 AC
- AC1: 세션 생성은 pending 으로 돌아온다 (PRD: pocket_aide_debug_session_create · pocket_aide_debug_session_get)
- AC2: 조회는 앱이 적은 것을 그대로 돌려준다 (PRD: 〃)
- AC3: 지어낼 수 있는 인자가 없다 (PRD: 〃)
- AC4: id 를 다른 곳으로 겨눌 수 없다 (PRD: 〃)
- AC5: PocketAide 거부 사유의 구분 전달 (PRD: 〃)
- AC6: 미설정 시 graceful 거부 (PRD: 〃)

> **자동화 상태**: 도구 계층은 구현·검증됐다 — 아래 "자동화" 필드의 Go 단위는 실재하는 테스트
> 이름이고 전부 통과한다(모의 상대 `httptest` 로 검증). 통합 e2e 는 **여섯 시나리오 모두 `(미작성)`**
> 이고, 그 이유는 픽스처 핀이다: `POCKET_AIDE_SHA` 가 가리키는 판에
> `POST /api/external/debug-sessions` 와 `GET /api/external/debug-sessions/{id}` 가 아직 없어 실물
> 상대가 404 만 답한다(그 경로와 앱의 폴링·디버깅 모드는 `dlddu/pocket-aide` 쪽 변경이고, 이 글을
> 쓰는 시점에 그 저장소의 **열린 PR 로만** 존재한다). 핀이 그 경로를 담은 판으로 올라가면 시나리오
> 1·2·5·6 이 통합으로 닫힌다.
>
> **관측 밖**: 실제 폰이 폴링으로 세션을 집어 디버깅 모드를 켜고 관찰값을 적는 종단은 Android 실행과
> 실제 배포가 필요하고, 이 저장소의 검증 범위가 아니다. 그쪽은 `dlddu/pocket-aide` 의 폴러 테스트와
> 백엔드 루프 테스트가 맡는다 — 이 도구의 시험은 **세션 한 단위가 손실 없이 양방향으로 오가는지**까지다.

## 테스트 시나리오

### 시나리오 1: 세션을 열면 pending 으로 돌아온다
- **사전 조건**: PocketAide 에 이 서버의 ServiceAccount 가 호출자로 등록돼 있다.
- **절차**: `pocket_aide_debug_session_create` 를 `requester`·`aspects: ["app_build","display"]`·
  `ttl_seconds: 900` 으로 부른다.
- **기대**: `id` 가 오고 `status: "pending"` 이며 `polled_at`·`activated_at` 이 **`null` 로 존재**하고
  `observations` 가 빈 배열이다. 상대에게 간 요청은 `POST /api/external/debug-sessions` 하나이고,
  `Bearer` 가 projected 토큰이며, 본문에 `requester`·`aspects`·`ttl_seconds` 말고는 없다 —
  `user`·`user_id`·`device`·`items`·`path` 어느 것도 실리지 않는다.
- **자동화**: Go 단위 — `TestPocketAideDebugSessionCreateOpensAPendingSession`,
  `TestOpenDebugSessionPostsWithTheServiceAccountToken`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC1

### 시나리오 2: 앱이 적은 것을 같은 id 로 읽는다
- **사전 조건**: 그 사용자의 앱이 세션을 폴링으로 집어 디버깅 모드를 켜고 관찰값을 적었다.
- **절차**: `pocket_aide_debug_session_get` 을 그 `id` 로 부른다.
- **기대**: `status: "active"`, `polled_at`·`activated_at` 이 채워져 있고, 관찰값의 `aspect` 가
  PocketAide 의 분류 그대로다(`app_version` → `app_build`, `font_scale` → `display`). `dropped` 가
  0이 아니면 그대로 보인다 — 짧은 목록 옆의 거부 수는 **어휘 불일치**이지 조용한 폰이 아니다.
  상대 호출은 `GET /api/external/debug-sessions/{id}` 하나다.
- **자동화**: Go 단위 — `TestPocketAideDebugSessionGetReturnsWhatTheAppWrote`,
  `TestDebugSessionKeepsWhatTellsAQuietPhoneFromABusyOne`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC2

### 시나리오 3: 지어낼 수 있는 인자가 없다
- **사전 조건**: 아무 설정도 필요 없다.
- **절차**: `tools/list` 를 읽는다. 그 다음 create 를 `{}`(requester 없음)·`{"requester":"a","ttl_seconds":10}`
  (범위 밖)·`{"requester":"a","aspects":[" "]}`(빈 묶음)로, get 을 `{}`(id 없음)으로 부른다.
- **기대**: 두 도구의 스키마가 `additionalProperties: false` 이고, create 는 속성이 정확히
  `requester`·`aspects`·`ttl_seconds` 셋이며 `required` 가 `requester` 하나, `aspects.items.enum` 이
  여섯 개다. get 은 속성이 `id` 하나다. 네 호출 모두 거부되고 **PocketAide 로 요청이 한 건도 가지
  않는다.** create 의 설명은 「폰에 닿지 않는다」와 「디버깅 모드가 켜졌다는 뜻이 아니다」를 말한다.
- **자동화**: Go 단위 — `TestToolsListAdvertisesPocketAideDebugSessionCreate`,
  `TestToolsListAdvertisesPocketAideDebugSessionGet`,
  `TestPocketAideDebugSessionRefusesBadArgumentsLocally`,
  `TestDebugSessionRefusalsAreLocalAndDistinguished`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC3

### 시나리오 4: id 를 다른 곳으로 겨눌 수 없다
- **사전 조건**: 아무 설정도 필요 없다.
- **절차**: get 을 `""`·`"   "`·`"../../api/external/approvals/1"`·`"9f2c41ab/../x"`·`"abcg"`·
  65자 `"a"` 로 각각 부른다.
- **기대**: 전부 거부되고 **PocketAide 로 요청이 한 건도 가지 않는다.** 경로 조립 전에 hex·길이로
  걸러지기 때문이다.
- **자동화**: Go 단위 — `TestDebugSessionIDCannotBeAimedElsewhere`,
  `TestPocketAideDebugSessionRefusesBadArgumentsLocally`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC4

### 시나리오 5: 거부 사유가 빈 세션으로 둔갑하지 않는다
- **사전 조건**: 상대가 401 · 404 · 410 · 500 을 각각 답한다.
- **절차**: get 을 유효한 모양의 id 로 부른다.
- **기대**: 네 경우 모두 `isError: true` 이고 메시지가 각자 다르다 — 401 은 「호출자로 등록돼 있는가」,
  404 는 「없는 세션이거나 그 경로가 없는 판」, 410 은 「만료됐으니 새로 열라」, 500 은 상태 코드를
  말한다. 어느 것도 `observations: []` 로 오지 않는다.
- **자동화**: Go 단위 — `TestPocketAideDebugSessionRefusalsAreDistinguished`,
  `TestDebugSessionNeverArrivesAsASilentEmpty`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC5

### 시나리오 6: 미설정 배포는 두 도구 모두 거부한다
- **사전 조건**: `APPROVAL_GATE_URL` 이 없다.
- **절차**: create 와 get 을 각각 유효한 인자로 부른다.
- **기대**: 둘 다 `isError: true` 이고 「not configured」와 `APPROVAL_GATE_URL` 을 말한다. 있지도
  않은 세션을 돌려주지 않는다.
- **자동화**: Go 단위 — `TestPocketAideDebugSessionRefusedWhenUnconfigured`,
  `TestUnavailableRefusesBothHalves`. 통합 e2e: (해당 없음 — 미설정 배포는 변형 배포가 관측한다)
- **검증 대상 AC**: AC6
