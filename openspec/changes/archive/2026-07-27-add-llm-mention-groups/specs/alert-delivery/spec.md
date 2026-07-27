# alert-delivery Delta

## MODIFIED Requirements

### Requirement: 멘션 규칙에 따른 사용자 태그
봇은 환경변수 `MENTION_RULES`에 정의된 규칙(정규식 패턴 → Slack 사용자 ID 목록)을 알림 원문에 대해 평가하고, 매치된 규칙의 사용자들을 메시지 상단에 `<@USERID>` 형식으로 멘션하여야 한다(SHALL). 멘션은 실제 Slack 알림이 발송되는 형식이어야 한다. 여러 규칙이 매치되면 사용자 목록의 합집합을 중복 없이 멘션하여야 한다(SHALL). 규칙 기반 멘션은 보장된 하한선이다: LLM 그룹 멘션("LLM 선택 그룹 멘션" 요구사항)은 여기에 사용자를 **추가만** 할 수 있고, 규칙이 매치시킨 사용자를 제거할 수 없다(SHALL NOT).

#### Scenario: 규칙 매치 시 담당자 멘션
- **WHEN** `MENTION_RULES`에 `{"pattern":"(?i)aws","users":["U0INFRA1"]}` 규칙이 있고 원문에 "AWS"가 포함된 알림이 전송되면
- **THEN** 게시 메시지에 `<@U0INFRA1>` 멘션이 포함된다

#### Scenario: 매치되는 규칙이 없음
- **WHEN** 어떤 멘션 규칙의 패턴도 알림 원문에 매치되지 않고 LLM 그룹 멘션도 적용되지 않으면
- **THEN** 봇은 멘션 없이 요약만 게시한다

#### Scenario: 여러 규칙이 동시에 매치
- **WHEN** 두 규칙이 모두 매치되고 두 규칙의 사용자 목록에 동일 사용자가 포함되어 있으면
- **THEN** 해당 사용자는 한 번만 멘션되고, 나머지 사용자들도 모두 멘션된다

## ADDED Requirements

### Requirement: LLM 선택 그룹 멘션
`MENTION_GROUPS`가 설정되고 모드가 `live`인 경우, 봇은 LLM이 선택한 그룹들을 설정의 그룹 키 → 사용자 ID 매핑으로 해석하여, 규칙 매치 사용자들과의 **중복 없는 합집합**으로 멘션하여야 한다(SHALL). 멘션 순서는 규칙 매치 사용자가 앞, 그룹 해석 사용자가 뒤다(SHALL). 그룹 → 사용자 해석은 항상 코드(설정)가 수행하며 LLM 출력의 사용자 ID를 신뢰하지 않는다. 폴백 결과(`Fallback=true`)에는 그룹 멘션을 적용하지 않아야 한다(SHALL NOT — 규칙 기반 멘션은 정상 적용). `mention_reason`은 로그 전용이며 게시 메시지에 포함하지 않아야 한다(SHALL NOT — LLM이 작성한 비신뢰 텍스트다). 적용된 그룹 멘션은 선택 사유와 함께 로그로 남겨야 한다(SHALL).

#### Scenario: 그룹 멘션 적용
- **WHEN** `live` 모드에서 규칙 매치가 없는 `critical` 알림에 LLM이 `infra` 그룹(사용자 `U0INFRA1`)을 선택하면
- **THEN** 게시 메시지에 `<@U0INFRA1>` 멘션이 포함되고, 선택 그룹과 사유가 로그에 남는다

#### Scenario: 규칙과 그룹의 합집합과 순서
- **WHEN** 규칙이 `U0DEV1`을 매치시키고 LLM 그룹이 `U0DEV1`, `U0INFRA1`로 해석되면
- **THEN** `U0DEV1`은 한 번만(규칙 위치에) 멘션되고 `U0INFRA1`이 그 뒤에 멘션된다

#### Scenario: 폴백 결과에는 그룹 멘션 없음
- **WHEN** LLM 실패로 원문 폴백이 전송되면
- **THEN** 그룹 멘션은 적용되지 않는다 (규칙 기반 멘션은 정상 적용)

### Requirement: 그룹 멘션 severity 게이트
`live` 모드에서 LLM 그룹 멘션은 severity가 `critical` 또는 `warning`일 때만 적용하여야 한다(SHALL). `info`/`resolved` 알림에서는 LLM이 그룹을 선택했더라도 그룹 멘션을 적용하지 않아야 하며(SHALL NOT), 차단 사실을 로그로 남겨야 한다(SHALL). 이 게이트는 저심각도 알림의 오호출(알림 피로)을 막는 소음 제한 장치다 — severity 자체가 LLM 출력이므로 주입 방어는 이 게이트가 아니라 enum 어휘 제약과 규칙 멘션 불변성이 담당한다. 규칙 기반 멘션(`MENTION_RULES`)은 이 게이트의 영향을 받지 않는다.

#### Scenario: info 알림에서 그룹 멘션 차단
- **WHEN** `live` 모드의 severity `info` 알림에서 LLM이 그룹을 선택하면
- **THEN** 그룹 멘션은 적용되지 않고, 차단 사실이 로그에 남는다

#### Scenario: resolved 알림에서 그룹 멘션 차단
- **WHEN** `live` 모드의 severity `resolved` 알림에서 LLM이 그룹을 선택하면
- **THEN** 그룹 멘션은 적용되지 않고, 차단 사실이 로그에 남는다

#### Scenario: warning 알림은 게이트 통과
- **WHEN** `live` 모드의 severity `warning` 알림에서 LLM이 그룹을 선택하면
- **THEN** 그룹 멘션이 정상 적용된다

### Requirement: log-only 모드
모드가 `log-only`(기본)인 경우, 봇은 LLM의 그룹 선택 결과(그룹, 해석된 사용자, 사유)를 로그로만 남기고 실제 멘션에는 반영하지 않아야 한다(SHALL NOT). 이 로그는 severity 게이트와 무관하게 모든 선택에 대해 남기되, 게이트가 차단했을지를 함께 기록하여야 한다(SHALL — 튜닝 기간에는 게이트 대상 여부 자체가 평가 자료다). 규칙 기반 멘션은 모드와 무관하게 정상 적용된다. 이 모드는 그룹 설명을 튜닝하는 도입 기간에 오호출 없이 판단 품질을 검증하기 위한 것이다.

#### Scenario: log-only에서 핑 없이 기록만
- **WHEN** `log-only` 모드에서 LLM이 `critical` 알림에 `infra` 그룹을 선택하면
- **THEN** 메시지에는 그룹 멘션이 포함되지 않고, "적용되었을" 그룹·사용자·사유가 로그에 남는다

#### Scenario: log-only에서 게이트 차단 대상도 기록
- **WHEN** `log-only` 모드에서 LLM이 `info` 알림에 그룹을 선택하면
- **THEN** 선택 결과가 "severity 게이트에 의해 차단되었을 것"이라는 표시와 함께 로그에 남는다
