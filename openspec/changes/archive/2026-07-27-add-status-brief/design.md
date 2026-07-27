# Design: add-status-brief

## Context

빈 저장소에서 시작하는 신규 Go 프로젝트다. 외부 서비스 status 피드가 RSS 앱·Statuspage·Amazon Q Developer 등 여러 알림 앱을 통해 게시되는 Slack 소스 채널을 구독하고, LLM으로 요약·번역해 대상 채널로 재게시하는 상주형 봇을 만든다. 요구사항 원문은 [proposal.md](proposal.md), 동작 정의는 `specs/` 참고.

제약:
- 공개 HTTP 엔드포인트 없이 어디서든(사내 서버, 컨테이너) 실행 가능해야 한다.
- 설정은 전부 환경변수로 주입한다 (12-factor).
- 알림 유실이 노이즈보다 치명적이다 — 실패 시에도 가능하면 원문이라도 전달한다.

## Goals / Non-Goals

**Goals:**
- 소스 채널 수신 → LLM 요약 → 대상 채널 게시의 단일 파이프라인을 안정적으로 상주 실행
- 운영자가 코드 수정 없이 프롬프트(대응 지침)와 멘션 규칙을 바꿀 수 있는 구조
- fail-fast 설정 검증, 시크릿 비노출, 재시도·폴백을 갖춘 운영 품질

**Non-Goals:**
- RSS 피드 직접 폴링 (RSS→Slack 변환은 기존 Slack RSS 앱이 담당한다는 전제)
- 처리 이력의 영속 저장소(DB), 다중 채널 쌍 지원, 웹 UI/슬래시 커맨드
- 메시지 수정(message_changed) 추적 및 요약 업데이트
- 고가용성(다중 인스턴스) — 단일 프로세스 데몬으로 충분

## Decisions

### D1. Slack 연결: Socket Mode (Events API over WebSocket)
`github.com/slack-go/slack`의 `socketmode` 패키지를 사용한다.
- **왜**: 공개 HTTP 엔드포인트·TLS·서명 검증이 불필요해 배포가 단순하다. 상주 봇 1대에 적합.
- **대안**: HTTP Events API — 인프라(리버스 프록시, 공인 도메인)가 필요해 과함. RTM API — deprecated.
- 필요 토큰: App-Level Token(`xapp-`, `connections:write`) + Bot Token(`xoxb-`, scopes: `channels:history`, `groups:history`, `chat:write`).

### D2. LLM: 제공자 추상화 — Anthropic·OpenAI 공식 Go SDK, 스키마 강제 구조화 출력
`internal/summarizer`에 좁은 LLM 클라이언트 인터페이스(입력 텍스트+시스템 프롬프트 → skip/summary/severity)를 두고, `LLM_PROVIDER` 환경변수로 구현을 선택한다:
- `anthropic`(기본): `github.com/anthropics/anthropic-sdk-go`. `report_summary` 툴(input schema: `skip: bool`, `summary: string`, `severity: enum`)을 `tool_choice`로 강제해 구조화 출력을 받는다. 기본 모델 `claude-sonnet-5`.
- `openai`: `github.com/openai/openai-go`. Chat Completions에 동일 스키마의 strict `json_schema`(response_format)를 지정해 구조화 출력을 받는다. 기본 모델 `gpt-5-mini`.

모델은 `LLM_MODEL`, API 키는 `LLM_API_KEY`(없으면 `ANTHROPIC_API_KEY`/`OPENAI_API_KEY` 폴백), 엔드포인트는 `LLM_BASE_URL`(선택 — 프록시·호환 게이트웨이용)로 주입한다. 두 SDK 모두 base URL 오버라이드 옵션을 제공한다.
- **왜 스키마 강제인가**: JSON 텍스트 파싱보다 스키마 이탈이 훨씬 적다. 파싱 실패 재시도 요구(스펙)의 발생 빈도 자체를 낮춘다. ("JSON만 출력" 프롬프트 + 파싱은 마크다운 펜스 등 이탈 케이스 처리가 지저분해 배제.)
- **왜 인터페이스 추상화인가**: 조직마다 쓸 수 있는 LLM 계약이 다르다. 요약이라는 좁은 계약만 노출하면 제공자 교체·추가가 국소 변경으로 끝나고, 테스트 페이크도 같은 인터페이스로 만든다.
- **대안**: OpenAI 호환 엔드포인트 하나로 통일해 openai-go만 사용 — SDK가 하나로 줄지만 Anthropic 네이티브 에러 시맨틱스·기능이 손실되어 배제. 각 공식 SDK를 쓰는 편이 견고하다.

### D3. 시스템 프롬프트 = 내장 기본 + 운영자 추가 지침의 2계층
내장 기본 프롬프트가 역할("status 알림 요약 봇"), 출력 규칙(구조화 필드 의미, `SUMMARY_LANGUAGE` 사용), skip 판단 기준의 골격을 제공하고, 운영자 지침(`SYSTEM_PROMPT` / `SYSTEM_PROMPT_FILE`)을 그 뒤에 덧붙인다.
- **왜**: 운영자가 골격을 매번 다시 쓰지 않고 "AWS 장애엔 런북 링크 첨부", "maintenance 공지 무시" 같은 증분 지침만 쓰면 된다. 운영자 지침이 기본 규칙과 충돌하면 운영자 지침이 우선한다고 기본 프롬프트에 명시한다.
- **대안**: 운영자가 전체 프롬프트를 교체 — 구조화 출력 규칙까지 깨뜨릴 수 있어 위험.

### D4. 멘션은 코드의 결정적(deterministic) 규칙으로, LLM에 위임하지 않음
`MENTION_RULES`(JSON: `[{"pattern": <정규식>, "users": [<Slack user ID>]}]`)를 기동 시 컴파일해 두고, 알림 **원문**에 대해 매치한다. 매치된 사용자들의 합집합을 `<@UID>`로 메시지 상단에 붙인다.
- **왜**: 사람을 호출(페이징)하는 동작은 예측 가능해야 한다. LLM 판단에 맡기면 놓침/오호출을 디버깅할 수 없다. 요약문(번역됨)이 아닌 원문에 매치해야 패턴이 언어에 안정적이다.
- **대안**: 시스템 프롬프트로 LLM이 멘션 대상을 고르게 함 — 유연하지만 비결정적. 추후 확장으로 남겨둠(Open Questions).

### D5. 실패 처리: 재시도 후 원문 폴백, 프로세스는 죽지 않는다
- LLM 호출: 지수 백오프로 최대 3회. 최종 실패 시 "⚠️ 요약 실패" 안내 + 원문을 대상 채널로 그대로 전송 (알림 유실 방지).
- Slack 게시: 429는 `Retry-After` 준수, 그 외 일시 오류는 백오프 재시도 최대 3회. 최종 실패는 내용 포함 로그만 남기고 다음 이벤트 진행.
- 설정 오류만 fail-fast(기동 중단), 런타임 오류는 절대 프로세스를 죽이지 않는다.

### D6. 이벤트 처리: 단일 워커 + 순차 처리, 인메모리 dedup
수신 이벤트를 버퍼드 채널에 넣고 워커 고루틴 1개가 순차 처리한다. 처리한 `(channel, ts)` 키는 크기 제한 있는 인메모리 세트(간단한 ring/LRU)로 기억해 Socket Mode의 at-least-once 재전달을 걸러낸다.
- **왜**: status 알림은 저빈도라 병렬화 불필요. 순차 처리는 게시 순서 보존과 rate limit 관리를 공짜로 준다. 재시작 시 dedup이 초기화되지만, 이벤트 ack 이후 재전달 윈도우는 짧아 실용적으로 충분 — DB는 Non-Goal.

### D7. 프로젝트 구조
```
cmd/status-brief/main.go   # 조립(wiring), 시그널 처리, graceful shutdown
internal/config/              # 환경변수 로딩·검증 (bot-configuration 스펙)
internal/monitor/             # Socket Mode 수신, 필터링, 본문 추출 (channel-monitoring)
internal/summarizer/          # Claude 호출, 프롬프트 구성, 구조화 출력 (alert-summarization)
internal/deliver/             # 메시지 포맷, 멘션, postMessage 재시도 (alert-delivery)
```
- 각 패키지는 인터페이스로 결합해 단위 테스트에서 Slack/LLM을 페이크로 대체한다. Go 표준 `log/slog`로 구조화 로깅.

### D8. 메시지 필터: 서브타입 허용 목록 {(없음), bot_message}
알림 발행 경로가 다양하다 — RSS 앱·incoming webhook은 `bot_message` 서브타입으로, Statuspage·Amazon Q Developer 같은 Slack 앱은 봇 사용자의 **서브타입 없는** 일반 메시지로, 사람이 직접 붙여넣기도 한다. 필터는 서브타입 허용 목록 {(없음), `bot_message`} 방식으로 구현한다.
- **왜**: 이 두 형태가 모든 실제 알림 경로를 커버하면서, `message_changed`/`message_deleted`·`channel_join` 같은 시스템/수정 이벤트를 자동으로 배제한다. 발행 주체별 allowlist(특정 bot_id만 허용)는 새 알림 앱을 붙일 때마다 설정을 고쳐야 해서 제외.
- 자기 자신 제외(루프 방지)는 bot user ID + `bot_id` 비교로 서브타입과 무관하게 별도 적용한다.

## Risks / Trade-offs

- [알림 소스(RSS 앱, Statuspage, webhook)마다 메시지 포맷(text vs attachments/fields vs blocks)이 제각각] → 본문 추출기를 text+attachments(fields 포함)+blocks 전부 훑도록 만들고, 추출 실패 시 건너뛰되 로그를 남겨 포맷을 추가 대응할 수 있게 함.
- [허용 목록 필터라 소스 채널의 사람 잡담도 요약 대상이 됨] → 소스 채널은 알림 전용 채널이라는 운영 전제를 README에 명시. 필요 시 운영자 시스템 프롬프트의 skip 지침("알림이 아닌 대화는 무시")으로 걸러낼 수 있음.
- [LLM이 skip을 잘못 판단해 중요 알림 누락] → 기본 프롬프트에 "확신 없으면 skip하지 말 것"을 명시하고, skip된 알림도 전부 로그에 남겨 사후 검증 가능하게 함.
- [인메모리 dedup은 재시작 시 소실] → 재시작 직후 중복 게시 가능성 소량 존재. status 알림 특성상 중복 1건의 비용이 낮아 수용. (DB 도입은 과잉)
- [소스 채널 == 대상 채널 설정 시 루프 위험] → 자기 자신(bot user ID) 메시지 무시로 차단(스펙에 명시). 기동 시 두 채널이 같으면 경고 로그.
- [LLM 비용/지연] → 저빈도 알림이라 비용 미미. 모델은 `LLM_MODEL`로 다운그레이드 가능.

## Migration Plan

신규 서비스라 마이그레이션 대상은 없다. 배포 절차:
1. Slack 앱 생성 (app manifest 제공 예정: Socket Mode on, 필요 scope 포함) → `xapp-`/`xoxb-` 토큰 발급.
2. 봇을 소스·대상 채널에 초대.
3. 환경변수 설정 후 바이너리(또는 Dockerfile) 실행.
4. 롤백 = 프로세스 중지 (부작용 있는 상태 없음).

## Open Questions

- 멘션 대상 판단을 LLM에도 허용할지 (예: alias 맵 + LLM 선택) — v1은 결정적 규칙만, 운영해 보고 판단.
- 대상 채널 게시물에 스레드로 원문 전체를 달아줄지 — v1은 링크만.
