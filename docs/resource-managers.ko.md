# 리소스 관리자 만들기

[English](resource-managers.md) · [문서 목록](README.ko.md)

“Codex 스킬만 갱신하고 Claude Code는 그대로 둬”라는 요청을 처리하려면
어떤 파일이 어느 클라이언트에 속하는지 알아야 한다.
**리소스 관리자**는 대상별로 항목을 추적하고 사용자가 직접 수정한 부분을 확인한 뒤
자신이 관리하는 설정만 바꾼다. [agent 어댑터](agent-architecture.ko.md)에서
스킬, 훅과 MCP 연결을 다루는 실제 구현을 볼 수 있다.

데이터를 반환하거나 변경 한 건을 제안하는 명령을 만들려면 [구조화된 명령](plugin-commands.ko.md)부터 살펴본다.

## 역할 나누기

| 본체의 역할 | 관리자의 역할 |
| --- | --- |
| 카탈로그 접근, 스냅샷 선택과 원본 식별 | 콘텐츠 스키마, 항목 이름과 지원 대상 정의 |
| 버전 선택, 도구 확인과 제공자 설치 | 항목별 요구 조건, 고정 실행 인수와 검토 내용 제공 |
| 승인, 작업 순서, 관리 기록과 복구 | 클라이언트에서 담당하는 설정 부분만 확인하고 갱신 |
| 관리되는 실행 요청 재검증 | 클라이언트별 형식과 준비 상태 확인 |

프로그램 전체의 요구 조건은 [배포 매니페스트](publishing.ko.md)에 적는다.
특정 항목에만 필요한 조건은 그 항목을 설명할 때만 반환한다.
예를 들어 노트 스킬이 렌더러를 요구하더라도 관리 프로그램 자체의 설치 요건에 렌더러를 넣을 필요는 없다.

## 관리자 등록하기

스키마 4 프로그램은 `capabilities.commands`를 선언하고 `capabilities.management.version = 1`로 관리 기능을 켠다.
스키마 3의 리소스 프로그램은 `capabilities.resources = 1`을 선언할 수 있다.
본체는 등록된 관리자를 위해 `market`, `list`, `status`, `install`, `sync`, `remove`, `resource`를 예약한다.
아래 다섯 작업을 모두 구현한다. 원본 작성은 프로그램의 일반 명령에서 처리한다.

## 관리자 작업

[프로세스 어댑터](../internal/environment/resource_manager.go)가 `resource v1 OP`를 호출한다.
표준 입력과 출력으로 크기가 제한된 JSON 요청과 응답을 하나씩 주고받는다. 표준 출력에는 진단 메시지를 쓰지 않는다.
[통신 규약](../protocol/resourcev1/contract.go)과 [관리자 스키마](../schemas/resource-manager.v1.schema.json)를 따른다.
메시지 크기는 최대 1 MiB이고 카탈로그는 최대 512개 항목을 반환할 수 있다.

| 작업 | 구현할 동작 |
| --- | --- |
| `describe` | 원본 루트를 읽는다. 검색에는 `offers`, 지정한 선택에는 `descriptions`를 반환한다. 항목이 없으면 빈 배열을 명시한다. |
| `inspect` | 기존 연결이나 원하는 연결을 관찰한다. 위치와 확인 가능한 실제·예상 지문, 클라이언트 준비 상태를 보고한다. |
| `prepare` | 기존 설정과 원하는 설정의 해당 부분, 변경 ID를 살펴본다. 클라이언트 파일을 쓰지 않고 이 작업만의 `prepared` 지문을 반환한다. |
| `activate` | 원하는 연결과 준비 지문을 필수로 받는다. 쓰기 직전에 조건을 확인하고 관리하는 부분만 기록한다. |
| `detach` | 기존 연결, 변경 ID와 준비 지문을 사용해 검증한 부분만 삭제한다. |

본체는 관리자 호출에 전달하는 환경변수를 제한한다.
호출자의 인증 정보를 그대로 읽을 수 있다고 가정하지 않는다. 지원하는 앱에서는 외부 인증 정보 참조를 사용한다.

## 변경 검증하기

[계획](../internal/environment/resource_plan.go), [적용](../internal/environment/resource_apply.go),
[저장](../internal/environment/resource_store.go) 코드에서 변경 하나를 따라가 본다.
본체는 `activate` 또는 `detach`를 호출하기 전에 처리할 작업을 기록하고 호출 후 `inspect`로 다시 확인한다.
프로세스가 정상 종료돼도 파일이 바뀌었는지는 따로 확인해야 한다.
이전 상태와 새 상태 중 어느 쪽도 확인할 수 없으면 [복구](dependencies/contract.ko.md#적용과-복구)를 위해 두 기록을 모두 보존한다.

[테스트용 관리자](../internal/cli/testdata/manager/main.go)와 [프로세스 테스트](../internal/cli/resource_test.go)를 실행해 본다.
Go 구현은 [SDK](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.ko.md)와
[agent 관리 코드](https://github.com/dokix2/dk-plugins/tree/main/plugins/agent/internal/manager)를 참고한다.
