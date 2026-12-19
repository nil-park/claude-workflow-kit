# codex-hook

`codex-hook`은 Codex CLI의 사용자 설정 파일과 Git으로 관리하는 설정 파일을 동기화하는 Go 바이너리다. 빌드와 검증 방법은 [codex-hook 개발 문서](../development/codex-hook.md)를 참고한다.

## 지원 환경

- Codex CLI가 설치된 Windows, macOS, Linux를 지원한다.
- `CODEX_HOME`이 설정되어 있으면 해당 디렉터리를 사용하며, 그 외에는 `~/.codex`를 사용한다.
- 기본 설정 파일은 `config.toml`과 `tracked.config.toml`이다. `--local`과 `--tracked`로 각 경로를 지정할 수 있다.

## 훅 등록

사용자 디렉터리의 `hooks.json`에 다음 이벤트를 등록한다.

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          { "type": "command", "command": "codex-hook settings-sync pull" }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          { "type": "command", "command": "codex-hook settings-sync push" }
        ]
      }
    ]
  }
}
```

위 예시는 실행 파일이 `PATH`에 있는 경우다. 설치 및 신뢰 승인 방법은 [부트스트랩 스킬](../../plugins/user-tools-bootstrap/skills/bootstrap-codex-hook/SKILL.md)을 참고한다.

## 설정 동기화

| 이벤트         | 명령   | 동작                                   |
| -------------- | ------ | -------------------------------------- |
| `SessionStart` | `pull` | tracked의 설정을 로컬 파일에 적용한다. |
| `Stop`         | `push` | 로컬 설정을 tracked 파일에 적용한다.   |

- `pull`은 tracked에 없는 로컬 키와 섹션을 보존한다. 로컬 파일이 없으면 생성한다.
- `push`는 로컬에서 삭제된 동기화 대상 키도 tracked에서 제거한다. tracked 파일이 없으면 생성한다.
- 기존 키의 값만 교체하며 주석과 키 순서를 보존한다. 새 키는 해당 섹션 끝에 추가한다.
- 변경 내용이 없으면 파일을 쓰지 않는다. 변경할 때는 임시 파일을 작성한 뒤 교체하고 파일 권한과 심볼릭 링크를 보존한다.
- 성공하면 stdout에 `{}`를 출력한다. 인수 오류 시 종료 코드 2, 실행 오류 시 종료 코드 1을 반환하며 stderr에 오류를 출력한다.

## 동기화 제외 대상

- 최상위 `model`과 `model_reasoning_effort`
- `projects`와 그 하위 테이블에 포함된 프로젝트 신뢰 설정
- `hooks.state`와 그 하위 테이블에 포함된 훅 신뢰 상태
- `tui.screen_reader_detection_done`, `tui.recap_2026_seen`, `tui.model_availability_nux` 및 그 하위 키

`model_verbosity`, `model_context_window`, `tui.status_line`처럼 위 목록에 없는 설정은 동기화한다. 점 표기로 작성한 키에도 같은 경로 기준을 적용한다. `pull`은 tracked에 들어 있는 제외 대상 키를 무시하며 `push`는 tracked에서 해당 키를 제거한다.

## 주의 사항

- `SessionStart`에서 가져온 설정은 대개 다음 세션부터 적용된다.
- 세션을 열어 둔 채 Git에서 tracked 설정을 갱신하면 다음 `Stop`에서 기존 로컬 값으로 덮어쓸 수 있다.
- tracked에서만 키를 삭제하면 다음 `push`에서 복원될 수 있으므로 세션을 닫고 양쪽 파일에서 삭제한다.
- 공개 저장소에 tracked 파일을 올리기 전에 개인 경로와 인증 정보가 포함되어 있는지 확인한다.
