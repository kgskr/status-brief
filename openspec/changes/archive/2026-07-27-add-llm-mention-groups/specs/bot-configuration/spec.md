# bot-configuration Delta

## ADDED Requirements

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
