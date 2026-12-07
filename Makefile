# A tag v0.1.0 is version 0.1.0; between tags, the commit.
VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty 2>/dev/null || echo dev))
LDFLAGS  = -s -w -X main.version=$(VERSION)

# Configuration lives in the project root: providers.json and the .env next to it (neither is committed;
# templates are the *.example files).
PROVIDERS ?= $(CURDIR)/providers.json

# Development instance: another port and a throwaway database, leaving the Loom in use alone.
DEV_ADDR ?= 127.0.0.1:8489
DEV_DIR  ?= $(or $(TMPDIR),/tmp)/loom-dev

.PHONY: build test run dev package strings dmg release install update clean

# The gateway and the command line: pure Go, no cgo, a single static binary.
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/loom ./cmd/loom

# Before a commit (there is no CI: Loom is built and run on the Mac only): both sides' tests, and the Go code
# formatted and clean by vet and staticcheck (its version pinned; staticcheck.conf says which checks are off and why).
STATICCHECK = honnef.co/go/tools/cmd/staticcheck@v0.8.2

# When SwiftPM builds without Xcode's swiftbuild service, Loom_Loom.bundle has no compiled .lproj directories.
# Compile Localizable.xcstrings into Contents/Resources (if a CFBundle) or the flat bundle root only when needed,
# never writing loose files into a CFBundle root where codesign forbids unsealed contents.
COMPILE_XCSTRINGS = b=$(1); r=$$b; [ -d "$$b/Contents/Resources" ] && r=$$b/Contents/Resources; \
	if [ ! -d "$$r/zh-Hans.lproj" ] || [ -f "$$r/Localizable.xcstrings" ]; then rm -f "$$r/Localizable.xcstrings" && xcrun xcstringstool compile macos/Sources/Localizable.xcstrings --output-directory "$$r"; fi

test:
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; echo "not formatted: run gofmt -w on the files above"; exit 1; }
	go vet ./...
	go run $(STATICCHECK) ./...
	go test ./...
	swift build --package-path macos
	@$(call COMPILE_XCSTRINGS,macos/.build/debug/Loom_Loom.bundle)
	swift test --package-path macos

# Real use: default port 8488, database at the default LOOM_DB location.
run: build
	LOOM_PROVIDERS=$(PROVIDERS) ./bin/loom serve

dev:
	@mkdir -p $(DEV_DIR)
	LOOM_PROVIDERS=$(PROVIDERS) LOOM_ADDR=$(DEV_ADDR) LOOM_DB=$(DEV_DIR)/loom.db LOOM_DEBUG=1 \
		go run ./cmd/loom serve

# macOS: bin/Loom.app, the SwiftUI app in macos/ (the menu bar panel and the main window) with the gateway as its
# helper, Contents/Helpers/loom, the logos it draws, its Chinese (Loom_Loom.bundle), its accent colour (Assets.xcassets) and
# its icon made from doc/logo.png;
# signed ad hoc.
# Opened from the Finder it gets no LOOM_* settings, so it reads ~/.config/loom/providers.json.
APP     := bin/Loom.app
ICONSET := bin/Loom.iconset

package: build
	swift build -c release --package-path macos
	rm -rf $(APP) $(ICONSET)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Helpers $(APP)/Contents/Resources/logos $(APP)/Contents/Resources/fonts $(ICONSET)
	cp macos/.build/release/Loom $(APP)/Contents/MacOS/Loom
	cp bin/loom $(APP)/Contents/Helpers/loom
	cp internal/logos/*.svg $(APP)/Contents/Resources/logos/
	cp macos/Resources/Fonts/*.ttf $(APP)/Contents/Resources/fonts/
	cp -R macos/.build/release/Loom_Loom.bundle $(APP)/Contents/Resources/
	@$(call COMPILE_XCSTRINGS,$(APP)/Contents/Resources/Loom_Loom.bundle)
	xcrun actool macos/Resources/Assets.xcassets --compile $(APP)/Contents/Resources --platform macosx \
		--minimum-deployment-target 26.0 --output-partial-info-plist bin/assets.plist >/dev/null
	sed 's/@VERSION@/$(VERSION)/g' packaging/macos/Info.plist > $(APP)/Contents/Info.plist
	for s in 16 32 128 256 512; do \
		sips -z $$s $$s doc/logo.png --out $(ICONSET)/icon_$${s}x$${s}.png >/dev/null; \
		if [ $$s -lt 512 ]; then sips -z $$((s*2)) $$((s*2)) doc/logo.png --out $(ICONSET)/icon_$${s}x$${s}@2x.png >/dev/null; fi; \
	done
	iconutil -c icns $(ICONSET) -o $(APP)/Contents/Resources/Loom.icns
	rm -rf $(ICONSET)
	codesign --force --sign - $(APP)/Contents/Helpers/loom
	codesign --force --sign - $(APP)

# Localizable.xcstrings takes the strings the code's L("…") and Text("…") now have, marking the ones gone stale (the
# build writes their .stringsdata beside its objects, or persistently into macos/.build/stringsdata without swiftbuild).
# A new one then needs its zh-Hans, or shouldTranslate false.
strings:
	@mkdir -p $(CURDIR)/macos/.build/stringsdata
	swift build --package-path macos -Xswiftc -emit-localized-strings -Xswiftc -emit-localized-strings-path -Xswiftc $(CURDIR)/macos/.build/stringsdata
	@files="$$(find macos/.build/out/Intermediates.noindex -path '*Debug*' -name '*.stringsdata' 2>/dev/null)"; \
	if [ -z "$$files" ]; then files="$$(find macos/.build/stringsdata -name '*.stringsdata' 2>/dev/null)"; fi; \
	xcrun xcstringstool sync macos/Sources/Localizable.xcstrings --stringsdata $$files

# macOS: bin/Loom-<version>.dmg with a styled drag-to-Applications Finder layout (via dmgbuild).
DMG := bin/Loom-$(VERSION).dmg

dmg: package
	rm -f $(DMG)
	@if command -v dmgbuild >/dev/null 2>&1; then \
		dmgbuild -s packaging/macos/dmg_settings.py -D app=$(APP) -D icon=$(APP)/Contents/Resources/Loom.icns "Loom" $(DMG); \
	elif command -v uvx >/dev/null 2>&1; then \
		uvx --from dmgbuild dmgbuild -s packaging/macos/dmg_settings.py -D app=$(APP) -D icon=$(APP)/Contents/Resources/Loom.icns "Loom" $(DMG); \
	else \
		python3 -m dmgbuild -s packaging/macos/dmg_settings.py -D app=$(APP) -D icon=$(APP)/Contents/Resources/Loom.icns "Loom" $(DMG); \
	fi
	@echo $(DMG)

# macOS: bin/release/ with arm64 zip (in-app updates), dmg, SHA256SUMS.txt, and latest.json.
# Pass PUBLISH=1 to tag and publish via gh release create.
release:
	VERSION="$(VERSION)" NOTES="$(NOTES)" PUBLISH="$(PUBLISH)" sh scripts/release.sh

# macOS: the app in /Applications, and the loom command in ~/.local/bin.
install: package
	rm -rf /Applications/Loom.app
	cp -R $(APP) /Applications/
	mkdir -p $(HOME)/.local/bin
	ln -sf /Applications/Loom.app/Contents/Helpers/loom $(HOME)/.local/bin/loom

# macOS: pull, reinstall, and restart the app. Every Loom running quits first (each stops the gateway it started),
# then one starts: through launchd when it opens at login, the login item read afresh (launchd keeps the one it read
# at login, which may be an older app's; kickstart would start that), else by opening it.
LOGIN_ITEM := $(HOME)/Library/LaunchAgents/io.github.zynoo71.loom.plist

update:
	git pull --ff-only
	$(MAKE) install
	@pkill -x Loom || true; while pgrep -x Loom >/dev/null; do sleep 0.2; done
	@if [ -f $(LOGIN_ITEM) ]; then \
		launchctl bootout gui/$$(id -u)/io.github.zynoo71.loom 2>/dev/null || true; \
		launchctl bootstrap gui/$$(id -u) $(LOGIN_ITEM); \
	else \
		open /Applications/Loom.app; \
	fi
	@echo "Loom updated to $$(/Applications/Loom.app/Contents/Helpers/loom version)"

clean:
	rm -rf bin macos/.build
