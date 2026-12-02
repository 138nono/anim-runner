BINARY := bin/anim-runner
CMD_PKG := ./cmd/anim-runner

.PHONY: build test test-race lint fmt check clean

build:
	mkdir -p $(dir $(BINARY))
	go build -o $(BINARY) $(CMD_PKG)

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
	rm -rf bin anim-runner coverage.out coverage.html
