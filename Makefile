FG_BOLD := \033[1m
FG_BLACK := \033[30m
FG_WHITE := \033[97m
BG_GREEN := \033[42m
BG_YELLOW := \033[43m
BG_BLUE := \033[44m
BG_PINK := \033[45m
RESET := \033[0m

.PHONY: format test statusline agy-hook codex-hook claude-queue copilot-queue

GO_MODULES := statusline agy-hook codex-hook claude-queue copilot-queue

# 고치면서 검사한다. 확장자별 파일이 없어도 오류 없이 넘어간다.
format:
	@echo -e "\n$(BG_BLUE)$(FG_WHITE)$(FG_BOLD) prettier $(RESET)\n"
	@npx --yes prettier --write --no-error-on-unmatched-pattern "**/*.md" "**/*.json" "**/*.yml" "**/*.yaml"
	@echo -e "\n$(BG_BLUE)$(FG_WHITE)$(FG_BOLD) ruff check --fix $(RESET)"
	@uv run ruff check --fix
	@echo -e "\n$(BG_GREEN)$(FG_WHITE)$(FG_BOLD) ruff format $(RESET)"
	@uv run ruff format
	@echo -e "\n$(BG_YELLOW)$(FG_BLACK)$(FG_BOLD) pyright $(RESET)\n"
	@uv run pyright
	@echo -e "\n$(BG_PINK)$(FG_WHITE)$(FG_BOLD) pytest $(RESET)\n"
	@uv run pytest
	@echo -e "\n$(BG_GREEN)$(FG_WHITE)$(FG_BOLD) gofmt -w $(RESET)\n"
	@gofmt -w $(GO_MODULES)
	@echo -e "\n$(BG_YELLOW)$(FG_BLACK)$(FG_BOLD) go vet $(RESET)\n"
	@for m in $(GO_MODULES); do (cd $$m && go vet ./...) || exit 1; done
	@echo -e "\n$(BG_PINK)$(FG_WHITE)$(FG_BOLD) go test $(RESET)\n"
	@for m in $(GO_MODULES); do (cd $$m && go test ./...) || exit 1; done
	@echo -e "\n$(BG_GREEN)$(FG_WHITE)$(FG_BOLD) claude plugin validate $(RESET)\n"
	@claude plugin validate .
	@echo -e "\n$(BG_YELLOW)$(FG_BLACK)$(FG_BOLD) anti-claudeism $(RESET)\n"
	@uv run python plugins/project-skills-bootstrap/skills/bootstrap-anti-claudeism/anti_claudeism.py -r . --check-unused-quotes

# 고치지 않고 검사만 한다.
test:
	@echo -e "\n$(BG_BLUE)$(FG_WHITE)$(FG_BOLD) ruff check $(RESET)"
	@uv run ruff check
	@echo -e "\n$(BG_YELLOW)$(FG_BLACK)$(FG_BOLD) pyright $(RESET)\n"
	@uv run pyright
	@echo -e "\n$(BG_PINK)$(FG_WHITE)$(FG_BOLD) pytest $(RESET)\n"
	@uv run pytest
	@echo -e "\n$(BG_GREEN)$(FG_WHITE)$(FG_BOLD) gofmt -l $(RESET)\n"
	@unformatted="$$(gofmt -l $(GO_MODULES))"; if [ -n "$$unformatted" ]; then echo "$$unformatted"; exit 1; fi
	@echo -e "\n$(BG_YELLOW)$(FG_BLACK)$(FG_BOLD) go vet $(RESET)\n"
	@for m in $(GO_MODULES); do (cd $$m && go vet ./...) || exit 1; done
	@echo -e "\n$(BG_PINK)$(FG_WHITE)$(FG_BOLD) go test $(RESET)\n"
	@for m in $(GO_MODULES); do (cd $$m && go test ./...) || exit 1; done
	@echo -e "\n$(BG_GREEN)$(FG_WHITE)$(FG_BOLD) claude plugin validate $(RESET)\n"
	@claude plugin validate .

# build/statusline을 빌드한다. Windows에서는 go env GOEXE가 .exe 확장자를 붙인다.
statusline:
	@cd statusline && go build -o "../build/statusline$$(go env GOEXE)" .

# agy-hook을 ~/.local/bin에 설치한다.
agy-hook:
	@cd agy-hook && go build -o "$(HOME)/.local/bin/agy-hook$$(go env GOEXE)" .

# codex-hook을 ~/.local/bin에 설치한다.
codex-hook:
	@cd codex-hook && go build -o "$(HOME)/.local/bin/codex-hook$$(go env GOEXE)" .

# claude-queue를 ~/.local/bin에 설치한다.
claude-queue:
	@cd claude-queue && go build -o "$(HOME)/.local/bin/claude-queue$$(go env GOEXE)" .

# copilot-queue를 ~/.local/bin에 설치한다.
copilot-queue:
	@cd copilot-queue && go build -o "$(HOME)/.local/bin/copilot-queue$$(go env GOEXE)" .
