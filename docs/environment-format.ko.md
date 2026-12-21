# 환경 파일 형식

[English](environment-format.md) · [문서 목록](README.ko.md)

“모든 컴퓨터에 Node.js를 쓰되 노트북의 기존 CLI는 그대로 둬”라는 요청이라면
공통 버전은 루트의 `mise.toml`에, 예외는 노트북 프로필에 쓴다.
수정한 설정이 반영되지 않으면 [적용 순서](#적용-순서)를 확인한다.
AI가 초안을 작성했다면 커밋 전에 파일별 차이를 보여 달라고 한다.

저장소를 처음 만든다면 [시작 예제](../examples/dk-env/README.ko.md)로
[환경 작성법](environment.ko.md)을 따라 한다. 키와 값은 아래 표에서 찾아볼 수 있다.

각 TOML 파일의 크기는 최대 1 MiB다. 알 수 없는 키는 검증을 통과하지 못한다.
mise 설정에는 [지원하는 테이블](#지원하는-mise-테이블)만 쓴다.
프로젝트 작업과 셸 훅은 해당 프로젝트에 둔다.

## 파일 구성

| 경로 | 용도 |
| --- | --- |
| `dk.toml` | `schema = 1`, 공통 정책, 이름이 있는 환경과 기본 툴셋(toolset) 선택 |
| `mise.toml` | 기본 도구, 패키지, 일반 파일과 설정 파일, 전체 컴퓨터 목록 |
| `mise.lock` | 기본 툴셋에 사용할 정확한 버전 |
| `optional.toml` | 선택 앱과 패키지 정의. 이 파일 또는 `dk.toml`의 최상위 `[optional]` 중 하나를 사용한다. |
| `profiles/NAME.toml` | 한 컴퓨터에만 적용하는 예외. `schema`와 `[tools]`는 생략한다. |
| `toolsets/NAME/mise.toml` | 이름을 지정한 툴셋의 도구, 패키지, 일반 파일과 설정 파일 |
| `toolsets/NAME/mise.lock` | 대체 툴셋의 잠금 파일 |
| `dotfiles/` | 복사할 일반 파일의 원본 |
| `plugins/ID.json` | `dk plugin pin`으로 만든 [플러그인 버전 고정 파일](marketplaces.ko.md#다른-컴퓨터와-버전-고정-공유하기) 한 개 |
| `features/ID/manifest.json` | [환경에서 직접 관리하는 명령](environment-plugins.ko.md) |

Git 환경 밖에서 쓰는 단일 TOML 파일은 자체 `schema = 1`과 `[mise.tools]`를 포함한다.
주변 파일은 읽지 않는다. 컴퓨터 목록, 대체 툴셋, 공유할 플러그인 버전이나 직접 선언하는 명령이 필요하면 Git 구성을 사용한다.

## dk.toml에 쓸 수 있는 설정

| 키 또는 테이블 | 허용하는 값과 용도 |
| --- | --- |
| `schema` | 루트 파일에는 `1`을 쓴다. 프로필에서는 생략한다. |
| `toolset` | `toolsets/` 아래의 디렉터리 이름. 지정하지 않으면 루트에 정의한 도구를 쓴다. |
| `[environments.NAME]` | `--environment NAME`으로 선택하는 기본 설정이다. 컴퓨터별 프로필과 같은 네 가지 항목을 바꿀 수 있다. |
| `[core.versions]` | `git`, `gh`, `mise`에는 정확한 버전, `">=MIN"` 또는 `"latest"`를 지정한다. Homebrew 자체(`brew`)는 최소 버전과 `"latest"`만 허용한다. [버전 정책](core.ko.md#버전-정책)을 참고한다. |
| `[native]` | `agy`, `claude`, `codex`에 각각 `"latest"`나 `"ignore"`를 지정한다. `"latest"`이면 dk가 공식 CLI를 설치하고 이후 업데이트는 CLI가 맡는다. `"ignore"`이면 그대로 둔다. |
| `[features.ID]` | [환경에서 직접 제공하는 명령](environment-plugins.ko.md)이다. `mode`에 `"manage"`, `"observe"` 또는 `"ignore"`를 쓴다. |
| `[optional]` | [선택 패키지](#선택-패키지)를 이 테이블이나 `optional.toml` 한 곳에 정의한다. |
| `[mise]` | [파일 하나로 시작할 때](environment.ko.md#파일-하나로-시작하기) 도구 설정을 여기에 쓴다. Git 환경에서는 `mise.toml`을 쓴다. |

컴퓨터별 프로필과 이름을 붙인 환경에서 바꿀 수 있는 설정은 `toolset`, `[core.versions]`,
`[native]`, `[features.ID]`다. [기본 도구 버전](../examples/core.toml)과
[자체 업데이트 CLI](../examples/native.toml) 예제를 참고한다.

## 적용 순서

dk는 `dk.toml`의 공통 설정, `--environment NAME`으로 고른 환경,
`profiles/MACHINE.toml` 순으로 읽는다. 정의하지 않은 환경을 고르면 계획을 만들 수 없다.

뒤에서 읽은 설정이 앞선 `toolset` 값을 바꾼다. `core.versions`와 `native`는
항목별로 덮어쓴다. `features.ID`는 같은 ID의 정의 전체를 교체한다.

예를 들어 루트의 `dk.toml`에서 `web` 환경에 `frontend` 툴셋을 지정했다고 하자.

```toml
schema = 1

[native]
codex = "latest"

[environments.web]
toolset = "frontend"
```

`profiles/laptop.toml`에서 두 설정을 모두 덮어쓸 수 있다.

```toml
toolset = "minimal"

[native]
codex = "ignore"
```

이제 `laptop`에서는 `--environment web`을 지정해도 `toolsets/minimal/mise.toml`을 읽고
기존 Codex 설치를 유지한다. 선택한 툴셋이 루트의 도구, 별칭, 패키지와 파일 설정을 모두 대체한다.
공통으로 쓸 내용은 각 툴셋에 넣고 잠금 파일도 툴셋마다 따로 둔다.

컴퓨터 목록은 항상 루트의 `mise.toml`에서 읽는다.
툴셋 안에 있는 파일 설정도 `source` 경로는 저장소 루트를 기준으로 쓴다.

## 지원하는 mise 테이블

| 테이블 | 필드와 동작 |
| --- | --- |
| `[tools]` | 지원하는 도구 이름에 버전 문자열이나 `"latest"`를 지정한다. 정확한 버전은 선택한 잠금 파일과 대조한다. |
| `[tool_alias]` | 선언한 일반 도구에 같은 이름의 `conda:NAME` 백엔드를 지정할 수 있다. 기본 도구와 Rust는 제외한다. |
| `[bootstrap.remote.hosts.NAME]` | `host`는 필수이며 `user`, `port`, `identity_file`을 추가할 수 있다. 현재 컴퓨터도 포함한다. 개인 키는 Git 밖에 둔다. |
| `[bootstrap.packages]` | `"brew:jq"` 같은 키에 `"latest"`를 지정한다. macOS에서는 `brew:`와 `brew-cask:`, Linux에서는 `apt:`와 `dnf:`만 쓸 수 있다. dk는 설치를 제안하기 전에 기존 설치본을 찾는다. |
| `[bootstrap.files."~/path"]` | `content` 또는 `source` 중 하나와 `"0600"` 또는 `"0644"`인 `mode`를 지정한다. |
| `[dotfiles."~/path"]` | `source`와 `mode = "copy"`를 함께 쓰거나 `content`만 지정한다. |

다음 예제는 파일 하나를 복사하고 다른 하나에 내용을 직접 쓴다.

```toml
[bootstrap.files."~/.config/example/settings.toml"]
source = "dotfiles/settings.toml"
mode = "0600"

[dotfiles."~/.example-preferences"]
content = "color=auto\n"
```

홈 디렉터리의 각 대상 경로는 한 곳에서만 관리한다. 대상끼리 경로가 중첩되지 않게 하고
dk의 상태 파일과 실행 파일, 원본 저장소 경로를 피한다. `dotfiles/`에는 크기가 1 MiB 이하인 일반 파일을 둔다.
심볼릭 링크와 템플릿 표현식은 사용하지 않는다. 교체 전에 dk가 이전 파일과 관리 기록을 대조한다.
`local_edit_or_unmanaged`가 나오면 로컬 변경을 보존하고 원본과 조정한 뒤 다시 시도한다.

## npm 명령

스코프가 없고 패키지 이름과 실행 명령이 같으면 Node와 함께
[mise의 npm 백엔드](https://mise.jdx.dev/dev-tools/backends/npm)를 지정한다.
아래는 가상의 패키지를 사용한 예다.

```toml
[tools]
node = "22"
"npm:samplecli" = "1"
```

이름은 영문 소문자로 시작하고 영문 소문자, 숫자, 하이픈, 밑줄만 쓴다.
패키지가 지원하는 Node 버전을 지정한다. `dk plan --select tool:npm:samplecli`를
실행하면 Node도 계획에 포함된다. 적용 후 셸에서는 `samplecli`로 실행하고,
선택한 Node를 쓰려면 `dk env exec samplecli`로 실행한다.
dk는 패키지와 이름이 같은 명령만 연결한다. mise가 설치하므로 npm을 따로 설치할 필요가 없다.

잠금 파일을 쓴다면 해당 툴셋의 `mise.lock`과 함께
`.mise/locks/npm-samplecli/VERSION/`에 생성된 `package.json`과 `aube-lock.yaml`을
커밋한다. 의존성 파일이 빠지거나 내용이 일치하지 않으면 해당 도구 설치가 차단된다.

## 선택 패키지

`[optional]`에 항목마다 이름을 붙인다. 예를 들어 `jq = { package = "brew:jq" }`를
넣으면 macOS에서 `dk plan --only jq`로 이 항목만 미리 볼 수 있다.
[예제 파일](../examples/optional.toml)을 보거나 `dk env choices --json`으로 목록을 확인한다.

다음 앱 설정은 `brew-cask:` 패키지에서만 쓴다.

| 필드 | 사용법 |
| --- | --- |
| `app` | cask에 필수다. 경로를 빼고 `"Firefox.app"`처럼 번들 이름을 쓴다. |
| `bundle_id` | 이름이 같은 앱을 구별할 때 예상 번들 ID를 지정한다. |
| `installer` | 패키지 설치 프로그램을 쓰면 `"pkg"`로 지정하고 `bundle_id`도 넣는다. 그 외에는 생략한다. |
| `check_commands` | 앱이 직접 제공하는 명령을 중복 없이 나열한다. `app_setup_pending`이면 앱에서 초기 설정을 마치고 다시 확인한다. |
| `cli_packages` | 명령 이름 1~16개에 각각 별개의 `brew-cask:` 패키지를 지정한다. 항목이 없으면 테이블을 생략한다. |

예를 들어 `cli_packages = { deskctl = "brew-cask:desk-cli" }`는 `deskctl`을 별도로 설치하라는 뜻이다.
여기서 명령 이름은 영문 소문자로 시작한다. 선택하지 않은 후보까지 포함해 명령 하나를 두 곳에서 제공할 수 없다.
`cli_packages`에 넣은 명령은 `check_commands`에서 뺀다.
항상 설치할 패키지나 파일은 기본 구성에 둔다. [선택 예제](environment.ko.md#필요한-변경만-선택하기)를 참고한다.
