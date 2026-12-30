# Makefile del backend (Go)
GO       ?= go
BINARY   ?= bin/server
COVERAGE ?= coverage.out
GOLANGCI ?= golangci-lint

.DEFAULT_GOAL := help

.PHONY: help deps build run test test-v test-race cover cover-html bench fmt fmt-check vet lint tidy tidy-check clean

help: ## Muestra las tareas disponibles
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

deps: ## Descarga las dependencias de Go
	$(GO) mod download

build: ## Compila el servidor en bin/server
	@mkdir -p $(dir $(BINARY))
	$(GO) build -trimpath -o $(BINARY) ./cmd/server

run: ## Ejecuta el servidor en local con "go run"
	$(GO) run ./cmd/server

test: ## Ejecuta los tests unitarios
	$(GO) test ./...

test-v: ## Ejecuta los tests con salida detallada
	$(GO) test -v ./...

test-race: ## Ejecuta los tests con el detector de carreras
	$(GO) test -race ./...

cover: ## Ejecuta los tests y muestra la cobertura por función
	$(GO) test -coverprofile=$(COVERAGE) -covermode=atomic ./...
	$(GO) tool cover -func=$(COVERAGE)

cover-html: cover ## Genera el informe de cobertura en HTML
	$(GO) tool cover -html=$(COVERAGE) -o coverage.html
	@echo "Informe generado en backend/coverage.html"

bench: ## Ejecuta los benchmarks
	$(GO) test -bench=. -benchmem ./...

fmt: ## Formatea el código con gofmt
	gofmt -s -w .

fmt-check: ## Comprueba que el código está formateado (falla si no)
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then \
		echo "Archivos sin formatear:"; \
		echo "$$files"; \
		exit 1; \
	fi

vet: ## Analiza el código con "go vet"
	$(GO) vet ./...

lint: ## Ejecuta golangci-lint (o "go vet" si no está instalado)
	@if command -v $(GOLANGCI) >/dev/null 2>&1; then \
		echo "Ejecutando $(GOLANGCI)..."; \
		$(GOLANGCI) run; \
	else \
		echo "golangci-lint no está instalado; usando 'go vet' como alternativa."; \
		echo "Instálalo con: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"; \
		$(GO) vet ./...; \
	fi

tidy: ## Ordena y limpia go.mod / go.sum
	$(GO) mod tidy

tidy-check: ## Verifica que go.mod / go.sum estén actualizados
	$(GO) mod tidy
	@git diff --exit-code -- go.mod go.sum \
		|| (echo "go.mod/go.sum estaban desactualizados; revisa los cambios."; exit 1)

clean: ## Elimina binarios e informes generados
	rm -rf bin $(COVERAGE) coverage.html
