# 테스트 문서: pocket_aide_task_pin_diagnostics_get

## 검증 대상 AC
- AC1: 본인의 이력과 이상 징후 조회 (PRD: pocket_aide_task_pin_diagnostics_get)
- AC2: 대상을 고를 수 없다 (PRD: pocket_aide_task_pin_diagnostics_get)
- AC3: 실패를 빈 이력으로 답하지 않는다 (PRD: pocket_aide_task_pin_diagnostics_get)

> **자동화 상태**: Go 단위가 모의 상대(`httptest`)로 검증한다. 통합 e2e 는 픽스처 핀(`POCKET_AIDE_SHA`)이 가리키는 판에
> 이 경로가 없어 `(미작성)` 이다. 판정 규칙과 앱 계측의 시험은 `dlddu/pocket-aide` 쪽에 있다.

## 테스트 시나리오

### 시나리오 1: 고정이 사라진 자리를 이력과 판정으로 읽는다
- **사전 조건**: 등록된 사용자의 앱이 여러 고정을 하나로 덮어쓴 이력을 보냈다.
- **절차**: `{"limit": 1, "before": 50}` 으로 부른다.
- **기대**: 이벤트의 `before`·`after`·`evicted: []` 가 그대로 오고 보지 않은 `shown` 은 없는 채로 온다. `findings` 에 `overwrite_dropped_pins` 와 두 ViewModel 이 있다. 어휘 밖 필드는 없다. 상대에게 간 요청은 한 건이고 질의는 `limit`·`before` 뿐이다.
- **자동화**: Go 단위 — `TestPocketAideTaskPinDiagnosticsGetReturnsTheHistory`, `TestToolsListAdvertisesPocketAideTaskPinDiagnosticsGet`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC1

### 시나리오 2: 남의 이력을 고를 수 없다
- **사전 조건**: 없다.
- **절차**: `user`·`user_id`·`install`·`session`, 범위 밖 `limit`·`before` 로 각각 부른 뒤 `{}` 로 부른다.
- **기대**: 앞은 모두 `-32602` 이고 상대로 가지 않는다. `{}` 는 한 건이 나가고 빈 이력이 빈 배열로 온다.
- **자동화**: Go 단위 — `TestPocketAideTaskPinDiagnosticsGetRefusesAnyoneElse`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC2

### 시나리오 3: 거부 사유가 빈 이력으로 둔갑하지 않는다
- **사전 조건**: 상대가 401 · 404 · 500 · 깨진 200 · `{}` 를 답하거나 `APPROVAL_GATE_URL` 이 없다.
- **절차**: 각 상황에서 인자 없이 부른다.
- **기대**: 모두 `isError: true` 이고 서로 다른 문장이다.
- **자동화**: Go 단위 — `TestPocketAideTaskPinDiagnosticsGetSurfacesRefusals`. 통합 e2e: (미작성 — 픽스처 핀)
- **검증 대상 AC**: AC3
