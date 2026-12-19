# dk 설치하기

[English](installation.md) · [문서 목록](README.ko.md)

[AI에게 설치를 맡기거나](../README.ko.md#ai로-시작하기) `install.sh`를 직접 실행한다.
설치 스크립트는 `~/.local/bin/dk`에 실행 파일 하나를 설치한다. 셸 설정, 개발 도구와
플러그인은 그대로 둔다. dk가 이미 있다면 [업데이트 계획](self-update.ko.md)을 확인한다.

POSIX 셸과 macOS 또는 Linux의 기본 유틸리티, `curl`과 `shasum` 또는 `sha256sum`이 필요하다.
공개 버전은 컴파일러, 패키지 관리자, GitHub 계정이나 관리자 권한 없이 설치할 수 있다.

## 최신 안정판 설치하기

배포자를 신뢰한다면 [한 줄 설치 명령](../README.ko.md#설치)을 사용한다.
실행 전에 스크립트를 읽으려면 빈 디렉터리에서 다음 명령을 실행한다.

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/latest/download/install.sh -o install.sh
cat install.sh
```

저장소와 버전, 다운로드할 파일, SHA-256 값과 설치 경로를 확인하고 저장한 파일을 실행한다.

```sh
sh install.sh
"$HOME/.local/bin/dk" version
```

마지막 명령에서 설치한 버전이 나온다. `command -v dk`로 찾을 수 없으면
이 터미널에서 `export PATH="$HOME/.local/bin:$PATH"`를 실행한다.
설정을 유지하려면 사용 중인 셸의 시작 파일에 추가한다.

`dk inspect bootstrap`으로 dk가 찾은 도구를 확인한다.
이제 [파일 하나로 미리 보거나](environment.ko.md#파일-하나로-시작하기)
[AI와 설정 초안을 작성](agent-setup.ko.md#필요한-항목만-초안에-담기)할 수 있다.

### 스크립트가 확인하는 내용

스크립트가 운영체제와 CPU를 확인하고 지정된 태그에서 맞는 파일을 내려받는다.
실행 전에 SHA-256 해시를 확인한 뒤 `core install-self`의 계획을 읽는다.
검증한 파일을 처음 설치하는 경우에만 승인한다. 같은 파일이 있으면 그대로 둔다.
설치 스크립트는 다른 실행 파일이나 심볼릭 링크를 교체하지 않는다. 활성화한 예약이 있으면 새 설치를 중단한다.
파일을 교체하기 전에 [설치 경로와 관리 주체](core.ko.md#dk-설치와-교체)를 확인한다.

## 특정 버전 선택하기

[릴리스 페이지](https://github.com/dokix2/dk/releases)에서 안정판 태그를 고른다. 예를 들어 `v0.1.0` 설치 스크립트를 받으려면
빈 디렉터리에서 버전이 들어간 URL을 사용한다.

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/download/v0.1.0/install.sh -o install.sh
```

위와 같이 스크립트를 확인한 뒤 실행한다. 새 버전이 나와도 이 파일은 계속 `v0.1.0`를 요청한다.

## 실행 파일로 직접 설치하기

같은 릴리스에서 실행 파일과 `SHA256SUMS`, `LICENSE`, `THIRD_PARTY_NOTICES`를 받는다.
GitHub에 함께 표시되는 소스 압축 파일은 개발용이다.

| 시스템 | CPU | 파일 |
| --- | --- | --- |
| macOS | Apple silicon | `dk-darwin-arm64` |
| macOS | Intel | `dk-darwin-amd64` |
| Linux | ARM64 | `dk-linux-arm64` |
| Linux | x86-64 | `dk-linux-amd64` |

Apple silicon Mac이라면 다운로드한 디렉터리에서 아래 명령을 실행한다.
다른 시스템에서는 파일 이름을 맞춰 바꾼다. Linux에서는 `shasum -a 256 -c` 대신 `sha256sum -c`를 쓸 수 있다.

```sh
file=dk-darwin-arm64
grep "  $file$" SHA256SUMS > "$file.sha256" && shasum -a 256 -c "$file.sha256"
```

검사에 성공한 경우에만 계속한다. 체크섬과 설치 스크립트는 같은 배포자가 제공하며 다운로드 중 파일 손상을 확인하는 데 쓴다.
독립적으로 검증하려면 신뢰하는 별도 경로에서 받은 해시와 대조한다.

```sh
chmod +x "$file"
"./$file" version
"./$file" core install-self
```

대상 경로와 계획을 검토한다. 승인하려면 `ID`를 표시된 계획 ID로 바꾸고 같은 실행 파일에
`core install-self --yes --plan-id ID`를 전달한다. [직접 교체하고 제거하는 방법](core.ko.md#dk-설치와-교체)도 참고한다.

소스 코드로 실험하려면 [개발 가이드](development.ko.md)를 읽는다.
