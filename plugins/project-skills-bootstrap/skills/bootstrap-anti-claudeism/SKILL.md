---
name: bootstrap-anti-claudeism
description: >-
  anti-claudeism 스킬과 검사 스크립트(Stop 훅 또는 에이전트 지침·make format 방식)를 현재 프로젝트에 설치하거나 업데이트하고 싶을 때 부른다.
---

이 스킬이 로드될 때 시스템이 알려주는 베이스 디렉터리(`Base directory for this skill`) 아래
파일들을 읽어 프로젝트에 설치하거나 업데이트한다. 설치되는 것은 문장 단위의 결함을 다루는
스킬과, 낱말 단위를 사전으로 탐지하는 검사 스크립트 둘이다.

| 템플릿                      | 설치 위치                                                 |
| --------------------------- | --------------------------------------------------------- |
| `anti-claudeism.md`         | `.agents/skills/anti-claudeism/SKILL.md`                  |
| `anti_claudeism.py`         | `.agents/skills/anti-claudeism/anti_claudeism.py`         |
| `claudeism-dictionary.json` | `.agents/skills/anti-claudeism/claudeism-dictionary.json` |

## 설치

`.agents/skills/anti-claudeism/SKILL.md`가 없을 때 실행한다.

1. 위 표의 템플릿을 순서대로 대응하는 설치 위치에 복사한다.
2. `.claude/skills/anti-claudeism`에 `.agents/skills/anti-claudeism`을 가리키는
   심볼릭 링크를 만든다.
3. 사용자에게 아래 두 실행 방식 가운데 하나를 선택받는다.
   - **Stop 훅 방식**: Claude Code의 `.claude/settings.json`에 Stop 훅을 등록한다.
   - **에이전트 지침 방식**: `Makefile`의 `format` 타깃이나 지침 파일에 명령줄 실행을 등록한다.
     - Claude Code뿐 아니라 `agy`나 Codex에서도 동작한다.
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
     1. 프로젝트별 사전을 둘 경로를 사용자에게 묻는다(기본값: `.claude/claudeism-dictionary.json`).
        - 기본 경로가 아닌 위치를 고르면 아래 실행 명령에 `--project-dict "<선택한 경로>"`를 붙인다.
        - 선택한 경로에 파일이 없으면 빈 배열 `[]`로 만든다.
     2. 프로젝트 루트에 `Makefile`이 있고 `format` 타깃이 정의되어 있는지 확인한다.
        - `format` 타깃이 있으면 아래 명령을 `format` 타깃에 추가하고, `AGENTS.md`·`CLAUDE.md`에 `make format` 실행을 명시한다.

          ```bash
          python3 .agents/skills/anti-claudeism/anti_claudeism.py -r . --check-unused-quotes
          ```

        - `Makefile`이 없거나 `format` 타깃이 없으면 `AGENTS.md`·`CLAUDE.md`에 아래 명령의 실행을 직접 적는다.

          ```bash
          python3 .agents/skills/anti-claudeism/anti_claudeism.py -r .
          ```

     3. `AGENTS.md`·`CLAUDE.md`에 "오탐을 프로젝트 사전의 `quote` 예외로 등록할 때는 반드시 사용자에게 먼저 확인받는다"는 규칙을 함께 적는다.

5. 설치 결과를 보고하면서 아래 항목을 함께 안내한다.
   - 스크립트를 실행하려면 `python3`라는 이름으로 Python 3.11 이상을 실행할 수 있어야 한다.
     python.org 인스톨러로 설치한 Windows에는 `python3.exe`가 없다.
   - Stop 훅 방식을 선택한 경우:
     - 훅 등록은 새 세션부터 잡히기도 하므로 `/hooks`로 등록 여부를 확인한다.
       `0 hooks configured`로 나오면 `claude --resume`으로 세션을 다시 켠다.
     - 훅은 `Write`·`Edit`·`MultiEdit`·`NotebookEdit`으로 고친 파일만 검사한다. auto mode는
       Bash로 파일을 고치라고 지시하므로 그 모드에서는 훅이 검사 대상을 받지 못한다.
   - 프로젝트에서만 쓸 사전 항목(`term`·`as`·`use` 및 예외 `quote`·`reason`)은 프로젝트별 사전에 적는다.
     - 설치본 사전 전체는 다음 업데이트에 교체된다.
   - 원하는 파일만 바로 검사하려면 프로젝트 루트에서 아래 명령을 실행한다.
     - `-f`는 지정한 파일을, `-r`은 `.gitignore`에 걸리지 않는 파일을 모두 검사한다.
     - 기본 경로가 아닌 프로젝트 사전을 골랐다면 안내 명령에도 `--project-dict "<선택한 경로>"`를 함께 적는다.

     ```bash
     python3 .agents/skills/anti-claudeism/anti_claudeism.py -f README.md
     python3 .agents/skills/anti-claudeism/anti_claudeism.py -r . --check-unused-quotes
     ```

## 업데이트

`.agents/skills/anti-claudeism/SKILL.md`가 이미 있을 때 실행한다.

1. `anti_claudeism.py`와 `claudeism-dictionary.json`은 템플릿으로 덮어쓴다. 이 둘은 설치본을
   고쳐 쓰는 파일이 아니다.
2. 마크다운 템플릿 `anti-claudeism.md`와 설치된 대응 파일을 읽어 차이를 사용자에게 보고한다.
3. 사용자와 상의해 반영할 변경과 유지할 내용을 정한 뒤 파일을 수정한다.
4. 현재 프로젝트의 실행 방식을 감지한다.
   - `.claude/settings.json`의 `hooks.Stop`에 `anti_claudeism.py`가 등록되어 있는지 확인한다.
   - `Makefile`의 `format` 타깃이나 `AGENTS.md`·`CLAUDE.md`에 `anti_claudeism.py` 실행이 등록되어 있는지 확인한다.
   - 기존 방식이 감지되면 그대로 유지한다.
   - 사용자가 다른 방식으로 전환하기를 원하면 아래 순서로 전환한다.
     - 에이전트 지침 방식에서 Stop 훅으로 전환할 때는 기존 설정을 지우기 전에 `--project-dict` 설정 여부를 확인한다.
       - 사용자 지정 사전이 있으면 사용자와 합의해 항목을 `.claude/claudeism-dictionary.json`으로 이관한다.
     - Stop 훅에서 에이전트 지침 방식으로 전환할 때 사용자가 기본 경로가 아닌 사전 경로를 고르면, `.claude/claudeism-dictionary.json`이 있는지 확인한다.
       - 기존 기본 사전이 있으면 사용자와 합의해 항목을 새 경로로 이관한다.
     - 기존 방식의 설정을 정리한 뒤 설치 절차의 4번을 실행한다.
   - 어느 방식도 등록되어 있지 않으면 설치 절차의 3번과 4번을 실행한다.

## UPDATE.md 기록

- 베이스 디렉터리를 기준으로 `../bootstrap/UPDATE.md`(템플릿)를 읽는다.
- `.agents/skills/UPDATE.md`가 없으면 템플릿의 내용으로 만든다.
- 파일이 있는데 내용이 템플릿과 다르면 템플릿에 맞춘다. 프로젝트가 덧붙인 내용은 유지한다.
