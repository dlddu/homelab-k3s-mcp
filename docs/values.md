# homelab-k3s-mcp 제품 가치 문서

이 문서는 homelab-k3s-mcp의 **최상위 판단 기준**이다. 이후 작성되는 모든 문서
(PRD, Acceptance Criteria, 테스트 문서)는 "이 문서가 어떤 가치에 기여하는가?"를
여기에 정의된 가치를 기준으로 판단한다.

## 제품 소유자

- **홈랩 운영자** — 이 제품의 가치를 정의하고 우선순위를 정하는 책임자.
  homelab-k3s-mcp가 운영하는 k3s 클러스터와 연결된 클라우드 리소스의 소유자이며,
  AI 어시스턴트(MCP)를 통해 자신의 홈랩을 운영하는 당사자이기도 하다.

## 제품 가치

### V1: 자연어로 클러스터 운영

- **유형**: 추상적
- **설명**: 운영자가 `kubectl`을 직접 작성하지 않고 AI 어시스턴트(MCP)를 통해 k3s
  클러스터를 운영한다. 네임스페이스·워크로드 조회, 컨테이너 로그 확인, 파드 진단,
  롤링 재시작, 레플리카 스케일 조정을 자연어 의도만으로 수행한다. 이 가치가 지향하는
  방향은 **홈랩 운영의 마찰(명령어 암기·반복 타이핑·컨텍스트 전환)을 줄이는 것**이다.
  도구는 **리소스 좌표**(`apiVersion`+`kind`+`namespace`+`name`)로 대상을 지정하므로
  종류가 늘어도 도구가 늘지 않고, **쿠버네티스 RBAC verb와 1:1**이라 도구 목록이 곧
  권한 목록이다.
- **관련 도구**: `resource_list`, `resource_get`, `resource_create`, `resource_update`,
  `resource_patch`, `resource_delete`, `resource_exec`, `resource_attach`,
  `resource_port_forward`, `resource_proxy`, `api_resources`, `ping`
- **경계**: 쿠버네티스 API를 직접 다루는 도구만 여기 속한다. 클러스터 위에 올라간 **앱의
  기능**을 도구로 여는 것은 V5의 몫이다.

### V2: 단명·최소권한 자격증명

- **유형**: 구체적
- **설명**: 장수 PAT나 클라우드 키를 복사해 들고 다니지 않고, 필요한 순간에 **짧은
  수명의 스코프된 자격증명**을 발급받는다. 서버의 베이스 자격증명(쿠버네티스
  인스턴스 프로파일, GitHub App 개인키, Grafana 발급 토큰)은 서버에만 머물고
  운영자에게 노출되지 않는다.
- **측정 가능 목표**:
  - GitHub App 설치 토큰 — 수명 약 1시간, repo 및 권한의 부분집합으로 스코프 가능
  - Grafana Cloud 토큰 — 수명 1시간, read-only(메트릭·로그)로 고정
  - AWS config — 정적 키 없이 AssumeRole로 **고정된 단일 S3 객체**만 조회
  - OpenSearch 계열 백엔드 — AWS 관리형을 쓸 때(SigV4 모드) 정적 키 없이 AssumeRole 단명 자격증명으로 서명
  - drop 파일 공유 토큰 — 수명 기본 1시간(최대 24시간), drop 안에서만 쓰이는 API 키. 서버의 베이스
    자격증명은 audience `drop` 으로 좁힌 ServiceAccount 토큰이고 공유 비밀이 없다
  - GitHub commit status — **쓰기는 토큰으로 발급하지 않는다.** 발급 토큰 어디에도
    `statuses: write`가 실리지 않고(읽기 `statuses: read`는 발급), 이 서버는 status 를 쓰지도
    않는다 — 도구는 PocketAide 에 요청만 남기고, 사람이 승인하면 PocketAide 가 자기 GitHub App 으로
    그 repo 하나·`statuses: write` 로 좁힌 토큰을 받아 쓴다(2026-11-12)
- **관련 도구**: `github_app_installation_token`, `grafana_token`, `aws_config_get`,
  `github_commit_status_request`, `drop_token_issue`
- **원칙 (2026-09-19 추가)**: 권한을 **토큰째 내주는 것**과 **도구가 좁은 동작으로 대신 행사하는
  것**은 다르다. 한 권한이 다른 시스템의 판정을 위조할 수 있으면(예: 필수 status 검사) 앞의 방식에서
  빼고 뒤의 방식으로만 연다.

### V3: 안전한 운영 (Safe-by-default)

- **유형**: 추상적 (일부 구체적)
- **설명**: 운영자가 도구를 신뢰하고 쓸 수 있도록 **기본값이 안전하게** 설계된다.
  의도하지 않은 파괴적 동작, 무인증 접근, 통합 미설정으로 인한 서버 다운이 기본적으로
  차단된다.
- **구체적 근거**:
  - `/mcp` 엔드포인트는 인증 없이 접근할 수 없다 — 대화형 클라이언트는 OAuth 2.0
    Bearer(RS256 JWT + JWKS 검증)로, 자동화(비대화형) 클라이언트는 정적 API 키로
    인증한다. 두 방식은 병행 가능하며 최소 하나는 활성이어야 한다.
  - 파괴적 도구는 `destructiveHint`로 명시된다 — `resource_create`, `resource_update`,
    `resource_patch`, `resource_delete`, `resource_exec`, `resource_attach`,
    `resource_port_forward`, `resource_proxy`, `dear_baby_reset_user`, `session_write`,
    `session_delete`.
  - **변경 동사는 사람의 사전 승인을 거친다** — `apply`·`delete`·`scale`·`exec`에 해당하는
    도구 호출은 PocketAide(`dlddu/pocket-aide`)의 판정이 `APPROVED`일 때만 클러스터에
    도달한다. `destructiveHint`가 클라이언트에 대한 광고에 그치는 데 반해, 이 게이트는
    서버 쪽에서 실행 자체를 막는다. 승인이 확인되지 않은 모든 경우(거절·만료·타임아웃·
    통신 실패·미설정)는 거부다.
  - **Secret은 읽기도 쓰기도 승인을 거친다** — `v1/Secret`은 verb와 무관하게 게이트를
    통과해야 실행된다(`prd-resource-generic` AC16). `list`만 예외인데, Table 표현이
    apiserver에서 만들어져 값이 전송되지 않기 때문이다(AC17).
  - 통합(k8s/GitHub/AWS/Grafana/OpenSearch/session-platform)이 미설정이어도 서버는 죽지
    않고 해당 도구만 에러를 반환한다(graceful degradation).
  - **클러스터 RBAC는 더 이상 경계가 아니다** — `k8s/rbac.yaml`은 `cluster-admin`
    바인딩이며, 피해 범위를 구조적으로 제한하지 않는다. 이 가치를 떠받치는 것은 승인
    게이트 하나이고, 게이트에 결함이 나면 남는 방어선이 없다. 이는 **의도된 트레이드오프**다
    — 근거와 비용은 `doc-tracker/`의 「수용된 위험」에 적는다.
- **관련 도구/구성**: 전 도구 공통(인증), `internal/auth`, `k8s/rbac.yaml`,
  도구 어노테이션(`destructiveHint`), 승인 게이트(`internal/approvalgate`,
  `prd-approval-gate.md`)

### V4: 운영 지식의 축적·검색

- **유형**: 추상적
- **설명**: 운영자가 홈랩을 운영하며 생기는 문서·기록·지식(트러블슈팅 노트, 구성 결정,
  절차 등)을 AI 어시스턴트를 통해 축적하고, 필요한 순간 자연어로 검색해 재사용한다. 이
  가치가 지향하는 방향은 **흩어진 운영 지식을 검색 가능한 한 곳에 모아, 같은 문제를 두 번
  풀지 않게 하는 것**이다.
- **기반 인프라**: docstore(`dlddu/docstore`) — EFS 볼륨에 문서당 JSON 파일로 저장하는
  자체 저장소로, OpenSearch REST의 필요한 부분(`_search`·`_doc`)만 말한다. Sablier로
  scale-to-zero되어 유휴 시 파드가 없고, 클러스터 안에서만(파드 대역 허용 목록) 닿는다.
  (2026-07-02 ~ 2026-10-30에는 OpenSearch Serverless `kubernetes-docs` 컬렉션이었다.) 도구는
  OpenSearch REST 와이어 형식만 쓰고 인증(없음·basic·SigV4)을 설정으로 고르므로, OpenSearch로
  되돌아가는 것은 코드 변경 없는 설정 변경이다.
- **관련 도구**: `opensearch_search`, `opensearch_document_put`,
  `opensearch_document_delete`, `db_query`, `db_exec` (docstore 가 인덱스 옆에 두는 SQL
  데이터베이스 — 검색보다 표가 맞는 기록용, 2026-12-10), `role_get`, `role_session_start`
  (에이전트 역할의 지침을 버전으로 쌓고 세션을 한 버전에 묶는다, 2026-12-17)

### V5: 클러스터 내부 앱 기능의 도구화

- **유형**: 추상적
- **설명**: 클러스터 안에서만 닿는 앱의 기능(내부 서비스 API, 파드 안의 CLI)을 MCP 도구
  표면으로 끌어올려, 운영자가 포트포워딩·`kubectl exec`·인그레스 공개 없이 AI 어시스턴트를
  통해 다룬다. 노출되는 것은 앱 전체가 아니라 **도구로 명시한 동작뿐**이며, 그 동작의 안전
  장치(인증 게이트·파괴적 표기·미설정 거부)는 V3가 담당한다. 이 가치가 지향하는 방향은
  **앱을 외부에 열지 않고도 필요한 조작만 좁게 열어주는 것**이다.
- **경계**: V1이 쿠버네티스 API 자체를 다루는 반면, V5는 클러스터 안에서 돌고 있는 앱의
  도메인 기능을 다룬다. 같은 `kubectl exec`을 쓰더라도 목적이 앱 상태 조작이면 V5다.
- **관련 도구**: `dear_baby_reset_user`, `session_create`, `session_list`, `session_read`,
  `session_write`, `session_delete`, `session_recover`, `session_archive`, `session_restore`,
  `pocket_aide_notification_send`,
  `drop_token_issue`

### V6: 서버 운영 통계

- **유형**: 구체적
- **설명**: 운영자가 서버의 **상태와 쓰임새를 수치로** 안다 — ⑴ **운영 건강도**(거부율·에러율·
  지연이 늘고 있는가), ⑵ **사용 패턴**(어떤 도구를 얼마나 쓰는가, 홈랩을 실제로 어떻게 쓰고
  있는가). 이 가치가 지향하는 방향은 **감으로 운영하지 않는 것**이다. 사용자가 한 명인 홈랩에서는
  「요즘 느려진 것 같다」·「이 도구는 안 쓰는 것 같다」가 전부 인상으로 남고, 인상은 도구를
  늘릴지 줄일지, 무엇을 고칠지 정해 주지 못한다.
- **측정 가능 목표**:
  - **건강도**: 도구별 거부율·에러율과 처리 지연 분포를 시계열로 본다. 게이트 대기는 처리
    지연과 분리해 본다(기다린 것은 사람이다)
  - **사용 패턴**: 도구별 호출 수를 시계열로 보고, 메트릭 라벨이 담을 수 없는 차원(리소스 종류·
    호출 주체·시간대)은 **이벤트 기록에서 집계**한다
  - **두 층으로 나눈다**: 상한이 확정된 저차원 메트릭 + 고차원 질의가 가능한 이벤트 기록.
    한 층으로는 둘 다 못 한다 — 메트릭에 차원을 더하면 계열이 폭발하고, 기록만 두면 추세를 보려
    매번 전수 집계를 해야 한다
  - **통계에 싣지 않는 것**: 자격증명 값, Secret 본문, `exec`·`proxy`의 페이로드와 응답 본문.
    집계의 재료가 V2가 좁혀 둔 노출 면을 되돌리지 않는다
  - 기록·메트릭은 **파드 stdout 너머로 보존**된다 — 추세는 파드 수명보다 길다. 수집·보존 경로는
    가치가 정하지 않고 PRD에서 정한다
  - **범위 밖**: 분산 트레이싱(스팬·전파)
- **경계**: V4는 **사람이 의도해서 쓰는** 운영 지식이고, V6는 **서버가 자동으로 남기는** 수치다.
  V2의 `grafana_token`은 운영자가 관측 스택에 접근할 자격증명을 내주는 것이지 서버 자신의
  통계가 아니다. **V3와 혼동하지 않는다 — V6는 막지 않는다.** 거부율의 급변이 게이트 사고의
  이른 신호가 되는 것은 **부수 효과**이며, 안전 보증 자체는 V3의 몫이다. 이 가치를 보안 근거로
  세우면 V3의 「기본값이 안전하게」가 관측에 기대게 되는데, 관측은 fail-open이라
  (`prd-event-log` AC5) 방어선이 될 수 없다.
- **현재 상태 (2026-09-21, 같은 날 네 번째 갱신)**: `prd-event-log` **다섯 AC 가 전부 착지했다**
  — `internal/eventlog` 의 레코드(`{시각, 도구, 주체, 대상, 결과, 사유, 게이트}`)를 디스패처가 호출당
  한 줄로 stdout 에 낸다. 주체는 JWT `sub` 또는 API 키 위치이고, 좌표 네 필드 외의 값(인자·응답
  본문·자격증명·Secret 데이터·exec 페이로드)은 레코드에 실릴 자리가 없다. 거부 레코드는 `prd-metrics`
  AC2 의 여덟 사유 중 하나를 싣고, 게이트 대상이면 `request_id`·판정·자동 승인 표기를 필드로 싣는다;
  인증 실패·입력 검증·게이트·통합 미설정 거부가 전부 레코드를 남긴다. stdout 너머 보존(AC5)은 **배포
  구성**이다 — 서버 측 출구는 stdout 한 줄뿐이고, 클러스터의 Grafana Alloy 가 전 파드 stdout 을 Grafana
  Cloud Loki 로 보낸다(선언은 `k8s/deployment.yaml` 파드 템플릿 라벨의 주석; 교체된 파드의 레코드가
  한 셀렉터로 조회됨을 2026-09-21 에 실측). **메트릭 표면**(`prd-metrics` AC1~AC5)도 같은 날 섰다 —
  `internal/metrics` 가 레코드 sink 로 같은 방출 지점에서 네 계열을 파생하고(등록 도구 × 결과 3 ·
  × 사유 8 · 처리 지연 · 게이트 대기 6 판정, 전부 기동 시점 선등록), 별도 리스너(`:9090`)의 `/metrics`
  한 경로로 노출한다. 수집기(Alloy `prometheus.scrape`) 등록은 관측 스택 쪽에 남아 있다.
- **관련 구성**: 도구 표면이 아니라 서버 공통 기반 — `internal/mcp/gate.go`, `internal/auth`,
  `internal/server`

---

## 변경 이력

| 시점 | 변경 내용 |
|------|-----------|
| 2027-01-01 | V5 관련 도구에서 `session_github_credentials_install`·`pocket_aide_chat_presence_get` 제외 — `session_tool_approvals`·`session_tool_approval_decide`·`pocket_aide_chat_diagnostics_get` 과 함께 세션 플랫폼의 매니저 사이드카로 옮겼다(session-platform AC-J10, 소유자 결정). 가치의 내용은 바뀌지 않는다. |
| 2026-11-01 | V5·V2 관련 도구에 `drop_token_issue` 추가, V2 측정 목표에 drop 토큰 수명 추가 — 클러스터 안의 파일 공유 서비스 drop 의 서비스 계정 교환을 도구로 연다. 새 가치 추가 없음 — 앱 기능의 도구화(V5)·단명 자격증명(V2)·기본값 안전(V3, 파일 내용이 도구를 지나지 않음·미설정 거부)의 구현체다. |
| 2026-06-19 | 가치 문서 최초 생성. 소유자 지정(홈랩 운영자), V1~V3 정의. |
| 2026-07-02 | V4(운영 지식의 축적·검색) 추가 — OpenSearch Serverless `kubernetes-docs` 연동 도구 3종의 근거 가치. |
| 2026-10-30 | V4 백엔드 중립화 — opensearch_* 도구가 인증 모드(없음·basic·SigV4)를 설정으로 고른다. OpenSearch 재이전이 설정 변경이 되고, SigV4 모드에 한해 V2 근거로 다시 묶인다. |
| 2026-10-30 | V4 기반 인프라를 OpenSearch Serverless에서 docstore(EFS 파일 기반)로 교체 — 비용 사유. 도구 3종의 표면은 그대로이고, 그 도구들의 접근 AC가 V2(단명 자격증명)에서 V4로 옮겨 갔다(자격증명 자체가 사라짐). 새 가치 추가 없음. |
| 2026-08-12 | V5(클러스터 내부 앱 기능의 도구화) 추가 — session-platform 제어면 연동 도구 3종의 근거 가치. 기존 `dear_baby_reset_user`를 V1에서 V5로 재배치(앱 상태 조작은 클러스터 운영이 아니라는 경계 확정)하고, V1에 경계 문구 추가. |
| 2026-07-04 | V3 인증 서술 확장 — `/mcp`에 정적 API 키 인증(비대화형 자동화용)을 OAuth와 병행 추가(platform PRD AC7·AC8). 새 가치 추가 없음. |
| 2026-09-12 | V1 도구 6종(`namespace_list`·`workload_list`·`workload_logs`·`pod_describe`·`workload_restart`·`workload_scale`)을 `resource_*` 도구군으로 통합·폐기. 가치의 내용은 그대로이고 수단만 좁은 도구 여럿에서 좌표 기반 도구군으로 바뀐다. 부수 효과로 `workload_scale`·`workload_restart`가 열어 두던 무승인 변경 경로가 닫혔다. |
| 2026-09-12 | V3 구체적 근거 2건 추가 — (1) gatekeeper 사전 승인 게이트, (2) Secret 취급. generic resource 도구군이 V1의 표면을 넓히면서 함께 세운 경계다. 새 가치 추가 없음 — 둘 다 "기본값이 안전하게"라는 V3의 구현체이므로 별도 가치로 분리하지 않았다. |
| 2026-09-12 | V3 금지 목록이 비었다 — Secret 쓰기와 `nodes/proxy`(경로 제한 없이)를 열면서 부여하지 않는 쌍이 하나도 남지 않았다. RBAC 는 더 이상 백스톱이 아니며 게이트 판정이 유일한 경계다. 그 대가로 `(verb, resource)` 쌍이 호출의 권능을 한정하지 못하게 됐고(kubelet `/exec` 과 `/healthz` 가 같은 쌍), 한정하는 것은 승인 `context` 의 경로뿐이다. 「읽기 게이트」를 「민감 종류 게이트」로 넓혀 `list` 를 뺀 모든 verb 를 태운다. |
| 2026-09-12 | V1·V3 스트림 서브리소스 4종을 도구로 분리 — `exec`·`attach`·`portforward`·`proxy`는 RBAC 에서 서로 다른 서브리소스이고 따로 부여·회수되므로 도구도 따로 둔다. 넷 다 게이트 대상이며, 프록시는 `GET` 도 게이트를 탄다(쿠버네티스 객체가 아니라 클러스터 내부의 임의 엔드포인트에 도달하므로). **당시 초안의 제외 문구(현행 아님)**: 「`nodes/proxy` 는 열지 않는다」. 같은 날짜의 「V3 금지 목록이 비었다」 행과 현행 `prd-resource-generic` AC15·`prd-approval-gate`는 Node 프록시를 포함한다. 2026-09-15 정정에서 이 잔존 문구를 이력으로 구분했다. |
| 2026-09-12 | V3 게이트 범위 **재확대** — 앞선 이력에서 뺐던 `scale`·`restart`를 다시 게이트 안으로 넣었다. 예외를 두면 무엇이 승인 대상인지 설명할 때 verb 목록이 아니라 사연을 읽어야 하고, 그 사연은 도구가 늘 때마다 다시 쓰인다. 보증이 "되돌리기 어려운 일만"에서 **"승인 없이는 클러스터 상태가 바뀌지 않는다"**로 돌아왔다. 대가로 `AUTO_APPROVE` 유인이 커지며, 이는 `doc-tracker/`의 수용된 위험에 기록한다. |
| 2026-09-12 | V3 게이트 범위 조정 — `scale`·`restart`를 게이트 대상에서 빼고, Secret을 전면 배제에서 **읽기 게이트**로 바꿨다. 둘 다 같은 관찰에서 나왔다: 게이트가 너무 자주 울리면 무인 승인이 켜지고, 도구가 너무 많이 거부하면 `kubectl`로 우회한다 — 어느 쪽이든 기록이 사라진다. V3의 보증 범위가 "모든 변경"에서 "되돌리기 어려운 변경과 자격증명 읽기"로 **좁아졌음을 명시**했다. |
| 2026-09-14 | **V3에서 RBAC 근거를 뺐다** — `prd-platform-auth-safety` AC3(최소권한 권한 경계)과 `prd-resource-generic` AC19(RBAC ≡ 도구 표 ∪ 게이트 선언)를 결번 처리하고 `k8s/rbac.yaml`을 `cluster-admin` 바인딩으로 바꿨다. 09-12 이력이 "RBAC 는 더 이상 백스톱이 아니며 남은 역할은 종류 범위를 좁히는 것"이라고 적었는데, 그 마지막 역할까지 그만둔 것이다. 함께 고친 것: "Secret은 어떤 도구로도 다루지 않는다"는 AC16(읽기·쓰기 모두 게이트)과 이미 어긋나 있어 정정했다. **V3의 보증은 이제 승인 게이트 하나에 전부 걸려 있다** — 특히 `resource_exec` 승인 한 번이 `/var/run/secrets/**`의 SA 토큰을 내주고 그 토큰은 `cluster-admin`이라, 이전 판에서 `rbac.yaml`이 걸던 상한이 없다. |
| 2026-09-15 | **Node 프록시 문서 정합성 정정** (`rct_20260915-0014`) — 09-12 이력에 함께 남아 있던 제외 문구를 현행 계약과 구분했다. [resource-generic AC15](prd-resource-generic.md)와 [승인 게이트](prd-approval-gate.md)의 기존 계약은 Pod·Service·Node, 경로 제한 없음, `GET`을 포함한 모든 호출의 사전 승인, 경로·본문 전문과 고권한 kubelet 경로 표시다. PRD·테스트 계약이나 권한을 새로 바꾸는 결정은 아니다. `resource_proxy` 구현·전용 E2E는 여전히 미완료이며, 근거·비용·후속 경계는 [tracker의 정정 기록](doc-tracker/index.md)에 둔다. |
| 2026-09-21 | **V6을 「감사 가능성」에서 「서버 운영 통계」로 다시 세웠다(같은 날 정정).** 초판은 「게이트가 오작동해도 사후에 알 수 있다」는 **포렌식** 논증 위에 서 있었는데, 소유자 판단은 이 가치가 **통계**라는 것이다 — 운영 건강도와 사용 패턴을 수치로 아는 것. 논증이 바뀌면서 셋이 따라 움직였다: ⑴ V3와의 관계 — 「게이트 뒤의 마지막 방어선」이라는 위치를 **버렸다**. 관측은 fail-open이라 방어선이 될 수 없고, 그렇게 세우면 V3의 보증이 관측에 기대게 된다. 거부율 급변이 사고의 이른 신호가 되는 것은 부수 효과로만 적는다. ⑵ `prd-audit-log`를 `prd-event-log`로 재정의 — 감사 기록이 아니라 **통계의 원천 데이터**다. ⑶ 두 층 구조를 가치 본문에 올렸다(저차원 메트릭 + 고차원 기록) — 이것이 수단 둘을 가르는 기준이 됐다. |
| 2026-09-21 | **V6(서버 행위의 감사 가능성) 추가** — 기존 다섯 가치 어디에도 "서버가 자기 행위를 남긴다"가 없었다. V3(막는다)·V4(사람이 쓰는 문서)·V2(운영자에게 주는 관측 자격증명)와 각각 경계를 그었다. 범위는 **감사 기록 + 메트릭**이고 분산 트레이싱은 뺐다. 보존처는 가치에서 정하지 않고 「stdout 너머」만 걸어 PRD로 넘긴다. **이 가치는 PRD·AC·테스트가 0인 채로 선다** — 가치가 구현·문서보다 앞서는 첫 사례이며, 그 공백은 `doc-tracker/2026-09.md`의 「PRD 없는 가치」에 위험으로 등재했다. **⟨같은 날 위 행으로 정정됨 — 이 행은 정정 이전의 기록이다.⟩** |
| 2026-10-25 | V5 관련 도구에 `pocket_aide_notification_send` 추가 — 클러스터 안의 PocketAide 알림 엔드포인트를 도구로 연다. 새 가치 추가 없음 — 앱 기능의 도구화(V5)와 기본값 안전(V3, 미설정·입력 검증 거부)의 구현체다. |
| 2026-10-16 | V5 관련 도구에 `session_create`·`session_delete` 추가, V3 파괴적 표기 목록에 `session_delete` 추가 — 세션 생명주기(생성·삭제)를 도구 표면으로 연다. 새 가치 추가 없음 — 앱 기능의 도구화(V5)와 기본값 안전(V3)의 구현체다. |
| 2026-09-19 | V2에 commit status 목표와 「토큰째 내주기 vs 도구가 대신 행사」 원칙 추가 — `github_commit_status_create` 신설(`prd-github-commit-status.md`)과 `github_app_installation_token`의 `statuses: write` 배제 — 읽기는 계속 발급(그 PRD AC5)의 근거. 새 가치 추가 없음 — 둘 다 최소권한 자격증명(V2)과 기본값 안전(V3)의 구현체다. |
| 2026-10-15 | V3 근거 (1) 「사람의 사전 승인」의 상대를 gatekeeper 에서 PocketAide(`dlddu/pocket-aide`)로 고쳤다 — 승인 게이트(`prd-approval-gate`)의 백엔드 교체를 따라간 것이고, 가치의 내용(변경 동사는 사람 승인을 거쳐야 클러스터에 닿는다)과 새 가치 수는 바뀌지 않는다. |
| 2026-10-23 | V3 게이트 범위를 클러스터 밖 쓰기 하나로 넓혔다 — `github_commit_status_create` 를 승인 게이트에 넣었다(`prd-github-commit-status` AC7). commit status 는 필수 검사뿐 아니라 reconciler 수동 승인 같은 **사람 판정의 신호**로도 쓰여, 허용 접두사 안에서도 에이전트가 승인 없이 적으면 그 판정을 위조할 수 있다. 보증 문장 「승인 없이는 클러스터 상태가 바뀌지 않는다」는 그대로 두고, 클러스터 밖은 문서가 이름으로 지정한 도구만 게이트를 탄다. 새 가치 추가 없음. |
| 2026-10-24 | 2026-10-23 의 V3 게이트 범위 확장을 되돌렸다 — `github_commit_status_create` 를 승인 게이트에서 다시 뺐다(`prd-github-commit-status` AC7·`prd-approval-gate` 「클러스터 밖 쓰기 게이트」 절 철회, 소유자 결정). 위조 방지는 다시 허용 접두사(`prd-github-commit-status` AC4)가 맡는다. 보증 문장 「승인 없이는 클러스터 상태가 바뀌지 않는다」는 그대로다. 새 가치 추가 없음. |
| 2026-11-16 | V5 관련 도구에 `pocket_aide_chat_presence_get` 추가 — PocketAide 의 채팅 화면 접속 상태 조회를 도구로 연다(`prd-pocket-aide-chat-presence`). 새 가치 추가 없음 — 앱 기능의 도구화(V5)와 기본값 안전(V3, 읽기 전용·인자 없음·미설정 거부)의 구현체다. 이 도구가 닫는 공백은 **알림 수단의 선택**이다: `pocket_aide_notification_send` 는 사용자를 찾아가고 채팅 답은 보고 있을 때만 즉시 읽히는데, 둘 중 무엇을 쓸지 가를 사실이 지금까지 없어 에이전트가 둘 다 하거나(보고 있는 사람의 폰을 괜히 울린다) 아무것도 하지 않았다. 접속 상태는 PocketAide 가 정의·보관하고(pocket-aide PRD-1 AC8) 이 서버는 캐시 없이 조회만 한다 — 45초 창의 값을 캐시하면 「이미 떠난 사람이 아직 있다」고 답해 도구의 존재 이유를 깨뜨린다. |
| 2026-11-12 | V2 commit status 쓰기의 주체를 이 서버에서 PocketAide 로 옮겼다 — `github_commit_status_create`(서버가 바로 기록)를 `github_commit_status_request`(PocketAide 에 요청만 남기고 바로 반환, 사람이 앱에서 승인하면 PocketAide 의 GitHub App 이 기록)로 바꿨다(`prd-github-commit-status`). `review/manual-approval` 같은 status 는 사람의 판정 그 자체라 무인 기록은 판정 위조이고, 동기 승인 게이트는 MCP 커넥터 30초 제한에 걸려 10-24 에 되돌렸다 — 비동기 요청이 둘을 함께 푼다. V3 게이트 범위는 바뀌지 않는다(이 도구는 기다리지 않는다). |
