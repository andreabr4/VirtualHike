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
| `POST` | `/api/auth/logout` | Elimina la cookie de sesión |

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
