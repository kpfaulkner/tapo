# Builds, runs and tests tapo on Windows, Linux and macOS. Run `make help` for
# the list of targets.
#
# Every platform can be built from any host. CGO_ENABLED=0 is what makes that
# work without a C cross-toolchain. It is safe for the desktop app too: Ebiten,
# which guie draws with, needs no cgo on desktop platforms as of v2.10.
#
# Recipes need a POSIX shell. On Windows, make uses the sh.exe that comes with
# Git when it is on the PATH.

BIN_DIR := bin

# Programs under cmd/. tapo is the desktop app, tapoprobe the command-line probe.
COMMANDS := tapo tapoprobe

PLATFORMS := windows-amd64 windows-arm64 linux-amd64 linux-arm64 darwin-amd64 darwin-arm64

HOST_GOOS := $(shell go env GOOS)
HOST_GOARCH := $(shell go env GOARCH)

# The macOS app. SIGN is the certificate to sign it with. "-" needs none, but then
# macOS may ask for permission again after every build.
APP := $(BIN_DIR)/Tapo Energy Monitor.app
SIGN ?= -

NAME := Tapo energy monitor

# The version of a release, such as v1.2.0. Other builds show their commit.
VERSION ?=
SET_VERSION := $(if $(VERSION),-X github.com/kpfaulkner/tapo/internal/version.release=$(VERSION))

PYTHON ?= python3

# The linter has to know the version of Go in go.mod, so it is built with that, in
# this version, instead of using one that happens to be installed.
LINT_VERSION := v2.16.0
LINTER ?= $(BIN_DIR)/lint-$(LINT_VERSION)/golangci-lint$(if $(filter windows,$(HOST_GOOS)),.exe)

# Extra arguments for run and probe, e.g. make run ARGS="-interval 5s".
ARGS ?=

# $(call build,os,arch,output directory) builds every command. The Windows
# desktop app is linked as a GUI program so that it opens no console window.
define build
@mkdir -p "$(3)"
$(foreach c,$(COMMANDS),CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) go build -ldflags="$(if $(filter windows-tapo,$(1)-$(c)),-H=windowsgui) $(SET_VERSION)" -o "$(3)/$(c)$(if $(filter windows,$(1)),.exe)" ./cmd/$(c)
)
endef

.PHONY: all help app package-windows package-macos race resources build build-all windows linux darwin macos $(PLATFORMS) run probe discover test vet lint lint-version fmt check clean

all: build

help:
	@echo "make build          build for this machine into $(BIN_DIR)/"
	@echo "make build-all      build for every platform into $(BIN_DIR)/<os>-<arch>/"
	@echo "make windows        build for Windows, amd64 and arm64"
	@echo "make linux          build for Linux, amd64 and arm64"
	@echo "make macos          build for macOS, amd64 (Intel) and arm64 (Apple Silicon)"
	@echo "make app            build the macOS app into $(BIN_DIR)/, on a Mac only"
	@echo "make package-windows, make package-macos"
	@echo "                    build and pack a download, with VERSION=v1.2.0 for a release"
	@echo "make resources      renew the icon and name inside tapo.exe, after a change"
	@echo "make <os>-<arch>    build for one of: $(PLATFORMS)"
	@echo "make run            run the desktop app"
	@echo "make probe          read real plugs from the command line"
	@echo "make discover       list Tapo devices on the network, no login needed"
	@echo "make test           run the tests"
	@echo "make race           run the tests with the race detector, which needs a C compiler"
	@echo "make check          run vet and the tests"
	@echo "make lint           run golangci-lint, for every system"
	@echo "make fmt            format the code"
	@echo "make clean          delete $(BIN_DIR)/"
	@echo
	@echo "run and probe take arguments: make run ARGS=\"-interval 5s\""

build:
	$(call build,$(HOST_GOOS),$(HOST_GOARCH),$(BIN_DIR))

build-all: $(PLATFORMS)

windows linux darwin: %: %-amd64 %-arm64

macos: darwin

$(PLATFORMS):
	$(call build,$(word 1,$(subst -, ,$@)),$(word 2,$(subst -, ,$@)),$(BIN_DIR)/$@)

app:
	@test "$(HOST_GOOS)" = darwin || { echo "make app only works on a Mac, which has to sign the app"; exit 1; }
	rm -rf "$(APP)"
	mkdir -p "$(APP)/Contents/MacOS" "$(APP)/Contents/Resources"
	CGO_ENABLED=0 go build -ldflags="$(SET_VERSION)" -o "$(APP)/Contents/MacOS/tapo" ./cmd/tapo
	cp build/macos/Info.plist "$(APP)/Contents/"
	cp build/macos/AppIcon.icns "$(APP)/Contents/Resources/"
	$(if $(VERSION),plutil -replace CFBundleShortVersionString -string "$(VERSION:v%=%)" "$(APP)/Contents/Info.plist")
	$(if $(VERSION),plutil -replace CFBundleVersion -string "$(VERSION:v%=%)" "$(APP)/Contents/Info.plist")
	codesign --force --sign "$(SIGN)" "$(APP)"

# The files to download. PACKAGE is the version in their names.
PACKAGE ?= $(or $(VERSION),$(shell git rev-parse --short HEAD))
WINDOWS_ZIP = $(BIN_DIR)/tapo-$(PACKAGE)-windows-amd64.zip
MACOS_ZIP = $(BIN_DIR)/tapo-$(PACKAGE)-macos-arm64.zip

package-windows: windows-amd64
	rm -f "$(WINDOWS_ZIP)"
	$(PYTHON) -m zipfile -c "$(WINDOWS_ZIP)" $(foreach c,$(COMMANDS),$(BIN_DIR)/windows-amd64/$(c).exe)

# ditto keeps what the signature needs, which is checked as it will be unpacked.
package-macos: app
	@test "$(HOST_GOARCH)" = arm64 || { echo "make package-macos needs a Mac with Apple Silicon"; exit 1; }
	rm -rf "$(MACOS_ZIP)" "$(BIN_DIR)/unpacked"
	ditto -c -k --keepParent "$(APP)" "$(MACOS_ZIP)"
	ditto -x -k "$(MACOS_ZIP)" "$(BIN_DIR)/unpacked"
	codesign --verify --deep --strict $(BIN_DIR)/unpacked/*.app
	$(BIN_DIR)/unpacked/*.app/Contents/MacOS/tapo -version
	rm -rf "$(BIN_DIR)/unpacked"

# The icon and name that Windows shows for tapo.exe. The files this makes are
# committed, and go build picks them up, so this is only for after a change.
resources:
	cd cmd/tapo && go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64,arm64 --manifest none \
		--icon ../../internal/appicon/icon.png --original-filename tapo.exe \
		--file-description "$(NAME)" --product-name "$(NAME)" --file-version 1.0.0.0 --product-version 1.0.0.0

run:
	go run ./cmd/tapo $(ARGS)

probe:
	go run ./cmd/tapoprobe $(ARGS)

discover:
	go run ./cmd/tapoprobe -discover

test:
	go test ./...

# internal/graph only calculates, and takes minutes with the race detector.
race:
	CGO_ENABLED=1 go test -race $$(go list ./... | grep -v /internal/graph$$)

vet:
	go vet ./...

check: vet test

# Every system has code of its own. A linter that can't read the code reports no
# issues, as an old one does after an update of Go, so that is checked too.
lint: $(filter $(BIN_DIR)/%,$(LINTER))
	@for os in windows linux darwin; do \
		echo "lint for $$os"; \
		out=$$(GOOS=$$os CGO_ENABLED=0 $(LINTER) run ./... 2>&1); status=$$?; \
		echo "$$out"; \
		case "$$out" in *"typechecking error"*) \
			echo "The linter can't read the code. Does LINT_VERSION support this version of Go?"; exit 1;; \
		esac; \
		[ $$status = 0 ] || exit $$status; \
	done

$(BIN_DIR)/lint-$(LINT_VERSION)/%:
	GOBIN="$(CURDIR)/$(@D)" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION)

# For GitHub Actions, which downloads it instead.
lint-version:
	@echo $(LINT_VERSION)

fmt:
	gofmt -w cmd internal

clean:
	rm -rf $(BIN_DIR)
