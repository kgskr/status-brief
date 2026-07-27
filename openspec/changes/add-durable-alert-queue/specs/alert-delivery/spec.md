## MODIFIED Requirements

### Requirement: 전송 실패 재시도
봇은 Slack 전송이 rate limit 또는 일시적 오류로 실패하면 기존 delivery cycle 안에서 지수 백오프로 즉시 재시도하여야 한다(SHALL). 즉시 재시도 한도를 초과한 일시적 오류는 영속 큐에 `next_attempt_at`을 기록하여 durable retry로 이어가야 한다(SHALL). 메시지 payload 자체를 바꾸지 않으면 성공할 수 없는 결정적 오류는 즉시 `failed`로 기록하여야 하며(SHALL), durable retry 한도를 초과한 알림도 마지막 오류와 함께 `failed`로 기록하여야 한다(SHALL). 인증·권한·채널 설정처럼 운영자 조치로 해결할 수 있는 오류는 해당 알림을 오류가 기록된 `ready` 상태로 보존하고 프로세스를 0이 아닌 코드로 종료하여야 한다(SHALL). 일시적 오류나 메시지 자체의 오류는 다른 due 알림의 처리를 막아서는 안 된다(SHALL NOT).

#### Scenario: rate limit 발생 후 즉시 재시도 성공
- **WHEN** `chat.postMessage`가 429로 실패한 뒤 delivery cycle의 즉시 재시도에서 성공하면
- **THEN** 봇은 Slack의 `Retry-After`를 준수하고 알림을 `delivered`로 완료한다

#### Scenario: 일시적 오류의 즉시 재시도 소진
- **WHEN** 네트워크 오류나 Slack 일시 오류로 delivery cycle의 즉시 재시도가 모두 실패하고 durable retry 한도가 남아 있으면
- **THEN** 봇은 다음 시도 시각과 시도 횟수·오류를 영속화하고 다음 due 알림 처리를 계속한다

#### Scenario: 메시지 자체의 결정적 Slack 오류
- **WHEN** `msg_too_long` 또는 잘못된 message blocks처럼 payload를 바꾸지 않으면 성공할 수 없는 오류가 발생하면
- **THEN** 봇은 durable retry 없이 알림을 `failed`로 기록하고 다음 due 알림 처리를 계속한다

#### Scenario: 운영자 조치가 필요한 Slack 오류
- **WHEN** `invalid_auth`, `token_revoked`, `channel_not_found`, `not_in_channel`, `is_archived` 등 토큰·설정·채널 상태를 고쳐야 하는 오류가 발생하면
- **THEN** 봇은 알림을 오류가 기록된 `ready` 상태로 보존하고 프로세스를 0이 아닌 코드로 종료하여 수정 후 재기동 시 다시 시도할 수 있게 한다

#### Scenario: durable retry 한도 초과
- **WHEN** 일시적 전송 오류가 `DELIVERY_RETRY_MAX_ATTEMPTS`까지 계속되면
- **THEN** 봇은 마지막 redacted 오류와 완료 시각을 저장하고 알림을 `failed`로 기록한다
