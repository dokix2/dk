# dk 환경 작성하기

[English](environment.md) · [문서 목록](README.ko.md)

한 컴퓨터에서 써 볼 때는 파일 하나로 시작한다. 버전을 공유하거나 컴퓨터별 예외를 두려면
Git 저장소를 쓴다. [AI에게 설정 초안을 부탁](agent-setup.ko.md)하거나 아래 예제를 따라 직접 작성한다.

컴퓨터 한 대에 연결할 수 있는 원본은 하나다. 여기서 직접 편집하려면
[로컬 저장소](#로컬-저장소-연결하기)를, 여러 컴퓨터에 특정 커밋을 적용하려면
[원격 저장소](#원격-저장소-연결하기)를 고른다.

## AI에게 초안 맡기기

아래 요청에서 도구 이름과 버전을 바꿔 쓸 수 있다. 실제 설치 상태를 살펴보려면
대상 컴퓨터에서 명령을 실행할 수 있는 AI 도구를 쓴다.

```text
아래 가이드에 따라 노트북과 데스크톱에서 함께 쓸 dk 환경 초안을 만들어 줘.
https://raw.githubusercontent.com/dokix2/dk/main/docs/environment.ko.md
둘 다 Node.js 22를 쓰고, 노트북에 설치한 Codex는 그대로 두고 싶어.
Mac에서는 Firefox를 선택 앱으로 넣어 줘. 컴퓨터 이름이 필요하면 물어봐 줘.
커밋하거나 원격에 올리거나 적용하기 전에 파일부터 보여 줘.
```

초안에서 공통 `mise.toml`, 노트북 프로필과 Firefox 선택 항목을 확인한다.
어느 설정이 우선하는지는 [파일 형식](environment-format.ko.md)에서 확인할 수 있다.

## 파일 하나로 시작하기

새 디렉터리에 아래 내용을 `laptop.toml`로 저장한다. dk는 이 파일만 읽는다.

```toml
schema = 1

[mise.tools]
node = "22"
```

같은 디렉터리에서 계획을 미리 본다. 스크립트에서 출력을 읽을 때는 `--json`을 붙인다.

```sh
dk setup --from ./laptop.toml
```

셸 설정이 필요한 Mac에서는 다음과 같은 항목이 나올 수 있다.
예시에서는 경로, 버전과 계획 ID를 생략했다.

```text
core  darwin-arm64  changes  dk …  environment_pending
  core:git            ready    noop
  core:shell.zshenv   pending  configure
```

Git은 그대로 둔다. 두 번째 줄은 `.zshenv`를 수정하겠다는 뜻이다.
`environment_pending`이 보이면 이번 계획은 [기본 도구 준비](core.ko.md)까지만 다룬다.
이 단계를 승인하려면 아래 `ID`를 출력의 `plan` 옆에 있는 값으로 바꾼다.

```sh
dk setup --from ./laptop.toml --yes --plan-id ID
```

기본 도구 준비가 끝나면 다시 미리 본다. `local` 계획이 나오면 Node.js의 버전과 경로를
살펴보고 **그 계획의 ID**로 적용한다. 처음부터 로컬 계획이 나왔다면 한 번만 승인하면 된다.
`dk env exec node --version`의 결과가 `v22.`로 시작하는지 확인한다.

다른 원본에 연결된 컴퓨터라면 `dk env show --json`으로 현재 원본부터 확인한다.
바꿔야 한다면 [원본 교체 절차](#원격-저장소-연결하기)를 따른다.

## 여러 컴퓨터에서 쓸 환경 만들기

dk 소스 디렉터리에서 숨김 파일까지 포함해 [시작 예제](../examples/dk-env/README.ko.md)를 복사한다.
이미 쓰는 디렉터리라면 아래 `envdir`을 새 경로로 바꾼다.

```sh
envdir="$HOME/dev-environment"
mkdir "$envdir" && cp -R examples/dk-env/. "$envdir/"
```

복사한 `mise.toml`에서 `workstation`을 컴퓨터 이름으로 바꾸고
`profiles/workstation.toml`의 파일 이름도 맞춘다. `host`에는 SSH 별칭을 쓴다.
Node.js 버전과 선택할 Homebrew 패키지를 조정한다. 실제 기기 정보는 비공개 저장소에 둔다.

```sh
cd "$envdir" && git init &&
  git add dk.toml mise.toml optional.toml profiles toolsets .gitignore README.md README.ko.md &&
  git diff --cached
```

커밋할 내용을 확인한 뒤 `git commit -m "Define workstation tools"`를 실행한다.
아래 예제의 `workstation`도 앞에서 정한 이름으로 바꾼다.

빈 환경으로 시작하려면 `dk env init --dir "$HOME/another-environment" --machine workstation --preview`로 미리 본다.
`env init`과 `env bind`는 **기본적으로 바로 기록한다**.
새 디렉터리와 Git 저장소를 만들 때는 `--preview`를 빼고 `--plan-id ID`에 확인한 계획 ID를 넣는다.

### 도구 버전 고정하기

`node = "22"`는 22 계열을 허용한다. 정확히 같은 버전을 재현하려면 잠금 파일도 커밋한다.
mise를 설치한 다음, 사용할 `mise.toml`이 있는 디렉터리에서 아래와 같이 후보를 확인한다.

```sh
mise lock --dry-run --bump -p macos-arm64 node
```

대상 플랫폼에 맞춰 `-p` 값을 정한다. 출처와 체크섬을 확인한 다음 `--dry-run`을 빼고 실행한다.
생성된 `mise.lock`을 검토하고 설정 파일과 함께 커밋한다.
[툴셋(toolset)](environment-format.ko.md)마다 별도 잠금 파일을 둔다. 특정 프로젝트에서만 쓰는 의존성은 그 프로젝트에서 관리한다.

[npm 명령](environment-format.ko.md#npm-명령)은 잠금 명령에 `npm:NAME`을 그대로 지정하고
`.mise/locks/` 아래에 생성되는 파일도 함께 검토한다.

### 로컬 저장소 연결하기

```sh
dk env bind --dir "$envdir" --machine workstation --preview
```

연결하면 원본과 컴퓨터 이름만 기록된다. 도구 설치는 다음 단계다.
작업 디렉터리에 커밋하지 않은 변경이 없는지 확인한다.
`minimal` 환경을 연결하려면 `--environment minimal`을 붙인다.
기존 연결을 교체할 때는 `--replace`를 추가해 새 계획을 확인한다.

다른 옵션은 유지한 채 `--preview`를 `--plan-id ID`로 바꿔 적용한다.
`dk env show --json`으로 기록된 값을 확인하고 `dk plan`으로 설치할 내용을 살펴본다.

### 원격 저장소 연결하기

환경을 자신의 Git 원격 저장소에 올린 뒤 아래 주소와 컴퓨터 이름을 바꾼다.
`github:` 주소를 쓰려면 GitHub CLI에 로그인해야 한다.
일반 Git URL은 그 컴퓨터의 Git이나 SSH에 설정된 인증을 사용한다.

이미 `laptop.toml`이나 로컬 저장소를 쓰고 있다면 `dk env show --json`으로 현재 연결을 확인한다.
원본을 바꾸려면 **미리 보기와 적용 명령 모두**에 `--replace`를 붙인다.
이때 새 연결에 대한 계획을 다시 받는다.

```sh
dk setup --from github:example/dev-environment --as workstation --json
```

1. `scope`가 `core`이고 `reason`이 `environment_pending`이면 필수 도구를 먼저 확인한다.
   `plan_id`를 `PLAN_ID`에 넣고 같은 명령에 `--plan-id "$PLAN_ID" --yes`를 붙여
   이 단계만 적용한다. 다시 미리 본다.
2. `scope`가 `local`이면 원본과 작업별 변경을 검토한다.
   **이 컴퓨터에서 방금 받은 로컬 계획**의 `revision`을 `REVISION`에, `plan_id`를 `PLAN_ID`에 넣는다.
3. 검토한 커밋을 적용한다. `env show`의 원본과 커밋이 계획과 일치하는지, 남은 작업은 없는지 살펴본다.

```sh
dk setup --from github:example/dev-environment --as workstation \
  --revision "$REVISION" --plan-id "$PLAN_ID" --yes
dk env show --json
dk status --json
dk plan --json
```

이후 명령은 선택한 커밋의 스냅샷을 사용한다. 새 커밋을 적용하려면 원격에 올린 뒤 같은
`setup --from` 명령으로 다시 미리 본다. 설정을 바꿀 때는 Git 원본을 수정한다. 로컬 스냅샷 캐시는 그대로 둔다.

## 필요한 변경만 선택하기

| 원하는 범위 | 미리 보기 |
| --- | --- |
| 기본 도구, 파일, 환경에서 관리하는 플러그인 | `dk plan` |
| 기본 구성과 선택 앱 한 개 | `dk plan --with browser` |
| 기본 구성을 제외한 앱 한 개 | `dk plan --only browser` |
| 선택 항목 전체 | `dk plan --only all` |
| 특정 도구와 앱, 그에 필요한 항목 | `dk plan --select tool:node,app:browser` |
| 환경에 등록한 컴퓨터 중 지정한 두 대의 Node.js | `dk plan --machines workstation,laptop --select tool:node` |

`dk env choices --json`으로 후보를 보고 `dk status --only all`로 선택 항목의 설치 상태를 확인한다.
`--all`은 컴퓨터 전체를, `--only all`은 선택 항목 전체를 뜻한다.
터미널에서 직접 고르려면 `dk setup --select`를 실행한다.
명령줄에서 확인한 계획을 적용하려면 선택 조건을 그대로 두고 `plan`을 `setup`으로 바꾼 뒤
`--plan-id "$PLAN_ID" --yes`를 추가한다.

### 터미널에서 항목 고르기

터미널에서 `dk setup --select`를 실행한다. 컴퓨터가 여러 대라면 대상부터 고른다. 한 대면 바로 항목 목록이 열린다.
화살표나 `j`, `k`로 이동한다. 스페이스바로 한 줄을, `a`로 전체를 선택하거나 해제한다.
Enter를 누르면 다음 화면으로 넘어간다. SSH 확인은 계획을 볼 때 시작한다.

`dk setup`에서 따로 열리는 선택 앱 메뉴에서는 `b`로 기본 구성의 포함 여부도 바꿀 수 있다.

변경할 경로와 항목을 검토한다. 마지막 확인 화면에서 `y`를 누르면 적용하고,
Enter를 누르면 변경하지 않는다. Esc로 취소할 수 있다.

## 적용 결과 확인과 복구

- 같은 디렉터리에서 `dk env exec node --version`과 `node --version`을 비교한다. 다르면 `type -a node`, 프로젝트별 설정과 셸 초기화 파일을 확인한다.
- `dk env outdated node --json`으로 사용 가능한 버전을 조회한다. 버전을 바꾸면 기존 관리 버전을 제거할 수 있으므로 잠금 파일의 차이와 전역 패키지, 이전 경로를 참조하는 도구를 먼저 확인한다.
- 패키지 충돌이 발생하면 출력에 표시된 경로와 관리 주체를 확인한다. 중복 설치하기 전에 충돌을 해결한다. 앱의 번들 식별자가 다를 때도 실제 설치본을 확인한다.
- 관리 파일을 로컬에서 편집하면 교체가 보류된다. 편집 내용을 보존하고 환경 원본에 반영할 내용을 정리한다.
- 일부 작업만 성공했다면 컴퓨터별로 결과를 확인하고 실패한 항목을 다시 계획한다. 환경에서 관리하지 않는 로컬 플러그인은 환경을 다시 적용해도 유지된다.

[환경 파일 형식](environment-format.ko.md) · [SSH와 컴퓨터 관리](machines.ko.md) · [플러그인 버전 고정](marketplaces.ko.md#다른-컴퓨터와-버전-고정-공유하기)
