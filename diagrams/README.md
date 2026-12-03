# Diagramas

Diagrama de arquitectura de VirtualHike escrito en [D2](https://d2lang.com).
La fuente `.d2` se versiona; los SVG/PNG generados en `build/` no.

## Uso

```bash
make diagramas            # desde la raíz: genera diagrams/build/*.svg
make -C diagrams png      # además, copias en PNG
make -C diagrams watch FILE=arquitectura.d2
make -C diagrams fmt      # formatea los .d2
```

El layout por defecto es `elk`; se puede cambiar con `LAYOUT`, por ejemplo
`make -C diagrams LAYOUT=dagre`.

## Contenido

| Archivo           | Qué muestra                                              |
| ----------------- | -------------------------------------------------------- |
| `arquitectura.d2` | Navegador, frontend, backend, PostgreSQL y Google Cloud. |

Al añadir un endpoint o un servicio, revisa `arquitectura.d2`.
