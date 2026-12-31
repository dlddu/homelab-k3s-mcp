# 테스트 문서: pocket_aide_app_update_get · pocket_aide_app_update_start

## 검증 대상 AC
- AC1: 소유자의 기기와 업데이트 상태를 읽는다 (PRD: pocket_aide_app_update)
- AC2: 게시된 버전으로 업데이트를 요청한다 (PRD: pocket_aide_app_update)
- AC3: 잘못된 요청은 보내기 전에 거부한다 (PRD: pocket_aide_app_update)
- AC4: 거부 사유를 구분한다 (PRD: pocket_aide_app_update)

> 통합 e2e 는 네 시나리오 모두 `(미작성)` 이다. `POCKET_AIDE_SHA` 가 가리키는 판에 `/api/external/app-updates` 가 없다.

## 테스트 시나리오

### 시나리오 1: 설치본과 업데이트 하나를 읽는다
- **사전 조건**: 이 서버가 호출자로 등록돼 있고 앱이 버전을 보고한 상태
- **실행 단계**: 인자 없이 조회 → `update_id` 로 조회
- **기대 결과**: 개요와 요청 하나가 각각 돌아오고 `current_version` 이 폰의 실제 버전이다
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/server/pocket_aide_app_update_test.go` (`TestPocketAideAppUpdateGetReadsTheOverviewOrOneUpdate`, `TestToolsListAdvertisesPocketAideAppUpdateTools`). 통합 e2e `(미작성)`
- **구현 상태**: 구현됨

### 시나리오 2: 업데이트를 요청하고 접수로 답한다
- **사전 조건**: 더 새로운 릴리스가 게시된 상태
- **실행 단계**: `pocket_aide_app_update_start` 를 두 번 호출
- **기대 결과**: 첫 호출은 `created: true`·`REQUESTED`, 둘째는 같은 요청에 `created: false`
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/server/pocket_aide_app_update_test.go` (`TestPocketAideAppUpdateStartReportsAcceptance`). 중복 병합은 pocket-aide 의 `TestAgentStartsTheSameUpdateOnceAndSeesTheRealVersion` 이 본다. 통합 e2e `(미작성)`
- **구현 상태**: 구현됨

### 시나리오 3: URL·남의 사용자·잘못된 식별자는 나가지 않는다
- **사전 조건**: 서버 기동
- **실행 단계**: `url`·`user`·경로 모양 식별자·빈 요청자·0 버전으로 호출
- **기대 결과**: 모두 오류이고 PocketAide 요청이 0건이다
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/server/pocket_aide_app_update_test.go` (`TestPocketAideAppUpdateRefusesBadArgumentsWithoutAsking`). 통합 e2e `(미작성)`
- **구현 상태**: 구현됨

### 시나리오 4: 거부 사유가 구분돼 돌아온다
- **사전 조건**: 401·404·409·500 으로 답하는 상대와 미설정 배포
- **실행 단계**: 각각에서 호출
- **기대 결과**: 사유가 서로 다르게 읽히고 어느 것도 성공이 아니다
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/server/pocket_aide_app_update_test.go` (`TestPocketAideAppUpdateSurfacesRefusals`). 통합 e2e `(미작성)`
- **구현 상태**: 구현됨
