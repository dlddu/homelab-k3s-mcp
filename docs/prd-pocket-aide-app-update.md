# PRD: pocket_aide_app_update_get · pocket_aide_app_update_start

채팅 세션에서 PocketAide 안드로이드 앱의 직접 업데이트(Play 스토어를 열지 않는 갱신)를 시작하고 결과를 확인하는 도구 둘.

## 달성 가치
- **V5: 클러스터 내부 앱 기능의 도구화** — PocketAide 의 `/api/external/app-updates` 를 도구로 연다.
- **V3: 안전한 운영(Safe-by-default)** — 요청만 남긴다. 내려받기·검증은 앱이, 설치 결정은 폰의 시스템 확인 창이 한다.

## 도구 개요
- `pocket_aide_app_update_get`: 인자 없이 부르면 설치본·최신 릴리스·최근 요청을, `update_id` 를 주면 그 요청 하나를 읽는다.
- `pocket_aide_app_update_start`: `installation_id`·`version_code`·`requester` 로 업데이트를 요청한다. URL 인자는 없다.
- 상태: `REQUESTED`(접수) · `DOWNLOADING` · `AWAITING_USER`(사용자 확인 대기) · `INSTALLED`(새 버전이 실행돼 보고함) · `FAILED` · `CANCELLED` · `EXPIRED`.
- 설정·자격 증명은 `pocket_aide_notification_send` 와 같다. 쿠버네티스 권한을 쓰지 않아 승인 게이트 밖이다.
- PocketAide 에 이 경로가 먼저 배포돼 있어야 한다.

## Acceptance Criteria

### AC1: 소유자의 기기와 업데이트 상태를 읽는다
- **설명**: 이 서버를 호출자로 등록한 사용자의 설치본·최신 릴리스·요청만 돌려준다. `current_version` 은 폰이 마지막으로 보고한 실제 버전이다.
- **달성 가치**: V5
- **검증 방법**: 조회 1건이 projected 토큰으로 나가고 PocketAide 의 답이 그대로 돌아온다.

### AC2: 게시된 버전으로 업데이트를 요청한다
- **설명**: 접수되면 `created: true` 와 요청을 돌려준다. 같은 기기·버전을 다시 요청하면 진행 중인 요청에 합쳐진다(`created: false`).
- **달성 가치**: V5
- **검증 방법**: `POST` 1건에 세 인자만 실리고, 접수 상태가 설치 완료와 구분된다.

### AC3: 잘못된 요청은 보내기 전에 거부한다
- **설명**: URL·사용자 같은 모르는 인자, 형식이 다른 식별자, 빈 요청자를 거부한다.
- **달성 가치**: V3
- **검증 방법**: 각 경우에 오류가 돌아오고 PocketAide 요청이 0건이다.

### AC4: 거부 사유를 구분한다
- **설명**: 호출자 미등록, 구 버전 PocketAide, 남의 기기·미게시 버전, 직접 업데이트를 지원하지 않는 설치본, 새롭지 않은 버전, 미설정이 서로 다르게 읽힌다.
- **달성 가치**: V3
- **검증 방법**: 응답마다 도구 에러 문구가 다르고 성공으로 보이지 않는다.

## 결정 사항
- **설치를 끝내는 도구가 아니다.** Android 의 사용자 확인을 대신할 수 없고, 도구 설명이 `INSTALLED` 전에는 완료로 보고하지 말라고 말한다.
- **기능이 꺼진 앱은 거부된다.** 직접 업데이트는 Google Play 정책과 충돌해 PocketAide 쪽에서 기본 꺼짐이다. 꺼진 앱은 `unsupported_installation` 이다.
