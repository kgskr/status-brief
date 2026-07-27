## ADDED Requirements

### Requirement: SQLite 영속 알림 레코드
봇은 처리 대상 알림을 SQLite에 영속 레코드로 저장하여야 한다(SHALL). 각 레코드는 소스 채널 ID와 소스 메시지 timestamp의 조합을 고유 키로 가지며, 원문 본문·링크·처리 상태·LLM 결과·전송 재시도 정보·생성/갱신/완료 시각을 보존하여야 한다(SHALL). 지원되지 않는 최신 스키마 버전이나 무결성 오류를 발견하면 Slack 연결 전에 기동 실패하여야 한다(SHALL).

#### Scenario: 새 알림 저장
- **WHEN** 처리 대상으로 선별된 새 Slack 메시지를 수신하면
- **THEN** 봇은 `(source_channel, source_ts)` 고유 키의 `pending` 레코드에 원문과 링크를 저장한다

#### Scenario: 지원되지 않는 DB 스키마
- **WHEN** `DATABASE_PATH`의 DB가 현재 바이너리보다 새로운 스키마 버전을 사용하면
- **THEN** 봇은 DB를 변경하거나 Slack에 연결하지 않고 명확한 오류로 기동 실패한다

### Requirement: 영속 상태 머신
봇은 알림 상태를 `pending`, `summarizing`, `ready`, `delivering`, `delivered`, `skipped`, `failed` 중 하나로 영속화하고 허용된 전이만 수행하여야 한다(SHALL). LLM 및 Slack 네트워크 호출 중에는 SQLite 쓰기 트랜잭션을 열린 상태로 유지하지 않아야 한다(SHALL NOT). LLM 성공 또는 원문 폴백 결과는 Slack 전송 전에 `ready` 레코드로 저장하여야 한다(SHALL).

#### Scenario: 요약 결과를 전송 전에 저장
- **WHEN** `pending` 알림의 LLM 요약 또는 원문 폴백 결과가 생성되면
- **THEN** 봇은 summary, severity, fallback, 멘션 그룹·사유를 저장하고 상태를 `ready`로 변경한 뒤 Slack 전송을 시작한다

#### Scenario: 운영자 지침으로 알림 무시
- **WHEN** LLM 결과가 `skip=true`이면
- **THEN** 봇은 `skip_reason`과 완료 시각을 저장하고 상태를 `skipped`로 변경하며 Slack 전송을 수행하지 않는다

#### Scenario: 전송 성공
- **WHEN** `delivering` 알림이 Slack에 성공적으로 게시되면
- **THEN** 봇은 대상 메시지 timestamp와 완료 시각을 저장하고 상태를 `delivered`로 변경한다

### Requirement: 재시작 복구
봇은 SQLite 초기화 후 Slack에 연결하기 전에 비종료 상태를 복구하여야 한다(SHALL). `summarizing`은 `pending`으로, `delivering`은 `ready`로 되돌리고, 기존 `pending`·`ready` 레코드와 함께 다시 처리하여야 한다(SHALL). 저장된 LLM 결과가 있는 `ready` 레코드는 LLM을 다시 호출하지 않아야 한다(SHALL NOT). 종료 상태(`delivered`, `skipped`, `failed`)는 자동 재처리하지 않아야 한다(SHALL NOT).

#### Scenario: 요약 중 프로세스 종료
- **WHEN** 프로세스가 `summarizing` 상태에서 종료된 뒤 같은 DB로 재기동하면
- **THEN** 봇은 해당 레코드를 `pending`으로 복구하고 요약을 다시 수행한다

#### Scenario: 전송 중 프로세스 종료
- **WHEN** 프로세스가 `delivering` 상태에서 종료된 뒤 같은 DB로 재기동하면
- **THEN** 봇은 해당 레코드를 `ready`로 복구하고 저장된 결과로 Slack 전송을 다시 시도한다

#### Scenario: 전송 준비 상태에서 재기동
- **WHEN** LLM 결과가 저장된 `ready` 레코드가 있는 상태로 봇을 기동하면
- **THEN** 봇은 LLM을 다시 호출하지 않고 저장된 결과를 전송한다

### Requirement: Durable delivery retry 예약
Slack 전송의 즉시 재시도가 일시적 오류로 모두 실패하면, 봇은 알림을 `ready`로 되돌리고 durable 시도 횟수와 지수 백오프로 계산한 `next_attempt_at`을 저장하여야 한다(SHALL). due 시각이 된 레코드는 다시 `delivering`으로 claim하여야 한다(SHALL). 재시도 대기 중인 레코드는 다른 due 알림의 처리를 막지 않아야 한다(SHALL NOT).

#### Scenario: 일시적 오류를 durable retry로 예약
- **WHEN** Slack 네트워크 오류로 한 delivery cycle의 즉시 재시도가 모두 실패하고 durable retry 한도가 남아 있으면
- **THEN** 봇은 durable 시도 횟수와 다음 시도 시각을 저장한 `ready` 상태로 되돌리고 다음 due 알림을 처리한다

#### Scenario: 예약 시각 도달
- **WHEN** durable retry의 `next_attempt_at`이 현재 시각 이하가 되면
- **THEN** 봇은 해당 레코드를 다시 `delivering`으로 claim하여 Slack 게시를 시도한다

### Requirement: 종료 상태 보존과 정리
봇은 `delivered`, `skipped`, `failed` 레코드를 `ALERT_RETENTION` 동안 보존하고, 완료 시각이 보존 기간을 지난 레코드를 주기적으로 삭제하여야 한다(SHALL). `pending`, `summarizing`, `ready`, `delivering` 상태는 보존 기간 정리 대상으로 삼지 않아야 한다(SHALL NOT). 정리 로그에는 삭제 건수 등 메타데이터만 포함하고 삭제된 알림 원문을 포함하지 않아야 한다(SHALL NOT).

#### Scenario: 완료 레코드 보존 기간 만료
- **WHEN** `delivered` 레코드의 완료 시각이 `ALERT_RETENTION`보다 오래되면
- **THEN** 다음 정리 작업에서 해당 레코드와 저장된 원문·LLM 결과를 삭제한다

#### Scenario: 오래된 미처리 레코드
- **WHEN** `pending` 레코드의 생성 시각이 `ALERT_RETENTION`보다 오래되면
- **THEN** 봇은 해당 레코드를 자동 삭제하지 않고 처리 대상으로 유지한다

### Requirement: 영속 큐 기반 종료
봇은 종료 시 신규 Slack 수신을 먼저 중지하고 진행 중 작업의 bounded graceful completion을 기다려야 한다(SHALL). 종료 제한 시간 또는 두 번째 종료 시그널로 작업이 중단되더라도 비종료 상태를 DB에 남겨 다음 기동에서 복구할 수 있어야 한다(SHALL).

#### Scenario: 종료 제한 시간 중 미처리 알림 존재
- **WHEN** 종료 제한 시간이 끝날 때 `pending` 또는 `ready` 알림이 남아 있으면
- **THEN** 봇은 해당 레코드를 삭제하지 않고 종료하며 다음 기동에서 처리를 이어간다
