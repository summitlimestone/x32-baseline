# Baseline Manager build targets. See README.md.
TAGS_LINUX := desktop,production,webkit2_41
LDFLAGS    := -s -w
OUT        := build/bin

.PHONY: linux debian windows test run install clean

linux:            ## Build for this Linux machine
	go build -tags $(TAGS_LINUX) -ldflags "$(LDFLAGS)" -o $(OUT)/baseline-manager .

debian:           ## Build a binary for the Debian workstation (needs podman or docker)
	packaging/build-debian.sh

windows:          ## Cross-compile a Windows .exe (needs WebView2, built into Windows 10/11)
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags desktop,production -ldflags "$(LDFLAGS) -H windowsgui" -o $(OUT)/baseline-manager.exe .

test:
	go test ./...

run: linux
	BASELINE_REPO=$(abspath ..) $(OUT)/baseline-manager

install:          ## Install for the current user and add to the app menu
	packaging/install.sh

clean:
	rm -rf build/bin
