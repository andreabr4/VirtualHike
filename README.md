# VirtualHike

Proyecto intermodular final del grado superior Desarrollo de Aplicaciones Web.

## Backend y frontend

```bash
cp .env.example .env          # solo la primera vez
docker compose up -d --build
```

- Frontend: <http://localhost:3000> (o el valor de `FRONTEND_PORT` en `.env`)
- Backend: <http://localhost:8080> (o el valor de `BACKEND_PORT` en `.env`)

Las imágenes `virtualhike-backend` y `virtualhike-frontend` se construyen en local
a partir de sus `Dockerfile`; no están publicadas en ningún registro. Por eso el
`docker-compose.yml` fija `pull_policy: never` y `--build` reconstruye las imágenes
cuando cambia el código.

## Tareas habituales (Makefiles)

Hay un `Makefile` en la raíz y otro en `backend/` y `frontend/`. Ejecuta
`make help` para ver todas las tareas disponibles.

| Comando | Descripción |
| --- | --- |
| `make up` | Levanta el stack y reconstruye las imágenes |
| `make start` / `make down` | Levanta sin reconstruir / para y elimina contenedores |
| `make build` | Construye las imágenes Docker |
| `make logs` | Sigue los logs (`make logs SERVICE=backend`) |
| `make ps` | Estado de los servicios |
| `make db-shell` | Abre `psql` en el contenedor de PostgreSQL |
| `make db-reset` | Recrea la base de datos (borra los datos) |
| `make test` | Tests unitarios de backend y frontend |
| `make lint` | Linters de backend (`golangci-lint`/`go vet`) y frontend (ESLint) |
| `make fmt` | Formatea con `gofmt` y Prettier |
| `make check` | Formato + linters + tests (ideal antes de commitear) |
| `make install` | Instala dependencias de Go y npm |
| `make dev-backend` / `make dev-frontend` | Ejecuta cada servicio en local |
| `make diagramas` | Genera los diagramas D2 en `diagrams/build/` |

`golangci-lint` es opcional: si no está instalado, `make lint` usa `go vet`.
Para instalarlo:

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
```

## Autenticación con Google

El backend implementa el flujo OAuth 2.0 (con PKCE y `state`) contra Google y
mantiene la sesión en una cookie `HttpOnly` firmada con JWT.

### 1. Crear las credenciales en Google Cloud

1. Crea un proyecto en <https://console.cloud.google.com>.
2. Configura la pantalla de consentimiento (*OAuth consent screen*) como
   **External** y añade tu cuenta como *test user* mientras la app esté en modo
   pruebas.
3. En **APIs & Services → Library**, habilita **Google Health API**.
4. En la pantalla de consentimiento, abre **Data Access** y añade el permiso
   `https://www.googleapis.com/auth/googlehealth.activity_and_fitness.readonly`.
   Es el scope de sólo lectura que usa VirtualHike para consultar pasos y
   distancia.
5. En **Credentials → Create credentials → OAuth client ID**, elige
   **Web application** y registra:
   - *Authorized JavaScript origins*: `http://localhost:3000`
   - *Authorized redirect URIs*: `http://localhost:3000/api/auth/google/callback`

### 2. Configurar las variables de entorno

Rellena en `.env` (puedes partir de `.env.example`):

```bash
GOOGLE_CLIENT_ID=xxxx.apps.googleusercontent.com
GOOGLE_CLIENT_SECRET=xxxx
GOOGLE_REDIRECT_URL=http://localhost:3000/api/auth/google/callback
APP_URL=http://localhost:3000
SESSION_SECRET=...   # openssl rand -base64 32
```

`SESSION_SECRET` firma las cookies de sesión: si cambia, se cierran todas las
sesiones. En producción, sirve la app por HTTPS (las cookies se marcan como
`Secure` automáticamente) y registra el nuevo redirect URI en Google.

### 3. Arrancar

```bash
docker compose up -d --build
```

Si ya tenías el volumen `db_data` creado, el backend añade al arrancar las
columnas nuevas de `users` (`email`, `name`, `avatar_url` y los tokens de Google
Health) y asegura las tablas `routes`, `user_routes` y `daily_activity` de forma
idempotente, así que no es necesario borrar la base de datos. El catálogo
inicial de rutas sigue cargándose desde `db/init/02_seed_routes.sql`; si el
volumen ya existía, esas filas deberían estar presentes y el listado las
devolverá sin más pasos.

### Endpoints

| Método | Ruta | Descripción |
| --- | --- | --- |
| `GET` | `/api/auth/google/login` | Redirige a Google para iniciar sesión |
| `GET` | `/api/auth/google/callback` | Callback de Google; crea la sesión |
| `GET` | `/api/auth/me` | Devuelve el usuario de la sesión (401 si no hay) |
| `GET` | `/api/auth/verify` | Comprueba la sesión y devuelve la cuenta (401 si no es válida) |
| `POST` | `/api/auth/logout` | Elimina la cookie de sesión |
| `GET` | `/api/health/summary` | Devuelve los pasos y la distancia de los últimos 7 días (requiere sesión) |
| `GET` | `/api/routes` | Lista las rutas disponibles sin el trazado GeoJSON |
| `GET` | `/api/routes/progress` | Devuelve el progreso de la ruta actual y sincroniza los pasos (requiere sesión) |
| `GET` | `/api/routes/:id` | Devuelve el detalle de una ruta, incluido su GeoJSON |
| `POST` | `/api/routes/:id/select` | Inicia la ruta indicada para el usuario de la sesión (requiere sesión) |

### Catálogo de rutas en el frontend

La página principal incluye la sección **«Elige tu ruta»**, que carga el listado
desde `GET /api/routes` y permite comparar los cinco recorridos. Al seleccionar
uno se consulta su detalle y se dibuja el trazado sobre un mapa con **D3.js**:
`d3-geo` proyecta el GeoJSON, ajusta la vista al recorrido y genera las
trayectorias SVG de la ruta, la retícula geográfica y los puntos de inicio y
fin.

El catálogo puede consultarse sin sesión. Para marcar una ruta como activa hay
que iniciar sesión: el botón envía `POST /api/routes/:id/select`. Si ya existe
otra ruta en curso, el servidor responde `409` y la interfaz la señala como
activa. La selección repetida de la misma ruta es idempotente.

### Cálculo del progreso

El endpoint `GET /api/routes/progress?today=YYYY-MM-DD` sincroniza los pasos de
la ruta actual con Google Health y devuelve la distancia recorrida, la que
falta y el porcentaje completado. La conversión es deliberadamente sencilla:
se usa una zancada media de **0,70 m por paso**, de modo que 1 km equivale
aproximadamente a 1.430 pasos.

Los pasos se guardan por día en `daily_activity`, con una fila por ruta y
fecha. La sincronización es incremental: parte del inicio de la ruta o de la
última sincronización y hace `UPSERT`, así que repetir la consulta no duplica
kilómetros. La distancia de la ruta se recalcula como la suma de sus días y se
limita a la longitud total; al alcanzarla, la ruta pasa a `COMPLETED` y se
registra la fecha de finalización.

La sección **«Elige tu ruta»** muestra una barra con el progreso, los kilómetros
recorridos y restantes y el total de pasos. Si Google Health no está disponible
o falta autorización, el catálogo sigue funcionando y se explica el motivo.

### Middleware de autenticación

[`backend/middleware.go`](backend/middleware.go) define `RequireAuth`, un
middleware reutilizable de Gin que protege cualquier ruta. Para cada petición:

1. Lee la cookie de sesión `vh_session`.
2. Valida la firma, el algoritmo (`HS256`), la caducidad y el identificador del
   usuario del JWT.
3. Comprueba en la base de datos que la cuenta sigue existiendo, de modo que una
   cuenta eliminada no pueda seguir usando una sesión antigua.

Si la sesión es válida deja el usuario en el contexto de Gin y continúa; si no,
responde `401`. Los errores de base de datos se devuelven como `500`.

El endpoint `/api/auth/verify` usa ese middleware y sirve para comprobar desde el
frontend o con `curl` que la sesión es válida:

```bash
curl -i http://localhost:8080/api/auth/verify --cookie "vh_session=..."
```

Respuesta válida:

```json
{
  "authenticated": true,
  "user": {
    "id": 1,
    "email": "hiker@example.com",
    "name": "Hiker",
    "avatarUrl": "https://..."
  }
}
```

Los tests unitarios del middleware y del endpoint están en
[`backend/middleware_test.go`](backend/middleware_test.go) y se ejecutan con:

```bash
cd backend
go test ./...
```

### Comprobación desde la interfaz

La pantalla principal incluye el panel **«Comprobación del middleware»**, que
llama a `GET /api/auth/verify` con las cookies de la sesión y muestra el
resultado:

- Con sesión iniciada: `200` y los datos de la cuenta.
- Sin sesión o con una cuenta eliminada: `401` con el mensaje del servidor.

Para probar el caso no autorizado, pulsa **Cerrar sesión** y después
**Comprobar sesión en el servidor**.

### Datos de Google Health

El inicio de sesión pide el scope de sólo lectura
`googlehealth.activity_and_fitness.readonly` y usa `access_type=offline`, de
modo que Google devuelve un `refresh_token` que permite consultar la actividad
sin que el usuario tenga que estar delante. El backend guarda el token de
acceso, el de refresco y su caducidad en la tabla `users`; esos valores nunca
salen en las respuestas HTTP.

La tarjeta **«Tu actividad en Google Health»** aparece cuando hay sesión
iniciada. Consulta `GET /api/health/summary?today=YYYY-MM-DD` con la fecha civil
del navegador y muestra:

- los pasos y la distancia acumulados en los últimos siete días;
- una barra por día y el total de pasos de hoy;
- un aviso con un enlace de vinculación si la cuenta de Google todavía no está
  asociada a Google Health;
- un botón para volver a autorizar con Google si el permiso se ha revocado o no
  se concedió al iniciar sesión.

Ese botón navega a `/api/auth/google/login?force=1`, que fuerza de nuevo la
pantalla de consentimiento y emite un `refresh_token` nuevo. El endpoint
`/api/health/summary` devuelve `200` con `available: false` y un `reason`
(`reauth_required`, `account_not_linked` o `scope_missing`) cuando no puede
mostrar datos; los fallos de comunicación con Google se devuelven como `502`.

Los tests de esta integración están en
[`backend/health_test.go`](backend/health_test.go) y usan un servidor HTTP local
para simular Google Health, por lo que no necesitan credenciales reales.

El frontend consume `/api/...` a través de nginx (`frontend/nginx.conf`) en
Docker y del proxy de Vite (`frontend/vite.config.ts`) con `npm run dev`, de
modo que navegador y API comparten origen y las cookies funcionan sin CORS.

> **Desarrollo con Vite:** `npm run dev` sirve el frontend en el puerto 5173.
> En ese caso define `APP_URL=http://localhost:5173`,
> `GOOGLE_REDIRECT_URL=http://localhost:5173/api/auth/google/callback` y añade
> ese redirect URI en Google Cloud. Con Docker Compose no hace falta cambiar
> nada.

## Base de datos

La base de datos PostgreSQL se levanta con Docker Compose:

```bash
cp .env.example .env   # solo la primera vez
docker compose up -d db
```

El esquema se crea automáticamente al arrancar el contenedor, mediante el script
[`db/init/01_schema.sql`](db/init/01_schema.sql), que PostgreSQL ejecuta cuando el
volumen de datos está vacío. A continuación, [`db/init/02_seed_routes.sql`](db/init/02_seed_routes.sql)
carga el catálogo inicial de rutas a partir de los GeoJSON de `db/routes/`.

> **Importante:** los scripts de `db/init/` solo se ejecutan la primera vez que se
> inicializa el volumen `db_data`. Si ya tenías la base de datos creada y cambias el
> esquema, necesitas recrear el volumen (esto **borra los datos**):
>
> ```bash
> docker compose down -v
> docker compose up -d db
> ```

Para conectarte desde tu máquina:

```bash
docker compose exec db psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"
```

O usa `localhost:${POSTGRES_PORT}` con las credenciales del archivo `.env`.

## Diagramas

La carpeta [`diagrams/`](diagrams/) contiene las fuentes `.d2` de los diagramas
del proyecto (arquitectura, entidad-relación, modelo de datos y flujos). Se
renderizan con [D2](https://d2lang.com) (`d2 --version` para comprobar que está
instalado) y los artefactos se generan en `diagrams/build/`, que no se versiona.

```bash
make diagramas                              # genera el SVG
make -C diagrams png                        # además, copia en PNG
make diagramas-watch FILE=arquitectura.d2   # recompila al guardar
```

Al añadir endpoints, tablas o servicios, revisa el diagrama correspondiente en
`diagrams/`.

## Pantallas de la aplicación

El frontend utiliza `react-router` y organiza la aplicación en cinco rutas
independientes:

| Ruta | Pantalla | Acceso |
| --- | --- | --- |
| `/` | Portada pública con presentación, pasos y mapa de ejemplo | Pública; redirige a `/ruta` si hay sesión |
| `/rutas` | Catálogo de las cinco rutas, banda de ruta activa y tarjetas con mapa | Pública para consultar; las acciones requieren sesión |
| `/ruta` | Mapa grande de la ruta activa con el avatar y el tramo recorrido | Requiere sesión |
| `/estadisticas` | Resumen del reto actual, recorrido completo, actividad de los últimos 7 días y fechas | Requiere sesión |
| `/completada` | Confirmación y resumen de una ruta terminada | Requiere sesión |

Después de iniciar sesión con Google, el navegador vuelve a `/` y la portada
redirige a `/ruta`, de modo que la primera pantalla que se muestra es la del
avance de la ruta. Si la cuenta todavía no tiene ninguna ruta activa, `/ruta`
ofrece un enlace al catálogo. Las pantallas protegidas comprueban la sesión en
el cliente y redirigen a `/` cuando no es válida; el middleware del backend
sigue siendo la última comprobación de seguridad.

La navegación principal aparece en la cabecera cuando hay sesión iniciada, con
enlaces a **Rutas** y **Estadísticas**, el avatar de la cuenta y el botón para
cerrar sesión. Nginx y el servidor de desarrollo de Vite ya devuelven
`index.html` para las rutas del SPA, por lo que se pueden abrir o recargar
directamente.

### Mapa de la ruta activa y avatar

`frontend/src/routes/ActiveRouteMap.tsx` dibuja con D3.js el GeoJSON de la ruta
activa, proyecta el trazado y coloca el avatar del usuario en el punto que
corresponde a la distancia recorrida. La posición se calcula en el cliente
recorriendo las coordenadas del GeoJSON con `geoDistance` y `geoInterpolate`, a
partir de la fracción `distanceWalkedKm / totalDistanceKm`. El tramo completado
se muestra como una línea continua y el pendiente como una línea discontinua.
El avatar usa la imagen de Google de la cuenta y, si no está disponible, muestra
las iniciales del usuario.

Las utilidades geográficas compartidas con la vista previa están en
`frontend/src/routes/routeGeometry.ts`. Las peticiones y los tipos de las rutas
se concentran en `frontend/src/routes/api.ts`, y la carga del progreso en
`frontend/src/routes/useRouteProgress.ts`.

### Catálogo y estadísticas

`frontend/src/pages/RoutesPage.tsx` muestra la banda de ruta en curso con su
barra de progreso y las cinco rutas como tarjetas. Cada tarjeta pide su detalle
para enseñar el trazado real y ofrece la acción correspondiente: iniciar
sesión, seleccionar la ruta o continuar con la activa. La cuadrícula de tarjetas
es responsive: tres columnas en escritorio con las dos últimas centradas en una
segunda fila, dos columnas en pantallas medianas y una columna en móviles.

La pantalla de estadísticas reutiliza los datos de `GET /api/routes/progress`
(kilómetros recorridos y restantes, porcentaje, pasos, días con actividad y
fechas) sin añadir endpoints nuevos. La pantalla de ruta completada se muestra
cuando el estado de la ruta es `COMPLETED` y desde ella se puede elegir otra
ruta o volver a las estadísticas.
