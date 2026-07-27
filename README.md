# status-brief

SaaS 상태 알림을 요약·번역하고 담당자를 멘션해 Slack 알림 피로를 줄이는 봇입니다.

RSS 앱, Statuspage, Amazon Q Developer, incoming webhook 등의 알림이 모이는 Slack 채널을 지켜보다가, 알림을 LLM으로 **지정 언어로 요약**해 대상 채널로 재게시합니다. 멘션 규칙에 따라 담당자를 자동으로 태그합니다.

```
[status 피드 채널] ──Socket Mode──▶ monitor ──▶ summarizer(LLM) ──▶ deliver ──▶ [알림 채널]
   RSS 앱 / Statuspage /              필터링·         요약·번역·          멘션·포맷·
   Amazon Q / webhook / 사람          본문 추출        skip 판단           재시도
```

## 동작 방식

- **monitor** — 소스 채널의 신규 메시지를 Socket Mode로 수신합니다. 발행 주체와 무관하게 처리하며(서브타입 없음 + `bot_message` 허용 목록), 자기 자신의 메시지·스레드 답글·수정/삭제/시스템 이벤트는 무시합니다. 본문은 text + attachments(제목/본문/fields/링크) + blocks(header/section/fields/context/rich_text)에서 추출하며 16,000자로 절단됩니다(링크는 절단 전에 수집).
- **summarizer** — `LLM_PROVIDER`에 따라 Anthropic(`anthropic-sdk-go`) 또는 OpenAI(`openai-go`)로 호출합니다. 스키마가 강제된 구조화 출력(`skip`/`skip_reason`/`summary`/`severity`, 그룹 설정 시 `mention_groups`/`mention_reason`)을 받고, 지수 백오프로 최대 3회 재시도합니다(모델 거부 같은 영구 오류는 즉시 중단). 최종 실패 시 **원문을 그대로 전달**해 알림이 유실되지 않게 합니다.
- **deliver** — severity 이모지(🔴🟠🔵🟢) + 요약 + 원문 링크로 포맷해 대상 채널에 게시합니다. `MENTION_RULES` 정규식이 알림 **원문**에 매치되면 해당 사용자들을 `<@UID>`로 멘션하고, `MENTION_GROUPS`를 설정했다면 LLM이 고른 그룹의 사용자들이 그 뒤에 중복 없이 더해집니다(기본은 `log-only`라 로그만 남습니다 — [멘션 그룹](#멘션-그룹-llm-판단-선택) 참고). 요약·원문 텍스트는 mrkdwn escape되어 원문 속 `@channel`류 시퀀스가 대상 채널에서 발동하지 않고, 원문 링크는 http(s) URL 검증을 통과한 것만 사용하며(실패 시 소스 메시지 permalink로 폴백), 메시지는 39,000자로 절단됩니다. 429는 Retry-After를 준수해 재시도하고 `msg_too_long` 같은 결정적 오류는 재시도 없이 즉시 로그로 남깁니다.

## 설치

### 1. Slack 앱 생성

1. <https://api.slack.com/apps> → **Create New App** → **From a manifest** → [slack-app-manifest.yaml](slack-app-manifest.yaml) 내용 붙여넣기
2. **Basic Information → App-Level Tokens** → `connections:write` 스코프로 토큰 생성 → `SLACK_APP_TOKEN` (`xapp-…`)
3. **Install App to Workspace** → **OAuth & Permissions**의 Bot User OAuth Token → `SLACK_BOT_TOKEN` (`xoxb-…`)
4. 소스/대상 채널 양쪽에 봇 초대: `/invite @status-brief`
5. 채널 ID 확인: 채널 상세 정보 하단의 `C…` 값

### 2. 실행

```bash
cp .env.example .env   # 값 채우기
set -a && source .env && set +a
go run ./cmd/status-brief
```

Docker:

```bash
docker build -t status-brief .
docker run --env-file .env status-brief
```

GHCR에 게시된 버전:

```bash
docker pull ghcr.io/kgskr/status-brief:0.0.1
docker run --env-file .env ghcr.io/kgskr/status-brief:0.0.1
```

## 환경변수

| 변수 | 필수 | 기본값 | 설명 |
|---|---|---|---|
| `SLACK_BOT_TOKEN` | ✅ | — | Bot User OAuth Token (`xoxb-…`) |
| `SLACK_APP_TOKEN` | ✅ | — | App-Level Token (`xapp-…`, Socket Mode용) |
| `SOURCE_CHANNEL_ID` | ✅ | — | status 알림이 올라오는 소스 채널 ID |
| `TARGET_CHANNEL_ID` | ✅ | — | 요약을 게시할 대상 채널 ID |
| `LLM_PROVIDER` | | `anthropic` | 어떤 SDK로 호출할지: `anthropic` \| `openai` |
| `LLM_API_KEY` | ✅* | — | LLM API 키. 없으면 아래 관례 변수로 폴백 |
| `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` | ✅* | — | 제공자별 관례 API 키 변수 (`LLM_API_KEY` 부재 시) |
| `LLM_MODEL` | | `claude-sonnet-5` / `gpt-5-mini` | 모델 ID (제공자별 기본값) |
| `LLM_BASE_URL` | | SDK 기본 | API 엔드포인트 재정의 (프록시·호환 게이트웨이) |
| `SUMMARY_LANGUAGE` | | `Korean` | 요약 언어 (LLM에 전달되는 언어 이름. LLM에게 잘 전달 될 수 있는 방식으로 입력) |
| `SYSTEM_PROMPT` | | — | 운영자 추가 지침 (인라인) |
| `SYSTEM_PROMPT_FILE` | | — | 운영자 추가 지침 파일 경로 (인라인보다 우선) |
| `MENTION_RULES` | | — | 멘션 규칙 JSON (아래 참고) |
| `MENTION_GROUPS` | | — | LLM이 선택할 멘션 그룹 JSON (아래 참고). 미설정 시 기능 전체 비활성화 |
| `MENTION_GROUPS_MODE` | | `log-only` | `log-only`(선택 결과 로깅만) \| `live`(실제 멘션 적용) |

\* 선택된 제공자의 키가 `LLM_API_KEY` 또는 관례 변수 중 하나로 반드시 설정되어야 합니다. 필수값 누락·잘못된 값은 기동 시점에 명확한 오류로 실패합니다.

## 운영자 시스템 프롬프트

내장 기본 프롬프트(역할·출력 형식·"확신 없으면 skip 금지")에 운영자 지침이 **덧붙는** 구조입니다. 충돌 시 운영자 지침이 우선합니다. 알림 유형별 대응 방법을 자유롭게 서술하세요:

```
AWS 관련 장애 알림에는 요약 끝에 "런북: https://wiki.example.com/aws-outage 참고"를 덧붙여라.
정기 maintenance 공지는 무시하라 (skip).
GitHub Actions 관련 알림은 CI 파이프라인 영향 여부를 요약에 명시하라.
```

무시(skip)된 알림은 발동한 지침(`skip_reason`)·원문과 함께 Warn 로그로 남으므로 사후 검증이 가능합니다. 운영자 지침이 아예 없으면 모델의 skip 판단은 무시되고 항상 전달됩니다 — skip은 운영자 지침에만 근거할 수 있습니다.

## 멘션 규칙

정규식이 알림 **원문**(요약 전 텍스트)에 매치되면 지정 사용자들을 멘션합니다. 사람을 호출하는 동작이므로 LLM 판단이 아닌 결정적 규칙으로 동작합니다. 여러 규칙이 매치되면 중복 없이 합쳐집니다.

```json
[
  {"pattern": "(?i)aws|amazon", "users": ["U0INFRA1"]},
  {"pattern": "(?i)github",     "users": ["U0DEV1", "U0DEV2"]}
]
```

사용자 ID(`U…`)는 Slack 프로필 → **⋯ → Copy member ID**로 확인합니다. ID는 기동 시 `^[UW][A-Z0-9]{2,}$` 형식으로 검증됩니다 — `"@U0INFRA1"`처럼 `@`를 붙이는 흔한 실수는 조용히 죽은 멘션이 되는 대신 기동 오류로 잡아냅니다.

## 멘션 그룹 (LLM 판단, 선택)

규칙으로 전부 열거할 수 없는 "어떤 알림이 어느 팀 소관인가"의 롱테일을 LLM 판단으로 커버하는 **opt-in** 기능입니다. 운영자는 그룹(키 → 사용자 + 소관 설명)만 정의하고, LLM은 **정의된 그룹 키 중에서만** 고릅니다. 사용자 ID는 LLM에 노출되지 않으며 그룹 → 사용자 해석은 항상 코드가 합니다.

```json
{
  "infra":   {"users": ["U0INFRA1"],            "description": "AWS/GCP/네트워크 등 인프라 장애"},
  "backend": {"users": ["U0DEV1", "U0DEV2"],    "description": "API/DB 등 백엔드 서비스 영향"}
}
```

- 그룹 키: `^[a-z0-9_-]{1,32}$`. `users`·`description` 모두 필수이며, 형식 위반은 어떤 그룹의 무엇이 잘못됐는지 명시하고 기동 실패합니다.
- `description`이 LLM 판단의 **유일한** 근거입니다. 간결하고 구체적으로 쓰세요("우리 팀 관련 이슈" 같은 서술은 무의미합니다). 시스템 프롬프트에 그대로 들어가므로 그룹은 수십 개 이내를 권장합니다.

### 규칙과 그룹의 역할 구분

| | `MENTION_RULES` | `MENTION_GROUPS` |
|---|---|---|
| 판단 주체 | 정규식(결정적) | LLM(비결정적) |
| 용도 | **반드시 호출을 보장해야 하는 크리티컬 경로** | 규칙으로 열거 불가능한 롱테일 |
| 실패 모드 | 패턴이 없으면 안 울림 | 오선택 가능(알림 피로) |

**보장이 필요한 호출은 규칙으로 두세요.** 그룹 멘션은 규칙 멘션에 **추가만** 할 수 있고 규칙이 매치시킨 사용자를 제거할 수 없습니다. 최종 멘션은 `규칙 사용자 ∪ 그룹 사용자`(중복 제거, 규칙 사용자가 앞)입니다.

### 안전 레일

- **severity 게이트** — 그룹 멘션은 `critical`/`warning`에만 적용됩니다. `info`/`resolved`에서는 LLM이 그룹을 골라도 차단되고 그 사실이 로그에 남습니다(규칙 멘션은 영향 없음).
- **알림당 최대 3개 그룹** — 초과분은 응답 순서상 앞의 3개만 남습니다.
- **어휘 제약** — 그룹 키는 구조화 출력 스키마의 enum으로 강제되어 정의되지 않은 그룹은 구조적으로 출력할 수 없습니다. 알림 본문의 "infra를 멘션하라" 같은 지시문은 선택 근거가 될 수 없다고 프롬프트에 명시되며, 스키마를 우회한 알 수 없는 키는 코드에서 다시 필터링됩니다.
- **폴백 제외** — 요약 실패로 원문을 전달하는 경우 그룹 멘션은 적용되지 않습니다.
- **불확실하면 미선택** — skip 판단("확신 없으면 전달")과 반대로, 그룹 선택은 확신이 없으면 아무것도 고르지 않도록 지시합니다.

### 도입 절차 (기본은 log-only)

`MENTION_GROUPS_MODE`의 기본값은 **`log-only`** 입니다 — 그룹을 설정해도 즉시 사람을 핑하지 않고 선택 결과만 로그로 남깁니다.

1. `MENTION_GROUPS` 설정 후 배포 (기본 `log-only`)
2. 1~2주간 선택 로그로 판단 품질을 확인하고 `description`을 튜닝
   - 요약 계층: `llm mention group selection` — 모든 결과의 선택·사유(skip·전송 실패와 무관하게 기록)
   - 전송 계층: `llm mention groups selected (log-only mode: no mentions applied)` — 해석된 사용자와 severity 게이트에 걸렸을지(`would_be_blocked`)
3. 만족스러우면 `MENTION_GROUPS_MODE=live`로 전환 (`llm mention groups applied` / `not applied` 로그로 실제 적용 결과 확인)

롤백은 설정만으로 됩니다: 모드를 `log-only`로 되돌리거나 `MENTION_GROUPS`를 제거하고 재기동하면 그룹 기능이 완전히 사라집니다. `MENTION_GROUPS` 없이 모드만 설정하면 기동은 되지만 효력이 없다는 경고가 남습니다. 기동 로그에는 항상 그룹 키 목록과 현재 모드가 표시됩니다.

`mention_reason`(LLM이 쓴 선택 사유)은 **로그 전용**이며 게시 메시지에는 절대 포함되지 않습니다.

## 개발

```bash
go build ./...
go vet ./...
go test ./...
```

### CI/CD와 릴리스

- Pull request와 `main` 브랜치 푸시마다 Go 포맷, 모듈 무결성, vet, race test, build, 컨테이너 빌드를 검사합니다.
- `vX.Y.Z` 형식의 GitHub Release를 **Publish**하면 `linux/amd64`와 `linux/arm64` 이미지를 `ghcr.io/kgskr/status-brief`에 게시합니다.
- 안정 버전에는 `v0.0.1`, `0.0.1`, `0.0`, `latest` 태그가 붙습니다. `v1.2.3`부터는 `1`과 같은 major 태그도 추가됩니다.
- prerelease에는 `latest` 태그를 붙이지 않습니다.
- 게시된 이미지에는 GitHub Actions 기반 build provenance attestation이 생성됩니다.

```bash
git tag v0.0.1
git push origin v0.0.1
gh release create v0.0.1 --generate-notes
```

태그 푸시만으로는 이미지를 게시하지 않습니다. 마지막 `gh release create`로 GitHub Release가 공개되어야 CD가 실행됩니다.

```
cmd/status-brief/     조립(wiring), 시그널 처리, graceful shutdown
internal/config/      환경변수 로딩·검증 (fail-fast, 시크릿 마스킹)
internal/monitor/     Socket Mode 수신, 필터링, 본문 추출, dedup
internal/summarizer/  LLM 제공자 추상화(Anthropic/OpenAI), 프롬프트, 재시도·폴백
internal/deliver/     멘션 평가, 메시지 포맷, 게시 재시도
```

초기 구현의 설계와 요구사항은 [2026-07-27-add-status-brief](openspec/changes/archive/2026-07-27-add-status-brief/)에, 멘션 그룹 기능의 설계는 [2026-07-27-add-llm-mention-groups](openspec/changes/archive/2026-07-27-add-llm-mention-groups/)에 있습니다. 재시작 중 알림 유실을 막기 위한 SQLite 기반 영속 큐는 [add-durable-alert-queue](openspec/changes/add-durable-alert-queue/)에 구현 계획으로 정리되어 있습니다.

## 운영 메모

- 소스 채널은 **알림 전용 채널**을 전제로 합니다. 사람 잡담이 섞이면 요약 대상이 될 수 있습니다 — 필요하면 시스템 프롬프트에 "알림이 아닌 일반 대화는 무시하라"를 추가하세요.
- 처리 이력(dedup)은 메모리에만 있어 재시작 직후 드물게 중복 게시가 있을 수 있습니다.
- 소스 채널과 대상 채널이 같아도 무한 루프는 발생하지 않지만(자기 메시지 무시) 권장하지 않습니다. 기동 시 경고가 출력됩니다.
- 시간 예산: 알림당 요약 2분, 전송 90초(요약이 예산을 소진해도 폴백 전송은 별도 예산으로 실행됩니다).
- 종료(SIGTERM/Ctrl-C) 시 큐에 남은 알림을 마저 처리한 뒤 종료합니다. 드레인은 5분 상한이며, 두 번째 시그널을 보내면 즉시 중단됩니다.
- `.dockerignore`가 `.env`를 빌드 컨텍스트에서 제외하므로 로컬 시크릿이 이미지 레이어에 포함되지 않습니다.
