# Makefile raíz: orquesta Docker Compose y los subproyectos.
# Ejecuta "make help" para ver todas las tareas disponibles.
SHELL   := /bin/bash
COMPOSE ?= docker compose
SERVICE ?=

.DEFAULT_GOAL := help

.PHONY: help env build build-nc build-backend build-frontend up start down stop restart logs logs-db logs-backend logs-frontend ps config db-shell db-reset install test test-backend test-frontend test-cover lint lint-backend lint-frontend fmt fmt-check check dev-backend dev-frontend diagramas diagramas-watch clean clean-all

help: ## Muestra las tareas disponibles
	@awk 'BEGIN {FS = ":.*?## "}; /^[a-zA-Z0-9_-]+:.*?## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# ---------------------------------------------------------------------------
# Entorno
# ---------------------------------------------------------------------------

env: .env ## Crea .env a partir de .env.example si no existe

.env:
	@cp .env.example .env
	@echo "Creado .env a partir de .env.example; revisa GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET y SESSION_SECRET."

# ---------------------------------------------------------------------------
# Docker Compose
# ---------------------------------------------------------------------------

build: ## Construye las imágenes Docker de backend y frontend
	$(COMPOSE) build

build-nc: ## Construye las imágenes sin usar la caché
	$(COMPOSE) build --no-cache

build-backend: ## Construye solo la imagen del backend
	$(COMPOSE) build backend

build-frontend: ## Construye solo la imagen del frontend
	$(COMPOSE) build frontend

up: .env ## Levanta todo el stack y reconstruye las imágenes
	$(COMPOSE) up -d --build

start: .env ## Levanta el stack sin reconstruir las imágenes
	$(COMPOSE) up -d

down: ## Para y elimina los contenedores (conserva los datos)
	$(COMPOSE) down

stop: ## Detiene los contenedores sin eliminarlos
	$(COMPOSE) stop

restart: ## Reinicia los servicios (docker compose restart)
	$(COMPOSE) restart $(SERVICE)

logs: ## Sigue los logs (SERVICE=backend|frontend|db para filtrar)
	$(COMPOSE) logs -f --tail=100 $(SERVICE)

logs-db: ## Sigue los logs de PostgreSQL
	$(COMPOSE) logs -f --tail=100 db

logs-backend: ## Sigue los logs del backend
	$(COMPOSE) logs -f --tail=100 backend

logs-frontend: ## Sigue los logs del frontend
	$(COMPOSE) logs -f --tail=100 frontend

ps: ## Muestra el estado de los servicios
	$(COMPOSE) ps

config: ## Valida y muestra la configuración de Compose
	$(COMPOSE) config

db-shell: ## Abre una consola psql en el contenedor de PostgreSQL
	$(COMPOSE) exec db sh -c 'psql -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"'

db-reset: ## Borra el volumen de la BD y la vuelve a crear (¡pierde datos!)
	@read -r -p "Se borrará la base de datos. ¿Continuar? [y/N] " ans; \
	if [ "$$ans" != "y" ] && [ "$$ans" != "Y" ]; then echo "Cancelado."; exit 1; fi
	$(COMPOSE) down -v
	$(COMPOSE) up -d db

# ---------------------------------------------------------------------------
# Dependencias y calidad de código
# ---------------------------------------------------------------------------

install: ## Instala dependencias (Go modules y npm)
	$(MAKE) -C backend deps
	$(MAKE) -C frontend install

test: ## Ejecuta los tests unitarios de backend y frontend
	$(MAKE) -C backend test
	$(MAKE) -C frontend test

test-backend: ## Ejecuta los tests del backend
	$(MAKE) -C backend test

test-frontend: ## Ejecuta los tests del frontend (si existen)
	$(MAKE) -C frontend test

test-cover: ## Ejecuta los tests del backend con cobertura
	$(MAKE) -C backend cover

lint: ## Ejecuta los linters de backend y frontend
	$(MAKE) -C backend lint
	$(MAKE) -C frontend lint

lint-backend: ## Ejecuta golangci-lint / go vet
	$(MAKE) -C backend lint

lint-frontend: ## Ejecuta ESLint
	$(MAKE) -C frontend lint

fmt: ## Formatea backend (gofmt) y frontend (Prettier)
	$(MAKE) -C backend fmt
	$(MAKE) -C frontend fmt

fmt-check: ## Comprueba el formato sin modificar archivos
	$(MAKE) -C backend fmt-check
	$(MAKE) -C frontend fmt-check

check: fmt-check lint test ## Comprueba formato, linters y tests (ideal antes de commitear)

# ---------------------------------------------------------------------------
# Diagramas (D2)
# ---------------------------------------------------------------------------

diagramas: ## Genera los diagramas D2 en diagrams/build/
	$(MAKE) -C diagrams

diagramas-watch: ## Recompila un diagrama al guardar (FILE=arquitectura.d2)
	$(MAKE) -C diagrams watch FILE=$(or $(FILE),arquitectura.d2)

# ---------------------------------------------------------------------------
# Desarrollo local (sin Docker)
# ---------------------------------------------------------------------------

dev-backend: ## Ejecuta el backend con "go run"
	$(MAKE) -C backend run

dev-frontend: ## Ejecuta el frontend con Vite
	$(MAKE) -C frontend dev

# ---------------------------------------------------------------------------
# Limpieza
# ---------------------------------------------------------------------------

clean: ## Para el stack y limpia artefactos locales (conserva datos)
	$(COMPOSE) down --remove-orphans
	$(MAKE) -C backend clean
	$(MAKE) -C frontend clean

clean-all: ## Elimina contenedores, volúmenes, imágenes locales y artefactos
	@read -r -p "Se borrarán la base de datos y las imágenes locales. ¿Continuar? [y/N] " ans; \
	if [ "$$ans" != "y" ] && [ "$$ans" != "Y" ]; then echo "Cancelado."; exit 1; fi
	$(COMPOSE) down -v --rmi local --remove-orphans
	$(MAKE) -C backend clean
	$(MAKE) -C frontend clean-all
