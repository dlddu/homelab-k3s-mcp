# 테스트 문서: db_query · db_exec

## 검증 대상 AC
- AC1: 쓴 행을 그대로 읽는다 (PRD: db)
- AC2: 읽기 도구는 쓰지 않는다 (PRD: db)
- AC3: 한 호출이 한 작업 단위다 (PRD: db)
- AC4: 거부 사유가 구분된다 (PRD: db)
- AC5: 큰 결과는 잘리고 그렇다고 말한다 (PRD: db)
- AC6: 도구 표기 (PRD: db)
- AC7: 백엔드 접근(opensearch_* 와 같은 엔드포인트·인증) (PRD: db)
- AC8: 미설정 시 graceful 거부 (PRD: db)

백엔드의 SQL 의미(읽기 전용 판정·트랜잭션 롤백·제한·에러 매핑)는 docstore 레포의 `tests/sql.rs`가
단위로 닫는다. 여기서는 도구가 그것을 그대로 전달하는지를 실 docstore 픽스처
(`tests/k8s/kind/docstore.yaml`)로 본다. 각 e2e 파일은 자기 데이터베이스
`ci-<case>-<RUN_ID>`(`tests/integration/_db.py`)를 써서 서로·재실행과 섞이지 않는다.

## 테스트 시나리오

### 시나리오 1: 쓴 행을 그대로 읽는다
- **사전 조건**: 아직 없는 데이터베이스
- **실행 단계**: `db_exec`로 테이블·인덱스 배치 → 매개변수(한글 문자열·실수·객체) 삽입 → `db_query`로
  `json_extract` 포함 조회
- **기대 결과**: `rows_affected=1`·`last_insert_rowid=1`, 조회의 열 이름·값·타입이 쓴 그대로.
- **검증 AC**: AC1
- **자동화**: Go 단위 `internal/opensearch/sql_test.go` (`TestSQLQueryPostsStatementAndDecodesRows`) +
  `internal/server/db_test.go` (`TestDBQueryPassesArgumentsAndReturnsRows`) + 통합
  `tests/integration/db_sc1.py`.

### 시나리오 2: 읽기 도구는 쓰지 않는다
- **사전 조건**: 행 하나가 있는 테이블
- **실행 단계**: `db_query`로 `DELETE`, 그리고 `SELECT …; DELETE …` 호출 후 조회
- **기대 결과**: 두 호출 모두 도구 에러, 행은 그대로.
- **검증 AC**: AC2
- **자동화**: 통합 `tests/integration/db_sc2.py`.

### 시나리오 3: 한 호출이 한 작업 단위다
- **사전 조건**: UNIQUE 열이 있는 테이블
- **실행 단계**: `BEGIN; … COMMIT;` 배치(2행) → `BEGIN;`만 있는 배치 → 중간에 UNIQUE 위반이 나는
  `BEGIN … COMMIT` 배치 → 조회
- **기대 결과**: 첫 배치 `rows_affected=2`. 둘째는 「rolled back」 에러, 셋째는 UNIQUE 에러. 남은 행은
  첫 배치의 2행뿐.
- **검증 AC**: AC3
- **자동화**: Go 단위 `internal/server/db_test.go` (`TestDBExecKeepsOmittedParamsApartFromEmpty`) +
  `internal/opensearch/sql_test.go` (`TestSQLExecDistinguishesEmptyParamsFromBatch`) + 통합
  `tests/integration/db_sc3.py`.

### 시나리오 4: 거부 사유가 구분된다
- **사전 조건**: 없는 데이터베이스 이름 하나, PRIMARY KEY 테이블 하나
- **실행 단계**: 없는 데이터베이스 조회, 같은 키 두 번 삽입, 철자가 틀린 문장, 이어서 `ping`
- **기대 결과**: 각각 `database_not_found_exception`, `constraint_violation_exception`(UNIQUE),
  `sql_exception`(syntax) 도구 에러, `ping`은 `pong`.
- **검증 AC**: AC4
- **자동화**: Go 단위 `internal/opensearch/sql_test.go` (`TestSQLErrorsKeepBackendTypeAndReason`,
  `TestSQLMissingDatabaseIsAnError`) + `internal/server/db_test.go`
  (`TestDBBackendErrorIsAToolError`, `TestDBToolsRejectBadArgumentsBeforeTheBackend`) + 통합
  `tests/integration/db_sc4.py`.

### 시나리오 5: 큰 결과는 잘리고 그렇다고 말한다
- **사전 조건**: 1~30 이 든 테이블
- **실행 단계**: `max_rows=10`, `max_rows=30`으로 조회
- **기대 결과**: 10행·`truncated=true`(1~10), 30행·`truncated=false`. 범위 밖 `max_rows`는 백엔드에
  닿지 않고 거부된다.
- **검증 AC**: AC5
- **자동화**: Go 단위 `internal/opensearch/sql_test.go`
  (`TestSQLQueryRejectsMaxRowsOutOfRangeWithoutCalling`) + 통합 `tests/integration/db_sc5.py`.

### 시나리오 6: 도구 표기
- **사전 조건**: 서버 기동
- **실행 단계**: `tools/list` 호출
- **기대 결과**: `db_query` readOnly·idempotent, `db_exec` destructive·비멱등, 둘 다 `database`·`sql`
  필수, `max_rows`는 `db_query`에만.
- **검증 AC**: AC6
- **자동화**: Go 단위 `internal/server/db_test.go` (`TestToolsListAdvertisesDBTools`) + 통합
  `tests/integration/db_sc6.py`.

### 시나리오 7: 백엔드 접근 경로
- **사전 조건**: `OPENSEARCH_ENDPOINT`가 http-trace 프록시(`tests/k8s/kind/http-trace.yaml`) 너머의 실
  docstore 를 가리킴(인증 없음 모드)
- **실행 단계**: `db_exec`·`db_query` 호출 후 프록시 기록 조회
- **기대 결과**: `POST /_db/<db>/_exec`·`POST /_db/<db>/_query`가 docstore 업스트림에 2xx 로 닿았고
  `Authorization`·세션 토큰 헤더가 없다. 데이터베이스 이름은 경로에서 이스케이프된다.
- **검증 AC**: AC7
- **자동화**: Go 단위 `internal/opensearch/sql_test.go` (`TestSQLDatabaseNameIsPathEscaped` — 인증
  모드별 헤더는 opensearch_* 와 공통인 `do()`의 단위가 닫는다) + 통합 `tests/integration/db_sc7.py`.

### 시나리오 8: 미설정 시 도구 에러
- **사전 조건**: `OPENSEARCH_ENDPOINT` 미설정 배포 변형
- **실행 단계**: 두 도구 호출
- **기대 결과**: 둘 다 unavailable 도구 에러, 직후 `ping` 정상.
- **검증 AC**: AC8
- **자동화**: Go 단위 `internal/opensearch/sql_test.go` (`TestUnavailableFailsSQLCalls`) +
  `internal/server/db_test.go` (`TestDBToolsUnavailableWithoutBackend`) + 통합
  `tests/integration/db_sc8.py`.
