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
