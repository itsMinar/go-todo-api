.PHONY: run build test lint docker-up docker-down

APP     = todo-api
CMD     = ./cmd/server
BINARY  = ./bin/$(APP)

## run: start the server (requires .env loaded)
run:
	go run $(CMD)

## build: compile to ./bin/todo-api
build:
	mkdir -p bin
	go build -ldflags="-w -s" -o $(BINARY) $(CMD)

## test: run all tests
test:
	go test ./... -v -race -count=1

## lint: run go vet
lint:
	go vet ./...

## tidy: tidy and verify modules
tidy:
	go mod tidy
	go mod verify

## docker-up: start postgres + api via docker compose
docker-up:
	docker compose up --build -d

## docker-down: stop and remove containers
docker-down:
	docker compose down -v

## db-up: start only postgres
db-up:
	docker compose up postgres -d

## generate-secret: print a random JWT secret
generate-secret:
	openssl rand -hex 64
