# 테스트 문서: pocket_aide_task_pin_diagnostics_get

## 검증 대상 AC
- AC1: 본인의 이력과 이상 징후 조회 (PRD: pocket_aide_task_pin_diagnostics_get)
- AC2: 대상을 고를 수 없다 (PRD: pocket_aide_task_pin_diagnostics_get)
- AC3: 실패를 빈 이력으로 답하지 않는다 (PRD: pocket_aide_task_pin_diagnostics_get)

> **자동화 상태**: Go 단위는 모의 상대(`httptest`)로 이 서버의 몫만 보고, 통합 e2e 는 **실물 PocketAide** 를 상대로
> 두 서버가 맞물린 결과를 본다. 공용 핀(`POCKET_AIDE_SHA`)에는 이 경로가 없어, dlddu/pocket-aide#566 의 커밋
> (`tests/integration/_task_pins.py` 의 `POCKET_AIDE_TASK_PINS_SHA`)으로 빌드한 서버를
> `tests/k8s/kind/pocket-aide-task-pins.yaml` 로 따로 띄운다. 빌드와 배포는 그 헬퍼가 한다. #566 이
> 머지되고 공용 핀이 그 뒤로 옮겨 가면 이 격리 배포는 접을 수 있다. 판정 규칙과 앱 계측의 시험은
> `dlddu/pocket-aide` 쪽에 있다.

## 테스트 시나리오

### 시나리오 1: 고정이 사라진 자리를 이력과 판정으로 읽는다
- **사전 조건**: 등록된 사용자의 앱이 세 작업을 고정한 뒤 다른 ViewModel 이 하나로 덮어쓴 이력과, 필터로 숨긴 목록을 보냈다.
- **절차**: `limit: 2` 로 부르고 `next_before` 로 끝까지 이어 읽는다.
- **기대**: 이벤트가 빠짐과 겹침 없이 오고 판정은 어느 쪽에서나 같다. 덮어쓰기는 사라진 세 작업과 두 ViewModel 을 든 `suspected_loss`, 숨김은 `explained` 다. `evicted: []` 는 빈 채로, 보지 않은 `shown` 은 없는 채로 온다. 앱이 끼워 보낸 제목은 저장되지 않는다.
- **자동화**: 통합 e2e — `tests/integration/pocket_aide_task_pin_diagnostics_sc1.py`. Go 단위 — `TestPocketAideTaskPinDiagnosticsGetReturnsTheHistory`(상대에게 가는 요청 한 건과 그 질의, 어휘 밖 필드), `TestToolsListAdvertisesPocketAideTaskPinDiagnosticsGet`
- **검증 대상 AC**: AC1

### 시나리오 2: 남의 이력을 고를 수 없다
- **사전 조건**: 두 사용자가 각자 MCP 배포를 호출자로 등록했고 이력도 각자 있다.
- **절차**: 한쪽만 이력이 있을 때와 둘 다 있을 때 두 배포로 부르고, 상대를 가리키는 `user`·`install` 로도 부른다.
- **기대**: 각 배포는 자기를 등록한 사용자의 이벤트와 판정만 받고, 이력이 없는 쪽은 빈 배열을 받는다. 상대를 가리키는 인자는 `-32602` 다.
- **자동화**: 통합 e2e — `tests/integration/pocket_aide_task_pin_diagnostics_sc2.py`. Go 단위 — `TestPocketAideTaskPinDiagnosticsGetRefusesAnyoneElse`(거부 인자 전체와, 거부가 상대로 가지 않음)
- **검증 대상 AC**: AC2

### 시나리오 3: 거부 사유가 빈 이력으로 둔갑하지 않는다
- **사전 조건**: 등록되지 않은 배포, 경로가 없는 판에 붙은 배포, `APPROVAL_GATE_URL` 이 없는 배포가 있고, 한 사용자의 저장된 행 하나가 깨져 있다.
- **절차**: 각 상황에서 인자 없이 부른다.
- **기대**: 401 · 404 · 미설정 · 500 이 서로 다른 문장의 `isError: true` 로 온다. 500 은 행이 깨진 사용자에게만 나고, 그 행을 지우면 이력이 다시 읽힌다.
- **자동화**: 통합 e2e — `tests/integration/pocket_aide_task_pin_diagnostics_sc3.py`. Go 단위 — `TestPocketAideTaskPinDiagnosticsGetSurfacesRefusals`(실물이 내지 않는 깨진 200 과 `{}` 까지)
- **검증 대상 AC**: AC3

### 시나리오 4: 30일이 지난 기록은 사라지고 남은 기록은 재시작을 넘긴다
- **사전 조건**: 앱이 적은 시각이 30일을 넘긴 기록, 곧 넘길 기록, 방금 적은 기록을 한 번에 보낸다.
- **절차**: 바로 부르고, 만료를 기다려 다시 부르고, PocketAide 를 재시작한 뒤 또 부른다.
- **기대**: 첫째는 저장되지 않는다. 둘째는 읽히다가 만료되면 읽히지 않고, 재시작 때의 정리로 디스크에서도 지워진다. 셋째는 재시작 뒤에도 읽힌다.
- **자동화**: 통합 e2e — `tests/integration/pocket_aide_task_pin_diagnostics_sc4.py`
- **검증 대상 AC**: AC1
