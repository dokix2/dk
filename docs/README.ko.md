# dk 문서

[English](README.md) · [dk 시작하기](../README.ko.md) · [PR 검사](../CONTRIBUTING.ko.md#pr-검사)

[AI에게 이 컴퓨터의 설정을 맡기거나](../README.ko.md#ai로-시작하기)
[터미널에서 직접 dk를 설치](installation.ko.md)한다. 어느 쪽이든 지금 쓰는 도구부터 확인한다.
AI가 수행할 작업은 [설정 절차](agent-setup.ko.md)에서 미리 볼 수 있다.

공유 설정이 있다면 [저장소를 연결](environment.ko.md#원격-저장소-연결하기)하고
[계획을 확인한다](concepts.ko.md#미리-보기와-승인-적용).
소스를 받았다면 임시 홈에서 [예제를 실행해 볼 수 있다](../README.ko.md#소스에서-예제-실행하기).

## 내 컴퓨터와 도구 관리하기

| 하려는 일 | 가이드 | 예제와 참고 자료 |
| --- | --- | --- |
| dk 설치와 업데이트 | [설치 방법](installation.ko.md) | [릴리스로 업데이트](self-update.ko.md) |
| Git과 mise 설치, 셸 설정 | [기본 도구](core.ko.md) | [경로와 관리 주체 확인](core.ko.md#경로와-관리-주체-확인하기) |
| 여러 컴퓨터에서 쓸 환경 작성 | [환경 작성법](environment.ko.md) | [시작 예제](../examples/dk-env/README.ko.md) |
| 한 컴퓨터에서 다른 툴셋(toolset) 사용 | [환경 파일 형식](environment-format.ko.md) | [프로필](../examples/dk-env/profiles/workstation.toml) |
| 다른 컴퓨터의 상태 확인 | [SSH와 컴퓨터 관리](machines.ko.md) | [컴퓨터 목록](../examples/dk-env/mise.toml) |
| 플러그인 설치와 업데이트 | [플러그인 마켓](marketplaces.ko.md) | [로컬 프로그램](../examples/marketplace/README.ko.md) |
| AI 스킬 선택과 공유 | [에이전트 콘텐츠 연결](agent.ko.md) | [콘텐츠 마켓](https://github.com/dokix2/dk-plugins/blob/main/examples/agent-market/README.ko.md) |
| 작업을 정기적으로 실행 | [예약](schedule.ko.md) | [등록과 복구](schedule-lifecycle.ko.md) |
| 상시 프로그램 관리 | [서비스](service.ko.md) | [로그인과 수동 중지](service.ko.md#자동-시작과-수동-중지) |

## 플러그인과 클라이언트 만들기

- [마켓을 만들거나](publishing.ko.md) 환경에 [프로그램을 직접 선언한다](environment-plugins.ko.md).
- [인터페이스를 고르고](plugin-interface.ko.md) [구조화된 명령을 제공한다](plugin-commands.ko.md).
- [클라이언트에서 dk를 호출](connect.ko.md)할 때 [요청 예제](../examples/connect.jsonl)를 활용한다.
- [의존성을 선언](dependencies.ko.md)하고 [선택 제공자 예제](../examples/dependencies/README.ko.md)를 실행한다.
- [리소스 관리자를 구현](resource-managers.ko.md)하거나 [agent의 관리 방식](agent-architecture.ko.md)을 살펴본다.
- [의존성 해결 규칙](dependencies/contract.ko.md), [검증 사례](dependencies/cases.ko.md)와 [스키마](../schemas)를 확인한다.

## dk 개발에 참여하기

[아키텍처](architecture.ko.md)와 [변경 위치 안내](change-guide.ko.md)에서 수정할 코드와 테스트를 찾는다.
[개발 가이드](development.ko.md)에 따라 검증하고 필요한 [플러그인 통합 검사](plugin-integration.ko.md)를 실행한다.

[기여 방법](../CONTRIBUTING.ko.md) · [보안 안내](../SECURITY.ko.md) · [MIT 라이선스](../LICENSE)
