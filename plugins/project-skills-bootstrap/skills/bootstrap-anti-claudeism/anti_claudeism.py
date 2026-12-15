"""번역투를 탐지해 턴이 끝나기 전에 알리는 Stop 훅. 인자를 주면 지정한 파일을 검사하는 명령줄 도구로 동작한다."""

from __future__ import annotations

import argparse
import heapq
import json
import os
import re
import subprocess
import sys
import traceback
import unicodedata
from collections.abc import Iterable, Iterator
from pathlib import Path
from typing import NamedTuple, cast

MAX_FILE_BYTES = 1024 * 1024
EDIT_TOOLS = frozenset({"Write", "Edit", "MultiEdit", "NotebookEdit"})
PATH_KEYS = ("file_path", "notebook_path")
ENCODINGS = ("utf-8", "cp949")
DICTIONARY_NAME = "claudeism-dictionary.json"
SELF_TEST_NAME = "test_anti_claudeism.py"
EXEMPT_NAMES = frozenset({DICTIONARY_NAME, SELF_TEST_NAME})
PREAMBLE = (
    "지적된 이유를 확인한 뒤, 해당 낱말을 다른 낱말로 단순 치환하지 말고 문장을 완전히 새로 쓴다. "
    "지적이 유효했다면 `anti-claudeism` 스킬 본문을 다시 읽고, 이번 턴에 고친 파일을 모두 퇴고한다."
)
CLI_PREAMBLE = (
    "지적된 이유를 확인한 뒤, 해당 낱말을 다른 낱말로 단순 치환하지 말고 문장을 완전히 새로 쓴다. "
    "지적이 유효했다면 `anti-claudeism` 스킬 본문을 다시 읽고, 대상 파일을 모두 퇴고한다."
)
MARKDOWN_SUFFIXES = frozenset({".md", ".mdx", ".markdown"})
# 중첩 목록 안의 인용은 네 칸 넘게 들여쓰일 수 있으므로 들여쓰기 폭을 제한하지 않는다.
QUOTE_LINE = re.compile(r"[ \t]*(?P<marker>(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)*)>")
ALERT_HEAD = re.compile(r"[ \t]*\[![A-Za-z]+\]")
MENTION = re.compile("⁌[^⁍\n]*⁍")
HANGUL_FIRST = 0xAC00
HANGUL_LAST = 0xD7A3
JONGSEONG_COUNT = 28
JONGSEONG_RIEUL = 8
EXIT_FOUND = 1
EXIT_ERROR = 2
GIT_TIMEOUT_SECONDS = 60
_MISSING = object()


class Entry(NamedTuple):
    """사전 한 항목."""

    term: str
    judged_as: str
    use: str
    pattern: re.Pattern[str]


class QuoteException(NamedTuple):
    """문장·절 예외 한 항목."""

    quote: str
    reason: str
    pattern: re.Pattern[str]
    source: Path


class Dictionary(NamedTuple):
    """사전 파일들을 합친 결과."""

    entries: list[Entry]
    ok: list[re.Pattern[str]]
    quotes: list[QuoteException]


class Finding(NamedTuple):
    """탐지 한 건."""

    path: Path
    line: int
    matched: str
    entry: Entry


class CliOptions(NamedTuple):
    """명령줄 인자를 해석한 결과."""

    targets: dict[Path, bool]
    project_dict: Path | None
    check_unused_quotes: bool


class DictionaryError(Exception):
    """필수 사전 파일을 읽거나 해석할 수 없을 때 발생한다."""


def _mapping(value: object) -> dict[str, object]:
    return cast("dict[str, object]", value) if isinstance(value, dict) else {}


def _sequence(value: object) -> list[object]:
    return cast("list[object]", value) if isinstance(value, list) else []


def _string(value: object) -> str:
    return value if isinstance(value, str) else ""


def _warn(message: str) -> None:
    """진단 메시지는 stdout의 탐지 결과와 분리해 stderr에 쓴다. 훅으로 실행했을 때는 `claude --debug`로 확인한다."""
    print(f"anti-claudeism: {message}", file=sys.stderr)


def _resolved(path: Path) -> Path:
    try:
        return path.resolve()
    except OSError:
        return path


def _is_same_file(first: Path, second: Path) -> bool:
    if _resolved(first) == _resolved(second):
        return True
    try:
        return first.samefile(second)
    except OSError:
        return False


def read_text(path: Path) -> str | None:
    """텍스트로 읽히면 NFC로 정규화해 돌려주고, 아니면 None. 사전과 판정 대상이 함께 쓴다."""
    try:
        if path.stat().st_size > MAX_FILE_BYTES:
            return None
        data = path.read_bytes()
    except OSError:
        return None
    for encoding in ENCODINGS:
        try:
            return unicodedata.normalize("NFC", data.decode(encoding))
        except UnicodeDecodeError:
            continue
    return None


def project_root() -> Path | None:
    root = os.environ.get("CLAUDE_PROJECT_DIR")
    return _resolved(Path(root)) if root else None


def dictionary_paths(root: Path | None, project_dict: Path | None = None) -> list[Path]:
    """읽는 순서대로 돌려준다. 뒤에 읽은 것이 같은 `term`을 이긴다."""
    installed = Path(__file__).parent / DICTIONARY_NAME
    paths = [installed, Path.home() / ".claude" / DICTIONARY_NAME]
    if project_dict is not None:
        paths.append(_resolved(project_dict))
    elif root is not None:
        paths.append(root / ".claude" / DICTIONARY_NAME)
    return paths


def _read_json(path: Path, *, strict: bool = False) -> object:
    text = read_text(path)
    if text is None:
        if strict:
            _warn(f"{path}를 {_skip_reason(path)} 읽지 못했다")
            raise DictionaryError(str(path))
        return _MISSING
    try:
        return json.loads(text.lstrip("\ufeff"))
    except ValueError as error:
        _warn(f"{path}가 JSON으로 읽히지 않는다: {error}")
        if strict:
            raise DictionaryError(str(path)) from error
        return _MISSING


def _compile(term: str) -> re.Pattern[str] | None:
    try:
        return re.compile(term)
    except re.error as error:
        _warn(f"{term!r}이 컴파일되지 않는다: {error}")
        return None


def _compile_quote(quote: str) -> re.Pattern[str] | None:
    tokens = quote.split()
    if not tokens:
        return None
    return re.compile(r"\s+".join(re.escape(token) for token in tokens))


def load_dictionary(paths: Iterable[Path], *, strict_paths: Iterable[Path] = ()) -> Dictionary:
    """사전 파일들을 합쳐 탐지 항목, `ok` 필터, `quote` 예외로 나눈다."""
    strict_set = {_resolved(path) for path in strict_paths}
    merged: dict[str, tuple[str, str]] = {}
    merged_quotes: dict[str, QuoteException] = {}
    for path in paths:
        resolved_path = _resolved(path)
        strict = resolved_path in strict_set
        data = _read_json(path, strict=strict)
        if data is _MISSING:
            continue
        items = _sequence(data)
        if not items and data != []:
            _warn(f"{path}의 최상위가 배열이 아니다. 항목 배열이어야 한다")
            if strict:
                raise DictionaryError(str(path))
            continue
        for item in items:
            fields = _mapping(item)
            term = unicodedata.normalize("NFC", _string(fields.get("term")))
            if term:
                merged[term] = (_string(fields.get("as")), _string(fields.get("use")))
            raw_quote = unicodedata.normalize("NFC", _string(fields.get("quote"))).strip()
            if raw_quote:
                quote_pattern = _compile_quote(raw_quote)
                if quote_pattern is not None:
                    normalized_quote = " ".join(raw_quote.split())
                    reason = unicodedata.normalize("NFC", _string(fields.get("reason")))
                    merged_quotes[normalized_quote] = QuoteException(
                        normalized_quote, reason, quote_pattern, resolved_path
                    )

    entries: list[Entry] = []
    ok: list[re.Pattern[str]] = []
    for term, (judged_as, use) in merged.items():
        pattern = _compile(term)
        if pattern is None:
            continue
        if judged_as == "ok":
            ok.append(pattern)
        else:
            entries.append(Entry(term, judged_as, use, pattern))
    return Dictionary(entries, ok, list(merged_quotes.values()))


def _is_user_input(record: dict[str, object]) -> bool:
    """사용자가 직접 넣은 입력이면 참. 훅이 끼워 넣은 것과 서브에이전트 프롬프트는 뺀다."""
    if record.get("type") != "user" or record.get("isMeta") or record.get("isSidechain"):
        return False
    content = _mapping(record.get("message")).get("content")
    if isinstance(content, str):
        return True
    return any(_mapping(block).get("type") == "text" for block in _sequence(content))


def _edited_paths(record: dict[str, object]) -> Iterator[str]:
    if record.get("type") != "assistant":
        return
    for block in _sequence(_mapping(record.get("message")).get("content")):
        fields = _mapping(block)
        if fields.get("type") != "tool_use" or fields.get("name") not in EDIT_TOOLS:
            continue
        args = _mapping(fields.get("input"))
        for key in PATH_KEYS:
            path = _string(args.get(key))
            if path:
                yield path
                break


def edited_files(transcript: Path) -> list[Path]:
    """마지막 사용자 입력 이후 편집 도구가 건드린 경로를 편집 순서대로 모은다."""
    collected: list[str] = []
    try:
        with transcript.open(encoding="utf-8", errors="replace") as stream:
            for line in stream:
                try:
                    record = _mapping(json.loads(line))
                except ValueError:
                    continue
                if _is_user_input(record):
                    collected.clear()
                else:
                    collected.extend(_edited_paths(record))
    except OSError as error:
        _warn(f"{transcript}를 읽지 못했다 — {error}")
        return []

    unique: dict[Path, None] = {}
    for path in collected:
        unique.setdefault(Path(path), None)
    return list(unique)


def mask_quotes(text: str, fill: str = " ") -> str:
    """마크다운 인용 줄의 `>`부터 줄 끝까지를 `fill`로 바꾼다. 오프셋과 줄 번호는 그대로다.

    `> [!NOTE]`로 시작하는 알림 블록은 인용 문법을 빌린 본문이므로 바꾸지 않는다.
    """
    lines = text.split("\n")
    quoted = alert = False
    for index, line in enumerate(lines):
        quote = QUOTE_LINE.match(line)
        if quote is None:
            quoted = False
            continue
        if quote.group("marker") or not quoted:
            alert = ALERT_HEAD.match(line, quote.end()) is not None
        quoted = True
        if alert:
            continue
        start = quote.end() - 1
        lines[index] = line[:start] + fill * (len(line) - start)
    return "\n".join(lines)


def _blank(match: re.Match[str], fill: str = " ") -> str:
    return fill * len(match.group(0))


def _find_quote_spans(text: str, quotes: list[QuoteException]) -> list[tuple[int, int, QuoteException]]:
    spans: list[tuple[int, int, QuoteException]] = []
    for quote in quotes:
        pos = 0
        while (qmatch := quote.pattern.search(text, pos)) is not None:
            spans.append((qmatch.start(), qmatch.end(), quote))
            pos = qmatch.start() + 1
    spans.sort(key=lambda item: (item[0], item[1]))
    return spans


def scan(
    path: Path,
    entries: Iterable[Entry],
    ok: Iterable[re.Pattern[str]],
    quotes: Iterable[QuoteException] = (),
    used_quotes: set[QuoteException] | None = None,
) -> list[Finding]:
    """파일 하나를 검사하고, 탐지 결과를 파일 안에서 나타난 순서대로 돌려준다."""
    raw_text = read_text(path)
    if raw_text is None:
        return []
    is_markdown = path.suffix.lower() in MARKDOWN_SUFFIXES
    text = MENTION.sub(_blank, mask_quotes(raw_text)) if is_markdown else raw_text
    candidates: list[tuple[int, int, str, Entry]] = []
    for entry in entries:
        for match in entry.pattern.finditer(text):
            matched = match.group(0)
            if not matched or any(pattern.search(matched) for pattern in ok):
                continue
            candidates.append((match.start(), match.end(), matched, entry))
    if not candidates:
        return []

    candidates.sort(key=lambda item: (item[0], item[1]))
    quote_list = list(quotes)
    if quote_list:
        quote_text = (
            MENTION.sub(lambda m: _blank(m, "\x00"), mask_quotes(raw_text, "\x00")) if is_markdown else raw_text
        )
        quote_spans = _find_quote_spans(quote_text, quote_list)
    else:
        quote_spans = []

    # quote별 최대 끝 오프셋만 유지하고, 최소 힙으로 만료된 quote를 제거해 활성 quote만 비교한다.
    active_max_end: dict[QuoteException, int] = {}
    active_heap: list[tuple[int, int, QuoteException]] = []
    span_idx = 0
    findings: list[Finding] = []
    for start, end, matched, entry in candidates:
        while span_idx < len(quote_spans) and quote_spans[span_idx][0] <= start:
            _, qend, quote = quote_spans[span_idx]
            if qend > active_max_end.get(quote, -1):
                active_max_end[quote] = qend
                heapq.heappush(active_heap, (qend, span_idx, quote))
            span_idx += 1
        while active_heap and active_heap[0][0] < start:
            qend, _, quote = heapq.heappop(active_heap)
            if active_max_end.get(quote) == qend:
                del active_max_end[quote]

        covering = [quote for quote, max_end in active_max_end.items() if max_end >= end]
        if covering:
            if used_quotes is not None:
                used_quotes.update(covering)
            continue
        line = text.count("\n", 0, start) + 1
        findings.append(Finding(path, line, matched, entry))
    return findings


def _jongseong(word: str) -> int | None:
    """마지막 글자의 받침. 한글 음절이 아니면 None."""
    if not word:
        return None
    code = ord(word[-1])
    if not HANGUL_FIRST <= code <= HANGUL_LAST:
        return None
    return (code - HANGUL_FIRST) % JONGSEONG_COUNT


def _i_ga(word: str) -> str:
    return "가" if _jongseong(word) in (None, 0) else "이"


def _ro(word: str) -> str:
    jongseong = _jongseong(word)
    return "로" if jongseong in (None, 0, JONGSEONG_RIEUL) else "으로"


def _display(path: Path, root: Path | None) -> str:
    """프로젝트 안이면 상대경로, 밖이면 절대경로."""
    if root is not None:
        try:
            return _resolved(path).relative_to(root).as_posix()
        except ValueError:
            pass
    return str(path)


def describe(finding: Finding, root: Path | None) -> str:
    entry = finding.entry
    replacement = f'"{entry.use}"{_ro(entry.use)} ' if entry.use else ""
    return (
        f"{_display(finding.path, root)}:{finding.line}  "
        f'"{finding.matched}"{_i_ga(finding.matched)} '
        f"{entry.judged_as}{_ro(entry.judged_as)} 쓰였다면 {replacement}수정한다."
    )


def describe_unused_quote(quote: QuoteException, root: Path | None) -> str:
    return f'{_display(quote.source, root)}  미사용 quote: "{quote.quote}"'


def _write_stdout(text: str) -> None:
    """stdout은 UTF-8로 직접 쓴다. Windows의 기본 stdout 인코딩은 cp949라 그대로 두면 깨진다."""
    sys.stdout.flush()
    sys.stdout.buffer.write(text.encode("utf-8") + b"\n")
    sys.stdout.buffer.flush()


def _with_preamble(lines: list[str], preamble: str = PREAMBLE) -> str:
    return "\n".join([preamble, "", *lines])


def report(lines: list[str]) -> None:
    payload = {"hookSpecificOutput": {"hookEventName": "Stop", "additionalContext": _with_preamble(lines)}}
    _write_stdout(json.dumps(payload, ensure_ascii=False))


def hook_main() -> None:
    stdin = sys.stdin.read().strip()
    payload = _mapping(json.loads(stdin)) if stdin else {}
    if payload.get("stop_hook_active"):
        return
    transcript = _string(payload.get("transcript_path"))
    if not transcript:
        return

    targets = [path for path in edited_files(Path(transcript)) if path.name not in EXEMPT_NAMES]
    if not targets:
        return

    root = project_root()
    dictionary = load_dictionary(dictionary_paths(root))
    if not dictionary.entries:
        return

    lines = [
        describe(finding, root)
        for path in targets
        for finding in scan(path, dictionary.entries, dictionary.ok, dictionary.quotes)
    ]
    if lines:
        report(lines)


def _git_listed_files(directory: Path) -> list[str] | None:
    """추적 중인 파일과 `.gitignore`에 걸리지 않은 파일의 상대경로. `git ls-files`를 쓸 수 없으면 이유를 경고하고 None."""
    command = ["git", "-C", str(directory), "ls-files", "-z", "--cached", "--others", "--exclude-standard"]
    try:
        result = subprocess.run(command, capture_output=True, timeout=GIT_TIMEOUT_SECONDS, check=False)
    except FileNotFoundError:
        reason = "git을 찾지 못했다"
    else:
        if result.returncode == 0:
            return [name for name in result.stdout.decode("utf-8").split("\0") if name]
        # 작업 트리 밖과 safe.directory 거부를 구별할 수 있게 git의 오류 메시지를 그대로 옮긴다.
        reason = result.stderr.decode("utf-8", errors="replace").strip() or f"종료 코드 {result.returncode}"
    _warn(f".gitignore를 적용하지 않고 모든 파일을 모은다: {directory} ({reason})")
    return None


def _walked_files(directory: Path) -> list[str]:
    names: list[str] = []
    for current, directories, files in os.walk(directory):
        if ".git" in directories:
            directories.remove(".git")
        names.extend((Path(current) / name).relative_to(directory).as_posix() for name in files)
    return names


def files_under(directory: Path) -> list[Path]:
    """`.gitignore`를 따르고 `EXEMPT_NAMES`를 건너뛰어 경로 순서대로 모은다."""
    names = _git_listed_files(directory)
    if names is None:
        names = _walked_files(directory)
    paths = [directory / name for name in sorted(names)]
    # 추적 중인데 지워진 파일, 서브모듈, 디렉터리를 가리키는 심볼릭 링크도 ls-files에 나오므로 파일만 남긴다.
    return [path for path in paths if path.name not in EXEMPT_NAMES and path.is_file()]


def _parse_cli(argv: list[str]) -> CliOptions:
    """검사할 경로와 옵션을 해석한다. targets의 값은 `-f`로 직접 지정했는지 여부다."""
    parser = argparse.ArgumentParser(
        prog="anti_claudeism.py",
        description="사전에 등록된 표현을 지정한 파일에서 찾는다. 인자 없이 실행하면 Stop 훅으로 동작한다.",
        epilog="종료 코드: 0 탐지 결과와 미사용 quote 없음, 1 탐지 결과 또는 미사용 quote 있음, 2 인자 오류나 실행 오류",
    )
    parser.add_argument(
        "-f", "--file", dest="files", type=Path, nargs="+", action="extend", default=[], metavar="PATH"
    )
    parser.add_argument(
        "-r", "--recursive", dest="directories", type=Path, nargs="+", action="extend", default=[], metavar="DIR"
    )
    parser.add_argument(
        "--project-dict",
        dest="project_dict",
        type=Path,
        default=None,
        metavar="PATH",
        help="기본 프로젝트 사전 대신 읽을 사전 파일 경로",
    )
    parser.add_argument(
        "--check-unused-quotes",
        action="store_true",
        help="프로젝트별 사전의 quote 가운데 이번 검사에서 어떤 탐지 결과도 제외하지 못한 항목을 보고한다",
    )
    args = parser.parse_args(argv)
    files = cast("list[Path]", args.files)
    directories = cast("list[Path]", args.directories)
    project_dict = cast("Path | None", args.project_dict)
    check_unused_quotes = bool(args.check_unused_quotes)
    if not files and not directories:
        parser.error("-f나 -r로 검사할 대상을 지정해야 한다")
    if check_unused_quotes and not directories:
        parser.error("--check-unused-quotes는 -r과 함께 사용해야 한다")
    for path in files:
        if not path.is_file():
            parser.error(f"파일이 아니다: {path}")
    for directory in directories:
        if not directory.is_dir():
            parser.error(f"디렉터리가 아니다: {directory}")
    resolved_project_dict: Path | None = None
    if project_dict is not None:
        if not project_dict.is_file():
            parser.error(f"파일이 아니다: {project_dict}")
        resolved_project_dict = _resolved(project_dict)

    targets = dict.fromkeys((_resolved(path) for path in files), True)
    for directory in directories:
        for path in files_under(directory):
            targets.setdefault(_resolved(path), False)
    return CliOptions(targets, resolved_project_dict, check_unused_quotes)


def _skip_reason(path: Path) -> str:
    try:
        if path.stat().st_size > MAX_FILE_BYTES:
            return "크기 상한을 넘어"
    except OSError:
        return "파일을 열지 못해"
    return "텍스트로 읽지 못해"


def cli_main(argv: list[str]) -> int:
    # stderr가 파이프로 연결되면 Python은 로케일 코드페이지로 인코딩한다. 그러면 Git Bash와 Claude Code에서 한글 오류 메시지가 깨진다.
    reconfigure = getattr(sys.stderr, "reconfigure", None)
    if callable(reconfigure):
        reconfigure(encoding="utf-8")
    options = _parse_cli(argv)
    root = project_root() or _resolved(Path.cwd())
    default_project_dict = root / ".claude" / DICTIONARY_NAME
    project_dict_path = options.project_dict or default_project_dict
    exempt_dicts = [default_project_dict]
    if options.project_dict is not None:
        exempt_dicts.append(options.project_dict)
    strict_paths: list[Path] = []
    if options.project_dict is not None:
        strict_paths.append(options.project_dict)
    elif options.check_unused_quotes and project_dict_path.exists():
        strict_paths.append(project_dict_path)
    try:
        dictionary = load_dictionary(dictionary_paths(root, options.project_dict), strict_paths=strict_paths)
    except DictionaryError:
        return EXIT_ERROR
    if not dictionary.entries:
        _warn("탐지 항목이 있는 사전이 없다")
        return EXIT_ERROR

    used_quotes: set[QuoteException] = set()
    finding_lines: list[str] = []
    for path, named in options.targets.items():
        if not named and any(_is_same_file(path, dict_path) for dict_path in exempt_dicts):
            continue
        # `-r`로 모은 이미지 같은 파일마다 경고하면 경고가 지나치게 많아지므로, 직접 지정한 파일만 경고한다.
        if named and read_text(path) is None:
            _warn(f"{_skip_reason(path)} 건너뛴다: {path}")
            continue
        findings = scan(path, dictionary.entries, dictionary.ok, dictionary.quotes, used_quotes)
        finding_lines.extend(describe(finding, root) for finding in findings)

    unused_lines: list[str] = []
    if options.check_unused_quotes:
        resolved_project_dict = _resolved(project_dict_path)
        unused_lines = [
            describe_unused_quote(quote, root)
            for quote in dictionary.quotes
            if quote.source == resolved_project_dict and quote not in used_quotes
        ]

    if not finding_lines and not unused_lines:
        return 0
    sections: list[str] = []
    if finding_lines:
        sections.append(_with_preamble(finding_lines, CLI_PREAMBLE))
    if unused_lines:
        sections.append("\n".join(unused_lines))
    _write_stdout("\n\n".join(sections))
    return EXIT_FOUND


def main(argv: list[str]) -> int:
    """인자가 없으면 Stop 훅으로, 있으면 명령줄 도구로 실행한다."""
    try:
        if not argv:
            hook_main()
            return 0
        return cli_main(argv)
    # 훅은 실패해도 턴을 차단하면 안 되므로 0으로 끝낸다. 명령줄 도구는 탐지 결과가 있을 때 쓰는 1과 구별하려고 2로 끝낸다.
    except Exception:  # noqa: BLE001
        _warn(traceback.format_exc())
        return EXIT_ERROR if argv else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
