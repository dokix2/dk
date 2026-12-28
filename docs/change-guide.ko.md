# 변경할 위치 찾기

[English](change-guide.md) · [문서 목록](README.ko.md)

먼저 누가 이 변경을 쓰게 될지 정한다. 팀이 공유하는 Node.js 버전은 환경 저장소에,
AI가 따라야 할 지침은 [스킬](agent.ko.md)에 둔다. 새 패키지 관리자를 지원하려면
본체를 수정한다. 아래 표에서 작업할 위치와 확인할 항목을 찾을 수 있다.

| 목표 | 시작할 곳 | 다음에 확인할 내용 |
| --- | --- | --- |
| 도구 공유 또는 기본값 변경 | [환경 예제](environment.ko.md) | 프로필, 선택 조건과 잠금 파일 |
| 서비스 또는 앱 연동 | [독립 플러그인](publishing.ko.md) | 배포, 데이터 관리 주체와 복원 |
| 패키지 관리자 또는 OS 추가 | [기본 도구 목록](../internal/coretools) | [어댑터](../internal/adapters), 관리 주체와 경로 탐색 |
| 관리 명령 또는 결과 필드 추가 | [CLI](../internal/cli)와 [RPC 메서드](../internal/rpcapi) | [메서드 표](connect.ko.md), 동작 일치와 승인 |
| 카탈로그 또는 배포 파일 출처 추가 | [제공자](../internal/marketplace/source.go) 또는 [전송](../internal/features/transport.go) | 출처 식별, 인증 범위, 체크섬과 실패 처리 |
| 기기 선택 또는 원격 작업 추가 | [컴퓨터 범위](machines.ko.md), [SSH](../internal/adapters/remote) | 로컬과 관리 대상 구분, 컴퓨터별 승인과 일부 성공 |
| 리소스 관리 권한 변경 | [관리자 작업](resource-managers.ko.md) | 중단 후 복구와 관리 대상 부분의 일치 여부 |
| 반복 실행 변경 | [예약 처리 과정](schedule-lifecycle.ko.md) | [OS 어댑터](../internal/adapters/scheduler)와 승인 무효화 |
| 상시 프로그램 관리 | [서비스](service.ko.md)와 [승인](../internal/service) | [OS 등록](../internal/adapters/services), 수동 중지와 원본 보존 |

## 인터페이스 변경

1. 요청 예제, 결과 타입과 호출자가 처리할 오류를 먼저 정한다.
2. 담당 패키지에 검증과 실행 코드를 한 번만 작성한다. CLI와 RPC에서 받은 인수를 그 코드로 전달한다.
   대화형 입력은 터미널에서 받는다.
3. 인터페이스가 달라지면 `hello`와 두 언어의 [메서드 표](connect.ko.md), [스키마](../schemas)를 갱신한다.
4. 같은 계획을 두 경로에서 요청해 ID를 비교한다. 입력이나 대상을 하나만 바꿔도 이전 승인이 거부되는지 확인한다.

## 도구와 제공자 변경

설치 전에 예상 관리 주체와 경로, 플랫폼을 정한다. 실행 파일 누락, 끊어진 링크, 중복 설치, 버전 충돌과
이미 조건을 충족하는 설치를 처리한다. 로그인 세션과 원격 세션의 PATH가 다를 때도 확인한다.
버전 후보는 [도구 버전 조회 코드](../internal/environment/tool_updates.go)에서 찾는다.
적용 후에는 관리 주체와 실제 버전을 검증한다.

카탈로그 탐색과 실행 파일 다운로드를 분리한다. 메타데이터와 출처는 공통 코드에서 검증한다.
정상 설치본이 있는 상태에서 잘못된 제공자, 파일 접근 실패와 해시 불일치를 테스트한다.
실패했을 때 사용자 모르게 배포자를 바꾸거나 승인을 건너뛰지 않는다.

## 프로토콜 변경

[통신 타입 선언](../protocol), 본체 검증과 스키마 예제를 함께 수정한다.
[플러그인 SDK](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.ko.md)와 맞추고
두 프로세스의 입출력을 모두 확인한다. 호환되는 본체와 배포 도구의 최소 버전을 문서화한다.
대상별 데이터는 어댑터에 둔다. [플러그인 통합 검사](plugin-integration.ko.md)와 [로컬 검증](development.ko.md)을 참고한다.
