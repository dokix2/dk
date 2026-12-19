# 구조화된 플러그인 명령

[English](plugin-commands.md) · [문서 목록](README.ko.md)

AI가 노트 앱을 다룬다고 하자. “현재 상태가 어때?”라고 물으면 조회 결과를 바로 돌려준다.
“Design review라는 노트를 만들어 줘”라고 하면 저장할 제목을 보여 주고 승인을 기다린다.
두 요청 모두 `dk plugin call`이나 [RPC의 `plugin.call`](connect.ko.md)을 쓴다.
어떤 작업이 조회이고 어떤 작업에 승인이 필요한지 선언한다.

## 선언과 조회

가상의 `notes` 플러그인은 [스키마 4 매니페스트](../schemas/plugin.v4.schema.json)에 두 작업을 이렇게 선언한다.

```json
{
  "schema": 4,
  "protocol": 1,
  "requires_plugins": [],
  "capabilities": {
    "commands": {
      "version": 1,
      "actions": {"status": "read", "note.add": "review"}
    }
  }
}
```

- 작업은 1~64개를 선언한다. 이름은 최대 63자다. 마침표로 구분한 각 부분은 영문 소문자로 시작하고 소문자, 숫자와 밑줄을 쓸 수 있다.
- 조회는 `read`로 선언한다. 원격 접근이 있으면 문서에 적는다. 기록, 전송, 삭제, 결제와 여러 종류를 섞은 작업은 `review`로 선언한다.
- 본체의 `hello` 응답에서 `plugin.call`을 확인한다. 설치된 명령의 버전과 작업은 `plugin.list` 또는 `dk plugin list --json`으로 확인한다. 캐시된 마켓에는 다른 릴리스가 있을 수 있다.
- [리소스 관리자](resource-managers.ko.md)는 `capabilities.management.version = 1`도 선언하고 관리용 명령어를 예약한다. 선택 사항인 `scheduled_jobs`는 같은 선언에 있는 작업을 참조한다. [예약](schedule.ko.md)에는 별도 반복 실행 승인이 필요하다.

## 조회와 계획

```sh
dk plugin call notes status --json
dk plugin call notes note.add --input '{"title":"Design review"}' --json
```

애플리케이션에서 같은 요청을 보낼 때는 한 줄에 JSON 객체를 하나씩 넣는다.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"plugin.call","params":{"name":"notes","action":"status"}}
{"jsonrpc":"2.0","id":2,"method":"plugin.call","params":{"name":"notes","action":"note.add","input":{"title":"Design review"}}}
```

`status`는 조회 결과를 돌려준다. `note.add`를 처음 호출할 때는 계획만 돌려주고 노트를 저장하지 않는다.
`stage`, `state`, `data`와 `can_apply`를 확인한다. 승인하려면 응답의 `plan_id`를 `PLAN_ID`에 넣는다.
요청 내용은 그대로 두고 한 인터페이스에서만 승인한다.

```sh
dk plugin call notes note.add --input '{"title":"Design review"}' \
  --yes --plan-id "$PLAN_ID" --json
```

RPC로 승인할 때는 같은 매개변수에 `approved: true`와 `plan_id`를 추가한다.
계획에는 본체 버전과 경로, 릴리스, 선택한 제공자, 작업, 정규화한 입력과 검토 내용이 반영된다.
dk는 적용 전에 다시 계획한다. 플러그인도 실제로 작업하는 시점에 대상과 리비전을 확인해야 한다.
계획 ID는 검토한 내용을 식별한다. 같은 요청에는 같은 ID가 나올 수 있으며 정확히 한 번만 전달된다고 보장하지 않는다.

## 프로세스 인터페이스 구현하기

[명령 프로토콜 v1](../protocol/commandv1/contract.go)에서 dk는 검증한 실행 파일을 `--dk-command-v1`로 시작한다.
표준 입력에서 JSON 객체 하나를 읽고 표준 출력에 응답 하나를 쓴다. 진단 메시지는 분리한다.
아래의 각 줄은 서로 다른 호출이다.

```jsonl
{"schema":1,"name":"notes","action":"status","stage":"read","input":{}}
{"schema":1,"name":"notes","action":"note.add","stage":"plan","input":{"title":"Design review"}}
{"schema":1,"name":"notes","action":"note.add","stage":"apply","input":{"title":"Design review"},"review":{"title":"Design review","revision":7}}
```

입력은 최대 1 MiB인 UTF-8 객체다. 키는 `^[a-z][a-z0-9_]*$`를 따른다.
dk와 SDK는 키가 중복되거나 null 값이 있거나 중첩 깊이가 10단계를 넘는 입력을 거부한다.
같은 조건이면 같은 검토 결과가 나와야 한다. 검토 내용은 최대 64 KiB, 전체 응답은 최대 32 MiB다.

응답의 이름, 작업과 단계는 요청과 일치해야 한다. 예제 계획에는 제목과 함께 저장소 버전을 담는다.
실제로 기록하기 전에 버전이 바뀌었다면 플러그인이 그 차이를 감지해야 한다.

```json
{"schema":1,"name":"notes","action":"note.add","stage":"plan","state":"ok","data":{"title":"Design review","revision":7},"error":null}
```

| 상태 | 종료 코드 | 처리 |
| --- | --- | --- |
| `ok` | 0 | 데이터 객체를 반환한다. 계획이 성공해도 적용하려면 승인이 필요하다. |
| `failed` | 1~3 | 고정된 오류 코드와 민감한 정보가 없는 메시지로 설명한다. `plan_changed`이면 다시 계획한다. |
| `partial` | 1~3 | 완료한 작업을 설명한다. 남은 범위만 검토한 뒤 다시 시도한다. |
| `unknown` | 1~3 | 다시 변경하기 전에 외부 상태를 대조한다. |

입력, 미리 보기, 결과와 로그에는 비밀값을 넣지 않는다. 변경 가능한 저장소에는 대상 리비전이나 조건부 쓰기를 사용한다.
잘못된 입력, 오래된 승인, 중복 요청과 형식이 잘못된 응답을 테스트한다.

[통신 스키마](../schemas/command.v1.schema.json) · [Go 예제](https://github.com/dokix2/dk-plugins/blob/main/examples/greeter/README.ko.md) ·
[통합 검사](plugin-integration.ko.md)
