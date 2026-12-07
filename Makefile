.PHONY: test

# Every check: go vet, then the Go tests with the race detector, next to a
# throwaway Postgres that scripts/with-postgres.sh starts and removes.
test:
	go vet ./...
	./scripts/with-postgres.sh go test -race ./...
