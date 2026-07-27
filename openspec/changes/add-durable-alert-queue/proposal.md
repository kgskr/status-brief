## Why

현재 봇은 Slack 이벤트를 메모리 큐에만 보관하고, 게시 실패가 최종 재시도 한도를 넘으면 로그만 남긴다. 프로세스 재시작·비정상 종료·일시적인 Slack 장애가 발생해도 수신한 알림을 복구하고 다시 전달할 수 있도록, 단일 인스턴스 구조에 맞는 SQLite 기반 영속 처리 큐가 필요하다.

## What Changes

- 수신한 Slack 알림을 SQLite에 먼저 기록한 뒤 이벤트를 ACK하고, 저장된 레코드를 워커가 순차 처리한다.
- `(source_channel, source_ts)` 고유 키로 중복 수신을 재시작 이후에도 차단한다.
- 알림 상태를 `pending` → `summarizing` → `ready` → `delivering` → `delivered`/`skipped`/`failed`로 영속화하고, 기동 시 중단된 비종료 상태를 복구한다.
- LLM 결과를 전송 전에 저장하여 재시작 시 불필요한 LLM 재호출을 피하고 동일한 결과로 전달을 재개한다.
- Slack 일시 오류의 즉시 재시도가 소진되면 다음 시각과 시도 횟수를 저장한 durable retry로 넘긴다. 메시지 자체의 결정적 오류 또는 durable retry 한도 초과는 `failed`로 보존하고, 인증·권한·채널 설정처럼 운영자가 고칠 수 있는 오류는 레코드를 `ready`로 보존한 채 프로세스를 실패시켜 수정 후 재기동으로 복구한다.
- 종료 상태 레코드는 설정된 보존 기간 후 정리하여 알림 원문과 LLM 결과가 무기한 남지 않게 한다.
- SQLite 파일 경로·보존 기간·durable retry 정책을 환경변수로 설정하고, DB 초기화·마이그레이션·쓰기 가능 여부를 기동 시 검증한다.
- 컨테이너 배포가 SQLite 파일을 영구 볼륨에 저장하도록 Dockerfile과 운영 문서를 갱신한다.
- **BREAKING**: durable queue가 필수 런타임 구성요소가 되며, 컨테이너 배포는 쓰기 가능한 DB 경로와 영구 볼륨을 제공해야 한다.

## Capabilities

### New Capabilities

- `durable-alert-queue`: SQLite 스키마, 알림 상태 전이, 재시작 복구, durable retry, 종료 상태 보존·정리의 계약을 정의한다.

### Modified Capabilities

- `channel-monitoring`: 메시지를 영속 큐에 성공적으로 기록한 뒤 ACK하고, 영속 고유 키로 재시작 이후의 중복 수신도 차단하도록 변경한다.
- `alert-delivery`: 즉시 Slack 재시도 소진 후 알림을 버리지 않고 durable retry 또는 `failed` 상태로 기록하도록 변경한다.
- `bot-configuration`: SQLite 경로, 종료 상태 보존 기간, durable retry 한도·백오프 설정과 fail-fast 검증을 추가한다.

## Impact

- **코드**: `internal/store` 또는 동등한 영속 계층 신설, `internal/monitor`의 ACK/입력 경로 변경, `cmd/status-brief` 워커를 DB 기반 상태 머신으로 변경, `internal/deliver` 오류 분류 결과 노출.
- **의존성**: 현재 `CGO_ENABLED=0` 빌드를 유지할 수 있는 CGo-free SQLite 드라이버를 새 직접 의존성으로 추가한다.
- **데이터**: 알림 원문·링크·LLM 결과·오류가 로컬 DB에 저장되므로 파일 권한, 영구 볼륨, 보존·삭제 정책이 운영 범위에 포함된다.
- **배포**: 단일 프로세스·단일 호스트 전제는 유지한다. 다중 인스턴스, 네트워크 파일시스템 공유, exactly-once Slack 게시, 운영자용 재처리 UI/CLI는 이번 변경 범위에 포함하지 않는다.
