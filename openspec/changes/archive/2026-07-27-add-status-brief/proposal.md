# Proposal: add-status-brief

## Why

여러 외부 서비스(AWS, GitHub, Cloudflare 등)의 status 피드를 RSS 앱·Statuspage·Amazon Q Developer 등 알림 앱으로 구독하는 Slack 채널에는 영문 원문 알림이 다량으로 쌓여, 팀이 실제로 중요한 장애/복구 소식을 빠르게 파악하기 어렵다. 원문 알림을 LLM으로 요약·번역하고 담당자를 멘션해 별도 채널로 전달하는 봇이 있으면, 팀은 노이즈 없이 필요한 알림만 모국어로 받아볼 수 있다.

## What Changes

- Go로 작성된 Slack 봇 애플리케이션을 새로 만든다 (신규 프로젝트 부트스트랩).
- 봇이 소스 채널(환경변수 `SOURCE_CHANNEL_ID`)에 올라오는 status 알림 메시지를 실시간 수신한다 (Slack Socket Mode). 발행 주체와 무관하게 처리한다 — RSS 앱(`bot_message`), Statuspage·Amazon Q Developer(AWS Health) 등 Slack 앱(서브타입 없는 앱 메시지), incoming webhook, 사용자 게시물 모두 포함.
- 수신한 알림을 LLM으로 처리해 지정 언어(환경변수 `SUMMARY_LANGUAGE`)로 요약한다. 어떤 SDK로 호출할지(`LLM_PROVIDER`: Anthropic/OpenAI), 모델(`LLM_MODEL`), API 키·엔드포인트는 모두 환경변수로 선택한다.
- 요약 결과를 대상 채널(환경변수 `TARGET_CHANNEL_ID`)로 전송한다.
- 운영자가 시스템 프롬프트를 커스터마이즈해 "어떤 알람에는 어떻게 대응해 달라"는 추가 지침(예: 특정 서비스 장애 시 대응 가이드 포함, 사소한 maintenance 공지는 무시 등)을 줄 수 있게 한다.
- 알림 전송 시 규칙에 따라 특정 사용자를 멘션(`@user`)해 호출할 수 있게 한다 (예: AWS 장애 → 인프라 담당자 태그).
- 모든 런타임 설정은 환경변수로 주입한다 (Slack 토큰, 채널 ID, 언어, LLM 제공자·모델·API 키·엔드포인트, 시스템 프롬프트/멘션 규칙 등).

## Capabilities

### New Capabilities

- `channel-monitoring`: 소스 Slack 채널의 신규 메시지를 Socket Mode로 구독·수신하고, 처리 대상 알림(RSS 앱·Statuspage 등 알림 앱·webhook·사용자 게시물 포함)을 선별하는 기능.
- `alert-summarization`: 수신된 알림을 LLM으로 요약·번역하는 기능. 대상 언어 설정, 운영자 정의 시스템 프롬프트(알림 유형별 대응 지침, 무시 규칙) 반영, 멘션 대상 판단을 포함.
- `alert-delivery`: 요약 결과를 대상 Slack 채널에 게시하는 기능. 멘션 규칙에 따른 사용자 태그, 원문 링크 첨부, 전송 실패 처리를 포함.
- `bot-configuration`: 환경변수 기반 설정 로딩·검증 기능. 필수값 누락 시 기동 실패, 시스템 프롬프트·멘션 규칙 주입 방식을 정의.

### Modified Capabilities

(없음 — 신규 프로젝트로 기존 스펙이 없다.)

## Impact

- **코드**: 신규 Go 모듈 생성 (`go.mod`), `cmd/`·`internal/` 구조의 새 코드베이스. 기존 코드 영향 없음.
- **외부 의존성**:
  - Slack API — Socket Mode(Events API) + Web API (`slack-go/slack` 라이브러리). App-Level Token(`connections:write`)과 Bot Token(`channels:history`, `chat:write` 등) 필요.
  - LLM API — 요약 호출. `LLM_PROVIDER`에 따라 Anthropic(`anthropics/anthropic-sdk-go`) 또는 OpenAI(`openai/openai-go`) 공식 Go SDK 사용. API 키와 선택적 커스텀 엔드포인트(`LLM_BASE_URL`) 필요.
- **운영**: Slack 워크스페이스에 봇 앱 설치 및 소스/대상 채널 초대 필요. 장시간 실행되는 단일 프로세스(데몬)로 배포.
- **비용**: 알림 건당 LLM API 호출 비용 발생 (status 알림 빈도 특성상 소량).
