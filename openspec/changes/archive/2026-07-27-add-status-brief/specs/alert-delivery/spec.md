# alert-delivery Specification

## ADDED Requirements

### Requirement: 요약 알림을 대상 채널로 전송
봇은 생성된 요약을 환경변수 `TARGET_CHANNEL_ID`로 지정된 채널에 Slack Web API(`chat.postMessage`)로 게시하여야 한다(SHALL).

#### Scenario: 요약 전송 성공
- **WHEN** 알림 요약이 생성되면 (`skip=false`)
- **THEN** 봇은 대상 채널에 요약 메시지를 게시한다

### Requirement: 멘션 규칙에 따른 사용자 태그
봇은 환경변수 `MENTION_RULES`에 정의된 규칙(정규식 패턴 → Slack 사용자 ID 목록)을 알림 원문에 대해 평가하고, 매치된 규칙의 사용자들을 메시지 상단에 `<@USERID>` 형식으로 멘션하여야 한다(SHALL). 멘션은 실제 Slack 알림이 발송되는 형식이어야 한다. 여러 규칙이 매치되면 사용자 목록의 합집합을 중복 없이 멘션하여야 한다(SHALL).

#### Scenario: 규칙 매치 시 담당자 멘션
- **WHEN** `MENTION_RULES`에 `{"pattern":"(?i)aws","users":["U0INFRA1"]}` 규칙이 있고 원문에 "AWS"가 포함된 알림이 전송되면
- **THEN** 게시 메시지에 `<@U0INFRA1>` 멘션이 포함된다

#### Scenario: 매치되는 규칙이 없음
- **WHEN** 어떤 멘션 규칙의 패턴도 알림 원문에 매치되지 않으면
- **THEN** 봇은 멘션 없이 요약만 게시한다

#### Scenario: 여러 규칙이 동시에 매치
- **WHEN** 두 규칙이 모두 매치되고 두 규칙의 사용자 목록에 동일 사용자가 포함되어 있으면
- **THEN** 해당 사용자는 한 번만 멘션되고, 나머지 사용자들도 모두 멘션된다

### Requirement: 메시지 포맷
게시 메시지는 severity에 대응하는 이모지 표시(예: `critical`=🔴, `warning`=🟠, `info`=🔵, `resolved`=🟢), 요약 본문, 그리고 원문 링크(알림에서 추출한 URL 또는 소스 메시지 permalink)를 포함하여야 한다(SHALL).

#### Scenario: 포맷 요소 포함
- **WHEN** severity가 `critical`인 요약이 전송되면
- **THEN** 메시지에 🔴 표시, 요약 본문, 원문으로 이동할 수 있는 링크가 포함된다

### Requirement: 전송 실패 재시도
봇은 Slack 전송이 rate limit 또는 일시적 오류로 실패하면 지수 백오프로 재시도하여야 한다(SHALL). 재시도 한도를 초과해 최종 실패하면 오류와 알림 내용을 로그로 남겨야 한다(SHALL). 전송 실패로 인해 프로세스가 종료되어서는 안 된다(SHALL NOT).

#### Scenario: rate limit 발생
- **WHEN** `chat.postMessage`가 429(rate limited)로 실패하면
- **THEN** 봇은 안내된 대기 시간(또는 백오프) 후 재시도하여 게시한다

#### Scenario: 최종 전송 실패
- **WHEN** 재시도 한도까지 전송이 모두 실패하면
- **THEN** 봇은 오류와 전송하려던 내용을 로그로 남기고 다음 알림 처리를 계속한다
