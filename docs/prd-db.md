# PRD: db_query · db_exec

docstore(`dlddu/docstore`)가 문서 인덱스 옆에 두는 **이름 붙은 SQL 데이터베이스**(SQLite 파일 하나 =
데이터베이스 하나, 같은 EFS 볼륨)를 읽고 쓰는 두 도구. `db_query`는 읽기 전용 문장 하나를 돌려 행을
돌려주고, `db_exec`는 테이블을 만들고 행을 바꾼다. 백엔드 API는 docstore 의 `/_db`
(`GET /_db` · `POST /_db/{name}/_query` · `POST /_db/{name}/_exec`)다.

## 달성 가치
- **V4: 운영 지식의 축적·검색** — 검색보다 표가 맞는 운영 기록(작업 원장·체크리스트·수치 이력)을
  전문 검색 문서와 같은 저장소에 쌓고, 조건·집계로 다시 꺼낸다.
- **V3: 안전한 운영(Safe-by-default)** — 읽기 도구는 쓰지 못하고, 한 호출이 끝나면 트랜잭션이
  남지 않으며, 결과 크기와 실행 시간에 상한이 있다.

## 도구 개요
- `db_query` 입력: `database`(필수), `sql`(필수), `params`(선택, 배열), `max_rows`(선택, 1~10000,
  기본 1000)
- `db_exec` 입력: `database`(필수), `sql`(필수), `params`(선택, 배열)
- 동작:
  - 데이터베이스 이름은 `[a-z0-9_-]` 1~64자, 영숫자로 시작. `db_exec`가 처음 쓸 때 만들어지고,
    없는 데이터베이스를 `db_query`로 읽으면 빈 결과가 아니라 에러다.
  - `params`는 `?`/`?N` 자리에 순서대로 묶인다 — 문자열·숫자·null 그대로, 불리언은 0/1, 배열·
    객체는 JSON 텍스트(그래서 `json_extract`가 통한다).
  - `db_query`는 **문장 하나**, 그것도 쓰지 않는 문장만 돌린다. 행은 `max_rows`나 약 1 MiB에서
    멈추고 `truncated`가 남은 행이 있었는지 말한다. 블롭은 `{"$base64": ...}`.
  - `db_exec`는 `params`가 있으면(빈 배열 포함) 문장 하나, 없으면 전체 텍스트를 배치로 돌린다.
    `rows_affected`(이 호출이 바꾼 행 전부)와 `last_insert_rowid`를 돌려준다.
  - 한 호출 = 한 작업 단위: 호출이 끝날 때 열린 트랜잭션은 롤백되고 에러가 된다. 실패한 배치는
    자기 트랜잭션을 롤백한다. 문장은 30초 뒤 중단된다.
- 서버 요구 설정: `OPENSEARCH_ENDPOINT` · 인증 설정 (opensearch_* 와 공유 — 운영 백엔드
  docstore 가 두 API 를 함께 연다). OpenSearch 로 되돌아간 배포에서는 `/_db`가 없어 두 도구가
  백엔드의 4xx 를 도구 에러로 돌려준다.
- 어노테이션: `db_query` — `readOnlyHint=true`, `idempotentHint=true`, `openWorldHint=true` /
  `db_exec` — `readOnlyHint=false`, `destructiveHint=true`, `idempotentHint=false`,
  `openWorldHint=true`
- 승인 게이트: 둘 다 쿠버네티스 자원에 닿지 않는다(`touchesNothing`) — opensearch_* 와 같은 분류.

## Acceptance Criteria

### AC1: 쓴 행을 그대로 읽는다
- **설명**: `db_exec`가 없는 데이터베이스를 만들고 테이블·행을 쓰면, `db_query`가 같은 값을 같은
  타입으로 돌려준다(정수·실수·문자열·null, 객체 인자는 JSON 텍스트). 열 이름이 순서대로 온다.
- **달성 가치**: V4
- **검증 방법**: 테이블 생성 배치 → 매개변수 삽입 → 같은 행 조회 결과가 쓴 값과 같다.

### AC2: 읽기 도구는 쓰지 않는다
- **설명**: `db_query`는 쓰는 문장과 문장 둘 이상을 거부하고, 거부된 호출은 데이터를 바꾸지 않는다.
- **달성 가치**: V3
- **검증 방법**: `DELETE`·`SELECT …; DELETE …`가 도구 에러로 돌아오고 행은 그대로다.

### AC3: 한 호출이 한 작업 단위다
- **설명**: 한 배치 안의 `BEGIN … COMMIT`은 함께 커밋된다. 열린 채 끝난 트랜잭션은 롤백되고
  에러가 되며, 실패한 배치는 자기 트랜잭션을 롤백한다 — 다음 호출이 앞 호출의 트랜잭션을
  물려받는 일은 없다.
- **달성 가치**: V3
- **검증 방법**: 커밋된 배치의 행만 남고, 열린 트랜잭션·실패한 배치의 행은 남지 않는다.

### AC4: 거부 사유가 구분된다
- **설명**: 없는 데이터베이스(`database_not_found_exception`), 제약 위반
  (`constraint_violation_exception`), SQL 오류(`sql_exception`)가 서로 다른 유형과 SQLite 메시지를
  담은 도구 에러로 돌아오고, 서버·다른 도구에는 영향이 없다.
- **달성 가치**: V3
- **검증 방법**: 세 경우의 에러 문구에 각 유형이 있고, 직후 `ping`이 정상이다.

### AC5: 큰 결과는 잘리고 그렇다고 말한다
- **설명**: `db_query`의 행은 `max_rows`(기본 1000, 최대 10000)나 약 1 MiB에서 멈추고
  `truncated=true`가 남은 행이 있었음을 말한다. 범위 밖 `max_rows`는 백엔드에 닿기 전에 거부된다.
- **달성 가치**: V3
- **검증 방법**: 30행 테이블에 `max_rows=10`이면 10행·`truncated=true`, `max_rows=30`이면
  30행·`truncated=false`.

### AC6: 도구 표기
- **설명**: `tools/list`가 `db_query`를 읽기 전용·멱등으로, `db_exec`를 파괴적·비멱등으로 광고한다.
  `max_rows`는 `db_query`에만 있다.
- **달성 가치**: V3
- **검증 방법**: `tools/list` 응답의 어노테이션과 입력 스키마.

### AC7: 백엔드 접근(opensearch_* 와 같은 엔드포인트·인증)
- **설명**: 두 도구는 `OPENSEARCH_ENDPOINT`의 `/_db/{name}/_query`·`/_db/{name}/_exec`로 가며,
  인증 모드(없음·basic·SigV4)는 opensearch_* 와 같은 설정을 쓴다. 운영(없음 모드)에서는 요청이
  `Authorization`·세션 토큰 없이 클러스터 내부 HTTP 로 docstore 에 닿는다.
- **달성 가치**: V4
- **검증 방법**: 프록시 기록에 두 요청이 자격증명 헤더 없이 2xx 로 남는다.

### AC8: 미설정 시 graceful 거부
- **설명**: `OPENSEARCH_ENDPOINT`가 없으면 두 도구가 unavailable 도구 에러를 돌려주며, 서버
  기동·다른 도구에는 영향이 없다.
- **달성 가치**: V3
- **검증 방법**: 미설정 배포에서 두 도구가 unavailable 에러를 돌려주고 `ping`이 정상이다.
