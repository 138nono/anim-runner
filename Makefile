BINARY := bin/anim-runner
CMD_PKG := ./cmd/anim-runner

.PHONY: build build-cross test test-race lint fmt check clean

build:
	mkdir -p $(dir $(BINARY))
	go build -o $(BINARY) $(CMD_PKG)

build-cross:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /dev/null $(CMD_PKG)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /dev/null $(CMD_PKG)
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null $(CMD_PKG)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null $(CMD_PKG)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null $(CMD_PKG)
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null $(CMD_PKG)

test:
	go test ./...

test-race:
	go test -race ./...

lint:
	golangci-lint run

fmt:
	gofmt -w .

check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files found (run 'make fmt'):"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...
	$(MAKE) test
	$(MAKE) lint

clean:
	rm -rf bin dist anim-runner anim-runner.exe coverage.out coverage.html
