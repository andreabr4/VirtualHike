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
3. En **Credentials → Create credentials → OAuth client ID**, elige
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
columnas nuevas de `users` (`email`, `name`, `avatar_url`) de forma idempotente,
así que no es necesario borrar la base de datos.

### Endpoints

| Método | Ruta | Descripción |
| --- | --- | --- |
| `GET` | `/api/auth/google/login` | Redirige a Google para iniciar sesión |
| `GET` | `/api/auth/google/callback` | Callback de Google; crea la sesión |
| `GET` | `/api/auth/me` | Devuelve el usuario de la sesión (401 si no hay) |
| `GET` | `/api/auth/verify` | Comprueba la sesión y devuelve la cuenta (401 si no es válida) |
| `POST` | `/api/auth/logout` | Elimina la cookie de sesión |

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
