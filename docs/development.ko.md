# 개발과 검증

[English](development.md) · [문서 목록](README.ko.md)

macOS 또는 Linux에서 미커밋 변경이 없는 작업 디렉터리를 준비한다.
Git과 Go 1.26, Go 레이스 검사에 필요한 C 컴파일러가 필요하다.
CI와 릴리스 빌드에서는 Go `1.26.12`를 쓴다. 같은 체크섬을 재현하려면 이 툴체인을 사용한다.

저장소 루트에서 검사한다. 사용 중인 dk, 개인 환경, 실제 SSH 대상과 클라이언트 파일,
운영체제에 등록한 작업은 테스트에 쓰지 않는다.

## 로컬 검사

```sh
go mod download
./scripts/verify.sh
```

첫 명령은 Go 모듈을 내려받는다. [검증 스크립트](../scripts/verify.sh)는 캐시된 모듈과 로컬 Go 툴체인을 사용한다.
Git 설정과 홈 디렉터리는 테스트용으로 따로 준비한다.
모듈 무결성과 코드 형식을 확인하고 `go vet`를 실행한다. 실행 파일을 새로 빌드하고 레이스 검사와
[예제 검증](../scripts/check-examples.sh)을 실행한다. GitHub 로그인을 요구하거나 결과물을 게시하지 않는다.

선택 사항인 mise 통합 테스트까지 실행하려면 `MISE_BIN`에 검증된 실행 파일의 절대 경로를 지정한다.
심볼릭 링크는 허용하지 않는다. 사용 전에 [최소 버전](../internal/adapters/mise/client.go)과
[배포 메타데이터](../internal/adapters/mise/install.go)를 확인한다.

```sh
MISE_BIN=/absolute/path/to/mise ./scripts/verify.sh
```

macOS에서 [여러 컴퓨터를 모의하는 테스트](../internal/adapters/remote/fleet_integration_test.go)는
dk를 따로 빌드한다. 이 실행 파일은 임시 홈에서 Homebrew를 찾는다.
Mac에 Homebrew로 설치한 mise가 있어도 테스트용 mise와 충돌하지 않는다.

### 테스트에 쓰는 실행 파일

| 환경변수 | 용도 |
| --- | --- |
| `DK_TEST_DK` | 새로 빌드한 테스트용 dk |
| `DK_TEST_PREVIOUS` | 버전 문자열만 다른 테스트용 파일. 임시 홈에서 교체를 시험한다. |
| `DK_TEST_MISE` | `MISE_BIN`을 지정하면 검증 스크립트가 통합 테스트에 쓸 mise 경로를 여기에 넣는다. |

교체 테스트는 위의 두 빌드를 대상으로 한다. 데이터 이전이 필요하다면 따로 확인한다.
기본 테스트에서는 공급업체의 CLI 설치 프로그램을 실행하지 않는다.
개별 테스트를 건너뛴 사유는 격리된 환경에서 `go test -v -count=1 ./...`로 확인한다.

### 초기 설정 안내 검증하기

두 언어의 [시작 요청문](../README.ko.md#ai로-시작하기)과
[AI용 설정 가이드](agent-setup.ko.md)를 함께 읽는다. 새로 빌드한 파일과 임시 홈을 쓴다.
환경을 연결하지 않은 상태, 커밋이 하나인 저장소, 입력을 바꾼 뒤 다시 미리 보는 경우를 확인한다.
첫 미리 보기에서 대상이 바뀌지 않고, 입력이 바뀌면 이전 승인이 거절되는지 검사한다.
릴리스 주소는 [설치 테스트](#릴리스-파일-빌드하기)에서 모의 다운로드로 확인한다.

## 변경 영역별 검사

| 변경 영역 | 시작할 검사 |
| --- | --- |
| 시작 과정, 선택 조건과 경로 | `go test ./internal/coretools ./internal/environment ./internal/cli` |
| 요청과 응답 | `go test ./internal/rpc ./internal/rpcapi ./internal/cli` |
| 프로그램과 의존성 | `go test ./internal/marketplace ./internal/features ./internal/dependencies` |
| 관리 콘텐츠 | [통합 검사 목록](plugin-integration.ko.md)과 `go test ./internal/resources` |
| 예약 | `go test ./internal/schedule ./internal/adapters/scheduler` |
| 상시 서비스 | `go test ./internal/service ./internal/adapters/services` |
| SSH | `go test ./internal/adapters/remote ./internal/sshhost` |

임시 저장소, 루프백 주소의 테스트 서비스와 대체 프로세스를 사용한다.
승인 조건 변경, 실행 파일 누락, 검사 실패와 기존 상태 보존을 테스트한다.
여러 컴퓨터를 다룰 때는 한 대상에 접속하지 못하는 상황을 모의하고 성공한 결과가 남는지 확인한다.
예약 작업은 [스케줄러 테스트 자료](../testdata/scheduletest)를 이용한다.
실제 LaunchAgent, 시스템 서비스나 외부 알림은 사용하지 않는다.

## PR의 자동 검사

수정한 영역을 확인한 뒤 전체 검사를 실행한다.
[CI](../.github/workflows/ci.yml)는 초안을 포함해 `main`을 대상으로 하는 PR에서만 실행된다.
PR을 열거나 다시 열 때, 또는 새 커밋을 올릴 때 검사를 시작한다.
같은 PR에서 새 검사가 시작되면 이전 실행이 취소된다.
대상 브랜치를 `main`으로 바꾸기만 했다면 새 커밋을 푸시하거나 PR을 다시 열어 검사를 시작할 수 있다.

각 실행 환경은 저장소에 읽기 권한만 갖는다. Linux와 macOS에서 본체를 테스트하고 테스트용 버전으로 네 플랫폼을 빌드한 뒤
생성된 설치 스크립트와 모의 게시 절차를 검증한다. 병합 전에 최신 커밋의 결과를 확인한다.
병합할 때는 CI를 다시 실행하지 않는다.

## 로컬 빌드하기

소스 디렉터리에서 개발용 빌드를 실행하려면 [로컬 예제](../README.ko.md#소스에서-예제-실행하기)를 따라 한다.
Go 사용자는 `go install github.com/dokix2/dk/cmd/dk@latest`도 실행할 수 있다.
설치 위치는 Go가 정한다. 이 실행 파일들은 버전을 `dev`로 표시하며 업데이트할 때 출처를 명시해야 한다.
dk가 관리하는 설치본과 분리해 둔다.

## 릴리스 파일 빌드하기

`go mod download`를 마친 뒤 저장소 루트에서 실행한다. 새 출력 디렉터리를 사용한다.
게시 테스트에는 Python 3.9 이상의 표준 라이브러리가 필요하다. Python은 배포 작업에만 사용한다.

```sh
./scripts/build-release.sh 1.2.3 github:example/dk ./dist
./scripts/test-install.sh ./dist 1.2.3 example/dk
python3 -I scripts/test-publish.py
```

[빌드 도구](../scripts/build-release.sh)는 실행 파일 4개와 `install.sh`, `LICENSE`,
`THIRD_PARTY_NOTICES`, `SHA256SUMS`를 만든다. 빌드할 때 [설치 스크립트 템플릿](../scripts/install.sh.in)에
저장소, 태그 버전과 실행 파일 4개의 해시를 넣는다. 생성한 스크립트를 일치하는 릴리스와 함께 배포한다.
공개 바이너리는 자체 업데이트 시 내장된 저장소에 익명으로 요청한다. 빌드 도중에 실패하면 불완전한 결과물은 폐기한다.

[설치 검사](../scripts/test-install.sh)는 임시 홈과 최소한의 PATH, 네트워크 다운로드를 대신하는 로컬 파일을 사용한다.
플랫폼 선택, 체크섬 오류, 반복 설치와 충돌을 확인한다. [게시 테스트](../scripts/test-publish.py)는 모의 GitHub 서비스를 사용한다.
검증 과정에서 실제 태그나 공개 릴리스를 만들지 않는다.

## dk 안정판 배포하기

[릴리스 워크플로](../.github/workflows/release.yml)는 공개 `dokix2/dk` 저장소에 새 안정판 태그를 푸시하면 실행된다.
해당 태그 생성 권한은 유지관리자로 제한한다. 일반 브랜치와 PR 검사에는 게시 권한이 없다.
본체와 플러그인의 버전은 각각 관리한다.

1. `main`의 정확한 커밋과 배포 파일, 의존성 고지문, [설치 스크립트](installation.ko.md), [업데이트 동작](self-update.ko.md)과 [플러그인 규약](plugin-interface.ko.md)을 검토한다. 병합된 PR에서 두 플랫폼의 검사가 모두 통과했는지 확인한다. PR 없이 최초 소스를 올리는 경우 태그를 만들기 전에 해당 소스 그대로 두 플랫폼에서 검증한다.
2. 기존보다 높은 `vMAJOR.MINOR.PATCH` 형식의 버전을 정한다. 각 부분은 1~5자리 숫자이며 불필요한 앞자리 0을 넣지 않는다. CI와 릴리스 워크플로의 Go 툴체인 버전을 일치시킨다. 태그를 만들기 전에 로컬 커밋, 원격 `main`과 대상 저장소를 확인한다.
3. 배포 승인을 받으면 해당 커밋에 새 태그를 만들고 그 태그만 푸시한다. 그러면 게시가 자동으로 시작된다. 검토한 버전을 `TAG`에, 전체 커밋 ID를 `COMMIT`에 넣고 `git tag -a "$TAG" "$COMMIT" -m "dk $TAG"`와 `git push origin "refs/tags/$TAG"`를 차례로 실행한다. 검증이 끝날 때까지 `main`을 검토한 커밋에 유지한다.
4. 두 실행 환경에서 같은 Go 툴체인으로 태그가 가리키는 버전을 빌드한다. 태그를 푸시해도 PR 테스트는 반복하지 않는다. [게시 도구](../scripts/publish.py)가 macOS와 Linux에서 독립적으로 계산한 체크섬을 대조한다. 쓰기 권한은 게시 작업에만 있다. 태그, `main`, 공개 범위와 버전을 확인한 뒤 파일 8개를 초안에 올린다. 각 파일의 이름, 크기와 GitHub 해시를 검증하고 최신 릴리스로 지정한 뒤 다시 확인한다.
5. 공지하기 전에 깨끗한 환경에서 릴리스 페이지와 특정 버전 및 최신 버전의 설치 스크립트 다운로드, `dk version` 출력을 확인한다.

실패하면 로그, Git 참조, 초안과 파일을 확인한다. 같은 워크플로를 다시 실행하면 일치하는 초안에 빠진 파일을 추가할 수 있다.
태그가 바뀌거나 해시가 충돌하거나 관련 없는 초안이 있으면 게시가 중단된다.
일치하는 릴리스가 이미 있으면 다시 업로드하지 않고 검증한다.
게시한 태그를 옮기거나 개별 파일을 교체하지 않는다. 이미 게시한 버전의 수정 사항은 새 버전으로 배포한다.
