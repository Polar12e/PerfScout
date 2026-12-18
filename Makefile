.PHONY: build check smoke benchstat
build:
	go build -o bin/perfscout .
	go build -o bin/search ./cmd/search
check:
	go vet ./...
	go test ./...
smoke:
	go test -count=1 -tags=integration -run '^TestPipeline' .
benchstat:
	go build -o bin/benchstat golang.org/x/perf/cmd/benchstat
