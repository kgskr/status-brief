# Tasks: add-status-brief

## 1. 프로젝트 셋업

- [x] 1.1 Go 모듈 초기화 (`go mod init`, Go 1.22+) 및 design.md D7 구조로 디렉터리 골격 생성 (`cmd/status-brief`, `internal/{config,monitor,summarizer,deliver}`)
- [x] 1.2 의존성 추가: `github.com/slack-go/slack`, `github.com/anthropics/anthropic-sdk-go`, `github.com/openai/openai-go`
- [x] 1.3 `.gitignore`, `.env.example`(모든 환경변수와 설명 포함) 작성

## 2. 설정 로딩 (bot-configuration 스펙)

- [x] 2.1 `internal/config`: 환경변수 로딩 구조체와 필수값 검증 구현 — 누락 변수명을 명시하고 비정상 종료 (`SLACK_BOT_TOKEN`, `SLACK_APP_TOKEN`, `SOURCE_CHANNEL_ID`, `TARGET_CHANNEL_ID`)
- [x] 2.2 LLM 설정 로딩·검증: `LLM_PROVIDER`(`anthropic`|`openai`, 기본 `anthropic`, 그 외 값은 허용 값 안내 후 기동 실패), API 키 해석(`LLM_API_KEY` 우선 → `ANTHROPIC_API_KEY`/`OPENAI_API_KEY` 폴백, 둘 다 없으면 기동 실패), `LLM_MODEL` 제공자별 기본값(`claude-sonnet-5`/`gpt-5-mini`), `LLM_BASE_URL`(선택)
- [x] 2.3 선택 변수 기본값 처리: `SUMMARY_LANGUAGE`(기본 `Korean`)
- [x] 2.4 시스템 프롬프트 로딩: `SYSTEM_PROMPT_FILE`(파일, 우선) / `SYSTEM_PROMPT`(인라인) — 파일 읽기 실패 시 기동 실패
- [x] 2.5 `MENTION_RULES` JSON 파싱 및 정규식 사전 컴파일 — 오류 시 어떤 규칙이 잘못됐는지 출력하고 기동 실패
- [x] 2.6 기동 시 설정 요약 로그(시크릿 마스킹) 및 소스==대상 채널일 때 경고 로그
- [x] 2.7 config 단위 테스트: 누락/기본값/LLM 제공자·키 해석/프롬프트 파일/잘못된 규칙/마스킹 케이스

## 3. 요약기 (alert-summarization 스펙)

- [x] 3.1 `internal/summarizer`: 결과 타입(`skip`, `summary`, `severity`) 정의 및 LLM 클라이언트 인터페이스 설계, `LLM_PROVIDER`에 따른 구현 선택 팩토리 (테스트용 페이크 대체 가능하게)
- [x] 3.2 내장 기본 시스템 프롬프트 작성(역할·대상 언어·skip 기준·"확신 없으면 skip 금지") + 운영자 추가 지침 결합 로직
- [x] 3.3 Anthropic 구현: `anthropic-sdk-go`, `report_summary` 툴을 `tool_choice`로 강제해 구조화 출력 수신, `LLM_MODEL`·`LLM_BASE_URL` 반영
- [x] 3.4 OpenAI 구현: `openai-go`, 동일 스키마의 strict `json_schema`(response_format)로 구조화 출력 수신, `LLM_MODEL`·`LLM_BASE_URL` 반영
- [x] 3.5 지수 백오프 재시도(최대 3회) 및 파싱 실패 시 재시도 구현 (제공자 공통)
- [x] 3.6 최종 실패 시 폴백 결과 반환("요약 실패" 표시 + 원문 유지) — 호출부에서 원문 전송에 사용
- [x] 3.7 summarizer 단위 테스트: 프롬프트 결합, 두 제공자 구현의 구조화 출력 처리, 재시도/폴백 (HTTP 목 또는 인터페이스 페이크)

## 4. 전송기 (alert-delivery 스펙)

- [x] 4.1 `internal/deliver`: 멘션 규칙 평가 구현 — 원문에 정규식 매치, 매치 사용자 합집합·중복 제거, `<@UID>` 포맷
- [x] 4.2 메시지 포맷터 구현: severity 이모지(🔴🟠🔵🟢) + 멘션 + 요약 본문 + 원문 링크
- [x] 4.3 `chat.postMessage` 전송 구현: 429 `Retry-After` 준수, 일시 오류 지수 백오프 최대 3회, 최종 실패 시 내용 포함 로그 후 계속 진행
- [x] 4.4 deliver 단위 테스트: 멘션 매치/미매치/다중 규칙 중복 제거, 포맷, 재시도 로직

## 5. 채널 모니터 (channel-monitoring 스펙)

- [x] 5.1 `internal/monitor`: Socket Mode 클라이언트 연결, 이벤트 ack, 자동 재연결 로깅 구현
- [x] 5.2 메시지 필터 구현: 서브타입 허용 목록 {(없음), `bot_message`} 방식(design D8) — 사용자·Statuspage 등 앱·RSS/webhook 게시물 처리, 소스 채널 외/자기 자신(bot user ID·bot_id)/스레드 답글/시스템·수정·삭제 서브타입 무시
- [x] 5.3 본문 추출기 구현: text + attachments(pretext/title/text/fields/title_link/fallback) + blocks(header/section 텍스트·section fields/context/rich_text) 텍스트 통합, 빈 결과는 건너뛰고 로그
- [x] 5.4 인메모리 dedup(크기 제한 세트, `(channel, ts)` 키) 구현
- [x] 5.5 monitor 단위 테스트: 필터링 케이스 전체(서브타입 없는 앱 메시지 포함), 본문 추출(RSS attachments 형태·Statuspage fields/blocks 형태·Amazon Q Developer section fields 형태 포함), dedup

## 6. 조립과 실행

- [x] 6.1 `cmd/status-brief/main.go`: config → monitor → summarizer → deliver 파이프라인 조립, 버퍼드 채널 + 단일 워커 순차 처리
- [x] 6.2 `skip=true` 처리(전송 생략 + 사유 로그), LLM 폴백 시 원문 전송 연결
- [x] 6.3 graceful shutdown(SIGINT/SIGTERM: 워커 드레인 후 종료) 및 `log/slog` 구조화 로깅 정리
- [x] 6.4 빌드/정적 검사 통과 확인: `go build ./...`, `go vet ./...`, `go test ./...`

## 7. 운영 준비

- [x] 7.1 Slack app manifest 작성 (Socket Mode, scopes: `channels:history`, `groups:history`, `chat:write`; app-level token `connections:write` 안내)
- [x] 7.2 Dockerfile(멀티스테이지, distroless/alpine) 작성 및 컨테이너 빌드 확인 (참고: 이 머신에 Docker 미설치로 컨테이너 빌드 자체는 미검증 — 내부에서 실행되는 `go build`는 로컬 검증됨)
- [x] 7.3 README 작성: 아키텍처 개요, Slack 앱 설치 절차, 전체 환경변수 표, 시스템 프롬프트·멘션 규칙 예시, 실행 방법
