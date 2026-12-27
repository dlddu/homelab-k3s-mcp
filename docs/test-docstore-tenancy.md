# 테스트 문서: docstore 테넌시 (opensearch_* · db_* 공통)

## 검증 대상 AC
- AC1: 테넌트마다 데이터가 따로다 (PRD: docstore-tenancy)
- AC2: 배정 없는 신원은 거부된다 (PRD: docstore-tenancy)
- AC3: 배정을 바꾸면 다음 호출부터 적용된다 (PRD: docstore-tenancy)
- AC4: 배정은 도구로도 다른 사이트로도 바꿀 수 없다 (PRD: docstore-tenancy)
- AC5: DB 하나를 다른 테넌트에 권한을 나눠 연다 (PRD: docstore-tenancy)

저장소 쪽 격리(파일 배치·SQL 우회·이름 검증)는 docstore 레포의 `tests/tenants.rs`가 단위로 닫는다.
여기서는 신원 → 테넌트 결정과 관리 화면을, API 키 셋을 가진 변형 배포
(`tests/k8s/kind/tenancy-variant.yaml`)와 실 docstore 픽스처로 본다. 주 배포는 인증을 끄고 돌아 신원이
`anonymous` 하나이고, `tests/integration/_tenancy.py`가 그룹 실행 전에 `default`에 배정한다.

## 테스트 시나리오

### 시나리오 1: 테넌트마다 데이터가 따로다
- **사전 조건**: 키 둘이 서로 다른 테넌트에 배정됨
- **실행 단계**: 두 키로 같은 인덱스·id에 쓰고 전체 검색, 한쪽에서 만든 데이터베이스를 다른 쪽에서 조회
- **기대 결과**: 둘 다 `created`, 검색은 자기 문서 1건씩, 조회는 `database_not_found_exception`
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/tenancy/tenancy_test.go` (`TestEveryCallRunsInTheCallersTenant`) +
  `internal/opensearch/tenant_test.go` (`TestTenantedClientNeverSendsAnUnscopedCall`) + 통합
  `tests/integration/docstore_tenancy_sc1.py`.

### 시나리오 2: 배정 없는 신원은 거부된다
- **사전 조건**: 배정하지 않은 키
- **실행 단계**: 다섯 도구와 `ping` 호출 후 관리 화면 조회
- **기대 결과**: 다섯 도구 모두 신원을 담은 도구 에러, `ping` 정상, 화면에 그 신원과 「거부 5회」
- **검증 AC**: AC2
- **자동화**: Go 단위 `internal/tenancy/tenancy_test.go` (`TestUnassignedCallerIsRefusedAndRecorded`,
  `TestFailedLookupRefusesInsteadOfFallingBack`) + `internal/admin/admin_test.go`
  (`TestPageShowsWaitingIdentitiesAndWhatTenantsHold`) + 통합 `tests/integration/docstore_tenancy_sc2.py`.

### 시나리오 3: 배정을 바꾸면 다음 호출부터 적용된다
- **사전 조건**: 배정된 키로 연 세션 하나, 그 테넌트의 문서 1건
- **실행 단계**: 다른 테넌트로 옮기고 검색 → 해제하고 검색 → 되돌리고 검색
- **기대 결과**: 0건 → 도구 에러 → 1건
- **검증 AC**: AC3
- **자동화**: 통합 `tests/integration/docstore_tenancy_sc3.py`.

### 시나리오 4: 배정은 도구로도 다른 사이트로도 바꿀 수 없다
- **사전 조건**: 배정된 키
- **실행 단계**: `db_*`로 데이터베이스 `tenancy`를 만들고 테이블 목록 조회, 관리 화면에 금지된 이름과
  다른 출처의 폼 전송
- **기대 결과**: 자기 테이블만 보이고, 이름은 422, 다른 출처는 403
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/tenancy/tenancy_test.go` (`TestChangesAreCheckedBeforeTheyAreWritten`,
  `TestAPIKeyIdentityFollowsTheKeyNotItsPosition`) + `internal/admin/admin_test.go`
  (`TestAnotherSiteCannotPostTheForms`, `TestRefusedAndFailedChangesSayWhy`) + 통합
  `tests/integration/docstore_tenancy_sc4.py`.

### 시나리오 5: DB 하나를 다른 테넌트에 권한을 나눠 연다
- **사전 조건**: 테넌트 둘, 한쪽이 만든 DB
- **실행 단계**: 읽기 전용으로 공유해 읽기·쓰기·`PRAGMA query_only` 시도 → 읽기·쓰기로 바꿔 쓰기 → 해제하고
  조회 → 공유받던 쪽이 같은 이름의 DB를 만든 뒤 다시 공유 시도
- **기대 결과**: 읽기만 되고 소유자의 쓰기는 계속 된다 → 쓴 행이 소유자에게 보인다 →
  `database_not_found_exception` → 422
- **검증 AC**: AC5
- **자동화**: Go 단위 `internal/tenancy/tenancy_test.go`
  (`TestSharedDatabaseIsTheOwnersWithinTheGivenAccess`) + `internal/admin/admin_test.go`
  (`TestDatabasesAreOfferedOnlyToTenantsWhoseNameIsFree`) + 통합 `tests/integration/docstore_tenancy_sc5.py`.
