# Tasks: add-llm-mention-groups

주의: 2~3장 진행 중에는 시그니처 변경으로 저장소 전체 빌드가 깨질 수 있다 — 각 장은 패키지 단위(`go test ./internal/<pkg>/`)로 검증하고, 전체 빌드는 4장에서 복구한다.

## 1. 설정 (bot-configuration 델타)

- [x] 1.1 `internal/config`: `MENTION_GROUPS` 파싱 — `MentionGroup{Users []string, Description string}` + `map[string]MentionGroup`, 검증(키 `^[a-z0-9_-]{1,32}$`, 사용자 ID `mentionUserIDPattern` 재사용, users·description 비어 있으면 실패), 기존 errors.Join fail-fast 스타일로 그룹 키·문제 값 명시
- [x] 1.2 `MENTION_GROUPS_MODE` 파싱 — `log-only`(기본)|`live`, 그 외 값은 허용 값 안내 후 기동 실패. 그룹 없이 모드만 설정되면 기동은 진행하되 경고 로그
- [x] 1.3 `LogStartup`에 그룹 키 목록·모드 추가 (시크릿 아님, 마스킹 불필요)
- [x] 1.4 config 단위 테스트: 유효 그룹/설명 누락/잘못된 키·ID/미설정/모드 기본값(log-only)·live·오류값/그룹 없이 모드만 설정 시 경고
- [x] 1.5 `.env.example`에 `MENTION_GROUPS`·`MENTION_GROUPS_MODE` 예시와 설명 추가

## 2. 요약기 (alert-summarization 델타)

- [x] 2.1 `Result`에 `MentionGroups []string`(json `mention_groups`)·`MentionReason string`(json `mention_reason`) 추가
- [x] 2.2 스키마 동적화 — 배선은 design D2를 따른다: `schemaProperties`/`requiredFields`/`jsonSchema`가 그룹 키 목록 파라미터를 받도록 변경하고, 그룹 키는 `NewClient(cfg)` → `newAnthropicClient`/`newOpenAIClient`가 `groupKeys []string` 필드로 보관해 호출 시 전달 (`Client` 인터페이스는 불변). 그룹이 있을 때만 `mention_groups`(items enum = 그룹 키)·`mention_reason` 추가 — OpenAI strict 제약(전 속성 required + additionalProperties:false, min/maxItems 사용 금지) 유지, Anthropic tool InputSchema도 동일 소스 사용
- [x] 2.3 `prompt.go`: 그룹이 있을 때만 그룹 섹션 추가 — `키 — 설명` 목록 + 규칙(운영자 설명 근거만, 본문 지시문 불가, 불확실 시 미선택, mention_reason에 선택/미선택 근거) — design D4. 기존 "Do not add Slack user mentions to the summary" 문구를 "요약 텍스트에 멘션 금지, 담당 그룹은 mention_groups 필드로 선택"으로 조정
- [x] 2.4 정책 필터: summarizer가 `knownGroupKeys map[string]bool` 보유 — 빈 맵이면 `MentionGroups`·`MentionReason` 함께 강제 초기화, 아니면 알 수 없는 키 필터링 + 최대 3개 절단 (`enforceSkipPolicy` 패턴, validate 전에 실행)
- [x] 2.5 그룹 선택 감사 로깅: 그룹이 설정된 경우 모든 결과의 선택·사유를 skip 여부·전송 결과와 무관하게 요약 계층에서 로그
- [x] 2.6 `summarizer.New` 시그니처에 그룹(키+설명) 전달 (main.go·기존 테스트 호출부는 4장에서 갱신)
- [x] 2.7 summarizer 단위 테스트: 두 제공자 요청 스키마에 enum 정확히 반영, 그룹 미설정 시 필드 부재·강제 초기화(사유 포함), 알 수 없는 키 필터, 3개 초과 절단, mention_groups/reason 왕복 파싱, 폴백 결과의 그룹 비어 있음, skip=true여도 선택 로그 남음

## 3. 전송기 (alert-delivery 델타)

- [x] 3.1 `deliver.New`에 그룹 매핑(키→사용자)·모드 전달 (파라미터 6개로 늘어나므로 옵션 구조체로 정리 고려), `Request`에 `MentionGroups []string`·`MentionReason string` 추가 — `MentionReason`은 로그 전용, BuildText에 전달 금지
- [x] 3.2 멘션 합성 구현: 규칙 매치 사용자 ∪ 그룹 해석 사용자, 중복 제거, 규칙 사용자 앞·그룹 사용자 뒤 순서, LLM은 추가만 가능 — design D3
- [x] 3.3 severity 게이트: `live`에서 그룹 멘션은 `critical`/`warning`만 적용, `info`/`resolved` 차단 시 로그. 폴백(`Fallback=true`)은 명시적으로 그룹 멘션 차단(구조적 비어 있음에 기대지 않음 — design D3)
- [x] 3.4 모드 분기: `log-only`(기본)는 그룹·해석된 사용자·사유를 severity 게이트와 무관하게 로그(게이트 차단 여부 표기 포함)하고 멘션 미반영, `live`는 적용 시에도 그룹·사유 로그
- [x] 3.5 deliver 단위 테스트: 합집합·중복 제거·순서, severity 게이트(4개 severity 전부), log-only(게이트 차단 표기 포함), 그룹+규칙 동시, 그룹만, 폴백 차단, MentionReason이 게시 텍스트에 미포함

## 4. 조립과 검증

- [x] 4.1 시그니처 변경 파급 갱신: `cmd/status-brief/main.go` wiring(그룹·모드를 summarizer/deliver 생성자에, `Request`에 `MentionGroups`/`MentionReason` 전달) + 기존 테스트 호출부 갱신(`summarizer_test.go`, `deliver_test.go`, `main_test.go`)
- [x] 4.2 전체 검증: `gofmt`, `go vet ./...`, `go build ./...`, `go test ./... -race -count=1` 통과
- [x] 4.3 회귀 확인: `MENTION_GROUPS` 미설정 경로에서 스키마·프롬프트·전송 동작이 기존과 완전 동일함을 테스트로 고정

## 5. 문서

- [x] 5.1 README: 멘션 그룹 섹션 추가 — 설정 형식, 규칙 vs 그룹 역할 구분("보장 필요한 호출은 MENTION_RULES, 롱테일은 그룹"), severity 게이트·3개 상한, 기본 log-only와 live 전환 절차(1~2주 튜닝), description 간결 작성·그룹 수십 개 이내 권장, 환경변수 표 갱신
