# 에이전트 콘텐츠가 연결되는 방식

[English](agent-architecture.md) · [문서 목록](README.ko.md)

[스킬 하나를 두 클라이언트에 연결](agent.ko.md)하면 dk는 연결을 두 건으로 기록한다.
Codex만 선택해 갱신하면 Claude Code의 복사본은 그대로 남는다.
예를 들어 [dk 스킬](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.ko.md)의
새 버전을 한 클라이언트에서 먼저 써 볼 수 있다.

[dk 본체](../internal/environment/resource_manager.go)는 각 연결이 관리하는 위치를 기록한다.
[agent 어댑터](https://github.com/dokix2/dk-plugins/tree/main/plugins/agent/internal)는
클라이언트별 형식에 맞춰 스킬, 훅과 MCP 설정을 읽고 수정한다.

## 커밋 하나가 대상에 적용되기까지

1. dk가 콘텐츠 원본과 지정한 하위 디렉터리를 확인한다. Git 원본이면 한 커밋의 일반 파일만 가져온다. 미커밋 파일은 스냅샷에서 제외한다. 한 요청에서는 원본 조회에 실패했을 때도 그 결과를 재사용한다.
2. 어댑터가 설치 후보 또는 대상별 정의를 반환한다. [확장한 `brief` 예제](dependencies/skill.json)는 `1.4.0`에서 위키와 선택 항목인 달력을 추가했다. [Codex용 정의](dependencies/brief.json)와 비교해 본다. 본체는 제공자와 선택을 검증한다. 세부 데이터는 어댑터만 해석한다.
3. `agent`와 `skill.brief.codex`처럼 관리자와 키의 조합마다 소유자는 하나다. 서로 다른 키가 같은 위치를 사용할 수 없다. 본체가 대상 전체의 활성 연결과 처리 중인 변경을 확인한다.
4. `content_sha256`은 매니페스트와 참고 자료를 포함한 배포 항목 전체를 나타낸다. 각 대상에는 변환 후 예상 내용과 위치, 설치한 부분의 식별값이 있다. 버전이 같다면 내용과 요구 조건이 같아야 하며 같은 대상에 기록하는 형식도 임의로 바꿀 수 없다. 선택 의존성은 별도로 변경할 수 있다.
5. dk가 기록하기 직전에 계획을 다시 만든다. 커밋이나 사용하는 쪽이 바뀌면 승인이 무효가 될 수 있다. 관리자는 교체하거나 삭제할 부분을 다시 확인한다. 관련 없는 설정은 보존하고 위치 변경, 알 수 없는 형식과 로컬 편집은 원인을 조사한다.

원본 별칭은 검색에 쓰인다. 별칭을 지워도 설치된 연결의 관리 기록은 유지된다.
새 버전이 공개돼도 이전 버전으로 되돌리거나 출처를 바꾸거나 다른 클라이언트를 자동으로 추가하지 않는다.

## 클라이언트별 관리 범위

아래는 어댑터가 기본으로 기록하는 위치다. 클라이언트의 설정 디렉터리를 바꿨다면 실제 계획에 표시되는 경로를 확인한다.

| 클라이언트 | 스킬 | 훅 | MCP |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/skills/` | `~/.claude/settings.json` | `~/.claude.json` |
| Codex | `$CODEX_HOME/skills/` | `$CODEX_HOME/hooks.json` | `$CODEX_HOME/config.toml` |
| Antigravity | `~/.gemini/antigravity-cli/skills/` | `~/.gemini/config/hooks.json` | `~/.gemini/config/mcp_config.json` |

Codex 스킬은 클라이언트별 호환 경로를 쓴다. Antigravity는 CLI 범위의 스킬을 사용하고 앱과 CLI가 훅과 MCP 설정을 공유한다.
클라이언트에 따라 다시 불러오거나 추가로 신뢰를 승인해야 한다.
HTTPS 인증 정보 참조는 Codex 대상에서만 지원한다. 실제 인증값은 클라이언트 실행 환경에 둔다.

`CODEX_HOME`의 기본값은 `~/.codex`다. Claude Code는 스킬과 훅에
`CLAUDE_CONFIG_DIR`을 쓸 수 있다. 기본 디렉터리를 바꾸면 `~/.claude.json`이
그 밖에 남으므로 dk는 `custom_claude_mcp_path`를 반환하고 MCP 설정을 수정하지 않는다.
새 경로는 홈 디렉터리 안의 절대 경로로 지정한다. `.agents`, `.gemini`, `.claude`, `.codex` 아래는 피한다.

Codex와 Antigravity는 `~/.agents/skills`에 같은 이름의 스킬이 있으면
`other_skill_root`를 반환하고 설치를 멈춘다. Antigravity는 `~/.gemini/skills`와
`~/.gemini/config/skills`도 확인한다.

## 설치 후 호출

[훅](dependencies/hook.json)과 [로컬 MCP 서버](dependencies/mcp.json)는 선언된 제공자와 고정 인수를 사용한다.
dk는 관리되는 실행 경로를 등록해 다음 호출 때 활성 연결, 실행 파일, 제공자, 버전과 경로를 다시 검사한다.
처리 중인 변경이 있으면 안전하게 실행할 수 없는 호출을 차단한다.
[원격 MCP 예제](dependencies/mcp-remote.json)는 HTTPS 주소와 인증 정보 이름을 사용한다.
실제 인증값은 원본에 넣지 않는다.

[콘텐츠 스키마](dependencies/agent-market.schema.json) · [항목 스키마](dependencies/agent-item.schema.json) ·
[관리자 수명 주기](resource-managers.ko.md) · [복구 사례](dependencies/cases.ko.md)
