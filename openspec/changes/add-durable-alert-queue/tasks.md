## 1. 설정과 SQLite 의존성

- [ ] 1.1 `modernc.org/sqlite`의 검증된 버전을 직접 의존성으로 추가하고 `CGO_ENABLED=0 go build`가 유지되는지 확인한다
- [ ] 1.2 `internal/config`에 필수 `DATABASE_PATH`와 기본값이 있는 `ALERT_RETENTION`, `DELIVERY_RETRY_MAX_ATTEMPTS`, `DELIVERY_RETRY_INITIAL_BACKOFF`, `DELIVERY_RETRY_MAX_BACKOFF` 로딩을 추가한다
- [ ] 1.3 duration·양의 정수·백오프 상하한 관계의 fail-fast 검증과 누락/기본값/오류 케이스 config 단위 테스트를 추가한다
- [ ] 1.4 기동 설정 로그에 DB 경로·보존·durable retry 설정을 추가하되 시크릿·알림 내용이 출력되지 않는 테스트를 보강한다

## 2. SQLite 저장소와 스키마

- [ ] 2.1 `internal/store` 패키지와 알림 레코드·상태·LLM 결과·전송 결과 타입, 애플리케이션이 사용할 좁은 저장소 인터페이스를 정의한다
- [ ] 2.2 부모 디렉터리 `0700`·DB 파일 `0600` 생성, `MaxOpenConns(1)`, WAL/FULL/foreign_keys/busy_timeout PRAGMA를 적용하는 DB open/close 경로를 구현한다
- [ ] 2.3 `PRAGMA user_version` 기반 원자적 초기 마이그레이션과 `alerts` 테이블의 고유 키·CHECK 제약·due 조회 인덱스를 구현한다
- [ ] 2.4 지원되지 않는 최신 스키마, 읽기 전용 경로, 손상 DB/무결성 검사 실패에 대한 fail-fast 테스트를 추가한다
- [ ] 2.5 `(source_channel, source_ts)` `INSERT OR IGNORE` enqueue와 새 레코드/중복 여부 반환을 구현하고 재시작 후 중복 삽입 방지 테스트를 추가한다
- [ ] 2.6 가장 오래된 due `pending`/`ready` 레코드의 원자적 claim과 허용된 상태 전이 API를 구현한다
- [ ] 2.7 LLM 성공·폴백 결과 저장, skip 완료, Slack 성공 완료, redacted 실패 저장의 왕복 및 잘못된 상태 전이 테스트를 추가한다
- [ ] 2.8 기동 시 `summarizing`→`pending`, `delivering`→`ready` 복구와 종료 상태 비재처리 테스트를 추가한다
- [ ] 2.9 `ALERT_RETENTION`을 지난 종료 상태만 배치 삭제하고 비종료 상태는 보존하는 cleanup 구현과 시간 주입 기반 테스트를 추가한다

## 3. 모니터 영속화와 ACK 경계

- [ ] 3.1 `internal/monitor`가 처리 대상 이벤트를 추출한 뒤 저장소 `Enqueue`를 호출하도록 의존성을 주입하고 인메모리 dedup을 제거한다
- [ ] 3.2 새 저장 또는 DB 중복 확인 후에만 ACK하고, 처리 대상이 아닌 이벤트는 저장 없이 ACK하도록 이벤트 처리 순서를 변경한다
- [ ] 3.3 영속 저장 실패 시 미ACK 상태로 오류를 `Monitor.Run`까지 전달하여 Socket Mode 실행이 종료되도록 오류 전파 경로를 구현한다
- [ ] 3.4 새 알림/중복/필터 제외/DB 실패/ACK 실패/종료 경합의 순서와 동작을 페이크 저장소·Socket Mode 테스트로 고정한다

## 4. 전송 오류 분류와 Durable retry

- [ ] 4.1 `internal/deliver`가 Slack 게시 성공 시 대상 timestamp를 반환하고 최종 오류를 `transient`/`message-permanent`/`operator-action`으로 식별 가능한 타입으로 감싸도록 API를 정리한다
- [ ] 4.2 기존 429 `Retry-After`·지수 백오프 최대 3회 동작을 유지하면서 메시지 오류와 운영자 조치 오류를 정확히 분류하는 회귀 테스트를 보강한다
- [ ] 4.3 durable 시도 횟수에 따른 지수 백오프 계산과 최대 백오프 상한을 별도 순수 함수로 구현하고 경계값 테스트를 추가한다
- [ ] 4.4 transient delivery cycle 실패를 `ready`와 `next_attempt_at`으로 재예약하고, message-permanent 또는 최대 durable 시도 초과를 `failed`로 완료하는 워커 경로를 구현한다
- [ ] 4.5 operator-action 오류는 레코드를 오류가 기록된 `ready`로 되돌리고 프로세스 실행을 실패시켜 설정 수정 후 재기동으로 복구하는 경로를 구현한다
- [ ] 4.6 durable retry 대기 레코드가 뒤의 due 알림을 막지 않고, 저장된 `ready` 결과는 LLM을 재호출하지 않는 테스트를 추가한다

## 5. DB 기반 워커와 프로세스 수명주기

- [ ] 5.1 `cmd/status-brief`에서 설정 로드 직후 DB를 열고 마이그레이션·무결성 검사·복구를 완료한 다음 Slack 인증과 Socket Mode 연결을 시작하도록 wiring을 변경한다
- [ ] 5.2 DB를 source of truth로 사용하고 인메모리 채널은 non-blocking wake 신호로만 쓰는 단일 워커의 due 조회·poll 주기를 구현한다
- [ ] 5.3 `pending`은 요약 후 결과 저장 또는 skip 완료로, `ready`는 저장된 결과 전송 후 delivered/retry/failed로 처리하는 상태별 worker 함수를 분리한다
- [ ] 5.4 패닉과 context timeout이 레코드를 복구 가능한 상태로 되돌리거나 redacted 오류와 함께 실패 처리되도록 기존 `processAlert` 복구 경로를 DB 상태 머신에 맞게 변경한다
- [ ] 5.5 종료 시 수신을 먼저 중단하고 bounded in-flight 완료만 기다리며, 남은 DB 작업은 다음 기동에서 복구하도록 시그널·shutdown 로직을 갱신한다
- [ ] 5.6 기동 시 한 번, 이후 매시간 종료 상태 cleanup을 수행하고 삭제 건수만 로그로 남기는 수명주기 작업을 추가한다
- [ ] 5.7 요약 중·결과 저장 후·전송 중·전송 성공 직후 종료를 모사해 재기동 상태와 허용된 중복 창을 검증하는 통합 테스트를 추가한다

## 6. 컨테이너와 운영 문서

- [ ] 6.1 Docker 이미지에 nonroot가 쓸 수 있는 `/data` 디렉터리를 만들고 정적 distroless 빌드가 유지되는지 확인한다
- [ ] 6.2 `.env.example`에 `DATABASE_PATH`와 retention/durable retry 설정·기본값·로컬 개발 예시를 추가한다
- [ ] 6.3 README의 실행·Docker 예시를 명시적 host/named volume과 `DATABASE_PATH=/data/status-brief.db` 조합으로 갱신한다
- [ ] 6.4 README에 단일 인스턴스·로컬 디스크 전제, 네트워크 파일시스템 비지원, at-least-once 중복 창, DB 백업·보존·롤백 절차를 문서화한다
- [ ] 6.5 DB 상태·복구·retry·cleanup 운영 로그 이름과 PoC 확인 체크리스트를 README에 정리한다

## 7. 전체 검증

- [ ] 7.1 `gofmt`, `go vet ./...`, `go build ./...`, `CGO_ENABLED=0 go build ./...`를 통과시킨다
- [ ] 7.2 `go test -race -count=10 ./...`를 통과시키고 store·monitor·worker의 핵심 크래시/복구 경로 커버리지를 확인한다
- [ ] 7.3 컨테이너를 영구 볼륨으로 실행해 정상 전달 후 재시작, pending 복구, ready 복구, retention 정리 smoke test를 수행한다
- [ ] 7.4 `govulncheck ./...` 또는 승인된 사내 Go/이미지 취약점 스캐너를 실행하고 새 SQLite 의존성 결과를 확인한다
- [ ] 7.5 `openspec validate --changes --strict`와 `openspec validate --specs --strict`를 통과시키고 proposal/design/spec/tasks의 설정명·기본값을 교차 확인한다
