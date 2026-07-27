## ADDED Requirements

### Requirement: 처리 대상 알림 영속화 후 ACK
봇은 처리 대상 메시지를 SQLite 영속 큐에 성공적으로 저장하거나 이미 저장된 중복임을 확인한 뒤에만 해당 Events API 이벤트를 ACK하여야 한다(SHALL). 영속 저장에 실패하면 이벤트를 ACK하지 않아야 하며(SHALL NOT), 저장소 오류를 상위 실행 경로에 반환하여 Socket Mode 실행을 실패시켜야 한다(SHALL). 처리 대상이 아닌 이벤트는 영속화하지 않고 선별 완료 후 ACK하여야 한다(SHALL).

#### Scenario: 새 알림 저장 후 ACK
- **WHEN** 처리 대상 메시지를 처음 수신하고 SQLite 저장이 성공하면
- **THEN** 봇은 저장 완료 후 이벤트를 ACK하고 워커가 처리할 수 있게 한다

#### Scenario: 영속 저장 실패
- **WHEN** 디스크 부족·잠금 시간 초과 등으로 처리 대상 메시지를 SQLite에 저장하지 못하면
- **THEN** 봇은 이벤트를 ACK하지 않고 Socket Mode 실행을 오류로 종료하여 Slack 재전달과 프로세스 감독이 복구할 수 있게 한다

#### Scenario: 처리 대상이 아닌 이벤트
- **WHEN** 소스 채널 외 메시지나 수정 이벤트처럼 처리하지 않을 이벤트를 수신하면
- **THEN** 봇은 영속 레코드를 만들지 않고 이벤트를 ACK한다

## MODIFIED Requirements

### Requirement: 중복 처리 방지
봇은 동일 메시지(채널 ID + 메시지 timestamp 기준)에 대한 이벤트가 중복 전달되거나 프로세스 재시작 후 다시 수신되더라도 한 번의 영속 레코드로 관리하여야 한다(SHALL). `(source_channel, source_ts)`에 SQLite 고유 제약을 적용하고, 이미 레코드가 있으면 새 요약 작업을 만들지 않아야 한다(SHALL NOT). Slack 게시 성공 후 `delivered` 커밋 전에 프로세스가 종료되는 경우의 드문 중복 게시는 exactly-once 범위 밖이며 허용된다.

#### Scenario: 동일 이벤트가 같은 프로세스에 재전달됨
- **WHEN** 이미 저장한 메시지와 동일한 `(channel ID, timestamp)`의 이벤트가 다시 수신되면
- **THEN** 봇은 새 레코드나 요약 작업을 만들지 않고 이벤트를 ACK한다

#### Scenario: 재시작 후 동일 이벤트 재전달
- **WHEN** 봇이 재시작한 뒤 SQLite에 이미 존재하는 `(channel ID, timestamp)` 이벤트를 다시 수신하면
- **THEN** 봇은 DB 상태를 유지하고 별도의 중복 요약 작업을 만들지 않는다
