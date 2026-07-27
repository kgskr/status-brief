## Context

현재 파이프라인은 Socket Mode 이벤트를 즉시 ACK한 뒤 인메모리 채널에 넣고, 단일 워커가 LLM 요약과 Slack 게시를 순차 수행한다. `(channel, ts)` dedup도 메모리에만 있고 Slack 게시가 즉시 재시도 한도를 넘으면 로그 외에는 남는 상태가 없다. 따라서 ACK 이후 프로세스가 종료되거나 Slack 장애가 길어지면 알림을 다시 처리할 근거가 사라진다.

기존 설계의 단일 프로세스·저빈도 알림·순차 처리 전제는 유지한다. 공개 서버나 별도 DB 서버를 추가하지 않고, 현재 `CGO_ENABLED=0` 정적 빌드와 distroless/nonroot 런타임을 유지해야 한다. DB에는 사내 알림 원문과 LLM 결과가 저장되므로 최소 권한 파일 접근과 유한한 보존 기간도 함께 설계한다.

## Goals / Non-Goals

**Goals:**

- 처리 대상 Slack 이벤트를 ACK 전에 로컬 디스크에 영속화하여 재시작 후 복구한다.
- 수신, 요약, 전송의 진행 상태와 결과를 저장하고 네트워크 호출 중에는 DB 트랜잭션을 잡지 않는다.
- 재시작 이후에도 중복 이벤트를 차단하고, 즉시 전송 재시도가 소진된 일시 오류를 durable retry로 이어간다.
- 단일 워커의 단순성과 알림 순서의 예측 가능성을 최대한 유지한다.
- 완료·스킵·실패 레코드의 보존 기간을 제한하고 컨테이너 영구 볼륨 배포 경로를 문서화한다.

**Non-Goals:**

- 여러 호스트/인스턴스가 하나의 DB를 공유하는 고가용성 구성
- Slack 게시의 exactly-once 보장
- PostgreSQL, Redis, 메시지 브로커 또는 네트워크 파일시스템 지원
- 실패 레코드 조회·재처리를 위한 웹 UI, Slack 명령 또는 관리 CLI
- 과거 로그나 Slack 이력을 새 DB로 역수집하는 마이그레이션

## Decisions

### D1. 필수 SQLite 저장소와 CGo-free 드라이버

`internal/store`에 `database/sql` 기반 SQLite 저장소를 두고, `CGO_ENABLED=0` 빌드를 유지할 수 있는 `modernc.org/sqlite`의 검증된 버전을 직접 의존성으로 고정한다. 저장소는 애플리케이션 코드에 좁은 인터페이스(`Enqueue`, `ClaimNext`, 상태 완료/재예약/실패, `Recover`, `Cleanup`)만 노출하여 단위 테스트에서 임시 DB나 페이크로 대체할 수 있게 한다.

`DATABASE_PATH`는 필수 환경변수로 둔다. 기본 경로를 두면 컨테이너의 임시 writable layer를 영구 저장소로 오인할 수 있으므로, 운영자가 로컬 파일 또는 영구 볼륨 경로를 명시하도록 fail-fast한다. 부모 디렉터리는 없으면 `0700`으로 생성하고 DB 파일은 `0600`으로 제한한다. DB 파일은 로컬 디스크에 두며 네트워크 파일시스템 공유는 지원하지 않는다.

대안:
- `mattn/go-sqlite3`: 성숙하지만 CGo가 필요해 현재 빌드·런타임 전략과 충돌하므로 제외한다.
- PostgreSQL/외부 큐: 다중 인스턴스에는 적합하지만 현재 단일 봇 PoC에 서버 운영 비용이 과하다.
- 선택적 SQLite: 두 파이프라인을 계속 유지해야 하고 실수로 비영속 모드가 운영될 수 있어 제외한다.

### D2. 처리 대상 이벤트는 영속화 성공 후 ACK

Events API 이벤트를 받은 모니터는 먼저 파싱·필터·본문 추출을 수행한다. 처리하지 않을 이벤트는 판단 후 즉시 ACK한다. 처리 대상은 `(source_channel, source_ts)` 고유 키로 `pending` 레코드를 짧은 트랜잭션에서 `INSERT OR IGNORE`한 뒤 ACK한다.

- 새 레코드 저장 성공: ACK 후 워커를 깨운다.
- 이미 존재하는 고유 키: 중복으로 간주하고 ACK한다.
- DB 쓰기 실패: ACK하지 않고 오류를 상위로 반환하여 Socket Mode 실행을 실패시킨다. Slack 재전달과 프로세스 감독이 복구 기회를 제공한다.
- DB 저장 후 ACK 자체가 실패: 재전달된 이벤트는 고유 키에 의해 중복 처리되지 않는다.

로컬 SQLite 쓰기는 Slack ACK 경로 안에서 끝나도록 짧게 유지한다. LLM/Slack 네트워크 호출이나 로그 포맷팅은 이 트랜잭션 안에서 수행하지 않는다.

대안인 “현재처럼 먼저 ACK하고 나중에 저장”은 ACK와 저장 사이의 크래시 윈도우를 그대로 남기므로 제외한다.

### D3. 명시적인 상태 머신과 네트워크 호출 전후 커밋

`alerts` 테이블은 다음 상태를 가진다.

```text
pending ──claim──▶ summarizing ──result saved──▶ ready
   ▲                   │                         │
   │ startup recovery  └── crash ───────────────┘
   │                                             ▼
   └────────────────────────────────────── delivering
                                                   │
                         ┌─────────────┬────────────┴───────────┐
                         ▼             ▼                        ▼
                     delivered       skipped                  failed
```

실제 전이는 다음과 같이 적용한다.

- `pending` → `summarizing`: 가장 오래된 due 레코드를 원자적으로 claim한다.
- 요약 성공 또는 원문 폴백: 결과(`summary`, `severity`, `fallback`, 멘션 그룹·사유)를 저장하면서 `ready`로 전이한다.
- `skip=true`: `skip_reason`과 함께 바로 `skipped`로 완료한다.
- `ready` → `delivering`: 저장된 결과를 원본 링크 정보와 함께 원자적으로 claim한다.
- Slack 성공: 반환된 대상 메시지 timestamp를 저장하고 `delivered`로 완료한다.
- 메시지 자체의 영구 실패 또는 durable retry 한도 초과: 오류 분류와 마지막 오류를 저장하고 `failed`로 완료한다.
- 인증·권한·채널 설정 오류: 오류를 저장하고 `ready`로 되돌린 뒤 프로세스를 실패시켜 운영자 수정 후 재기동 시 다시 전달한다.

DB 트랜잭션은 claim과 결과 커밋에만 사용하고 LLM/Slack 호출 전에는 반드시 커밋한다. 따라서 느린 외부 API가 수신 INSERT나 정리 작업을 막지 않는다.

`alerts`의 핵심 컬럼은 고유 소스 키, 원문·링크 JSON, 상태, 구조화 LLM 결과, skip/fallback 정보, durable delivery 시도 횟수·다음 시도 시각·마지막 오류, 소스/대상 Slack timestamp, 생성·갱신·완료 시각이다. 상태·severity에는 CHECK 제약을 두고 링크/그룹 JSON은 읽을 때 다시 검증한다.

### D4. 시작 시 비종료 상태 복구

DB를 열고 스키마 마이그레이션을 마친 뒤 Socket Mode에 연결하기 전에 복구 트랜잭션을 실행한다.

- `summarizing`은 `pending`으로 되돌린다. LLM 호출이 끝났는지 알 수 없으므로 다시 요약할 수 있다.
- `delivering`은 `ready`로 되돌린다. Slack 게시 성공 직후 DB 커밋 전에 죽었다면 중복 게시될 수 있다.
- 이미 결과가 저장된 `ready`는 LLM을 다시 호출하지 않고 그대로 전송한다.
- `pending`과 durable retry 대기 중인 `ready`는 `next_attempt_at` 순서로 계속 처리한다.
- 종료 상태는 재처리하지 않는다.

Slack `chat.postMessage`에 이 프로젝트가 사용할 수 있는 강한 idempotency key가 없으므로, “게시 성공 후 DB 완료 전 크래시”의 아주 작은 중복 창은 수용한다. 목표 전달 의미는 exactly-once가 아니라 **유실을 줄인 at-least-once**다.

### D5. 즉시 재시도와 durable retry의 2단계 정책

`internal/deliver`의 기존 최대 3회 즉시 재시도는 한 번의 delivery cycle로 유지한다. `Send`는 최종 오류를 다음 세 범주로 호출자에게 돌려준다.

- `message-permanent`: `msg_too_long`, 잘못된 blocks/arguments처럼 알림 payload 자체를 바꾸지 않으면 성공할 수 없는 오류. durable retry 없이 `failed`.
- `operator-action`: `invalid_auth`, `token_revoked`, `account_inactive`, `channel_not_found`, `not_in_channel`, `is_archived`, `restricted_action`처럼 토큰·설정·채널 상태를 운영자가 고쳐야 하는 오류. 레코드를 오류가 기록된 `ready`로 되돌리고 프로세스를 0이 아닌 코드로 종료한다. 수정 후 같은 DB로 재기동하면 해당 알림부터 다시 시도한다.
- `transient`: rate limit, 네트워크 오류, Slack 5xx/내부 오류. cycle 실패 후 `ready`로 되돌리고 `next_attempt_at`을 저장한다.

durable retry는 `DELIVERY_RETRY_INITIAL_BACKOFF`(기본 `1m`)에서 시작해 지수 증가하고 `DELIVERY_RETRY_MAX_BACKOFF`(기본 `1h`)로 제한한다. `DELIVERY_RETRY_MAX_ATTEMPTS`(기본 `10`)에 도달하면 `failed`로 완료한다. durable retry 대기 중인 오래된 알림은 뒤의 due 알림 처리를 막지 않는다. 따라서 평상시 순서는 유지되지만 장애 재시도 중에는 후속 알림이 먼저 게시될 수 있다.

오류 분류 목록과 wrapping은 deliver 패키지가 책임지고, store는 분류 결과와 문자열화한 redacted 오류만 저장한다. 시크릿이나 전체 HTTP 응답 본문은 `last_error`에 넣지 않으며 길이도 제한한다. 운영자 조치 오류에서 프로세스를 실패시키는 이유는 동일한 잘못된 설정으로 backlog 전체를 `failed` 처리하는 것을 막고, 프로세스 감독 경보를 통해 문제를 눈에 띄게 하기 위해서다.

### D6. 단일 연결·WAL·마이그레이션

SQLite 연결은 `MaxOpenConns(1)`로 제한하고 `journal_mode=WAL`, `synchronous=FULL`, `foreign_keys=ON`, 유한한 `busy_timeout`을 적용한다. 단일 연결은 PRAGMA 적용 범위를 명확하게 하고 이 프로젝트의 낮은 쓰기량에 충분하다. 모든 트랜잭션을 짧게 유지하므로 한 연결이어도 외부 API 대기와 경합하지 않는다.

스키마 버전은 `PRAGMA user_version`으로 관리한다. 마이그레이션은 한 트랜잭션에서 순서대로 수행하며, 실행 바이너리보다 새로운 스키마 버전을 만나거나 integrity check가 실패하면 Socket Mode 연결 전에 기동 실패한다.

### D7. 워커 깨우기와 종료

DB가 작업의 source of truth다. 인메모리 채널은 새 INSERT나 상태 변경 후 워커를 즉시 깨우는 용도로만 사용하며, 신호를 잃어도 주기적 due 조회가 처리 작업을 발견한다. 워커는 한 번에 하나의 레코드만 처리한다.

종료 시 Socket Mode 수신을 먼저 멈추고 진행 중 네트워크 호출의 bounded graceful completion을 기다린다. 제한 시간에 종료되어도 시작 시 복구 규칙이 상태를 되돌리므로, 현재처럼 전체 메모리 큐를 반드시 드레인할 필요는 없다. 두 번째 시그널은 즉시 종료하되 상태는 다음 시작에서 복구된다.

### D8. 종료 상태 보존과 데이터 최소화

`ALERT_RETENTION`은 양의 Go duration이며 기본 `168h`(7일)다. `delivered`, `skipped`, `failed` 레코드는 `completed_at`이 보존 기간을 넘으면 배치 삭제한다. 정리는 기동 시 한 번, 이후 매시간 수행하며 비종료 상태는 삭제하지 않는다. 삭제 건수와 가장 오래된 남은 레코드 시각만 로그로 남기고 원문은 로그에 추가하지 않는다.

보존 기간은 운영자가 감사 필요와 사내 데이터 최소화 정책 사이에서 조정한다. SQLite 파일 자체의 백업을 만들 경우 동일한 보존·접근 통제를 적용해야 한다.

### D9. 컨테이너와 운영 경로

Docker 이미지는 nonroot 사용자가 쓸 수 있는 `/data` 디렉터리를 포함하되, 영속성은 런타임 volume mount가 제공한다. 예시는 `DATABASE_PATH=/data/status-brief.db`와 명시적인 host/named volume을 함께 사용한다. 볼륨 없이 기동하는 것은 기술적으로 가능하더라도 컨테이너 교체 시 DB가 사라진다는 경고를 문서와 기동 로그에 명시한다.

기동 로그에는 DB 경로, 스키마 버전, 복구 건수, due/failed 개수와 retry/retention 설정을 남긴다. 알림 원문·요약은 정상 상태 전이 로그에 포함하지 않는다.

## Risks / Trade-offs

- [Slack 게시 성공 후 `delivered` 커밋 전 크래시로 중복 게시] → at-least-once 의미를 명시하고 소스 timestamp/permalink를 로그·레코드에 남겨 추적한다. exactly-once는 별도 변화로 다룬다.
- [DB 잠금·디스크 부족 때문에 ACK가 늦거나 실패] → 짧은 단일 연결 트랜잭션, busy timeout, 쓰기 실패 시 미ACK+프로세스 실패로 재전달과 감독 복구를 유도한다.
- [SQLite 파일 손상] → 기동 시 스키마/무결성 검사, 원자적 마이그레이션, 영구 볼륨 백업 운영 지침을 둔다.
- [원문·LLM 결과가 디스크에 저장되어 데이터 노출면 증가] → 디렉터리·파일 권한 제한, 7일 기본 보존, 종료 상태 자동 정리, 백업에도 동일 정책 적용.
- [durable retry 때문에 이전 알림보다 후속 알림이 먼저 게시] → 실패 알림 하나가 전체 파이프라인을 막는 것보다 가용성을 우선하며 상태·시도 횟수를 로그로 남긴다.
- [인증·채널 설정 오류가 프로세스를 반복 종료] → 해당 레코드를 `ready`로 보존하고 오류 코드·대상을 명확히 로그하여 운영자가 설정을 고친 뒤 재기동하도록 한다. backlog를 소모하며 `failed`로 만드는 것보다 복구 가능성을 우선한다.
- [네트워크 파일시스템 또는 여러 인스턴스 오사용] → 로컬 영구 볼륨·단일 인스턴스만 지원한다고 설정/README/배포 예시에 명시한다.
- [CGo-free SQLite 드라이버가 바이너리 크기와 빌드 시간을 늘림] → 현 정적 배포 단순성을 우선하고 이미지 크기·빌드 시간을 구현 검증에 포함한다.

## Migration Plan

1. SQLite 저장소와 마이그레이션을 임시 DB 테스트로 먼저 구현하고 기존 monitor/summarizer/deliver 단위 테스트를 유지한다.
2. DB 기반 워커를 연결한 뒤 크래시 지점별 재시작 테스트와 실제 Docker volume 테스트를 수행한다.
3. PoC 환경에서 기존 프로세스를 중지하고 빈 SQLite DB와 영구 볼륨으로 새 버전을 단일 인스턴스로 기동한다. 과거 메모리 상태는 마이그레이션하지 않는다.
4. 정상 수신, LLM 결과 저장, Slack 전달, 재시작 복구, 일시 오류 durable retry, retention 정리를 합성 알림으로 검증한다.
5. 롤백 시 새 프로세스를 중지하고 비종료 레코드가 없는지 확인한 뒤 기존 바이너리로 되돌린다. 비종료 레코드가 있으면 먼저 새 버전으로 전달을 완료하거나 운영자가 원문을 수동 전달한다. DB 파일은 조사 가능하도록 보존하되 애플리케이션에서 사용하지 않는다.

## Open Questions

- 운영자가 `failed` 레코드를 조회·재큐잉하는 최소 CLI가 PoC 이후 필요한가?
- Slack 메시지 metadata를 활용해 게시 성공 후 커밋 전 크래시의 중복 창을 더 줄일 수 있는가?
