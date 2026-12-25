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

# Extra arguments for run and probe, e.g. make run ARGS="-interval 5s".
ARGS ?=

# $(call build,os,arch,output directory) builds every command. The Windows
# desktop app is linked as a GUI program so that it opens no console window.
define build
@mkdir -p "$(3)"
$(foreach c,$(COMMANDS),CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) go build $(if $(filter windows-tapo,$(1)-$(c)),-ldflags="-H=windowsgui") -o "$(3)/$(c)$(if $(filter windows,$(1)),.exe)" ./cmd/$(c)
)
endef

.PHONY: all help app resources build build-all windows linux darwin macos $(PLATFORMS) run probe discover test vet lint fmt check clean

all: build

help:
	@echo "make build          build for this machine into $(BIN_DIR)/"
	@echo "make build-all      build for every platform into $(BIN_DIR)/<os>-<arch>/"
	@echo "make windows        build for Windows, amd64 and arm64"
	@echo "make linux          build for Linux, amd64 and arm64"
	@echo "make macos          build for macOS, amd64 (Intel) and arm64 (Apple Silicon)"
	@echo "make app            build the macOS app into $(BIN_DIR)/, on a Mac only"
	@echo "make resources      renew the icon and name inside tapo.exe, after a change"
	@echo "make <os>-<arch>    build for one of: $(PLATFORMS)"
	@echo "make run            run the desktop app"
	@echo "make probe          read real plugs from the command line"
	@echo "make discover       list Tapo devices on the network, no login needed"
	@echo "make test           run the tests"
	@echo "make check          run vet and the tests"
	@echo "make lint           run golangci-lint"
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
	CGO_ENABLED=0 go build -o "$(APP)/Contents/MacOS/tapo" ./cmd/tapo
	cp build/macos/Info.plist "$(APP)/Contents/"
	cp build/macos/AppIcon.icns "$(APP)/Contents/Resources/"
	codesign --force --sign "$(SIGN)" "$(APP)"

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

vet:
	go vet ./...

check: vet test

lint:
	golangci-lint run ./...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf $(BIN_DIR)
