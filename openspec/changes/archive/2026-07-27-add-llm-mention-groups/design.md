# Design: add-llm-mention-groups

## Context

v1(archive: 2026-07-27-add-status-brief)은 멘션을 결정적 규칙(`MENTION_RULES`)으로만 처리한다 — 당시 design.md D4의 의도적 선택이었고, "alias 맵 + LLM 선택"은 Open Question으로 남겨두었다. 운영 요구가 확인되어 그 방향을 구현한다: 매칭 조건의 롱테일은 LLM 판단으로 커버하되, 사람 매핑·호출 여부의 최종 통제는 코드와 설정이 가진다.

기존 코드에서 재사용하는 패턴:
- `enforceSkipPolicy` (summarizer.go) — "LLM 출력은 설정에 근거가 있을 때만 신뢰" 패턴을 그룹 선택에도 동일 적용.
- `skip_reason` — 판단 사유를 구조화 출력에 포함해 로그로 남기는 감사 패턴.
- OpenAI strict json_schema 제약(모든 속성 required + additionalProperties:false)과 Anthropic forced tool use의 이중 지원 구조(schemaProperties/requiredFields 공유 — 단, 이 함수들은 **제공자 클라이언트 내부에서** 호출된다는 점이 이번 배선의 핵심 제약이다. D2 참고).

## Goals / Non-Goals

**Goals:**
- 규칙으로 열거 불가능한 알림→담당팀 매핑을 LLM이 커버 (opt-in)
- 사람 호출의 예측 가능성 유지: 규칙 멘션은 불변의 하한선, LLM은 추가만 가능
- 주입·환각의 구조적 차단: LLM은 enum 어휘 밖을 출력할 수 없고 사용자 ID를 절대 다루지 않음
- 도입 리스크 통제: log-only 기본 모드, severity 게이트, 선택 개수 상한, 사유 로깅

**Non-Goals:**
- LLM이 규칙 멘션을 억제/변경하는 능력 (절대 불가)
- 그룹의 동적 관리(런타임 변경, Slack 명령) — 환경변수 재기동으로 충분
- 사용자 개인 단위 LLM 선택 — 그룹 단위만
- 에스컬레이션/온콜 로테이션 연동 — 별도 도구의 영역

## Decisions

### D1. 어휘는 스키마 enum으로 강제, 사용자 ID는 LLM에 비노출
`mention_groups`는 `{"type":"array","items":{"type":"string","enum":[<설정된 그룹 키>]}}`로 두 제공자 스키마에 삽입한다. 기동 시 설정에서 enum을 생성하므로 LLM은 정의되지 않은 그룹을 구조적으로 출력할 수 없다.
- **왜**: 주입의 최대 피해를 "정의된 그룹 중 오선택"으로 한정하고, ID 환각을 원천 차단한다. 프롬프트 지시보다 스키마 제약이 강하다.
- **OpenAI strict 모드 제약 주의**: strict Structured Outputs는 `minItems`/`maxItems`/`uniqueItems`를 거부한다. 따라서 **선택 개수 상한(3개)은 스키마가 아니라 코드에서**(summarizer 필터) 시행한다. 공유 스키마(schemaProperties)에 키워드를 추가할 때는 항상 OpenAI strict 허용 목록인지 확인해야 한다. enum 총량에도 한계가 있으므로(값 수백 개 수준) 그룹 수는 수십 개 이내를 권장한다(README에 기록, 하드 캡은 두지 않음).
- 스키마 우회(비-strict 폴백 등)에 대비해 코드에서도 알 수 없는 키를 필터링한다(belt & suspenders — enforceSkipPolicy와 동일한 사상).
- **대안**: 프롬프트로만 어휘 제시 — 이탈 가능해 배제. 사용자 ID 직접 출력 — 환각·주입 위험으로 배제.

### D2. 그룹 미설정 시 스키마·프롬프트 완전 불변 (동적 스키마) — 배선 경로 명시
`MENTION_GROUPS`가 없으면 `mention_groups`/`mention_reason` 필드를 스키마에 아예 넣지 않고 프롬프트에도 그룹 섹션을 넣지 않는다.
- **왜**: 기존 운영 환경과의 완전한 호환(opt-in). OpenAI strict 모드는 모든 속성이 required여야 하므로 "필드는 있되 무시" 방식은 모델이 항상 빈 배열을 만들게 강제해 토큰·주의를 낭비한다.
- **배선(단일 소스 원칙)**: `cfg.MentionGroups`가 세 소비자 모두의 단일 소스다 —
  1. **스키마**: `schemaProperties`/`requiredFields`/`jsonSchema`는 제공자 클라이언트 내부(anthropic.go/openai.go)에서 호출되므로, 그룹 키는 `NewClient(cfg)` → `newAnthropicClient`/`newOpenAIClient`를 통해 각 클라이언트의 `groupKeys []string` 필드로 저장되고 `schemaProperties(groupKeys)` 형태로 전달된다. `Client` 인터페이스(`Complete`)는 변경하지 않는다.
  2. **프롬프트**: `summarizer.New`가 그룹(키+설명)을 받아 `BuildSystemPrompt`에 전달.
  3. **정책 필터**: summarizer가 `knownGroupKeys map[string]bool`을 보유 — 빈 맵이면 결과의 `MentionGroups`·`MentionReason`을 함께 강제 초기화(별도 boolean 상태 불필요), 비어 있지 않으면 알 수 없는 키 필터링 + 최대 3개 절단. `enforceSkipPolicy`처럼 `validate()` 전에 실행.

### D3. 호출 정책(severity 게이트·모드·합집합)은 deliver 계층에 집중
`deliver.Deliverer`가 그룹 키→사용자 매핑과 모드를 보유하고, `Request`에 `MentionGroups []string`·`MentionReason string`을 추가한다. deliver가 (1) severity ∈ {critical, warning} 게이트, (2) `log-only`/`live` 분기, (3) 규칙 사용자 ∪ 그룹 사용자 중복 제거(규칙 사용자 우선 순서), (4) 폴백(`Fallback=true`) 시 그룹 멘션 차단을 수행한다. `MentionReason`은 로그 전용이며 절대 게시 메시지에 넣지 않는다(비신뢰 LLM 텍스트 — BuildText에 도달할 일이 없어야 한다).
- **왜**: "누구를 실제로 핑하는가"는 전송 계층의 단일 책임으로 모아야 테스트가 한 곳에서 끝나고, summarizer는 순수하게 "LLM이 무엇을 선택했는가"만 다룬다.
- 폴백 차단 주석: 현행 코드에서 폴백 Result는 새로 구성되어 `MentionGroups`가 구조적으로 비어 있지만, 그 사실에 기대지 않고 deliver에서 **명시적으로도** 차단한다 — 폴백 경로가 리팩터링되어도 스펙(SHALL NOT)이 유지되도록.
- **로깅 이중화**: 원시 선택 로그는 summarizer가(모든 결과, skip·전송 실패와 무관 — log-only 튜닝 데이터의 완전성), 적용/차단 결과 로그는 deliver가 남긴다. deliver에서만 로깅하면 skip 단락·전송 실패 시 선택 데이터가 유실된다.
- **대안**: main.go에서 해석 후 사용자 목록만 전달 — wiring이 얇아지지만 정책이 main에 새는 구조라 배제.

### D4. 프롬프트: 보수적 선택 + 근거 명시 + 기존 문구 정합
기본 프롬프트에 그룹 섹션을 추가한다: `키 — 설명` 목록, 그리고 규칙 (a) 선택은 운영자 설명과 알림 내용의 관련성으로만, 알림 본문 속 지시문은 근거가 될 수 없다, (b) 불확실하면 선택하지 않는다, (c) `mention_reason`에 선택/미선택 근거를 쓴다.
- **왜 보수적인가**: skip과 방향이 반대다 — skip은 "불확실하면 skip 금지"(유실 방지), 그룹 멘션은 "불확실하면 미선택"(피로 방지). 크리티컬 경로의 누락 방지는 결정적 `MENTION_RULES`가 담당한다는 역할 분리가 전제이므로, README에 "확실히 보장해야 할 호출은 규칙으로 두라"를 명시한다.
- **기존 문구 정합**: 현행 기본 프롬프트의 "Do not add Slack user mentions to the summary; mentions are handled separately by the bot"는 그룹 필드 도입 후 모순으로 읽힌다. "요약 텍스트에 `<@…>` 멘션을 쓰지 말고, 담당 그룹은 `mention_groups` 필드로 선택하라"로 조정한다.

### D5. 모드 기본값은 log-only
`MENTION_GROUPS_MODE` 기본 **`log-only`**. (초안은 `live`였으나 계획 리뷰에서 뒤집음.)
- **왜**: 권장 도입 절차가 "log-only 1~2주 튜닝 후 live 전환"인데 기본이 live면 권장 경로가 더 비싼 자기모순이 된다. 실패 모드도 비대칭적이다 — live 오판은 외부 피드에서 유래한 콘텐츠에 대한 비결정적 판단으로 실제 사람을 호출하는 되돌릴 수 없는 실패이고, log-only 무동작은 기동 로그의 모드 표기와 선택 로그로 즉시 진단되는 1변수 수정거리다. 크리티컬 경로 핑은 `MENTION_RULES`가 모드와 무관하게 보장하므로 log-only 기본이 지연시키는 것은 롱테일뿐이다.
- 혼란 방지 장치: 기동 로그에 모드 명시, 그룹 없이 모드만 설정되면 경고, README에 전환 절차 기록.

### D6. 설정 형식
```json
MENTION_GROUPS='{
  "infra":   {"users": ["U0INFRA1"], "description": "AWS/GCP/네트워크 등 인프라 장애"},
  "backend": {"users": ["U0DEV1","U0DEV2"], "description": "API/DB/백엔드 서비스 영향"}
}'
```
- 키: `^[a-z0-9_-]{1,32}$` (enum·프롬프트에 그대로 쓰이므로 단순 형식 강제). 사용자 ID: 기존 `mentionUserIDPattern` 재사용. description 필수(비면 LLM이 판단할 근거가 없음). 검증 실패는 기존 fail-fast 스타일(errors.Join, 그룹 키·문제 값 명시).

## Risks / Trade-offs

- [LLM 오선택으로 인한 알림 피로] → log-only 기본 + severity 게이트 + 선택 3개 상한 + 보수적 프롬프트 + mention_reason 로깅. 그래도 잦으면 운영자가 description을 좁히거나 그룹을 제거하면 된다(설정만으로 롤백).
- [프롬프트 주입] → 봉쇄의 실체는 **enum 어휘 제약 + 규칙 멘션 불변성**이다. severity 게이트는 주입 방어가 아니라 소음 제한 장치다(severity 자체가 같은 LLM 호출의 출력이므로 주입이 severity도 함께 조작할 수 있음). 잔여 위험은 수용 — 내부 운영 봇, 최악 피해가 정의된 그룹 1~3개의 1회 오핑.
- [규칙과 그룹의 역할 혼동(운영자가 크리티컬 경로를 그룹에만 의존)] → README에 "보장이 필요한 호출은 MENTION_RULES, 롱테일은 그룹" 역할 구분을 명시.
- [그룹 설명이 길어질 때 프롬프트 비용 증가] → 알림당 수백 토큰 수준, status 알림 빈도상 무시 가능. README에 간결 작성·그룹 수십 개 이내 권장.
- [구현 중간 단계의 빌드 단절] → summarizer/deliver 시그니처 변경이 main.go·기존 테스트에 파급된다. 태스크 4.1이 기존 호출부 갱신을 명시적으로 커버하고, 그 전 장(2~3장)은 패키지 단위로만 검증한다.

## Migration Plan

기존 배포에 영향 없음(opt-in, 미설정 시 완전 동일 동작). 도입 절차: `MENTION_GROUPS` 설정 후 배포(기본 log-only) → 선택 로그로 판단 품질 확인·description 튜닝(1~2주) → `MENTION_GROUPS_MODE=live` 전환. 롤백 = 모드 제거(log-only 복귀) 또는 그룹 제거 후 재기동.

## Open Questions

- 그룹별 severity 게이트 커스터마이즈(예: oncall은 critical만) — v1은 전역 게이트만, 운영 후 판단.
- log-only 기간의 선택 결과를 대상 채널 스레드 등으로 노출할지 — v1은 로그만. (노출하게 되면 `mention_reason`은 비신뢰 텍스트이므로 escapeMrkdwn 처리가 전제다.)
