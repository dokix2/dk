# 플러그인 마켓 사용하기

[English](marketplaces.md) · [문서 목록](README.ko.md)

스킬을 공유하려면 [agent 플러그인](agent.ko.md)부터 설치한다.
다른 명령이 필요하다면 그 명령을 배포하는 마켓을 찾는다.
AI에게 출처, 버전과 의존성을 먼저 찾아 달라고 한 뒤 설치 여부를 정할 수 있다.

마켓을 등록하면 카탈로그를 검색할 수 있다. 플러그인을 설치하면 내 권한으로 실행되는
프로그램이 추가된다. 설치 전에 배포 경로를 확인한다. 나중에 마켓 등록을 지워도 설치한 명령은 남는다.

## 로컬에서 따라 하기

`hello`가 설치된 상태에서 마켓 등록을 지워 보자. dk 소스 디렉터리에서 아래 블록 전체를
POSIX 셸로 실행한다. dk를 빌드하고 임시 홈에서 [예제 마켓](../examples/marketplace/README.ko.md)을
사용한 뒤 임시 파일을 정리한다.

```sh
(
  set -eu
  tmp=$(mktemp -d)
  tmp=$(cd "$tmp" && pwd -P)
  trap 'rm -rf "$tmp"' EXIT
  go build -trimpath -buildvcs=false -o "$tmp/dk" ./cmd/dk
  export HOME="$tmp/home" TMPDIR="$tmp"
  unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME
  mkdir "$HOME"
  "$tmp/dk" marketplace validate examples/marketplace --local
  "$tmp/dk" marketplace add demo examples/marketplace --yes
  "$tmp/dk" plugin search --marketplace demo greeting
  "$tmp/dk" plugin install demo/hello --yes
  "$tmp/dk" hello World
  "$tmp/dk" marketplace remove demo --yes
  "$tmp/dk" hello --version
  "$tmp/dk" plugin remove hello --yes
)
```

`Hello, World!`가 출력되고 이후 `hello 1.0.0`이 표시된다. 마켓 등록을 해제해도 설치한 프로그램은 계속 쓸 수 있다.
프로그램을 제거해도 자체 데이터와 환경의 버전 고정은 유지된다.
이 예제에서는 임시 홈에서 동작을 알고 있는 로컬 예제에만 `--yes`를 사용한다.

## 등록과 검색

`github:example/tools`와 `notes`를 신뢰하는 저장소와 플러그인 이름으로 바꾼다.
이 컴퓨터에서는 마켓을 `team`으로 부른다. 먼저 등록할 출처를 확인한다.

```sh
dk marketplace add team github:example/tools
```

같은 명령에 `--yes --plan-id ID`를 붙이고 방금 받은 계획 ID를 넣어 등록한다.
이제 저장된 카탈로그를 검색하고 플러그인을 살펴본다.

```sh
dk marketplace list
dk plugin search
dk plugin search --marketplace team notes --json
dk plugin info team/notes
dk plugin install team/notes
```

마지막 명령은 설치 계획을 보여 준다. 배포자, 버전과 영향을 받는 명령을 확인한다.
설치하려면 마지막 명령에 `--yes --plan-id ID`를 붙이고 새로 받은 ID를 쓴다.

별칭은 로컬에서만 유효하다. 검색은 마켓 이름을 포함한 ID, 마켓 이름, 설명과 키워드를 대상으로
대소문자를 구분하지 않고 입력한 검색어가 모두 일치하는 항목을 찾는다.
`dk search`와 `dk marketplace search`도 같은 캐시에서 검색한다.
여러 마켓에 같은 이름이 있으면 `team/notes`처럼 마켓을 명시한다.

사용자별로 설치한 플러그인 ID 하나는 출처 한 곳에만 속한다. 같은 별칭으로 다른 주소를 덮어쓸 수 없다.
별칭이 같은 미러라도 출처가 다르면 기존 설치를 이어받을 수 없다. 출처를 바꾸기 전에 의존성과 고정 버전을 확인한다.

| 출처 | 카탈로그를 읽는 방법 | 허용하는 배포 파일 |
| --- | --- | --- |
| `github:owner/repo` | `gh api`로 기본 브랜치 조회 | GitHub 릴리스 또는 HTTPS |
| SSH 또는 HTTPS를 통한 Git | 임시 저장소에 필요한 커밋만 가져온다(shallow fetch). | GitHub 릴리스 또는 HTTPS |
| `git:/absolute/repository` | 로컬 Git의 커밋된 스냅샷 | GitHub 릴리스 또는 HTTPS |
| 디렉터리 또는 로컬 JSON 파일 | 로컬에서 직접 읽기 | 위 출처와 상대 경로 |

Git으로 가져오면 해당 커밋의 다른 파일도 전송될 수 있다. 등록 과정에서 내려받은 프로그램은 실행하지 않는다.
비공개 GitHub 배포 파일을 사용하려면 로컬 GitHub CLI가 카탈로그와 릴리스를 모두 읽을 수 있어야 한다.
일반 Git은 로컬 SSH 또는 Git 인증을 사용한다. HTTPS 직링크는 인증 없이 읽을 수 있어야 한다.
매니페스트와 환경 저장소에는 인증 정보를 넣지 않는다.

등록과 새로 고침은 미리 보기 단계에서도 원본에 접속할 수 있다. 같은 별칭과 주소로 다시 등록하면
저장한 카탈로그를 재사용한다. 새 버전을 조회하려면 명시적으로 새로 고친다.
새로 고침에 실패하면 마지막으로 정상 동작한 카탈로그가 유지된다.

## 의존성 선택하기

dk 소스 디렉터리에서 `dk marketplace add deps examples/dependencies`로 등록 계획을 보고 승인한다.
[message 예제](../examples/dependencies/README.ko.md)는 `greet`로 인사말을 출력한다.
다음 설치 계획을 비교해 대괄호를 붙이는 `mark`가 언제 포함되는지 확인한다.

```sh
dk plugin install deps/message
dk plugin install deps/message --optional mark
dk plugin install deps/message --no-optional
```

계획 하나를 승인한 뒤 `dk message Ada`를 실행해 본다.
`dk plugin why greet`로 어떤 플러그인이 `greet`를 쓰는지 확인한다.

목록을 지정하면 이 컴퓨터에서 해당 호출자가 사용하는 선택 항목 전체를 교체한다.
선택을 생략하면 기존 구성을 유지한다. 다른 호출자는 각자의 선택을 유지한다.
제공자가 여러 곳이라면 `--source renderer=team`처럼 출처를 지정한다. ID별로 이 옵션을 반복할 수 있다.
버전과 출처 선택 규칙은 [의존성 해결](dependencies.ko.md)을 참고한다.

## 새로 고침과 업데이트, 이전 버전 복원

1. `dk marketplace update team`으로 계획을 확인한다. `--yes --plan-id ID`로 승인하면
   카탈로그를 갱신한다. 설치된 실행 파일은 그대로다.
2. `dk plugin outdated`로 차이를 확인한다. 카탈로그와 일치하는 플러그인은 목록에 없다.
3. 실행 파일도 바꾸려면 `dk plugin update team/notes`로 미리 본 뒤 새 계획 ID로 따로 승인한다.

이전 버전이 필요하면 `dk plugin rollback notes`로 복원 계획을 확인한다.
호환되는 이전 릴리스가 컴퓨터에 남아 있어야 한다. 프로그램만 복원하므로
승인 전에 작성자에게 데이터 호환성을 확인한다.

| `outdated` 결과 | 확인할 내용 |
| --- | --- |
| `update` | 카탈로그에 더 새 버전이 있다. |
| `pinned` 또는 `setup` | 고정 버전을 검토하거나 승인한 환경을 적용한다. |
| `environment_managed` | 해당 ID의 환경 정책을 확인한다. |
| `unsupported` | 지원 플랫폼 목록을 확인한다. |
| `newer_installed` 또는 `release_conflict` | 카탈로그가 오래됐는지, 같은 버전의 릴리스 내용이 바뀌었는지 확인한다. |
| `not_in_index` | 등록한 출처와 카탈로그를 확인한다. |

## 다른 컴퓨터와 버전 고정 공유하기

플러그인 버전을 고정하면 릴리스 하나의 정보가 [환경 저장소](environment.ko.md)에 기록된다.
마켓을 등록한 컴퓨터에서 변경을 미리 본다.

```sh
dk plugin pin team/notes --dir "$HOME/dev-environment"
```

승인한 뒤 `plugins/notes.json`을 살펴본다. 새 파일은 `git diff`에 보이지 않을 수 있다.
검토한 파일을 커밋하고 각 컴퓨터에서 해당 환경 커밋을 적용한다.
고정 파일은 별칭, 출처 해시와 릴리스 메타데이터 전체를 포함한다.
파일 위치에 저장소 이름이 노출될 수 있다. 로컬 상대 경로의 파일은 고정할 수 없다.

마켓을 미리 등록하지 않고 설치하려면 필수 제공자도 모두 고정한다.
고정하지 않은 제공자는 호환되는 설치본이나 등록한 마켓의 후보가 있어야 한다.
카탈로그 검색은 해당 컴퓨터에 마켓을 등록해야 가능하다.
같은 ID를 루트의 `features`에도 선언하지 않는다. 기기 프로필에서 해당 기능의 모드를 `ignore`로 정할 수 있다.

고정만 해제하려면 `dk plugin unpin notes --dir "$HOME/dev-environment"`로 변경을 미리 본다.
고정을 유지한 채 로컬에서만 이전 버전으로 되돌리면 다음에 환경을 적용할 때 고정 버전이 다시 설치될 수 있다.
