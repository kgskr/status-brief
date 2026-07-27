# bot-configuration Specification

## Purpose
Slack·LLM·프롬프트·멘션 관련 런타임 설정을 환경변수에서 안전하게 로딩하고 검증하는 동작을 정의한다.

## Requirements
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

### Requirement: 멘션 그룹 설정
봇은 환경변수 `MENTION_GROUPS`(JSON 객체: 그룹 키 → `users` 사용자 ID 배열 + `description` 소관 설명)를 기동 시점에 파싱·검증하여야 한다(SHALL). 검증 규칙: 그룹 키는 `^[a-z0-9_-]{1,32}$` 형식, 사용자 ID는 `^[UW][A-Z0-9]{2,}$` 형식(기존 멘션 규칙과 동일), `users`는 비어 있지 않아야 하며, `description`은 비어 있지 않아야 한다(LLM 판단의 근거이므로). 위반 시 어떤 그룹의 무엇이 잘못되었는지 명시하고 0이 아닌 코드로 종료하여야 한다(SHALL). 미설정 시 그룹 멘션 기능 전체가 비활성화되고 기존 동작과 동일하게 동작한다.

#### Scenario: 유효한 그룹 설정
- **WHEN** `MENTION_GROUPS='{"infra":{"users":["U0INFRA1"],"description":"AWS/GCP/네트워크 인프라 장애"}}'`로 기동하면
- **THEN** 봇은 그룹을 정상 로딩하고 기동한다

#### Scenario: 설명이 없는 그룹
- **WHEN** 어떤 그룹의 `description`이 비어 있으면
- **THEN** 봇은 해당 그룹 키와 문제를 명시하는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: 잘못된 사용자 ID
- **WHEN** 어떤 그룹의 `users`에 `"@U0INFRA1"`처럼 형식에 맞지 않는 값이 있으면
- **THEN** 봇은 그룹 키와 문제 값을 명시하는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: 그룹 미설정
- **WHEN** `MENTION_GROUPS` 없이 기동하면
- **THEN** 봇은 그룹 멘션 기능 없이 기존과 동일하게 동작한다

### Requirement: 멘션 그룹 모드 설정
봇은 환경변수 `MENTION_GROUPS_MODE`를 지원하여야 한다(SHALL): `log-only`(**기본** — LLM의 그룹 선택을 로그로만 남기고 멘션에는 반영하지 않는 튜닝 모드) 또는 `live`(선택 그룹을 실제 멘션에 반영). 그 외 값이면 허용 값을 안내하고 기동 실패하여야 한다(SHALL). 기동 로그에 현재 모드를 명시하여야 한다(SHALL). `MENTION_GROUPS` 없이 모드만 설정된 경우 기동은 정상 진행하되 모드가 무의미함을 경고 로그로 남겨야 한다(SHALL).

#### Scenario: 기본 모드는 log-only
- **WHEN** `MENTION_GROUPS`만 설정하고 `MENTION_GROUPS_MODE`를 설정하지 않으면
- **THEN** 봇은 `log-only` 모드로 동작하고, 기동 로그에 모드가 표시된다

#### Scenario: live 전환
- **WHEN** `MENTION_GROUPS_MODE=live`로 기동하면
- **THEN** 봇은 `live` 모드로 동작하고, 기동 로그에 모드가 표시된다

#### Scenario: 잘못된 모드 값
- **WHEN** `MENTION_GROUPS_MODE=dry`로 기동하면
- **THEN** 봇은 허용 값(`log-only`, `live`)을 안내하는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: 그룹 없이 모드만 설정
- **WHEN** `MENTION_GROUPS` 없이 `MENTION_GROUPS_MODE=live`로 기동하면
- **THEN** 봇은 정상 기동하되 그룹이 없어 모드가 효력이 없다는 경고를 로그로 남긴다
