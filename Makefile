# Tool versions, pinned here and nowhere else.
GOVULNCHECK_VERSION := v1.11.0
CYCLONEDX_GOMOD_VERSION := v1.12.0

CYCLONEDX_GOMOD := go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@$(CYCLONEDX_GOMOD_VERSION)

COMMONBUILDARGS := CGO_ENABLED=0
GOBUILD := go build -trimpath -ldflags="-s -w"

.PHONY: darwin-amd64
darwin-amd64:
	cd cmd/kubectl-cost && ${COMMONBUILDARGS} GOOS=darwin GOARCH=amd64 ${GOBUILD} -o kubectl-cost-darwin-amd64
	tar --transform 's|.*kubectl-cost-darwin-amd64|kubectl-cost|' \
		-czf cmd/kubectl-cost/kubectl-cost-darwin-amd64.tar.gz \
		cmd/kubectl-cost/kubectl-cost-darwin-amd64 \
		LICENSE

.PHONY: darwin-arm64
darwin-arm64:
	cd cmd/kubectl-cost && ${COMMONBUILDARGS} GOOS=darwin GOARCH=arm64 ${GOBUILD} -o kubectl-cost-darwin-arm64
	tar --transform 's|.*kubectl-cost-darwin-arm64|kubectl-cost|' \
		-czf cmd/kubectl-cost/kubectl-cost-darwin-arm64.tar.gz \
		cmd/kubectl-cost/kubectl-cost-darwin-arm64 \
		LICENSE

.PHONY: linux-amd64
linux-amd64:
	cd cmd/kubectl-cost && ${COMMONBUILDARGS} GOOS=linux GOARCH=amd64 ${GOBUILD} -o kubectl-cost-linux-amd64
	tar --transform 's|.*kubectl-cost-linux-amd64|kubectl-cost|' \
		-czf cmd/kubectl-cost/kubectl-cost-linux-amd64.tar.gz \
		cmd/kubectl-cost/kubectl-cost-linux-amd64 \
		LICENSE

.PHONY: windows-amd64
windows-amd64:
	cd cmd/kubectl-cost && ${COMMONBUILDARGS} GOOS=windows GOARCH=amd64 ${GOBUILD} -o kubectl-cost-windows-amd64
	tar --transform 's|.*kubectl-cost-windows-amd64|kubectl-cost|' \
		-czf cmd/kubectl-cost/kubectl-cost-windows-amd64.tar.gz \
		cmd/kubectl-cost/kubectl-cost-windows-amd64 \
		LICENSE

.PHONY: sbom
sbom:
	$(CYCLONEDX_GOMOD) mod -licenses -std -json -output cmd/kubectl-cost/kubectl-cost-sbom.cdx.json .

.PHONY: release
release: darwin-amd64 darwin-arm64 linux-amd64 windows-amd64 sbom
	cd cmd/kubectl-cost && sha256sum \
		kubectl-cost-darwin-amd64.tar.gz \
		kubectl-cost-darwin-arm64.tar.gz \
		kubectl-cost-linux-amd64.tar.gz \
		kubectl-cost-windows-amd64.tar.gz \
		> kubectl-cost-checksums.txt
	cat cmd/kubectl-cost/kubectl-cost-checksums.txt

.PHONY: build
build:
	cd cmd/kubectl-cost && ${COMMONBUILDARGS} ${GOBUILD} -o kubectl-cost

.PHONY: test
test:
	go test ./...

.PHONY: vet
vet:
	go vet ./...

.PHONY: vulncheck
vulncheck: # scan every released OS, as each builds different code
	GOBIN=$(CURDIR)/.tools go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	for os in linux darwin windows; do \
		echo "== $$os"; \
		GOOS=$$os CGO_ENABLED=0 $(CURDIR)/.tools/govulncheck ./... || exit 1; \
	done

.PHONY: install
install: build
	chmod +x ./cmd/kubectl-cost/kubectl-cost
	cp ./cmd/kubectl-cost/kubectl-cost ~/go/bin/kubectl-cost
