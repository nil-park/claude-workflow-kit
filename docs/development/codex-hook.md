# codex-hook 개발

설정 동기화의 동작과 제외 대상은 [아키텍처 문서](../architecture/codex-hook.md)를 참고한다. 훅 규격 원문을 조회하는 방법은 [Codex 문서](../setup/codex-docs.md)에 있다.

## 빌드

- Go 1.27 이상을 사용한다. 외부 Go 패키지에는 의존하지 않는다.
- `make codex-hook`으로 `~/.local/bin`에 바이너리를 설치한다. Windows에서는 `.exe` 확장자가 붙는다.
- `cd codex-hook && go vet ./... && go test ./...`로 검증한다. `make test`에도 포함된다.

## 검증 방법

전역 설정에 영향을 주지 않도록 임시 디렉터리에 `config.toml`과 `tracked.config.toml`을 만든다.

```bash
codex-hook settings-sync pull --local ./config.toml --tracked ./tracked.config.toml
codex-hook settings-sync push --local ./config.toml --tracked ./tracked.config.toml
```

- tracked에 `model`, `model_reasoning_effort`, `model_verbosity`와 TUI 설정을 넣고 `pull`이 공유 설정을 갱신하며 로컬의 모델, effort 및 프로젝트 신뢰 설정을 보존하는지 확인한다.
- `push`가 tracked에서 `model`과 `model_reasoning_effort`를 제거하는지 확인한다.
- 로컬의 공유 설정을 수정하고 `push`가 변경 및 삭제를 반영하면서 제외 대상 키를 제거하는지 확인한다.
- 멀티라인 배열과 문자열, 따옴표 키, 점 표기 키, 배열 테이블을 확인한다.
- 동기화를 반복하여 내용이 같은 파일의 수정 시간이 바뀌지 않는지 확인한다.
- 심볼릭 링크를 설정 파일로 지정한 뒤 동기화해 링크와 대상 파일의 권한이 보존되는지 확인한다.
- 두 경로가 동일 파일을 가리킬 때 오류가 발생하는지 확인한다.

## Codex CLI에서 확인

임시 `CODEX_HOME`에 설정 파일과 `hooks.json`을 준비하고, Codex CLI를 시작하여 `/hooks`에서 두 훅을 검토하고 신뢰한다. 세션 시작 후 로컬 설정과 응답을 마친 뒤 tracked 설정을 각각 확인한다.
