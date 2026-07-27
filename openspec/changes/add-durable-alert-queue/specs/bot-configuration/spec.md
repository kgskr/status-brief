## ADDED Requirements

### Requirement: SQLite 저장소 초기화 검증
봇은 Slack 또는 LLM 네트워크 연결 전에 `DATABASE_PATH`의 부모 디렉터리와 SQLite 파일을 최소 권한으로 생성·열고, 스키마 마이그레이션과 무결성 검사를 완료하여야 한다(SHALL). 부모 디렉터리를 만들 수 없거나 DB가 쓰기 불가능하거나 지원되지 않는 스키마이면 어떤 검증이 실패했는지 명시하고 0이 아닌 코드로 종료하여야 한다(SHALL).

#### Scenario: 새 DB 초기화
- **WHEN** `DATABASE_PATH`의 부모 디렉터리와 DB가 아직 존재하지 않지만 생성 가능한 경로이면
- **THEN** 봇은 최소 권한으로 디렉터리와 DB를 만들고 최신 스키마로 초기화한 뒤 기동한다

#### Scenario: DB 경로 쓰기 불가
- **WHEN** `DATABASE_PATH`가 읽기 전용 경로이거나 부모 디렉터리를 생성할 권한이 없으면
- **THEN** 봇은 Slack에 연결하지 않고 DB 경로와 실패 원인을 명시하여 0이 아닌 코드로 종료한다

#### Scenario: 손상된 DB
- **WHEN** SQLite 무결성 검사에 실패하면
- **THEN** 봇은 DB를 자동 덮어쓰지 않고 명확한 오류로 기동 실패한다

## MODIFIED Requirements

### Requirement: 환경변수 기반 설정 로딩과 필수값 검증
봇은 모든 런타임 설정을 환경변수에서 로딩하여야 한다(SHALL). 다음 필수 변수 중 하나라도 없으면 어떤 변수가 누락되었는지 명시하는 오류를 출력하고 0이 아닌 종료 코드로 즉시 종료하여야 한다(SHALL): `SLACK_BOT_TOKEN`, `SLACK_APP_TOKEN`, `SOURCE_CHANNEL_ID`, `TARGET_CHANNEL_ID`, `DATABASE_PATH`. LLM API 키의 필수 여부는 "LLM 제공자·모델·API 설정" 요구사항의 해석 규칙을 따른다.

#### Scenario: Slack 필수 변수 누락
- **WHEN** `SLACK_APP_TOKEN` 없이 봇을 기동하면
- **THEN** 봇은 `SLACK_APP_TOKEN`이 누락되었다는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: DB 경로 누락
- **WHEN** `DATABASE_PATH` 없이 봇을 기동하면
- **THEN** 봇은 영속 저장 경로가 누락되었다는 오류를 출력하고 0이 아닌 코드로 종료한다

#### Scenario: 모든 필수 환경변수 존재
- **WHEN** 모든 필수 환경변수가 설정된 상태로 기동하면
- **THEN** 봇은 SQLite 초기화·복구를 완료한 뒤 Socket Mode 연결을 시작한다

### Requirement: 선택 설정과 기본값
봇은 다음 선택 환경변수를 지원하고, 미설정 시 기본값을 사용하여야 한다(SHALL):
- `SUMMARY_LANGUAGE`: 기본 `Korean`
- `ALERT_RETENTION`: 종료 상태 레코드 보존 기간인 양의 Go duration, 기본 `168h`
- `DELIVERY_RETRY_MAX_ATTEMPTS`: durable delivery cycle 최대 횟수인 양의 정수, 기본 `10`
- `DELIVERY_RETRY_INITIAL_BACKOFF`: durable retry 최초 간격인 양의 Go duration, 기본 `1m`
- `DELIVERY_RETRY_MAX_BACKOFF`: durable retry 간격 상한인 양의 Go duration, 기본 `1h`

`DELIVERY_RETRY_MAX_BACKOFF`은 `DELIVERY_RETRY_INITIAL_BACKOFF` 이상이어야 한다(SHALL). 잘못된 형식·0·음수·상호 모순 값은 변수명과 허용 조건을 안내하고 기동 실패하여야 한다(SHALL). LLM 관련 선택 변수(`LLM_PROVIDER`, `LLM_MODEL`, `LLM_BASE_URL`)는 "LLM 제공자·모델·API 설정" 요구사항을 따른다.

#### Scenario: durable queue 선택 변수 미설정
- **WHEN** durable queue 관련 선택 변수를 설정하지 않고 기동하면
- **THEN** 봇은 보존 기간 `168h`, 최대 durable 시도 `10`, 최초 백오프 `1m`, 최대 백오프 `1h`를 사용한다

#### Scenario: 잘못된 보존 기간
- **WHEN** `ALERT_RETENTION=0` 또는 파싱할 수 없는 값으로 기동하면
- **THEN** 봇은 `ALERT_RETENTION`이 양의 Go duration이어야 함을 안내하고 0이 아닌 코드로 종료한다

#### Scenario: 모순된 백오프 설정
- **WHEN** `DELIVERY_RETRY_INITIAL_BACKOFF=2h`이고 `DELIVERY_RETRY_MAX_BACKOFF=1h`이면
- **THEN** 봇은 최대 백오프가 최초 백오프 이상이어야 함을 안내하고 0이 아닌 코드로 종료한다
