---
name: bootstrap-anti-claudeism
description: >-
  anti-claudeism 스킬과 검사 스크립트(Stop 훅 또는 에이전트 지침·make format 방식)를 현재 프로젝트에 설치하거나 업데이트하고 싶을 때 부른다.
---

이 스킬이 로드될 때 시스템이 알려주는 베이스 디렉터리(`Base directory for this skill`) 아래
파일들을 읽어 프로젝트에 설치하거나 업데이트한다. 설치되는 것은 문장 단위의 결함을 다루는
스킬과, 낱말 단위를 사전으로 탐지하는 검사 스크립트 둘이다.

- 스킬 본문 `anti-claudeism.md`는 `.agents/skills/anti-claudeism/SKILL.md`에 설치한다.
- 검사 스크립트 `anti_claudeism.py`와 공용 사전 `claudeism-dictionary.json`은 같은 디렉터리에 설치한다.
  - Stop 훅 방식은 `.agents/skills/anti-claudeism/`에 설치한다.
  - 에이전트 지침 방식은 기본으로 `scripts/anti-claudeism/`에 설치한다. 프로젝트에 검사기 위치를 정한 규약이 있으면 그 위치를 사용한다.

## 설치

`SKILL.md`와 등록된 검사 명령이 모두 없을 때 실행한다.

1. 사용자에게 아래 두 실행 방식 가운데 하나를 선택받는다.
   - **Stop 훅 방식**은 Claude Code의 `.claude/settings.json`에 Stop 훅을 등록한다.
   - **에이전트 지침 방식**은 `Makefile`의 `format` 타깃이나 지침 파일에 명령줄 실행을 등록한다.
     - Claude Code뿐 아니라 `agy`나 Codex에서도 동작한다.
2. 선택한 실행 방식에 맞춰 템플릿을 설치 위치에 복사한다.
3. `.claude/skills/anti-claudeism`에 `.agents/skills/anti-claudeism`을 가리키는
   심볼릭 링크를 만든다.
4. 선택한 방식에 따라 설정을 반영한다.
   - **Stop 훅 방식을 선택한 경우**
     1. `.claude/settings.json`을 읽는다. 파일이 없으면 빈 객체 `{}`로 시작한다.
     2. 아래 항목을 추가해 파일을 쓴다. `hooks.Stop`이 이미 있으면 배열에 덧붙이고, 같은 명령이
        등록되어 있으면 그대로 유지한다.

        ```json
        {
          "hooks": {
            "Stop": [
              {
                "hooks": [
                  {
                    "type": "command",
                    "command": "python3 \"${CLAUDE_PROJECT_DIR}/.agents/skills/anti-claudeism/anti_claudeism.py\"",
                    "timeout": 10,
                    "statusMessage": "한국어 문체 검수 중"
                  }
                ]
              }
            ]
          }
        }
        ```

   - **에이전트 지침 방식을 선택한 경우**
     1. 프로젝트 예외 파일의 기본 위치는 스크립트와 같은 디렉터리의 `project-dictionary.json`이다.
        - 사용자가 예외 파일 위치를 지정하면 그 위치를 사용한다. 기존 `.claude/claudeism-dictionary.json`에 항목이 있으면 사용자와 상의해 사용할 경로를 정하고 항목을 보존한다.
        - 선택한 경로에 파일이 없으면 빈 배열 `[]`로 만든다.
     2. 프로젝트 루트에 `Makefile`이 있고 `format` 타깃이 정의되어 있는지 확인한다.
        - 아래 예시의 스크립트 경로와 `--project-dict` 경로에는 실제 설치 위치를 쓴다.
        - `format` 타깃이 있으면 아래 명령을 `format` 타깃에 추가하고, `AGENTS.md`·`CLAUDE.md`에 `make format` 실행을 명시한다.

          ```bash
          python3 scripts/anti-claudeism/anti_claudeism.py -r . --project-dict scripts/anti-claudeism/project-dictionary.json --check-unused-quotes
          ```

        - `Makefile`이 없거나 `format` 타깃이 없으면 `AGENTS.md`·`CLAUDE.md`에 아래 명령의 실행을 직접 적는다.

          ```bash
          python3 scripts/anti-claudeism/anti_claudeism.py -r . --project-dict scripts/anti-claudeism/project-dictionary.json
          ```

     3. `AGENTS.md`·`CLAUDE.md`에 직접 실행할 때도 같은 `--project-dict` 경로를 넘기도록 안내한다.
        - 프로젝트 예외 파일의 경로를 적는다. 에이전트가 새로 추가하는 `quote` 예외에는 `"confirmed": false`를 기록하고, 사용자가 해당 예외를 확인한 뒤에만 `true`로 바꾸도록 안내한다.
        - `confirmed`는 사용자 검토 상태를 기록한다. 검사기는 이 값과 관계없이 예외를 적용한다.

5. 설치 결과를 보고하면서 아래 항목을 함께 안내한다.
   - 스크립트를 실행하려면 `python3`라는 이름으로 Python 3.11 이상을 실행할 수 있어야 한다.
     python.org 인스톨러로 설치한 Windows에는 `python3.exe`가 없다.
   - Stop 훅 방식을 선택한 경우:
     - 훅 등록은 새 세션부터 잡히기도 하므로 `/hooks`로 등록 여부를 확인한다.
       `0 hooks configured`로 나오면 `claude --resume`으로 세션을 다시 켠다.
     - 훅은 `Write`·`Edit`·`MultiEdit`·`NotebookEdit`으로 고친 파일만 검사한다. auto mode는
       Bash로 파일을 고치라고 지시하므로 그 모드에서는 훅이 검사 대상을 받지 못한다.
   - 프로젝트에서만 쓸 `quote` 예외는 프로젝트 예외 파일에 적는다. 이 파일에는 프로젝트별 탐지 규칙(`term`·`as`·`use`)도 추가할 수 있다.
     - Stop 훅 방식의 프로젝트 예외 파일 경로는 `.claude/claudeism-dictionary.json`이다.
     - 검사기는 스크립트 옆의 공용 사전도 읽는다. 공용 사전은 업데이트할 때 템플릿으로 갱신한다.
   - 원하는 파일만 바로 검사하려면 프로젝트 루트에서 아래 명령을 실행한다.
     - `-f`는 지정한 파일을, `-r`은 `.gitignore`에 걸리지 않는 파일을 모두 검사한다.
     - 실제 스크립트 경로로 `-f README.md`와 `-r . --check-unused-quotes` 실행 예시를 안내한다.
     - 에이전트 지침 방식이면 두 예시 모두에 `--project-dict`와 프로젝트 예외 파일 경로를 넣는다.

## 업데이트

`.agents/skills/anti-claudeism/SKILL.md`나 등록된 검사 명령이 이미 있을 때 실행한다.

1. 현재 프로젝트의 실행 방식과 등록된 경로를 확인한다.
   - `.claude/settings.json`의 `hooks.Stop`에 `anti_claudeism.py`가 등록되어 있는지 확인한다.
   - `Makefile`의 `format` 타깃이나 `AGENTS.md`·`CLAUDE.md`에 `anti_claudeism.py` 실행이 등록되어 있는지 확인한다.
   - 검사 명령에서 스크립트 위치와 `--project-dict` 설정을 확인한다. 명령줄에서 이 옵션을 생략한 기존 설치는 `.claude/claudeism-dictionary.json`을 사용한다.
2. 등록된 위치에서 `anti_claudeism.py`와 공용 사전 `claudeism-dictionary.json`을 템플릿과 대조해 갱신한다.
   - 등록된 명령이 없으면 기존 설치본 위치를 확인한다.
   - 프로젝트에서 조정한 검사 안내 문구와 프로젝트별 사전 항목은 보존한다.
3. 설치된 스킬 본문이 있으면 마크다운 템플릿 `anti-claudeism.md`와 대조하고, 사용자와 상의해 반영할 변경과 유지할 내용을 정한다.
4. 기존 실행 방식과 사전 경로를 유지한다.
   - 사용자가 다른 방식으로 전환하기를 원하면 아래 순서로 전환한다.
     - 에이전트 지침 방식에서 Stop 훅으로 전환할 때는 기존 설정을 지우기 전에 `--project-dict` 설정 여부를 확인한다.
       - 사용자 지정 사전이 있으면 사용자와 합의해 항목을 `.claude/claudeism-dictionary.json`으로 이관한다.
     - Stop 훅에서 에이전트 지침 방식으로 전환할 때 기존 `.claude/claudeism-dictionary.json`을 확인하고, 사용자와 합의해 항목을 새 경로로 이관한다.
     - 새 방식의 위치에 검사기와 공용 사전을 배치하고 설치 절차의 4번을 실행한 뒤 기존 실행 설정을 정리한다.
   - 어느 방식도 등록되어 있지 않으면 설치 절차의 1번, 2번, 4번에 따라 검사기를 배치하고 실행을 등록한다.

## UPDATE.md 기록

- 베이스 디렉터리를 기준으로 `../bootstrap/UPDATE.md`(템플릿)를 읽는다.
- `.agents/skills/UPDATE.md`가 없으면 템플릿의 내용으로 만든다.
- 파일이 있는데 내용이 템플릿과 다르면 템플릿에 맞춘다. 프로젝트가 덧붙인 내용은 유지한다.
