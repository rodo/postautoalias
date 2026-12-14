.PHONY: build test vet fmt tidy clean

BIN := bin/postautoalias

build:
	CGO_ENABLED=0 go build -o $(BIN) ./cmd/postautoalias

test:
	go test -race -count=1 ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

tidy:
	go mod tidy

clean:
	rm -rf bin
