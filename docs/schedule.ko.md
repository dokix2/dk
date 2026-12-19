# 플러그인 작업 예약하기

[English](schedule.md) · [문서 목록](README.ko.md)

플러그인을 설치하면 `dk schedule list`에 작업이 보일 수 있다.
컴퓨터마다 따로 승인해야 운영체제가 정해진 시각에 실행한다. dk 데몬은 필요 없다.

작업이 실행될지 궁금하면 AI에게 “예약은 그대로 두고 다음에 실행할 작업과 지난 결과만 보여 줘”라고
요청한다. 직접 확인할 때는 아래처럼 예약 선언과 운영체제 등록 상태를 대조한다.

## 변경 전 확인하기

```sh
dk schedule list
dk schedule list --live
```

목록에서 작업 ID를 고른다. [SDK 예제](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.ko.md)에서는
가상의 `notes` 플러그인이 `notes.export`를 제공한다.
기본값은 여섯 시간마다 `{"format":"markdown"}`을 입력으로 `export`를 호출하는 것이다.

```sh
dk schedule show notes.export
dk schedule show dk.schedule.notes.export --json
```

두 이름은 같은 예약을 가리킨다. 제목, 릴리스, 실행 시간과 실행할 때 바뀌는 내용을 확인한다.
예상 OS 레이블은 dk가 이름을 붙이는 규칙에 따른 값이다.
실제 설치 상태는 운영체제에서 조회한 레이블, 등록 상태, 서비스와 실행 파일 경로로 확인한다.

## 실행 시간 선택과 반복 실행 승인

두 방식 중 하나를 고른다. 첫 명령은 두 시간마다, 둘째 명령은 현지 시각으로 하루 두 번
실행하는 계획을 보여 준다.

```sh
dk schedule edit notes.export --every 2h
dk schedule edit notes.export --at 09:00,18:30 --timezone local
```

- 반복 간격은 1분부터 31일까지 정수 초 단위로 지정한다. `90m`과 `1h30m`은 같은 간격이다.
- 매일 정해진 시각에 실행하려면 서로 다른 `HH:MM` 값을 1~48개 지정한다.
  시간대의 기본값은 `local`이다. macOS에서는 컴퓨터의 시간대와 호환되는 값을 쓴다.

`changes` 결과를 검토하고 선택한 명령에 `--yes --plan-id ID`를 붙여 다시 실행한다.
`noop`이면 더 할 일이 없다. `blocked`이면 원인을 해결하고 계획을 새로 받는다.
실행 기록, 실행 파일이나 OS 등록 상태가 달라지면 기존 계획이 무효가 될 수 있다.

### 실행하거나 중지하기

꺼진 예약을 편집하면 시간만 저장한다. 실행하려면 설치된 `~/.local/bin/dk`로
`dk schedule enable notes.export`를 미리 본다.
컴퓨터, 작업, 입력, 검토 내용, 실행 시간, 실행 파일과 OS 등록 파일을 확인한다.
활성화 계획에서 받은 ID로 따로 승인한다. **그 뒤로는 매번 묻지 않고 작업을 반복할 수 있다.**
켜진 예약을 수정하면 기존 등록을 교체하므로 다시 승인해야 한다.

중지하려면 `dk schedule disable notes.export`로 미리 보고 승인한다.
dk는 이후 실행 권한을 먼저 회수하고 확인된 등록을 정리한다.
이미 시작한 명령은 끝까지 실행될 수 있다. 시간 설정과 마지막 결과는 남는다.

중복 실행은 한 컴퓨터 안에서만 방지한다. 여러 컴퓨터에서 같은 외부 작업을 수행할 수 있다면 한 대만 실행하도록 정한다.

## 상태 읽기

일반 조회는 설치된 선언, 로컬 기록과 등록 파일을 확인한다.
`--live`를 쓰면 호출자의 세션에서 운영체제에도 조회한다. 원격 로그인과 데스크톱 로그인에서 보이는 작업이 다를 수 있다.

| 플랫폼 | 등록 위치 | 실시간 조회 |
| --- | --- | --- |
| macOS | `~/Library/LaunchAgents`의 XML 속성 목록 | `launchctl list` |
| Linux | `$XDG_CONFIG_HOME/systemd/user` 아래의 사용자 타이머와 서비스. 일반적으로 `~/.config/systemd/user` | `systemctl --user list-units` |

| 관찰 결과 | 의미와 대응 |
| --- | --- |
| `available`, `saved` | 선언이나 시간 설정은 있지만 실행 권한은 없다. |
| `held` | 이후 호출이 차단됐다. 다시 승인하기 전에 마지막 시도를 확인한다. |
| `running_or_interrupted` | 시작 기록이 있다. 프로세스와 외부 작업 결과를 확인한다. |
| `cleanup_required` | 변경이 중단됐다. 비활성화 계획을 다시 검토한다. |
| `file_present` | 등록 파일이 있다. 실시간 상태는 조회하지 않았다. |
| `loaded`, `running` | OS에서 등록 또는 프로세스를 확인했다. 마지막 작업 결과는 따로 확인한다. |
| `inactive`, `failed` | Linux 사용자 서비스가 보고한 상태다. |
| `not_observed`, `unknown` | 로그인 환경이나 조회 실패 원인을 확인한다. |
| `unmatched` | 일치하는 설치 선언을 확인하지 못했다. |
| `check`, `multiple` | 조치하기 전에 개별 등록과 `issues`를 확인한다. |

JSON의 `setting.phase`, `setting.when`, `setting.last_attempt`는 각각 승인 상태, 실행 시간과 마지막 시도를 나타낸다.
건너뛰거나 보류한 실행은 [예약 등록과 복구](schedule-lifecycle.ko.md)를 참고한다.
클라이언트에서는 [JSON-RPC](connect.ko.md) 메서드 `schedule.list`, `schedule.show`, `schedule.edit`, `schedule.enable`, `schedule.disable`을 사용한다.
