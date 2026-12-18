---
name: bootstrap-codex-hook
description: >-
  Codex CLI 환경을 감지하고 codex-hook Go 바이너리를 빌드하여 사용자 설정 파일과
  Git으로 관리하는 설정 파일을 동기화하는 훅을 등록한다.
disable-model-invocation: true
---

## 1. 환경 확인

`codex`가 `PATH`에 있는지 확인한다. `CODEX_HOME`이 설정되어 있으면 해당 디렉터리를 사용하고, 그 외에는 `~/.codex`를 사용한다.

기존 `hooks.json`과 `config.toml`에서 설정 동기화 훅 및 바이너리 경로를 확인한다.

## 2. 바이너리 설치

설치 디렉터리를 사용자와 상의한다. 유효한 기존 경로가 있으면 우선 제안하고, 없으면 `~/.local/bin`을 제안한다.

```bash
GOBIN=<bin-dir의 절대 경로> go install github.com/nil-park/claude-workflow-kit/codex-hook@latest
```

## 3. tracked 파일 확인

기본 경로는 Codex 사용자 디렉터리의 `tracked.config.toml`이다. 다른 경로를 사용하면 두 명령에 `--tracked "<absolute tracked path>"`를 붙인다.

tracked 파일이 없으면 훅을 등록하기 전에 `codex-hook settings-sync push`를 실행하여 생성한다. 생성한 파일을 Git에 추가할 때 개인 경로와 인증 정보가 들어 있는지 확인한다.

## 4. 훅 등록

사용자 디렉터리의 `hooks.json`이 있으면 백업하고 `hooks.SessionStart`와 `hooks.Stop`에 다음 명령을 등록한다. 다른 훅 설정을 보존하고 기존 동기화 명령이 등록되어 있으면 갱신한다.

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "\"<absolute path of the binary>\" settings-sync pull"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "\"<absolute path of the binary>\" settings-sync push"
          }
        ]
      }
    ]
  }
}
```

- Windows에서는 바이너리 경로에 `.exe`를 포함한다. 경로 구분자는 `/`로 표기하고 공백이 있는 경로는 큰따옴표로 감싼다.
- `hooks.json`을 공개 dotfiles 저장소에서 관리하는 경우 PC마다 달라지는 절대 경로가 공개되지 않도록 주의한다. 바이너리가 `PATH`에 있다면 `codex-hook settings-sync pull`과 `codex-hook settings-sync push`를 등록할 수 있다.
- `config.toml`의 인라인 훅과 `hooks.json`에 동일한 명령을 중복 등록하지 않는다.

## 5. 훅 신뢰 승인 및 결과 보고

새 Codex CLI 세션에서 `/hooks`를 열어 등록한 두 훅을 검토하고 신뢰하도록 사용자에게 안내한다. 훅 정의를 변경하면 다시 신뢰 승인이 필요할 수 있다.

설치된 바이너리와 설정 파일의 경로, 등록한 이벤트를 보고한다. 동기화된 설정은 대개 다음 세션부터 적용되며, 이 스킬을 다시 실행해 바이너리를 갱신할 수 있다고 안내한다.
