# 플러그인 마켓 만들기

[English](publishing.md) · [문서 목록](README.ko.md)

새 명령을 배포하려면 Git 저장소 루트에 `marketplace.json`을 둔다.
각 항목은 지원 플랫폼별로 실행 파일 하나를 가리킨다. 소스와 빌드 스크립트는 다른 곳에 둬도 된다.
스킬, 훅과 MCP 연결은 [콘텐츠 저장소](agent.ko.md)에서 관리한다.

AI와 함께 만들려면 dk 소스 디렉터리에서 아래 내용을 전달한다.

```text
아래 가이드의 로컬 카탈로그 예제를 따라 해 줘.
https://raw.githubusercontent.com/dokix2/dk/main/docs/publishing.ko.md
임시 디렉터리에서 예제 마켓을 만들고 저장소에 있는 카탈로그와 비교해 줘.
다른 부분이 있다면 이유를 설명해 줘. 파일은 로컬에만 두고 배포하지 마.
```

## 로컬 카탈로그 만들기

dk 소스 디렉터리에서 [`./dk`를 빌드](../README.ko.md#소스에서-예제-실행하기)하고
[마켓 예제](../examples/marketplace/README.ko.md)를 연다.
두 셸 프로그램 옆에 있는 매니페스트로 카탈로그를 다시 만들어 저장소에 있는 파일과 비교해 보자.

```text
marketplace.json
hello/
  dk-hello
  plugin.json
count/
  dk-count
  plugin.json
```

1. [dk-hello](../examples/marketplace/hello/dk-hello)를 읽고 `examples/marketplace/hello/dk-hello Ada`를 실행한다. `Hello, Ada!`가 출력되어야 한다.
2. macOS에서는 `shasum -a 256 examples/marketplace/hello/dk-hello`, Linux에서는 `sha256sum examples/marketplace/hello/dk-hello`로 그 파일의 SHA-256을 계산한다. [plugin.json](../examples/marketplace/hello/plugin.json)의 값과 대조한다.
3. 두 매니페스트를 검증하고 임시 디렉터리에서 카탈로그를 다시 만든다.

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  cp -R examples/marketplace "$work/market"
  ./dk plugin validate "$work/market/hello/plugin.json" --local
  ./dk plugin validate "$work/market/count/plugin.json" --local
  ./dk marketplace build --local --name 'Local examples' \
    "$work"/market/*/plugin.json > "$work/market/marketplace.json"
  ./dk marketplace validate "$work/market" --local
  cmp "$work/market/marketplace.json" examples/marketplace/marketplace.json
)
```

파일이 일치하면 `cmp`는 아무것도 출력하지 않는다. [로컬 설치](marketplaces.ko.md#로컬에서-따라-하기)를 마친다.
업데이트와 이전 버전 복원까지 확인하려면 `./scripts/check-examples.sh "$PWD/dk"`를 실행한다.
검증 스크립트는 `hello`의 임시 복사본을 수정하고 버전과 해시를 바꾼 뒤 목록을 갱신한다.
실행 파일을 업데이트하고 이전 버전으로 복원하는 과정도 확인한다.

## 예제를 자신의 명령으로 바꾸기

`hello/` 디렉터리를 프로젝트에 복사한다. 명령 ID와 파일 이름, 도움말과 버전 출력에서
`hello`를 새 이름으로 바꾼다. 실행 권한을 주고 `plugin.json`을 갱신한다.
매니페스트가 하위 디렉터리에 있어도 상대 경로의 기준은 완성된 카탈로그가 놓이는 디렉터리다.

테스트할 수 있는 플랫폼만 남긴다. 두 플랫폼에서 똑같은 셸 파일을 쓴다면 해시도 같다.
실행 파일이 다르면 해시를 따로 계산한다.

| 필드 | 요구 사항 |
| --- | --- |
| `schema` | 터미널 명령은 `1`, 플러그인 의존성은 `2`, 리소스 관리는 `3`, 구조화된 명령과 선택적 관리 기능은 `4` |
| `id` | ASCII 소문자로 시작하며 소문자, 숫자와 하이픈으로 최대 63자까지 쓴다. [예약된 ID](../schemas/plugin.v1.schema.json)는 피한다. |
| `version` | 완전한 시맨틱 버전 하나. 앞에 `v`를 붙일 수 있으며 최대 100자다. |
| `protocol` | 실행 파일 호출 규약은 `1` |
| `description`과 `keywords` | 설명은 한 줄에 1~200자다. 키워드는 각각 1~40자로 중복 없이 최대 16개까지 쓴다. |
| `platforms` | 운영체제와 CPU별로 `source`와 `sha256`을 지정한다. 지원 키는 `darwin-arm64`, `darwin-amd64`, `linux-arm64`, `linux-amd64`다. |
| `requires`와 `requires_plugins` | 설치 또는 실행에 필요한 [의존성](dependencies.ko.md)을 선언한다. 스키마에서 요구하는 경우 플러그인 배열을 넣는다. |
| `capabilities` | [스키마](../schemas/plugin.v4.schema.json)에 따라 지원하는 작업과 관리 기능을 선언한다. |

본체는 터미널 인수, 작업 디렉터리와 입출력 스트림을 실행 파일에 전달하고 종료 상태를 반환한다.
최대 512 MiB인 단일 파일로 배포한다. 스크립트에는 첫 줄에 인터프리터를 지정하고 필요한 인터프리터를 문서에 적는다.
네이티브 코드는 배포 전에 컴파일한다. 설치 중에는 압축을 풀거나 별도의 셸 명령 또는 설치 훅을 실행하지 않는다.
로그인과 데이터, 업데이트 간 호환성은 프로그램이 관리한다.

다른 플러그인을 호출할 때는 의존성을 선언하고 `"$DK_EXECUTABLE"`에 명령 ID와 인수를 전달한다.
선택 의존성은 [message](../examples/dependencies/message/dk-message)처럼 ID별로 확인한다.
타입이 있는 JSON, 승인과 예약 실행은 [명령 작성법](plugin-commands.ko.md)을 참고한다.
Go 예제는 [SDK 가이드](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.ko.md)에 있다.

## 원격 카탈로그 배포하기

1. 대상 플랫폼마다 실행 파일을 빌드하고 테스트한다. 릴리스에 고유한 버전을 부여한다. 기존 버전 고정과 복원에 사용할 수 있도록 이전 배포 파일의 URL도 유지한다.
2. 사용자가 읽을 수 있는 위치에 파일을 올린다. 특정 릴리스 파일은 `github-release:owner/repo/hello-v1.0.0/dk-hello_linux_arm64`처럼 지정한다. HTTPS URL에는 인증 정보, 쿼리나 프래그먼트를 넣지 않는다. 상대 경로는 로컬 카탈로그에서만 쓴다.
3. 올린 파일을 각각 다시 받아 전체 파일의 SHA-256을 64자리 소문자 16진수로 기록한다. 재배포하는 파일의 라이선스, 고지문과 권한을 확인한다.
4. 매니페스트를 검증하고 `--local` 없이 최상위 목록을 생성한다. 아래 예제는 수정한 `hello/plugin.json`만 준비한 깨끗한 디렉터리에서 새 출력 경로를 사용한다.

```sh
dk plugin validate hello/plugin.json
dk marketplace build --name "Example tools" hello/plugin.json > marketplace.json
dk marketplace validate marketplace.json
```

차이를 검토하고 마켓 저장소에 새 카탈로그를 제출한다.
PR을 쓴다면 검토한 카탈로그를 기본 브랜치에 병합한다.
주소를 공유하기 전에 임시 홈에서 등록과 설치를 확인한다.
기존 사용자는 `dk marketplace update ALIAS`로 갱신 계획을 볼 수 있다.

### 카탈로그 제한과 버전 변경

빌드 도구는 JSON을 표준 출력으로 보낸다. 빌드에 실패해도 기존 파일을 잃지 않도록
새 경로에 쓴다. 검증이 끝날 때까지 마지막으로 정상 작동한 카탈로그를 보관한다.

UTF-8 카탈로그는 최대 1 MiB이며 서로 다른 플러그인 ID를 512개까지 담을 수 있다.
이름 길이는 1~80자다. dk는 키가 중복되거나 알 수 없는 필드, null 값 또는 제어 문자가 있으면
카탈로그를 거부한다. 편집기에서 [JSON 스키마](../schemas)로 구조를 확인하고
CLI로 필드의 의미와 조합을 검증한다. 배포 파일도 직접 내려받아 테스트한다.

ID마다 현재 버전은 하나만 둔다. 파일, URL, 지원 플랫폼이나 실행 조건을 바꾸면 버전을 올린다.
빌드 메타데이터만 바꿔서는 버전 우선순위가 올라가지 않는다.
설명이나 키워드만 고쳤다면 같은 릴리스를 쓸 수 있다.
