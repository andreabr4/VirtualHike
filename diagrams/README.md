# Diagramas

Diagramas de VirtualHike escritos en [D2](https://d2lang.com).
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

| Archivo               | Qué muestra                                                      |
| --------------------- | ---------------------------------------------------------------- |
| `arquitectura.d2`     | Navegador, frontend, backend, PostgreSQL y Google Cloud.         |
| `entidad-relacion.d2` | Tablas, claves y relaciones 1:N del esquema de la base de datos. |
| `modelo-datos.d2`     | Columnas y restricciones de cada tabla.                          |
| `flujo-oauth.d2`      | Inicio de sesión con Google (OAuth 2.0 + PKCE).                  |
| `flujo-peticion.d2`   | Recorrido de una petición HTTP en producción y en desarrollo.    |
| `flujo-progreso.d2`   | Cálculo del avance de la ruta a partir de los pasos reales.      |

Al añadir un endpoint, una tabla o un servicio, revisa el diagrama
correspondiente.
