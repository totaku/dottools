PROGRAMS := conv manga video_extractor
VERSION ?= 1.0.0
DATE := $(shell date +%Y-%m-%d)
LDFLAGS := -s -w -X tools.local/src/internal/cli.Version=$(VERSION) -X tools.local/src/internal/cli.BuildDate=$(DATE)
export CGO_CFLAGS := -O2 -g -mmacosx-version-min=13.0
export CGO_LDFLAGS := -O2 -g -mmacosx-version-min=13.0
.PHONY: build install test completions git-init

build:
	@mkdir -p .build
	@set -e; for p in $(PROGRAMS); do \
		go build -trimpath -ldflags "$(LDFLAGS)" -o ".build/$$p" "./src/$$p"; \
	done

test: build
	@sh tests/run.sh .build

install: test
	@set -e; for p in $(PROGRAMS); do \
		cp ".build/$$p" ".build/$$p.install"; mv -f ".build/$$p.install" "./$$p"; \
	done

completions:
	@mkdir -p "$(HOME)/.config/fish/completions"
	@set -e; for p in $(PROGRAMS); do \
		src="$(CURDIR)/completions/$$p.fish"; dst="$(HOME)/.config/fish/completions/$$p.fish"; \
		if [ "$$(readlink "$$dst")" != "$$src" ]; then ln -s "$$src" "$$dst"; fi; \
	done

git-init:
	@test -d .history && test ! -e .git && mv .history .git
