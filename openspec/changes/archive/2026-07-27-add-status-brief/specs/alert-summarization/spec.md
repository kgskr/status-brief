# alert-summarization Specification

## ADDED Requirements

### Requirement: 지정 언어로 알림 요약
봇은 추출된 알림 본문을 설정된 LLM 제공자에 전달하여, 환경변수 `SUMMARY_LANGUAGE`로 지정된 언어로 요약을 생성하여야 한다(SHALL). 요약은 어떤 서비스에 무슨 일이 있는지(영향 범위, 상태, 조치 중 여부)를 짧고 명확하게 전달해야 한다.

#### Scenario: 영문 status 알림을 한국어로 요약
- **WHEN** `SUMMARY_LANGUAGE=Korean`이고 영문 AWS 장애 알림이 수신되면
- **THEN** 봇은 한국어로 작성된 요약을 생성한다

#### Scenario: 다른 언어 설정
- **WHEN** `SUMMARY_LANGUAGE=Japanese`로 설정되어 있으면
- **THEN** 봇은 일본어로 작성된 요약을 생성한다

### Requirement: LLM 제공자 추상화
봇은 `LLM_PROVIDER` 설정에 따라 Anthropic(`github.com/anthropics/anthropic-sdk-go`) 또는 OpenAI(`github.com/openai/openai-go`) 공식 Go SDK로 요약을 호출하여야 한다(SHALL). 어느 제공자를 사용하든 동일한 구조화 결과 계약(skip/summary/severity)을 반환하여야 하며(SHALL), 두 구현 모두 `LLM_MODEL`과 `LLM_BASE_URL`(설정된 경우)을 반영하여야 한다(SHALL).

#### Scenario: Anthropic 제공자로 호출
- **WHEN** `LLM_PROVIDER=anthropic`인 상태에서 알림이 수신되면
- **THEN** 봇은 anthropic-sdk-go로 설정된 모델을 호출하여 구조화 결과를 획득한다

#### Scenario: OpenAI 제공자로 호출
- **WHEN** `LLM_PROVIDER=openai`인 상태에서 알림이 수신되면
- **THEN** 봇은 openai-go로 설정된 모델을 호출하여 동일한 스키마의 구조화 결과를 획득한다

#### Scenario: 커스텀 엔드포인트 반영
- **WHEN** `LLM_BASE_URL`이 설정된 상태에서 요약을 호출하면
- **THEN** 봇은 해당 엔드포인트로 LLM API 요청을 보낸다

### Requirement: 운영자 정의 시스템 프롬프트 반영
봇은 내장 기본 시스템 프롬프트(역할, 출력 형식, 대상 언어)에 운영자가 설정한 추가 지침(`SYSTEM_PROMPT` 또는 `SYSTEM_PROMPT_FILE`)을 결합하여 LLM 요청의 시스템 프롬프트로 사용하여야 한다(SHALL). 운영자는 이를 통해 "어떤 알람에는 어떻게 대응해 달라"는 요구사항(예: 특정 서비스 장애 시 사내 대응 가이드 문구 포함, 특정 공지 무시)을 지정할 수 있다.

#### Scenario: 추가 지침이 요약에 반영됨
- **WHEN** 운영자가 "AWS 장애 알림에는 '런북 wiki/aws-outage 참고' 문구를 덧붙여라"라는 추가 지침을 설정하고 AWS 장애 알림이 수신되면
- **THEN** LLM 요청의 시스템 프롬프트에 해당 지침이 포함되어 요약 결과에 반영된다

#### Scenario: 추가 지침이 없는 경우
- **WHEN** 운영자가 추가 지침을 설정하지 않았으면
- **THEN** 봇은 내장 기본 시스템 프롬프트만으로 요약을 수행한다

### Requirement: 구조화된 요약 출력
봇은 LLM으로부터 구조화된 결과를 받아야 한다(SHALL). 결과에는 최소한 다음 필드가 포함되어야 한다: `skip`(이 알림을 전송하지 않을지 여부), `summary`(요약 본문), `severity`(`critical`/`warning`/`info`/`resolved` 중 하나). 구조화 출력 파싱에 실패하면 재시도하여야 한다(SHALL).

#### Scenario: 정상 구조화 출력
- **WHEN** LLM이 요약을 완료하면
- **THEN** 봇은 skip/summary/severity 필드를 가진 구조화된 결과를 획득한다

#### Scenario: 파싱 불가능한 응답
- **WHEN** LLM 응답에서 구조화된 결과를 파싱할 수 없으면
- **THEN** 봇은 제한 횟수 내에서 요청을 재시도한다

### Requirement: 운영자 지침에 따른 알림 무시
LLM이 운영자 추가 지침에 근거해 `skip=true`를 반환하면, 봇은 해당 알림을 대상 채널로 전송하지 않아야 한다(SHALL NOT). 무시된 알림은 사유와 함께 로그로 남겨야 한다(SHALL).

#### Scenario: 무시 규칙에 해당하는 알림
- **WHEN** 운영자 지침에 "정기 maintenance 공지는 무시하라"가 있고 maintenance 공지 알림이 수신되어 LLM이 `skip=true`를 반환하면
- **THEN** 봇은 대상 채널로 아무것도 전송하지 않고, 무시했음을 로그로 남긴다

### Requirement: LLM 실패 시 원문 폴백
LLM 호출이 재시도(지수 백오프) 후에도 최종 실패하면, 봇은 알림을 유실하지 않도록 원문 텍스트를 요약 실패 안내와 함께 대상 채널로 전송하여야 한다(SHALL).

#### Scenario: LLM API 장애
- **WHEN** LLM API 호출이 재시도 한도까지 모두 실패하면
- **THEN** 봇은 "요약 실패" 안내와 함께 알림 원문을 대상 채널로 전송한다
