# Proposal: add-llm-mention-groups

## Why

현재 멘션은 `MENTION_RULES` 정규식 규칙으로만 동작한다. 크리티컬 경로에는 예측 가능해서 좋지만, "어떤 알림이 어느 팀 소관인가"의 롱테일을 규칙으로 전부 열거할 수 없다는 한계가 있다(운영자가 상황마다 담당자를 일일이 지정 불가). 반면 멘션을 LLM에 전면 위임하면 사람을 호출하는 행동이 비결정적이 되고, 외부 피드 콘텐츠의 프롬프트 주입으로 임의 인물이 호출되거나 사용자 ID가 환각될 위험이 있다.

해법: **사람 매핑은 운영자 설정이 결정하고, "어느 그룹 소관인지"의 판단만 LLM에 준다.** LLM은 운영자가 정의한 그룹 어휘(enum)에서만 선택할 수 있고, 기존 규칙 멘션은 보장된 하한선으로 유지된다.

## What Changes

- 운영자가 멘션 그룹을 정의하는 환경변수 `MENTION_GROUPS`를 추가한다 — 그룹 키 → {Slack 사용자 ID 목록, 소관 설명}. 설명은 LLM 판단의 근거가 된다.
- LLM 구조화 출력에 `mention_groups`(배열, **설정된 그룹 키만 허용하는 enum**)와 `mention_reason`(선택 사유) 필드를 추가한다. 그룹이 설정되지 않았으면 스키마에 필드 자체가 존재하지 않는다.
- 전송 시 멘션은 **규칙 매치 사용자 ∪ LLM 선택 그룹 사용자**의 중복 없는 합집합이 된다. LLM은 멘션을 추가만 할 수 있고 규칙 멘션을 제거할 수 없다.
- 안전 레일(코드, 결정적):
  - severity 게이트 — LLM 그룹 멘션은 `critical`/`warning`일 때만 적용 (info/resolved로 사람을 호출하지 않음).
  - 그룹 미설정 시 LLM의 그룹 출력은 무시(강제 초기화), 알 수 없는 그룹 키 필터링, 알림당 그룹 선택 최대 3개.
  - `MENTION_GROUPS_MODE` — **기본 `log-only`**(실제 핑 없이 선택 결과만 로깅하는 튜닝 모드), 검증 후 `live`로 전환.
- 멘션 판단은 `mention_reason`과 함께 로그로 남겨 사후 검증 가능하게 한다 — 요약 계층이 원시 선택을(skip·전송 결과와 무관하게), 전송 계층이 적용/차단 결과를 각각 기록한다.

## Capabilities

### New Capabilities

(없음 — 기존 capability 3개의 확장이다.)

### Modified Capabilities

- `bot-configuration`: `MENTION_GROUPS`(JSON: 키/사용자/설명, fail-fast 검증)와 `MENTION_GROUPS_MODE`(`log-only` 기본 | `live`) 설정 요구사항 추가.
- `alert-summarization`: 구조화 출력에 enum 제약 `mention_groups` + `mention_reason` 추가, 그룹 설명 기반 선택·불확실 시 미선택·그룹 미설정 시 필드 부재 요구사항 추가.
- `alert-delivery`: 멘션 결정이 "규칙만"에서 "규칙 ∪ LLM 그룹(additive)"으로 변경 — 기존 "멘션 규칙에 따른 사용자 태그" 요구사항 수정 + 그룹 멘션·severity 게이트·log-only 모드 요구사항 추가.

## Impact

- **코드**: `internal/config`(그룹 파싱·검증), `internal/summarizer`(동적 스키마·프롬프트·정책), `internal/deliver`(합집합·게이트·모드), `cmd/status-brief`(wiring). 새 외부 의존성 없음.
- **호환성**: `MENTION_GROUPS` 미설정 시 기존 동작과 완전히 동일 (스키마·프롬프트·전송 모두 불변). 기존 운영 환경에 무해한 opt-in 기능.
- **비용**: 그룹 설정 시 시스템 프롬프트가 그룹 설명만큼 길어짐 (알림당 토큰 소폭 증가).
- **운영**: 기본 모드가 `log-only`이므로 그룹을 설정해도 즉시 핑이 발생하지 않는다 — 1~2주 로그로 판단 품질을 튜닝한 뒤 `MENTION_GROUPS_MODE=live`로 전환하는 것이 도입 절차다 (README에 기록).
