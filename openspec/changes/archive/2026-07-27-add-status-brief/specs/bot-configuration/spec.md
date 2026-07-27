# bot-configuration Specification

## ADDED Requirements

### Requirement: 환경변수 기반 설정 로딩과 필수값 검증
봇은 모든 런타임 설정을 환경변수에서 로딩하여야 한다(SHALL). 다음 필수 변수 중 하나라도 없으면 어떤 변수가 누락되었는지 명시하는 오류를 출력하고 0이 아닌 종료 코드로 즉시 종료하여야 한다(SHALL): `SLACK_BOT_TOKEN`, `SLACK_APP_TOKEN`, `SOURCE_CHANNEL_ID`, `TARGET_CHANNEL_ID`. LLM API 키의 필수 여부는 "LLM 제공자·모델·API 설정" 요구사항의 해석 규칙을 따른다.

#### Scenario: 필수 변수 누락
- **WHEN** `SLACK_APP_TOKEN` 없이 봇을 기동하면
- **THEN** 봇은 `SLACK_APP_TOKEN`이 누락되었다는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: 모든 필수 변수 존재
- **WHEN** 모든 필수 환경변수가 설정된 상태로 기동하면
- **THEN** 봇은 정상적으로 기동하여 Socket Mode 연결을 시작한다

### Requirement: LLM 제공자·모델·API 설정
봇은 어떤 SDK로 어떤 모델·API를 호출할지를 환경변수로 받아야 한다(SHALL):
- `LLM_PROVIDER`: `anthropic` 또는 `openai` (기본 `anthropic`). 그 외 값이면 허용 값을 안내하는 오류를 출력하고 기동 실패하여야 한다(SHALL).
- API 키: `LLM_API_KEY`가 설정되어 있으면 이를 사용하고, 없으면 선택된 제공자의 관례 변수(`ANTHROPIC_API_KEY` 또는 `OPENAI_API_KEY`)로 폴백하여야 한다(SHALL). 둘 다 없으면 설정해야 할 변수명을 안내하고 기동 실패하여야 한다(SHALL).
- `LLM_MODEL`: 미설정 시 제공자별 기본값을 사용한다 — `anthropic`이면 `claude-sonnet-5`, `openai`면 `gpt-5-mini`.
- `LLM_BASE_URL`(선택): API 엔드포인트를 재정의한다 (프록시, OpenAI 호환 게이트웨이 등).

#### Scenario: 기본 제공자로 기동
- **WHEN** `LLM_PROVIDER` 없이 `ANTHROPIC_API_KEY`만 설정해 기동하면
- **THEN** 봇은 Anthropic 제공자와 기본 모델 `claude-sonnet-5`로 동작한다

#### Scenario: OpenAI 제공자 선택
- **WHEN** `LLM_PROVIDER=openai`와 `OPENAI_API_KEY`(또는 `LLM_API_KEY`)를 설정해 기동하면
- **THEN** 봇은 OpenAI 제공자와 기본 모델 `gpt-5-mini`(또는 `LLM_MODEL` 지정값)로 동작한다

#### Scenario: 잘못된 제공자 값
- **WHEN** `LLM_PROVIDER=gemini`로 기동하면
- **THEN** 봇은 허용 값(`anthropic`, `openai`)을 안내하는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: LLM API 키 누락
- **WHEN** `LLM_PROVIDER=openai`인데 `LLM_API_KEY`와 `OPENAI_API_KEY`가 모두 없으면
- **THEN** 봇은 필요한 키 변수명을 안내하는 오류를 출력하고 0이 아닌 코드로 종료한다

### Requirement: 선택 설정과 기본값
봇은 다음 선택 환경변수를 지원하고, 미설정 시 기본값을 사용하여야 한다(SHALL): `SUMMARY_LANGUAGE`(기본 `Korean`). LLM 관련 선택 변수(`LLM_PROVIDER`, `LLM_MODEL`, `LLM_BASE_URL`)는 "LLM 제공자·모델·API 설정" 요구사항을 따른다.

#### Scenario: 선택 변수 미설정
- **WHEN** `SUMMARY_LANGUAGE`를 설정하지 않고 기동하면
- **THEN** 봇은 `Korean`을 사용한다

### Requirement: 운영자 시스템 프롬프트 주입
봇은 운영자 추가 지침을 `SYSTEM_PROMPT`(인라인 텍스트) 또는 `SYSTEM_PROMPT_FILE`(파일 경로) 환경변수로 받아야 한다(SHALL). `SYSTEM_PROMPT_FILE`이 설정되면 파일 내용을 사용하며 인라인 값보다 우선한다. 지정된 파일을 읽을 수 없으면 기동 시점에 오류를 출력하고 종료하여야 한다(SHALL). 두 변수 모두 선택 사항이다.

#### Scenario: 파일로 시스템 프롬프트 제공
- **WHEN** `SYSTEM_PROMPT_FILE=/etc/alertbot/prompt.md`가 설정되어 있고 파일이 존재하면
- **THEN** 봇은 파일 내용을 운영자 추가 지침으로 로딩한다

#### Scenario: 프롬프트 파일을 읽을 수 없음
- **WHEN** `SYSTEM_PROMPT_FILE`이 가리키는 파일이 존재하지 않으면
- **THEN** 봇은 기동 시점에 오류를 출력하고 0이 아닌 코드로 종료한다

### Requirement: 멘션 규칙 파싱과 검증
봇은 `MENTION_RULES` 환경변수(JSON 배열, 각 항목은 `pattern` 정규식과 `users` 사용자 ID 배열)를 기동 시점에 파싱·컴파일하여야 한다(SHALL). JSON이 유효하지 않거나 정규식이 컴파일되지 않으면 기동 시점에 오류를 출력하고 종료하여야 한다(SHALL). 미설정 시 멘션 없이 동작한다.

#### Scenario: 유효한 멘션 규칙
- **WHEN** `MENTION_RULES='[{"pattern":"(?i)aws","users":["U0INFRA1"]}]'`로 기동하면
- **THEN** 봇은 규칙을 정상 로딩하고 기동한다

#### Scenario: 잘못된 멘션 규칙
- **WHEN** `MENTION_RULES`가 유효하지 않은 JSON이거나 정규식 컴파일에 실패하면
- **THEN** 봇은 어떤 규칙이 잘못되었는지 출력하고 0이 아닌 코드로 종료한다

### Requirement: 시크릿 로그 노출 금지
봇은 토큰·API 키 값을 로그에 출력하지 않아야 한다(SHALL NOT). 기동 시 설정 요약을 로그로 남길 때 시크릿 값은 마스킹하거나 생략하여야 한다(SHALL).

#### Scenario: 기동 로그에 시크릿 없음
- **WHEN** 봇이 기동하며 로딩된 설정 요약을 로그로 남기면
- **THEN** `SLACK_BOT_TOKEN`, `SLACK_APP_TOKEN`, LLM API 키(`LLM_API_KEY`/`ANTHROPIC_API_KEY`/`OPENAI_API_KEY`)의 값은 로그에 나타나지 않는다
