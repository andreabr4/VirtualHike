# Makefile del frontend (React + Vite)
NPM ?= npm

.DEFAULT_GOAL := help

.PHONY: help install dev build preview lint lint-fix typecheck test fmt fmt-check clean clean-all

help: ## Muestra las tareas disponibles
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

node_modules: package.json package-lock.json
	$(NPM) ci

install: node_modules ## Instala las dependencias con "npm ci"

dev: node_modules ## Arranca Vite en modo desarrollo
	$(NPM) run dev

build: node_modules ## Compila el frontend en dist/
	$(NPM) run build

preview: build ## Sirve la compilación de producción
	$(NPM) run preview

lint: node_modules ## Ejecuta ESLint
	$(NPM) run lint

lint-fix: node_modules ## Ejecuta ESLint y corrige lo que pueda
	$(NPM) run lint -- --fix

typecheck: node_modules ## Comprueba los tipos con TypeScript
	$(NPM) run typecheck

test: node_modules ## Ejecuta los tests (si existe el script "test")
	$(NPM) run test --if-present

fmt: node_modules ## Formatea el código con Prettier
	$(NPM) run format

fmt-check: node_modules ## Comprueba el formato con Prettier
	$(NPM) run format:check

clean: ## Elimina los artefactos de compilación
	rm -rf dist node_modules/.tmp

clean-all: clean ## Elimina también node_modules
	rm -rf node_modules
