---
name: bootstrap-agy-hook
description: >-
  Antigravity 환경을 감지하고, 사용자에게 설치 경로를 확인한 뒤 agy-hook Go 바이너리를 빌드하여
  ~/.gemini/config/hooks.json에 압축 훅을 등록한다. 요청에 따라 개인 차단 규칙 또는 설정 동기화 훅도 등록한다.
disable-model-invocation: true
---

## 1. agy 설치 여부 확인

`agy`가 `PATH`에 있거나 `~/.gemini/antigravity-cli/` 디렉터리가 존재하는지 확인한다.

## 2. 기존 설정 및 바이너리 경로 확인

`~/.gemini/config/hooks.json` 파일에서 기존 `agy-hook`과 `agy-compaction-hook` 항목, 등록된 바이너리 경로를 확인한다.

## 3. 바이너리 빌드 디렉터리 합의

바이너리를 둘 디렉터리를 사용자와 상의하여 결정한다.

- 기존에 등록된 유효한 바이너리 경로가 있으면 해당 디렉터리를 우선 제안한다.
- 기존 설정이 없으면 `~/.local/bin`을 제안한다.
- 디렉터리가 없으면 생성한다.

## 4. 바이너리 빌드

결정한 디렉터리에 `agy-hook` 바이너리를 빌드한다.

```bash
GOBIN=<bin-dir의 절대 경로> go install github.com/nil-park/claude-workflow-kit/agy-hook@latest
```

## 5. 설정 파일 백업 및 등록

`~/.gemini/config/hooks.json`이 있으면 `hooks.json.bak`으로 백업한 뒤 `agy-hook` 항목을 등록한다.

- 다른 훅 설정은 그대로 보존한다.
- 기존 `agy-compaction-hook` 설정은 새 `agy-hook` 항목으로 옮긴다. 실행 명령을 새 바이너리 경로로 바꾸고 `compaction`을 붙인다.
  - 기존 `enabled`와 `timeout` 설정을 보존한 뒤 이전 항목을 제거한다.
- 바이너리의 절대 경로 구분자는 슬래시(`/`)로 표기하고, 경로를 큰따옴표로 감싼다. Windows에서는 `.exe` 확장자를 포함한다.

```json
{
  "agy-hook": {
    "PreInvocation": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" compaction"
      }
    ],
    "PostInvocation": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" compaction"
      }
    ]
  }
}
```

## 6. 도구 차단 등록

사용자가 도구 차단을 요청하면 개인 규칙 파일의 경로를 확인한다. 예를 들어 `~/.gemini/config/nilpark-deny-rules.json`을 쓸 수 있다. 파일에는 Claude Code에서 복사한 `permissions.deny` 스니펫을 넣는다.

```json
{
  "permissions": {
    "deny": ["Read(//**/.env)", "Read(~/.ssh/**)", "Bash(rm -rf /*)"]
  }
}
```

`hooks.json`에 다음 항목을 추가하고, `--config`에는 개인 규칙 파일의 절대 경로를 넘긴다. 기존 `tracked.settings.json`에 훅에서 처리할 규칙이 있으면 개인 규칙 파일로 옮긴다.

- `Bash(...)`는 명령 줄과 따옴표 밖 구분자로 나눈 각 명령을 검사한다. 명령 앞의 환경 변수 할당과 명령 내부의 연속 공백은 입력에 있는 그대로 비교한다. 중첩된 셸 구문과 `!` 경로 예외는 지원 범위에서 제외한다.
- [Claude Code의 경로 규칙](https://code.claude.com/docs/en/permissions#where-a-pattern-anchors)에 따르면 사용자 설정의 `Read(/path)`는 `~/.claude/path`를 가리킨다. agy-hook은 `/path`를 개인 규칙 파일이 있는 디렉터리 기준으로 해석한다. 규칙을 옮겨도 같은 위치를 가리키려면 `~/`나 `//`를 쓴다.

```json
{
  "agy-cli-deny": {
    "PreToolUse": [
      {
        "matcher": ".*",
        "hooks": [
          {
            "type": "command",
            "command": "\"<absolute path of the binary>\" pre-tool-use --cli-only --config \"<absolute path of the deny rules file>\""
          }
        ]
      }
    ]
  }
}
```

## 7. tracked 설정 연동

사용자가 동기화를 요청하면 tracked JSON 파일 경로를 확인한다. 기본 경로는 `~/.gemini/antigravity-cli/tracked.settings.json`이다. 다른 경로를 쓰면 아래 두 명령에 `--tracked "<absolute tracked path>"`를 붙인다.

```json
{
  "agy-cli-settings": {
    "SessionStart": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" settings-sync pull --cli-only"
      }
    ],
    "Stop": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" settings-sync push --cli-only"
      }
    ]
  }
}
```

`--cli-only`는 `transcriptPath`의 데이터 디렉터리로 agy CLI를 식별한다. Antigravity App과 독립 실행형 IDE는 건너뛴다.

- ACP 통합은 CLI와 데이터 디렉터리를 공유하므로 훅이 적용될 수 있다.
- `transcriptPath`가 없거나 형식이 다르면 차단 훅은 `deny`를 반환한다.
- 동기화 대상 키를 삭제하려면 세션을 닫은 뒤 tracked와 로컬 양쪽에서 지운다.

## 8. 결과 보고

- 빌드된 바이너리 경로와 등록한 이벤트를 보고한다.
- 훅은 등록 이후에 새로 시작한 세션부터 적용된다고 안내한다.
- 이 스킬을 다시 실행하면 `main`의 최신 커밋으로 바이너리를 새로 빌드한다고 안내한다.
