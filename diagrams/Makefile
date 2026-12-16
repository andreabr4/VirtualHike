# Diagramas D2 de VirtualHike.
# Ejecuta "make" para regenerar todos los SVG en build/.
SHELL   := /bin/bash
D2      ?= d2
LAYOUT  ?= elk
OUT     ?= build
FILE    ?= arquitectura.d2

SOURCES := $(wildcard *.d2)
TARGETS := $(patsubst %.d2,$(OUT)/%.svg,$(SOURCES))

.DEFAULT_GOAL := all

.PHONY: all svg png watch fmt fmt-check clean open

all: svg ## Genera todos los diagramas en SVG

svg: $(TARGETS) ## Genera los SVG que falten o estén desactualizados

png: $(patsubst %.d2,$(OUT)/%.png,$(SOURCES)) ## Genera además una copia en PNG

# arquitecturav2 se genera con Calibri 12 y tamaño real para Word.
$(OUT)/arquitecturav2.svg: arquitecturav2.d2 render-arquitecturav2.sh | $(OUT)
	./render-arquitecturav2.sh

$(OUT)/arquitecturav2.png: $(OUT)/arquitecturav2.svg
	@test -f $@ || ./render-arquitecturav2.sh

$(OUT)/%.svg: %.d2 | $(OUT)
	$(D2) --layout=$(LAYOUT) $< $@

$(OUT)/%.png: %.d2 | $(OUT)
	$(D2) --layout=$(LAYOUT) $< $@

$(OUT):
	mkdir -p $(OUT)

watch: | $(OUT) ## Recompila al guardar (FILE=arquitectura.d2)
	$(D2) --layout=$(LAYOUT) --watch $(FILE) $(OUT)/$(basename $(FILE)).svg

fmt: ## Formatea los archivos .d2
	$(D2) fmt $(SOURCES)

fmt-check: ## Comprueba el formato sin modificar archivos
	$(D2) fmt --check $(SOURCES)

open: | $(OUT) ## Abre el diagrama por defecto (FILE=arquitectura.d2)
	xdg-open $(OUT)/$(basename $(FILE)).svg

clean: ## Borra los diagramas generados
	rm -rf $(OUT)
