.PHONY: build build-and-install clean vet test test-behavior test-compare test-all

# Binary name and paths
BINARY := juju
CMD    := ./cmd/juju
SCRIPT := ./validate_ux.sh

# Default target
all: build

# ---- Build Stages ----

build:
	go build -o $(BINARY) $(CMD)

build-and-install:
	mkdir -p $(HOME)/.local/bin
	go build -o $(HOME)/.local/bin/$(BINARY) $(CMD)
	chmod +x $(HOME)/.local/bin/$(BINARY)

vet:
	go vet ./...

clean:
	rm -f $(BINARY)

# ---- Test Stages ----

# Behavioral tests only (juju self-tests, no juju binary needed)
test-behavior: build
	$(SCRIPT) --mode behavior ./$(BINARY)

# Comparison tests only (requires juju binary in PATH)
test-compare: build
	$(SCRIPT) --mode compare ./$(BINARY)

# All tests (behavioral + comparison)
test-all: build
	$(SCRIPT) --mode all ./$(BINARY)

# Alias: 'make test' runs behavioral tests (safe default, no juju dependency)
test: test-behavior
