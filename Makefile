export PATH := /usr/local/go/bin:$(HOME)/go/bin:/opt/node24/bin:$(PATH)

.PHONY: gen web dist build release test dev dev-web desktop-go android android-test clean

# Regenerate Go and TS code from proto/.
gen:
	buf lint
	buf generate

# Build the web client into server/hub/webui/dist.
web:
	pnpm --filter @tether/web build

VERSION ?= $(shell \
	if tag=$$(git describe --tags --match 'v*' --exact-match 2>/dev/null); then \
		printf '%s' "$${tag#v}"; \
	elif tag=$$(git describe --tags --match 'v*' --abbrev=0 2>/dev/null); then \
		printf '%s-dev' "$${tag#v}"; \
	else \
		printf '0.0.0-dev'; \
	fi)
LDFLAGS = -X github.com/kheesu/tether/server/internal/version.Version=$(VERSION)

# Build the node program for one platform into bin/dist, where the hub finds
# the programs it installs on ssh nodes.
node-dist = cd server && CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) go build -trimpath -ldflags '$(LDFLAGS)' -o ../bin/dist/tether-node_$(1)_$(2)$(if $(filter windows,$(1)),.exe) ./cmd/tether-node

dist:
	$(call node-dist,linux,amd64)
	$(call node-dist,linux,arm64)
	$(call node-dist,darwin,amd64)
	$(call node-dist,darwin,arm64)
	$(call node-dist,windows,amd64)
	$(call node-dist,windows,arm64)

# Build into bin/: the hub with the web client embedded, the node program for
# this machine, and the node programs for ssh nodes.
build: web dist
	cd server && go build -tags embedweb -ldflags '$(LDFLAGS)' -o ../bin/ ./cmd/tether-hub
	cd server && go build -ldflags '$(LDFLAGS)' -o ../bin/ ./cmd/tether-node

# One archive per hub platform, holding the hub with the web client, this
# machine's node program and the node programs for ssh nodes.
hub-archive = rm -rf bin/pkg/tether_$(1)_$(2) && mkdir -p bin/pkg/tether_$(1)_$(2) \
	&& cd server && CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) go build -trimpath -tags embedweb -ldflags '$(LDFLAGS)' -o ../bin/pkg/tether_$(1)_$(2)/ ./cmd/tether-hub ./cmd/tether-node \
	&& cd .. && cp -r bin/dist bin/pkg/tether_$(1)_$(2)/dist \
	&& tar -C bin/pkg -czf bin/release/tether_$(VERSION)_$(1)_$(2).tar.gz tether_$(1)_$(2)

# Hub archives for macOS and Linux, standalone node binaries, and setup scripts
# in bin/release; the release workflow attaches them to the GitHub Release.
hub-release: web dist
	rm -rf bin/release && mkdir -p bin/release
	$(call hub-archive,linux,amd64)
	$(call hub-archive,linux,arm64)
	$(call hub-archive,darwin,arm64)
	$(call hub-archive,darwin,amd64)
	cp bin/dist/tether-node_* bin/release/
	cp scripts/setup.sh scripts/setup.ps1 bin/release/

# The hub archives and the Android app, in bin/release.
release: hub-release android
	cp android/app/build/outputs/apk/release/app-release.apk bin/release/tether_$(VERSION)_android.apk
	cd bin/release && rm -f SHA256SUMS && LC_ALL=C sha256sum -- * > SHA256SUMS

test:
	cd server && go vet ./... && GOOS=windows go vet ./... && TETHER_TEST_SSHD=1 go test -race ./...
	cd plugins/auto-resume && go vet ./... && GOOS=windows go vet ./... && go test -race ./...
	pnpm --filter @tether/web typecheck

# Run the hub on 127.0.0.1:47900 with a local node; pair with `make dev-web`,
# whose origin may use passkeys too.
dev: dist
	cd server && go build -o ../bin/ ./cmd/tether-node && go run ./cmd/tether-hub --node-bin ../bin/tether-node --node-dist ../bin/dist --origin http://localhost:5733

# Vite on 127.0.0.1:5733, proxying the API to the hub.
dev-web:
	pnpm --filter @tether/web dev

# Build the MyGo desktop app with the web client and bundled node binaries.
# Set DESKTOP_PLATFORM (e.g. linux/amd64,windows/amd64) to cross-build.
desktop-go: web
	./desktop-go/scripts/build.sh $(if $(DESKTOP_PLATFORM),-platform $(DESKTOP_PLATFORM))

# The Android client, shrunk like a release; needs ANDROID_HOME or
# android/local.properties.
android:
	cd android && ./gradlew :app:assembleRelease

# Drives the hub that `make build` made from the Android client's code.
android-test: build
	cd android && ./gradlew :app:testDebugUnitTest

clean:
	rm -rf bin server/hub/webui/dist desktop-go/build desktop-go/resources
