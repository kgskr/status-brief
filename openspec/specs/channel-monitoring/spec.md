# channel-monitoring Specification

## Purpose
Slack Socket Mode로 소스 채널의 상태 알림을 수신·선별·본문 추출·중복 방지하여 처리 파이프라인에 전달하는 동작을 정의한다.

## Requirements
### Requirement: 소스 채널 메시지 실시간 수신
봇은 Slack Socket Mode로 연결하여, 환경변수 `SOURCE_CHANNEL_ID`로 지정된 소스 채널에 게시되는 신규 메시지를 실시간으로 수신하여야 한다(SHALL).

#### Scenario: RSS 앱이 status 알림을 게시
- **WHEN** 소스 채널에 RSS 앱(또는 다른 봇/사용자)이 새 메시지를 게시하면
- **THEN** 봇은 해당 메시지 이벤트를 수신하여 요약 파이프라인으로 전달한다

#### Scenario: 연결이 끊긴 경우 자동 재연결
- **WHEN** Socket Mode 연결이 네트워크 문제 등으로 끊기면
- **THEN** 봇은 프로세스 종료 없이 자동으로 재연결을 시도하고, 재연결 사실을 로그로 남긴다

### Requirement: 처리 대상 메시지 선별
봇은 수신한 메시지 이벤트 중 처리 대상만 선별하여야 한다(SHALL). 처리 대상은 소스 채널의 신규 최상위 메시지 중 다음 두 형태이며, 알림 발행 주체(사람, RSS 앱, Statuspage 류 status 앱, incoming webhook)와 무관하게 모두 처리하여야 한다(SHALL):
1. 서브타입이 없는 일반 메시지 — 사용자 게시물과 Statuspage·Amazon Q Developer(AWS Health) 등 Slack 앱(봇 사용자)이 게시하는 알림이 여기에 해당한다.
2. `bot_message` 서브타입 — RSS 앱·incoming webhook 게시물이 여기에 해당한다.

소스 채널이 아닌 채널의 메시지, 봇 자신이 보낸 메시지, 스레드 답글, 그 외 서브타입(`message_changed`/`message_deleted`, 채널 입장 등 시스템 메시지)은 처리하지 않아야 한다(SHALL NOT).

#### Scenario: 다른 봇(RSS 앱)의 메시지는 처리
- **WHEN** 소스 채널에 `bot_message` 서브타입 메시지(RSS 앱 게시물)가 올라오면
- **THEN** 봇은 이를 처리 대상으로 선별한다

#### Scenario: Statuspage 등 Slack 앱이 게시한 메시지는 처리
- **WHEN** 소스 채널에 Statuspage 같은 Slack 앱이 봇 사용자로 게시한 메시지(서브타입 없음, `bot_id`/`app_id` 존재)가 올라오면
- **THEN** 봇은 이를 처리 대상으로 선별한다

#### Scenario: 자기 자신의 메시지는 무시
- **WHEN** 봇 자신이 보낸 메시지 이벤트를 수신하면 (소스 채널과 대상 채널이 같은 경우 포함)
- **THEN** 봇은 해당 메시지를 처리하지 않는다 (무한 루프 방지)

#### Scenario: 소스 채널 외 메시지는 무시
- **WHEN** 봇이 초대된 다른 채널에서 메시지 이벤트를 수신하면
- **THEN** 봇은 해당 메시지를 처리하지 않는다

#### Scenario: 수정/삭제 이벤트는 무시
- **WHEN** `message_changed` 또는 `message_deleted` 서브타입 이벤트를 수신하면
- **THEN** 봇은 해당 이벤트를 처리하지 않는다

#### Scenario: 시스템 메시지는 무시
- **WHEN** `channel_join` 등 시스템 서브타입 메시지 이벤트를 수신하면
- **THEN** 봇은 해당 이벤트를 처리하지 않는다

### Requirement: 중복 처리 방지
봇은 동일 메시지(채널 ID + 메시지 timestamp 기준)에 대한 이벤트가 중복 전달되더라도 한 번만 처리하여야 한다(SHALL). Slack Socket Mode는 at-least-once 전달이므로 재전달이 발생할 수 있다.

#### Scenario: 동일 이벤트가 재전달됨
- **WHEN** 이미 처리한 메시지와 동일한 (채널 ID, timestamp)의 이벤트가 다시 수신되면
- **THEN** 봇은 요약·전송을 다시 수행하지 않고 이벤트를 무시한다

### Requirement: 알림 본문 추출
봇은 메시지의 `text` 필드뿐 아니라 attachments(pretext, 제목, 본문, fields의 제목/값 쌍, 원문 링크, fallback)와 blocks(header/section/context/rich_text 텍스트와 section fields)에 담긴 텍스트를 모두 추출하여 하나의 알림 본문으로 구성하여야 한다(SHALL). 알림 앱마다 본문 위치가 다르다 — RSS 앱은 attachments의 제목/본문에, Statuspage 류 status 앱은 attachment fields(예: 상태, 영향 컴포넌트)나 blocks에, Amazon Q Developer(AWS Health)는 Block Kit의 section 텍스트와 section fields(예: Service, Region, Status)에 담는 경우가 많다.

#### Scenario: attachments에 본문이 있는 RSS 게시물
- **WHEN** `text`는 비어 있고 attachments에 제목/본문/원문 링크가 담긴 메시지를 수신하면
- **THEN** 봇은 attachments에서 제목·본문·링크를 추출하여 요약 입력으로 사용한다

#### Scenario: Statuspage 형식 — fields/blocks에 정보가 있는 게시물
- **WHEN** 장애 상태와 영향 컴포넌트가 attachment fields(제목/값 쌍) 또는 blocks에 담긴 메시지를 수신하면
- **THEN** 봇은 fields의 제목·값과 blocks 텍스트를 포함한 알림 본문을 구성하여 요약 입력으로 사용한다

#### Scenario: Amazon Q Developer 형식 — Block Kit section fields에 정보가 있는 게시물
- **WHEN** Amazon Q Developer가 AWS Health 이벤트를 blocks(header/section 텍스트와 Service·Region·Status 등의 section fields)에 담아 게시하면
- **THEN** 봇은 header/section 텍스트와 section fields를 모두 포함한 알림 본문을 구성하여 요약 입력으로 사용한다

#### Scenario: 추출 결과가 비어 있음
- **WHEN** text, attachments, blocks 어디에서도 텍스트를 추출하지 못하면
- **THEN** 봇은 해당 메시지를 건너뛰고 사유를 로그로 남긴다
