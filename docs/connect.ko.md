# JSON-RPC로 dk 연동하기

[English](connect.md) · [문서 목록](README.ko.md)

편집기나 AI 도구에서 구조화된 결과를 받으려면 `dk connect`를 쓴다.
클라이언트가 변경 내용을 화면에 보여 주고 계획 ID를 보관했다가 사용자가 승인할 때
돌려줄 수 있다. 먼저 `hello`로 설치된 본체가 지원하는 기능을 확인한다.
환경을 연결하기 전에도 조회할 수 있다.

```sh
dk connect --request '{"jsonrpc":"2.0","id":1,"method":"hello"}'
```

응답의 `result`에서 `schema`, `version`, `methods`, `modes`를 확인한다.
클라이언트는 `modes`에 따라 결과를 보여 주거나 승인을 요청하거나 터미널을 열 수 있다.

여러 번 호출하려면 `dk connect`를 하위 프로세스로 실행한다.
표준 입력에 UTF-8 형식의 [JSON-RPC 2.0](https://www.jsonrpc.org/specification) 메시지를 한 줄에 하나씩 쓴다.
표준 출력에서도 한 줄에 응답이나 배치 하나를 읽는다. 각 컴퓨터는 자신의 설정과 설치 상태를 확인한다.

응답을 하나씩 확인해야 하는 이유를 예제로 살펴보자. 홈을 빈 디렉터리로 지정하고
dk를 빌드한 소스 디렉터리에서 `./dk connect < examples/connect.jsonl`을 실행한다.
두 번째 요청 `machine.list`는 `environment: "unbound"`를 반환한다.
세 번째 요청 `setup.choices`는 `error.data: "unavailable"`을 반환한다.
남은 조회는 계속 진행된다. 프로세스 종료 코드가 0이어도 응답마다 `result`나 `error`를 확인한다.

## 메시지 전송

- 입력 한 줄은 1 MiB, 배치 하나는 요청 32개까지 허용한다. 요청은 순서대로 실행되며 트랜잭션을 공유하지 않는다. 응답은 입력보다 클 수 있다.
- `id`에는 문자열 또는 부호 있는 64비트 정수를 넣는다. ID가 없는 알림은 무시한다. `params`에는 이름이 있는 필드로 이루어진 객체를 넣고 매개변수가 없으면 생략한다. null, 중복 키와 알 수 없는 필드는 사용하지 않는다.
- 표준 입력을 닫으면 남은 작업을 마무리한다. 프로세스가 종료될 때까지 기다린다. 종료 신호는 취소를 요청한다. 출력이 실패하면 서버는 새 작업을 시작하지 않는다. 연결이 끊긴 뒤에는 실제 상태를 다시 읽는다.
- `--request`는 인수 배열로 전달한다. 프로세스 인수에 비밀값을 넣지 않는다. 서비스는 사용자 권한으로 실행되므로 로컬 파이프로 연결한다.

메시지 형식은 [스키마](../schemas/connect.v1.schema.json)에서, 메서드 호출 경로는 [레지스트리](../internal/rpcapi/registry.go)에서 확인한다.

## 검토와 승인

| 모드 | 클라이언트 동작 |
| --- | --- |
| `read` | 결과를 표시한다. 조회 과정에서 요청한 컴퓨터와 제공자에 접속할 수 있다. 일부 조회는 계획을 반환한다. |
| `review` | 먼저 승인 없이 호출한다. 변경이 필요하면 같은 입력에 `approved: true`와 검토한 `plan_id`를 추가해 다시 보낸다. |
| `apply` | 대응하는 계획 메서드에서 검토한 입력과 두 승인 필드를 보낸다. |
| `terminal` | 반환된 `mode`와 `argv`를 확인한다. 허락을 받고 같은 신뢰할 수 있는 dk 실행 파일로 별도 터미널을 연다. |

계획 ID로 변경을 감지한다. 사용자 동의를 받는 책임은 클라이언트에 있다.
계획이 달라지면 다시 보여 준다. 실제 컴퓨터 이름은 `env.machines`에서, 항목 ID는 `setup.choices`에서 선택한다.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"env.machines"}
{"jsonrpc":"2.0","id":2,"method":"setup.choices"}
{"jsonrpc":"2.0","id":3,"method":"env.plan","params":{"machines":["laptop"],"items":["tool:node"]}}
```

`items`에서 의존성, 충돌과 제거될 버전을 확인한다. 여러 컴퓨터가 대상이라면 `results`의 각 항목을 확인한다.
`can_apply`가 참일 때만 적용을 제안한다. 예시의 `REVIEWED_PLAN_ID`를 사용자가 승인한 계획의 최상위 ID로 바꾼다.

```json
{"jsonrpc":"2.0","id":4,"method":"env.apply","params":{"machines":["laptop"],"items":["tool:node"],"approved":true,"plan_id":"REVIEWED_PLAN_ID"}}
```

## 명령과 메서드 대응표

`?`는 선택 필드, `[]`는 배열을 뜻한다. `--json` 같은 출력 옵션은 CLI에서만 쓴다.
[레지스트리 테스트](../internal/rpcapi/registry_test.go)는 두 언어의 표를 본체와 스키마에 대조하고
명령과 매개변수 이름이 양쪽에서 일치하는지도 확인한다.

RPC 메서드 `env.init`과 `env.bind`는 먼저 변경 계획을 보여 준다.
[CLI에서 같은 작업을 할 때](concepts.ko.md#미리-보기와-승인-적용)는 `--preview`를 붙여야 바로 기록하지 않는다.

| CLI | RPC 메서드 | 모드 | 입력과 결과 |
| --- | --- | --- | --- |
| `version` | `hello` | read | 스키마, 버전, 메서드와 모드를 조회한다. |
| `inspect`, `inspect bootstrap`, `inspect node` | `inspect` | read | `subject?`, `ssh[]?`, `check_github?`. SSH 대상을 지정하면 진단할 주제도 지정해야 한다. |
| `core status` | `core.status` | read | `tool?` |
| `core outdated` | `core.outdated` | read | `tool?` |
| `core update` | `core.update` | review | `tool?`, `version?` |
| `core uninstall-self` | `core.uninstall_self` | review | 의존하는 항목을 확인한 뒤 설치된 본체를 제거한다. |
| `core update-self` | `core.update_self` | review | `from?`, `version?`, `sha256?`. [dk 업데이트](self-update.ko.md)를 참고한다. |
| `core install-self` | `core.install_self` | review | 현재 빌드를 설치한다. 교체 후 다시 연결한다. |
| `core shellenv` | `core.shellenv` | read | 검토할 셸 `script`를 반환한다. |
| `env init` | `env.init` | review | `directory`, `machine` |
| `env bind` | `env.bind` | review | `directory`, `machine`, `environment?`, `replace?` |
| `env show` | `env.show` | read | `expect_machine?` |
| `env machines` | `env.machines` | read | 환경에 속한 컴퓨터만 나열한다. 실제로 접속하지 않는다. |
| `machine list` | `machine.list` | read | 로컬에 등록한 SSH 대상을 포함해 알고 있는 컴퓨터를 모두 나열한다. |
| `machine status` | `machine.status` | read | `name` 또는 `all: true`. 기본값은 현재 컴퓨터다. |
| `machine add` | `machine.add` | review | `name`, `host?`, `user?`, `port?`, `replace?` |
| `machine remove` | `machine.remove` | review | `name`. 이름이 계속 보이면 `retained_by`를 확인한다. |
| `provision` | `machine.provision` | review | `machine`, `bundle`. 명시한 파일을 컴퓨터 한 대에 보낸다. |
| `env outdated` | `env.outdated` | read | `tool?` |
| `env choices` | `setup.choices` | read | `local`, `revision`과 컴퓨터별로 사용 가능한 `items`를 읽는다. |
| `setup --core` 또는 `setup --from` | `setup.plan` | read | 기본 도구 또는 원본을 선택한다. [설정 적용 범위](#설정-적용-범위)를 참고한다. |
| `setup --yes --plan-id ID` | `setup.apply` | apply | 검토한 설정 매개변수를 사용한다. |
| `status` | `env.status` | read | 환경의 대상과 범위를 지정한다. |
| `plan` | `env.plan` | read | 지정한 대상과 범위의 변경을 검토한다. `tool:npm:NAME`을 고르면 `tool:node`도 포함된다. |
| `setup --yes --plan-id` | `env.apply` | apply | 검토한 대상과 범위를 사용한다. |
| `marketplace list` | `marketplace.list` | read | 저장한 카탈로그를 나열한다. |
| `marketplace add` | `marketplace.add` | review | `alias`, `source` |
| `marketplace update` | `marketplace.update` | review | `alias` 또는 `all: true` |
| `marketplace remove` | `marketplace.remove` | review | `alias` |
| `marketplace validate` | `marketplace.validate` | read | `path?`, `local?` |
| `marketplace build` | `marketplace.build` | read | `name`, `files[]`, `local?`. 카탈로그를 반환한다. |
| `plugin search` | `marketplace.search` | read | `query?`, `marketplace?`. 저장한 카탈로그를 검색한다. |
| `plugin info` | `plugin.info` | read | `name`. 카탈로그의 항목을 반환한다. |
| `schedule edit ID` | `schedule.edit` | review | `name`과 `every` 또는 `at[]`를 지정한다. `timezone`은 선택 사항이다. |
| `schedule enable ID` | `schedule.enable` | review | `name`. 반복 실행의 영향과 등록 파일을 검토한다. |
| `schedule disable ID` | `schedule.disable` | review | `name`. 승인을 회수하고 확인한 등록을 제거한다. |
| `schedule list` | `schedule.list` | read | `live?`. 요청하면 OS 조회 결과도 포함한다. |
| `schedule show NAME` | `schedule.show` | read | `name`, `live?`. 작업 ID, 레이블 또는 파일 이름을 받는다. |
| `service list` | `service.list` | read | 관리 중인 서비스와 실제 실행 상태를 조회한다. |
| `service status NAME` | `service.status` | read | `name`. 명령과 마지막 종료 정보를 함께 조회한다. |
| `service logs NAME` | `service.logs` | read | `name`, `lines?`. 각 로그의 마지막 부분을 읽는다. |
| `service discover` | `service.discover` | read | macOS 사용자 LaunchAgent를 조회한다. |
| `service add NAME --cwd /DIR -- /PROGRAM [ARGS...]` | `service.add` | review | `name`, `cwd`, `argv[]`, `restart?`. 실행하지 않고 자동 시작을 끈 상태로 저장한다. |
| `service import LABEL --name NAME` | `service.import` | review | `label`, `name`. 기존 LaunchAgent 하나를 그대로 인계받는다. |
| `service enable NAME` | `service.enable` | review | `name`. 로그인 시 자동 시작한다. |
| `service disable NAME` | `service.disable` | review | `name`. 로그인 시 자동 시작을 끈다. |
| `service start NAME` | `service.start` | review | `name`. 현재 세션에서 시작한다. |
| `service stop NAME` | `service.stop` | review | `name`. 현재 세션에서 실행과 자동 복구를 중지한다. |
| `service restart NAME` | `service.restart` | review | `name`. 지금 다시 시작하거나 시작한다. |
| `service remove NAME` | `service.remove` | review | `name`. 중지한 서비스의 등록을 해제하고 가져온 파일은 보존한다. |
| `plugin list` | `plugin.list` | read | 설치된 플러그인을 출처와 함께 나열한다. |
| `plugin call ID ACTION` | `plugin.call` | review | `name`, `action`, `input?`. 읽기 작업은 바로 반환한다. |
| `plugin why` | `plugin.why` | read | `name`. 사용 경로와 버전 제약을 반환한다. |
| `feature list` | `feature.list` | read | 버전, 실행 파일 경로와 상태를 확인한다. |
| `plugin outdated` | `plugin.outdated` | read | 설치된 버전과 로컬에 저장한 카탈로그를 비교한다. |
| `plugin validate` | `plugin.validate` | read | `path?`, `local?` |
| `plugin install` | `plugin.install` | review | `name`, `enabled_optional[]?`, `sources[]?` |
| `plugin update` | `plugin.update` | review | `name`, `enabled_optional[]?`, `sources[]?` |
| `plugin pin` | `plugin.pin` | review | `name`, `directory?`. 환경에 공유할 버전 고정 파일을 기록한다. |
| `plugin unpin` | `plugin.unpin` | review | `name`, `directory?` |
| `plugin rollback`, `feature rollback` | `plugin.rollback` | review | `name`. 이전에 설치한 버전을 선택한다. |
| `plugin remove`, `feature remove` | `plugin.remove` | review | `name`. 플러그인이 관리하는 설정과 데이터를 보존한다. |
| `env exec TOOL` | `env.exec` | terminal | `name`, `args[]?` |
| `dk NAME` | `plugin.run` | terminal | `name`, `args[]?` |
| `NAME market list` | `resource.markets` | read | `manager` |
| `NAME list` | `resource.list` | read | `manager`, `from?`, `path?`, `query?` |
| `NAME status` | `resource.status` | read | `manager`, `item?`, `targets[]?` |
| `NAME install / sync / remove / market add / market remove` | `resource.plan` | read | `manager`, `action`과 선택한 작업에 필요한 입력을 지정한다. |
| `NAME … --yes --plan-id ID` | `resource.apply` | apply | 검토한 리소스 요청을 승인 정보와 함께 다시 보낸다. |

## 설정 적용 범위

- `setup.plan`은 `core: true` 또는 `from`을 선택한다. 필요하면 `github`를 추가한다. 원본을 지정할 때는 `as`, `environment`, `replace`, `revision`, `with[]` 또는 `only`를 함께 쓸 수 있다. `environment_pending`이면 필수 도구만 검토한 상태다. 환경은 따로 다시 계획한다.
- `env.plan`은 비어 있지 않은 `machines` 배열과 `items`, `base: true`, `feature`, `only: true` 중 하나를 받는다. `with`로 `base`에 항목을 추가하거나 `only`에 필요한 선택을 지정한다. `revision`은 Git 입력을 고정한다. `machine.list`에는 환경 범위 밖의 주소도 포함된다.
- `app:…` 선택 하나에 CLI 패키지가 함께 포함될 수 있다. 별도 행으로 검토한다. 같은 항목을 다시 선택하면 정상 동작하는 설치본은 유지된다.
- `plugin.install`과 `plugin.update`에서 `enabled_optional`을 생략하면 기존 선택을 유지한다. 빈 목록을 보내면 해제한다. `"sources":[{"id":"index","marketplace":"team"}]`으로 제공자를 고른다. `plugin.why`로 의존 경로를 확인한다.
- `machine.provision`의 묶음에는 `platform`과 `dk` 또는 `mise` 객체를 넣는다. 객체에는 절대 경로 `path`와 `sha256`이 필요하다. 보내는 쪽에서 전송 전에 파일을 다시 검증한다. macOS의 mise는 Homebrew를 사용한다.

## 플러그인과 관리 콘텐츠

`plugin.list`로 설치된 프로그램의 기능을 확인한다. 구조화된 작업은 [명령 규약](plugin-commands.ko.md)에 따라 호출한다.
유효한 응답도 작업 실패를 나타낼 수 있다. `stage`, `state`, `data`, `error`, `exit_code`를 확인한다.

```json
{"jsonrpc":"2.0","id":7,"method":"plugin.call","params":{"name":"notes","action":"status","input":{}}}
```

[리소스 관리자](resource-managers.ko.md)에서는 `capabilities.management.version = 1` 또는 스키마 3의 `capabilities.resources = 1`을 확인한다.
아래 예제는 [agent 플러그인](agent.ko.md)을 설치하고 콘텐츠 원본을 `writing`으로 등록했다고 가정한다.

```jsonl
{"jsonrpc":"2.0","id":10,"method":"resource.markets","params":{"manager":"agent"}}
{"jsonrpc":"2.0","id":11,"method":"resource.list","params":{"manager":"agent","from":"writing"}}
{"jsonrpc":"2.0","id":12,"method":"resource.plan","params":{"manager":"agent","action":"install","from":"writing","item":"skill/brief","targets":["claude"]}}
```

검토한 선택을 그대로 `resource.apply`에 넣고 승인한 뒤 일부만 완료됐는지 확인한다.
관리자 호출은 외부 클라이언트용이다. 플러그인은 터미널 명령을 통해 이 호출을 중첩할 수 없다.

## 오류 처리

JSON-RPC 오류에는 파싱 실패(`-32700`), 잘못된 요청(`-32600`), 알 수 없는 메서드(`-32601`)와
잘못된 입력(`-32602`)이 있다. 애플리케이션 오류는 `error.data`를 확인한다.

| 조건 | 복구 |
| --- | --- |
| `unavailable`, `resource_source`, `mixed_market` | 연결, 저장소와 콘텐츠 유형을 확인한다. 실행 파일 카탈로그와 에이전트 콘텐츠를 분리한다. |
| `machine_conflict`, `machine_store` | SSH 대상 중복을 해결하거나 기존 목록을 복구한다. 원본 파일을 보존한다. |
| `plan_changed`, `busy`, `canceled` | 현재 상태를 읽고 준비되면 새 계획을 요청한다. |
| `plugin_call_denied`, `command_unsupported`, `command_contract`, `command_failed` | 호출자, 설치된 기능, 응답 형식과 프로세스 종료 코드를 확인한다. |
| `service_missing`, `service_unsupported` | [서비스](service.ko.md) 이름, OS와 원본 plist 형식을 확인한다. |
| `service_registration`, `service_state`, `service_logs` | 등록부와 원본을 보존하고 로그인 세션, 소유권과 로그 경로를 확인한다. |
| `schedule_missing`, `schedule_ambiguous` | 작업 목록에서 정확한 ID를 선택한다. |
| `schedule_registration`, `schedule_state`, `schedule_host`, `schedule_in_use` | [예약](schedule.ko.md), 컴퓨터 식별 정보와 기존 승인을 확인한다. 관리 기록을 보존한다. |
| `resource_state`, `resource_contract` | 설치한 관리자와 관리 기록을 확인한다. 로컬에서 편집한 파일은 유지한다. |
| `terminal_required` | 대화형 로컬 터미널에서 검토한 작업을 실행한다. |

성공 응답에도 `state=partial`이 들어 있을 수 있다. 확인된 결과는 보존하고 사용할 수 없는 컴퓨터를 따로 알린다.
적용 도중 응답이 유실되면 결과가 불분명할 수 있다. 다시 시도하기 전에 상태부터 확인한다.
